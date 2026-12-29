//go:build integration

package localproduct

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	artifactpostgres "github.com/abietic/switchback/internal/artifacttrace/adapter/postgres"
	contractsv1 "github.com/abietic/switchback/internal/contracts/v1"
	platformpostgres "github.com/abietic/switchback/internal/platform/postgres"
	taskpostgres "github.com/abietic/switchback/internal/taskorchestration/adapter/postgres"
	taskapp "github.com/abietic/switchback/internal/taskorchestration/application"
	"github.com/abietic/switchback/internal/testsupport/postgrestest"
	"github.com/abietic/switchback/internal/workerruntime/adapter/controlgrpc"
	"github.com/abietic/switchback/internal/workerruntime/adapter/fake"
	workerpostgres "github.com/abietic/switchback/internal/workerruntime/adapter/postgres"
	workerapp "github.com/abietic/switchback/internal/workerruntime/application"
)

func newLiveLossRunner(t *testing.T) (*runtimeRunner, *liveRuntime, *fake.RuntimeProvisioner, *fake.WorkerControl) {
	t.Helper()
	return newLiveLossRunnerAt(t, time.Now().UTC(), time.Hour)
}

func newLiveLossRunnerAt(t *testing.T, now time.Time, remaining time.Duration) (*runtimeRunner, *liveRuntime, *fake.RuntimeProvisioner, *fake.WorkerControl) {
	t.Helper()
	pool := postgrestest.Open(t)
	if err := artifactpostgres.NewFragmentJobStore(pool).Activate(context.Background(), "langfuse.projection.v3"); err != nil {
		t.Fatal(err)
	}
	seedBackendDeadlineClaimGraph(t, pool, now.Add(remaining))
	if _, err := pool.Exec(context.Background(), `UPDATE runtime_instances SET docker_engine_id='engine-lost'`); err != nil {
		t.Fatal(err)
	}
	live := &liveRuntime{
		identity: controlgrpc.RuntimeIdentity{
			WorkerSessionID: "session-deadline-claim", RuntimeInstanceID: "runtime-deadline-claim",
			RuntimeGeneration: 1, ChannelEpoch: 7,
		},
		containerID: "container-deadline-claim",
	}
	journal := newRuntimeControlJournalService(pool, func() time.Time { return now })
	if _, err := journal.Bind(context.Background(), workerapp.BindRuntimeControlChannelCommand{
		WorkerSessionID: live.identity.WorkerSessionID, RuntimeInstanceID: live.identity.RuntimeInstanceID,
		RuntimeGeneration: 1, ChannelEpoch: 7, Credential: "test-only-loss-control",
	}); err != nil {
		t.Fatal(err)
	}
	engine := &fake.RuntimeProvisioner{Inspection: workerapp.RuntimeInspection{EngineID: "engine-lost", ObservedAt: now}}
	control := &fake.WorkerControl{}
	runner := &runtimeRunner{
		pool: pool, now: func() time.Time { return now },
		runtimes: map[string]*liveRuntime{live.identity.RuntimeInstanceID: live},
	}
	runner.configuration.Profile.TenantID, runner.configuration.Profile.ActorUserID = "tenant-local", "user-local"
	runner.settlerID = "loss-test"
	runner.settlements = workerapp.TurnSettlementService{Store: workerpostgres.NewTurnSettlementRepository(pool), Now: runner.now}
	runner.failures = workerpostgres.NewGatedRuntimeFailureObserver(pool, workerapp.RuntimeRecoveryService{}, false)
	runner.loss = workerapp.RuntimeLossService{
		Store: workerpostgres.NewRuntimeLossStore(pool), Provisioner: engine,
		Control: control, IDs: randomIDs{}, Now: runner.now,
	}
	return runner, live, engine, control
}

func TestLiveRuntimeLossSettlesRunningTaskWithoutRecovery(t *testing.T) {
	for _, mode := range []string{"exited", "missing", "before-consume", "suspect", "unhealthy"} {
		t.Run(mode, func(t *testing.T) {
			runner, live, engine, control := newLiveLossRunner(t)
			ctx := context.Background()
			if mode == "exited" {
				code := 1
				engine.Inspection = workerapp.RuntimeInspection{EngineID: "engine-lost",
					Exists: true, ContainerID: live.containerID, Generation: 1, ExitCode: &code, ObservedAt: runner.now(),
				}
			}
			switch mode {
			case "before-consume":
				if _, err := runner.pool.Exec(ctx, "UPDATE agent_turns SET status='delivered'"); err != nil {
					t.Fatal(err)
				}
			case "suspect", "unhealthy":
				if _, err := runner.pool.Exec(ctx, "UPDATE runtime_instances SET status=$1, revision=revision+1", mode); err != nil {
					t.Fatal(err)
				}
			}
			if err := runner.observeRunningRuntimeLoss(ctx); err != nil {
				t.Fatal(err)
			}
			if err := runner.observeRunningRuntimeLoss(ctx); err != nil {
				t.Fatal(err)
			}
			var ok bool
			err := runner.pool.QueryRow(ctx, `
SELECT (SELECT status='waiting_user' AND revision=4 AND waiting_reason->>'code'='runtime_lost' FROM tasks)
   AND (SELECT status='lost' AND active_worker_run_id IS NULL AND bound_task_id='task-deadline-claim' FROM worker_sessions)
   AND (SELECT status='lost' AND loss_diagnostic->>'fence_status'='confirmed' FROM runtime_instances)
   AND (SELECT status='fenced' FROM runtime_control_channels)
   AND (SELECT status='failed' AND terminal_reason='runtime_lost' FROM worker_runs)
   AND (SELECT status='failed' AND terminal_reason='runtime_lost' FROM agent_turns)
   AND (SELECT status='cancelled' FROM scheduled_commands WHERE command_type='agent_turn_deadline')
   AND (SELECT count(*)=1 FROM task_transitions WHERE trigger='runtime_lost' AND from_state='running' AND to_state='waiting_user')
   AND (SELECT count(*)=1 FROM outbox_events WHERE event_type='RuntimeLost.v1')
   AND (SELECT count(*)=1 FROM runtime_instances)
   AND NOT EXISTS (SELECT 1 FROM runtime_recovery_incidents)`).Scan(&ok)
			if err != nil || !ok || len(engine.InspectionIDs) != 1 || len(control.Fences) != 1 ||
				len(engine.ProvisionRequests) != 0 || len(control.Commands) != 0 {
				t.Fatalf("loss side effects ok=%t err=%v inspections=%v fences=%v", ok, err, engine.InspectionIDs, control.Fences)
			}
			wait, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			_, err = runner.waitTurnTerminal(wait, live, pendingTurn{AgentTurnID: "turn-deadline-claim"}, nil)
			if !errors.Is(err, errRuntimeRecoverySettled) {
				t.Fatalf("terminal waiter did not release: %v", err)
			}
			// Cleanup must be rediscoverable after the loss transaction commits.
			engine.CleanupResult = workerapp.RuntimeCleanupObservation{Confirmed: true, ObservedAt: runner.now()}
			runner.cleanup = workerapp.RuntimeCleanupService{
				Store: workerpostgres.NewRuntimeCleanupStore(runner.pool), Cleaner: engine, Control: control,
				IDs: randomIDs{}, Now: runner.now, RetryDelay: time.Minute,
			}
			if err := runner.cleanupTerminalRuntime(ctx); err != nil {
				t.Fatal(err)
			}
			if len(engine.CleanupRequests) != 1 || engine.CleanupRequests[0].ExpectedContainerID != live.containerID ||
				engine.CleanupRequests[0].Generation != 1 || len(runner.runtimes) != 0 {
				t.Fatalf("wrong cleanup after committed loss: %+v", engine.CleanupRequests)
			}
		})
	}
}

func TestLiveRuntimeLossNeedsPositiveEvidenceAndOwnership(t *testing.T) {
	runner, live, engine, control := newLiveLossRunner(t)
	ctx := context.Background()
	before := loadBackendDeadlineClaimDomainSnapshot(t, runner.pool)
	check := func(stage string, wantInspections int) {
		t.Helper()
		if err := runner.observeRunningRuntimeLoss(ctx); err != nil {
			t.Fatal(err)
		}
		if got := loadBackendDeadlineClaimDomainSnapshot(t, runner.pool); got != before || live.lost.Load() ||
			len(control.Fences) != 0 || len(engine.InspectionIDs) != wantInspections {
			t.Fatalf("%s: %+v inspections=%v fences=%v", stage, got, engine.InspectionIDs, control.Fences)
		}
	}
	runner.configuration.Profile.ActorUserID = "other"
	check("foreign actor", 0)
	runner.configuration.Profile.ActorUserID = "user-local"
	runner.adoptingRuntimeIDs = map[string]struct{}{live.identity.RuntimeInstanceID: {}}
	check("startup adoption", 0)
	runner.adoptingRuntimeIDs = nil
	live.identity.ChannelEpoch++
	check("stale epoch", 0)
	live.identity.ChannelEpoch--
	engine.Inspection = workerapp.RuntimeInspection{EngineID: "engine-lost", Exists: true, Running: true, ContainerID: live.containerID, Generation: 1, ObservedAt: runner.now()}
	check("running", 1)
	engine.Inspection.Running = false
	engine.Inspection.Generation++
	check("wrong generation", 2)
	engine.Inspection.Generation = 1
	engine.Inspection.ContainerID = "other"
	check("wrong container", 3)
	engine.Inspection = workerapp.RuntimeInspection{}
	engine.Err = errors.New("engine unavailable")
	check("inspection failed", 4)
	engine.Err = nil
	if _, err := runner.pool.Exec(ctx, `UPDATE agent_turns
SET created_at=created_at-interval '2 hours', started_at=started_at-interval '2 hours',
    deadline_at=deadline_at-interval '2 hours'`); err != nil {
		t.Fatal(err)
	}
	check("deadline due", 4)
}

func TestLiveRuntimeLossRefusesForeignEngine(t *testing.T) {
	runner, live, engine, control := newLiveLossRunner(t)
	ctx := context.Background()
	before := loadBackendDeadlineClaimDomainSnapshot(t, runner.pool)
	check := func() {
		t.Helper()
		if err := runner.observeRunningRuntimeLoss(ctx); err != nil {
			t.Fatal(err)
		}
		if live.lost.Load() || len(control.Fences) != 0 || loadBackendDeadlineClaimDomainSnapshot(t, runner.pool) != before {
			t.Fatal("absence on an unrelated Docker Engine consumed a live Run")
		}
	}
	engine.Inspection.EngineID = "other-engine"
	check()
	if _, err := runner.pool.Exec(ctx, `UPDATE runtime_instances SET docker_engine_id=NULL`); err != nil {
		t.Fatal(err)
	}
	check()
	// An exact, still-present labelled container can prove legacy ownership.
	engine.Inspection = workerapp.RuntimeInspection{EngineID: "engine-lost", Exists: true, ContainerID: live.containerID, Generation: 1, ObservedAt: runner.now()}
	if err := runner.observeRunningRuntimeLoss(ctx); err != nil || !live.lost.Load() {
		t.Fatalf("legacy labelled exit: %v", err)
	}
	var pinned string
	if err := runner.pool.QueryRow(ctx, `SELECT docker_engine_id FROM runtime_instances`).Scan(&pinned); err != nil || pinned != "engine-lost" {
		t.Fatalf("legacy pin=%q %v", pinned, err)
	}
}

type duringLossInspection func()

func (inspect duringLossInspection) InspectRuntimeLoss(context.Context, string, string) (workerapp.RuntimeInspection, error) {
	inspect()
	return workerapp.RuntimeInspection{EngineID: "engine-lost", ObservedAt: time.Now()}, nil
}

// Commit a real terminal event between candidate discovery and Docker's
// response. It must remain applicable on its original stream.
func TestLiveRuntimeLossYieldsToAcceptedTerminal(t *testing.T) {
	for _, tc := range []struct {
		name, code        string
		running, wantLost bool
	}{
		{"exit after ignored signal", "acp_eof", false, true},
		{"ACP closed while container stays up", "acp_eof", true, true},
		{"other ignored error is not an exit", "acp_prompt_failed", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkLiveLossTerminalRace(t, tc.code, tc.running, tc.wantLost, "")
		})
	}
}

func TestAcceptedACPEOFSurvivesDisconnectAndDeadline(t *testing.T) {
	for _, mode := range []string{"startup", "startup-disconnected", "disconnected", "update-before-eof", "startup-update", "startup-disconnected-update", "startup-heartbeat", "startup-ack", "startup-model", "disconnected-model", "rollback-model", "tampered-update", "invalid-heartbeat", "unknown-update", "past-deadline"} {
		t.Run(mode, func(t *testing.T) {
			checkLiveLossTerminalRace(t, "acp_eof", true, true, mode)
		})
	}
}

func TestBackendDeadlineSettlementLiveValidatesLegacySnapshotAtRecovery(t *testing.T) {
	runner, live, _, _ := newLiveLossRunner(t)
	ctx := context.Background()
	runner.environment, _, _, _ = newDeadlineCleanupTestEnvironment(t)

	sourceRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(sourceRoot, "main.go"), []byte("package disconnectfixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sourceDigest, err := workspaceSourceDigest(sourceRoot)
	if err != nil {
		t.Fatal(err)
	}
	runner.configuration.WorkspaceSourceRoot = sourceRoot
	if _, err := runner.environment.storage.Materialize(live.identity.WorkerSessionID); err != nil {
		t.Fatal(err)
	}

	claim, err := workerapp.NewBackendDeadlineClaimRecord(workerapp.ClaimBackendDeadlineCommand{
		TenantID:          "tenant-local",
		WorkerSessionID:   live.identity.WorkerSessionID,
		WorkerRunID:       "run-deadline-claim",
		AgentSessionID:    "agent-session-deadline-claim",
		AgentTurnID:       "turn-deadline-claim",
		RuntimeInstanceID: live.identity.RuntimeInstanceID,
		RuntimeGeneration: uint64(live.identity.RuntimeGeneration),
		ChannelEpoch:      live.identity.ChannelEpoch,
		DeadlineAt:        runner.now().UTC().Truncate(time.Microsecond),
		SourceRef:         "test-recovery",
	}, runner.now().UTC().Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	settlement := workerapp.TurnSettlement{
		WorkerSessionID: live.identity.WorkerSessionID,
		WorkerRunID:     "run-deadline-claim",
		AgentSessionID:  "agent-session-deadline-claim",
		Source:          claim.Source,
	}
	setCheckpoint := func(digest string) {
		t.Helper()
		if _, err := runner.pool.Exec(ctx, `UPDATE worker_runs SET start_snapshot=jsonb_build_object('working_copy_checkpoint_digest',$1::text)`, "sha256:"+digest); err != nil {
			t.Fatal(err)
		}
	}

	setCheckpoint(sourceDigest)
	if liveRuntime, err := runner.backendDeadlineSettlementLive(ctx, settlement); err != nil || liveRuntime.sourceRoot != sourceRoot || liveRuntime.sourceDigest != sourceDigest {
		t.Fatalf("matching legacy snapshot was not recovered: root=%q digest=%q err=%v", liveRuntime.sourceRoot, liveRuntime.sourceDigest, err)
	}
	setCheckpoint(strings.Repeat("f", 64))
	if _, err := runner.backendDeadlineSettlementLive(ctx, settlement); !errors.Is(err, workerapp.ErrTurnSettlementConflict) {
		t.Fatalf("wrong legacy snapshot digest was not rejected during recovery: %v", err)
	}
	runner.configuration.WorkspaceSourceRoot = ""
	setCheckpoint(sourceDigest)
	if _, err := runner.backendDeadlineSettlementLive(ctx, settlement); !errors.Is(err, workerapp.ErrTurnSettlementConflict) {
		t.Fatalf("missing legacy snapshot root was not rejected during recovery: %v", err)
	}
}

func startLossProof(t *testing.T, journal workerapp.RuntimeControlJournalService, authority workerapp.RuntimeControlAuthority, e contractsv1.RuntimeControlEnvelope) {
	t.Helper()
	ctx := context.Background()
	e.Kind, e.MessageType, e.MessageID, e.IdempotencyKey, e.Sequence = "command", "agent_turn.start", "begin", "begin", 0
	e.SentAt = time.Time{}
	e.Payload = json.RawMessage(`{}`)
	encoded, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	start, err := journal.ReserveCommand(ctx, workerapp.ReserveRuntimeControlCommandCommand{Authority: authority, MessageID: e.MessageID, IdempotencyKey: e.IdempotencyKey, Envelope: encoded})
	if err != nil {
		t.Fatal(err)
	}
	proof := contractsv1.RuntimeControlActiveTurn{
		WorkerRunID: e.WorkerRunID, AgentSessionID: e.AgentSessionID, AgentTurnID: e.AgentTurnID,
		StartCommandSequence: start.Sequence, StartMessageID: start.MessageID, StartIdempotencyKey: start.IdempotencyKey, StartEnvelopeDigest: start.Fingerprint, Phase: contractsv1.RuntimeControlTurnEffectActive,
	}
	if _, err = journal.ReconcileEffect(ctx, workerapp.ReconcileRuntimeControlEffectCommand{Authority: authority, CommandSequence: start.Sequence, MessageID: start.MessageID, AgentTurnID: string(e.AgentTurnID), Phase: workerapp.RuntimeControlEffectActive, ActiveTurn: &proof}); err != nil {
		t.Fatal(err)
	}
}

func checkLiveLossTerminalRace(t *testing.T, code string, running, wantLost bool, mode string) {
	t.Helper()
	now := time.Now().UTC()
	remaining := time.Hour
	if mode == "past-deadline" {
		now = now.Add(-3 * time.Second).Truncate(time.Microsecond).Add(123 * time.Nanosecond)
		remaining = time.Second
	}
	runner, live, engine, control := newLiveLossRunnerAt(t, now, remaining)
	ctx := context.Background()
	journal := newRuntimeControlJournalService(runner.pool, runner.now)
	channel := resumeDeadlineClaimGraph(t, journal, "test-only-loss-control")
	authority := runtimeControlAuthorityForDeadlineSourceTest(channel)
	const message = "terminal-during-loss-inspection"
	terminal := contractsv1.RuntimeControlEnvelope{
		SchemaVersion: contractsv1.RuntimeControlSchemaVersion, MessageID: message, IdempotencyKey: message, Kind: "event", Sequence: 1,
		WorkerSessionID: "session-deadline-claim", WorkerRunID: "run-deadline-claim", RuntimeInstanceID: "runtime-deadline-claim",
		RuntimeGeneration: 1, ChannelEpoch: 7, AgentSessionID: "agent-session-deadline-claim", AgentTurnID: "turn-deadline-claim",
		MessageType: "agent_turn.terminal", Payload: json.RawMessage(`{"update_kind":"error","update":{"code":"` + code + `"}}`), SentAt: runner.now(),
	}
	hasPredecessor := mode != "" && mode != "past-deadline" && mode != "startup" && mode != "startup-disconnected" && mode != "disconnected"
	wantStatus := "agent_update_committed"
	if hasPredecessor {
		before := terminal
		before.MessageID, before.IdempotencyKey, before.MessageType = "update-before", "update-before", "agent.update"
		before.Payload = json.RawMessage(`{"update_kind":"agent_message_chunk","update":{"text":"partial"}}`)
		switch mode {
		case "startup-heartbeat", "invalid-heartbeat":
			before.Kind, before.MessageType, before.AgentTurnID = "heartbeat", "runtime.heartbeat", "runtime-heartbeat"
			before.Payload = json.RawMessage(`{"heartbeat_sequence":7}`)
			if mode == "invalid-heartbeat" {
				before.Payload = json.RawMessage(`{"heartbeat_sequence":0}`)
			}
			wantStatus = "adapter_replay_applied"
		case "startup-ack", "startup-model", "disconnected-model", "rollback-model":
			startLossProof(t, journal, authority, terminal)
			before.AckSequence, terminal.AckSequence = 1, 1
			if mode == "startup-ack" {
				before.Kind, before.MessageType = "ack", "runtime.control.ack"
				before.Payload = json.RawMessage(`{"through_sequence":1}`)
				wantStatus = "adapter_replay_applied"
			} else {
				before.MessageType = "model.observation"
				before.Payload, _ = json.Marshal(workerapp.ModelObservation{
					ObservationID: "observation-eof", WorkerSessionID: string(before.WorkerSessionID), WorkerRunID: string(before.WorkerRunID), AgentTurnID: string(before.AgentTurnID), RuntimeID: string(before.RuntimeInstanceID), Generation: 1,
					Model: "fixture-model", Route: "local", Input: json.RawMessage(`{}`), Output: json.RawMessage(`{"answer":"partial"}`), StartedAt: runner.now().Add(-time.Second), EndedAt: runner.now(), Status: "ok",
				})
				wantStatus = "model_observation_recorded"
			}
		case "unknown-update":
			before.MessageType = "unknown"
		}
		wire, err := json.Marshal(before)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = journal.AcceptEvent(ctx, workerapp.AcceptRuntimeControlEventCommand{
			Authority: authority, Sequence: 1, MessageID: before.MessageID, IdempotencyKey: before.IdempotencyKey, Envelope: wire,
		}); err != nil {
			t.Fatal(err)
		}
		terminal.Sequence = 2
		if mode == "rollback-model" {
			invalid := terminal
			invalid.Kind, invalid.MessageType, invalid.MessageID, invalid.IdempotencyKey = "ack", "runtime.control.ack", "bad-ack", "bad-ack"
			invalid.Payload = json.RawMessage(`{"through_sequence":5}`)
			wire, err := json.Marshal(invalid)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = journal.AcceptEvent(ctx, workerapp.AcceptRuntimeControlEventCommand{Authority: authority, Sequence: 2, MessageID: invalid.MessageID, IdempotencyKey: invalid.IdempotencyKey, Envelope: wire}); err != nil {
				t.Fatal(err)
			}
			terminal.Sequence = 3
		}
	}
	envelope, err := json.Marshal(terminal)
	if err != nil {
		t.Fatal(err)
	}
	runner.loss.Provisioner = duringLossInspection(func() {
		_, err := journal.AcceptEvent(ctx, workerapp.AcceptRuntimeControlEventCommand{
			Authority: authority, Sequence: terminal.Sequence, MessageID: message, IdempotencyKey: message, Envelope: envelope,
		})
		if err != nil {
			t.Fatal(err)
		}
	})
	if mode == "past-deadline" {
		_, _ = runner.loss.Provisioner.InspectRuntimeLoss(ctx, live.identity.RuntimeInstanceID, live.containerID)
	} else if err := runner.observeRunningRuntimeLoss(ctx); err != nil {
		t.Fatal(err)
	}
	if live.lost.Load() || len(control.Fences) != 0 {
		t.Fatal("in-flight inspection fenced an accepted terminal event")
	}
	runner.loss.Provisioner = engine
	if err := runner.observeRunningRuntimeLoss(ctx); err != nil {
		t.Fatal(err)
	}
	if len(engine.InspectionIDs) != 0 {
		t.Fatal("pending settlement did not exclude the Turn")
	}
	if mode == "disconnected" || mode == "startup-disconnected" || (hasPredecessor && mode != "startup-update") {
		if _, err = journal.Disconnect(ctx, authority); err != nil {
			t.Fatal(err)
		}
	}
	if mode != "" {
		runner.environment, _, _, _ = newDeadlineCleanupTestEnvironment(t)
		sourceRoot := t.TempDir()
		if err := os.WriteFile(filepath.Join(sourceRoot, "main.go"), []byte("package disconnectfixture\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		sourceDigest, err := workspaceSourceDigest(sourceRoot)
		if err != nil {
			t.Fatal(err)
		}
		runner.configuration.WorkspaceSourceRoot = sourceRoot
		runner.configuration.repositoryDigest = sourceDigest
		storage, err := runner.environment.storage.Materialize(live.identity.WorkerSessionID)
		if err != nil {
			t.Fatal(err)
		}
		if mode == "startup-model" || mode == "rollback-model" {
			runner.configuration.LangfusePublicKey = "test-only-local-observation-scanner"
			materializeCleanupRegistry(t, runner.environment, storage, live.identity)
		}
		if _, err = runner.pool.Exec(ctx, `UPDATE worker_runs SET start_snapshot=jsonb_build_object('working_copy_checkpoint_digest',$1::text)`, "sha256:"+sourceDigest); err != nil {
			t.Fatal(err)
		}
	}
	switch mode {
	case "startup", "startup-disconnected", "startup-update", "startup-disconnected-update", "startup-heartbeat", "startup-ack", "startup-model":
		if _, err = runner.prepareSettlementStartupBarrier(ctx); err != nil {
			t.Fatal(err)
		}
	case "disconnected", "update-before-eof", "tampered-update", "invalid-heartbeat", "unknown-update", "disconnected-model", "rollback-model":
		if mode == "tampered-update" {
			if _, err = runner.pool.Exec(ctx, `UPDATE runtime_control_messages SET envelope=jsonb_set(envelope::jsonb,'{payload,update,text}','"changed"') WHERE sequence=1`); err != nil {
				t.Fatal(err)
			}
		}
		if err = runner.observeRunningRuntimeLoss(ctx); err != nil {
			t.Fatal(err)
		}
	default:
		if _, err = journal.ApplyEvent(ctx, workerapp.ApplyRuntimeControlEventCommand{
			Authority: authority, Sequence: 1, MessageID: message, IdempotencyKey: message + "/apply",
			Outcome: json.RawMessage(`{"status":"ignored_runtime_recovery_signal","effect_disposition":"ignore"}`),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if mode == "past-deadline" {
		command := platformpostgres.ScheduledCommand{
			ID: "deadline-command-claim", TenantID: "tenant-local", CommandType: workerpostgres.CommandAgentTurnDeadline, TargetType: "AgentTurn", TargetID: "turn-deadline-claim", ExpectedRevision: 1, Payload: []byte(`{}`), FencingToken: 1,
		}
		// Use the persisted timestamp as the poller does. The Go seed can
		// carry nanoseconds while PostgreSQL stores microseconds.
		if err = runner.pool.QueryRow(ctx, `SELECT due_at FROM scheduled_commands WHERE scheduled_command_id=$1`, command.ID).Scan(&command.DueAt); err != nil {
			t.Fatal(err)
		}
		if err = newBackendDeadlineClaimHandler(runner.pool, time.Now).HandleScheduledCommand(ctx, command); err != nil {
			t.Fatal(err)
		}
	}
	if mode == "tampered-update" || mode == "invalid-heartbeat" || mode == "unknown-update" || mode == "rollback-model" {
		var candidates int
		if err := runner.pool.QueryRow(ctx, `SELECT count(*) FROM observation_candidates`).Scan(&candidates); err != nil || candidates != 0 {
			t.Fatalf("invalid batch left %d receipts: %v", candidates, err)
		}
		var applied int
		if err := runner.pool.QueryRow(ctx, `SELECT event_applied_sequence FROM runtime_control_channels`).Scan(&applied); err != nil || applied != 0 || live.lost.Load() {
			t.Fatalf("invalid predecessor advanced cursor %d: %v", applied, err)
		}
		return
	}
	if hasPredecessor {
		var applied bool
		if err := runner.pool.QueryRow(ctx, `SELECT event_applied_sequence=2 AND
 (SELECT effect_status='applied' AND outcome->>'status'=$1 FROM runtime_control_messages WHERE direction='event' AND sequence=1)
 FROM runtime_control_channels`, wantStatus).Scan(&applied); err != nil || !applied {
			t.Fatalf("missing ordered predecessor: %v", err)
		}
		switch wantStatus {
		case "model_observation_recorded":
			var safe bool
			if mode == "startup-model" {
				if err := runner.pool.QueryRow(ctx, `SELECT count(*)=1 AND bool_and(frame IS NOT NULL AND receipt IS NOT NULL) FROM observation_candidates WHERE kind='model'`).Scan(&safe); err != nil || !safe {
					t.Fatalf("missing sealed model observation: %v", err)
				}
			} else if err := runner.pool.QueryRow(ctx, `SELECT count(*)=1 AND bool_and(error_code='scanner_unavailable' AND frame IS NULL AND receipt IS NULL) FROM observation_candidates`).Scan(&safe); err != nil || !safe {
				t.Fatalf("missing safe observation gap: %v", err)
			}
		case "adapter_replay_applied":
			if mode == "startup-heartbeat" {
				var correct bool
				if err := runner.pool.QueryRow(ctx, `SELECT heartbeat_sequence=7 AND last_control_sequence=1 AND last_received_at=(SELECT created_at FROM runtime_control_messages WHERE direction='event' AND sequence=1) FROM runtime_heartbeat_observations`).Scan(&correct); err != nil || !correct {
					t.Fatalf("heartbeat timestamp: %v", err)
				}
			}
		}
	}
	if mode != "" {
		var done bool
		err = runner.pool.QueryRow(ctx, `SELECT phase='completed' AND terminal_event_disposition='ignore' FROM worker_turn_settlements`).Scan(&done)
		if err != nil || !done {
			t.Fatalf("accepted EOF not settled: %t %v", done, err)
		}
	}
	// The shim and its heartbeat can outlive the agent process.
	if running {
		engine.Inspection = workerapp.RuntimeInspection{EngineID: "engine-lost",
			Exists: true, Running: true, ContainerID: live.containerID, Generation: 1, ObservedAt: runner.now(),
		}
	}
	if err := runner.observeRunningRuntimeLoss(ctx); err != nil {
		t.Fatal(err)
	}
	if live.lost.Load() != wantLost || (len(control.Fences) == 1) != wantLost {
		t.Fatalf("after %s with container running=%t: lost=%v fences=%v", code, running, live.lost.Load(), control.Fences)
	}
}

func TestStartupQuarantinesMissingUnpinnedRuntime(t *testing.T) {
	ctx := context.Background()
	runner, live, engine, control := newLiveLossRunner(t)
	delete(runner.runtimes, live.identity.RuntimeInstanceID)
	runner.reconciler = workerapp.UnownedRuntimeReconciler{Store: runner.loss.Store, Cleaner: engine, Control: control, IDs: randomIDs{}, Now: runner.now}
	if _, err := runner.pool.Exec(ctx, `UPDATE runtime_instances SET docker_engine_id=NULL`); err != nil {
		t.Fatal(err)
	}
	if err := runner.rejectUnownedRuntimes(ctx); err != nil {
		t.Fatal(err)
	}
	if len(control.Fences) != 0 || len(engine.CleanupRequests) != 0 || !runner.runtimeAdoptionBlocked(live.identity.RuntimeInstanceID) {
		t.Fatal("unknown Engine authorized cleanup, or left a busy adoption loop")
	}
	var untouched bool
	if err := runner.pool.QueryRow(ctx, `SELECT docker_engine_id IS NULL AND NOT cleanup_confirmed AND status='active' AND (SELECT status='running' AND revision=3 FROM tasks) FROM runtime_instances`).Scan(&untouched); err != nil || !untouched {
		t.Fatalf("unproven absence mutated the task: %v", err)
	}
}

func TestStartupPinsVerifiedLegacyRuntimeBeforeLaterRemoval(t *testing.T) {
	runner, live, engine, control := newLiveLossRunner(t)
	ctx := context.Background()
	if _, err := runner.pool.Exec(ctx, `UPDATE runtime_instances SET docker_engine_id=NULL`); err != nil {
		t.Fatal(err)
	}
	id := live.identity
	seen := workerapp.RuntimeInspection{Generation: 1, Exists: true, Running: true, EngineID: "engine-lost", ContainerID: live.containerID, ObservedAt: runner.now()}
	engine.Inspection = seen
	if _, err := runner.inspectStartupEngine(ctx, id.WorkerSessionID, id.RuntimeInstanceID, live.containerID, 1, ""); err != nil {
		t.Fatal(err)
	}
	seen.EngineID = "foreign"
	if err := workerpostgres.PinRestoredRuntimeEngine(ctx, runner.pool, id.WorkerSessionID, id.RuntimeInstanceID, seen); !errors.Is(err, platformpostgres.ErrRevisionConflict) {
		t.Fatalf("ownership overwritten: %v", err)
	}
	if actual, err := workerpostgres.RuntimeOwnerEngine(ctx, runner.pool, id.WorkerSessionID, id.RuntimeInstanceID); err != nil || actual != "engine-lost" {
		t.Fatalf("missing legacy receipt: %s %v", actual, err)
	}
	engine.Inspection = workerapp.RuntimeInspection{EngineID: "engine-lost", ObservedAt: runner.now()}
	if err := runner.observeRunningRuntimeLoss(ctx); err != nil || !live.lost.Load() || len(control.Fences) != 1 {
		t.Fatalf("same Engine removal not settled: %v", err)
	}
}

func TestStartupFindsExitBeforeFreshHeartbeat(t *testing.T) {
	for _, stage := range []string{"before-reconnect", "after-reconnect"} {
		t.Run(stage, func(t *testing.T) {
			runner, live, engine, control := newLiveLossRunner(t)
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			candidate := startupRuntimeCandidate{Restore: liveRuntimeRestoreRequest{
				WorkerSessionID: live.identity.WorkerSessionID, WorkerRunID: "run-deadline-claim", RuntimeInstanceID: live.identity.RuntimeInstanceID, RuntimeGeneration: 1, ControlChannelEpoch: 7,
			}, ContainerID: live.containerID, SessionStatus: "running", RunStatus: "running", TurnStatus: "consumed", SessionRevision: 4, RunRevision: 2, TurnRevision: 2, TurnID: "turn-deadline-claim",
				LivenessAnchor: runner.now(), RuntimeRevision: 5, RuntimeStatus: "active", ActiveTurn: &pendingTurn{}}
			var active bool
			var err error
			if stage == "before-reconnect" {
				hub := controlgrpc.NewHub()
				credential := deadlineCleanupCredential(t, live.identity)
				if err := hub.RegisterCredential(credential); err != nil {
					t.Fatal(err)
				}
				result, restoreErr := restoreStartupRuntime(ctx, candidate, startupRestoreDependencies{
					prepare: func(context.Context, liveRuntimeRestoreRequest) (preparedRuntime, error) {
						return preparedRuntime{Credential: credential}, nil
					},
					inspect: func(context.Context, string) (workerapp.RuntimeInspection, error) {
						return workerapp.RuntimeInspection{Exists: true, Running: true, ContainerID: live.containerID, Generation: 1}, nil
					},
					waitEvents: hub.WaitEvents, fence: hub.Fence, fenceIfNotLive: hub.FenceIfNotLive,
					observeExit: runner.observeRestoringExit, now: runner.now,
					openFailure: func(context.Context, workerpostgres.DetectedRuntimeFailure) (bool, error) {
						t.Fatal("exit crossed into heartbeat timeout")
						return false, nil
					},
				}, defaultStartupReconnectPolicy())
				active, err = result.Reconnected, restoreErr
			} else {
				active, err = runner.awaitRestoredRuntimeActive(ctx, candidate)
			}
			if err != nil || active || len(engine.InspectionIDs) != 1 || len(control.Fences) != 1 {
				t.Fatalf("awaiting fresh heartbeat: active=%t inspections=%d fences=%d err=%v", active, len(engine.InspectionIDs), len(control.Fences), err)
			}
			var waiting bool
			if err := runner.pool.QueryRow(ctx, `SELECT status='waiting_user' AND waiting_reason->>'code'='runtime_lost' FROM tasks`).Scan(&waiting); err != nil || !waiting {
				t.Fatalf("exit did not reach Task: %v", err)
			}
		})
	}
}

func TestStartupQuarantinesUnhealthyRuntimeOnWrongEngine(t *testing.T) {
	runner, live, engine, control := newLiveLossRunner(t)
	delete(runner.runtimes, live.identity.RuntimeInstanceID)
	ctx := context.Background()
	if _, err := runner.pool.Exec(ctx, `UPDATE runtime_instances SET status='unhealthy',revision=revision+1`); err != nil {
		t.Fatal(err)
	}
	runner.reconciler = workerapp.UnownedRuntimeReconciler{Store: runner.loss.Store, Cleaner: engine, Control: control, IDs: randomIDs{}, Now: runner.now}
	engine.Err = workerapp.ErrRuntimeEngineMismatch
	if err := runner.rejectUnownedRuntimes(ctx); err != nil {
		t.Fatal(err)
	}
	if err := runner.rejectUnownedRuntimes(ctx); err != nil {
		t.Fatal(err)
	}
	if len(control.Fences) != 0 || len(engine.CleanupRequests) != 1 || engine.CleanupRequests[0].EngineID != "engine-lost" || runner.beginRuntimeAdoption(live.identity.RuntimeInstanceID) {
		t.Fatal("wrong Engine led to fencing or another cleanup attempt")
	}
	var intact bool
	if err := runner.pool.QueryRow(ctx, `SELECT status='unhealthy' AND docker_engine_id='engine-lost' AND NOT cleanup_confirmed AND (SELECT status='running' AND revision=3 FROM tasks) FROM runtime_instances`).Scan(&intact); err != nil || !intact {
		t.Fatalf("changed the unverified Runtime: %v", err)
	}
}

func TestStartupQuarantinesWrongEngineBeforeCredentials(t *testing.T) {
	runner, live, engine, control := newLiveLossRunner(t)
	delete(runner.runtimes, live.identity.RuntimeInstanceID)
	engine.Inspection.EngineID = "foreign"
	ctx := context.Background()
	c := startupRuntimeCandidate{ContainerID: live.containerID, Restore: liveRuntimeRestoreRequest{
		WorkerSessionID: live.identity.WorkerSessionID, RuntimeInstanceID: live.identity.RuntimeInstanceID, RuntimeGeneration: 1, ControlChannelEpoch: 7,
	}}
	_, result, owner, err := runner.restoreStartupRuntimeCandidate(ctx, c)
	if err != nil || owner != nil || !result.Deferred || result.Reconnected {
		t.Fatalf("wrong Engine restore: %+v %v", result, err)
	}
	if err := runner.rejectUnownedRuntimes(ctx); err != nil {
		t.Fatal(err)
	}
	if len(engine.InspectionIDs) != 1 || len(engine.CleanupRequests) != 0 || len(control.Fences) != 0 || runner.beginRuntimeAdoption(live.identity.RuntimeInstanceID) {
		t.Fatal("unverified Runtime crossed startup boundary")
	}
}

func TestLiveRuntimeLossKeepsCleanupOwnerAfterRestart(t *testing.T) {
	runner, live, engine, control := newLiveLossRunner(t)
	ctx := context.Background()
	if err := runner.observeRunningRuntimeLoss(ctx); err != nil {
		t.Fatal(err)
	}
	live.lost.Store(false) // simulate a lost response after the database commit
	engine.CleanupResult = workerapp.RuntimeCleanupObservation{ContainerExists: true, ObservedAt: runner.now()}
	runner.cleanup = workerapp.RuntimeCleanupService{
		Store: workerpostgres.NewRuntimeCleanupStore(runner.pool), Cleaner: engine, Control: control, IDs: randomIDs{},
		Now: runner.now, RetryDelay: time.Minute,
	}
	if err := runner.cleanupTerminalRuntime(ctx); err != nil {
		t.Fatal(err)
	}
	if !live.lost.Load() {
		t.Fatal("committed loss left the Turn waiter behind")
	}
	runner.runtimes = nil
	if err := runner.rejectUnownedRuntimes(ctx); err != nil {
		t.Fatal(err)
	}
	var payload []byte
	if err := runner.pool.QueryRow(ctx, `SELECT payload FROM scheduled_commands
WHERE command_type='runtime_cleanup_reconcile' AND status='pending'`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	var lease workerapp.RuntimeCleanupLease
	if err := json.Unmarshal(payload, &lease); err != nil {
		t.Fatal(err)
	}
	// A one-revision gap without a matching cancellation is still stale.
	stale := lease
	stale.ExpectedSessionRevision--
	if _, err := runner.cleanup.Store.FinishRuntimeCleanup(ctx, workerapp.FinishRuntimeCleanupRecord{
		Lease: stale, FenceStatus: "confirmed", Now: runner.now(),
		Observation: workerapp.RuntimeCleanupObservation{Confirmed: true, ObservedAt: runner.now()},
	}); !errors.Is(err, platformpostgres.ErrRevisionConflict) {
		t.Fatalf("unrelated session revision accepted: %v", err)
	}
	cancelLostTask(t, runner, 4)
	engine.CleanupResult = workerapp.RuntimeCleanupObservation{Confirmed: true, ObservedAt: runner.now()}
	result, err := runner.cleanup.Reconcile(ctx, lease)
	if err != nil || !result.Confirmed || len(engine.CleanupRequests) != 2 {
		t.Fatalf("cleanup after restart: %+v %v", result, err)
	}
	// The cancellation can already have reached the UI. Without a new
	// event the old Session revision hides Close even after cleanup.
	target, err := workerpostgres.NewRuntimeCleanupStore(runner.pool).ReadCloseTarget(ctx, workerapp.CloseSessionCommand{
		TenantID: "tenant-local", ActorID: "user-local", WorkspaceID: "workspace-1", SessionID: live.identity.WorkerSessionID,
	})
	if err != nil || target.Check(target.Revision) != nil {
		t.Fatalf("confirmed target: %+v %v", target, err)
	}
	var refreshed bool
	err = runner.pool.QueryRow(ctx, `SELECT count(*)=1 FROM outbox_events WHERE aggregate_type='WorkerSession'
	AND event_type='WorkerSessionRuntimeReleased.v1' AND aggregate_id=$1
	AND (payload->>'session_revision')::bigint=$2`, live.identity.WorkerSessionID, target.Revision).Scan(&refreshed)
	if err != nil || !refreshed {
		t.Fatalf("no projection refresh for confirmed cleanup revision %d: %v", target.Revision, err)
	}
}

func TestLiveRuntimeLossAllowsInitiatorCancellation(t *testing.T) {
	for _, before := range []bool{true, false} {
		runner, _, _, _ := newLiveLossRunner(t)
		ctx := context.Background()

		if before {
			cancelLostTask(t, runner, 3)
		}
		if err := runner.observeRunningRuntimeLoss(ctx); err != nil {
			t.Fatal(err)
		}
		if !before {
			cancelLostTask(t, runner, 4)
		}
		var ok bool
		err := runner.pool.QueryRow(ctx, `
SELECT (SELECT status='cancelled' FROM tasks)
 AND (SELECT status='lost' AND active_worker_run_id IS NULL AND bound_task_id IS NULL FROM worker_sessions)
 AND NOT EXISTS (SELECT 1 FROM worker_user_commands WHERE command_type='interrupt' AND status='accepted')`).Scan(&ok)
		if err != nil || !ok {
			t.Fatalf("cancel before=%t stale binding or interrupt: %v", before, err)
		}
	}
}

func TestLiveRuntimeLossRetiresCommandsAndAllowsOnlyConfirmedClose(t *testing.T) {
	for _, mode := range []string{"no-reservation", "reservation", "backend-restart"} {
		t.Run(mode, func(t *testing.T) {
			runner, live, engine, control := newLiveLossRunner(t)
			ctx := context.Background()
			exec := func(query string) {
				t.Helper()
				if _, err := runner.pool.Exec(ctx, query); err != nil {
					t.Fatal(err)
				}
			}
			exec(`INSERT INTO worker_session_continuity_quotas VALUES('tenant-local','user-local',10,1,1,'policy',now());
INSERT INTO worker_user_commands
 (command_id,tenant_id,user_id,worker_session_id,worker_run_id,agent_turn_id,command_type,
 expected_session_revision,expected_run_revision,expected_turn_revision,queue_sequence,status,idempotency_key,created_at,updated_at)
SELECT op,'tenant-local','user-local','session-deadline-claim','run-deadline-claim','turn-deadline-claim',
 op,4,2,2,seq,st,op,now(),now() FROM (VALUES ('queue',1,'accepted'),('interrupt',NULL,'dispatched')) val(op,seq,st)`)
			pinned := mode != "no-reservation"
			if pinned {
				exec(`UPDATE tasks SET task_spec_snapshot='{"agent_config":{"profile_id":"deepseek-yhc-coding-v1"}}';
INSERT INTO session_dispatch_permits(permit_id,worker_session_id,target_kind,target_id,session_queue_sequence,queue_revision,expected_session_revision,runtime_generation,capacity_admission_ref,status,idempotency_key,expires_at,created_at)
VALUES('permit-lost','session-deadline-claim','task','task-deadline-claim',1,1,1,1,'capacity','revoked','p',now()+interval '1 minute',now());
INSERT INTO first_report_capacity_reservations VALUES('permit-lost','engine-lost','task-deadline-claim',1,'local_standard_v1','digest',1,1,1,now(),now())`)
			}
			store := workerpostgres.NewRuntimeCleanupStore(runner.pool)
			closer := workerapp.CloseSessionService{Store: store}
			cmd := workerapp.CloseSessionCommand{TenantID: "tenant-local", ActorID: "user-local", WorkspaceID: "workspace-1", SessionID: live.identity.WorkerSessionID, IdempotencyKey: "owner-close-lost"}
			check := func(want bool) {
				t.Helper()
				target, err := store.ReadCloseTarget(ctx, cmd)
				if err != nil || (target.Check(target.Revision) == nil) != want {
					t.Fatalf("close eligibility want=%v target=%+v err=%v", want, target, err)
				}
				cmd.ExpectedRevision = target.Revision
			}
			engine.CleanupResult = workerapp.RuntimeCleanupObservation{Confirmed: true, ObservedAt: runner.now()}
			runner.cleanup = workerapp.RuntimeCleanupService{Store: store, Cleaner: engine, Control: control, IDs: randomIDs{}, Now: runner.now, RetryDelay: time.Minute}
			if mode == "backend-restart" {
				delete(runner.runtimes, live.identity.RuntimeInstanceID)
				runner.reconciler = workerapp.UnownedRuntimeReconciler{Store: runner.loss.Store, Cleaner: engine, Control: control, IDs: randomIDs{}, Now: runner.now}
				if err := runner.rejectUnownedRuntimes(ctx); err != nil {
					t.Fatal(err)
				}
			} else if err := runner.observeRunningRuntimeLoss(ctx); err != nil {
				t.Fatal(err)
			}
			check(false)
			cancelLostTask(t, runner, 4)
			check(false)
			if _, err := closer.Close(ctx, cmd); !errors.Is(err, workerapp.ErrCloseBusy) {
				t.Fatalf("unconfirmed loss close: %v", err)
			}
			if err := runner.cleanupTerminalRuntime(ctx); err != nil {
				t.Fatal(err)
			}
			if pinned {
				for _, r := range engine.CleanupRequests {
					if r.EngineID != "engine-lost" {
						t.Errorf("cleanup missed engine: %+v", r)
					}
				}
				exec(`UPDATE first_report_capacity_reservations SET engine_id='other'`)
				check(false)
				exec(`UPDATE first_report_capacity_reservations SET engine_id='engine-lost'`)
			}
			check(true)
			var valid bool
			if err := runner.pool.QueryRow(ctx, `SELECT reserved_count=1 AND EXISTS(SELECT 1 FROM first_report_capacity_reservations)=$1
			AND (SELECT count(*)=2 FROM worker_user_commands WHERE status='rejected')
			AND (SELECT outcome->>'delivery'='unknown' FROM worker_user_commands WHERE command_type='interrupt')
			FROM worker_session_continuity_quotas`, pinned).Scan(&valid); err != nil || !valid {
				t.Fatalf("loss leaked quota or left a pending command: %v", err)
			}
			for i := 0; i < 2; i++ {
				if _, err := closer.Close(ctx, cmd); err != nil {
					t.Fatal(err)
				}
			}
			err := runner.pool.QueryRow(ctx, `SELECT reserved_count=0 AND NOT EXISTS(SELECT 1 FROM first_report_capacity_reservations)
			AND (SELECT count(*)=1 FROM outbox_events WHERE event_type='WorkerSessionClosed.v1')
			AND (SELECT status='closed' FROM worker_sessions)
			AND (NOT $1 OR (SELECT cleanup_diagnostic->'released_yhc_coding_capacity'->>'permit_id'='permit-lost' FROM runtime_instances))
			FROM worker_session_continuity_quotas`, pinned).Scan(&valid)
			if err != nil || !valid {
				t.Fatalf("close did not release exactly once: %v", err)
			}
		})
	}
}

func cancelLostTask(t *testing.T, runner *runtimeRunner, rev uint64) {
	ctx := context.Background()
	t.Helper()
	actions := taskapp.TaskActionService{Store: taskpostgres.NewStore(runner.pool), IDs: randomIDs{}, Now: runner.now}
	_, err := actions.Cancel(ctx, taskapp.CancelTaskCommand{
		TaskID: "task-deadline-claim", Actor: taskapp.Actor{TenantID: "tenant-local", UserID: "user-local"},
		ExpectedTaskRevision: rev, IdempotencyKey: "cancel-live-loss",
	})
	if err != nil {
		t.Fatal(err)
	}
}
