//go:build integration && argusoffline

package postgres_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	contract "github.com/abietic/switchback/internal/contracts/v1"
	"github.com/abietic/switchback/internal/taskorchestration/adapter/arguspatch"
	pg "github.com/abietic/switchback/internal/taskorchestration/adapter/postgres"
	app "github.com/abietic/switchback/internal/taskorchestration/application"
	"github.com/abietic/switchback/internal/testsupport/postgrestest"
)

// This opt-in acceptance test starts a real Backend against a disposable
// schema. Only the Worker publication is a fixture; no Worker is launched.
func TestOfflinePatchReviewRecovery(t *testing.T) {
	ctx := t.Context()
	pool := postgrestest.Open(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	sql := func(q string, args ...any) { t.Helper(); _, err := pool.Exec(ctx, q, args...); check(err) }
	value := func(q string) string { t.Helper(); var s string; check(pool.QueryRow(ctx, q).Scan(&s)); return s }
	root := t.TempDir()
	read := func(p string) []byte { t.Helper(); b, err := os.ReadFile(p); check(err); return b }
	var snapshot struct {
		Commit string
		Digest string `json:"source_sha256"`
	}
	check(json.Unmarshal(read(filepath.Join(os.Getenv("SB_PATCH_SNAPSHOT"), "manifest.json")), &snapshot))
	seedContinuationTask(t, ctx, pool, time.Now().UTC())
	sql("UPDATE tasks SET workspace_revision_id=$1,status='running',revision=3", "git-"+snapshot.Commit)
	sql("UPDATE worker_sessions SET workspace_revision_id=$1", "git-"+snapshot.Commit)
	ids := &actionIDs{}
	service := app.TaskDeliveryService{Store: pg.NewDeliveryStore(pool), IDs: ids, Now: time.Now}
	publish := func(index int, run, turn string) string {
		t.Helper()
		patch := read(filepath.Join(os.Getenv("SB_PATCH_INPUTS"), fmt.Sprintf("round-%d", index), "delivery.patch"))
		now := time.Now().UTC()
		ref := continuationArtifacts(now, app.ContinuedTask{WorkerRunID: run, AgentTurnID: turn})[1]
		ref.ArtifactID = fmt.Sprintf("artifact-patch-%d", index)
		ref.AvailableActions = []string{"preview", "download"}
		ref.SHA256 = fmt.Sprintf("%x", sha256.Sum256(patch))
		ref.SizeBytes = int64(len(patch))
		ref.SourceCheckpointRef.Digest = "sha256:" + snapshot.Digest
		raw, err := json.Marshal(ref)
		check(err)
		key := "objects/tenants/tenant-local/users/user-local/workspaces/workspace-local/sessions/session-1/runs/" + run + "/turns/" + turn + "/patch/sha256/" + ref.SHA256
		check(os.MkdirAll(filepath.Dir(filepath.Join(root, key)), 0700))
		check(os.WriteFile(filepath.Join(root, key), patch, 0400))
		sql(`INSERT INTO trace_manifests(trace_stream_id,tenant_id,user_id,workspace_id,worker_session_id,worker_run_id,
 agent_turn_id,runtime_instance_id,runtime_generation,manifest_object_key,manifest_checksum,manifest_size_bytes,
 manifest,publication_idempotency_key,visible_at)
 VALUES('trace-'||$1,'tenant-local','user-local','workspace-local','session-1',$1,$2,'runtime-1',1,
 'manifest/'||$1,'sha256:'||repeat('a',64),0,'{}','publish-'||$1,now())`, run, turn)
		sql(`INSERT INTO artifact_refs(artifact_id,trace_stream_id,tenant_id,user_id,workspace_id,task_id,worker_session_id,worker_run_id,
 agent_turn_id,runtime_instance_id,runtime_generation,artifact_type,object_key,object_checksum,size_bytes,artifact_ref,visible_at)
 VALUES($1,'trace-'||$2,'tenant-local','user-local','workspace-local','task-1','session-1',$2,$3,'runtime-1',1,
 'patch',$4,$5,$6,$7,now())`, ref.ArtifactID, run, turn, key, "sha256:"+ref.SHA256, len(patch), raw)
		sql("UPDATE worker_runs SET status='completed',terminal_at=now() WHERE worker_run_id=$1", run)
		sql("UPDATE agent_turns SET status='completed',terminal_at=now() WHERE agent_turn_id=$1", turn)
		sql("UPDATE worker_sessions SET status='waiting_user', active_worker_run_id=NULL")
		result, err := service.RecordStageResult(ctx, app.RecordStageResultCommand{
			Actor: exactContinuationCommand().Actor, TaskID: "task-1", WorkerSessionID: "session-1", WorkerRunID: run,
			ExpectedTaskRevision: uint64(1 + index*2), ArtifactRefs: []contract.ArtifactRef{ref}, IdempotencyKey: "deliver-turn/" + turn,
		})
		check(err)
		if result.Status != "delivered" || result.Revision != uint64(2+index*2) {
			t.Fatal(result)
		}
		t.Logf("delivered r%d %s patch %s", result.Revision, run, ref.SHA256)
		return ref.ArtifactID
	}
	// Hold the real commit at the database boundary. The child's ledger must
	// already contain a completed result, but the HTTP reader must return 404.
	sql(`CREATE FUNCTION pause_receipt() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN PERFORM pg_advisory_xact_lock(hashtext(current_schema())::bigint); RETURN NEW; END $$;
 CREATE TRIGGER pause_commit BEFORE UPDATE ON argus_patch_review_jobs FOR EACH ROW
 WHEN (NEW.status='recorded') EXECUTE FUNCTION pause_receipt()`)
	first := publish(1, "run-1", "turn-1")
	gate, err := pool.Begin(ctx)
	check(err)
	defer gate.Rollback(ctx)
	_, err = gate.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext(current_schema())::bigint)")
	check(err)
	db, err := url.Parse(os.Getenv("SWITCHBACK_TEST_DATABASE_URL"))
	check(err)
	query := db.Query()
	query.Set("search_path", value("SELECT current_schema()"))
	db.RawQuery = query.Encode()
	var endpoint string
	var backend *exec.Cmd
	var log bytes.Buffer
	stop := func() {
		if backend != nil {
			_ = backend.Process.Kill()
			_ = backend.Wait()
			backend = nil
		}
	}
	defer func() {
		stop()
		if t.Failed() {
			t.Logf("Backend: %.1800s", log.String())
		}
	}()
	start := func() {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		check(err)
		addr := ln.Addr().String()
		check(ln.Close())
		endpoint = "http://" + addr
		backend = exec.CommandContext(ctx, os.Getenv("SB_PATCH_BACKEND"))
		backend.Env = []string{"PATH=/usr/bin:/bin", "SWITCHBACK_WEB_ADDRESS=" + addr, "SWITCHBACK_DATABASE_URL=" + db.String(),
			"SWITCHBACK_DATA_ROOT=" + root, "SWITCHBACK_M1_WORKER_DELIVERY_ENABLED=0", "SWITCHBACK_M2_ASSISTANT_ENABLED=0",
			"SWITCHBACK_REPOSITORY_SNAPSHOT=" + os.Getenv("SB_PATCH_SNAPSHOT"), "SWITCHBACK_ARGUS_PATCH_REVIEW_CONFIG=" + os.Getenv("SB_PATCH_CONFIG")}
		backend.Stderr = &log
		backend.Stdout = &log
		check(backend.Start())
		t.Logf("Backend pid %d", backend.Process.Pid)
	}
	wait := func(test func() bool) {
		t.Helper()
		until := time.Now().Add(100 * time.Second)
		for !test() {
			state := value("SELECT coalesce(string_agg(status||'/'||attempt||'/'||coalesce(last_error_code,''),','),'none') FROM argus_patch_review_jobs")
			if time.Now().After(until) || bytes.Contains([]byte(state), []byte("failed/")) {
				t.Fatalf("wait failed, jobs %s", state)
			}
			time.Sleep(150 * time.Millisecond)
		}
	}
	client := &http.Client{Transport: &http.Transport{}, Timeout: 4 * time.Second}
	defer client.CloseIdleConnections()
	call := func(method, path, body string, status int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, endpoint+"/api/v1/tasks/task-1/"+path, bytes.NewBufferString(body))
		check(err)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		check(err)
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		check(err)
		if resp.StatusCode != status {
			t.Fatalf("%s: %d %.240s", path, resp.StatusCode, raw)
		}
		return raw
	}
	get := func(id string, status int) []byte { return call("GET", "artifacts/"+id+"/patch-review", "", status) }
	start()
	wait(func() bool {
		return value(`SELECT EXISTS(SELECT FROM pg_locks l JOIN pg_locks h ON h.objid=(hashtext(current_schema())::bigint & 4294967295)::oid AND h.granted
 WHERE h.locktype='advisory' AND NOT l.granted AND l.locktype=h.locktype AND l.objid=h.objid)::text`) == "true"
	})
	var pending struct {
		Status app.ArtifactReviewProgress `json:"review_status"`
	}
	check(json.Unmarshal(get(first, 404), &pending))
	if pending.Status.State != "running" || pending.Status.ArtifactID != first || pending.Status.WorkerRunID != "run-1" {
		t.Fatalf("interrupted receipt should still show an active job: %+v", pending.Status)
	}
	paths, err := filepath.Glob(filepath.Join(root, "argus-patch-review", "*", "store", "artifacts", "sha256", "*", "*"))
	check(err)
	var original []byte
	for _, path := range paths {
		data := read(path)
		if bytes.HasPrefix(data, []byte(`{"schema_version":"argus.patch_review_result.v1alpha1"`)) {
			if original != nil {
				t.Fatal("multiple results before interruption")
			}
			original = data
		}
	}
	if len(original) == 0 {
		t.Fatal("missing durable result before interruption")
	}
	stop()
	check(gate.Rollback(ctx))
	sql("DROP TRIGGER pause_commit ON argus_patch_review_jobs")
	if value("SELECT status||'/'||attempt||'/'||(receipt IS NULL) FROM argus_patch_review_jobs") != "running/1/true" {
		t.Fatal("receipt escaped interrupted transaction")
	}
	t.Logf("SIGKILL after durable Argus bytes %x; no receipt", sha256.Sum256(original))
	store := pg.NewDeliveryStore(pool)
	job := app.ArgusReviewJob{
		DeliveryReviewScope: app.DeliveryReviewScope{Actor: exactContinuationCommand().Actor, WorkspaceID: "workspace-local", TaskID: "task-1"},
		TaskRevision:        4, WorkerRunID: "run-1", ArtifactID: first, Attempt: 1,
		ProfileSHA256:  value("SELECT profile_sha256 FROM argus_patch_review_jobs"),
		ArtifactSHA256: value("SELECT artifact_sha256 FROM argus_patch_review_jobs"),
	}
	input, err := store.PatchInput(ctx, job)
	check(err)
	start()
	wait(func() bool { return value("SELECT status FROM argus_patch_review_jobs") == "recorded" })
	firstBody := get(first, 200)
	var a, b app.PatchReview
	check(json.Unmarshal(firstBody, &a))
	if a.ResultSHA256 != fmt.Sprintf("%x", sha256.Sum256(original)) || value("SELECT attempt::text FROM argus_patch_review_jobs") != "2" {
		t.Fatal("recovery changed receipt")
	}
	t.Log("lease reclaimed, exact original result recovered")
	rework := `{"schema_version":"gateway.task_command.v1","expected_task_revision":4,"idempotency_key":"review-fixture-rework","message":"Cover the baseline digest regression.","target_artifact_id":"` + first + `"}`
	call("POST", "rework", rework, 202)
	call("POST", "rework", rework, 202)
	var run, turn, target string
	check(pool.QueryRow(ctx, `SELECT worker_run_id,agent_turn_id,content#>>'{rework_target,artifact_id}' FROM agent_turns WHERE worker_run_id <> 'run-1'`).Scan(&run, &turn, &target))
	if target != first || run == "run-1" {
		t.Fatal("wrong rework binding")
	}
	late, err := arguspatch.VerifyStatic(input, a.SourceSHA256, a.PolicySHA256, original)
	check(err)
	if err := store.FinishPatchReview(ctx, job, input, late); !errors.Is(err, app.ErrDeliveryReviewStale) {
		t.Fatalf("late r4 write after targeted rework: %v", err)
	}
	t.Log("original r4 receipt rejected after Rework")
	second := publish(2, run, turn)
	wait(func() bool {
		return value("SELECT count(*)::text FROM argus_patch_review_jobs WHERE status='recorded'") == "2"
	})
	check(json.Unmarshal(get(second, 200), &b))
	secondTarget, err := store.PatchReviewTarget(ctx, job.DeliveryReviewScope, second)
	check(err)
	if _, err = arguspatch.VerifyStatic(app.PatchReviewInput{Target: secondTarget, PreviousReviewID: a.ReviewID}, b.SourceSHA256, b.PolicySHA256, original); err == nil {
		t.Fatal("r4 receipt was accepted as the r6 observation")
	}
	if !bytes.Equal(firstBody, get(first, 200)) || b.PreviousReviewID != a.ReviewID || b.PolicySHA256 != a.PolicySHA256 || a.Profile != "patch-static.v1" || b.Profile != a.Profile || b.WorkerRunID != run || b.TaskRevision != 6 || a.TaskRevision != 4 {
		t.Fatal("unexpected lineage")
	}
	if value(`SELECT status||'/'||revision||'/'||acceptance_mode||'/'||(SELECT count(*) FROM worker_runs)||'/'||(SELECT count(*) FROM argus_patch_review_jobs) FROM tasks`) != "delivered/6/manual/2/2" {
		t.Fatal("unexpected decision or duplicate work")
	}
	t.Logf("r4 %s -> r6 %s, two runs, unchanged historical receipt, delivered/manual", a.ReviewID, b.ReviewID)
	t.Logf("post-apply %s -> %s, assessments %s -> %s", a.SourceSHA256, b.SourceSHA256, a.Assessment, b.Assessment)
}
