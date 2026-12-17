// Package arguspatch reads operator-approved Argus observations. It never
// starts a reviewer, mutates a delivery or grants permission to accept it.
package arguspatch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"

	app "github.com/abietic/switchback/internal/taskorchestration/application"
)

type Reader struct {
	Directory string
	Targets   app.PatchReviewTargets
	Receipts  app.PatchReviewReceipts
}

var (
	invalid = errors.New("unverified Argus patch observation")
	id      = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,159}$`)
	digest  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	commit  = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
)

// Only the trusted host can stage this envelope. PostApplySHA256 comes from
// the independent replay, not the clean tree digest of repository-replay.v1.
type envelope struct {
	ResultSHA256    string `json:"result_sha256"`
	PolicySHA256    string `json:"policy_sha256"`
	PostApplySHA256 string `json:"post_apply_sha256"`
	Result          string `json:"result"`
}

// Keep field order in sync with Argus' Go encoding of the v1alpha1 CLI.
type request struct {
	SchemaVersion    string `json:"schema_version"`
	IdempotencyKey   string `json:"idempotency_key"`
	TaskID           string `json:"task_id"`
	TaskRevision     uint64 `json:"task_revision"`
	WorkerRunID      string `json:"worker_run_id"`
	ArtifactID       string `json:"artifact_id"`
	ArtifactSHA256   string `json:"artifact_sha256"`
	BaseCommit       string `json:"base_commit"`
	SourceSHA256     string `json:"source_sha256"`
	RetestSHA256     string `json:"retest_sha256"`
	Profile          string `json:"profile"`
	PreviousReviewID string `json:"previous_review_id"`
	BaseSourceSHA256 string `json:"base_source_sha256"`
}

type finding struct {
	ID          string `json:"id"`
	Fingerprint string `json:"fingerprint"`
	app.PatchFinding
}

type result struct {
	SchemaVersion string    `json:"schema_version"`
	ReviewID      string    `json:"review_id"`
	RequestSHA256 string    `json:"request_sha256"`
	Request       request   `json:"request"`
	PolicySHA256  string    `json:"policy_sha256"`
	HeadCommit    string    `json:"head_commit"`
	SourceRunID   string    `json:"source_run_id"`
	FormalRunID   string    `json:"formal_run_id"`
	Dimensions    []string  `json:"dimensions"`
	Coverage      string    `json:"coverage"`
	Assessment    string    `json:"assessment"`
	Findings      []finding `json:"findings"`
	Recurring     []string  `json:"recurring"`
	NotObserved   []string  `json:"not_observed"`
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func (reader Reader) ReadPatchReview(ctx context.Context, scope app.DeliveryReviewScope, artifactID string) (app.ArtifactPatchReview, error) {
	var empty app.ArtifactPatchReview
	target, err := reader.Targets.PatchReviewTarget(ctx, scope, artifactID)
	if err != nil {
		return empty, err
	}
	result, err := reader.read(ctx, scope, target)
	if err != nil || result.Progress != nil {
		return result, err
	}
	review := result.Receipt
	if target.PreviousRunID != "" {
		previous, err := reader.Targets.PatchReviewTarget(ctx, scope, target.TargetArtifactID)
		if err != nil {
			return empty, err
		}
		if previous.WorkerRunID != target.PreviousRunID || previous.ArtifactSHA256 != target.TargetSHA256 ||
			previous.TaskRevision >= target.TaskRevision || previous.BaseCommit != target.BaseCommit ||
			previous.BaseSourceSHA256 != target.BaseSourceSHA256 {
			return empty, invalid
		}
		predecessor, err := reader.read(ctx, scope, previous)
		if err != nil {
			return empty, err
		}
		prior := predecessor.Receipt
		if prior == nil || prior.ReviewID != review.PreviousReviewID || prior.PolicySHA256 != review.PolicySHA256 ||
			prior.Profile != review.Profile || !slices.Equal(prior.Dimensions, review.Dimensions) {
			return empty, invalid
		}
	}
	return result, nil
}

func (reader Reader) read(ctx context.Context, scope app.DeliveryReviewScope, target app.PatchReviewTarget) (app.ArtifactPatchReview, error) {
	var result app.ArtifactPatchReview
	var review app.PatchReview
	var err error
	if reader.Receipts != nil {
		record, readErr := reader.Receipts.PatchReceipt(ctx, scope, target)
		if readErr != nil {
			return result, readErr
		}
		if progress := record.Progress; progress != nil {
			if len(record.Envelope) != 0 || progress.ArtifactID != target.ArtifactID ||
				progress.WorkerRunID != target.WorkerRunID || progress.ArtifactSHA256 != target.ArtifactSHA256 {
				return result, invalid
			}
			result.Progress = progress
			return result, nil
		}
		review, err = decodeReceipt(record.Envelope, target)
	} else {
		root, openErr := os.OpenRoot(reader.Directory)
		if openErr != nil {
			return result, openErr
		}
		defer root.Close()
		review, err = load(root, target)
	}
	if err == nil {
		result.Receipt = &review
	}
	return result, err
}

func load(root *os.Root, target app.PatchReviewTarget) (app.PatchReview, error) {
	var empty app.PatchReview
	// No caller-supplied path. Reject symlinks, devices and oversized receipts.
	if !id.MatchString(target.ArtifactID) {
		return empty, invalid
	}
	name := target.ArtifactID + ".json"
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return empty, app.ErrDeliveryReviewUnavailable
	}
	const limit = 4 << 20
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return empty, invalid
	}
	file, err := root.Open(name)
	if err != nil {
		return empty, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(raw) > limit {
		return empty, invalid
	}
	return decodeReceipt(raw, target)
}

func decodeReceipt(raw []byte, target app.PatchReviewTarget) (app.PatchReview, error) {
	var empty app.PatchReview
	var e envelope
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&e) != nil || decoder.Decode(&struct{}{}) != io.EOF ||
		e.ResultSHA256 != sum([]byte(e.Result)) {
		return empty, invalid
	}
	var r result
	if json.Unmarshal([]byte(e.Result), &r) != nil {
		return empty, invalid
	}
	// Require a single canonical CLI line, including LF. This also rejects
	// duplicate, unknown, missing and case-folded fields inside the receipt.
	encoded, err := json.Marshal(r)
	if err != nil || string(encoded)+"\n" != e.Result || !r.matches(target, e) {
		return empty, invalid
	}
	q := r.Request
	out := app.PatchReview{
		SchemaVersion: "gateway.patch_review.v1", Reviewer: "argus",
		TaskID: q.TaskID, TaskRevision: q.TaskRevision, WorkerRunID: q.WorkerRunID,
		ArtifactID: q.ArtifactID, ArtifactSHA256: q.ArtifactSHA256, BaseCommit: q.BaseCommit, SourceSHA256: q.SourceSHA256,
		ReviewID: r.ReviewID, PreviousReviewID: q.PreviousReviewID, ResultSHA256: e.ResultSHA256,
		PolicySHA256: r.PolicySHA256, Profile: q.Profile, Dimensions: r.Dimensions,
		Coverage: r.Coverage, Assessment: r.Assessment, Findings: make([]app.PatchFinding, 0, len(r.Findings)),
	}
	for _, f := range r.Findings {
		out.Findings = append(out.Findings, f.PatchFinding)
	}
	return out, nil
}

func (r result) matches(t app.PatchReviewTarget, e envelope) bool {
	q := r.Request
	req, _ := json.Marshal(q)
	if r.SchemaVersion != "argus.patch_review_result.v1alpha1" || q.SchemaVersion != "argus.patch_review_request.v1alpha1" ||
		q.TaskID != t.TaskID || q.TaskRevision != t.TaskRevision || q.WorkerRunID != t.WorkerRunID ||
		q.ArtifactID != t.ArtifactID || q.ArtifactSHA256 != t.ArtifactSHA256 || q.BaseCommit != t.BaseCommit ||
		q.BaseSourceSHA256 != t.BaseSourceSHA256 || q.SourceSHA256 != e.PostApplySHA256 || !digest.MatchString(q.SourceSHA256) ||
		!id.MatchString(q.IdempotencyKey) || r.ReviewID != "patch-"+sum([]byte(q.IdempotencyKey)) ||
		r.RequestSHA256 != sum(req) || r.PolicySHA256 != e.PolicySHA256 || !digest.MatchString(r.PolicySHA256) ||
		(q.PreviousReviewID == "") != (t.PreviousRunID == "") || q.PreviousReviewID == r.ReviewID ||
		(q.RetestSHA256 != "" && !digest.MatchString(q.RetestSHA256)) || !commit.MatchString(r.HeadCommit) ||
		len(r.HeadCommit) != len(q.BaseCommit) || r.HeadCommit == q.BaseCommit || !id.MatchString(r.SourceRunID) {
		return false
	}
	switch q.Profile {
	case "patch-pi.v1":
		if !id.MatchString(r.FormalRunID) || len(r.Dimensions) == 0 {
			return false
		}
	case "patch-static.v1":
		if r.FormalRunID != "" || len(r.Dimensions) > 0 {
			return false
		}
	default:
		return false
	}
	if r.Dimensions == nil || len(r.Dimensions) > 16 || r.Findings == nil || len(r.Findings) > 256 ||
		r.Recurring == nil || r.NotObserved == nil || (q.PreviousReviewID == "" && len(r.Recurring)+len(r.NotObserved) > 0) {
		return false
	}
	for i, d := range r.Dimensions {
		if !id.MatchString(d) || (i > 0 && d <= r.Dimensions[i-1]) {
			return false
		}
	}
	for _, f := range r.Findings {
		if !id.MatchString(f.ID) || !id.MatchString(f.Severity) || !digest.MatchString(f.Fingerprint) ||
			!fs.ValidPath(f.Path) || f.Path == "." || strings.ContainsAny(f.Path, "\\:\r\n\x00") ||
			(f.Side != "file" && (f.Line == 0 || (f.Side != "old" && f.Side != "new"))) ||
			strings.TrimSpace(f.Summary) == "" || len(f.Summary) > 4096 {
			return false
		}
	}
	if r.Coverage == "partial" {
		return r.Assessment == "inconclusive" && len(r.NotObserved) == 0
	}
	return r.Coverage == "complete" && ((r.Assessment == "no_findings" && len(r.Findings) == 0) ||
		(r.Assessment == "findings" && len(r.Findings) > 0))
}
