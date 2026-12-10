package localproduct

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"regexp"
	"slices"

	workerpostgres "github.com/abietic/switchback/internal/workerruntime/adapter/postgres"
	workerapp "github.com/abietic/switchback/internal/workerruntime/application"
	"github.com/jackc/pgx/v5"
)

// All entries are explicitly enrolled editors of the one configured workspace.
type SubscriptionUsers struct {
	digests map[string][32]byte
	actors  []string
}

var subscriptionIdentity = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

func loadSubscriptionUsers(path, tenant, workspace string) (*SubscriptionUsers, error) {
	if err := absolutePath("subscription users file", path); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 64<<10 {
		return nil, fmt.Errorf("subscription users file must be a private regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var doc struct {
		Tenant    string `json:"tenant_id"`
		Workspace string `json:"workspace_id"`
		Users     []struct {
			Actor  string `json:"user_id"`
			Digest string `json:"token_sha256"`
		} `json:"users"`
	}
	dec := json.NewDecoder(io.LimitReader(file, 64<<10+1))
	dec.DisallowUnknownFields()
	if dec.Decode(&doc) != nil || dec.Decode(new(any)) != io.EOF || doc.Tenant != tenant || doc.Workspace != workspace || !subscriptionIdentity.MatchString(tenant) || len(doc.Users) == 0 {
		return nil, fmt.Errorf("invalid subscription enrollment file or deployment scope")
	}
	users := &SubscriptionUsers{digests: make(map[string][32]byte)}
	seen := make(map[[32]byte]bool)
	for _, entry := range doc.Users {
		digest, err := hex.DecodeString(entry.Digest)
		if err != nil || len(digest) != 32 || !subscriptionIdentity.MatchString(entry.Actor) {
			return nil, fmt.Errorf("invalid subscription user or credential digest")
		}
		key := [32]byte(digest)
		_, duplicate := users.digests[entry.Actor]
		if duplicate || seen[key] {
			return nil, fmt.Errorf("duplicate subscription identity or credential")
		}
		seen[key] = true
		users.digests[entry.Actor] = key
		users.actors = append(users.actors, entry.Actor)
	}
	slices.Sort(users.actors)
	return users, nil
}

func (c Config) actorIDs() []string {
	if c.SubscriptionUsers == nil {
		return []string{c.Profile.ActorUserID}
	}
	return c.SubscriptionUsers.actors
}

func (c Config) allowsActor(actor string) bool {
	if c.SubscriptionUsers == nil {
		return actor == c.Profile.ActorUserID
	}
	_, ok := c.SubscriptionUsers.digests[actor]
	return ok
}

func (app *App) subscriptionHTTP(handlers map[string]http.Handler) http.Handler {
	allowed := make(map[string]http.Handler)
	for actor, handler := range handlers {
		routes := http.NewServeMux()
		for _, pattern := range []string{
			"GET /api/v1/tasks/create-options", "POST /api/v1/tasks",
			"POST /api/v1/tasks/{task}/accept", "POST /api/v1/tasks/{task}/cancel", "POST /api/v1/tasks/{task}/rework",
			"GET /api/v1/artifacts/{artifact}/content",
		} {
			routes.Handle(pattern, handler)
		}
		for _, view := range []string{"home_dashboard", "task_summary", "worker_detail", "artifact_review"} {
			path := "GET /api/v1/views/" + view + "/{id}"
			routes.Handle(path, handler)
			routes.Handle(path+"/events", handler)
		}
		// The actor-bound Frontier performs the timeline ownership check.
		routes.Handle("GET /api/v1/views/worker_detail/{id}/timeline", handler)
		routes.HandleFunc("POST /api/v1/worker-sessions/{session}/close", func(w http.ResponseWriter, r *http.Request) { app.closeSubscriptionSession(w, r, actor) })
		allowed[actor] = routes
	}
	protect := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Add("Vary", "Authorization")
		if r.TLS == nil {
			http.Error(w, "HTTPS required", http.StatusForbidden)
			return
		}
		actor, password, ok := r.BasicAuth()
		digest, known := app.configuration.SubscriptionUsers.digests[actor]
		actual := sha256.Sum256([]byte(password))
		if subtle.ConstantTimeCompare(digest[:], actual[:]) != 1 || !ok || !known || len(password) < 32 {
			w.Header().Set("WWW-Authenticate", `Basic realm="Switchback", charset="UTF-8"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		if err := protect.Check(r); err != nil {
			http.Error(w, "cross-origin request denied", http.StatusForbidden)
			return
		}
		if r.Method == "POST" {
			contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if contentType != "application/json" {
				http.Error(w, "JSON required", http.StatusUnsupportedMediaType)
				return
			}
		}
		allowed[actor].ServeHTTP(w, r)
	})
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
