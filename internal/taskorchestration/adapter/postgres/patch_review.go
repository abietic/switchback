package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/abietic/switchback/internal/taskorchestration/application"
)

// PatchReviewTarget binds the delivered revision using the same deliver-turn
// key as runtime settlement. Accept and Rework both advance tasks.revision.
func (store *DeliveryStore) PatchReviewTarget(ctx context.Context, scope application.DeliveryReviewScope, artifactID string) (application.PatchReviewTarget, error) {
	return patchTarget(ctx, store.pool, scope, artifactID)
}

func patchTarget(ctx context.Context, db argusReviewJobWriter, scope application.DeliveryReviewScope, artifactID string) (application.PatchReviewTarget, error) {
	var target application.PatchReviewTarget
	err := db.QueryRow(ctx, `
SELECT t.task_id,d.result_revision,a.worker_run_id,a.artifact_id,substr(a.object_checksum,8),
       substr(t.workspace_revision_id,5),substr(a.artifact_ref#>>'{source_checkpoint_ref,digest}',8),
       COALESCE(w.previous_worker_run_id,''),COALESCE(u.content#>>'{rework_target,artifact_id}',''),
       COALESCE(u.content#>>'{rework_target,artifact_sha256}','')
FROM tasks t
JOIN artifact_refs a ON a.task_id=t.task_id AND a.tenant_id=t.tenant_id
 AND a.user_id=t.initiator_user_id AND a.workspace_id=t.workspace_id AND a.artifact_id=$5
JOIN worker_runs w ON w.worker_run_id=a.worker_run_id AND w.worker_session_id=a.worker_session_id
 AND w.task_id=t.task_id AND w.status='completed'
JOIN agent_turns u ON u.agent_turn_id=a.agent_turn_id AND u.worker_run_id=w.worker_run_id
 AND u.worker_session_id=w.worker_session_id
JOIN task_transitions d ON d.task_id=t.task_id AND d.idempotency_key='deliver-turn/'||a.agent_turn_id
 AND d.trigger='worker_stage_result' AND d.from_state='running' AND d.to_state='delivered'
 AND d.result_revision<=t.revision
WHERE t.task_id=$1 AND t.tenant_id=$2 AND t.initiator_user_id=$3 AND t.workspace_id=$4
 AND t.workspace_revision_id ~ '^git-[0-9a-f]{40}([0-9a-f]{24})?$'
 AND a.artifact_type='patch' AND a.object_checksum ~ '^sha256:[0-9a-f]{64}$'
 AND a.artifact_ref#>>'{source_checkpoint_ref,digest}' ~ '^sha256:[0-9a-f]{64}$'
 AND a.artifact_ref @> jsonb_build_object('artifact_id',a.artifact_id,'task_id',t.task_id,
    'worker_session_id',a.worker_session_id,'worker_run_id',a.worker_run_id,'agent_turn_id',a.agent_turn_id,
    'tenant_id',t.tenant_id,'workspace_id',t.workspace_id,'user_id',t.initiator_user_id,
    'type','patch','sha256',substr(a.object_checksum,8),'completeness','complete','availability','online',
    'available_actions',jsonb_build_array('preview'))
 AND ((w.trigger_type='task_initial' AND w.previous_worker_run_id IS NULL AND NOT (u.content ? 'rework_target'))
   OR (w.trigger_type='task_rework' AND u.content#>>'{rework_target,source_worker_run_id}'=w.previous_worker_run_id
       AND u.content#>>'{rework_target,artifact_id}'<>''
       AND u.content#>>'{rework_target,artifact_sha256}' ~ '^[0-9a-f]{64}$'))`,
		scope.TaskID, scope.TenantID, scope.UserID, scope.WorkspaceID, artifactID).Scan(
		&target.TaskID, &target.TaskRevision, &target.WorkerRunID, &target.ArtifactID, &target.ArtifactSHA256,
		&target.BaseCommit, &target.BaseSourceSHA256, &target.PreviousRunID, &target.TargetArtifactID, &target.TargetSHA256)
	if errors.Is(err, pgx.ErrNoRows) {
		return target, application.ErrDeliveryReviewUnavailable
	}
	return target, err
}
