package subscription

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSubscriptionSubjectsAreBoundAtHTTPSIngress(t *testing.T) {
	first, second := strings.Repeat("a", 43), strings.Repeat("b", 43)
	users := &Users{digests: map[string][32]byte{"alice": sha256.Sum256([]byte(first)), "bob": sha256.Sum256([]byte(second))}}
	handlers := map[string]http.Handler{}
	for _, actor := range []string{"alice", "bob"} {
		handlers[actor] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, actor) })
	}
	api := users.Handler(handlers, func(http.ResponseWriter, *http.Request, string) { t.Fatal("unexpected close") })
	for _, tc := range []struct {
		scheme, actor, password, method, path, origin string
		status                                        int
		want                                          string
	}{
		{"https", "alice", first, "GET", "/api/v1/tasks/create-options", "", 200, "alice"},
		{"https", "bob", second, "POST", "/api/v1/tasks", "https://test.invalid", 200, "bob"},
		{"https", "alice", second, "GET", "/api/v1/tasks/create-options", "", 401, ""},
		{"https", "", "", "GET", "/api/v1/tasks/create-options", "", 401, ""},
		{"http", "alice", first, "GET", "/api/v1/tasks/create-options", "", 403, ""},
		{"https", "bob", second, "POST", "/api/v1/tasks", "https://other.invalid", 403, ""},
		{"https", "bob", second, "POST", "/api/v1/assistant/conversations", "", 404, ""},
	} {
		req := httptest.NewRequest(tc.method, tc.scheme+"://test.invalid"+tc.path, nil)
		req.Header.Set("Content-Type", "application/json")
		if tc.actor != "" {
			req.SetBasicAuth(tc.actor, tc.password)
		}
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		result := httptest.NewRecorder()
		api.ServeHTTP(result, req)
		if result.Code != tc.status || (tc.want != "" && result.Body.String() != tc.want) {
			t.Fatalf("%s %s %s status=%d", tc.actor, tc.method, tc.path, result.Code)
		}
	}
}

func TestSubscriptionEnrollmentRequiresUniqueIdentitiesAndWorkspace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "users.json")
	entry := func(actor, key string) string {
		return fmt.Sprintf(`{"user_id":%q,"token_sha256":"%x"}`, actor, sha256.Sum256([]byte(key)))
	}
	for _, tc := range []struct {
		entries, workspace string
		ok                 bool
	}{
		{entry("alice", "a") + "," + entry("bob", "b"), "workspace", true},
		{entry("alice", "a") + "," + entry("alice", "b"), "workspace", false},
		{entry("alice", "a") + "," + entry("bob", "a"), "workspace", false},
		{entry("alice", "a"), "another", false},
	} {
		doc := fmt.Sprintf(`{"tenant_id":"tenant","workspace_id":%q,"users":[%s]}`, tc.workspace, tc.entries)
		if err := os.WriteFile(path, []byte(doc), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := LoadUsers(path, "tenant", "workspace")
		if (err == nil) != tc.ok {
			t.Fatalf("workspace %s: error %v", tc.workspace, err)
		}
	}
}
