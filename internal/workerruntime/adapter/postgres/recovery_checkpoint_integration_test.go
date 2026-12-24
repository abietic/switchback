//go:build integration

package postgres

import (
	"context"
	"strings"
	"testing"

	"github.com/abietic/switchback/internal/testsupport/postgrestest"
)

func TestRecoveryCheckpointFollowsOnlyTheResidentRunChain(t *testing.T) {
	pool := postgrestest.Open(t)
	ctx := context.Background()
	digest := "sha256:" + strings.Repeat("a", 64)
	// Shadow worker_runs only for this statement to exercise broken links
	// without modifying foreign keys or any persisted fixtures.
	const query = `WITH worker_runs(worker_run_id,previous_worker_run_id,trigger_type,start_snapshot,worker_session_id,task_id,status,agent_profile_id,agent_profile_revision,agent_profile_digest) AS (VALUES
 ('initial',NULL::text,'task_initial',jsonb_build_object('working_copy_checkpoint_digest',$1::text),$2::text,$3::text,$4::text,$9::text,'1',$5::text),
 ('first','initial','task_rework',jsonb_build_object('continued_from_worker_run_id',$6::text,'resident_runtime_instance_id',$7::text),'session','task','completed',$9::text,'1','profile-digest'),
 ('current','first','task_rework',jsonb_build_object('continued_from_worker_run_id','first','resident_runtime_instance_id','runtime') || $8::jsonb,'session','task','completed',$9::text,'1','profile-digest'))
 SELECT COALESCE(` + recoveryCheckpointSQL + `,'') FROM worker_runs failed_run
 CROSS JOIN (SELECT 'runtime' AS runtime_instance_id) failed_runtime
 WHERE failed_run.worker_run_id='current'`
	for _, tc := range []struct {
		name        string
		n           int
		value, want string
	}{
		{"two successive reworks", 0, digest, digest},
		{"unrelated profile", 8, "other", ""},
		{"bad digest", 0, "sha256:123", ""},
		{"other session", 1, "elsewhere", ""},
		{"other task", 2, "other", ""},
		{"incomplete", 3, "running", ""},
		{"profile changed", 4, "new", ""},
		{"different predecessor", 5, "bad-link", ""},
		{"different runtime", 6, "other", ""},
		{"explicit null", 7, `{"working_copy_checkpoint_digest":null}`, ""},
		{"explicit malformed cannot fall back", 7, `{"working_copy_checkpoint_digest":"invalid"}`, "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []any{digest, "session", "task", "completed", "profile-digest", "initial", "runtime", "{}", "deepseek-codex-first-report-v1"}
			args[tc.n] = tc.value
			var got string
			if err := pool.QueryRow(ctx, query, args...).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("checkpoint %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRecoveryCheckpointBoundsResidentReworkTraversal(t *testing.T) {
	pool := postgrestest.Open(t)
	ctx := context.Background()
	digest := "sha256:" + strings.Repeat("b", 64)
	const query = `WITH worker_runs AS (
        SELECT n::text AS worker_run_id,(n-1)::text AS previous_worker_run_id,
               CASE WHEN n=0 THEN 'task_initial' ELSE 'task_rework' END AS trigger_type,
               CASE WHEN n=0 THEN jsonb_build_object('working_copy_checkpoint_digest',$1::text)
                 ELSE jsonb_build_object('continued_from_worker_run_id',(n-1)::text,'resident_runtime_instance_id','runtime') END AS start_snapshot,
               'session' AS worker_session_id,'task' AS task_id,'completed' AS status,
               'deepseek-codex-first-report-v1' AS agent_profile_id,'1' AS agent_profile_revision,'digest' AS agent_profile_digest
        FROM generate_series(0,65) AS n)
        SELECT COALESCE(` + recoveryCheckpointSQL + `,'') FROM worker_runs failed_run
        CROSS JOIN (SELECT 'runtime' AS runtime_instance_id) failed_runtime
        WHERE worker_run_id=$2`
	for id, want := range map[string]string{"0": digest, "64": digest, "65": ""} {
		var got string
		if err := pool.QueryRow(ctx, query, digest, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("depth %s got %q, want %q", id, got, want)
		}
	}
}
