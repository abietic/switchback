//go:build integration

package localproduct

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	contractsv1 "github.com/abietic/switchback/internal/contracts/v1"
	gatewaypostgres "github.com/abietic/switchback/internal/gateway/adapter/postgres"
	gatewayhttp "github.com/abietic/switchback/internal/gateway/http"
	"github.com/abietic/switchback/internal/platform/config"
	taskpostgres "github.com/abietic/switchback/internal/taskorchestration/adapter/postgres"
	taskapp "github.com/abietic/switchback/internal/taskorchestration/application"
	"github.com/abietic/switchback/internal/testsupport/postgrestest"
	workerpostgres "github.com/abietic/switchback/internal/workerruntime/adapter/postgres"
	workerapp "github.com/abietic/switchback/internal/workerruntime/application"
)

func TestQueuedCatalogTargetRechecksDeploymentBeforeAllocation(t *testing.T) {
	now := time.Date(2026, 7, 29, 12, 0, 0, 0, time.UTC)
	root := t.TempDir()
	commit := strings.Repeat("a", 40)
	content := "package queuedfixture\n"
	digestRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(digestRoot, "main.go"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	digest, err := workspaceSourceDigest(digestRoot)
	if err != nil {
		t.Fatal(err)
	}
	writeCatalogSnapshot(t, root, "alpha", commit, digest, content)
	if snapshotDigest, digestErr := workspaceSourceDigest(filepath.Join(root, "alpha", "versions", commit, "base", "source")); digestErr != nil || snapshotDigest != digest {
		t.Fatalf("registered snapshot digest mismatch: %s/%v want %s", snapshotDigest, digestErr, digest)
	}
	profilePath := filepath.Join(root, "alpha", "versions", commit, "profile.json")
	if err := os.WriteFile(profilePath, []byte(`{"project":"alpha","commit":"`+commit+`","digest":"`+digest+`","deployment":"workspace-local"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog, err := newReviewProjectsCatalog(root, "alpha", "workspace-local", "git-"+commit, digest, "")
	if err != nil {
		t.Fatal(err)
	}
	actor := gatewayhttp.FixedActor{TenantID: "tenant-local", UserID: "user-local"}
	if err := catalog.VerifyIteration(context.Background(), actor, "alpha", "workspace-local", "git-"+commit, "sha256:"+digest); err != nil {
		t.Fatalf("initial registered target is not legal: %v", err)
	}
	input := gatewayhttp.DirectTaskInput{
		SchemaVersion: "gateway.direct_task_input.v1", IdempotencyKey: "queued-mapped-target",
		ProjectID: "alpha", WorkspaceID: "workspace-local", WorkspaceRevisionID: "git-" + commit,
		SourceDigest: "sha256:" + digest, Title: "queued target", Goal: "recheck mapping",
		Target: contractsv1.TaskTarget{Kind: "workspace", Ref: "git-" + commit}, AcceptanceMode: "manual",
		Constraints: []string{"Do not publish."}, AcceptanceCriteria: []string{"Verify mapped target."},
		AgentProfileID: config.DeepSeekCodexOpenAIV1, UserVisibleTypes: []string{"report"},
	}
	if err := input.Validate(); err != nil {
		t.Fatalf("synthetic direct input is invalid before PostgreSQL: %v", err)
	}
	pool := postgrestest.Open(t)
	ctx := context.Background()
	profiles := config.ProductionProfileRegistry()
	network, err := config.ProductionRuntimeNetworkProfiles().ResolveForDeployment(config.SingleUserLocalProfileName)
	if err != nil {
		t.Fatal(err)
	}
	service, err := gatewaypostgres.NewCommandService(gatewaypostgres.CommandServiceOptions{
		Pool: pool, IDs: randomIDs{}, Now: func() time.Time { return now }, ProjectID: "project-local",
		Profiles: profiles, NetworkProfile: network,
		ProjectIterationVerifier: catalog.VerifyIteration,
		Workspace: taskapp.WorkspaceRevisionEvidence{
			TenantID: "tenant-local", WorkspaceID: "workspace-local", WorkspaceRevisionID: "git-" + commit,
			ResolutionID: "resolution-local", ResolutionRevision: 1, MembershipRevision: 1, Readable: true,
			SourceDigest: "sha256:" + strings.Repeat("f", 64),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	created, err := service.CreateTask(ctx, actor, input)
	if err != nil {
		t.Fatal(err)
	}
	taskID := strings.TrimPrefix(created.ViewRef, "/api/v1/views/task_summary/")
	if err := os.WriteFile(profilePath, []byte(`{"project":"alpha","commit":"`+commit+`","digest":"`+digest+`","deployment":"workspace-other"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &runtimeRunner{
		pool: pool,
		now:  func() time.Time { return now },
		configuration: Config{
			Profile:               config.SingleUserLocalProfile{TenantID: "tenant-local", ActorUserID: "user-local"},
			ReviewProjectsCatalog: root, WorkspaceID: "workspace-local", WorkspaceRevisionID: "git-" + commit,
			ProjectID: "alpha", repositoryDigest: strings.Repeat("f", 64),
		},
		taskActions: taskapp.TaskActionService{Store: taskpostgres.NewStore(pool), IDs: randomIDs{}, Now: func() time.Time { return now }},
	}
	var beforeSessions, beforePermits, beforeCapacity, beforeQuota int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM worker_sessions`).Scan(&beforeSessions); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM session_dispatch_permits`).Scan(&beforePermits); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM first_report_capacity_reservations`).Scan(&beforeCapacity); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COALESCE(SUM(reserved_count), 0) FROM worker_session_continuity_quotas`).Scan(&beforeQuota); err != nil {
		t.Fatal(err)
	}
	if err := runner.startNextQueuedTask(ctx); err == nil {
		t.Fatal("queued target with changed deployment was allocated")
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM tasks WHERE task_id=$1`, taskID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "cancelled" {
		t.Fatalf("invalid queued target status=%s, want cancelled", status)
	}
	var afterSessions, afterPermits, afterCapacity, afterQuota int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM worker_sessions`).Scan(&afterSessions); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM session_dispatch_permits`).Scan(&afterPermits); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM first_report_capacity_reservations`).Scan(&afterCapacity); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COALESCE(SUM(reserved_count), 0) FROM worker_session_continuity_quotas`).Scan(&afterQuota); err != nil {
		t.Fatal(err)
	}
	if beforeSessions != afterSessions || beforePermits != afterPermits || beforeCapacity != afterCapacity || beforeQuota != afterQuota {
		t.Fatalf("invalid queue head allocated resources: sessions %d/%d permits %d/%d capacity %d/%d quota %d/%d", beforeSessions, afterSessions, beforePermits, afterPermits, beforeCapacity, afterCapacity, beforeQuota, afterQuota)
	}
	if err := os.WriteFile(profilePath, []byte(`{"project":"alpha","commit":"`+commit+`","digest":"`+digest+`","deployment":"workspace-local"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runner.allocator = workerapp.WorkerSessionAllocator{Store: workerpostgres.NewAllocatorStore(pool), IDs: randomIDs{}, Now: func() time.Time { return now }}
	runner.dispatch = taskapp.SessionDispatchService{Store: taskpostgres.NewStore(pool), IDs: randomIDs{}, Now: func() time.Time { return now }}
	successorInput := input
	successorInput.IdempotencyKey = "queued-mapped-target-successor"
	successor, err := service.CreateTask(ctx, actor, successorInput)
	if err != nil {
		t.Fatal(err)
	}
	successorID := strings.TrimPrefix(successor.ViewRef, "/api/v1/views/task_summary/")
	if err := runner.startNextQueuedTask(ctx); err == nil {
		t.Fatal("successor unexpectedly crossed the synthetic prepare boundary")
	}
	var successorSession string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(worker_session_id,'') FROM tasks WHERE task_id=$1`, successorID).Scan(&successorSession); err != nil {
		t.Fatal(err)
	}
	if successorSession == "" {
		t.Fatal("legal successor was not allocated a WorkerSession")
	}
	var permits int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM session_dispatch_permits WHERE worker_session_id=$1`, successorSession).Scan(&permits); err != nil {
		t.Fatal(err)
	}
	if permits != 1 {
		t.Fatalf("legal successor permit count=%d, want 1", permits)
	}
	var project, revision, selectedDigest string
	if err := pool.QueryRow(ctx, `SELECT task_spec_snapshot #>> '{project_id}', workspace_revision_id, task_spec_snapshot #>> '{source_digest}' FROM tasks WHERE task_id=$1`, successorID).Scan(&project, &revision, &selectedDigest); err != nil {
		t.Fatal(err)
	}
	if project != "alpha" || revision != "git-"+commit || selectedDigest != "sha256:"+digest {
		t.Fatalf("successor target drifted: %s/%s/%s", project, revision, selectedDigest)
	}
}
