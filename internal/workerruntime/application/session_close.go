package application

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrCloseTargetUnavailable = errors.New("WorkerSession close target is unavailable")
	ErrCloseStale             = errors.New("stale WorkerSession revision")
	ErrCloseBusy              = errors.New("WorkerSession is not idle and unbound")
	ErrCloseKeyConflict       = errors.New("close idempotency key conflicts with another request")
)

type CloseSessionCommand struct {
	TenantID         string
	ActorID          string
	WorkspaceID      string
	SessionID        string
	IdempotencyKey   string
	ExpectedRevision uint64
}

type CloseSessionResult struct {
	SessionID      string `json:"worker_session_id"`
	ClosedRevision uint64 `json:"closed_revision"`
	CleanupID      string `json:"cleanup_command_id,omitempty"`
}

type SessionCloseTarget struct {
	Status                 string
	Revision               uint64
	Busy                   bool
	Runtime                RuntimeCleanupRequest
	PinnedEngine           string
	ConfirmedLossCleanupID string
}

// CloseEngine is used outside the database transaction. The immutable Runtime
// identity it observes is checked again under the session lock before any effects.
type CloseEngine interface {
	ResolveCloseEngine(context.Context, string, RuntimeCleanupRequest) (string, error)
	RuntimeCleaner
}

type SessionCloseStore interface {
	ReadCloseTarget(context.Context, CloseSessionCommand) (SessionCloseTarget, error)
	CommitSessionClose(context.Context, CloseSessionCommand, SessionCloseTarget, string, string) (CloseSessionResult, error)
	ReadCloseCleanup(context.Context, string) (RuntimeCleanupLease, bool, error)
	FinishRuntimeCleanup(context.Context, FinishRuntimeCleanupRecord) (RuntimeCleanupResult, error)
}
type CloseSessionService struct {
	Store  SessionCloseStore
	Engine CloseEngine
}

func (s CloseSessionService) Close(ctx context.Context, c CloseSessionCommand) (CloseSessionResult, error) {
	var result CloseSessionResult
	for _, field := range []string{c.TenantID, c.ActorID, c.WorkspaceID, c.SessionID, c.IdempotencyKey} {
		if field == "" || strings.TrimSpace(field) != field || len(field) > 256 {
			return result, fmt.Errorf("invalid WorkerSession close identity")
		}
	}
	if c.ExpectedRevision == 0 {
		return result, fmt.Errorf("expected session revision is required")
	}
	encoded, err := json.Marshal(c)
	if err != nil {
		return result, err
	}
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256(encoded))
	target, err := s.Store.ReadCloseTarget(ctx, c)
	if err != nil {
		return result, err
	}
	var engineID string

	if target.Status != "closed" {
		if err = target.Check(c.ExpectedRevision); err != nil {
			return result, err
		}
		if target.Runtime.RuntimeInstanceID != "" {
			if s.Engine == nil {
				return result, fmt.Errorf("runtime cleanup needs its Docker Engine")
			}
			engineID, err = s.Engine.ResolveCloseEngine(ctx, target.PinnedEngine, target.Runtime)
			if err != nil {
				// A concurrent successful close may have removed a legacy runtime.
				// Let the store replay its committed receipt in that case.
				current, readErr := s.Store.ReadCloseTarget(ctx, c)
				if readErr != nil || current.Status != "closed" {
					return result, err
				}
			}
		}
	}
	result, err = s.Store.CommitSessionClose(ctx, c, target, digest, engineID)
	if err != nil {
		return CloseSessionResult{}, err
	}
	if result.CleanupID != "" {
		err = s.finishCloseCleanup(ctx, result.CleanupID)
	}
	return result, err
}

func (t SessionCloseTarget) Check(rev uint64) error {
	if t.Revision != rev {
		return ErrCloseStale
	}
	reconciledLoss := t.Status == "lost" && t.ConfirmedLossCleanupID != "" && t.Runtime.RuntimeInstanceID == ""
	if t.Busy || (t.Status != "interactive" && t.Status != "idle" && !reconciledLoss) {
		return ErrCloseBusy
	}
	return nil
}

// The close transaction has already fenced the channel and persisted the cleanup
// lease. Command retries resume its latest revision, including after process loss.
func (s CloseSessionService) finishCloseCleanup(ctx context.Context, id string) error {
	lease, done, err := s.Store.ReadCloseCleanup(ctx, id)
	if err != nil || done {
		return err
	}
	if s.Engine == nil || lease.EngineID == "" {
		return fmt.Errorf("runtime cleanup pending: Docker Engine required")
	}
	observation, err := s.Engine.Cleanup(ctx, RuntimeCleanupRequest{
		EngineID:            lease.EngineID,
		RuntimeInstanceID:   lease.RuntimeInstanceID,
		ExpectedContainerID: lease.ExpectedContainerID,
		Generation:          lease.RuntimeGeneration,
	})
	if err != nil {
		return fmt.Errorf("session closed, runtime cleanup pending: %w", err)
	}
	if !observation.Confirmed || observation.ContainerExists || observation.SecretVolumeExists {
		return fmt.Errorf("session closed, runtime cleanup pending")
	}
	_, err = s.Store.FinishRuntimeCleanup(ctx, FinishRuntimeCleanupRecord{Lease: lease, Observation: observation, FenceStatus: "confirmed", Now: time.Now().UTC()})
	if err != nil {
		// Another caller or the scheduled reconciler may have confirmed the same lease.
		if _, done, readErr := s.Store.ReadCloseCleanup(ctx, id); readErr == nil && done {
			return nil
		}
	}
	return err
}
