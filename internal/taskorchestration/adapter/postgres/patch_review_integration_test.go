//go:build integration

package postgres_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	taskpg "github.com/abietic/switchback/internal/taskorchestration/adapter/postgres"
	app "github.com/abietic/switchback/internal/taskorchestration/application"
	"github.com/abietic/switchback/internal/testsupport/postgrestest"
)

func seedFrozenPatch(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := t.Context()
	seedContinuationTask(t, ctx, pool, time.Now().UTC())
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
}

func TestPatchJobFencesLateReceipt(t *testing.T) {
	ctx := t.Context()
	pool := postgrestest.Open(t)
	seedFrozenPatch(t, pool)
	store := taskpg.NewDeliveryStore(pool)
	scope := app.DeliveryReviewScope{Actor: exactContinuationCommand().Actor, WorkspaceID: "workspace-local", TaskID: "task-1"}
	exec := func(q string) {
		t.Helper()
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE tasks SET revision=3,status='delivered',result_refs=(SELECT jsonb_agg(artifact_ref) FROM artifact_refs)")
	profile := strings.Repeat("d", 64)
	source := taskpg.PatchReviewSource{Store: store, Profile: profile, Base: strings.Repeat("a", 40), Clean: strings.Repeat("c", 64)}
	frozen, err := store.PatchReviewTarget(ctx, scope, "patch-1")
	if err != nil {
		t.Fatal(err)
	}
	checkProgress := func(want string) {
		t.Helper()
		got, err := source.PatchReceipt(ctx, scope, frozen)
		if want == "" {
			if !errors.Is(err, app.ErrDeliveryReviewUnavailable) || got.Progress != nil {
				t.Fatal(got, err)
			}
			return
		}
		if err != nil || len(got.Envelope) != 0 || got.Progress == nil || got.Progress.State != want ||
			got.Progress.ArtifactID != frozen.ArtifactID || got.Progress.WorkerRunID != frozen.WorkerRunID || got.Progress.ArtifactSHA256 != frozen.ArtifactSHA256 {
			t.Fatalf("want %s, got %+v err=%v", want, got.Progress, err)
		}
	}
	enqueue := func() {
		t.Helper()
		if err := store.QueuePatchReviews(ctx, scope, profile, strings.Repeat("a", 40), strings.Repeat("c", 64)); err != nil {
			t.Fatal(err)
		}
	}
	claim := func(want bool) app.ArgusReviewJob {
		t.Helper()
		job, ok, err := store.ClaimPatchReview(ctx, scope, profile, time.Minute)
		if err != nil || ok != want {
			t.Fatalf("claim=%t want=%t err=%v", ok, want, err)
		}
		return job
	}
	enqueue()
	claim(false)
	checkProgress("")
	seedPriorDeliveryEvent(t, ctx, pool, time.Now().UTC())
	checkProgress("queued")
	wrongBase := source
	wrongBase.Base = strings.Repeat("e", 40)
	if _, err := wrongBase.PatchReceipt(ctx, scope, frozen); !errors.Is(err, app.ErrDeliveryReviewUnavailable) {
		t.Fatalf("unrelated deployment: %v", err)
	}
	claim(false)
	enqueue()
	checkProgress("queued")
	first := claim(true)
	checkProgress("running")
	for _, field := range []string{"task", "tenant", "user", "workspace", "artifact", "run", "digest", "revision", "profile"} {
		reader, other, key := source, scope, frozen
		switch field {
		case "task":
			other.TaskID = "other"
		case "tenant":
			other.TenantID = "other"
		case "user":
			other.UserID = "other"
		case "workspace":
			other.WorkspaceID = "other"
		case "artifact":
			key.ArtifactID = "other"
		case "run":
			key.WorkerRunID = "other"
		case "digest":
			key.ArtifactSHA256 = strings.Repeat("0", 64)
		case "revision":
			key.TaskRevision++
		case "profile":
			reader.Profile = strings.Repeat("0", 64)
		}
		if _, err := reader.PatchReceipt(ctx, other, key); !errors.Is(err, app.ErrDeliveryReviewUnavailable) {
			t.Fatalf("leaked progress for %s: %v", field, err)
		}
	}
	enqueue()
	claim(false)
	input, err := store.PatchInput(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	target := input.Target
	receipt := app.VerifiedPatchReview{Review: app.PatchReview{TaskID: target.TaskID, TaskRevision: target.TaskRevision, WorkerRunID: target.WorkerRunID, ArtifactID: target.ArtifactID, ArtifactSHA256: target.ArtifactSHA256, BaseCommit: target.BaseCommit, Profile: "patch-static.v1", ReviewID: "patch-fixture"}, Envelope: []byte("uncommitted")}
	exec("UPDATE argus_patch_review_jobs SET lease_until=clock_timestamp()-interval '1 second'")
	checkProgress("retrying")
	second := claim(true)
	if second.Attempt != 2 {
		t.Fatal("missing lease takeover")
	}
	if err := store.FinishPatchReview(ctx, first, input, receipt); !errors.Is(err, app.ErrDeliveryReviewStale) {
		t.Fatalf("expired owner: %v", err)
	}
	if err := store.ReleasePatchReview(ctx, first, "stale_target", true); !errors.Is(err, taskpg.ErrArgusReviewLeaseLost) {
		t.Fatalf("old claimant changed current lease: %v", err)
	}
	if _, err := store.PatchInput(ctx, second); err != nil {
		t.Fatal(err)
	}
	_, err = (app.TaskActionService{Store: taskpg.NewStore(pool), IDs: &actionIDs{}, Now: time.Now}).Rework(ctx, app.ReworkTaskCommand{
		Actor: scope.Actor, WorkspaceID: scope.WorkspaceID, TaskID: scope.TaskID, ExpectedTaskRevision: 3, Message: "Add coverage.", TargetArtifactID: "patch-1", IdempotencyKey: "stale-review-rework"})
	if err != nil {
		t.Fatal(err)
	}
	checkProgress("superseded")
	if err := store.FinishPatchReview(ctx, second, input, receipt); !errors.Is(err, app.ErrDeliveryReviewStale) {
		t.Fatalf("late after rework: %v", err)
	}
	if err := store.ReleasePatchReview(ctx, second, "stale_target", true); err != nil {
		t.Fatal(err)
	}
	checkProgress("superseded")
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM argus_patch_review_jobs WHERE status='superseded' AND receipt IS NULL AND review_id IS NULL").Scan(&count); err != nil || count != 1 {
		t.Fatalf("superseded=%d err=%v", count, err)
	}
}

func TestPatchReviewTargetUsesDeliveredRevisionAndPrivateFrozenArtifact(t *testing.T) {
	ctx := t.Context()
	pool := postgrestest.Open(t)
	seedFrozenPatch(t, pool)
	store := taskpg.NewDeliveryStore(pool)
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
