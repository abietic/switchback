package localproduct

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	platformpostgres "github.com/abietic/switchback/internal/platform/postgres"
	workerpostgres "github.com/abietic/switchback/internal/workerruntime/adapter/postgres"
	workerapp "github.com/abietic/switchback/internal/workerruntime/application"
)

const runtimeLossInterval = 2 * time.Second

var errRuntimeEngineUnproven = errors.New("cannot establish Runtime Engine ownership")

// Only an exact labelled container can establish legacy ownership. Inspect
// before restoring credentials. A missing unpinned Runtime must not disable
// unrelated Sessions, trigger cleanup or consume the adoption loop.
func (runner *runtimeRunner) inspectStartupEngine(ctx context.Context, sessionID, runtimeID, containerID string, generation uint64, owner string) (workerapp.RuntimeInspection, error) {
	if runner.loss.Provisioner == nil {
		return workerapp.RuntimeInspection{}, errors.New("missing startup Runtime inspector")
	}
	seen, err := runner.loss.Provisioner.InspectRuntimeLoss(ctx, runtimeID, containerID)
	if err != nil {
		return seen, err
	}
	if seen.EngineID == "" || (owner != "" && seen.EngineID != owner) || (owner == "" && !seen.Exists) ||
		(seen.Exists && (seen.ContainerID != containerID || seen.Generation != generation)) {
		return seen, runner.deferUnverifiedEngine(runtimeID)
	}
	if owner == "" {
		err = workerpostgres.PinRestoredRuntimeEngine(ctx, runner.pool, sessionID, runtimeID, seen)
	}
	return seen, err
}

func (runner *runtimeRunner) deferUnverifiedEngine(runtimeID string) error {
	runner.mu.Lock()
	if runner.unverifiedEngines == nil {
		runner.unverifiedEngines = make(map[string]bool)
	}
	runner.unverifiedEngines[runtimeID] = true
	runner.mu.Unlock()
	slog.Warn("defer Runtime until Backend restarts on verified Docker Engine", "runtime_instance_id", runtimeID)

	return errRuntimeEngineUnproven
}

func (runner *runtimeRunner) reconcileUnownedRuntime(ctx context.Context, c workerapp.ReconcileUnownedRuntimeCommand) (workerapp.RuntimeLossResult, error) {
	owner, err := workerpostgres.RuntimeOwnerEngine(ctx, runner.pool, c.WorkerSessionID, c.RuntimeInstanceID)
	if err != nil {
		return workerapp.RuntimeLossResult{}, err
	}
	if owner == "" && c.ExpectedContainerID != "" {
		seen, err := runner.inspectStartupEngine(ctx, c.WorkerSessionID, c.RuntimeInstanceID, c.ExpectedContainerID, c.RuntimeGeneration, owner)
		if err != nil {
			return workerapp.RuntimeLossResult{}, err
		}
		owner = seen.EngineID
	}
	c.EngineID = owner
	result, err := runner.reconciler.Execute(ctx, c)
	// An unhealthy Runtime can skip live restore and reach cleanup directly.
	// Only the pre-effect Engine mismatch is safe to quarantine here.
	if errors.Is(err, workerapp.ErrRuntimeEngineMismatch) {
		return result, runner.deferUnverifiedEngine(c.RuntimeInstanceID)
	}
	return result, err
}

// Automatic replacement is optional. A confirmed container or ACP exit needs a
// durable outcome even when the Turn waiter has already stopped. Scan once per
// Backend, not once per waiter, and never hold a pool connection over Docker IO.
func (runner *runtimeRunner) watchRunningRuntimeLoss(ctx context.Context) {
	ticker := time.NewTicker(runtimeLossInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := runner.observeRunningRuntimeLoss(ctx); err != nil && ctx.Err() == nil {
				slog.Error("inspect running Workers", "error", err)
			}
		}
	}
}

func (runner *runtimeRunner) observeRunningRuntimeLoss(ctx context.Context) error {
	type candidate struct {
		workerapp.ObserveRuntimeLossCommand
		replayEOF string
	}
	rows, err := runner.pool.Query(ctx, `
SELECT s.worker_session_id, r.worker_run_id, t.agent_turn_id,
       i.runtime_instance_id, i.container_id, i.generation, i.control_channel_epoch, i.status,
       s.session_revision, r.revision, t.revision, i.revision,
       COALESCE(x.terminal_event_disposition='ignore', false),
       CASE WHEN x.phase='accepted' THEN x.settlement_id ELSE '' END
FROM worker_sessions s
JOIN worker_runs r ON r.worker_run_id=s.active_worker_run_id AND r.worker_session_id=s.worker_session_id
JOIN agent_turns t ON t.worker_run_id=r.worker_run_id AND t.worker_session_id=s.worker_session_id
JOIN runtime_instances i ON i.runtime_instance_id=s.active_runtime_instance_id
  AND i.worker_session_id=s.worker_session_id AND i.worker_run_id=r.worker_run_id
  AND i.generation=s.runtime_generation
LEFT JOIN worker_turn_settlements x ON x.agent_turn_id=t.agent_turn_id
WHERE s.tenant_id=$1 AND s.user_id=ANY($2::text[])
  AND s.status='running' AND r.status='running' AND i.status IN ('active','suspect','unhealthy')
  AND i.container_id IS NOT NULL AND t.status IN ('delivered','consumed')
  AND ((x.agent_turn_id IS NULL AND t.deadline_at>clock_timestamp()) OR
    (x.source_kind='runtime_event' AND x.accepted_at<t.deadline_at AND (
      (x.phase='completed' AND x.terminal_event_disposition='ignore') OR
      (x.phase='accepted' AND EXISTS (
        SELECT 1 FROM runtime_control_channels ch JOIN runtime_control_messages m USING (runtime_instance_id)
        WHERE ch.runtime_instance_id=i.runtime_instance_id AND ch.status='disconnected'
          AND m.direction='event' AND m.sequence=x.terminal_event_sequence AND m.sequence>ch.event_applied_sequence
          AND m.envelope->'payload'->'update'->>'code'='acp_eof'
      ))
    )))
  AND NOT EXISTS (SELECT 1 FROM runtime_recovery_incidents x
    WHERE x.worker_session_id=s.worker_session_id AND x.phase NOT IN ('recovered','exhausted'))`,
		runner.configuration.Profile.TenantID, runner.configuration.actorIDs())
	if err != nil {
		return err
	}
	candidates, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (candidate, error) {
		var c candidate
		err := row.Scan(&c.WorkerSessionID, &c.WorkerRunID, &c.AgentTurnID,
			&c.RuntimeInstanceID, &c.ExpectedContainerID, &c.RuntimeGeneration, &c.ExpectedChannelEpoch, &c.ExpectedRuntimeStatus,
			&c.ExpectedSessionRevision, &c.ExpectedRunRevision, &c.ExpectedTurnRevision, &c.ExpectedRuntimeRevision,
			&c.CheckIgnoredTerminal, &c.replayEOF)
		return c, err
	})
	if err != nil {
		return err
	}
	for _, c := range candidates {
		runner.mu.Lock()
		live := runner.runtimes[c.RuntimeInstanceID]
		_, adopting := runner.adoptingRuntimeIDs[c.RuntimeInstanceID]
		runner.mu.Unlock()
		if live == nil || adopting || live.identity.WorkerSessionID != c.WorkerSessionID ||
			live.identity.RuntimeInstanceID != c.RuntimeInstanceID || uint64(live.identity.RuntimeGeneration) != c.RuntimeGeneration ||
			live.identity.ChannelEpoch != c.ExpectedChannelEpoch || live.containerID != c.ExpectedContainerID {
			continue
		}
		if c.replayEOF != "" {
			// Do not compete with a connected waiter or skip a predecessor.
			// Durable replay checks the complete header and new owner fence.
			if _, err := runner.reconcileDurableTerminalSettlementByID(ctx, c.replayEOF); err != nil && ctx.Err() == nil {
				slog.Error("replay disconnected ACP exit", "runtime_instance_id", c.RuntimeInstanceID, "error", err)
			}
			continue
		}
		if runner.commitObservedExit(ctx, c.ObserveRuntimeLossCommand) {
			live.lost.Store(true)
		}
	}
	return ctx.Err()
}

func (runner *runtimeRunner) commitObservedExit(ctx context.Context, c workerapp.ObserveRuntimeLossCommand) bool {
	c.TenantID = runner.configuration.Profile.TenantID
	c.IdempotencyKey = "live-loss/" + c.RuntimeInstanceID + "/" + strconv.FormatUint(c.RuntimeGeneration, 10)
	result, err := runner.loss.Observe(ctx, c)
	// A heartbeat can advance a revision and a terminal event or deadline
	// can win the Turn lock during inspection.
	if err != nil && ctx.Err() == nil && !errors.Is(err, platformpostgres.ErrRevisionConflict) && !errors.Is(err, workerapp.ErrTurnOutcomeAuthorityClaimed) {
		slog.Error("observe running Runtime loss", "runtime_instance_id", c.RuntimeInstanceID, "error", err)
	}
	return err == nil && result.Lost
}

// The regular sweep starts only after restore. Cover an exit between the
// initial inspection and a fresh heartbeat without shortening reconnect time.
func (runner *runtimeRunner) observeRestoringExit(ctx context.Context, c startupRuntimeCandidate) bool {
	if runner.configuration.RuntimeRecoveryEnabled || !c.SettlementReconnectUntil.IsZero() ||
		c.SessionStatus != "running" || c.RunStatus != "running" || (c.TurnStatus != "consumed" && c.TurnStatus != "delivered") || runner.loss.Provisioner == nil {
		return false
	}
	state, err := runner.readRestoredRuntimeState(ctx, c)
	if err != nil || state.SessionStatus != "running" {
		return false
	}
	return runner.commitObservedExit(ctx, workerapp.ObserveRuntimeLossCommand{
		WorkerSessionID: c.Restore.WorkerSessionID, WorkerRunID: c.Restore.WorkerRunID, AgentTurnID: c.TurnID,
		RuntimeInstanceID: c.Restore.RuntimeInstanceID, RuntimeGeneration: c.Restore.RuntimeGeneration,
		ExpectedChannelEpoch: c.Restore.ControlChannelEpoch, ExpectedContainerID: c.ContainerID, ExpectedRuntimeStatus: state.Status,
		ExpectedSessionRevision: c.SessionRevision, ExpectedRunRevision: c.RunRevision, ExpectedTurnRevision: c.TurnRevision, ExpectedRuntimeRevision: state.Revision,
	})
}
