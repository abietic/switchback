package localproduct

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	artifactlocal "github.com/abietic/switchback/internal/artifacttrace/adapter/localfile"
	"github.com/abietic/switchback/internal/taskorchestration/adapter/arguspatch"
	taskpg "github.com/abietic/switchback/internal/taskorchestration/adapter/postgres"
	app "github.com/abietic/switchback/internal/taskorchestration/application"
)

type patchConfig struct {
	Executable       string   `json:"executable"`
	ExecutableSHA256 string   `json:"executable_sha256"`
	Repository       string   `json:"repository"`
	PolicySHA256     string   `json:"policy_sha256"`
	AllowedPaths     []string `json:"allowed_paths"`
}

type patchReviewRunner struct {
	store                        *taskpg.DeliveryStore
	objects                      *artifactlocal.ObjectStore
	scope                        app.DeliveryReviewScope
	base, clean, snapshot        string
	config                       patchConfig
	allowed                      map[string]bool
	directory, profile, ledgerID string
}

func newPatchReviewRunner(c Config, pool *pgxpool.Pool, objects *artifactlocal.ObjectStore) (*patchReviewRunner, error) {
	r := &patchReviewRunner{
		store: taskpg.NewDeliveryStore(pool), objects: objects,
		scope: app.DeliveryReviewScope{Actor: app.Actor{TenantID: c.Profile.TenantID, UserID: c.Profile.ActorUserID}, WorkspaceID: c.WorkspaceID},
		base:  strings.TrimPrefix(c.WorkspaceRevisionID, "git-"), clean: c.repositoryDigest, snapshot: c.WorkspaceSourceRoot,
		allowed: make(map[string]bool),
	}
	raw, err := readReviewFile(c.ArgusPatchReviewConfig, argusReviewMaxOutput)
	if err != nil {
		return nil, err
	}
	cfg := &r.config
	if decodeArgusJSON(raw, cfg) != nil || absolutePath("Argus", cfg.Executable) != nil ||
		absolutePath("trusted Git repository", cfg.Repository) != nil || len(cfg.AllowedPaths) == 0 {
		return nil, fmt.Errorf("invalid automatic patch review configuration")
	}
	if info, err := os.Lstat(cfg.Repository); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("expected a trusted local Git directory")
	}
	// A staging directory inside the clean snapshot would recursively copy itself.
	source, err := filepath.EvalSymlinks(r.snapshot)
	if err != nil {
		return nil, err
	}
	data, err := filepath.EvalSymlinks(c.DataRoot)
	if err != nil {
		return nil, err
	}
	if rel, err := filepath.Rel(source, data); err != nil || filepath.IsLocal(rel) {
		return nil, fmt.Errorf("keep patch review state outside the repository snapshot")
	}
	if digest, err := hex.DecodeString(cfg.PolicySHA256); err != nil || len(digest) != 32 || strings.ToLower(cfg.PolicySHA256) != cfg.PolicySHA256 {
		return nil, fmt.Errorf("invalid approved Argus policy digest")
	}
	slices.Sort(cfg.AllowedPaths)
	for _, path := range cfg.AllowedPaths {
		if !fs.ValidPath(path) || path == "." || strings.ContainsAny(path, "\\:\r\n\x00") ||
			strings.Contains("/"+strings.ToLower(path)+"/", "/.git/") || r.allowed[path] {
			return nil, fmt.Errorf("invalid authorized patch path")
		}
		r.allowed[path] = true
	}
	binary, err := readReviewFile(cfg.Executable, argusReviewMaxBinary)
	if err != nil || reviewSHA256(binary) != cfg.ExecutableSHA256 {
		return nil, fmt.Errorf("Argus executable differs from its approved digest")
	}
	// Pin deployment-owned inputs. Never take a command, repo, profile or store from a Task.
	identity, err := json.Marshal([]any{"patch-static.v1", r.scope, r.base, r.clean, cfg.ExecutableSHA256, cfg.PolicySHA256, cfg.AllowedPaths})
	if err != nil {
		return nil, err
	}
	r.directory = filepath.Join(c.DataRoot, "argus-patch-review", reviewSHA256(identity))
	ledger := filepath.Join(r.directory, "store")
	if err = os.MkdirAll(ledger, 0700); err != nil {
		return nil, err
	}
	if err = installArgusExecutable(filepath.Join(r.directory, "argus"), binary); err != nil {
		return nil, err
	}
	// A lost or replaced store is not a retry: the original run ID is unrecoverable.
	marker := filepath.Join(ledger, ".switchback-id")
	if err = installLedgerID(marker); err != nil {
		return nil, err
	}
	value, err := readReviewFile(marker, 64)
	if err != nil || len(value) != 32 {
		return nil, fmt.Errorf("invalid patch review store identity")
	}
	r.ledgerID = string(value)
	r.profile = reviewSHA256(append(identity, value...))
	return r, nil
}

func installLedgerID(marker string) error {
	if _, err := os.Lstat(marker); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(marker), ".new-id-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	var nonce [16]byte
	rand.Read(nonce[:])
	_, err = tmp.WriteString(hex.EncodeToString(nonce[:]))
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	if err = os.Link(tmp.Name(), marker); errors.Is(err, fs.ErrExist) {
		return nil
	}
	return err
}

func (r *patchReviewRunner) runOnce(ctx context.Context) error {
	if err := r.store.QueuePatchReviews(ctx, r.scope, r.profile, r.base, r.clean); err != nil {
		return err
	}
	job, found, err := r.store.ClaimPatchReview(ctx, r.scope, r.profile, 65*time.Second)
	if err != nil || !found {
		return err
	}
	attempt, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return finishReviewAttempt(ctx, job, r.review(attempt, job), r.store.ReleasePatchReview)
}

func (r *patchReviewRunner) review(ctx context.Context, job app.ArgusReviewJob) error {
	input, err := r.store.PatchInput(ctx, job)
	if err != nil {
		return err
	}
	if input.Target.BaseCommit != r.base || input.Target.BaseSourceSHA256 != r.clean {
		return app.ErrDeliveryReviewStale
	}
	f, err := r.objects.Open(ctx, input.ObjectKey)
	if err != nil {
		return err
	}
	patch, err := readReviewBytes(f, argusReviewMaxInput)
	f.Close()
	if err != nil {
		return err
	}
	if len(patch) == 0 || reviewSHA256(patch) != job.ArtifactSHA256 {
		return errArgusReviewIntegrity
	}
	receipt, err := r.execute(ctx, input, patch)
	if err != nil {
		return err
	}
	return r.store.FinishPatchReview(ctx, job, input, receipt)
}

func (r *patchReviewRunner) execute(ctx context.Context, input app.PatchReviewInput, patch []byte) (app.VerifiedPatchReview, error) {
	var empty app.VerifiedPatchReview
	store := filepath.Join(r.directory, "store")
	marker, err := readReviewFile(filepath.Join(store, ".switchback-id"), 64)
	if err != nil || string(marker) != r.ledgerID {
		return empty, errArgusReviewIntegrity
	}
	stage, err := os.MkdirTemp(r.directory, "attempt-")
	if err != nil {
		return empty, err
	}
	defer os.RemoveAll(stage)
	inputs := filepath.Join(stage, "input")
	if err = os.Mkdir(inputs, 0700); err != nil {
		return empty, err
	}
	file := filepath.Join(inputs, "delivery.patch")
	if err = os.WriteFile(file, patch, 0400); err != nil {
		return empty, err
	}
	// No inherited credentials, Git configuration, hooks, provider flags or network transports.
	env := []string{"PATH=/usr/bin:/bin", "HOME=" + stage, "TMPDIR=" + stage, "LANG=C", "GIT_CEILING_DIRECTORIES=" + stage,
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_ALLOW_PROTOCOL=file", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1"}
	post, err := r.replay(ctx, stage, file, env)
	if err != nil {
		return empty, err
	}
	request, err := arguspatch.StaticRequest(input, post)
	if err != nil {
		return empty, errArgusReviewIntegrity
	}
	name := filepath.Join(stage, "request.json")
	if err = os.WriteFile(name, request, 0400); err != nil {
		return empty, err
	}
	command := exec.CommandContext(ctx, filepath.Join(r.directory, "argus"), "patch-review", "--repo", r.config.Repository, "--store", store, "--request", name, "--input-dir", inputs)
	command.Dir, command.Env, command.WaitDelay = stage, env, time.Second
	prepareArgusProcess(command)
	stdout := boundedArgusStdout{limit: 2 << 20}
	command.Stdout = &stdout
	if err = command.Run(); err != nil {
		if stdout.overflow {
			return empty, errArgusReviewIntegrity
		}
		return empty, errors.New("Argus patch-review did not return a result")
	}
	receipt, err := arguspatch.VerifyStatic(input, post, r.config.PolicySHA256, stdout.buffer.Bytes())
	if err != nil {
		return empty, errArgusReviewIntegrity
	}
	return receipt, nil
}

// Replay only data. The patched tree is never built, executed or supplied as
// an authority for its own digest. Compare actual files, including mode changes.
func (r *patchReviewRunner) replay(ctx context.Context, stage, file string, env []string) (string, error) {
	tree := filepath.Join(stage, "source")
	if err := os.CopyFS(tree, os.DirFS(r.snapshot)); err != nil {
		return "", err
	}
	clean, err := sourceTreeDigest(tree, map[string]bool{})
	if err != nil || clean != r.clean {
		return "", errArgusReviewIntegrity
	}
	if _, err := os.Lstat(filepath.Join(tree, ".git")); !errors.Is(err, fs.ErrNotExist) {
		return "", errArgusReviewIntegrity
	}
	before, err := sourceTreeDigest(tree, r.allowed)
	if err != nil {
		return "", err
	}
	apply := exec.CommandContext(ctx, "/usr/bin/git", "--no-replace-objects", "apply", "--binary", "--whitespace=nowarn", file)
	apply.Dir, apply.Env, apply.WaitDelay = tree, env, time.Second
	prepareArgusProcess(apply)
	if err = apply.Run(); err != nil {
		return "", errArgusReviewIntegrity
	}
	after, err := sourceTreeDigest(tree, r.allowed)
	if err != nil || after != before {
		return "", errArgusReviewIntegrity
	}
	post, err := sourceTreeDigest(tree, map[string]bool{})
	if err != nil || post == clean {
		return "", errArgusReviewIntegrity
	}
	return post, nil
}
