package application

import "context"

// PatchReviewTarget comes exclusively from the frozen delivery, including for
// historical versions that no longer occur in tasks.result_refs.
type PatchReviewTarget struct {
	TaskID, WorkerRunID, ArtifactID, ArtifactSHA256 string
	TaskRevision                                    uint64
	BaseCommit, BaseSourceSHA256                    string
	PreviousRunID, TargetArtifactID, TargetSHA256   string
}

type PatchReviewTargets interface {
	PatchReviewTarget(context.Context, DeliveryReviewScope, string) (PatchReviewTarget, error)
}

// Progress and a committed envelope are mutually exclusive. A subprocess
// result in the private Argus store has no visibility on this read path.
type PatchReviewRecord struct {
	Envelope []byte
	Progress *ArtifactReviewProgress
}

type PatchReviewReceipts interface {
	PatchReceipt(context.Context, DeliveryReviewScope, PatchReviewTarget) (PatchReviewRecord, error)
}

type PatchReviewInput struct {
	Target                      PatchReviewTarget
	ObjectKey, PreviousReviewID string
}

type VerifiedPatchReview struct {
	Review   PatchReview
	Envelope []byte
}

type ArtifactPatchReview struct {
	Receipt  *PatchReview
	Progress *ArtifactReviewProgress
}

type PatchReviewReader interface {
	ReadPatchReview(context.Context, DeliveryReviewScope, string) (ArtifactPatchReview, error)
}

// PatchReview is advisory. It deliberately has no report verdict, command
// capability, private Argus run identifiers or idempotency key.
type PatchReview struct {
	SchemaVersion    string         `json:"schema_version"`
	Reviewer         string         `json:"reviewer"`
	TaskID           string         `json:"task_id"`
	TaskRevision     uint64         `json:"task_revision"`
	WorkerRunID      string         `json:"worker_run_id"`
	ArtifactID       string         `json:"artifact_id"`
	ArtifactSHA256   string         `json:"artifact_sha256"`
	BaseCommit       string         `json:"base_commit"`
	SourceSHA256     string         `json:"source_sha256"`
	ReviewID         string         `json:"review_id"`
	PreviousReviewID string         `json:"previous_review_id"`
	ResultSHA256     string         `json:"result_sha256"`
	PolicySHA256     string         `json:"policy_sha256"`
	Profile          string         `json:"profile"`
	Dimensions       []string       `json:"dimensions"`
	Coverage         string         `json:"coverage"`
	Assessment       string         `json:"assessment"`
	Findings         []PatchFinding `json:"findings"`
}

type PatchFinding struct {
	Path     string `json:"path"`
	Side     string `json:"side"`
	Line     uint32 `json:"line"`
	Severity string `json:"severity"`
	Summary  string `json:"summary"`
}
