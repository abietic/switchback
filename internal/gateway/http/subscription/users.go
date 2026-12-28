// Package subscription binds an enrolled platform user to the dedicated subscription API.
package subscription

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

// All entries are explicitly enrolled editors of the one configured workspace.
type Users struct {
	tenant      string
	controlRoot string
	digests     map[string][32]byte
	actors      []string
}

var subscriptionIdentity = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

func LoadUsers(path, tenant, workspace string) (*Users, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("subscription users file must have a clean absolute path")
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
	users := &Users{tenant: tenant, controlRoot: "/run/sb-accounts", digests: make(map[string][32]byte)}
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

func (users *Users) Actors() []string { return slices.Clone(users.actors) }
func (users *Users) Allows(actor string) bool {
	_, ok := users.digests[actor]
	return ok
}

func (users *Users) Handler(handlers map[string]http.Handler) http.Handler {
	allowed := make(map[string]http.Handler)
	for actor, handler := range handlers {
		routes := http.NewServeMux()
		for _, pattern := range []string{
			"GET /api/v1/tasks/create-options", "POST /api/v1/tasks",
			"GET /api/v1/projects", "GET /api/v1/projects/{project_id}/versions/{version_id}",
			"GET /api/v1/projects/{project_id}/tasks/{task_id}",
			"POST /api/v1/tasks/{task}/accept", "POST /api/v1/tasks/{task}/cancel", "POST /api/v1/tasks/{task}/rework",
			"GET /api/v1/artifacts/{artifact}/content",
			"GET /api/v1/worker-sessions/{session}/close", "POST /api/v1/worker-sessions/{session}/close",
		} {
			routes.Handle(pattern, handler)
		}
		for _, view := range []string{"home_dashboard", "task_summary", "worker_detail", "artifact_review", "artifact_detail"} {
			path := "GET /api/v1/views/" + view + "/{id}"
			routes.Handle(path, handler)
			routes.Handle(path+"/events", handler)
		}
		// The actor-bound Frontier performs the timeline ownership check.
		routes.Handle("GET /api/v1/views/worker_detail/{id}/timeline", handler)
		routes.HandleFunc("HEAD /api/v1/subscription", func(w http.ResponseWriter, r *http.Request) {
			if socket, err := os.Lstat(filepath.Join(users.controlRoot, controlScope(users.tenant, actor), "ctl")); err != nil || socket.Mode()&os.ModeSocket == 0 {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("X-Switchback-Account", "available")
			w.WriteHeader(http.StatusNoContent)
		})
		for _, command := range []struct{ pattern, action string }{
			{"GET /api/v1/subscription", "status"},
			{"POST /api/v1/subscription/connect", "connect"},
			{"POST /api/v1/subscription/reconnect", "reconnect"},
		} {
			routes.HandleFunc(command.pattern, func(w http.ResponseWriter, r *http.Request) { users.account(w, r, actor, command.action) })
		}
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
		digest, known := users.digests[actor]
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
