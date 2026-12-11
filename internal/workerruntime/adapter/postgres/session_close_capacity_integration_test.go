//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/abietic/switchback/internal/platform/config"
	"github.com/abietic/switchback/internal/testsupport/postgrestest"
	worker "github.com/abietic/switchback/internal/workerruntime/adapter/postgres"
	app "github.com/abietic/switchback/internal/workerruntime/application"
)

type capacityCloseEngine struct{}

func (capacityCloseEngine) ResolveCloseEngine(_ context.Context, pinned string, _ app.RuntimeCleanupRequest) (string, error) {
	return pinned, nil
}
func (capacityCloseEngine) Cleanup(context.Context, app.RuntimeCleanupRequest) (app.RuntimeCleanupObservation, error) {
	return app.RuntimeCleanupObservation{Confirmed: true, ObservedAt: time.Now().UTC()}, nil
}

type interruptedCleanup struct{ capacityCloseEngine }

func (interruptedCleanup) Cleanup(context.Context, app.RuntimeCleanupRequest) (app.RuntimeCleanupObservation, error) {
	return app.RuntimeCleanupObservation{}, errors.New("engine unavailable")
}

func TestCloseReleasesOnlyReusableCapacityAfterConfirmedCleanup(t *testing.T) {
	for _, tc := range []struct{ profile, receipt string }{
		{config.DeepSeekYHCCodingV1, "released_yhc_coding_capacity"},
		{config.CodexSubscriptionV1, "released_subscription_capacity"},
		{config.DeepSeekYHCFirstReportV1, ""},
	} {
		t.Run(tc.profile, func(t *testing.T) {
			pool := postgrestest.Open(t)
			ctx := context.Background()
			exec := func(sql string, args ...any) {
				t.Helper()
				if _, err := pool.Exec(ctx, sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			requireReservation := func(want bool) {
				t.Helper()
				var exists bool
				if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM first_report_capacity_reservations WHERE permit_id='permit')").Scan(&exists); err != nil || exists != want {
					t.Fatalf("reservation=%v want=%v err=%v", exists, want, err)
				}
			}
			seedQueuedDispatchBarrierTask(t, pool, "task", time.Now().UTC())
			exec(`UPDATE tasks SET status='completed',task_spec_snapshot=jsonb_build_object('agent_config',jsonb_build_object('profile_id',$1::text)) WHERE task_id='task'`, tc.profile)
			exec(`INSERT INTO worker_session_continuity_quotas VALUES ('tenant-local','user-local',10,1,1,'policy',now());
INSERT INTO worker_sessions (worker_session_id,tenant_id,user_id,workspace_id,workspace_revision_id,working_copy_id,status,runtime_generation,quota_reservation_revision,idle_expires_at,absolute_expires_at,created_at,updated_at)
VALUES ('session','tenant-local','user-local','workspace-demo','rev','copy','idle',1,1,now()+interval '2 days',now()+interval '14 days',now(),now());
INSERT INTO runtime_instances(runtime_instance_id,worker_session_id,generation,runtime_type,container_id,status,image_ref,resource_profile_id,network_policy_id,control_channel_epoch,created_at)
VALUES ('runtime','session',1,'docker_container','container','active','worker','local_standard_v1','m1_public_web_restricted_v1',1,now());
UPDATE worker_sessions SET active_runtime_instance_id='runtime';
INSERT INTO runtime_control_channels(runtime_instance_id,worker_session_id,runtime_generation,channel_epoch,credential_digest,status,bound_at,updated_at)
VALUES('runtime','session',1,1,'sha256:'||repeat('a',64),'bound',now(),now());
INSERT INTO session_dispatch_permits(permit_id,worker_session_id,target_kind,target_id,session_queue_sequence,queue_revision,expected_session_revision,runtime_generation,capacity_admission_ref,status,idempotency_key,expires_at,created_at)
VALUES ('permit','session','task','task',1,1,1,1,'capacity','revoked','p',now()+interval '1 minute',now())`)
			const reservation = `INSERT INTO first_report_capacity_reservations VALUES('permit','engine','task',1,'local_standard_v1','digest',1,1,1,now(),now())`
			exec(reservation)
			cmd := app.CloseSessionCommand{TenantID: "tenant-local", ActorID: "user-local", WorkspaceID: "workspace-demo", SessionID: "session", ExpectedRevision: 1, IdempotencyKey: "close-once"}
			closer := app.CloseSessionService{Store: worker.NewRuntimeCleanupStore(pool), Engine: interruptedCleanup{}}
			pending, err := closer.Close(ctx, cmd)
			if err == nil || pending.CleanupID == "" {
				t.Fatalf("expected committed close with pending cleanup: %+v err=%v", pending, err)
			}
			requireReservation(true)
			verifyRelease := func() {
				t.Helper()
				var slots, receipts, closed int
				if err := pool.QueryRow(ctx, `SELECT reserved_count,
                    (SELECT count(*) FROM idempotency_results WHERE operation='close_worker_session'),
                    (SELECT count(*) FROM outbox_events WHERE event_type='WorkerSessionClosed.v1')
                    FROM worker_session_continuity_quotas`).Scan(&slots, &receipts, &closed); err != nil || slots != 0 || receipts != 1 || closed != 1 {
					t.Fatalf("slots=%d receipts=%d closed=%d err=%v", slots, receipts, closed, err)
				}
			}
			verifyRelease()
			closer.Engine = capacityCloseEngine{}
			result, err := closer.Close(ctx, cmd)
			verifyRelease()
			if result != pending || err != nil || result.CleanupID == "" {
				t.Fatalf("close=%+v err=%v", result, err)
			}
			requireReservation(tc.receipt == "")
			if tc.receipt == "" {
				return
			}
			var sampled string
			if err := pool.QueryRow(ctx, `SELECT cleanup_diagnostic->$1::text->>'permit_id' FROM runtime_instances WHERE runtime_instance_id='runtime'`, tc.receipt).Scan(&sampled); err != nil || sampled != "permit" {
				t.Fatalf("archived permit=%q err=%v", sampled, err)
			}
			if tc.profile != config.DeepSeekYHCCodingV1 {
				return
			}

			// Reproduce the legacy committed state: Docker cleanup was confirmed but
			// the coding-profile capacity row had never been released.
			exec(reservation)
			exec(`UPDATE runtime_instances SET cleanup_diagnostic=cleanup_diagnostic-$1::text`, tc.receipt)
			closer.Engine = nil
			bad := cmd
			bad.ExpectedRevision++
			if _, err = closer.Close(ctx, bad); err == nil {
				t.Fatal("accepted changed close revision")
			}
			bad = cmd
			bad.ActorID = "other"
			if _, err = closer.Close(ctx, bad); err == nil {
				t.Fatal("accepted different owner")
			}
			requireReservation(true)
			exec(`UPDATE first_report_capacity_reservations SET engine_id='other'`)
			if _, err = closer.Close(ctx, cmd); err != nil {
				t.Fatal(err)
			}
			requireReservation(true)
			exec(`UPDATE first_report_capacity_reservations SET engine_id='engine'; UPDATE session_dispatch_permits SET target_id='other'`)
			if _, err = closer.Close(ctx, cmd); err != nil {
				t.Fatal(err)
			}
			requireReservation(true)
			exec(`UPDATE session_dispatch_permits SET target_id='task'`)
			for range 2 {
				got, err := closer.Close(ctx, cmd)
				if err != nil || got != result {
					t.Fatalf("replay=%+v err=%v", got, err)
				}
				requireReservation(false)
			}
		})
	}
}
