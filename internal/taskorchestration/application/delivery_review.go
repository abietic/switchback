package application

import (
	"context"
	"errors"
	"time"

	contractsv1 "github.com/abietic/switchback/internal/contracts/v1"
)

var (
	ErrDeliveryReviewUnavailable = errors.New("delivery review Task is unavailable")
	ErrDeliveryReviewStale       = errors.New("delivery review target is stale")
)

type DeliveryReviewScope struct {
	Actor
	WorkspaceID string
	TaskID      string
}

type DeliveryReviewReceipt struct {
	contractsv1.DeliveryReview
	Reviewer   string    `json:"reviewer"`
	RecordedAt time.Time `json:"recorded_at"`
}

type CurrentDeliveryReview struct {
	TaskRevision uint64                 `json:"task_revision"`
	Review       *DeliveryReviewReceipt `json:"review"`
}

type ArtifactDeliveryReview struct {
	Receipt  *DeliveryReviewReceipt
	Progress *ArtifactReviewProgress
}

type ArtifactReviewProgress struct {
	State          string `json:"state"`
	ArtifactID     string `json:"artifact_id"`
	WorkerRunID    string `json:"worker_run_id"`
	ArtifactSHA256 string `json:"artifact_sha256"`
}

type DeliveryReviewStore interface {
	ReadArtifactDeliveryReview(context.Context, DeliveryReviewScope, string) (ArtifactDeliveryReview, error)
	RecordDeliveryReview(context.Context, DeliveryReviewScope, contractsv1.DeliveryReview) (DeliveryReviewReceipt, error)
	ReadDeliveryReview(context.Context, DeliveryReviewScope) (CurrentDeliveryReview, error)
}
