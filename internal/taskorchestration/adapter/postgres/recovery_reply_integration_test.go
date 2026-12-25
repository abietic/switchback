//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	platformpostgres "github.com/abietic/switchback/internal/platform/postgres"
	taskpostgres "github.com/abietic/switchback/internal/taskorchestration/adapter/postgres"
	taskapp "github.com/abietic/switchback/internal/taskorchestration/application"
	"github.com/abietic/switchback/internal/testsupport/postgrestest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func recoveredTask(t *testing.T) (*pgxpool.Pool, taskapp.TaskActionService) {
	t.Helper()
	pool := postgrestest.Open(t)
	now := time.Now().UTC().Truncate(time.Second)
	seedContinuationTask(t, context.Background(), pool, now)
	_, err := pool.Exec(context.Background(), `
UPDATE tasks SET status='waiting_user',waiting_reason='{"code":"recovery_continuity_unproven"}';
UPDATE worker_sessions SET status='waiting_user',active_worker_run_id='run-1',
 active_runtime_instance_id='runtime-2',runtime_generation=2;
UPDATE worker_runs SET status='waiting_user',terminal_at=NULL,agent_profile_id='deepseek-codex-first-report-v1';
UPDATE agent_turns SET status='failed',terminal_reason='recovery_continuity_unproven';
UPDATE runtime_instances SET status='terminated',ended_at=started_at;
INSERT INTO runtime_instances
 (runtime_instance_id,worker_session_id,worker_run_id,generation,runtime_type,container_id,status,
  image_ref,resource_profile_id,network_policy_id,control_channel_epoch,revision,created_at,started_at)
SELECT 'runtime-2',worker_session_id,worker_run_id,2,runtime_type,'container-2','active',
 image_ref,resource_profile_id,network_policy_id,3,1,created_at,started_at FROM runtime_instances;
INSERT INTO runtime_recovery_incidents
 (incident_id,tenant_id,worker_session_id,worker_run_id,agent_turn_id,failed_runtime_instance_id,
 failed_generation,failed_channel_epoch,trigger,phase,previous_session_status,attempt_count,
 replacement_runtime_instance_id,replacement_generation,replacement_channel_epoch,fence_status,
 mount_fence_token,continuity_status,evidence_ref,evidence_at,outcome,outcome_reason,opened_at,updated_at,closed_at)
VALUES ('incident','tenant-local','session-1','run-1','turn-1','runtime-1',1,1,'container_exit',
 'recovered','running',1,'runtime-2',2,3,'confirmed',1,'unproven','local',now(),'recovered',
 'recovery_continuity_unproven',now(),now(),now());
INSERT INTO runtime_control_channels
 (runtime_instance_id,worker_session_id,runtime_generation,channel_epoch,credential_digest,
 process_nonce,stream_attempt,owner_id,owner_fence,status,bound_at,claimed_at,updated_at)
VALUES ('runtime-2','session-1',2,3,'sha256:'||repeat('a',64),'process',1,'backend',1,'connected',now(),now(),now());`)
	if err != nil {
		t.Fatal(err)
	}
	return pool, taskapp.TaskActionService{Store: taskpostgres.NewStore(pool), IDs: &actionIDs{}, Now: func() time.Time { return now.Add(time.Minute) }}
}

func TestRecoveredReplyReusesRunExactlyOnce(t *testing.T) {
	ctx := context.Background()
	pool, service := recoveredTask(t)
	cmd := exactContinuationCommand()
	type outcome struct {
		result taskapp.ContinuedTask
		err    error
	}
	var replies [4]outcome
	var wg sync.WaitGroup
	for i := range replies {
		wg.Go(func() { replies[i].result, replies[i].err = service.ContinueTaskWithWorker(ctx, cmd) })
	}
	wg.Wait()
	first := replies[0].result
	for _, r := range replies {
		if r.err != nil || r.result != first {
			t.Fatalf("reply %+v, error %v", r.result, r.err)
		}
	}
	if first.WorkerRunID != "run-1" || first.AgentTurnID == "turn-1" || first.Revision != 4 || first.SessionRevision != 5 || first.Status != "running" {
		t.Fatalf("result %+v", first)
	}
	var ok bool
	err := pool.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM worker_runs)=1 AND (SELECT count(*) FROM agent_turns)=2
 AND (SELECT count(*) FROM worker_runs WHERE status='running' AND revision=4)=1
 AND EXISTS(SELECT FROM tasks WHERE status='running' AND current_worker_run_id='run-1' AND waiting_reason IS NULL)
 AND EXISTS(SELECT FROM worker_sessions WHERE status='running' AND active_worker_run_id='run-1'
  AND runtime_generation=2 AND quota_reservation_revision=1)
 AND EXISTS(SELECT FROM agent_turns WHERE agent_turn_id='turn-1' AND status='failed' AND revision=2)
 AND EXISTS(SELECT FROM agent_turns WHERE agent_turn_id=$1 AND worker_run_id='run-1' AND status='delivered'
  AND agent_session_id='codex-session-real-1' AND content->>'text'=$2 AND deadline_at=started_at+interval '24 hours')
 AND (SELECT count(*) FROM scheduled_commands WHERE command_type='agent_turn_deadline' AND target_id=$1)=1
 AND (SELECT count(*) FROM task_transitions WHERE from_state='waiting_user' AND to_state='running')=1
 AND (SELECT count(*) FROM outbox_events WHERE event_type='TaskContinuationStarted.v1')=1
 AND (SELECT count(*) FROM idempotency_results)=1`, first.AgentTurnID, cmd.Message).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("continuation invariants: %v %v", ok, err)
	}
	changed := cmd
	changed.Message += " again"
	if _, err := service.ContinueTaskWithWorker(ctx, changed); !errors.Is(err, taskapp.ErrIdempotencyConflict) {
		t.Fatalf("changed message: %v", err)
	}
	cmd.IdempotencyKey = "another"
	if _, err := service.ContinueTaskWithWorker(ctx, cmd); !errors.Is(err, platformpostgres.ErrRevisionConflict) {
		t.Fatalf("stale reply: %v", err)
	}
}

func TestRecoveredReplyRejectsUnrelatedWaitAndRollsBack(t *testing.T) {
	ctx := context.Background()
	pool, s := recoveredTask(t)
	cmd := exactContinuationCommand()
	reject := func(c taskapp.ContinueTaskWithWorkerCommand) {
		t.Helper()
		if _, err := s.ContinueTaskWithWorker(ctx, c); !errors.Is(err, platformpostgres.ErrRevisionConflict) {
			t.Fatalf("unsafe reply: %v", err)
		}
	}
	bad := cmd
	bad.InteractionKind = taskapp.TaskContinuationRework
	reject(bad)
	bad = cmd
	bad.PreviousAgentTurnID = "other"
	reject(bad)
	bad = cmd
	bad.ExpectedRunRevision--
	reject(bad)
	bad = cmd
	bad.Actor.UserID = "other"
	if _, err := s.ContinueTaskWithWorker(ctx, bad); !errors.Is(err, platformpostgres.ErrNotFound) {
		t.Fatalf("non-owner: %v", err)
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE tasks SET waiting_reason='{\"code\":\"agent_error\"}'")
	reject(cmd)
	exec("UPDATE tasks SET waiting_reason='{\"code\":\"recovery_continuity_unproven\"}'; UPDATE runtime_recovery_incidents SET agent_turn_id=NULL")
	reject(cmd)
	exec("UPDATE runtime_recovery_incidents SET agent_turn_id='turn-1'; UPDATE runtime_control_channels SET status='disconnected',disconnected_at=now()")
	reject(cmd)
	exec("UPDATE runtime_control_channels SET status='connected',disconnected_at=NULL; UPDATE worker_sessions SET absolute_expires_at=created_at+interval '1 second'")
	reject(cmd)
	exec("UPDATE worker_sessions SET absolute_expires_at=created_at+interval '14 days'; DELETE FROM scheduled_commands")
	if _, err := s.ContinueTaskWithWorker(ctx, cmd); err == nil {
		t.Fatal("missing idle command must roll back")
	}
	var ok bool
	err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM agent_turns)=1
 AND (SELECT status FROM worker_runs)='waiting_user' AND (SELECT revision FROM worker_runs)=3
 AND (SELECT status FROM worker_sessions)='waiting_user' AND (SELECT status FROM tasks)='waiting_user'
 AND NOT EXISTS(SELECT FROM scheduled_commands) AND NOT EXISTS(SELECT FROM task_transitions)
 AND NOT EXISTS(SELECT FROM outbox_events) AND NOT EXISTS(SELECT FROM idempotency_results)`).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("rollback: %v %v", ok, err)
	}
}

func TestRecoveredReplyCompetingKeysHaveOneWinner(t *testing.T) {
	ctx := context.Background()
	pool, service := recoveredTask(t)
	commands := [2]taskapp.ContinueTaskWithWorkerCommand{exactContinuationCommand(), exactContinuationCommand()}
	commands[1].IdempotencyKey = "concurrent-reply"
	commands[1].Message = "Different next step"
	var results [2]taskapp.ContinuedTask
	var errs [2]error
	var wg sync.WaitGroup
	for i := range commands {
		wg.Go(func() { results[i], errs[i] = service.ContinueTaskWithWorker(ctx, commands[i]) })
	}
	wg.Wait()
	winner := 0
	if errs[0] != nil {
		winner = 1
	}
	if errs[winner] != nil || !errors.Is(errs[1-winner], platformpostgres.ErrRevisionConflict) {
		t.Fatalf("expected one winner and one stale target, got %v", errs)
	}
	replay, err := service.ContinueTaskWithWorker(ctx, commands[winner])
	if err != nil || replay != results[winner] || replay.WorkerRunID != "run-1" {
		t.Fatalf("lost response replay: %+v, %v", replay, err)
	}
	var text string
	if err := pool.QueryRow(ctx, `SELECT content->>'text' FROM agent_turns WHERE status='delivered'
 AND agent_turn_id=$1 AND (SELECT count(*) FROM agent_turns)=2
 AND (SELECT count(*) FROM task_transitions)=1 AND (SELECT count(*) FROM outbox_events)=1
 AND (SELECT count(*) FROM idempotency_results)=1`, replay.AgentTurnID).Scan(&text); err != nil || text != commands[winner].Message {
		t.Fatalf("winner prompt: %q, error: %v", text, err)
	}
}
