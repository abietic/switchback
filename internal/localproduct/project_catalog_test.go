package localproduct

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gatewayhttp "github.com/abietic/switchback/internal/gateway/http"
)

func writeCatalogSnapshot(t *testing.T, root, project, commit, digest string, content string) {
	t.Helper()
	bundle := filepath.Join(root, project, "versions", commit, "base")
	if err := os.MkdirAll(filepath.Join(bundle, "source"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "source", "main.go"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	actual, err := workspaceSourceDigest(filepath.Join(bundle, "source"))
	if err != nil {
		t.Fatal(err)
	}
	if actual != digest {
		t.Fatalf("fixture digest = %s, want %s", actual, digest)
	}
	manifest, _ := json.Marshal(repositorySnapshot{Schema: "switchback.repository-snapshot.v1", Commit: commit, SourceSHA256: digest})
	if err := os.WriteFile(filepath.Join(bundle, "manifest.json"), manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	profile := `{"project":"` + project + `","commit":"` + commit + `","digest":"` + digest + `","deployment":"workspace"}`
	if err := os.WriteFile(filepath.Join(root, project, "versions", commit, "profile.json"), []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReviewProjectsCatalogBindsTwoProjectsAndVersionsToIndependentSnapshots(t *testing.T) {
	root := t.TempDir()
	contents := []string{"package alpha\n", "package alpha\nconst V=2\n", "package beta\n"}
	commits := []string{strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)}
	digests := make([]string, 3)
	for i, content := range contents {
		source := filepath.Join(root, "digest", commits[i])
		if err := os.MkdirAll(source, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(source, "main.go"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		var digestErr error
		digests[i], digestErr = workspaceSourceDigest(source)
		if digestErr != nil {
			t.Fatal(digestErr)
		}
	}
	writeCatalogSnapshot(t, root, "alpha", commits[0], digests[0], contents[0])
	writeCatalogSnapshot(t, root, "alpha", commits[1], digests[1], contents[1])
	// beta deliberately reuses alpha's full commit and bytes; project identity
	// must still keep the two catalog entries distinct.
	writeCatalogSnapshot(t, root, "beta", commits[0], digests[0], contents[0])
	catalog, err := newReviewProjectsCatalog(root, "alpha", "workspace", "git-"+commits[0], digests[0], "")
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []struct{ project, commit, digest string }{{"alpha", commits[0], digests[0]}, {"alpha", commits[1], digests[1]}, {"beta", commits[0], digests[0]}} {
		root, err := catalog.ResolveSnapshot(context.Background(), gatewayActorForTest(), target.project, "git-"+target.commit, "sha256:"+target.digest)
		if err != nil {
			t.Fatalf("resolve %s/%s: %v", target.project, target.commit, err)
		}
		if filepath.Base(root) != "source" {
			t.Fatalf("resolved snapshot root leaked bundle parent: %s", root)
		}
		if _, err := os.Stat(filepath.Join(root, "main.go")); err != nil {
			t.Fatalf("resolved source root is not executable content: %v", err)
		}
	}
	if err := catalog.VerifyIteration(context.Background(), gatewayActorForTest(), "alpha", "workspace", "git-"+commits[1], "sha256:"+digests[0]); err == nil {
		t.Fatal("accepted digest drift")
	}
}

func TestReviewProjectsCatalogSupportsMultipleVersionsAndDigestGate(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "alpha")
	if err := os.MkdirAll(filepath.Join(project, "versions", "old"), 0o700); err != nil {
		t.Fatal(err)
	}
	commitA, commitB := strings.Repeat("a", 40), strings.Repeat("b", 40)
	contentA, contentB := "package alpha\n", "package alpha\nconst V = 2\n"
	digestSource := t.TempDir()
	if err := os.WriteFile(filepath.Join(digestSource, "main.go"), []byte(contentA), 0o644); err != nil {
		t.Fatal(err)
	}
	digestA, err := workspaceSourceDigest(digestSource)
	if err != nil {
		t.Fatal(err)
	}
	digestSourceB := t.TempDir()
	if err := os.WriteFile(filepath.Join(digestSourceB, "main.go"), []byte(contentB), 0o644); err != nil {
		t.Fatal(err)
	}
	digestB, err := workspaceSourceDigest(digestSourceB)
	if err != nil {
		t.Fatal(err)
	}
	writeCatalogSnapshot(t, root, "alpha", commitA, digestA, contentA)
	writeCatalogSnapshot(t, root, "alpha", commitB, digestB, contentB)
	if err := os.WriteFile(filepath.Join(project, "versions", commitA, "profile.json"), []byte(`{"project":"alpha","display_name":"Alpha Demo","commit":"`+commitA+`","digest":"`+digestA+`","required":["unit"],"max_checks":3}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "versions", commitB, "profile.json"), []byte(`{"project":"alpha","display_name":"Alpha Demo","commit":"`+commitB+`","digest":"`+digestB+`","required":["unit"],"max_checks":3}`), 0o600); err != nil {
		t.Fatal(err)
	}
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
	if len(changedDetail.Versions) != 2 {
		t.Fatalf("changed catalog lost registered versions: %#v", changedDetail.Versions)
	}
	for _, version := range changedDetail.Versions {
		if version.Current {
			t.Fatal("changed global digest incorrectly marked a catalog version current")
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
	commit := strings.Repeat("d", 40)
	content := "package alpha\n"
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "main.go"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	digest, err := workspaceSourceDigest(source)
	if err != nil {
		t.Fatal(err)
	}
	writeCatalogSnapshot(t, root, "alpha", commit, digest, content)
	profile := `{"project":"alpha","commit":"` + commit + `","digest":"` + digest + `","deployment":"workspace","allowed_users":["alice"]}`
	if err := os.WriteFile(filepath.Join(project, "profile.json"), []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "versions", commit, "profile.json"), []byte(profile), 0o600); err != nil {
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

func TestReviewProjectsCatalogRejectsSnapshotMappedToAnotherWorkspace(t *testing.T) {
	root := t.TempDir()
	commit := strings.Repeat("e", 40)
	content := "package mapped\n"
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "main.go"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	digest, err := workspaceSourceDigest(source)
	if err != nil {
		t.Fatal(err)
	}
	writeCatalogSnapshot(t, root, "alpha", commit, digest, content)
	profilePath := filepath.Join(root, "alpha", "versions", commit, "profile.json")
	if err := os.WriteFile(profilePath, []byte(`{"project":"alpha","commit":"`+commit+`","digest":"`+digest+`","deployment":"workspace-other"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog, err := newReviewProjectsCatalog(root, "alpha", "workspace-local", "git-"+commit, digest, "")
	if err != nil {
		t.Fatal(err)
	}
	actor := gatewayActorForTest()
	if _, err := catalog.ResolveSnapshot(context.Background(), actor, "alpha", "git-"+commit, "sha256:"+digest); err == nil {
		t.Fatal("ResolveSnapshot accepted a snapshot mapped to another Workspace")
	}
	if err := catalog.VerifyIteration(context.Background(), actor, "alpha", "workspace-local", "git-"+commit, "sha256:"+digest); err == nil {
		t.Fatal("VerifyIteration accepted a snapshot mapped to another Workspace")
	}
	detail, err := catalog.Detail(context.Background(), actor, "alpha", commit)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Versions) != 1 || detail.Versions[0].IterationReady {
		t.Fatalf("cross-Workspace snapshot remained executable: %#v", detail.Versions)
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
