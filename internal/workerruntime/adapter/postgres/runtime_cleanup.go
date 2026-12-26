package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/abietic/switchback/internal/platform/config"
	platformpostgres "github.com/abietic/switchback/internal/platform/postgres"
	"github.com/abietic/switchback/internal/workerruntime/application"
)

type RuntimeCleanupStore struct {
	pool *pgxpool.Pool
}

func NewRuntimeCleanupStore(pool *pgxpool.Pool) *RuntimeCleanupStore {
	return &RuntimeCleanupStore{pool: pool}
}

// RuntimeOwnerEngine reconciles the activation receipt with any capacity
// reservation. A legacy runtime may have only the latter, or neither.
func RuntimeOwnerEngine(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, sessionID, runtimeID string) (string, error) {
	var active, reserved string
	if err := q.QueryRow(ctx, `SELECT COALESCE(i.docker_engine_id,''),COALESCE((
 SELECT fr.engine_id FROM first_report_capacity_reservations fr JOIN session_dispatch_permits p USING(permit_id)
 WHERE p.worker_session_id=i.worker_session_id),'')
 FROM runtime_instances i WHERE i.worker_session_id=$1 AND i.runtime_instance_id=$2`, sessionID, runtimeID).Scan(&active, &reserved); err != nil {
		return "", err
	}
	if active == "" {
		return reserved, nil
	}
	if reserved != "" && reserved != active {
		return "", fmt.Errorf("Runtime Engine and capacity reservation disagree")
	}
	return active, nil
}

func (store *RuntimeCleanupStore) BeginRuntimeCleanup(
	ctx context.Context,
	record application.BeginRuntimeCleanupRecord,
) (application.RuntimeCleanupLease, error) {
	var lease application.RuntimeCleanupLease
	err := platformpostgres.InTransaction(ctx, store.pool, func(tx platformpostgres.Tx) error {
		var err error
		lease, err = beginRuntimeCleanup(ctx, tx, record)
		return err
	})
	return lease, err
}

func beginRuntimeCleanup(ctx context.Context, tx platformpostgres.Tx, record application.BeginRuntimeCleanupRecord) (application.RuntimeCleanupLease, error) {
	var lease application.RuntimeCleanupLease
	row, err := lockCleanupRuntime(ctx, tx, record.Command.WorkerSessionID, record.Command.RuntimeInstanceID)
	if err != nil {
		return lease, err
	}
	if row.RuntimeStatus == "draining" {
		var diagnostic cleanupDiagnostic
		if err := json.Unmarshal(row.CleanupDiagnostic, &diagnostic); err != nil {
			return lease, fmt.Errorf("decode pending Runtime cleanup: %w", err)
		}
		if diagnostic.IdempotencyKey != record.Command.IdempotencyKey {
			return lease, ErrRuntimeLossConflict
		}
		lease = cleanupLease(row, diagnostic.ScheduledCommandID, record.Command.IdempotencyKey)
		lease.EngineID = diagnostic.EngineID
		return lease, nil
	}
	recoveryCleanupAllowed := false
	if row.SessionStatus == "waiting_user" {
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (
  SELECT 1
  FROM runtime_recovery_incidents incident
  WHERE incident.worker_session_id=$1
    AND incident.phase='exhausted'
    AND (incident.failed_runtime_instance_id=$2
      OR incident.replacement_runtime_instance_id=$2)
)`,
			record.Command.WorkerSessionID,
			record.Command.RuntimeInstanceID,
		).Scan(&recoveryCleanupAllowed); err != nil {
			return lease, fmt.Errorf("verify exhausted recovery cleanup authority: %w", err)
		}
	}
	if row.TenantID != record.Command.TenantID ||
		row.SessionRevision != record.Command.ExpectedSessionRevision ||
		row.RuntimeRevision != record.Command.ExpectedRuntimeRevision ||
		row.RuntimeGeneration != record.Command.RuntimeGeneration ||
		row.ContainerID != record.Command.ExpectedContainerID ||
		row.ActiveRuntimeInstanceID != record.Command.RuntimeInstanceID ||
		(row.SessionStatus != "lost" && row.SessionStatus != "closed" &&
			row.SessionStatus != "expired" && !recoveryCleanupAllowed) ||
		(row.RuntimeStatus != "active" && row.RuntimeStatus != "lost" && row.RuntimeStatus != "starting") {
		return lease, platformpostgres.ErrRevisionConflict
	}
	if row.SessionStatus == "lost" {
		// Carry the original admission's Engine through cleanup and all
		// retries. An absent container on a different Engine proves nothing.
		pinned, err := RuntimeOwnerEngine(ctx, tx, row.WorkerSessionID, row.RuntimeInstanceID)
		if err != nil {
			return lease, err
		}
		if pinned != "" {
			if record.Command.EngineID != "" && pinned != record.Command.EngineID {
				return lease, platformpostgres.ErrRevisionConflict
			}
			record.Command.EngineID = pinned
		}
	}
	diagnostic := cleanupDiagnostic{
		Status: "pending", EngineID: record.Command.EngineID, IdempotencyKey: record.Command.IdempotencyKey,
		ScheduledCommandID: record.ScheduledCommandID,
	}
	diagnosticJSON, _ := json.Marshal(diagnostic)
	var runtimeRevision uint64
	if err := tx.QueryRow(ctx, `
UPDATE runtime_instances
SET status='draining',cleanup_confirmed=false,cleanup_diagnostic=$2,
    revision=revision+1,ended_at=NULL
WHERE runtime_instance_id=$1 AND revision=$3
RETURNING revision`, record.Command.RuntimeInstanceID, diagnosticJSON,
		record.Command.ExpectedRuntimeRevision).Scan(&runtimeRevision); err != nil {
		return lease, fmt.Errorf("begin Runtime cleanup: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE session_dispatch_permits
SET status='revoked' WHERE worker_session_id=$1 AND status='active'`,
		record.Command.WorkerSessionID); err != nil {
		return lease, fmt.Errorf("revoke cleanup dispatch permits: %w", err)
	}
	lease = application.RuntimeCleanupLease{
		EngineID: record.Command.EngineID, TenantID: record.Command.TenantID, WorkerSessionID: record.Command.WorkerSessionID,
		RuntimeInstanceID:       record.Command.RuntimeInstanceID,
		ExpectedContainerID:     record.Command.ExpectedContainerID,
		RuntimeGeneration:       record.Command.RuntimeGeneration,
		ExpectedSessionRevision: record.Command.ExpectedSessionRevision,
		ExpectedRuntimeRevision: runtimeRevision,
		ScheduledCommandID:      record.ScheduledCommandID,
		IdempotencyKey:          record.Command.IdempotencyKey,
	}
	payload, _ := json.Marshal(lease)
	if _, err := tx.Exec(ctx, `
INSERT INTO scheduled_commands
  (scheduled_command_id,tenant_id,command_type,target_type,target_id,expected_revision,payload,
   due_at,status,idempotency_key,created_at,updated_at)
VALUES ($1,$2,'runtime_cleanup_reconcile','RuntimeInstance',$3,$4,$5,$6,'pending',$7,$8,$8)`,
		record.ScheduledCommandID, record.Command.TenantID, record.Command.RuntimeInstanceID,
		runtimeRevision, payload, record.RetryAt, record.Command.IdempotencyKey, record.Now); err != nil {
		return lease, fmt.Errorf("schedule Runtime cleanup reconciliation: %w", err)
	}
	return lease, nil
}

func (store *RuntimeCleanupStore) FinishRuntimeCleanup(
	ctx context.Context,
	record application.FinishRuntimeCleanupRecord,
) (application.RuntimeCleanupResult, error) {
	var result application.RuntimeCleanupResult
	err := platformpostgres.InTransaction(ctx, store.pool, func(tx platformpostgres.Tx) error {
		row, err := lockCleanupRuntime(ctx, tx, record.Lease.WorkerSessionID, record.Lease.RuntimeInstanceID)
		if err != nil {
			return err
		}
		if row.TenantID != record.Lease.TenantID || row.RuntimeStatus != "draining" ||
			row.RuntimeRevision != record.Lease.ExpectedRuntimeRevision ||
			row.RuntimeGeneration != record.Lease.RuntimeGeneration ||
			row.ContainerID != record.Lease.ExpectedContainerID {
			return platformpostgres.ErrRevisionConflict
		}
		var pending cleanupDiagnostic
		if err := json.Unmarshal(row.CleanupDiagnostic, &pending); err != nil ||
			pending.IdempotencyKey != record.Lease.IdempotencyKey || pending.EngineID != record.Lease.EngineID ||
			pending.ScheduledCommandID != record.Lease.ScheduledCommandID {
			return platformpostgres.ErrRevisionConflict
		}
		if row.SessionRevision != record.Lease.ExpectedSessionRevision {
			if err := revalidateCancelledLossCleanup(ctx, tx, row, record.Lease); err != nil {
				return err
			}
			record.Lease.ExpectedSessionRevision = row.SessionRevision
		}
		if err := validateCleanupObservation(record.Lease, record.Observation); err != nil {
			return err
		}
		confirmed := record.FenceStatus == "confirmed" && record.Observation.Confirmed && record.ErrorCode == "" &&
			!record.Observation.ContainerExists && !record.Observation.SecretVolumeExists
		diagnostic := cleanupDiagnostic{
			Status: "unconfirmed", EngineID: record.Lease.EngineID, IdempotencyKey: record.Lease.IdempotencyKey,
			ScheduledCommandID: record.Lease.ScheduledCommandID,
			FenceStatus:        record.FenceStatus, ErrorCode: record.ErrorCode,
			Observation: record.Observation,
		}
		if confirmed {
			diagnostic.Status = "confirmed"
		}
		diagnosticJSON, _ := json.Marshal(diagnostic)
		var runtimeRevision uint64
		if confirmed {
			if err := tx.QueryRow(ctx, `
UPDATE runtime_instances
SET status='terminated',cleanup_confirmed=true,cleanup_diagnostic=$2,
    revision=revision+1,ended_at=$3
WHERE runtime_instance_id=$1 AND revision=$4 AND status='draining'
RETURNING revision`, record.Lease.RuntimeInstanceID, diagnosticJSON, record.Now,
				record.Lease.ExpectedRuntimeRevision).Scan(&runtimeRevision); err != nil {
				return fmt.Errorf("confirm Runtime cleanup: %w", err)
			}
			var sessionRevision uint64
			if err := tx.QueryRow(ctx, `
UPDATE worker_sessions
SET active_runtime_instance_id=NULL,session_revision=session_revision+1,updated_at=GREATEST(updated_at,$2)
WHERE worker_session_id=$1 AND session_revision=$3 AND active_runtime_instance_id=$4
RETURNING session_revision`, record.Lease.WorkerSessionID, record.Now,
				record.Lease.ExpectedSessionRevision, record.Lease.RuntimeInstanceID).Scan(&sessionRevision); err != nil {
				return fmt.Errorf("release cleaned Runtime from WorkerSession: %w", err)
			}
			if _, err := tx.Exec(ctx, `UPDATE scheduled_commands
SET status=CASE WHEN status='pending' THEN 'cancelled' ELSE status END,updated_at=GREATEST(updated_at,$2)
WHERE scheduled_command_id=$1 AND status IN ('pending','leased')`,
				record.Lease.ScheduledCommandID, record.Now); err != nil {
				return fmt.Errorf("cancel Runtime cleanup reconciliation: %w", err)
			}
			if record.Lease.EngineID != "" && row.SessionStatus == "closed" {
				if err := releaseClosedSessionCapacity(ctx, tx, row.WorkerSessionID, record.Lease.ScheduledCommandID); err != nil {
					return err
				}
			}
			// A cancellation may already have been projected while cleanup
			// was pending. Publish the new revision so Close becomes usable.
			if row.SessionStatus == "lost" || (record.Lease.EngineID != "" && row.SessionStatus == "closed") {
				if err := appendSessionCloseEvent(ctx, tx, row.TenantID, row.WorkerSessionID, record.Lease.IdempotencyKey, "WorkerSessionRuntimeReleased.v1", sessionRevision, record.Now); err != nil {
					return err
				}
			}
			result = application.RuntimeCleanupResult{
				Confirmed: true, Observation: record.Observation,
			}
			return nil
		}
		if err := tx.QueryRow(ctx, `
UPDATE runtime_instances
SET cleanup_confirmed=false,cleanup_diagnostic=$2,revision=revision+1
WHERE runtime_instance_id=$1 AND revision=$3 AND status='draining'
RETURNING revision`, record.Lease.RuntimeInstanceID, diagnosticJSON,
			record.Lease.ExpectedRuntimeRevision).Scan(&runtimeRevision); err != nil {
			return fmt.Errorf("record unconfirmed Runtime cleanup: %w", err)
		}
		next := record.Lease
		next.ExpectedRuntimeRevision = runtimeRevision
		payload, _ := json.Marshal(next)
		if _, err := tx.Exec(ctx, `
UPDATE scheduled_commands
SET expected_revision=$2,payload=$3,due_at=$4,updated_at=GREATEST(updated_at,$5)
WHERE scheduled_command_id=$1 AND status IN ('pending','leased')`, record.Lease.ScheduledCommandID,
			runtimeRevision, payload, record.RetryAt, record.Now); err != nil {
			return fmt.Errorf("reschedule Runtime cleanup reconciliation: %w", err)
		}
		result = application.RuntimeCleanupResult{
			Confirmed: false, ErrorCode: record.ErrorCode,
			Observation: record.Observation, Reconciliation: next,
		}
		return nil
	})
	return result, err
}

// An initiator may cancel a waiting Task while its lost Runtime is draining.
// Only the single unbind after this exact loss may advance the cleanup lease.
func revalidateCancelledLossCleanup(ctx context.Context, tx platformpostgres.Tx, row cleanupRuntimeRow, lease application.RuntimeCleanupLease) error {
	if row.SessionStatus != "lost" || row.ActiveRuntimeInstanceID != lease.RuntimeInstanceID ||
		row.SessionRevision != lease.ExpectedSessionRevision+1 {
		return platformpostgres.ErrRevisionConflict
	}
	var cancelled bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (
 SELECT 1 FROM worker_sessions s
 JOIN runtime_instances i ON i.runtime_instance_id=s.active_runtime_instance_id
 JOIN tasks t ON t.worker_session_id=s.worker_session_id AND t.current_worker_run_id=i.worker_run_id
 JOIN task_transitions loss ON loss.task_id=t.task_id AND loss.trigger='runtime_lost'
   AND loss.idempotency_key=i.loss_diagnostic->>'idempotency_key'
 JOIN task_transitions cancel ON cancel.task_id=t.task_id AND cancel.trigger='initiator_cancel'
   AND cancel.expected_revision=loss.result_revision AND cancel.result_revision=t.revision
 WHERE s.worker_session_id=$1 AND s.bound_task_id IS NULL AND s.active_worker_run_id IS NULL
   AND t.status='cancelled' AND cancel.from_state='waiting_user'
   AND loss.idempotency_key IN ('live-loss/' || i.runtime_instance_id || '/' || i.generation::text,
       'backend-restart/' || i.runtime_instance_id || '/' || i.generation::text, 'startup-failed/' || i.runtime_instance_id)
)`, row.WorkerSessionID).Scan(&cancelled); err != nil {
		return err
	}
	if !cancelled {
		return platformpostgres.ErrRevisionConflict
	}
	return nil
}

// Keep the Engine reservation until the exact close cleanup has confirmed that
// the runtime is gone. The same statement repairs older completed close receipts
// on an authenticated, digest-matched replay.
func releaseClosedSessionCapacity(ctx context.Context, tx platformpostgres.Tx, sessionID, cleanupID string) error {
	_, err := tx.Exec(ctx, `WITH released AS (
 DELETE FROM first_report_capacity_reservations r
 USING session_dispatch_permits p, tasks t, worker_sessions s, runtime_instances i
 WHERE s.worker_session_id=$1 AND s.status='closed' AND s.active_runtime_instance_id IS NULL
   AND i.worker_session_id=s.worker_session_id AND i.status='terminated' AND i.cleanup_confirmed
   AND i.cleanup_diagnostic->>'scheduled_command_id'=$2 AND i.cleanup_diagnostic->>'engine_id'=r.engine_id
   AND p.permit_id=r.permit_id AND p.worker_session_id=s.worker_session_id
   AND p.target_kind='task' AND p.target_id=r.task_id AND t.task_id=r.task_id
   AND t.tenant_id=s.tenant_id AND t.workspace_id=s.workspace_id
   AND t.task_spec_snapshot #>> '{agent_config,profile_id}' IN ($3,$4)
 RETURNING i.runtime_instance_id, to_jsonb(r) AS reservation,
   CASE WHEN t.task_spec_snapshot #>> '{agent_config,profile_id}'=$3
        THEN 'released_subscription_capacity' ELSE 'released_yhc_coding_capacity' END AS receipt_key
) UPDATE runtime_instances i SET cleanup_diagnostic=i.cleanup_diagnostic ||
 jsonb_build_object(released.receipt_key,released.reservation)
 FROM released WHERE i.runtime_instance_id=released.runtime_instance_id`,
		sessionID, cleanupID, config.CodexSubscriptionV1, config.DeepSeekYHCCodingV1)
	if err != nil {
		return fmt.Errorf("release closed Session capacity: %w", err)
	}
	return nil
}

type cleanupRuntimeRow struct {
	TenantID                string
	WorkerSessionID         string
	RuntimeInstanceID       string
	SessionStatus           string
	SessionRevision         uint64
	ActiveRuntimeInstanceID string
	RuntimeStatus           string
	RuntimeRevision         uint64
	RuntimeGeneration       uint64
	ContainerID             string
	CleanupDiagnostic       json.RawMessage
}

func lockCleanupRuntime(
	ctx context.Context,
	tx platformpostgres.Tx,
	sessionID string,
	runtimeID string,
) (cleanupRuntimeRow, error) {
	var row cleanupRuntimeRow
	var activeRuntimeID, containerID *string
	err := tx.QueryRow(ctx, `
SELECT session.tenant_id,session.worker_session_id,runtime.runtime_instance_id,
  session.status,session.session_revision,session.active_runtime_instance_id,
  runtime.status,runtime.revision,runtime.generation,runtime.container_id,
  COALESCE(runtime.cleanup_diagnostic,'{}'::jsonb)
FROM worker_sessions session
JOIN runtime_instances runtime ON runtime.worker_session_id=session.worker_session_id
  AND runtime.runtime_instance_id=$2
WHERE session.worker_session_id=$1
FOR UPDATE OF session,runtime`, sessionID, runtimeID).Scan(
		&row.TenantID, &row.WorkerSessionID, &row.RuntimeInstanceID,
		&row.SessionStatus, &row.SessionRevision, &activeRuntimeID,
		&row.RuntimeStatus, &row.RuntimeRevision, &row.RuntimeGeneration, &containerID,
		&row.CleanupDiagnostic)
	if errors.Is(err, pgx.ErrNoRows) {
		return cleanupRuntimeRow{}, platformpostgres.ErrNotFound
	}
	if err != nil {
		return cleanupRuntimeRow{}, fmt.Errorf("lock Runtime cleanup ownership: %w", err)
	}
	if activeRuntimeID != nil {
		row.ActiveRuntimeInstanceID = *activeRuntimeID
	}
	if containerID != nil {
		row.ContainerID = *containerID
	}
	return row, nil
}

type cleanupDiagnostic struct {
	EngineID           string                                `json:"engine_id,omitempty"`
	Status             string                                `json:"status"`
	IdempotencyKey     string                                `json:"idempotency_key"`
	ScheduledCommandID string                                `json:"scheduled_command_id"`
	FenceStatus        string                                `json:"fence_status,omitempty"`
	ErrorCode          string                                `json:"error_code,omitempty"`
	Observation        application.RuntimeCleanupObservation `json:"observation,omitempty"`
}

func cleanupLease(row cleanupRuntimeRow, commandID, idempotencyKey string) application.RuntimeCleanupLease {
	return application.RuntimeCleanupLease{
		TenantID: row.TenantID, WorkerSessionID: row.WorkerSessionID,
		RuntimeInstanceID:   row.RuntimeInstanceID,
		ExpectedContainerID: row.ContainerID, RuntimeGeneration: row.RuntimeGeneration,
		ExpectedSessionRevision: row.SessionRevision, ExpectedRuntimeRevision: row.RuntimeRevision,
		ScheduledCommandID: commandID, IdempotencyKey: idempotencyKey,
	}
}

func validateCleanupObservation(
	lease application.RuntimeCleanupLease,
	observation application.RuntimeCleanupObservation,
) error {
	wantContainer := "switchback-runtime-" + lease.RuntimeInstanceID
	wantVolume := "switchback-runtime-secrets-" + lease.RuntimeInstanceID + "-g" + strconv.FormatUint(lease.RuntimeGeneration, 10)
	if observation.ContainerRef != "" && observation.ContainerRef != wantContainer {
		return fmt.Errorf("Runtime cleanup container identity conflict")
	}
	if observation.SecretVolumeRef != "" && observation.SecretVolumeRef != wantVolume {
		return fmt.Errorf("Runtime cleanup secret volume identity conflict")
	}
	return nil
}

var _ application.RuntimeCleanupStore = (*RuntimeCleanupStore)(nil)
