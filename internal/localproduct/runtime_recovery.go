package localproduct

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/abietic/switchback/internal/platform/config"
	workerapp "github.com/abietic/switchback/internal/workerruntime/application"
	"github.com/abietic/switchback/internal/workerruntime/domain"
)

const runtimeRecoveryStabilityWindow = 30 * time.Second

type localRuntimeRecoveryEffects struct {
	runner *runtimeRunner
}

type localRuntimeControlObserver struct {
	heartbeat workerapp.RuntimeHeartbeatObserver
}

func (observer localRuntimeControlObserver) ObserveWorkerControlEvent(
	ctx context.Context,
	event workerapp.WorkerControlEvent,
	receivedAt time.Time,
) error {
	return observer.heartbeat.ObserveWorkerControlEvent(ctx, event, receivedAt)
}

func (effects localRuntimeRecoveryEffects) FenceFailedRuntime(
	ctx context.Context,
	state workerapp.RuntimeRecoveryState,
) (workerapp.RuntimeRecoveryFenceEvidence, error) {
	if effects.runner == nil {
		return workerapp.RuntimeRecoveryFenceEvidence{}, fmt.Errorf("Runtime recovery runner is unavailable")
	}
	if err := effects.checkRelayOwner(ctx, state); err != nil {
		return workerapp.RuntimeRecoveryFenceEvidence{}, err
	}
	if _, err := effects.runner.environment.fenceFailedRuntime(state); err != nil {
		return workerapp.RuntimeRecoveryFenceEvidence{}, err
	}
	observation, err := effects.runner.provisioner.Cleanup(ctx, workerapp.RuntimeCleanupRequest{
		RuntimeInstanceID: state.FailedRuntimeInstanceID,
		Generation:        state.FailedGeneration,
	})
	if err != nil || !observation.Confirmed {
		return workerapp.RuntimeRecoveryFenceEvidence{}, errors.Join(
			err,
			fmt.Errorf("failed Runtime container or secret volume cleanup is unproven"),
		)
	}
	effects.runner.mu.Lock()
	delete(effects.runner.runtimes, state.FailedRuntimeInstanceID)
	effects.runner.mu.Unlock()
	return workerapp.RuntimeRecoveryFenceEvidence{
		ExclusiveWriteAuthority: true,
		MountFenceToken:         state.FailedChannelEpoch + 1,
	}, nil
}

func (effects localRuntimeRecoveryEffects) FenceReplacementRuntime(
	ctx context.Context,
	state workerapp.RuntimeRecoveryState,
) error {
	if effects.runner == nil {
		return nil
	}
	if err := effects.checkRelayAuthority(ctx, state, true); err != nil {
		return err
	}
	target := state
	runtimeRevision := state.FailedRuntimeRevision
	containerID := ""
	if state.ReplacementRuntimeInstanceID != "" {
		target.FailedRuntimeInstanceID = state.ReplacementRuntimeInstanceID
		target.FailedGeneration = state.ReplacementGeneration
		target.FailedChannelEpoch = state.ReplacementChannelEpoch
		runtimeRevision = state.ReplacementRuntimeRevision
		containerID = state.ReplacementContainerID
	}
	// Cleanup persists its retry lease before attempting any fence. Exhaustion
	// has already committed, so a failed external effect must retain an owner.
	result, cleanupErr := effects.runner.cleanup.Cleanup(ctx, workerapp.BeginRuntimeCleanupCommand{
		TenantID: state.TenantID, WorkerSessionID: state.WorkerSessionID,
		RuntimeInstanceID:   target.FailedRuntimeInstanceID,
		ExpectedContainerID: containerID, RuntimeGeneration: target.FailedGeneration,
		ExpectedSessionRevision: state.SessionRevision,
		ExpectedRuntimeRevision: runtimeRevision,
		IdempotencyKey:          "recovery-cleanup/" + state.IncidentID,
	})
	if cleanupErr != nil {
		return cleanupErr
	}
	effects.runner.mu.Lock()
	delete(effects.runner.runtimes, target.FailedRuntimeInstanceID)
	effects.runner.mu.Unlock()
	if !result.Confirmed && result.Reconciliation.ScheduledCommandID == "" {
		return fmt.Errorf("Runtime recovery cleanup is neither confirmed nor scheduled")
	}
	return nil
}

func (effects localRuntimeRecoveryEffects) FenceLateProvisionedRuntime(
	ctx context.Context,
	state workerapp.RuntimeRecoveryState,
	provisioned workerapp.ProvisionedRuntime,
) error {
	if effects.runner == nil {
		return fmt.Errorf("Runtime recovery runner is unavailable")
	}
	target := state
	target.FailedRuntimeInstanceID = provisioned.RuntimeInstanceID
	target.FailedGeneration = provisioned.Generation
	target.FailedChannelEpoch = state.ReplacementChannelEpoch
	_, fenceErr := effects.runner.environment.fenceFailedRuntime(target)
	observation, cleanupErr := effects.runner.provisioner.Cleanup(
		ctx,
		workerapp.RuntimeCleanupRequest{
			RuntimeInstanceID:   provisioned.RuntimeInstanceID,
			ExpectedContainerID: provisioned.ContainerID,
			Generation:          provisioned.Generation,
		},
	)
	effects.runner.mu.Lock()
	delete(effects.runner.runtimes, provisioned.RuntimeInstanceID)
	effects.runner.mu.Unlock()
	if cleanupErr != nil || !observation.Confirmed {
		cleanupErr = errors.Join(
			cleanupErr,
			fmt.Errorf("late provisioned Runtime cleanup is unproven"),
		)
	}
	return errors.Join(fenceErr, cleanupErr)
}

// Discovery and recovery effects must refer to the same current Run. A
// settled delivery and an interrupted prompt have distinct proof requirements.
const codexRecoveryDeliverySQL = `
  SELECT a.agent_session_id
  FROM tasks t
  JOIN worker_runs w ON w.task_id=t.task_id AND w.worker_run_id=t.current_worker_run_id
  JOIN worker_turn_settlements x ON x.worker_run_id=w.worker_run_id
    AND x.worker_session_id=w.worker_session_id AND x.tenant_id=t.tenant_id
  JOIN agent_turns a ON a.agent_turn_id=x.agent_turn_id
  WHERE t.tenant_id=session.tenant_id AND t.initiator_user_id=session.user_id
    AND t.worker_session_id=session.worker_session_id AND t.task_id=session.bound_task_id
    AND t.status='delivered' AND t.acceptance_mode='manual'
    AND session.active_worker_run_id IS NULL
    AND runtime.worker_session_id=session.worker_session_id
    AND w.worker_session_id=session.worker_session_id AND w.worker_run_id=runtime.worker_run_id
    AND w.status='completed' AND w.agent_profile_id='` + config.DeepSeekFirstReportV1 + `'
    AND x.runtime_instance_id=runtime.runtime_instance_id AND x.runtime_generation=runtime.generation
    AND x.phase='completed' AND a.status='completed'
    AND a.worker_run_id=w.worker_run_id AND a.worker_session_id=w.worker_session_id
    AND a.agent_session_id=x.agent_session_id AND a.agent_session_id<>''`

// A consumed prompt can authorize restoring its Session, never replaying
// the prompt. Pending settlement and deadline authority take precedence.
const codexTurnBindingSQL = `
  SELECT a.agent_turn_id, a.agent_session_id
  FROM tasks t
  JOIN worker_runs w ON w.task_id=t.task_id AND w.worker_run_id=t.current_worker_run_id
  JOIN agent_turns a ON a.worker_run_id=w.worker_run_id AND a.worker_session_id=w.worker_session_id
  WHERE t.tenant_id=session.tenant_id AND t.initiator_user_id=session.user_id
    AND t.worker_session_id=session.worker_session_id AND t.task_id=session.bound_task_id
    AND t.acceptance_mode='manual'
    AND w.worker_run_id=session.active_worker_run_id AND w.worker_session_id=session.worker_session_id
    AND w.agent_profile_id='` + config.DeepSeekFirstReportV1 + `'
    AND runtime.worker_session_id=session.worker_session_id AND runtime.worker_run_id=w.worker_run_id
    AND a.mode IN ('prompt','queue') AND a.agent_session_id<>''`

const codexInterruptedTurnSQL = codexTurnBindingSQL + `
    AND t.status='running' AND w.status='running'
    AND w.start_snapshot->>'working_copy_checkpoint_digest'<>''
    AND a.status='consumed'
    AND a.terminal_at IS NULL AND a.deadline_at>clock_timestamp()
    AND NOT EXISTS (SELECT 1 FROM worker_turn_settlements x WHERE x.agent_turn_id=a.agent_turn_id)`

const recoveryCandidateScopeSQL = `
  AND ($3::text='' OR (session.worker_session_id=$3 AND
       (EXISTS (` + codexRecoveryDeliverySQL + `) OR EXISTS (` + codexInterruptedTurnSQL + `))))`

// Before fencing, the failed Runtime still owns the Session. After reservation
// the Session points to the replacement but the incident pins the predecessor.
const checkCodexIncidentSQL = `
SELECT EXISTS (
 SELECT 1 FROM worker_sessions session
 JOIN runtime_instances runtime USING(worker_session_id)
 JOIN runtime_recovery_incidents i ON i.failed_runtime_instance_id=runtime.runtime_instance_id
   AND i.worker_session_id=session.worker_session_id AND i.tenant_id=session.tenant_id
 WHERE session.tenant_id=$1 AND session.worker_session_id=$2 AND session.user_id=$3
   AND runtime.runtime_instance_id=$4 AND runtime.generation=$5 AND runtime.worker_run_id=$6
   AND i.incident_id=$9 AND i.worker_run_id=$6 AND i.agent_turn_id=$8
   AND i.failed_generation=$5 AND i.failed_channel_epoch=runtime.control_channel_epoch
   AND i.phase=$10 AND i.revision=$11
   AND session.active_runtime_instance_id=COALESCE(i.replacement_runtime_instance_id,i.failed_runtime_instance_id)
`

const checkInterruptedCodexSQL = checkCodexIncidentSQL + `
   AND session.status='recovering' AND i.phase IN ('fencing','provisioning','reattaching')
   AND ($8::text,$7::text) IN (` + codexInterruptedTurnSQL + `)
)`

// Exhaustion has already paused the Task and failed the Turn. This proof
// permits cleanup of the pinned lost Runtime only, never a new attachment.
const checkExhaustedCodexSQL = checkCodexIncidentSQL + `
   AND session.status='waiting_user' AND i.phase='exhausted'
   AND ($8::text,$7::text) IN (` + codexTurnBindingSQL + `
     AND t.status='waiting_user' AND w.status='waiting_user'
     AND a.status='failed' AND a.terminal_reason='runtime_recovery_failed' AND a.terminal_at IS NOT NULL)
)`

const checkCodexRecoverySQL = `
SELECT EXISTS (
  SELECT 1 FROM worker_sessions session
  JOIN runtime_instances runtime ON runtime.worker_session_id=session.worker_session_id
  WHERE session.tenant_id=$1 AND session.worker_session_id=$2 AND session.user_id=$3
    AND runtime.runtime_instance_id=$4 AND runtime.generation=$5 AND runtime.worker_run_id=$6
    AND $7 IN (` + codexRecoveryDeliverySQL + `)
)`

// The reservation belongs to the Session's original dispatch, even after Rework.
// Check the physical Engine before cleanup and again before replacement after a restart.
func (effects localRuntimeRecoveryEffects) checkRelayOwner(ctx context.Context, state workerapp.RuntimeRecoveryState) error {
	return effects.checkRelayAuthority(ctx, state, false)
}

func (effects localRuntimeRecoveryEffects) checkRelayAuthority(ctx context.Context, state workerapp.RuntimeRecoveryState, cleanup bool) error {
	runner := effects.runner
	if runner.configuration.RelayTokenFile == "" && !config.UsesIsolatedRelay(state.AgentProfileID) {
		return nil
	}
	codex := runner.configuration.CodexRecoverySession != ""
	allowed := state.AgentProfileID == config.DeepSeekYHCFirstReportV1 && runner.configuration.YHCAgentProfileEnabled
	exhausted := cleanup && state.Phase == domain.RecoveryExhausted && state.TaskStatus == "waiting_user"
	interrupted := (state.TaskStatus == "running" || exhausted) && state.WorkerRunID != "" &&
		state.WorkerRunID == state.RuntimeWorkerRunID && state.AgentTurnID != "" && state.Trigger.Eligible()
	if codex {
		settled := state.TaskStatus == "delivered" && state.WorkerRunID == "" && state.AgentTurnID == ""
		allowed = runner.configuration.RuntimeRecoveryEnabled && state.AgentProfileID == config.DeepSeekFirstReportV1 &&
			state.WorkerSessionID == runner.configuration.CodexRecoverySession && state.AgentSessionID != "" &&
			(settled || interrupted) && state.RuntimeWorkerRunID != "" &&
			state.WorkingCopyCheckpointDigest == "sha256:"+runner.configuration.repositoryDigest
	}
	if runner.configuration.RelayTokenFile == "" || !allowed ||
		state.TenantID != runner.configuration.Profile.TenantID || !runner.configuration.allowsActor(state.UserID) {
		return fmt.Errorf("relay recovery owner mismatch")
	}
	if codex {
		var ok bool
		query := checkCodexRecoverySQL
		args := []any{state.TenantID, state.WorkerSessionID, state.UserID, state.FailedRuntimeInstanceID,
			state.FailedGeneration, state.RuntimeWorkerRunID, state.AgentSessionID}
		if interrupted {
			query = checkInterruptedCodexSQL
			if exhausted {
				query = checkExhaustedCodexSQL
			}
			args = append(args, state.AgentTurnID, state.IncidentID, state.Phase, state.IncidentRevision)
		}
		err := runner.pool.QueryRow(ctx, query, args...).Scan(&ok)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("Codex recovery lacks the current manual Task and Turn binding")
		}
	}
	sample, err := runner.provisioner.SampleFirstReportCapacity(ctx, runner.configuration.FirstReportEngineID)
	if err != nil {
		return err
	}
	var held bool
	if err := runner.pool.QueryRow(ctx, `
SELECT EXISTS (
  SELECT 1 FROM first_report_capacity_reservations r
  JOIN session_dispatch_permits p USING (permit_id)
  JOIN worker_runs original ON original.worker_run_id=p.consumed_by_worker_run_id
  JOIN worker_runs w ON w.worker_run_id=$3 AND w.worker_session_id=p.worker_session_id
  WHERE r.engine_id=$1 AND p.worker_session_id=$2 AND p.status='consumed'
    AND p.target_kind='task' AND p.target_id=r.task_id AND w.task_id=r.task_id
    AND original.task_id=r.task_id AND original.worker_session_id=p.worker_session_id
    AND original.agent_profile_id=w.agent_profile_id AND w.agent_profile_id=$4
)`, sample.EngineID, state.WorkerSessionID, state.RuntimeWorkerRunID, state.AgentProfileID).Scan(&held); err != nil {
		return err
	}
	if !held {
		return fmt.Errorf("relay recovery requires the original Engine reservation")
	}
	return nil
}

func (effects localRuntimeRecoveryEffects) PrepareReplacementRuntime(
	ctx context.Context,
	state workerapp.RuntimeRecoveryState,
) (workerapp.RuntimeProvisionRequest, error) {
	if err := effects.checkRelayOwner(ctx, state); err != nil {
		return workerapp.RuntimeProvisionRequest{}, err
	}
	if state.AgentProfileID == config.DeepSeekYHCFirstReportV1 {
		// Resume settled history only. Never reissue an uncertain relay request.
		if state.AgentTurnID != "" || state.WorkerRunID != "" {
			return workerapp.RuntimeProvisionRequest{}, fmt.Errorf("YHC recovery requires a settled Turn")
		}
		var settled bool
		if err := effects.runner.pool.QueryRow(ctx, `
SELECT EXISTS (
  SELECT 1 FROM worker_turn_settlements s
  JOIN agent_turns t USING(agent_turn_id,worker_session_id,worker_run_id,agent_session_id)
  JOIN worker_runs w USING(worker_session_id,worker_run_id)
  WHERE s.tenant_id=$1 AND s.worker_session_id=$2 AND s.worker_run_id=$3 AND s.agent_session_id=$4
    AND s.phase='completed' AND t.status='completed' AND w.status='completed'
)`, state.TenantID, state.WorkerSessionID, state.RuntimeWorkerRunID, state.AgentSessionID).Scan(&settled); err != nil {
			return workerapp.RuntimeProvisionRequest{}, err
		}
		if !settled {
			return workerapp.RuntimeProvisionRequest{}, fmt.Errorf("YHC recovery lacks a completed settlement for this AgentSession")
		}
	}
	return effects.runner.environment.PrepareReplacementRuntime(ctx, state)
}

func (effects localRuntimeRecoveryEffects) ReattachReplacementRuntime(
	ctx context.Context,
	state workerapp.RuntimeRecoveryState,
) (workerapp.RuntimeRecoveryAttachmentEvidence, error) {
	events, err := effects.runner.hub.Events(
		ctx,
		state.ReplacementRuntimeInstanceID,
		state.ReplacementGeneration,
	)
	if err != nil {
		return workerapp.RuntimeRecoveryAttachmentEvidence{}, err
	}
	readyEvent, err := waitWorkerEvent(ctx, events, runtimeReadyTimeout, func(event workerapp.WorkerControlEvent) bool {
		return event.Envelope.MessageType == "runtime.ready"
	})
	if err != nil {
		return workerapp.RuntimeRecoveryAttachmentEvidence{}, err
	}
	var ready runtimeReadyPayload
	if err := json.Unmarshal(readyEvent.Payload, &ready); err != nil {
		return workerapp.RuntimeRecoveryAttachmentEvidence{}, fmt.Errorf("replacement runtime.ready is invalid")
	}
	if ready.AgentSessionID != state.AgentSessionID ||
		ready.AgentProfileID != state.AgentProfileID ||
		fmt.Sprint(ready.AgentProfileRevision) != state.AgentProfileRevision ||
		ready.AgentProfileDigest != state.AgentProfileDigest ||
		ready.Capabilities.ProtocolVersion != "1" ||
		(!ready.Capabilities.ResumeSession && !ready.Capabilities.LoadSession) {
		return workerapp.RuntimeRecoveryAttachmentEvidence{}, fmt.Errorf(
			"replacement Runtime ACP identity or load capability is stale",
		)
	}
	prepared, ok := effects.runner.environment.get(state.ReplacementRuntimeInstanceID)
	if !ok {
		return workerapp.RuntimeRecoveryAttachmentEvidence{}, fmt.Errorf(
			"replacement Runtime environment is not owned",
		)
	}
	tracePath := filepath.Join(prepared.Storage.TraceSpool.BackendPath, "acp.raw.jsonl")
	offset, _ := fileSize(tracePath)
	live := &liveRuntime{
		identity: prepared.Credential.Identity, agentSessionID: ready.AgentSessionID,
		storage: prepared.Storage, sourceDigest: prepared.SourceDigest, sourceRoot: prepared.SourceRoot, events: events,
		traceOffset: offset, containerID: state.ReplacementContainerID,
	}
	attachment := workerapp.RuntimeRecoveryAttachmentEvidence{ContinuityProven: true}
	if state.AgentTurnID == "" {
		// No active Turn continuity needs to be classified.
	} else {
		var turnStatus string
		if err := effects.runner.pool.QueryRow(ctx, `
SELECT status
FROM agent_turns
WHERE agent_turn_id=$1 AND worker_session_id=$2 AND worker_run_id=$3`,
			state.AgentTurnID, state.WorkerSessionID, state.WorkerRunID,
		).Scan(&turnStatus); err != nil {
			return workerapp.RuntimeRecoveryAttachmentEvidence{}, err
		}
		switch turnStatus {
		case "accepted", "delivered", "consumed":
			// The pinned ACP stack can reattach Session state, but it does not prove
			// the lost prompt/Tool effect. Never resend the prompt automatically.
			attachment.ContinuityProven = false
		}
		if effects.runner.configuration.CodexRecoverySession != "" {
			if turnStatus != "consumed" {
				return workerapp.RuntimeRecoveryAttachmentEvidence{}, fmt.Errorf("interrupted Codex Turn no longer current")
			}
			if err := effects.checkRelayOwner(ctx, state); err != nil {
				return workerapp.RuntimeRecoveryAttachmentEvidence{}, err
			}
			attachment.SessionOnly = true
		}
	}
	if err := processWorkerControlEvent(
		ctx,
		readyEvent,
		"runtime_ready_committed",
		func() error { return nil },
	); err != nil {
		return workerapp.RuntimeRecoveryAttachmentEvidence{}, fmt.Errorf(
			"apply replacement runtime.ready after reattach: %w",
			err,
		)
	}
	effects.runner.mu.Lock()
	effects.runner.runtimes[state.ReplacementRuntimeInstanceID] = live
	effects.runner.mu.Unlock()
	return attachment, nil
}

func (effects localRuntimeRecoveryEffects) VerifyReplacementRuntime(
	ctx context.Context,
	state workerapp.RuntimeRecoveryState,
) (workerapp.RuntimeRecoveryHealthEvidence, error) {
	now := effects.runner.now().UTC()
	var watchdogStatus, watchdogTerminalReason string
	err := effects.runner.pool.QueryRow(ctx, `
SELECT status,COALESCE(terminal_reason,'')
FROM runtime_first_heartbeat_watchdogs
WHERE runtime_instance_id=$1
  AND worker_session_id=$2
  AND runtime_generation=$3
  AND channel_epoch=$4`,
		state.ReplacementRuntimeInstanceID,
		state.WorkerSessionID,
		state.ReplacementGeneration,
		state.ReplacementChannelEpoch,
	).Scan(&watchdogStatus, &watchdogTerminalReason)
	if err == nil && watchdogStatus == "unhealthy" {
		if watchdogTerminalReason ==
			string(workerapp.RuntimeFirstHeartbeatReplacementTimeout) {
			return workerapp.RuntimeRecoveryHealthEvidence{},
				workerapp.ErrReplacementFirstHeartbeatTimeout
		}
		return workerapp.RuntimeRecoveryHealthEvidence{},
			fmt.Errorf(
				"replacement Runtime first-heartbeat watchdog is unhealthy without its timeout proof",
			)
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return workerapp.RuntimeRecoveryHealthEvidence{}, err
	}
	var runtimeStatus, heartbeatStatus string
	var startedAt, heartbeatAt time.Time
	err = effects.runner.pool.QueryRow(ctx, `
SELECT runtime.status,runtime.started_at,heartbeat.liveness_status,heartbeat.last_received_at
FROM runtime_instances runtime
JOIN runtime_heartbeat_observations heartbeat
  ON heartbeat.runtime_instance_id=runtime.runtime_instance_id
WHERE runtime.runtime_instance_id=$1 AND runtime.worker_session_id=$2
  AND runtime.generation=$3 AND runtime.control_channel_epoch=$4`,
		state.ReplacementRuntimeInstanceID, state.WorkerSessionID,
		state.ReplacementGeneration, state.ReplacementChannelEpoch,
	).Scan(&runtimeStatus, &startedAt, &heartbeatStatus, &heartbeatAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return workerapp.RuntimeRecoveryHealthEvidence{}, nil
	}
	if err != nil {
		return workerapp.RuntimeRecoveryHealthEvidence{}, err
	}
	if runtimeStatus != "active" || heartbeatStatus != "healthy" ||
		now.Sub(heartbeatAt) >= workerapp.RuntimeSuspectAfter {
		return workerapp.RuntimeRecoveryHealthEvidence{}, fmt.Errorf(
			"replacement Runtime liveness regressed during stability verification",
		)
	}
	return workerapp.RuntimeRecoveryHealthEvidence{
		Stable: !now.Before(startedAt.Add(runtimeRecoveryStabilityWindow)),
	}, nil
}

var _ workerapp.RuntimeRecoveryEffects = localRuntimeRecoveryEffects{}
var _ workerapp.WorkerControlEventObserver = localRuntimeControlObserver{}
