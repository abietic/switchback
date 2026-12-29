package localproduct

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type repositorySnapshot struct {
	Schema       string `json:"schema"`
	Commit       string `json:"commit"`
	SourceSHA256 string `json:"source_sha256"`
}

func (c *Config) loadRepositorySnapshot(root string) error {
	if err := absolutePath("repository snapshot", root); err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(root, "manifest.json"))
	if err != nil {
		return fmt.Errorf("read repository snapshot: %w", err)
	}
	var manifest repositorySnapshot
	if err := json.Unmarshal(data, &manifest); err != nil {
		return fmt.Errorf("decode repository snapshot: %w", err)
	}
	if manifest.Schema != "switchback.repository-snapshot.v1" ||
		!(len(manifest.Commit) == 40 || len(manifest.Commit) == 64) || len(manifest.SourceSHA256) != 64 {
		return fmt.Errorf("invalid repository snapshot manifest")
	}
	for _, field := range []string{manifest.Commit, manifest.SourceSHA256} {
		if _, err := hex.DecodeString(field); err != nil || strings.ToLower(field) != field {
			return fmt.Errorf("invalid repository snapshot digest")
		}
	}
	revision := "git-" + manifest.Commit
	if c.WorkspaceRevisionID != defaultWorkspaceRevisionID && c.WorkspaceRevisionID != revision {
		return fmt.Errorf("repository commit conflicts with configured WorkspaceRevision")
	}
	c.WorkspaceRevisionID = revision
	c.WorkspaceSourceRoot = filepath.Join(root, "source")
	c.repositoryDigest = manifest.SourceSHA256
	_, err = c.checkedSourceDigest()
	return err
}

func (c Config) checkedSourceDigest() (string, error) {
	digest, err := workspaceSourceDigest(c.WorkspaceSourceRoot)
	if err == nil && c.repositoryDigest != "" && digest != c.repositoryDigest {
		return "", fmt.Errorf("repository source differs from its pinned digest")
	}
	return digest, err
}

func (c Config) buildRuntimePatch(ctx context.Context, live *liveRuntime) ([]byte, error) {
	if live == nil {
		return nil, fmt.Errorf("live Runtime is unavailable")
	}
	root := live.sourceRoot
	if root == "" {
		if c.ReviewProjectsCatalog != "" {
			return nil, fmt.Errorf("registered Task source root is missing")
		}
		root = c.WorkspaceSourceRoot
	}
	if live.sourceDigest != "" {
		actual, err := workspaceSourceDigest(root)
		if err != nil || actual != live.sourceDigest {
			return nil, fmt.Errorf("WorkerRun belongs to a different repository snapshot")
		}
	}
	return buildWorkspacePatch(ctx, root, live.storage.WorkingCopy.BackendPath)
}
