package localproduct

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	workerpostgres "github.com/abietic/switchback/internal/workerruntime/adapter/postgres"
	workerapp "github.com/abietic/switchback/internal/workerruntime/application"
	"github.com/jackc/pgx/v5"
)

func (c Config) actorIDs() []string {
	if c.SubscriptionUsers == nil {
		return []string{c.Profile.ActorUserID}
	}
	return c.SubscriptionUsers.Actors()
}

func (c Config) allowsActor(actor string) bool {
	if c.SubscriptionUsers == nil {
		return actor == c.Profile.ActorUserID
	}
	return c.SubscriptionUsers.Allows(actor)
}

func (app *App) closeSubscriptionSession(w http.ResponseWriter, r *http.Request, actor string) {
	var body struct {
		Expected uint64 `json:"expected_session_revision"`
		Key      string `json:"idempotency_key"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF || body.Expected == 0 || body.Key == "" {
		http.Error(w, "invalid close request", http.StatusBadRequest)
		return
	}
	svc := workerapp.CloseSessionService{Store: workerpostgres.NewRuntimeCleanupStore(app.pool), Engine: app.runtime.provisioner}
	result, err := svc.Close(r.Context(), workerapp.CloseSessionCommand{TenantID: app.configuration.Profile.TenantID, ActorID: actor, WorkspaceID: app.configuration.WorkspaceID, SessionID: r.PathValue("session"), ExpectedRevision: body.Expected, IdempotencyKey: body.Key})
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		slog.Warn("subscription Session close incomplete", "worker_session_id", r.PathValue("session"), "error", err)
		http.Error(w, "session could not be closed", http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}
