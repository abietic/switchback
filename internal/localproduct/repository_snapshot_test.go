package localproduct

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepositorySnapshotToolAndBackend(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	if err := os.Mkdir(repo, 0755); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v %s", args[0], err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(path, content string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write(filepath.Join(repo, "file"), "before\n", 0755)
	write(filepath.Join(repo, ".gitattributes"), "file export-ignore\n", 0644)
	git("add", ".")
	git("-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "-qm", "base")
	commit := git("rev-parse", "HEAD")
	write(filepath.Join(repo, "file"), "dirty contents\n", 0755)
	write(filepath.Join(repo, "untracked"), "private\n", 0644)
	tool := func(action, output string, extra ...string) error {
		t.Helper()
		args := []string{"../../scripts/repository_workspace.py", action, "--repo", repo, "--commit", commit, "--output", output}
		cmd := exec.Command("python3", append(args, extra...)...)
		buf, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%w: %s", err, buf)
		}
		return nil
	}
	bundle := filepath.Join(root, "bundle")
	if err := tool("prepare", bundle); err != nil {
		t.Fatal(err)
	}
	if err := tool("prepare", bundle); err == nil {
		t.Fatal("existing bundle replaced")
	}
	configuration, err := LoadConfig(mapLookup(map[string]string{
		"SWITCHBACK_DATABASE_URL": "postgres://localhost/switchback",
		"SWITCHBACK_DATA_ROOT":    root, "SWITCHBACK_REPOSITORY_SNAPSHOT": bundle,
	}))
	if err != nil || configuration.WorkspaceRevisionID != "git-"+commit {
		t.Fatalf("load: %v", err)
	}
	for _, name := range []string{".git", "untracked"} {
		if _, err := os.Lstat(filepath.Join(configuration.WorkspaceSourceRoot, name)); !os.IsNotExist(err) {
			t.Fatalf("unexpected snapshot entry %s", name)
		}
	}
	copyRoot := t.TempDir()
	digest, err := copyWorkspaceSource(configuration.WorkspaceSourceRoot, copyRoot, func(string, int, int) error { return nil })
	if err != nil || digest != configuration.repositoryDigest {
		t.Fatalf("copy digest %s: %v", digest, err)
	}
	file := filepath.Join(copyRoot, "file")
	if data, err := os.ReadFile(file); err != nil || string(data) != "before\n" {
		t.Fatalf("dirty source or export attributes changed file: %v", err)
	}
	write(file, "after\n", 0755)
	live := &liveRuntime{sourceDigest: digest}
	live.storage.WorkingCopy.BackendPath = copyRoot
	patch, err := configuration.buildRuntimePatch(context.Background(), live)
	if err != nil || len(patch) == 0 {
		t.Fatalf("freeze: %v", err)
	}
	patchFile := filepath.Join(root, "change.patch")
	write(patchFile, string(patch), 0600)
	// Exercise replay even when the output lives under a dirty, unrelated checkout.
	replay := filepath.Join(repo, "replay")
	if err := tool("replay", replay, "--patch", patchFile, "--sha256", fmt.Sprintf("%x", sha256.Sum256(patch))); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(replay, "source", "file")); err != nil || string(data) != "after\n" {
		t.Fatalf("replay did not apply: %v", err)
	}
	if err := tool("replay", filepath.Join(root, "bad"), "--patch", patchFile, "--sha256", strings.Repeat("0", 64)); err == nil {
		t.Fatal("accepted conflicting patch checksum")
	}
	if _, err := os.Stat(filepath.Join(root, "bad")); !os.IsNotExist(err) {
		t.Fatal("partial replay left behind")
	}
	if err := configuration.loadRepositorySnapshot(replay); err == nil {
		t.Fatal("replay admitted as base")
	}
	live.sourceDigest = strings.Repeat("f", 64)
	if _, err := configuration.buildRuntimePatch(context.Background(), live); err == nil {
		t.Fatal("accepted wrong run base")
	}
	write(filepath.Join(configuration.WorkspaceSourceRoot, "file"), "tampered\n", 0755)
	if _, err := configuration.checkedSourceDigest(); err == nil {
		t.Fatal("accepted changed base")
	}
	live.sourceDigest = digest
	if _, err := configuration.buildRuntimePatch(context.Background(), live); err == nil {
		t.Fatal("published patch with changed base")
	}
	git("add", "file")
	if err := os.Symlink("file", filepath.Join(repo, "symlink")); err != nil {
		t.Fatal(err)
	}
	git("add", "symlink")
	git("-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "-qm", "link")
	commit = git("rev-parse", "HEAD")
	if err := tool("prepare", filepath.Join(root, "unsupported")); err == nil {
		t.Fatal("symlink admitted through Git export")
	}
}
