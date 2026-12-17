//go:build integration

package localproduct

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	contractsv1 "github.com/abietic/switchback/internal/contracts/v1"
	projectionpg "github.com/abietic/switchback/internal/eventingprojection/adapter/postgres"
	projectionapp "github.com/abietic/switchback/internal/eventingprojection/application"
	taskpg "github.com/abietic/switchback/internal/taskorchestration/adapter/postgres"
	taskapp "github.com/abietic/switchback/internal/taskorchestration/application"
)

// Drive the production HTTP, settlement, WorkerControl gRPC and PostgreSQL paths.
// The resident test Worker publishes deterministic events without a model provider.
func TestTargetedReworkAndHistoricalReceipt(t *testing.T) {
	for _, kind := range []string{"report", "patch"} {
		t.Run(kind, func(t *testing.T) { testTargetedDelivery(t, kind) })
	}
}

func setDeliveryRefs(t *testing.T, f *supplementFixture, task string, refs []any) {
	t.Helper()
	raw, err := json.Marshal(refs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(f.ctx, `UPDATE tasks SET result_refs=$2 WHERE task_id=$1`, task, raw); err != nil {
		t.Fatal(err)
	}
}

func setFrozenField(t *testing.T, f *supplementFixture, id, key, value string) {
	t.Helper()
	if _, err := f.pool.Exec(f.ctx, `UPDATE artifact_refs SET artifact_ref=jsonb_set(artifact_ref,ARRAY[$2::text],to_jsonb($3::text)) WHERE artifact_id=$1`, id, key, value); err != nil {
		t.Fatal(err)
	}
}

// Hold the Task lock until both HTTP handlers are blocked in PostgreSQL.
// The first call owns the idempotency lock before the second handler starts.
func contendTargetedReworks(t *testing.T, f *supplementFixture, task string, command map[string]any, secondTarget string) []byte {
	t.Helper()
	blocker, err := f.pool.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Rollback(f.ctx)
	var pid int
	if err := blocker.QueryRow(f.ctx, `SELECT pg_backend_pid() FROM tasks WHERE task_id=$1 FOR UPDATE`, task).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	call := func(target any) <-chan *httptest.ResponseRecorder {
		command["target_artifact_id"] = target
		raw, err := json.Marshal(command)
		if err != nil {
			t.Fatal(err)
		}
		replies := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			response := httptest.NewRecorder()
			f.app.Handler().ServeHTTP(response, httptest.NewRequest("POST", "/api/v1/tasks/"+task+"/rework", bytes.NewReader(raw)))
			replies <- response
		}()
		return replies
	}
	waitBlock := func(count int) {
		t.Helper()
		for {
			var n int
			err := f.pool.QueryRow(f.ctx, `WITH RECURSIVE callers(pid) AS (
 SELECT $1::int UNION SELECT a.pid FROM pg_stat_activity a JOIN callers c ON c.pid=ANY(pg_blocking_pids(a.pid))
) SELECT count(*)-1 FROM callers`, pid).Scan(&n)
			if err != nil {
				t.Fatal(err)
			}
			if n >= count {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	target := command["target_artifact_id"]
	first := call(target)
	waitBlock(1)
	second := call(secondTarget)
	command["target_artifact_id"] = target
	waitBlock(2)
	if err := blocker.Commit(f.ctx); err != nil {
		t.Fatal(err)
	}
	a, b := <-first, <-second
	if a.Code != 202 {
		t.Fatalf("first request: %d %s", a.Code, a.Body)
	}
	if target == secondTarget {
		if b.Code != 202 || !bytes.Equal(a.Body.Bytes(), b.Body.Bytes()) {
			t.Fatalf("same target: %d %s", b.Code, b.Body)
		}
	} else {
		var reply struct{ Code string }
		if b.Code != 409 || json.Unmarshal(b.Body.Bytes(), &reply) != nil || reply.Code != "command_conflict" {
			t.Fatalf("different target: %d %s", b.Code, b.Body)
		}
	}
	return a.Body.Bytes()
}

func testTargetedDelivery(t *testing.T, kind string) {
	f := newSupplementFixture(t, nil)
	task := createRuntimeRunnerTask(t, f.app.Handler(), f.pool, "targeted-delivery", "Review the staged artifacts")
	scope := taskapp.DeliveryReviewScope{TaskID: task, WorkspaceID: defaultWorkspaceID, Actor: taskapp.Actor{TenantID: f.app.configuration.Profile.TenantID, UserID: f.app.configuration.Profile.ActorUserID}}
	store := taskpg.NewDeliveryStore(f.pool)
	base := "/api/v1/tasks/" + task
	request := func(method, path string, body any, want int) []byte {
		t.Helper()
		var raw []byte
		if body != nil {
			var err error
			raw, err = json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
		}
		resp := httptest.NewRecorder()
		f.app.Handler().ServeHTTP(resp, httptest.NewRequest(method, path, bytes.NewReader(raw)))
		if resp.Code != want {
			t.Fatalf("%s %s: got %d %s want %d", method, path, resp.Code, resp.Body.String(), want)
		}
		if method == http.MethodGet && strings.Contains(path, "delivery-review") && resp.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("review response is cacheable")
		}
		return resp.Body.Bytes()
	}
	readArtifacts := func(turn observationFixtureTurn) (uint64, map[string]contractsv1.ArtifactRef) {
		t.Helper()
		var rev uint64
		var raw []byte
		if err := f.pool.QueryRow(f.ctx, `SELECT revision,result_refs FROM tasks WHERE task_id=$1 AND current_worker_run_id=$2 AND status='delivered'`, task, turn.start.Envelope.WorkerRunID).Scan(&rev, &raw); err != nil {
			t.Fatal(err)
		}
		var refs []contractsv1.ArtifactRef
		if err := json.Unmarshal(raw, &refs); err != nil {
			t.Fatal(err)
		}
		if len(refs) != 2 {
			t.Fatalf("expected report + patch, got %d", len(refs))
		}
		byKind := map[string]contractsv1.ArtifactRef{}
		for _, r := range refs {
			if err := r.Validate(); err != nil {
				t.Fatal(err)
			}
			byKind[r.Type] = r
		}
		if byKind["report"].ArtifactID == "" || byKind["patch"].ArtifactID == "" {
			t.Fatal("missing frozen artifact")
		}
		return rev, byKind
	}
	record := func(ref contractsv1.ArtifactRef, rev uint64, findings []contractsv1.DeliveryFinding) taskapp.DeliveryReviewReceipt {
		t.Helper()
		verdict := "passed"
		if len(findings) > 0 {
			verdict = "rework_required"
		}
		r, err := store.RecordDeliveryReview(f.ctx, scope, contractsv1.DeliveryReview{SchemaVersion: contractsv1.DeliveryReviewSchemaVersion, ExpectedTaskRevision: rev, WorkerRunID: ref.WorkerRunID, ArtifactID: ref.ArtifactID, ArtifactSHA256: ref.SHA256, ReviewRunID: "review-" + ref.ArtifactID, ReviewResultSHA256: strings.Repeat("b", 64), Verdict: verdict, Findings: findings})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	assertHistory := func(want taskapp.DeliveryReviewReceipt) {
		t.Helper()
		raw := request("GET", base+"/artifacts/"+want.ArtifactID+"/delivery-review", nil, 200)
		var got taskapp.DeliveryReviewReceipt
		if err := json.Unmarshal(raw, &got); err != nil || !reflect.DeepEqual(got.DeliveryReview, want.DeliveryReview) || got.Reviewer != want.Reviewer || !got.RecordedAt.Equal(want.RecordedAt) {
			t.Fatalf("historical receipt differs: %s / %+v (%v)", raw, want, err)
		}
	}
	expectCode := func(raw []byte, code string) {
		t.Helper()
		var reply struct{ Code string }
		if err := json.Unmarshal(raw, &reply); err != nil || reply.Code != code {
			t.Fatalf("response %s want %s", raw, code)
		}
	}
	first, cb1 := f.next()
	f.send(cb1)
	f.finish(first, cb1)
	f.settled(first)
	revision1, old := readArtifacts(first)
	report, patch := old["report"], old["patch"]
	path := base + "/artifacts/" + report.ArtifactID + "/delivery-review"
	if raw := request("GET", path, nil, 404); bytes.Contains(raw, []byte("review_status")) {
		t.Fatalf("unreviewed Artifact exposed a job: %s", raw)
	}
	profile := strings.Repeat("a", 64)
	if err := store.QueueArgusReviews(f.ctx, scope, profile); err != nil {
		t.Fatal(err)
	}
	assertProgress := func(state string) {
		t.Helper()
		raw := request("GET", path, nil, 404)
		var reply struct {
			Code         string
			ReviewStatus taskapp.ArtifactReviewProgress `json:"review_status"`
		}
		want := taskapp.ArtifactReviewProgress{State: state, ArtifactID: report.ArtifactID, WorkerRunID: string(report.WorkerRunID), ArtifactSHA256: report.SHA256}
		if err := json.Unmarshal(raw, &reply); err != nil || reply.Code != "target_unavailable" || reply.ReviewStatus != want {
			t.Fatalf("job progress = %s, want %+v (%v)", raw, want, err)
		}
	}
	assertProgress("queued")
	if raw := request("GET", base+"/artifacts/"+patch.ArtifactID+"/delivery-review", nil, 404); bytes.Contains(raw, []byte("review_status")) {
		t.Fatalf("sibling patch exposed the report job: %s", raw)
	}
	for _, change := range []func(*taskapp.DeliveryReviewScope){func(s *taskapp.DeliveryReviewScope) { s.TenantID += "x" }, func(s *taskapp.DeliveryReviewScope) { s.UserID += "x" }, func(s *taskapp.DeliveryReviewScope) { s.WorkspaceID += "x" }, func(s *taskapp.DeliveryReviewScope) { s.TaskID += "x" }} {
		wrong := scope
		change(&wrong)
		if _, err := store.ReadArtifactDeliveryReview(f.ctx, wrong, report.ArtifactID); !errors.Is(err, taskapp.ErrDeliveryReviewUnavailable) {
			t.Fatalf("out of scope: %v", err)
		}
	}
	job, found, err := store.ClaimArgusReview(f.ctx, scope, profile, 30*time.Second)
	if err != nil || !found {
		t.Fatalf("claim review job: found=%v err=%v", found, err)
	}
	assertProgress("running")
	setDeliveryRefs(t, f, task, []any{patch})
	assertProgress("superseded")
	setDeliveryRefs(t, f, task, []any{report, patch})
	if err := store.ReleaseArgusReview(f.ctx, job, "reviewer_unavailable", false); err != nil {
		t.Fatal(err)
	}
	assertProgress("retrying")
	if _, err := f.pool.Exec(f.ctx, `UPDATE argus_report_review_jobs SET available_at=clock_timestamp() WHERE task_id=$1 AND artifact_id=$2`, task, report.ArtifactID); err != nil {
		t.Fatal(err)
	}
	job, found, err = store.ClaimArgusReview(f.ctx, scope, profile, 30*time.Second)
	if err != nil || !found {
		t.Fatalf("reclaim review job: found=%v err=%v", found, err)
	}
	if err := store.ReleaseArgusReview(f.ctx, job, "integrity", true); err != nil {
		t.Fatal(err)
	}
	assertProgress("failed")
	r1 := record(report, revision1, []contractsv1.DeliveryFinding{{Code: "a", Summary: "one"}, {Code: "b", Summary: "two"}, {Code: "c", Summary: "three"}})
	assertHistory(r1)
	selected := old[kind]
	other := patch
	if kind == "patch" {
		other = report
	}
	const feedback = "Fix the selected deliverable."
	command := map[string]any{"schema_version": "gateway.task_command.v1", "expected_task_revision": revision1, "idempotency_key": "targeted-rework", "target_artifact_id": selected.ArtifactID, "message": feedback}
	command["target_artifact_id"] = "unknown"
	expectCode(request("POST", base+"/rework", command, 404), "target_unavailable")
	command["target_artifact_id"] = selected.ArtifactID
	command["message"] = strings.Repeat("x", contractsv1.MaxWorkerPromptBytes)
	expectCode(request("POST", base+"/rework", command, 400), "invalid_request")
	command["message"] = feedback
	if kind == "report" {
		// Keep the real publication in place while varying only the delivered snapshot.
		// All failures reuse the pending key, so a cached failure would block the valid retry below.
		wrong := map[string]any{"artifact_id": selected.ArtifactID, "worker_run_id": selected.WorkerRunID, "sha256": selected.SHA256}
		for _, field := range []string{"sha256", "worker_run_id", "workspace_id", "tenant_id", "user_id", "worker_session_id", "type", "completeness", "availability"} {
			before, exists := wrong[field]
			wrong[field] = "mismatch"
			setDeliveryRefs(t, f, task, []any{wrong, other})
			expectCode(request("POST", base+"/rework", command, 404), "target_unavailable")
			if exists {
				wrong[field] = before
			} else {
				delete(wrong, field)
			}
		}
		for _, refs := range [][]any{{}, {wrong, wrong}, {map[string]string{"artifact_id": selected.ArtifactID}, map[string]any{"worker_run_id": selected.WorkerRunID, "sha256": selected.SHA256}}} {
			setDeliveryRefs(t, f, task, refs)
			expectCode(request("POST", base+"/rework", command, 404), "target_unavailable")
		}
		// A compact historic delivery still has the three fields proving the frozen identity.
		setDeliveryRefs(t, f, task, []any{wrong, other})
		for _, state := range []struct{ field, value, original string }{{"availability", "quarantined", "online"}, {"completeness", "partial", "complete"}, {"sha256", strings.Repeat("0", 64), selected.SHA256}} {
			setFrozenField(t, f, selected.ArtifactID, state.field, state.value)
			expectCode(request("POST", base+"/rework", command, 404), "target_unavailable")
			expectCode(request("GET", base+"/artifacts/"+selected.ArtifactID+"/delivery-review", nil, 404), "target_unavailable")
			setFrozenField(t, f, selected.ArtifactID, state.field, state.original)
		}
	}
	if kind == "report" {
		// Fail the final idempotency INSERT after Run, Turn, transition and Outbox writes.
		_, err := f.pool.Exec(f.ctx, `CREATE FUNCTION reject_rework_commit() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN RAISE EXCEPTION 'injected test rollback'; END $$;
CREATE TRIGGER reject_rework_commit BEFORE INSERT ON idempotency_results FOR EACH ROW
WHEN (NEW.idempotency_key='targeted-rework') EXECUTE FUNCTION reject_rework_commit()`)
		if err != nil {
			t.Fatal(err)
		}
		expectCode(request("POST", base+"/rework", command, 503), "command_service_unavailable")
		if _, err = f.pool.Exec(f.ctx, `DROP TRIGGER reject_rework_commit ON idempotency_results`); err != nil {
			t.Fatal(err)
		}
		if got := f.count(`SELECT count(*) FROM worker_runs WHERE task_id=$1`, task); got != 1 {
			t.Fatalf("rolled back rework left %d Runs", got)
		}
		if got := f.count(`SELECT count(*) FROM task_transitions WHERE task_id=$1 AND trigger='initiator_rework'`, task); got != 0 {
			t.Fatalf("rolled back rework left %d transitions", got)
		}
		if got := f.count(`SELECT count(*) FROM outbox_events WHERE aggregate_id=$1 AND event_type='TaskReworkStarted.v1'`, task); got != 0 {
			t.Fatalf("rolled back rework left %d events", got)
		}
	}
	assertHistory(r1)
	secondTarget := selected.ArtifactID
	if kind == "patch" {
		secondTarget = other.ArtifactID
	}
	response := contendTargetedReworks(t, f, task, command, secondTarget)
	if again := request("POST", base+"/rework", command, 202); !bytes.Equal(response, again) {
		t.Fatalf("replay changed command: %s / %s", response, again)
	}
	command["target_artifact_id"] = other.ArtifactID
	expectCode(request("POST", base+"/rework", command, 409), "command_conflict")
	command["target_artifact_id"] = selected.ArtifactID
	second, cb2 := f.next()
	target := contractsv1.ReworkTarget{ArtifactID: selected.ArtifactID, ArtifactSHA256: selected.SHA256, SourceWorkerRunID: string(selected.WorkerRunID)}
	var storedTarget contractsv1.ReworkTarget
	var rawTarget []byte
	if err := f.pool.QueryRow(f.ctx, `SELECT result->'rework_target' FROM task_transitions WHERE task_id=$1 AND trigger='initiator_rework'`, task).Scan(&rawTarget); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rawTarget, &storedTarget); err != nil || storedTarget != target {
		t.Fatalf("transition target=%s err=%v", rawTarget, err)
	}
	payload := second.start.Payload
	if len(payload) == 0 {
		payload = second.start.Envelope.Payload
	}
	var p struct{ Prompt string }
	if err := json.Unmarshal(payload, &p); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{feedback, selected.ArtifactID, selected.SHA256, string(selected.WorkerRunID)} {
		if !strings.Contains(p.Prompt, value) {
			t.Fatalf("received start prompt missing %q: %s", value, p.Prompt)
		}
	}
	if strings.Contains(p.Prompt, other.ArtifactID) || first.start.Envelope.WorkerSessionID != second.start.Envelope.WorkerSessionID || first.start.Envelope.AgentSessionID != second.start.Envelope.AgentSessionID || first.start.Envelope.RuntimeInstanceID != second.start.Envelope.RuntimeInstanceID || first.start.Envelope.WorkerRunID == second.start.Envelope.WorkerRunID {
		t.Fatalf("incorrect rework target or resident continuation: %s", p.Prompt)
	}
	assertHistory(r1)
	var current taskapp.CurrentDeliveryReview
	if err := json.Unmarshal(request("GET", base+"/delivery-review", nil, 200), &current); err != nil || current.Review != nil {
		t.Fatalf("running Task current review=%+v err=%v", current, err)
	}
	f.send(cb2)
	f.finish(second, cb2)
	f.settled(second)
	revision2, next := readArtifacts(second)
	if report.ArtifactID == next["report"].ArtifactID {
		t.Fatal("new report reused old identity")
	}
	r2 := record(next["report"], revision2, []contractsv1.DeliveryFinding{})
	command["idempotency_key"] = "stale-artifact"
	expectCode(request("POST", base+"/rework", command, 409), "stale_target")
	command["expected_task_revision"] = revision2
	expectCode(request("POST", base+"/rework", command, 404), "target_unavailable")
	assertHistory(r1)
	assertHistory(r2)
	timeline := projectionpg.NewStore(f.pool)
	if _, err := timeline.ReconcileTerminalDisplayHistory(f.ctx, scope.TenantID, scope.UserID); err != nil {
		t.Fatal(err)
	}
	query := projectionapp.WorkerTimelineQuery{Viewer: projectionapp.Viewer{TenantID: scope.TenantID, UserID: scope.UserID}, WorkerSessionID: string(first.start.Envelope.WorkerSessionID), Limit: 1}
	page, err := timeline.ReadWorkerTimeline(f.ctx, query)
	if err != nil || len(page.Turns) != 1 || !page.HasMore || page.Turns[0].ReworkTarget == nil || *page.Turns[0].ReworkTarget != target || page.Turns[0].Prompt != feedback {
		t.Fatalf("rework timeline=%+v err=%v", page, err)
	}
	query.BeforeCursor = page.NextCursor
	older, err := timeline.ReadWorkerTimeline(f.ctx, query)
	if err != nil || len(older.Turns) != 1 || older.Turns[0].ReworkTarget != nil || older.Turns[0].AgentTurnID != string(first.start.Envelope.AgentTurnID) {
		t.Fatalf("older page=%+v err=%v", older, err)
	}
	f.post(base+"/accept", map[string]any{"schema_version": "gateway.task_command.v1", "expected_task_revision": revision2, "idempotency_key": "accept-v2"})
	assertHistory(r1)
	assertHistory(r2)
	request("GET", base+"/artifacts/"+patch.ArtifactID+"/delivery-review", nil, 404)
	if err := json.Unmarshal(request("GET", base+"/delivery-review", nil, 200), &current); err != nil || current.TaskRevision <= revision2 || current.Review == nil || current.Review.ArtifactID != r2.ArtifactID {
		t.Fatalf("completed current review=%+v err=%v", current, err)
	}
	replay, err := store.RecordDeliveryReview(f.ctx, scope, r1.DeliveryReview)
	if err != nil || !replay.RecordedAt.Equal(r1.RecordedAt) {
		t.Fatal("late receipt replay failed", err)
	}
	late := r1.DeliveryReview
	late.ReviewRunID += "-late"
	if _, err = store.RecordDeliveryReview(f.ctx, scope, late); !errors.Is(err, taskapp.ErrDeliveryReviewStale) {
		t.Fatalf("late review: %v", err)
	}
	if n := f.count(`SELECT count(*) FROM delivery_reviews WHERE task_id=$1`, task); n != 2 {
		t.Fatalf("receipt count %d", n)
	}
	t.Logf("selected %s; both frozen reports retained %d/%d findings across Accept", kind, len(r1.Findings), len(r2.Findings))
}

// Keep the mixed report + patch fixture identical to a regular delivery. The
// persisted repository revision, not the Agent or the report text, routes it.
func TestRepositoryDeliverySkipsAutomaticReportReview(t *testing.T) {
	f := newSupplementFixture(t, nil)
	task := createRuntimeRunnerTask(t, f.app.Handler(), f.pool, "repository-review", "Return a patch and a summary")
	run, cb := f.next()
	f.send(cb)
	f.finish(run, cb)
	f.settled(run)
	scope := taskapp.DeliveryReviewScope{TaskID: task, WorkspaceID: defaultWorkspaceID, Actor: taskapp.Actor{TenantID: f.app.configuration.Profile.TenantID, UserID: f.app.configuration.Profile.ActorUserID}}
	store := taskpg.NewDeliveryStore(f.pool)
	profile := strings.Repeat("a", 64)
	revision := func(id string) {
		t.Helper()
		if _, err := f.pool.Exec(f.ctx, "UPDATE tasks SET workspace_revision_id=$1 WHERE task_id=$2", id, task); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []int{40, 64} {
		revision("git-" + strings.Repeat("a", n))
		if err := store.QueueArgusReviews(f.ctx, scope, profile); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := f.pool.QueryRow(f.ctx, "SELECT count(*) FROM argus_report_review_jobs WHERE task_id=$1", task).Scan(&count); err != nil || count != 0 {
			t.Fatalf("Git revision length %d: jobs=%d err=%v", n, count, err)
		}
	}
	// Reproduce an already queued job from before the routing fix.
	revision(defaultWorkspaceRevisionID)
	if err := store.QueueArgusReviews(f.ctx, scope, profile); err != nil {
		t.Fatal(err)
	}
	revision("git-" + strings.Repeat("b", 40))
	job, ok, err := store.ClaimArgusReview(f.ctx, scope, profile, time.Minute)
	if err != nil || !ok {
		t.Fatalf("legacy job claim: %t, %v", ok, err)
	}
	if _, err := store.ArgusReviewObject(f.ctx, job); !errors.Is(err, taskapp.ErrDeliveryReviewStale) {
		t.Fatalf("unexpected automatic review input: %v", err)
	}
	review := contractsv1.DeliveryReview{SchemaVersion: contractsv1.DeliveryReviewSchemaVersion, ExpectedTaskRevision: job.TaskRevision, WorkerRunID: job.WorkerRunID, ArtifactID: job.ArtifactID, ArtifactSHA256: job.ArtifactSHA256, ReviewRunID: "review-legacy", ReviewResultSHA256: strings.Repeat("b", 64), Verdict: "passed", Findings: []contractsv1.DeliveryFinding{}}
	if err := store.FinishArgusReview(f.ctx, job, review); !errors.Is(err, taskapp.ErrDeliveryReviewStale) {
		t.Fatalf("late automatic result: %v", err)
	}
	if err := store.ReleaseArgusReview(f.ctx, job, "stale_target", true); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := f.pool.QueryRow(f.ctx, "SELECT status FROM argus_report_review_jobs WHERE task_id=$1 AND NOT EXISTS (SELECT 1 FROM delivery_reviews WHERE task_id=$1)", task).Scan(&status); err != nil || status != "superseded" {
		t.Fatalf("job status=%s err=%v", status, err)
	}
}
