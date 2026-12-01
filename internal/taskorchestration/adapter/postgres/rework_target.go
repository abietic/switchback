package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	contractsv1 "github.com/abietic/switchback/internal/contracts/v1"
	platformpostgres "github.com/abietic/switchback/internal/platform/postgres"
)

// The caller holds the Task, Session and previous Run locks. A delivery can contain
// other artifacts, and old snapshots may contain only the ID, Run and digest.
func readReworkTarget(ctx context.Context, tx platformpostgres.Tx, taskID, sessionID, runID, artifactID string) (*contractsv1.ReworkTarget, error) {
	var target contractsv1.ReworkTarget
	err := tx.QueryRow(ctx, `SELECT a.artifact_id,substr(a.object_checksum,8),a.worker_run_id,coalesce(a.artifact_ref->>'report_key','')
FROM tasks t
JOIN artifact_refs a ON a.task_id=t.task_id AND a.tenant_id=t.tenant_id AND a.user_id=t.initiator_user_id
 AND a.workspace_id=t.workspace_id AND a.worker_session_id=$2 AND a.worker_run_id=$3 AND a.artifact_id=$4
JOIN worker_sessions s ON s.worker_session_id=a.worker_session_id AND s.workspace_id=t.workspace_id
JOIN worker_runs w ON w.worker_run_id=a.worker_run_id AND w.task_id=t.task_id AND w.worker_session_id=s.worker_session_id
JOIN LATERAL (
 SELECT jsonb_agg(ref)->0 AS ref FROM jsonb_array_elements(t.result_refs) ref
 WHERE ref->>'artifact_id'=a.artifact_id HAVING count(*)=1
) delivery ON true
WHERE t.task_id=$1
 AND delivery.ref->'report_key' IS NOT DISTINCT FROM a.artifact_ref->'report_key'
 AND delivery.ref @> jsonb_build_object('worker_run_id',w.worker_run_id,'sha256',substr(a.object_checksum,8))
 AND a.artifact_ref @> jsonb_build_object(
   'artifact_id',a.artifact_id,'task_id',t.task_id,'workspace_id',t.workspace_id,'tenant_id',t.tenant_id,
   'user_id',t.initiator_user_id,'worker_session_id',s.worker_session_id,'worker_run_id',w.worker_run_id,
   'type',a.artifact_type,'sha256',substr(a.object_checksum,8),'completeness','complete','availability','online')
 AND NOT EXISTS (SELECT 1 FROM jsonb_each(delivery.ref) attr
   WHERE attr.key IN ('task_id','tenant_id','user_id','workspace_id','worker_session_id','type','completeness','availability')
     AND attr.value IS DISTINCT FROM a.artifact_ref->attr.key)
FOR SHARE OF a`, taskID, sessionID, runID, artifactID).Scan(&target.ArtifactID, &target.ArtifactSHA256, &target.SourceWorkerRunID, &target.ReportKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, platformpostgres.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if target.Validate() != nil {
		return nil, platformpostgres.ErrNotFound
	}
	return &target, nil
}
