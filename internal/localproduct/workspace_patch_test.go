package localproduct

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWorkspacePatchAppliesFromProjectRoot(t *testing.T) {
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	// Host paths and path quoting must not affect the bytes of a frozen patch.
	before := t.TempDir()
	after := t.TempDir()
	destination := t.TempDir()
	writePatchFixture(t, before, false)
	writePatchFixture(t, destination, false)
	writePatchFixture(t, after, true)

	patch, err := buildWorkspacePatch(context.Background(), before, after)
	if err != nil {
		t.Fatal(err)
	}
	relocated, err := buildWorkspacePatch(context.Background(), destination, after)
	if err != nil || !bytes.Equal(relocated, patch) {
		t.Fatal("identical changes at different host paths generated different patches", err)
	}
	for _, want := range []string{
		"diff --git a/new file b/new file\n", "diff --git a/deleted b/deleted\n",
		"GIT binary patch", "rename from ", "rename to ", "old mode 100644", "new mode 100755",
	} {
		if !bytes.Contains(patch, []byte(want)) {
			t.Fatalf("missing %q in patch", want)
		}
	}
	for _, args := range [][]string{{"apply", "--check", "-"}, {"apply", "-"}} {
		command := exec.Command("git", args...)
		command.Dir = destination
		command.Stdin = bytes.NewReader(patch)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	// This independent tree comparison also detects extraneous host directories,
	// lost executable bits, changed link targets and binary corruption.
	if output, err := exec.Command("git", "diff", "--no-index", "--exit-code", "--", destination, after).CombinedOutput(); err != nil {
		t.Fatalf("applied tree differs from the Worker tree: %v\n%s", err, output)
	}
	empty, err := buildWorkspacePatch(context.Background(), destination, after)
	if err != nil || len(empty) != 0 {
		t.Fatalf("equal trees should yield an empty patch, got %d bytes: %v", len(empty), err)
	}
}

func TestWorkspacePatchRejectsMissingRoot(t *testing.T) {
	root := t.TempDir()
	if patch, err := buildWorkspacePatch(context.Background(), filepath.Join(root, "missing"), root); err == nil {
		t.Fatalf("missing workspace source produced a successful %d-byte patch", len(patch))
	}
}

func writePatchFixture(t *testing.T, root string, changed bool) {
	t.Helper()
	for _, dir := range []string{"a", "b"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		"a/content.txt": "before\n",
		"b/old name":    "first rename\n",
		"old\tquoted":   "second rename\n",
		"deleted":       "gone\n",
		"binary.dat":    "\x00binary-before\xff",
	}
	mode := os.FileMode(0644)
	linkTarget := "a/content.txt"
	if changed {
		files["a/content.txt"] = "rename from a/content\ncopy to b/content\n--- a/old\n+++ b/new\n"
		delete(files, "deleted")
		delete(files, "b/old name")
		delete(files, "old\tquoted")
		files["a/new name"] = "first rename\n"
		files["b/new\nquoted"] = "second rename\n"
		files["new file"] = "added\n"
		files["b/new\tfile with \"quotes\""] = "added with quoting\n"
		files["empty"] = ""
		files["binary.dat"] = "\x00binary-after\xfe"
		mode = 0755
		linkTarget = "new file"
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	script := filepath.Join(root, "run")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(script, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(linkTarget, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
}
