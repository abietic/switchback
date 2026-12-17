package localproduct

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	app "github.com/abietic/switchback/internal/taskorchestration/application"
)

func TestArgusPatchScopeAndLedger(t *testing.T) {
	root := t.TempDir()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	snapshot := filepath.Join(root, "snapshot")
	check(os.Mkdir(snapshot, 0700))
	for _, name := range []string{"allowed", "other"} {
		check(os.WriteFile(filepath.Join(snapshot, name), []byte("before\n"), 0644))
		check(os.Chmod(filepath.Join(snapshot, name), 0644))
	}
	clean, err := workspaceSourceDigest(snapshot)
	check(err)
	c := Config{DataRoot: root, WorkspaceSourceRoot: snapshot, repositoryDigest: clean,
		WorkspaceRevisionID: "git-" + strings.Repeat("a", 40), ArgusPatchReviewConfig: filepath.Join(root, "config")}
	program := []byte("not invoked")
	cfg := patchConfig{Executable: filepath.Join(root, "binary"), ExecutableSHA256: reviewSHA256(program), Repository: root,
		PolicySHA256: strings.Repeat("a", 64), AllowedPaths: []string{"allowed"}}
	check(os.WriteFile(cfg.Executable, program, 0600))
	load := func() (*patchReviewRunner, error) {
		check(os.WriteFile(c.ArgusPatchReviewConfig, marshalArgusTestJSON(t, cfg), 0600))
		return newPatchReviewRunner(c, nil, nil)
	}
	runner, err := load()
	check(err)
	restarted, err := load()
	check(err)
	if restarted.profile != runner.profile {
		t.Fatal("same ledger must resume existing jobs")
	}
	replay := func(path string) (string, error) {
		stage := t.TempDir()
		patch := filepath.Join(stage, "change.patch")
		check(os.WriteFile(patch, []byte("--- a/"+path+"\n+++ b/"+path+"\n@@ -1 +1 @@\n-before\n+after\n"), 0400))
		return runner.replay(t.Context(), stage, patch, []string{"PATH=/usr/bin:/bin", "HOME=" + stage, "GIT_CEILING_DIRECTORIES=" + stage, "GIT_CONFIG_NOSYSTEM=1"})
	}
	post, err := replay("allowed")
	check(err)
	if post == clean {
		t.Fatal("post-apply digest equals clean tree")
	}
	if _, err := replay("other"); !errors.Is(err, errArgusReviewIntegrity) {
		t.Fatal("out-of-scope patch accepted")
	}
	original, err := workspaceSourceDigest(snapshot)
	check(err)
	if original != clean {
		t.Fatal("source snapshot was modified")
	}
	check(os.Rename(filepath.Join(runner.directory, "store"), filepath.Join(root, "archived")))
	if _, err := runner.execute(t.Context(), app.PatchReviewInput{}, nil); !errors.Is(err, errArgusReviewIntegrity) {
		t.Fatal("lost ledger was silently replaced")
	}
	replacement, err := load()
	check(err)
	if replacement.profile == runner.profile {
		t.Fatal("new ledger took over the old lease namespace")
	}
	cfg.AllowedPaths = []string{"../outside"}
	if _, err := load(); err == nil {
		t.Fatal("non-local scope accepted")
	}
	cfg.AllowedPaths = []string{"allowed"}
	cfg.ExecutableSHA256 = strings.Repeat("0", 64)
	if _, err := load(); err == nil {
		t.Fatal("unapproved executable accepted")
	}
}
