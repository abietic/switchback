//go:build integration

package postgres_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	taskpostgres "github.com/abietic/switchback/internal/taskorchestration/adapter/postgres"
	taskapp "github.com/abietic/switchback/internal/taskorchestration/application"
	"github.com/abietic/switchback/internal/testsupport/postgrestest"
)

func TestReworkReplaysPreTargetReceiptOnCompletedTask(t *testing.T) {
	pool := postgrestest.Open(t)
	ctx := t.Context()
	seedContinuationTask(t, ctx, pool, time.Now().UTC())
	if _, err := pool.Exec(ctx, `UPDATE tasks SET revision=6,status='completed' WHERE task_id='task-1';
 INSERT INTO idempotency_results(tenant_id,actor_user_id,operation,idempotency_key,request_digest,resource_type,resource_id,response_status,response_body,created_at)
 VALUES('tenant-local','user-local','continue_task_with_worker','legacy','sha256:1a861d24ec0daaaf856089b993939f5a886430df7d10ba9d66cce500cac2902b','Task','task-1',202,
 '{"task_id":"task-1","status":"running","revision":4,"worker_session_id":"session-1","session_revision":5,"worker_run_id":"old-run","agent_turn_id":"old-turn","interaction_kind":"rework","event_id":"old-event"}',now())`); err != nil {
		t.Fatal(err)
	}
	service := taskapp.TaskActionService{Store: taskpostgres.NewStore(pool), IDs: &actionIDs{}, Now: time.Now}
	got, err := service.Rework(ctx, taskapp.ReworkTaskCommand{TaskID: "task-1", Actor: exactContinuationCommand().Actor, ExpectedTaskRevision: 3, IdempotencyKey: "legacy", Message: "Add the missing edge-case test."})
	if err != nil || got.Revision != 4 || got.WorkerRunID != "old-run" || got.AgentTurnID != "old-turn" || got.EventID != "old-event" {
		t.Fatalf("stored pre-target response=%+v err=%v", got, err)
	}
	var revision int
	if err = pool.QueryRow(ctx, "SELECT revision FROM tasks WHERE task_id='task-1'").Scan(&revision); err != nil || revision != 6 {
		t.Fatalf("completed revision=%d err=%v", revision, err)
	}
}

func TestConcurrentReworkReplaysSameResult(t *testing.T) {
	pool := postgrestest.Open(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	now := time.Now().UTC()
	seedContinuationTask(t, ctx, pool, now)
	config := pool.Config()
	name := fmt.Sprintf("rework-contention-%d", now.UnixNano())
	config.ConnConfig.RuntimeParams["application_name"] = name
	// The operation uses a fresh snapshot after the key lock even if a deployment
	// has a stricter default isolation level.
	config.ConnConfig.RuntimeParams["default_transaction_isolation"] = "repeatable read"
	config.MaxConns = 2
	callers, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer callers.Close()
	service := taskapp.TaskActionService{Store: taskpostgres.NewStore(callers), IDs: &actionIDs{}, Now: time.Now}
	command := taskapp.ReworkTaskCommand{TaskID: "task-1", Actor: exactContinuationCommand().Actor, ExpectedTaskRevision: 3, IdempotencyKey: "continue-replay", Message: "Add the missing edge-case test."}
	blocker, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Rollback(context.Background())
	if _, err = blocker.Exec(ctx, "SELECT task_id FROM tasks WHERE task_id='task-1' FOR UPDATE"); err != nil {
		t.Fatal(err)
	}
	type reply struct {
		result taskapp.ReworkedTask
		err    error
	}
	replies := make(chan reply, 2)
	for n := 1; n <= 2; n++ {
		go func() {
			result, err := service.Rework(ctx, command)
			replies <- reply{result: result, err: err}
		}()
		for {
			var waiting int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
WHERE datname=current_database() AND application_name=$1 AND wait_event_type='Lock'`, name).Scan(&waiting); err != nil {
				t.Fatalf("observe %d blocked calls: %v", n, err)
			}
			if waiting == n {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	if err := blocker.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	first, second := <-replies, <-replies
	if first.err != nil || second.err != nil || first.result != second.result {
		t.Fatalf("simultaneous rework: results=%+v / %+v, errors=%v / %v", first.result, second.result, first.err, second.err)
	}
	assertContinuationWriteCount(t, ctx, pool, 1)
	var digest string
	if err := pool.QueryRow(ctx, `SELECT request_digest FROM idempotency_results WHERE operation='continue_task_with_worker' AND idempotency_key=$1`, command.IdempotencyKey).Scan(&digest); err != nil || digest != "sha256:1a861d24ec0daaaf856089b993939f5a886430df7d10ba9d66cce500cac2902b" {
		t.Fatalf("legacy request digest=%s error=%v", digest, err)
	}
}
