package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	pg "github.com/abietic/switchback/internal/platform/postgres"
	app "github.com/abietic/switchback/internal/taskorchestration/application"
)

// A delivery can reach the browser before the reconciler's first tick.
// Use exactly the same eligibility rules for this gap and for job creation.
const eligiblePatchDelivery = `
 FROM tasks t
 JOIN outbox_events e ON e.producer_context='task-orchestration' AND e.tenant_id=t.tenant_id
  AND e.event_type='TaskStageDelivered.v1' AND e.aggregate_type='Task' AND e.aggregate_id=t.task_id
  AND e.payload @> jsonb_build_object('task_id',t.task_id,'task_revision',t.revision)
  AND e.idempotency_key='TaskStageDelivered.v1/'||t.task_id||'/revision-'||t.revision::text
 JOIN artifact_refs a ON a.task_id=t.task_id AND a.tenant_id=t.tenant_id AND a.user_id=t.initiator_user_id
  AND a.workspace_id=t.workspace_id AND a.worker_run_id=t.current_worker_run_id AND a.artifact_type='patch'
 WHERE t.tenant_id=$1 AND t.initiator_user_id=$2 AND t.workspace_id=$3 AND t.workspace_revision_id='git-'||$5
  AND t.status='delivered' AND t.acceptance_mode='manual'
  AND a.artifact_ref#>>'{source_checkpoint_ref,digest}'='sha256:'||$6
  AND a.object_checksum ~ '^sha256:[0-9a-f]{64}$'
  AND t.result_refs @> jsonb_build_array(jsonb_build_object('artifact_id',a.artifact_id,
          'worker_run_id',a.worker_run_id,'sha256',substr(a.object_checksum,8)))
  AND NOT EXISTS (SELECT FROM artifact_refs other WHERE other.worker_run_id=a.worker_run_id
          AND other.artifact_type='patch' AND other.artifact_id<>a.artifact_id)
  AND NOT EXISTS (SELECT FROM argus_patch_review_jobs j WHERE j.task_id=t.task_id AND j.task_revision=t.revision)`

// Reconcile without consuming the projection publisher's event.
func (store *DeliveryStore) QueuePatchReviews(ctx context.Context, scope app.DeliveryReviewScope, profile, base, clean string) error {
	_, err := store.pool.Exec(ctx, `
 INSERT INTO argus_patch_review_jobs
 (task_id,task_revision,delivery_event_id,worker_run_id,artifact_id,artifact_sha256,profile_sha256)
 SELECT t.task_id,t.revision,e.event_id,a.worker_run_id,a.artifact_id,substr(a.object_checksum,8),$4`+eligiblePatchDelivery+`
 ORDER BY t.updated_at,t.task_id LIMIT 32 ON CONFLICT DO NOTHING`, scope.TenantID, scope.UserID, scope.WorkspaceID, profile, base, clean)
	return err
}

func (store *DeliveryStore) ClaimPatchReview(ctx context.Context, scope app.DeliveryReviewScope, profile string, lease time.Duration) (app.ArgusReviewJob, bool, error) {
	j := app.ArgusReviewJob{DeliveryReviewScope: scope, ProfileSHA256: profile}
	err := store.pool.QueryRow(ctx, `
 WITH candidate AS (
  SELECT j.task_id,j.task_revision FROM argus_patch_review_jobs j JOIN tasks t USING(task_id)
  WHERE t.tenant_id=$1 AND t.initiator_user_id=$2 AND t.workspace_id=$3 AND j.profile_sha256=$4
   AND ((j.status='pending' AND j.available_at<=clock_timestamp()) OR
        (j.status='running' AND j.lease_until<=clock_timestamp()))
  ORDER BY j.available_at,j.task_id,j.task_revision LIMIT 1 FOR UPDATE OF j SKIP LOCKED
 )
 UPDATE argus_patch_review_jobs j SET status='running',attempt=attempt+1,
  lease_until=clock_timestamp()+$5::bigint*interval '1 second'
 FROM candidate c WHERE j.task_id=c.task_id AND j.task_revision=c.task_revision
 RETURNING j.task_id,j.task_revision,j.worker_run_id,j.artifact_id,j.artifact_sha256,j.attempt`,
		scope.TenantID, scope.UserID, scope.WorkspaceID, profile, int64(lease/time.Second)).
		Scan(&j.TaskID, &j.TaskRevision, &j.WorkerRunID, &j.ArtifactID, &j.ArtifactSHA256, &j.Attempt)
	if errors.Is(err, pgx.ErrNoRows) {
		return j, false, nil
	}
	return j, err == nil, err
}

// Use the same Task lock as Accept and Rework, only for short database checks.
// Recheck the complete frozen input after Argus returns, including its predecessor.
func patchInput(ctx context.Context, tx pg.Tx, j app.ArgusReviewJob) (app.PatchReviewInput, error) {
	var input app.PatchReviewInput
	var sid string
	err := tx.QueryRow(ctx, `
 SELECT t.worker_session_id,a.object_key FROM tasks t
 JOIN argus_patch_review_jobs j ON j.task_id=t.task_id AND j.task_revision=t.revision
 JOIN artifact_refs a ON a.artifact_id=j.artifact_id
 WHERE t.task_id=$1 AND t.tenant_id=$2 AND t.initiator_user_id=$3 AND t.workspace_id=$4
 AND t.status='delivered' AND t.acceptance_mode='manual' AND t.revision=$5 AND t.current_worker_run_id=$6
 AND NOT EXISTS (SELECT FROM artifact_refs other WHERE other.worker_run_id=j.worker_run_id
         AND other.artifact_type='patch' AND other.artifact_id<>j.artifact_id)
 AND j.worker_run_id=$6 AND j.artifact_id=$7 AND j.artifact_sha256=$8 AND j.profile_sha256=$9
 AND j.status='running' AND j.attempt=$10 AND j.lease_until>clock_timestamp()
 FOR UPDATE OF t`, j.TaskID, j.TenantID, j.UserID, j.WorkspaceID, j.TaskRevision, j.WorkerRunID, j.ArtifactID, j.ArtifactSHA256, j.ProfileSHA256, j.Attempt).Scan(&sid, &input.ObjectKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return input, app.ErrDeliveryReviewStale
	}
	if err != nil {
		return input, err
	}
	ref, err := readReworkTarget(ctx, tx, string(j.TaskID), sid, string(j.WorkerRunID), j.ArtifactID)
	if errors.Is(err, pg.ErrNotFound) {
		return input, app.ErrDeliveryReviewStale
	}
	if err != nil {
		return input, err
	}
	t, err := patchTarget(ctx, tx, j.DeliveryReviewScope, j.ArtifactID)
	if err != nil {
		return input, err
	}
	if t.TaskRevision != j.TaskRevision || t.WorkerRunID != string(j.WorkerRunID) || t.ArtifactSHA256 != j.ArtifactSHA256 || ref.ArtifactSHA256 != j.ArtifactSHA256 {
		return input, app.ErrDeliveryReviewStale
	}
	input.Target = t
	if t.PreviousRunID != "" {
		prior, err := patchTarget(ctx, tx, j.DeliveryReviewScope, t.TargetArtifactID)
		if err != nil {
			return input, err
		}
		if prior.WorkerRunID != t.PreviousRunID || prior.ArtifactSHA256 != t.TargetSHA256 || prior.BaseCommit != t.BaseCommit || prior.BaseSourceSHA256 != t.BaseSourceSHA256 || prior.TaskRevision >= t.TaskRevision {
			return input, app.ErrDeliveryReviewStale
		}
		err = tx.QueryRow(ctx, `SELECT review_id FROM argus_patch_review_jobs
   WHERE task_id=$1 AND task_revision=$2 AND artifact_id=$3 AND worker_run_id=$4 AND artifact_sha256=$5
   AND profile_sha256=$6 AND status='recorded'`, j.TaskID, prior.TaskRevision, prior.ArtifactID, prior.WorkerRunID, prior.ArtifactSHA256, j.ProfileSHA256).Scan(&input.PreviousReviewID)
		if errors.Is(err, pgx.ErrNoRows) {
			return input, app.ErrDeliveryReviewStale
		}
		if err != nil {
			return input, err
		}
	}
	return input, nil
}

func (store *DeliveryStore) PatchInput(ctx context.Context, j app.ArgusReviewJob) (app.PatchReviewInput, error) {
	var input app.PatchReviewInput
	err := pg.InTransaction(ctx, store.pool, func(tx pg.Tx) error {
		var err error
		input, err = patchInput(ctx, tx, j)
		return err
	})
	return input, err
}

func (store *DeliveryStore) FinishPatchReview(ctx context.Context, j app.ArgusReviewJob, input app.PatchReviewInput, receipt app.VerifiedPatchReview) error {
	r, t := receipt.Review, input.Target
	if r.TaskID != t.TaskID || r.TaskRevision != t.TaskRevision || r.WorkerRunID != t.WorkerRunID ||
		r.ArtifactID != t.ArtifactID || r.ArtifactSHA256 != t.ArtifactSHA256 || r.BaseCommit != t.BaseCommit ||
		r.PreviousReviewID != input.PreviousReviewID || r.Profile != "patch-static.v1" || r.ReviewID == "" || len(receipt.Envelope) == 0 {
		return app.ErrDeliveryReviewStale
	}
	return pg.InTransaction(ctx, store.pool, func(tx pg.Tx) error {
		current, err := patchInput(ctx, tx, j)
		if err != nil {
			return err
		}
		if current != input {
			return app.ErrDeliveryReviewStale
		}
		return updatePatchJob(ctx, tx, j, "recorded", "", r.ReviewID, receipt.Envelope)
	})
}

func (store *DeliveryStore) ReleasePatchReview(ctx context.Context, j app.ArgusReviewJob, code string, terminal bool) error {
	status := "pending"
	if code == "stale_target" {
		status = "superseded"
	} else if terminal || j.Attempt >= 5 {
		status = "failed"
	}
	return updatePatchJob(ctx, store.pool, j, status, code, "", nil)
}

func updatePatchJob(ctx context.Context, db argusReviewJobWriter, j app.ArgusReviewJob, status, code, reviewID string, raw []byte) error {
	var updated string
	err := db.QueryRow(ctx, `UPDATE argus_patch_review_jobs SET status=$6,last_error_code=nullif($7,''),
   review_id=nullif($8,''),receipt=$9,lease_until=NULL,available_at=clock_timestamp()+attempt*interval '2 seconds'
 WHERE task_id=$1 AND task_revision=$2 AND artifact_id=$3 AND profile_sha256=$4 AND attempt=$5
  AND status='running' AND lease_until>clock_timestamp() RETURNING task_id`,
		j.TaskID, j.TaskRevision, j.ArtifactID, j.ProfileSHA256, j.Attempt, status, code, reviewID, raw).Scan(&updated)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrArgusReviewLeaseLost
	}
	return err
}

type PatchReviewSource struct {
	Store                *DeliveryStore
	Profile, Base, Clean string
}

// Read progress or the exact committed envelope in a single snapshot. Never
// poll an inactive profile or expose a private CLI result before the commit.
func (s PatchReviewSource) PatchReceipt(ctx context.Context, scope app.DeliveryReviewScope, target app.PatchReviewTarget) (app.PatchReviewRecord, error) {
	var record app.PatchReviewRecord
	var state string
	err := s.Store.pool.QueryRow(ctx, `
 SELECT j.receipt, CASE
   WHEN j.status IN ('pending','running') AND (
      t.status<>'delivered' OR t.revision<>j.task_revision OR t.current_worker_run_id IS DISTINCT FROM j.worker_run_id
      OR NOT t.result_refs @> jsonb_build_array(jsonb_build_object(
        'artifact_id',j.artifact_id,'worker_run_id',j.worker_run_id,'sha256',j.artifact_sha256))
   ) THEN 'superseded'
   WHEN j.status='pending' AND j.attempt>0 OR j.status='running' AND j.lease_until<=clock_timestamp() THEN 'retrying'
   WHEN j.status='pending' THEN 'queued'
   ELSE j.status END
 FROM argus_patch_review_jobs j JOIN tasks t USING(task_id)
 WHERE t.tenant_id=$1 AND t.initiator_user_id=$2 AND t.workspace_id=$3
  AND (j.profile_sha256=$4 OR j.status='recorded')
  AND t.task_id=$7 AND j.task_revision=$8 AND j.worker_run_id=$9 AND j.artifact_id=$10 AND j.artifact_sha256=$11
 UNION ALL
 SELECT NULL::bytea,'queued'`+eligiblePatchDelivery+`
  AND t.task_id=$7 AND t.revision=$8 AND a.worker_run_id=$9 AND a.artifact_id=$10 AND substr(a.object_checksum,8)=$11`,
		scope.TenantID, scope.UserID, scope.WorkspaceID, s.Profile, s.Base, s.Clean,
		scope.TaskID, target.TaskRevision, target.WorkerRunID, target.ArtifactID, target.ArtifactSHA256).Scan(&record.Envelope, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return record, app.ErrDeliveryReviewUnavailable
	}
	if err == nil && state != "recorded" {
		record.Progress = &app.ArtifactReviewProgress{
			State: state, ArtifactID: target.ArtifactID, WorkerRunID: target.WorkerRunID, ArtifactSHA256: target.ArtifactSHA256,
		}
	}
	return record, err
}
