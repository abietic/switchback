//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/abietic/switchback/internal/platform/config"
	taskpostgres "github.com/abietic/switchback/internal/taskorchestration/adapter/postgres"
	taskapp "github.com/abietic/switchback/internal/taskorchestration/application"
	"github.com/abietic/switchback/internal/testsupport/postgrestest"
	workerapp "github.com/abietic/switchback/internal/workerruntime/application"
)

func TestSubscriptionSlotsShareOnlyAcrossOwnersAndWithinBudget(t *testing.T) {
	for _, tc := range []struct {
		name  string
		slots int
		cpus  int64
		want  int
	}{
		{"default", 0, 8, 1}, {"two_slots", 2, 8, 2}, {"one_worker_budget", 2, 4, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := postgrestest.Open(t)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			seedTask(t, pool, "a1")
			_, err := pool.Exec(ctx, `
INSERT INTO tasks (task_id,tenant_id,initiator_user_id,workspace_id,workspace_revision_id,
 task_spec_snapshot,task_spec_digest,creation_intent_id,status,acceptance_mode,revision,created_at,updated_at)
SELECT id,tenant_id,initiator_user_id,workspace_id,workspace_revision_id,task_spec_snapshot,task_spec_digest,creation_intent_id,status,acceptance_mode,revision,created_at,updated_at
FROM tasks CROSS JOIN unnest(ARRAY['b1','a2','c1']) id WHERE task_id='a1';
UPDATE tasks SET initiator_user_id=left(task_id,1),worker_session_id=task_id,session_queue_sequence=1,
 task_spec_snapshot=jsonb_build_object('agent_config',jsonb_build_object('profile_id','codex-native-subscription-v1'));
INSERT INTO worker_sessions(worker_session_id,tenant_id,user_id,workspace_id,workspace_revision_id,working_copy_id,status,
 session_revision,runtime_generation,quota_reservation_revision,idle_expires_at,absolute_expires_at,created_at,updated_at)
SELECT task_id,tenant_id,initiator_user_id,workspace_id,workspace_revision_id,'copy-'||task_id,'allocating',1,0,1,now()+interval '2 days',now()+interval '14 days',now(),now() FROM tasks;
INSERT INTO session_task_queue_entries(queue_entry_id,worker_session_id,task_id,session_queue_sequence,queue_revision,expected_session_revision,status,idempotency_key,enqueued_at)
SELECT 'queue-'||task_id,task_id,task_id,1,1,1,'pending','enqueue-'||task_id,now() FROM tasks`)
			if err != nil {
				t.Fatal(err)
			}
			var now time.Time
			if err = pool.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&now); err != nil {
				t.Fatal(err)
			}
			issue := func(id string) error {
				_, err := taskpostgres.NewStore(pool).IssueTaskPermit(ctx, taskapp.IssueTaskPermitRecord{PermitID: "permit-" + id, Now: now, ExpiresAt: now.Add(time.Minute),
					Command: taskapp.IssueTaskPermitCommand{TenantID: "tenant-local", UserID: id[:1], WorkerSessionID: id, RuntimeGeneration: 1, IdempotencyKey: "dispatch-" + id,
						FirstReportCapacity: &workerapp.FirstReportCapacityEvidence{SubscriptionSlots: tc.slots, EngineID: "engine", ObservedAt: now, AvailableNanoCPUs: tc.cpus * 1000000000, AvailableMemoryBytes: 16 << 30, AvailableStorageBytes: 40 << 30}}})
				return err
			}
			if err := issue("a1"); err != nil {
				t.Fatal(err)
			}
			if err := issue("a2"); !errors.Is(err, workerapp.ErrFirstReportCapacityUnavailable) {
				t.Fatalf("second Task for owner A: %v", err)
			}
			results := make(chan error, 2)
			for _, id := range []string{"b1", "c1"} {
				go func() { results <- issue(id) }()
			}
			for range 2 {
				if err := <-results; err != nil && !errors.Is(err, workerapp.ErrFirstReportCapacityUnavailable) {
					t.Fatal(err)
				}
			}
			if err := issue("a1"); err != nil {
				t.Fatalf("idempotent replay: %v", err)
			}
			var slots, owners, permits int
			if err := pool.QueryRow(ctx, `SELECT count(DISTINCT slot),count(DISTINCT t.initiator_user_id),(SELECT count(*) FROM session_dispatch_permits) FROM first_report_capacity_reservations r JOIN tasks t USING(task_id) WHERE t.task_spec_snapshot #>> '{agent_config,profile_id}'=$1`, config.CodexSubscriptionV1).Scan(&slots, &owners, &permits); err != nil || slots != tc.want || owners != tc.want || permits != tc.want {
				t.Fatalf("slots=%d users=%d permits=%d want=%d err=%v", slots, owners, permits, tc.want, err)
			}
		})
	}
}
