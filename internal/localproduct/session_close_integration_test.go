//go:build integration

package localproduct

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abietic/switchback/internal/gateway/http/subscription"
	"github.com/abietic/switchback/internal/platform/config"
	"github.com/abietic/switchback/internal/testsupport/postgrestest"
)

// Exercise the actual HTTPS authentication middleware, each actor's composed
// Gateway and the database owner filter for the same known Session identifier.
func TestSubscriptionWorkbenchCloseIsOwnerScoped(t *testing.T) {
	pool := postgrestest.Open(t)
	profile, err := config.LoadSingleUserLocalProfile(mapLookup(nil))
	if err != nil {
		t.Fatal(err)
	}
	owner, peer := profile.ActorUserID, "peer"
	first, second := strings.Repeat("a", 43), strings.Repeat("b", 43)
	file := filepath.Join(t.TempDir(), "users.json")
	enrolled := fmt.Sprintf(`{"tenant_id":%q,"workspace_id":%q,"users":[{"user_id":%q,"token_sha256":"%x"},{"user_id":%q,"token_sha256":"%x"}]}`, profile.TenantID, defaultWorkspaceID, owner, sha256.Sum256([]byte(first)), peer, sha256.Sum256([]byte(second)))
	if err := os.WriteFile(file, []byte(enrolled), 0600); err != nil {
		t.Fatal(err)
	}
	users, err := subscription.LoadUsers(file, profile.TenantID, defaultWorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	app, err := newWithPool(ctx, Config{Profile: profile, NetworkProfile: integrationNetworkProfile(t), DatabaseURL: os.Getenv("SWITCHBACK_TEST_DATABASE_URL"), DataRoot: t.TempDir(), ProjectID: defaultProjectID, WorkspaceID: defaultWorkspaceID, WorkspaceRevisionID: defaultWorkspaceRevisionID, GRPCAddress: defaultGRPCAddress, SubscriptionUsers: users}, pool)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	if _, err = pool.Exec(ctx, `INSERT INTO worker_session_continuity_quotas VALUES ($1,$2,10,1,1,'policy',now())`, profile.TenantID, owner); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO worker_sessions(worker_session_id,tenant_id,user_id,workspace_id,workspace_revision_id,working_copy_id,status,quota_reservation_revision,idle_expires_at,absolute_expires_at,created_at,updated_at)
      VALUES('close-session',$1,$2,$3,'rev','copy','idle',1,now()+interval '2 days',now()+interval '14 days',now(),now())`, profile.TenantID, owner, defaultWorkspaceID); err != nil {
		t.Fatal(err)
	}
	request := func(method, actor, token, origin string, status int) string {
		t.Helper()
		body := ""
		if method == "POST" {
			body = `{"expected_session_revision":1,"idempotency_key":"close-once"}`
		}
		req := httptest.NewRequest(method, "https://workbench.test/api/v1/worker-sessions/close-session/close", strings.NewReader(body))
		req.SetBasicAuth(actor, token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		reply := httptest.NewRecorder()
		app.Handler().ServeHTTP(reply, req)
		if reply.Code != status {
			t.Fatalf("%s as %s: status %d want %d: %s", method, actor, reply.Code, status, reply.Body.String())
		}
		return reply.Body.String()
	}
	const origin = "https://workbench.test"
	request("GET", peer, second, origin, 404)
	request("POST", peer, second, origin, 404)
	request("POST", owner, first, "https://other.test", 403)
	request("GET", owner, second, origin, 401)
	if got := request("GET", owner, first, origin, 200); !strings.Contains(got, `"can_close":true`) {
		t.Fatal(got)
	}
	receipt := request("POST", owner, first, origin, 200)
	if got := request("POST", owner, first, origin, 200); got != receipt || !strings.Contains(got, `"closed_revision":2`) {
		t.Fatalf("receipts %s, %s", receipt, got)
	}
	if got := request("GET", owner, first, origin, 200); !strings.Contains(got, `"can_close":false`) {
		t.Fatal(got)
	}
	request("POST", peer, second, origin, 404)
}
