package localproduct

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gatewayhttp "github.com/abietic/switchback/internal/gateway/http"
)

func TestReviewProjectsCatalogSupportsMultipleVersionsAndDigestGate(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "alpha")
	if err := os.MkdirAll(filepath.Join(project, "versions", "old"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeProfile := func(path, commit, digest string) {
		data := []byte(`{"project":"alpha","display_name":"Alpha Demo","commit":"` + commit + `","digest":"` + digest + `","required":["unit"],"max_checks":3}`)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	commitA, commitB := strings.Repeat("a", 40), strings.Repeat("b", 40)
	digestA, digestB := strings.Repeat("1", 64), strings.Repeat("2", 64)
	writeProfile(filepath.Join(project, "profile.json"), commitA, digestA)
	writeProfile(filepath.Join(project, "versions", "old", "profile.json"), commitB, digestB)
	catalog, err := newReviewProjectsCatalog(root, "alpha", "workspace", "git-"+commitA, digestA, "")
	if err != nil {
		t.Fatal(err)
	}
	detail, err := catalog.Detail(context.Background(), gatewayActorForTest(), "alpha", "current")
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Versions) != 2 || !detail.Versions[0].IterationReady {
		t.Fatalf("want two versions and one ready version: %#v", detail.Versions)
	}
	if detail.Name != "Alpha Demo" {
		t.Fatalf("display name not exposed: %q", detail.Name)
	}
	changed, err := newReviewProjectsCatalog(root, "alpha", "workspace", "git-"+commitA, strings.Repeat("9", 64), "")
	if err != nil {
		t.Fatal(err)
	}
	changedDetail, err := changed.Detail(context.Background(), gatewayActorForTest(), "alpha", "current")
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range changedDetail.Versions {
		if version.IterationReady {
			t.Fatal("changed registered digest remained iteration-ready")
		}
	}
}

func TestReviewProjectsCatalogSeparatesAuthenticatedUsers(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "private")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	commit, digest := strings.Repeat("c", 40), strings.Repeat("3", 64)
	data := []byte(`{"project":"private","commit":"` + commit + `","digest":"` + digest + `","required":["unit"],"max_checks":3,"allowed_users":["alice"]}`)
	if err := os.WriteFile(filepath.Join(project, "profile.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	catalog, err := newReviewProjectsCatalog(root, "private", "workspace", "git-"+commit, digest, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Detail(context.Background(), gatewayhttp.FixedActor{TenantID: "tenant", UserID: "bob"}, "private", "current"); err != gatewayhttp.ErrProjectCatalogUnauthorized {
		t.Fatalf("want unauthorized identity, got %v", err)
	}
}

func TestReviewProjectsCatalogCountsOnlyVisibleVersions(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "shared")
	if err := os.MkdirAll(filepath.Join(project, "versions", "private"), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(path, commit, allowed string) {
		body := `{"project":"shared","display_name":"Shared demo","commit":"` + commit + `","digest":"` + strings.Repeat("a", 64) + `","allowed_users":["` + allowed + `"]}`
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(project, "profile.json"), strings.Repeat("1", 40), "alice")
	write(filepath.Join(project, "versions", "private", "profile.json"), strings.Repeat("2", 40), "bob")
	catalog, err := newReviewProjectsCatalog(root, "shared", "workspace", "git-"+strings.Repeat("1", 40), strings.Repeat("a", 64), "")
	if err != nil {
		t.Fatal(err)
	}
	list, err := catalog.List(context.Background(), gatewayhttp.FixedActor{TenantID: "tenant", UserID: "alice"})
	if err != nil || len(list.Projects) != 1 || list.Projects[0].Versions != 1 {
		t.Fatalf("alice saw wrong visible set: %#v, %v", list, err)
	}
	if _, err := catalog.Detail(context.Background(), gatewayhttp.FixedActor{TenantID: "tenant", UserID: "alice"}, "shared", strings.Repeat("2", 40)); err != gatewayhttp.ErrProjectCatalogNotFound {
		t.Fatalf("revoked version was not hidden: %v", err)
	}
}

func TestReviewProjectsCatalogRechecksIterationAuthorizationAndSnapshot(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "alpha")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	commit, digest := strings.Repeat("d", 40), strings.Repeat("4", 64)
	profile := `{"project":"alpha","commit":"` + commit + `","digest":"` + digest + `","deployment":"workspace","allowed_users":["alice"]}`
	if err := os.WriteFile(filepath.Join(project, "profile.json"), []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog, err := newReviewProjectsCatalog(root, "alpha", "workspace", "git-"+commit, digest, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.VerifyIteration(context.Background(), gatewayActorForTest(), "alpha", "workspace", "git-"+commit, "sha256:"+digest); err != nil {
		t.Fatalf("valid target rejected: %v", err)
	}
	if err := catalog.VerifyIteration(context.Background(), gatewayhttp.FixedActor{TenantID: "tenant", UserID: "bob"}, "alpha", "workspace", "git-"+commit, "sha256:"+digest); err == nil {
		t.Fatal("unauthorized target accepted")
	}
	if err := catalog.VerifyIteration(context.Background(), gatewayActorForTest(), "alpha", "other-workspace", "git-"+commit, "sha256:"+digest); err == nil {
		t.Fatal("wrong deployment accepted")
	}
	if err := catalog.VerifyIteration(context.Background(), gatewayActorForTest(), "alpha", "workspace", "git-"+commit, "sha256:"+strings.Repeat("5", 64)); err == nil {
		t.Fatal("stale digest accepted")
	}
}

func TestProjectTaskVersionVisibilityTracksRevokeAndRecovery(t *testing.T) {
	commitA, commitB := strings.Repeat("a", 40), strings.Repeat("b", 40)
	detail := gatewayhttp.ProjectCatalogDetail{Versions: []gatewayhttp.ProjectVersion{
		{Commit: commitA, Deployment: "workspace", Registered: true},
		{Commit: commitB, Deployment: "workspace", Registered: true},
	}}
	if !projectTaskVersionVisible(detail, commitA, "workspace") || !projectTaskVersionVisible(detail, commitB, "workspace") {
		t.Fatal("both visible versions were not accepted")
	}
	detail.Versions = detail.Versions[1:]
	if projectTaskVersionVisible(detail, commitA, "workspace") || !projectTaskVersionVisible(detail, commitB, "workspace") {
		t.Fatal("revoked version visibility was not isolated")
	}
	detail.Versions = nil
	if projectTaskVersionVisible(detail, commitB, "workspace") {
		t.Fatal("fully revoked project still exposed a task version")
	}
	detail.Versions = append(detail.Versions, gatewayhttp.ProjectVersion{Commit: commitA, Deployment: "workspace", Registered: true})
	if !projectTaskVersionVisible(detail, commitA, "workspace") {
		t.Fatal("restored version remained hidden")
	}
}

func gatewayActorForTest() gatewayhttp.FixedActor {
	return gatewayhttp.FixedActor{TenantID: "tenant", UserID: "alice"}
}
