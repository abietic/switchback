//go:build integration

package postgres_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	taskpg "github.com/abietic/switchback/internal/taskorchestration/adapter/postgres"
	app "github.com/abietic/switchback/internal/taskorchestration/application"
	"github.com/abietic/switchback/internal/testsupport/postgrestest"
)

func TestPatchReviewTargetUsesDeliveredRevisionAndPrivateFrozenArtifact(t *testing.T) {
	ctx := t.Context()
	pool := postgrestest.Open(t)
	seedContinuationTask(t, ctx, pool, time.Now().UTC())
	store := taskpg.NewDeliveryStore(pool)
	_, err := pool.Exec(ctx, `
 UPDATE tasks SET status='completed',revision=4,workspace_revision_id='git-'||repeat('a',40);
 INSERT INTO task_transitions (transition_id,task_id,idempotency_key,expected_revision,result_revision,
 from_state,to_state,trigger,result,occurred_at)
 VALUES ('delivery','task-1','deliver-turn/turn-1',2,3,'running','delivered','worker_stage_result','{}',now());
 INSERT INTO trace_manifests (trace_stream_id,tenant_id,user_id,workspace_id,worker_session_id,
 worker_run_id,agent_turn_id,runtime_instance_id,runtime_generation,manifest_object_key,
 manifest_checksum,manifest_size_bytes,manifest,publication_idempotency_key,visible_at)
 VALUES ('trace','tenant-local','user-local','workspace-local','session-1','run-1','turn-1',
 'runtime-1',1,'test/manifest','sha256:'||repeat('a',64),0,'{}','publish-1',now());
 INSERT INTO artifact_refs (artifact_id,trace_stream_id,tenant_id,user_id,workspace_id,task_id,worker_session_id,
 worker_run_id,agent_turn_id,runtime_instance_id,runtime_generation,artifact_type,object_key,
 object_checksum,size_bytes,artifact_ref,visible_at)
 VALUES ('patch-1','trace','tenant-local','user-local','workspace-local','task-1','session-1','run-1',
 'turn-1','runtime-1',1,'patch','test/patch','sha256:'||repeat('b',64),42,
 jsonb_build_object('artifact_id','patch-1','task_id','task-1','worker_session_id','session-1',
 'worker_run_id','run-1','agent_turn_id','turn-1','tenant_id','tenant-local','user_id','user-local',
 'workspace_id','workspace-local','type','patch','sha256',repeat('b',64),'completeness','complete',
 'availability','online','available_actions',jsonb_build_array('preview'),
 'source_checkpoint_ref',jsonb_build_object('digest','sha256:'||repeat('c',64))),now())`)
	if err != nil {
		t.Fatal(err)
	}
	scope := app.DeliveryReviewScope{Actor: app.Actor{TenantID: "tenant-local", UserID: "user-local"}, WorkspaceID: "workspace-local", TaskID: "task-1"}
	got, err := store.PatchReviewTarget(ctx, scope, "patch-1")
	if err != nil || got.TaskRevision != 3 || got.WorkerRunID != "run-1" || got.BaseCommit != strings.Repeat("a", 40) ||
		got.ArtifactSHA256 != strings.Repeat("b", 64) || got.BaseSourceSHA256 != strings.Repeat("c", 64) {
		t.Fatalf("target=%+v err=%v", got, err)
	}
	for _, field := range []string{"task", "user", "tenant", "workspace", "artifact"} {
		other, key := scope, "patch-1"
		switch field {
		case "task":
			other.TaskID = "other"
		case "user":
			other.UserID = "other"
		case "tenant":
			other.TenantID = "other"
		case "workspace":
			other.WorkspaceID = "other"
		case "artifact":
			key = "other"
		}
		if _, err := store.PatchReviewTarget(ctx, other, key); !errors.Is(err, app.ErrDeliveryReviewUnavailable) {
			t.Fatalf("scope leak for %s: %v", field, err)
		}
	}
	for _, field := range []string{"availability", "completeness", "sha256", "type", "available_actions", "worker_run_id", "source_checkpoint_ref"} {
		var original []byte
		if err := pool.QueryRow(ctx, "SELECT artifact_ref FROM artifact_refs").Scan(&original); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, "UPDATE artifact_refs SET artifact_ref=artifact_ref-$1::text", field); err != nil {
			t.Fatal(err)
		}
		if _, err := store.PatchReviewTarget(ctx, scope, "patch-1"); !errors.Is(err, app.ErrDeliveryReviewUnavailable) {
			t.Fatalf("missing %s authorized: %v", field, err)
		}
		if _, err := pool.Exec(ctx, "UPDATE artifact_refs SET artifact_ref=$1", original); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, "UPDATE task_transitions SET idempotency_key='deliver-turn/other'"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PatchReviewTarget(ctx, scope, "patch-1"); !errors.Is(err, app.ErrDeliveryReviewUnavailable) {
		t.Fatalf("wrong delivery authorized: %v", err)
	}
}
