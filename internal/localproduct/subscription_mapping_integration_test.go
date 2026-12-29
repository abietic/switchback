//go:build integration

package localproduct

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	contractsv1 "github.com/abietic/switchback/internal/contracts/v1"
	gatewaypostgres "github.com/abietic/switchback/internal/gateway/adapter/postgres"
	gatewayhttp "github.com/abietic/switchback/internal/gateway/http"
	"github.com/abietic/switchback/internal/gateway/http/subscription"
	"github.com/abietic/switchback/internal/platform/config"
	taskapp "github.com/abietic/switchback/internal/taskorchestration/application"
	"github.com/abietic/switchback/internal/testsupport/postgrestest"
)

func TestSubscriptionGatewayRejectsOldFormAfterDeploymentMappingChanges(t *testing.T) {
	clock := time.Date(2026, 7, 29, 12, 0, 0, 0, time.UTC)
	root := t.TempDir()
	commit := strings.Repeat("b", 40)
	content := "package subscriptionfixture\n"
	digestRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(digestRoot, "main.go"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	digest, err := workspaceSourceDigest(digestRoot)
	if err != nil {
		t.Fatal(err)
	}
	writeCatalogSnapshot(t, root, "registered-project", commit, digest, content)
	if snapshotDigest, digestErr := workspaceSourceDigest(filepath.Join(root, "registered-project", "versions", commit, "base", "source")); digestErr != nil || snapshotDigest != digest {
		t.Fatalf("registered snapshot digest mismatch: %s/%v want %s", snapshotDigest, digestErr, digest)
	}
	profilePath := filepath.Join(root, "registered-project", "versions", commit, "profile.json")
	if err := os.WriteFile(profilePath, []byte(`{"project":"registered-project","commit":"`+commit+`","digest":"`+digest+`","deployment":"workspace-local"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog, err := newReviewProjectsCatalog(root, "registered-project", "workspace-local", "git-"+commit, digest, "")
	if err != nil {
		t.Fatal(err)
	}
	actor := gatewayhttp.FixedActor{TenantID: "tenant-local", UserID: "alice"}
	if err := catalog.VerifyIteration(context.Background(), actor, "registered-project", "workspace-local", "git-"+commit, "sha256:"+digest); err != nil {
		t.Fatalf("initial registered target is not legal: %v", err)
	}
	oldForm := gatewayhttp.DirectTaskInput{
		SchemaVersion: "gateway.direct_task_input.v1", IdempotencyKey: "subscription-old-form",
		ProjectID: "registered-project", WorkspaceID: "workspace-local", WorkspaceRevisionID: "git-" + commit,
		SourceDigest: "sha256:" + digest, Title: "Old form", Goal: "Reject after mapping changes",
		Target: contractsv1.TaskTarget{Kind: "workspace", Ref: "git-" + commit}, AcceptanceMode: "manual",
		Constraints: []string{"Do not publish."}, AcceptanceCriteria: []string{"Verify mapped target."},
		AgentProfileID: config.DeepSeekCodexOpenAIV1, UserVisibleTypes: []string{"report"},
	}
	if err := oldForm.Validate(); err != nil {
		t.Fatalf("synthetic direct input is invalid before PostgreSQL: %v", err)
	}
	pool := postgrestest.Open(t)
	ctx := context.Background()
	profiles := config.ProductionProfileRegistry()
	network, err := config.ProductionRuntimeNetworkProfiles().ResolveForDeployment(config.SingleUserLocalProfileName)
	if err != nil {
		t.Fatal(err)
	}
	const token = "subscription-synthetic-token-012345678901234567890123"
	tokenDigest := sha256.Sum256([]byte(token))
	service, err := gatewaypostgres.NewCommandService(gatewaypostgres.CommandServiceOptions{
		Pool: pool, IDs: randomIDs{}, Now: func() time.Time { return clock }, ProjectID: "project-local", Profiles: profiles,
		NetworkProfile: network,
		ProjectIterationVerifier: func(ctx context.Context, actor gatewayhttp.FixedActor, project, workspace, revision, digest string) error {
			return catalog.VerifyIteration(ctx, actor, project, workspace, revision, digest)
		},
		Workspace: taskapp.WorkspaceRevisionEvidence{
			TenantID: "tenant-local", WorkspaceID: "workspace-local", WorkspaceRevisionID: "git-" + commit,
			ResolutionID: "resolution-local", ResolutionRevision: 1, MembershipRevision: 1, Readable: true,
			SourceDigest: "sha256:" + strings.Repeat("f", 64),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	commandHandler, err := gatewayhttp.NewHandlerWithOptions(gatewayhttp.HandlerOptions{
		Actor: gatewayhttp.FixedActor{TenantID: "tenant-local", UserID: "alice"}, Commands: service,
	})
	if err != nil {
		t.Fatal(err)
	}
	usersPath := filepath.Join(t.TempDir(), "users.json")
	usersJSON, _ := json.Marshal(map[string]any{
		"tenant_id": "tenant-local", "workspace_id": "workspace-local",
		"users": []map[string]string{{"user_id": "alice", "token_sha256": hex.EncodeToString(tokenDigest[:])}},
	})
	if err := os.WriteFile(usersPath, usersJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	users, err := subscription.LoadUsers(usersPath, "tenant-local", "workspace-local")
	if err != nil {
		t.Fatal(err)
	}
	handler := users.Handler(map[string]http.Handler{"alice": commandHandler})
	body, _ := json.Marshal(oldForm)
	if err := os.WriteFile(profilePath, []byte(`{"project":"registered-project","commit":"`+commit+`","digest":"`+digest+`","deployment":"workspace-other"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var before int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM tasks`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "https://switchback.test/api/v1/tasks", bytes.NewReader(body))
	request.SetBasicAuth("alice", token)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("subscription old form status=%d body=%s", response.Code, response.Body.String())
	}
	var after int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM tasks`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("mapping-changed old form created a Task: before=%d after=%d", before, after)
	}
}
