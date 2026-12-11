package gatewayhttp

import (
	"context"
	"errors"
	"mime"
	"net/http"

	workerapp "github.com/abietic/switchback/internal/workerruntime/application"
)

// GET reads current close eligibility even for Worker views persisted before the
// workbench supported close. POST rechecks the same target under the Session lock.
type SessionCloseOptions struct {
	WorkspaceID string
	ReadTarget  func(context.Context, workerapp.CloseSessionCommand) (workerapp.SessionCloseTarget, error)
	Close       func(context.Context, workerapp.CloseSessionCommand) (workerapp.CloseSessionResult, error)
}

func (o SessionCloseOptions) register(mux *http.ServeMux, actor FixedActor) {
	const path = "/api/v1/worker-sessions/{worker_session_id}/close"
	handle := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		id := r.PathValue("worker_session_id")
		if !canonical(id) || len(id) > 256 {
			writeCommandError(w, 400, "invalid_request", "")
			return
		}
		if o.Close == nil || o.ReadTarget == nil || o.WorkspaceID == "" {
			writeCommandError(w, 503, "command_service_unavailable", "")
			return
		}
		cmd := workerapp.CloseSessionCommand{TenantID: actor.TenantID, ActorID: actor.UserID, WorkspaceID: o.WorkspaceID, SessionID: id}
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			target, err := o.ReadTarget(r.Context(), cmd)
			if err != nil {
				closeError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"worker_session_id": id, "session_revision": target.Revision, "can_close": target.Check(target.Revision) == nil})
			return
		}
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" {
			writeCommandError(w, http.StatusUnsupportedMediaType, "invalid_request", "")
			return
		}
		var body struct {
			ExpectedRevision uint64 `json:"expected_session_revision"`
			IdempotencyKey   string `json:"idempotency_key"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if decodeRequest(w, r, &body) != nil || body.ExpectedRevision == 0 || !canonical(body.IdempotencyKey) || len(body.IdempotencyKey) > 256 {
			writeCommandError(w, http.StatusBadRequest, "invalid_request", "")
			return
		}
		cmd.ExpectedRevision, cmd.IdempotencyKey = body.ExpectedRevision, body.IdempotencyKey
		result, err := o.Close(r.Context(), cmd)
		if err != nil {
			closeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	}
	mux.HandleFunc("GET "+path, handle)
	mux.Handle("POST "+path, http.NewCrossOriginProtection().Handler(http.HandlerFunc(handle)))
}

func closeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, workerapp.ErrCloseTargetUnavailable):
		writeCommandError(w, 404, "target_unavailable", "")
	case errors.Is(err, workerapp.ErrCloseStale):
		writeCommandError(w, 409, "stale_target", "")
	case errors.Is(err, workerapp.ErrCloseBusy), errors.Is(err, workerapp.ErrCloseKeyConflict):
		writeCommandError(w, 409, "command_conflict", "")
	default:
		writeCommandError(w, 503, "command_service_unavailable", "")
	}
}
