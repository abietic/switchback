package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	contractsv1 "github.com/abietic/switchback/internal/contracts/v1"
	platform "github.com/abietic/switchback/internal/platform/postgres"
	app "github.com/abietic/switchback/internal/workerruntime/application"
	"github.com/jackc/pgx/v5"
)

func readCloseTarget(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, c app.CloseSessionCommand) (app.SessionCloseTarget, error) {
	const query = `SELECT s.status,s.session_revision,
 (s.active_worker_run_id IS NOT NULL OR s.bound_task_id IS NOT NULL OR
 (reservation.engine_id IS NOT NULL AND r.docker_engine_id IS NOT NULL AND reservation.engine_id<>r.docker_engine_id) OR
 EXISTS (SELECT 1 FROM session_task_queue_entries WHERE worker_session_id=s.worker_session_id AND status IN ('pending','permit_issued')) OR
 EXISTS (SELECT 1 FROM session_dispatch_permits WHERE worker_session_id=s.worker_session_id AND status='active' AND expires_at>statement_timestamp()) OR
 EXISTS (SELECT 1 FROM tasks WHERE (worker_session_id=s.worker_session_id OR (worker_session_id IS NULL AND requested_worker_session_id=s.worker_session_id)) AND status NOT IN ('completed','failed','cancelled')) OR
 EXISTS (SELECT 1 FROM worker_runs WHERE worker_session_id=s.worker_session_id AND status IN ('starting','running','waiting_user'))),
 COALESCE(s.active_runtime_instance_id,''),COALESCE(r.container_id,''),COALESCE(r.generation,0),
 COALESCE(reservation.engine_id,r.docker_engine_id,''),
 COALESCE((SELECT i.cleanup_diagnostic->>'scheduled_command_id'
   FROM runtime_instances i
   WHERE s.status='lost' AND s.active_runtime_instance_id IS NULL AND i.worker_session_id=s.worker_session_id
     AND i.generation=s.runtime_generation AND i.status='terminated' AND i.cleanup_confirmed
     AND i.cleanup_diagnostic->>'status'='confirmed' AND i.cleanup_diagnostic->>'fence_status'='confirmed'
     AND i.loss_diagnostic->>'idempotency_key' IN (
       'live-loss/' || i.runtime_instance_id || '/' || i.generation::text,
       'backend-restart/' || i.runtime_instance_id || '/' || i.generation::text,
       'startup-failed/' || i.runtime_instance_id)
     AND i.cleanup_diagnostic->>'engine_id'=i.docker_engine_id
     AND (reservation.engine_id IS NULL OR i.cleanup_diagnostic->>'engine_id'=reservation.engine_id)
     AND NOT EXISTS (SELECT 1 FROM worker_turn_settlements x WHERE x.worker_session_id=s.worker_session_id AND x.phase<>'completed')
     AND NOT EXISTS (SELECT 1 FROM runtime_recovery_incidents x WHERE x.worker_session_id=s.worker_session_id AND x.phase NOT IN ('recovered','exhausted'))),'')
 FROM worker_sessions s LEFT JOIN runtime_instances r ON r.runtime_instance_id=s.active_runtime_instance_id AND r.worker_session_id=s.worker_session_id
 LEFT JOIN LATERAL (SELECT (SELECT fr.engine_id FROM first_report_capacity_reservations fr JOIN session_dispatch_permits p USING(permit_id)
 WHERE p.worker_session_id=s.worker_session_id) AS engine_id) reservation ON true
 WHERE s.tenant_id=$1 AND s.user_id=$2 AND s.workspace_id=$3 AND s.worker_session_id=$4`
	var t app.SessionCloseTarget
	err := q.QueryRow(ctx, query, c.TenantID, c.ActorID, c.WorkspaceID, c.SessionID).Scan(&t.Status, &t.Revision, &t.Busy, &t.Runtime.RuntimeInstanceID, &t.Runtime.ExpectedContainerID, &t.Runtime.Generation, &t.PinnedEngine, &t.ConfirmedLossCleanupID)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, app.ErrCloseTargetUnavailable
	}
	return t, err
}

func (store *RuntimeCleanupStore) ReadCloseTarget(ctx context.Context, c app.CloseSessionCommand) (app.SessionCloseTarget, error) {
	return readCloseTarget(ctx, store.pool, c)
}

func (store *RuntimeCleanupStore) CommitSessionClose(ctx context.Context, c app.CloseSessionCommand, target app.SessionCloseTarget, digest, engineID string) (app.CloseSessionResult, error) {
	var result app.CloseSessionResult
	err := platform.InTransaction(ctx, store.pool, func(tx platform.Tx) error {
		// Queue insertion and dispatch also lock the Session. Take that lock before
		// taking the READ COMMITTED snapshot of its queue and permits.
		var locked string
		if err := tx.QueryRow(ctx, `SELECT worker_session_id FROM worker_sessions WHERE worker_session_id=$1 AND tenant_id=$2 AND user_id=$3 AND workspace_id=$4 FOR UPDATE`, c.SessionID, c.TenantID, c.ActorID, c.WorkspaceID).Scan(&locked); err != nil {
			return err
		}
		actual, err := readCloseTarget(ctx, tx, c)
		if err != nil {
			return err
		}
		var saved string
		err = tx.QueryRow(ctx, `SELECT request_digest,response_body FROM idempotency_results WHERE tenant_id=$1 AND actor_user_id=$2 AND operation='close_worker_session' AND idempotency_key=$3`, c.TenantID, c.ActorID, c.IdempotencyKey).Scan(&saved, &result)
		if err == nil {
			if saved != digest {
				return app.ErrCloseKeyConflict
			}
			if result.CleanupID != "" {
				return releaseClosedSessionCapacity(ctx, tx, c.SessionID, result.CleanupID)
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		if err = actual.Check(c.ExpectedRevision); err != nil {
			return err
		}
		if actual.Runtime.RuntimeInstanceID != "" && (engineID == "" || (actual.PinnedEngine != "" && actual.PinnedEngine != engineID)) {
			return fmt.Errorf("runtime owner engine mismatch")
		}
		if actual.Runtime != target.Runtime || actual.PinnedEngine != target.PinnedEngine || actual.ConfirmedLossCleanupID != target.ConfirmedLossCleanupID {
			return app.ErrCloseStale
		}
		result, err = commitCloseSession(ctx, tx, c, actual, digest, engineID)
		return err
	})
	if err != nil {
		return app.CloseSessionResult{}, err
	}
	return result, nil
}

func commitCloseSession(ctx context.Context, tx platform.Tx, c app.CloseSessionCommand, t app.SessionCloseTarget, digest, engineID string) (app.CloseSessionResult, error) {
	now := time.Now().UTC()
	result := app.CloseSessionResult{SessionID: c.SessionID, ClosedRevision: t.Revision + 1}
	var cleanup app.BeginRuntimeCleanupRecord
	if t.Runtime.RuntimeInstanceID != "" {
		var revision, epoch uint64
		if err := tx.QueryRow(ctx, `SELECT revision,control_channel_epoch FROM runtime_instances WHERE runtime_instance_id=$1 AND worker_session_id=$2 AND generation=$3 AND container_id=$4 AND status='active' FOR UPDATE`, t.Runtime.RuntimeInstanceID, c.SessionID, t.Runtime.Generation, t.Runtime.ExpectedContainerID).Scan(&revision, &epoch); err != nil {
			return result, err
		}
		identity := runtimeControlIdentity{workerSessionID: c.SessionID, runtimeID: t.Runtime.RuntimeInstanceID, generation: t.Runtime.Generation, channelEpoch: epoch}
		state, err := lockFenceRuntimeControlChannel(ctx, tx, identity)
		if err != nil {
			return result, err
		}
		if _, err = fenceRuntimeControlChannelLocked(ctx, tx, state, app.FenceRuntimeControlChannelCommand{
			WorkerSessionID:   c.SessionID,
			RuntimeInstanceID: identity.runtimeID,
			RuntimeGeneration: identity.generation,
			ChannelEpoch:      epoch}, now); err != nil {
			return result, err
		}
		result.CleanupID = "session-close-cleanup-" + strings.TrimPrefix(digest, "sha256:")
		cleanup = app.BeginRuntimeCleanupRecord{
			ScheduledCommandID: result.CleanupID,
			Now:                now,
			RetryAt:            now.Add(30 * time.Second),
			Command: app.BeginRuntimeCleanupCommand{
				TenantID:                c.TenantID,
				WorkerSessionID:         c.SessionID,
				RuntimeInstanceID:       identity.runtimeID,
				RuntimeGeneration:       identity.generation,
				ExpectedSessionRevision: result.ClosedRevision,
				ExpectedRuntimeRevision: revision,
				ExpectedContainerID:     t.Runtime.ExpectedContainerID,
				EngineID:                engineID,
				IdempotencyKey:          result.CleanupID,
			},
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE worker_sessions SET status='closed',session_revision=session_revision+1,terminal_at=$2,terminal_reason='owner_closed',updated_at=$2 WHERE worker_session_id=$1`, c.SessionID, now); err != nil {
		return result, err
	}
	if t.ConfirmedLossCleanupID != "" {
		if err := releaseClosedSessionCapacity(ctx, tx, c.SessionID, t.ConfirmedLossCleanupID); err != nil {
			return result, err
		}
	}
	if err := releaseContinuitySlot(ctx, tx, lifecycleSession{TenantID: c.TenantID, UserID: c.ActorID}, now); err != nil {
		return result, err
	}
	if _, err := tx.Exec(ctx, `UPDATE scheduled_commands SET status='cancelled',lease_owner=NULL,lease_expires_at=NULL,updated_at=$3 WHERE tenant_id=$1 AND target_type='WorkerSession' AND target_id=$2 AND command_type IN ('worker_session_idle_expiry','worker_session_absolute_expiry') AND status IN ('leased','pending')`, c.TenantID, c.SessionID, now); err != nil {
		return result, err
	}
	if result.CleanupID == "" {
		if _, err := tx.Exec(ctx, `UPDATE session_dispatch_permits SET status='revoked' WHERE worker_session_id=$1 AND status='active'`, c.SessionID); err != nil {
			return result, err
		}
	} else {
		if _, err := beginRuntimeCleanup(ctx, tx, cleanup); err != nil {
			return result, err
		}
	}
	if err := appendSessionCloseEvent(ctx, tx, c.TenantID, c.SessionID, c.IdempotencyKey, "WorkerSessionClosed.v1", result.ClosedRevision, now); err != nil {
		return result, err
	}
	_, err := tx.Exec(ctx, `INSERT INTO idempotency_results(tenant_id,actor_user_id,operation,idempotency_key,request_digest,resource_type,resource_id,response_status,response_body,created_at)
 VALUES($1,$2,'close_worker_session',$3,$4,'WorkerSession',$5,200,$6,$7)`, c.TenantID, c.ActorID, c.IdempotencyKey, digest, c.SessionID, result, now)
	return result, err
}

func appendSessionCloseEvent(ctx context.Context, tx platform.Tx, tenantID, sessionID, commandKey, eventType string, revision uint64, now time.Time) error {
	stream := platform.OwnerStream{StreamID: "worker-session/" + sessionID, OwnerContext: "worker-runtime", AggregateType: "WorkerSession", AggregateID: sessionID}
	seq, err := (platform.OwnerStreamRepository{}).Next(ctx, tx, stream)
	if err != nil {
		return err
	}
	id := fmt.Sprintf("worker-session-close-%s-%d", sessionID, seq)
	payload, err := json.Marshal(map[string]any{"worker_session_id": sessionID, "session_revision": revision})
	if err != nil {
		return err
	}
	event := contractsv1.IntegrationEvent{
		EventID:         id,
		SchemaVersion:   contractsv1.IntegrationEventSchemaVersion,
		EventType:       eventType,
		ProducerContext: stream.OwnerContext,
		StreamID:        stream.StreamID,
		Sequence:        seq,
		TenantID:        tenantID,
		AggregateType:   stream.AggregateType,
		AggregateID:     sessionID,
		TraceID:         stream.StreamID,
		CorrelationID:   commandKey,
		CausationID:     commandKey,
		IdempotencyKey:  id,
		Visibility:      "internal",
		Payload:         payload,
		OccurredAt:      now,
	}
	if err := event.Validate(); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO outbox_events(event_id,schema_version,event_type,producer_context,stream_id,sequence,tenant_id,aggregate_type,aggregate_id,trace_id,correlation_id,causation_id,idempotency_key,visibility,payload,occurred_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`, event.EventID, event.SchemaVersion, event.EventType, event.ProducerContext, event.StreamID, event.Sequence, event.TenantID, event.AggregateType, event.AggregateID, event.TraceID, event.CorrelationID, event.CausationID, event.IdempotencyKey, event.Visibility, event.Payload, event.OccurredAt)
	return err
}

func (store *RuntimeCleanupStore) ReadCloseCleanup(ctx context.Context, id string) (app.RuntimeCleanupLease, bool, error) {
	var lease app.RuntimeCleanupLease
	var done bool
	err := store.pool.QueryRow(ctx, `SELECT sc.payload,r.status='terminated' AND r.cleanup_confirmed AND s.active_runtime_instance_id IS DISTINCT FROM r.runtime_instance_id
 FROM scheduled_commands sc JOIN runtime_instances r ON r.runtime_instance_id=sc.target_id JOIN worker_sessions s ON s.worker_session_id=r.worker_session_id
 WHERE scheduled_command_id=$1 AND command_type='runtime_cleanup_reconcile'`, id).Scan(&lease, &done)
	return lease, done, err
}
