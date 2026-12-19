//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/abietic/switchback/internal/testsupport/postgrestest"
	workerpostgres "github.com/abietic/switchback/internal/workerruntime/adapter/postgres"
	workerapp "github.com/abietic/switchback/internal/workerruntime/application"
)

func TestTurnSettlementClockRollback(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 44, 29, 941497000, time.UTC)
	accepted := now.Add(10 * time.Minute)
	before := accepted.Add(-645 * time.Millisecond)
	t.Run("claim_and_lease", func(t *testing.T) {
		pool := postgrestest.Open(t)
		started, _ := startActiveRecoveryFixture(t, pool, now)
		journal, authority := bindAndClaimRuntimeControl(t, pool, started, accepted)
		const id = "clock-terminal"
		_, err := journal.AcceptEvent(ctx, workerapp.AcceptRuntimeControlEventCommand{
			Authority: authority, Sequence: 1, MessageID: id, IdempotencyKey: id,
			Envelope: runtimeControlEnvelope(started, "event", 1, id, id, "agent_turn.terminal"),
		})
		if err != nil {
			t.Fatal(err)
		}
		svc := workerapp.TurnSettlementService{Store: workerpostgres.NewTurnSettlementRepository(pool), Now: func() time.Time { return before }}
		claimed, err := svc.ClaimNextPending(ctx, workerapp.ClaimNextPendingTurnSettlementCommand{OwnerID: "pending"})
		if err != nil {
			t.Fatal(err)
		}
		if !claimed.UpdatedAt.Equal(accepted) || !claimed.LeaseExpiresAt.Equal(before.Add(workerapp.TurnSettlementLeaseDuration)) {
			t.Fatalf("claim updated=%s lease=%s", claimed.UpdatedAt, claimed.LeaseExpiresAt)
		}
		cmd := workerapp.ClaimTurnSettlementCommand{SettlementID: claimed.SettlementID, ExpectedRevision: claimed.Revision, OwnerID: "other"}
		if _, err = svc.Claim(ctx, cmd); !errors.Is(err, workerapp.ErrTurnSettlementLeaseHeld) {
			t.Fatalf("lease stolen: %v", err)
		}
		cmd.OwnerID = claimed.LeaseOwnerID
		next, err := svc.Claim(ctx, cmd)
		if err != nil || !next.UpdatedAt.Equal(accepted) || next.LeaseFence != claimed.LeaseFence+1 {
			t.Fatalf("reclaim updated=%s fence=%d err=%v", next.UpdatedAt, next.LeaseFence, err)
		}
	})
	t.Run("apply_and_complete", func(t *testing.T) {
		pool := postgrestest.Open(t)
		f := prepareTerminalSettlementApplyFixture(t, pool, now, "clock-apply")
		s := f.Settlement
		rollback := s.AcceptedAt.Add(-645 * time.Millisecond)
		journal := workerapp.RuntimeControlJournalService{Store: workerpostgres.NewRuntimeControlJournal(pool), Now: func() time.Time { return rollback }}
		apply := f.Apply
		apply.TurnSettlement = &workerapp.TurnSettlementApplyAuthority{SettlementID: s.SettlementID, ExpectedRevision: s.Revision, LeaseOwnerID: s.LeaseOwnerID, LeaseFence: s.LeaseFence}
		if _, err := journal.ApplyEvent(ctx, apply); err != nil {
			t.Fatal(err)
		}
		done := completeAppliedTerminalSettlement(t, pool, f.Started, rollback)
		stored, err := workerpostgres.NewTurnSettlementRepository(pool).LoadTurnSettlement(ctx, s.SettlementID)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range []workerapp.TurnSettlement{done, stored} {
			if !v.AcceptedAt.Equal(s.AcceptedAt) || v.TerminalEventAppliedAt.Before(s.UpdatedAt) || v.CompletedAt.Before(v.TerminalEventAppliedAt) || !v.UpdatedAt.Equal(v.CompletedAt) {
				t.Fatalf("accepted=%s updated=%s applied=%s completed=%s", v.AcceptedAt, v.UpdatedAt, v.TerminalEventAppliedAt, v.CompletedAt)
			}
		}
	})
}
