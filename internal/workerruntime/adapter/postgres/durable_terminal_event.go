package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	contractsv1 "github.com/abietic/switchback/internal/contracts/v1"
	platformpostgres "github.com/abietic/switchback/internal/platform/postgres"
	"github.com/abietic/switchback/internal/workerruntime/application"
)

type DurableTerminalEventLoader struct {
	pool                *pgxpool.Pool
	now                 func() time.Time
	observationPreparer application.ModelObservationPreparer
	observationCommit   ObservationCommitParticipant
}

// WithDisconnectedACPEOF limits backend replay after a disconnect to ignoring
// an already accepted pre-deadline ACP exit. The old stream never regains write
// authority. Normal terminal delivery still requires a connected owner.
func (loader DurableTerminalEventLoader) WithDisconnectedACPEOF(preparer application.ModelObservationPreparer, commit ObservationCommitParticipant) *DurableTerminalEventLoader {
	loader.observationPreparer, loader.observationCommit = preparer, commit
	return &loader
}

func NewDurableTerminalEventLoader(
	pool *pgxpool.Pool,
	now func() time.Time,
) *DurableTerminalEventLoader {
	return &DurableTerminalEventLoader{pool: pool, now: now}
}

func (loader *DurableTerminalEventLoader) LoadDurableTerminalEvent(
	ctx context.Context,
	header application.DurableTerminalEventHeader,
) (application.WorkerControlEvent, error) {
	if loader == nil || loader.pool == nil || loader.now == nil {
		return application.WorkerControlEvent{},
			fmt.Errorf("durable terminal event loader dependencies are required")
	}
	var result application.WorkerControlEvent
	var replay *RuntimeControlJournal
	var applied uint64
	err := platformpostgres.InTransaction(
		ctx,
		loader.pool,
		func(tx platformpostgres.Tx) error {
			settlement, err := readTurnSettlement(
				ctx,
				tx,
				header.SettlementID,
				true,
			)
			if err != nil {
				return err
			}
			if !durableTerminalHeaderMatchesSettlement(
				header,
				settlement,
			) {
				return application.ErrTurnSettlementConflict
			}
			if err := validateDurableTerminalSettlementSource(
				settlement,
			); err != nil {
				return err
			}

			var (
				channelWorkerSessionID   string
				channelRuntimeGeneration uint64
				channelEpoch             uint64
				processNonce             string
				streamAttempt            uint64
				ownerFence               uint64
				channelStatus            string
				eventCommittedSequence   uint64
				eventCommittedDigest     string
				eventAppliedSequence     uint64
				messageID                string
				eventIdempotencyKey      string
				messageFingerprint       string
				messageCursorDigest      string
				encodedEnvelope          json.RawMessage
				effectStatus             string
				messageCreatedAt         time.Time
			)
			err = tx.QueryRow(ctx, `
SELECT
  channel.worker_session_id,
  channel.runtime_generation,
  channel.channel_epoch,
  COALESCE(channel.process_nonce,''),
  channel.stream_attempt,
  channel.owner_fence,
  channel.status,
  channel.event_committed_sequence,
  channel.event_committed_digest,
  channel.event_applied_sequence,
  message.message_id,
  message.idempotency_key,
  message.fingerprint,
  message.cursor_digest,
  message.envelope,
  message.effect_status,
  message.created_at
FROM worker_turn_settlements settlement
JOIN runtime_control_channels channel
  ON channel.runtime_instance_id=settlement.runtime_instance_id
JOIN runtime_control_messages message
  ON message.runtime_instance_id=settlement.runtime_instance_id
 AND message.direction=settlement.terminal_event_direction
 AND message.sequence=settlement.terminal_event_sequence
WHERE settlement.settlement_id=$1
  AND settlement.revision=$2
  AND settlement.worker_session_id=$3
  AND settlement.worker_run_id=$4
  AND settlement.agent_session_id=$5
  AND settlement.agent_turn_id=$6
  AND settlement.runtime_instance_id=$7
  AND settlement.runtime_generation=$8
  AND settlement.channel_epoch=$9
  AND settlement.terminal_event_direction='event'
  AND settlement.terminal_event_sequence=$10
  AND settlement.terminal_message_id=$11
  AND settlement.terminal_idempotency_key=$12
  AND settlement.terminal_envelope_digest=$13
  AND settlement.source_kind=$14
  AND settlement.source_state_digest=$15`,
				header.SettlementID,
				header.ExpectedSettlementRevision,
				header.WorkerSessionID,
				header.WorkerRunID,
				header.AgentSessionID,
				header.AgentTurnID,
				header.RuntimeInstanceID,
				header.RuntimeGeneration,
				header.ChannelEpoch,
				header.EventSequence,
				header.MessageID,
				header.EventIdempotencyKey,
				header.EnvelopeDigest,
				header.SourceKind,
				header.SourceStateDigest,
			).Scan(
				&channelWorkerSessionID,
				&channelRuntimeGeneration,
				&channelEpoch,
				&processNonce,
				&streamAttempt,
				&ownerFence,
				&channelStatus,
				&eventCommittedSequence,
				&eventCommittedDigest,
				&eventAppliedSequence,
				&messageID,
				&eventIdempotencyKey,
				&messageFingerprint,
				&messageCursorDigest,
				&encodedEnvelope,
				&effectStatus,
				&messageCreatedAt,
			)
			if errors.Is(err, pgx.ErrNoRows) {
				return application.ErrTurnSettlementConflict
			}
			if err != nil {
				return fmt.Errorf(
					"read durable terminal journal message: %w",
					err,
				)
			}
			replayEOF := loader.observationPreparer != nil && loader.observationCommit != nil && (channelStatus == "disconnected" ||
				((channelStatus == "connected" || channelStatus == "resuming") && eventAppliedSequence+1 < header.EventSequence)) &&
				header.SourceKind == application.TurnSettlementSourceRuntimeEvent &&
				settlement.Phase == application.TurnSettlementAccepted && effectStatus == "received"
			if channelWorkerSessionID != header.WorkerSessionID ||
				channelRuntimeGeneration != header.RuntimeGeneration ||
				channelEpoch != header.ChannelEpoch ||
				(channelStatus != "connected" &&
					channelStatus != "resuming" && !replayEOF) ||
				processNonce == "" ||
				streamAttempt == 0 ||
				ownerFence == 0 {
				return application.ErrRuntimeControlStaleOwner
			}
			terminalCursorDigest, err := runtimeControlCursorDigest(
				ctx,
				tx,
				header.RuntimeInstanceID,
				application.RuntimeControlDirectionEvent,
				header.EventSequence,
			)
			if err != nil {
				return err
			}
			committedCursorDigest, err := runtimeControlCursorDigest(
				ctx,
				tx,
				header.RuntimeInstanceID,
				application.RuntimeControlDirectionEvent,
				eventCommittedSequence,
			)
			if err != nil {
				return err
			}
			if messageID != header.MessageID ||
				eventIdempotencyKey != header.EventIdempotencyKey ||
				messageFingerprint != header.EnvelopeDigest ||
				eventCommittedSequence < header.EventSequence ||
				terminalCursorDigest != messageCursorDigest ||
				committedCursorDigest != eventCommittedDigest {
				return application.ErrRuntimeControlMessageConflict
			}
			switch effectStatus {
			case "received":
				if eventAppliedSequence >= header.EventSequence || (!replayEOF && eventAppliedSequence+1 != header.EventSequence) {
					return application.ErrRuntimeControlSequenceGap
				}
			case "applied":
				if eventAppliedSequence < header.EventSequence {
					return application.ErrRuntimeControlCursorConflict
				}
			default:
				return application.ErrRuntimeControlMessageConflict
			}
			envelope, err := contractsv1.DecodeRuntimeControlEnvelope(
				encodedEnvelope,
			)
			if err != nil {
				return application.ErrRuntimeControlMessageConflict
			}
			fingerprint, err :=
				contractsv1.RuntimeControlEnvelopeDigest(envelope)
			if err != nil ||
				fingerprint != messageFingerprint ||
				envelope.Kind != "event" ||
				envelope.MessageType != "agent_turn.terminal" ||
				string(envelope.WorkerSessionID) !=
					header.WorkerSessionID ||
				string(envelope.WorkerRunID) != header.WorkerRunID ||
				string(envelope.AgentSessionID) !=
					header.AgentSessionID ||
				string(envelope.AgentTurnID) != header.AgentTurnID ||
				string(envelope.RuntimeInstanceID) !=
					header.RuntimeInstanceID ||
				uint64(envelope.RuntimeGeneration) !=
					header.RuntimeGeneration ||
				envelope.ChannelEpoch != header.ChannelEpoch ||
				envelope.Sequence != header.EventSequence ||
				envelope.MessageID != header.MessageID ||
				envelope.IdempotencyKey !=
					header.EventIdempotencyKey {
				return application.ErrRuntimeControlMessageConflict
			}
			if err := validateDurableTerminalObservedAt(
				settlement,
				messageCreatedAt.UTC(),
			); err != nil {
				return err
			}
			journal := NewRuntimeControlJournal(loader.pool)
			if replayEOF {
				var payload struct {
					Kind   string `json:"update_kind"`
					Update struct {
						Code string `json:"code"`
					} `json:"update"`
				}
				if json.Unmarshal(envelope.Payload, &payload) != nil || payload.Kind != "error" || payload.Update.Code != "acp_eof" {
					return application.ErrRuntimeControlStaleOwner
				}
				journal.lossEOF = &header
				journal.lossEOFStatus = channelStatus
				journal.observation = loader.observationCommit
				replay, applied = journal, eventAppliedSequence
			}
			result = application.WorkerControlEvent{
				Envelope: envelope,
				Payload: append(
					json.RawMessage(nil),
					envelope.Payload...,
				),
				Delivery: &durableTerminalEventDelivery{
					journal: application.RuntimeControlJournalService{
						Store: journal,
						Now:   loader.now,
					},
					authority: application.RuntimeControlAuthority{
						WorkerSessionID:   header.WorkerSessionID,
						RuntimeInstanceID: header.RuntimeInstanceID,
						RuntimeGeneration: header.RuntimeGeneration,
						ChannelEpoch:      header.ChannelEpoch,
						ProcessNonce:      processNonce,
						StreamAttempt:     streamAttempt,
						OwnerFence:        ownerFence,
					},
					sequence:       header.EventSequence,
					messageID:      header.MessageID,
					idempotencyKey: header.EventIdempotencyKey,
				},
			}
			return nil
		},
	)
	if err == nil && replay != nil && applied+1 < header.EventSequence {
		err = replay.prepareLossObservations(ctx, loader.observationPreparer, applied)
	}
	if err != nil {
		return application.WorkerControlEvent{}, err
	}
	return result, nil
}

// Scan with the original registry outside both transactions. Only an identical
// envelope under the original stream fence can commit the prepared evidence.
func (journal *RuntimeControlJournal) prepareLossObservations(ctx context.Context, preparer application.ModelObservationPreparer, applied uint64) error {
	h := journal.lossEOF
	rows, err := journal.pool.Query(ctx, `SELECT envelope, fingerprint FROM runtime_control_messages
 WHERE runtime_instance_id=$1 AND direction='event' AND sequence>$2 AND sequence<$3
 AND envelope->>'message_type'='model.observation' ORDER BY sequence`, h.RuntimeInstanceID, applied, h.EventSequence)
	if err != nil {
		return err
	}
	events, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (application.RuntimeControlMessage, error) {
		var msg application.RuntimeControlMessage
		err := row.Scan(&msg.Envelope, &msg.Fingerprint)
		return msg, err
	})
	if err != nil {
		return err
	}
	journal.lossCaptures = make(map[string]application.RuntimeObservationCapture, len(events))
	for _, m := range events {
		e, err := contractsv1.DecodeRuntimeControlEnvelope(m.Envelope)
		if err != nil || e.Kind != "event" || string(e.WorkerSessionID) != h.WorkerSessionID ||
			string(e.RuntimeInstanceID) != h.RuntimeInstanceID || uint64(e.RuntimeGeneration) != h.RuntimeGeneration || e.ChannelEpoch != h.ChannelEpoch {
			return application.ErrRuntimeControlIdentityConflict
		}
		digest, err := contractsv1.RuntimeControlEnvelopeDigest(e)
		if err != nil || digest != m.Fingerprint {
			return application.ErrRuntimeControlMessageConflict
		}
		journal.lossCaptures[digest] = preparer.PrepareModelObservation(ctx, application.WorkerControlEvent{Envelope: e, Payload: e.Payload}).Clone()
	}
	return nil
}

// Only a delivery reconstructed from the exact inbox row gets this scope.
// Check the observed fence, outcome and deadline under the same
// locks used by normal Apply. A reconnect, successor or commit must win.
func (journal *RuntimeControlJournal) lockLossEOF(ctx context.Context, tx platformpostgres.Tx, record application.ApplyRuntimeControlEventRecord) (application.RuntimeControlChannelState, error) {
	h, a := journal.lossEOF, record.Command.Authority
	state, err := lockRuntimeControlChannel(ctx, tx, runtimeControlIdentity{
		workerSessionID: h.WorkerSessionID, runtimeID: h.RuntimeInstanceID, generation: h.RuntimeGeneration, channelEpoch: h.ChannelEpoch,
	})
	if err != nil {
		return state, err
	}
	var outcome struct {
		Status string `json:"status"`
	}
	if state.Status != journal.lossEOFStatus || state.ProcessNonce != a.ProcessNonce || state.StreamAttempt != a.StreamAttempt || state.OwnerFence != a.OwnerFence ||
		record.Command.Sequence != h.EventSequence || record.Command.MessageID != h.MessageID || record.Command.TurnSettlement != nil ||
		record.EffectDisposition != application.RuntimeControlEffectDispositionIgnore || json.Unmarshal(record.Command.Outcome, &outcome) != nil || outcome.Status != "ignored_runtime_recovery_signal" {
		return state, application.ErrRuntimeControlStaleOwner
	}
	var current bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(
 SELECT 1 FROM worker_turn_settlements x
 JOIN agent_turns t ON t.agent_turn_id=x.agent_turn_id AND t.worker_run_id=x.worker_run_id
 JOIN worker_sessions s ON s.worker_session_id=x.worker_session_id AND s.active_worker_run_id=t.worker_run_id
 WHERE x.settlement_id=$1 AND x.revision=$2 AND x.phase='accepted' AND x.source_kind='runtime_event'
   AND s.active_runtime_instance_id=x.runtime_instance_id AND s.status='running'
   AND t.status IN ('delivered','consumed') AND x.accepted_at<t.deadline_at)`, h.SettlementID, h.ExpectedSettlementRevision).Scan(&current)
	if err == nil && !current {
		err = application.ErrTurnSettlementConflict
	}
	return state, err
}

// Apply transport receipts, observations and same-Turn effects atomically
// with the terminal. Unknown messages and broken proofs block the whole batch.
func (journal *RuntimeControlJournal) applyLossPredecessors(ctx context.Context, tx platformpostgres.Tx, state *application.RuntimeControlChannelState, terminal application.ApplyRuntimeControlEventRecord) error {
	h := journal.lossEOF
	previous, err := runtimeControlCursorDigest(ctx, tx, state.RuntimeInstanceID, application.RuntimeControlDirectionEvent, state.EventAppliedSequence)
	if err != nil {
		return err
	}
	for seq := state.EventAppliedSequence + 1; seq <= h.EventSequence; seq++ {
		m, err := readRuntimeControlMessage(ctx, tx, h.RuntimeInstanceID, application.RuntimeControlDirectionEvent, seq)
		if err != nil {
			return err
		}
		e, err := contractsv1.DecodeRuntimeControlEnvelope(m.Envelope)
		if err != nil || m.EffectStatus != "received" || e.Sequence != seq || e.MessageID != m.MessageID ||
			e.IdempotencyKey != m.IdempotencyKey || string(e.WorkerSessionID) != h.WorkerSessionID ||
			string(e.RuntimeInstanceID) != h.RuntimeInstanceID || uint64(e.RuntimeGeneration) != h.RuntimeGeneration ||
			e.ChannelEpoch != h.ChannelEpoch {
			return application.ErrRuntimeControlMessageConflict
		}
		fingerprint, err := contractsv1.RuntimeControlEnvelopeDigest(e)
		if err != nil || fingerprint != m.Fingerprint {
			return application.ErrRuntimeControlMessageConflict
		}
		previous, err = contractsv1.AdvanceRuntimeControlCursor(previous, contractsv1.RuntimeControlDirectionRuntimeToBackend, e)
		if err != nil || previous != m.CursorDigest {
			return application.ErrRuntimeControlCursorConflict
		}
		if seq == h.EventSequence {
			break
		}
		apply := application.ApplyRuntimeControlEventRecord{
			Command: application.ApplyRuntimeControlEventCommand{Authority: terminal.Command.Authority, Sequence: seq,
				MessageID: m.MessageID, IdempotencyKey: m.IdempotencyKey},
			AppliedAt: terminal.AppliedAt,
		}
		sameTurn := e.Kind == "event" && string(e.WorkerRunID) == h.WorkerRunID && string(e.AgentSessionID) == h.AgentSessionID && string(e.AgentTurnID) == h.AgentTurnID
		switch {
		case e.Kind == "heartbeat" && e.MessageType == "runtime.heartbeat" && e.AgentTurnID == "runtime-heartbeat":
			command, _, err := application.DecodeRuntimeHeartbeatEvent(application.WorkerControlEvent{Envelope: e}, m.CreatedAt)
			if err != nil {
				return err
			}
			if err := projectAcceptedHeartbeat(ctx, tx, command); err != nil {
				return err
			}
			apply.Command.Outcome = json.RawMessage(`{"status":"adapter_replay_applied"}`)
		case e.Kind == "ack" && e.MessageType == "runtime.control.ack":
			// Accept already projected the command acknowledgement.
			var ack struct {
				Through uint64 `json:"through_sequence"`
			}
			if json.Unmarshal(e.Payload, &ack) != nil || ack.Through == 0 || ack.Through > e.AckSequence {
				return application.ErrRuntimeControlMessageConflict
			}
			apply.Command.Outcome = json.RawMessage(`{"status":"adapter_replay_applied"}`)
		case e.Kind == "event" && e.MessageType == "model.observation":
			capture, ok := journal.lossCaptures[fingerprint]
			if !ok {
				return application.ErrRuntimeControlMessageConflict
			}
			apply.Command.ObservationCapture = &capture
			apply.Command.Outcome = json.RawMessage(`{"status":"model_observation_recorded"}`)
		case sameTurn && e.MessageType == "agent.update":
			apply.Command.Outcome = json.RawMessage(`{"status":"agent_update_committed"}`)
		case sameTurn && e.MessageType == "agent_turn.effect":
			apply.EffectDisposition = application.RuntimeControlEffectDispositionCommit
			apply.Command.Outcome = json.RawMessage(`{"status":"agent_turn_effect_committed","effect_disposition":"commit"}`)
		default:
			return application.ErrRuntimeControlSequenceGap
		}
		apply.OutcomeDigest = fmt.Sprintf("sha256:%x", sha256.Sum256(apply.Command.Outcome))
		var result application.RuntimeControlEventAcceptance
		if err = journal.applyLockedRuntimeControlEvent(ctx, tx, *state, apply, nil, false, &result); err != nil {
			return err
		}
		*state = result.Channel
	}
	return nil
}

func durableTerminalHeaderMatchesSettlement(
	header application.DurableTerminalEventHeader,
	settlement application.TurnSettlement,
) bool {
	return settlement.SettlementID == header.SettlementID &&
		settlement.Revision == header.ExpectedSettlementRevision &&
		settlement.WorkerSessionID == header.WorkerSessionID &&
		settlement.WorkerRunID == header.WorkerRunID &&
		settlement.AgentSessionID == header.AgentSessionID &&
		settlement.AgentTurnID == header.AgentTurnID &&
		settlement.RuntimeInstanceID == header.RuntimeInstanceID &&
		settlement.RuntimeGeneration == header.RuntimeGeneration &&
		settlement.ChannelEpoch == header.ChannelEpoch &&
		settlement.TerminalEventSequence == header.EventSequence &&
		settlement.TerminalMessageID == header.MessageID &&
		settlement.TerminalIdempotencyKey ==
			header.EventIdempotencyKey &&
		settlement.TerminalEnvelopeDigest == header.EnvelopeDigest &&
		settlement.Source.Kind == header.SourceKind &&
		settlement.Source.StateDigest == header.SourceStateDigest
}

func validateDurableTerminalSettlementSource(
	settlement application.TurnSettlement,
) error {
	if err := application.ValidateTurnSettlementSource(
		settlement.Source,
	); err != nil {
		return err
	}
	switch settlement.Source.Kind {
	case application.TurnSettlementSourceRuntimeEvent:
		if settlement.Source.Ref != settlement.TerminalMessageID ||
			settlement.Source.Digest !=
				settlement.TerminalEnvelopeDigest {
			return application.ErrTurnSettlementSourceConflict
		}
	case application.TurnSettlementSourceBackendDeadline:
		state, err := application.DecodeBackendDeadlineSourceState(
			settlement.Source,
		)
		if err != nil ||
			state.Phase !=
				application.BackendDeadlineSourceTerminalObserved ||
			state.RuntimeInstanceID != settlement.RuntimeInstanceID ||
			state.RuntimeGeneration != settlement.RuntimeGeneration ||
			state.ChannelEpoch != settlement.ChannelEpoch {
			return application.ErrTurnSettlementSourceConflict
		}
	default:
		return application.ErrTurnSettlementSourceConflict
	}
	return nil
}

func validateDurableTerminalObservedAt(
	settlement application.TurnSettlement,
	messageCreatedAt time.Time,
) error {
	switch settlement.Source.Kind {
	case application.TurnSettlementSourceRuntimeEvent:
		if !settlement.Source.OccurredAt.Equal(messageCreatedAt) {
			return application.ErrTurnSettlementSourceConflict
		}
	case application.TurnSettlementSourceBackendDeadline:
		state, err := application.DecodeBackendDeadlineSourceState(
			settlement.Source,
		)
		if err != nil ||
			!state.TerminalObservedAt.Equal(messageCreatedAt) ||
			messageCreatedAt.Before(settlement.Source.OccurredAt) {
			return application.ErrTurnSettlementSourceConflict
		}
	default:
		return application.ErrTurnSettlementSourceConflict
	}
	return nil
}

type durableTerminalEventDelivery struct {
	journal        application.RuntimeControlJournalService
	authority      application.RuntimeControlAuthority
	sequence       uint64
	messageID      string
	idempotencyKey string
}

func (delivery *durableTerminalEventDelivery) Apply(
	ctx context.Context,
	outcome json.RawMessage,
) error {
	return delivery.apply(ctx, outcome, nil)
}

func (delivery *durableTerminalEventDelivery) ApplyTurnSettlement(
	ctx context.Context,
	outcome json.RawMessage,
	authority application.TurnSettlementApplyAuthority,
) error {
	return delivery.apply(ctx, outcome, &authority)
}

func (delivery *durableTerminalEventDelivery) apply(
	ctx context.Context,
	outcome json.RawMessage,
	settlement *application.TurnSettlementApplyAuthority,
) error {
	if delivery == nil {
		return fmt.Errorf("durable terminal event delivery is not configured")
	}
	_, err := delivery.journal.ApplyEvent(
		ctx,
		application.ApplyRuntimeControlEventCommand{
			Authority:      delivery.authority,
			Sequence:       delivery.sequence,
			MessageID:      delivery.messageID,
			IdempotencyKey: delivery.idempotencyKey,
			Outcome: append(
				json.RawMessage(nil),
				outcome...,
			),
			TurnSettlement: settlement,
		},
	)
	return err
}

// Durable database loads do not reserve an in-memory Hub delivery lease.
// RuntimeControlJournal.ApplyEvent owns idempotency and any retry.
func (*durableTerminalEventDelivery) ReleaseForRetry() {}

var _ application.DurableTerminalEventStore = (*DurableTerminalEventLoader)(nil)
var _ application.TurnSettlementWorkerControlEventDelivery = (*durableTerminalEventDelivery)(nil)
