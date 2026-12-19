//go:build integration

package localproduct

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	contractsv1 "github.com/abietic/switchback/internal/contracts/v1"
	projectionpg "github.com/abietic/switchback/internal/eventingprojection/adapter/postgres"
	projectionapp "github.com/abietic/switchback/internal/eventingprojection/application"
	workerapp "github.com/abietic/switchback/internal/workerruntime/application"
)

// Exercise the same gRPC terminal delivery, SQL settlement and timeline reader as
// production. Interrupt only the first turn, then rework its patch via HTTP.
func TestRecoveredSettlementDisplay(t *testing.T) {
	for _, name := range []string{"rollback", "after_freeze", "after_projection"} {
		t.Run(name, func(t *testing.T) {
			var interrupted atomic.Bool
			f := newSupplementFixture(t, func(f *supplementFixture) {
				r := f.app.runtime
				r.configuration.WorkerDisplayEnabled = true
				switch name {
				case "rollback":
					skew := func() time.Time { return time.Now().Add(-645 * time.Millisecond) }
					r.settlements.Now = skew
					r.domainSettle.Now = skew
				case "after_freeze":
					f.settlements.afterFreeze = func(_ context.Context, s workerapp.TurnSettlement) error {
						if s.Phase == workerapp.TurnSettlementAccepted && interrupted.CompareAndSwap(false, true) {
							return errors.New("interrupt after durable freeze")
						}
						return nil
					}
				case "after_projection":
					// A sequence survives the aborted transaction, so the retry can commit.
					_, err := f.pool.Exec(f.ctx, `
 CREATE SEQUENCE completion_attempt;
 CREATE FUNCTION interrupt_completion() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
   IF nextval('completion_attempt')=1 AND EXISTS (
     SELECT 1 FROM display_checkpoints d JOIN projection_event_receipts p USING(source_event_id)
     WHERE d.agent_turn_id=NEW.agent_turn_id AND d.checkpoint_version=6
   ) THEN
     RAISE EXCEPTION 'interrupt after artifact projection';
   END IF;
   RETURN NEW;
 END $$;
 CREATE TRIGGER interrupt_completion BEFORE UPDATE ON worker_turn_settlements
 FOR EACH ROW WHEN (NEW.phase='completed') EXECUTE FUNCTION interrupt_completion()`)
					if err != nil {
						t.Fatal(err)
					}
				}
			})
			task := createRuntimeRunnerTask(t, f.app.Handler(), f.pool, "settlement-display", "Review both artifacts")
			var session string
			expected := map[string]map[string]string{}
			outputs := map[string]string{}
			for round := 1; round <= 2; round++ {
				turn, cb := f.next()
				f.send(cb)
				marker := fmt.Sprintf("SB_PASS_RUN_%d", round)
				for i, body := range []string{
					`{"update_kind":"activity","update":{"title":"Test","status":"completed"}}`,
					`{"update_kind":"tool_call","update":{"toolCallId":"c","kind":"execute","status":"in_progress","title":"go test"}}`,
					fmt.Sprintf(`{"update_kind":"tool_call_update","update":{"toolCallId":"c","status":"completed","rawOutput":{"formatted_output":%q,"exit_code":0}}}`, marker),
				} {
					e := turn.start.Envelope
					e.Sequence = 0
					e.MessageID = fmt.Sprintf("display-%d-%d", round, i)
					e.IdempotencyKey = e.MessageID
					e.MessageType = "agent.update"
					e.Payload = json.RawMessage(body)
					if err := turn.client.PublishTurnUpdate(turn.ctx, workerapp.WorkerControlEvent{Envelope: e}, false); err != nil {
						t.Fatal(err)
					}
				}
				f.finish(turn, cb)
				s := f.settled(turn)
				recovered := round == 1 && name != "rollback"
				if recovered != (s.LeaseFence > 1) || interrupted.Load() != (name == "after_freeze") {
					t.Fatalf("round=%d injection=%v fence=%d", round, interrupted.Load(), s.LeaseFence)
				}
				var raw []byte
				var revision uint64
				if err := f.pool.QueryRow(f.ctx, `
 SELECT revision,result_refs FROM tasks WHERE task_id=$1 AND status='delivered'
 AND acceptance_mode='manual' AND current_worker_run_id=$2`, task, s.WorkerRunID).Scan(&revision, &raw); err != nil {
					t.Fatal(err)
				}
				var refs []contractsv1.ArtifactRef
				if err := json.Unmarshal(raw, &refs); err != nil || len(refs) != 2 {
					t.Fatalf("refs=%d error=%v", len(refs), err)
				}
				var patch string
				expected[s.WorkerRunID] = map[string]string{}
				outputs[s.WorkerRunID] = marker
				for _, ref := range refs {
					expected[s.WorkerRunID][ref.ArtifactID] = "/api/v1/views/artifact_detail/" + ref.ArtifactID
					if ref.Type == "patch" {
						patch = ref.ArtifactID
					}
				}
				if round == 1 {
					session = s.WorkerSessionID
					if patch == "" {
						t.Fatal("missing first patch")
					}
					body, err := json.Marshal(map[string]any{
						"schema_version": "gateway.task_command.v1", "expected_task_revision": revision,
						"idempotency_key": "replay-rework", "target_artifact_id": patch,
						"message": "Fix the selected patch.",
					})
					if err != nil {
						t.Fatal(err)
					}
					w := httptest.NewRecorder()
					f.app.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/tasks/"+task+"/rework", bytes.NewReader(body)))
					if w.Code != http.StatusAccepted {
						t.Fatalf("targeted rework: %d %s", w.Code, w.Body.String())
					}
				} else if s.WorkerSessionID != session || len(expected) != 2 {
					t.Fatal("rework lost Session or Run identity")
				}
			}
			profile := f.app.configuration.Profile
			query := projectionapp.WorkerTimelineQuery{Viewer: projectionapp.Viewer{TenantID: profile.TenantID, UserID: profile.ActorUserID}, WorkerSessionID: session}
			page, err := projectionpg.NewStore(f.pool).ReadWorkerTimeline(f.ctx, query)
			if err != nil || len(page.Turns) != 2 {
				t.Fatalf("timeline turn count=%d err=%v", len(page.Turns), err)
			}
			for _, got := range page.Turns {
				links := expected[got.WorkerRunID]
				if !got.CheckpointComplete || got.CheckpointVersion != 6 || len(links) != 2 {
					t.Fatalf("version=%d complete=%t parts=%d want terminal + artifacts", got.CheckpointVersion, got.CheckpointComplete, len(got.Parts))
				}
				var tool bool
				for _, p := range got.Parts {
					if p.PartType == "tool" {
						tool = p.LifecycleStatus == "completed" && bytes.Contains(p.Payload, []byte(outputs[got.WorkerRunID]))
					}
					if p.PartType != "artifact" {
						continue
					}
					var link struct {
						ID   string `json:"artifact_id"`
						Href string `json:"href"`
					}
					if err = json.Unmarshal(p.Payload, &link); err != nil {
						t.Fatal(err)
					}
					if link.Href == "" || links[link.ID] != link.Href {
						t.Fatal("wrong or duplicate artifact link")
					}
					delete(links, link.ID)
				}
				if !tool || len(links) != 0 {
					t.Fatalf("missing links=%d completed tool=%t", len(links), tool)
				}
				if n := f.count(`
SELECT count(*) FROM display_checkpoints c JOIN projection_event_receipts p USING(source_event_id)
WHERE c.display_stream_id=$1`, got.DisplayStreamID); n != 6 {
					t.Fatalf("receipts=%d", n)
				}
				t.Logf("run=%s checkpoints=6/6 links=2/2 tool=completed", got.WorkerRunID)
			}
		})
	}
}
