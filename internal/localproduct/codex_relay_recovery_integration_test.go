//go:build integration

package localproduct

import (
	"context"
	"testing"

	"github.com/abietic/switchback/internal/testsupport/postgrestest"
)

func TestCodexRelayRecoveryRechecksCurrentDelivery(t *testing.T) {
	ctx := context.Background()
	tx, err := postgrestest.Open(t).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)

	// Shadow the six relations in this transaction so each otherwise valid
	// witness can be invalidated independently, including impossible FK pairs.
	_, err = tx.Exec(ctx, `
CREATE TEMP TABLE worker_sessions AS SELECT 'session' AS worker_session_id, 'tenant' AS tenant_id,
  'actor' AS user_id,'task' AS bound_task_id, NULL::text AS active_worker_run_id;
CREATE TEMP TABLE runtime_instances AS SELECT 'session' AS worker_session_id, 'runtime' AS runtime_instance_id,
  1::bigint AS generation, 'run' AS worker_run_id;
CREATE TEMP TABLE tasks AS SELECT 'task' AS task_id,'session' AS worker_session_id,'tenant' AS tenant_id,
  'actor' AS initiator_user_id,'run' AS current_worker_run_id,'delivered' AS status,'manual' AS acceptance_mode;
CREATE TEMP TABLE worker_runs AS SELECT 'task' AS task_id,'session' AS worker_session_id,'run' AS worker_run_id,
  'completed' AS status,'deepseek-codex-first-report-v1' AS agent_profile_id,
  '{"working_copy_checkpoint_digest":"sha256:root"}'::jsonb AS start_snapshot;
CREATE TEMP TABLE worker_turn_settlements AS SELECT 'run' AS worker_run_id, 'turn' AS agent_turn_id,
  'session' AS worker_session_id, 'tenant' AS tenant_id, 'agent' AS agent_session_id,
  'runtime' AS runtime_instance_id, 1::bigint AS runtime_generation,'completed' AS phase;
CREATE TEMP TABLE agent_turns AS SELECT 'turn' AS agent_turn_id,'run' AS worker_run_id,
  'session' AS worker_session_id,'agent' AS agent_session_id,'completed' AS status,'prompt' AS mode,now() AS deadline_at,now() AS terminal_at;`)
	if err != nil {
		t.Fatal(err)
	}

	const discovery = `SELECT EXISTS (
        SELECT 1 FROM worker_sessions session JOIN runtime_instances runtime USING (worker_session_id)
        WHERE session.tenant_id=$1 AND session.user_id=ANY($2::text[])` + recoveryCandidateScopeSQL + `)`
	for _, tc := range []struct{ name, change string }{
		{"current", ""},
		{"other initiator", "UPDATE tasks SET initiator_user_id='other'"},
		{"new run", "UPDATE tasks SET current_worker_run_id='new'"},
		{"accepted", "UPDATE tasks SET status='completed'"},
		{"automatic", "UPDATE tasks SET acceptance_mode='auto'"},
		{"unbound", "UPDATE worker_sessions SET bound_task_id=NULL"},
		{"active", "UPDATE worker_sessions SET active_worker_run_id='active'"},
		{"unsettled", "UPDATE worker_turn_settlements SET phase='pending'"},
		{"other tenant", "UPDATE worker_turn_settlements SET tenant_id='other'"},
		{"other runtime", "UPDATE worker_turn_settlements SET runtime_instance_id='other'"},
		{"other generation", "UPDATE worker_turn_settlements SET runtime_generation=2"},
		{"other agent", "UPDATE agent_turns SET agent_session_id='other'"},
		{"failed turn", "UPDATE agent_turns SET status='failed'"},
		{"failed run", "UPDATE worker_runs SET status='failed'"},
		{"other profile", "UPDATE worker_runs SET agent_profile_id='other'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sp, err := tx.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer sp.Rollback(ctx)
			if tc.change != "" {
				if _, err := sp.Exec(ctx, tc.change); err != nil {
					t.Fatal(err)
				}
			}
			for scope, want := range map[string]bool{"": true, "other": false, "session": tc.change == ""} {
				var found bool
				if err := sp.QueryRow(ctx, discovery, "tenant", []string{"actor"}, scope).Scan(&found); err != nil {
					t.Fatal(err)
				}
				if found != want {
					t.Fatalf("scope %q found %v, want %v", scope, found, want)
				}
			}
			for agent, want := range map[string]bool{"other": false, "agent": tc.change == ""} {
				var ok bool
				if err := sp.QueryRow(ctx, checkCodexRecoverySQL, "tenant", "session", "actor", "runtime", 1, "run", agent).Scan(&ok); err != nil {
					t.Fatal(err)
				}
				if ok != want {
					t.Fatalf("agent %q authorized %v, want %v", agent, ok, want)
				}
			}
		})
	}
}

func TestCodexRelayRecoveryScopesConsumedTurn(t *testing.T) {
	ctx := context.Background()
	tx, err := postgrestest.Open(t).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `
CREATE TEMP TABLE worker_sessions AS SELECT 'session' AS worker_session_id,'tenant' AS tenant_id,
'actor' AS user_id,'task' AS bound_task_id,'run' AS active_worker_run_id,
'recovering' AS status,'runtime' AS active_runtime_instance_id;
CREATE TEMP TABLE runtime_recovery_incidents AS SELECT 'incident' AS incident_id,'tenant' AS tenant_id,
'session' AS worker_session_id,'run' AS worker_run_id,'turn' AS agent_turn_id,
'runtime' AS failed_runtime_instance_id,1::bigint AS failed_generation,1::bigint AS failed_channel_epoch,
'fencing' AS phase,2::bigint AS revision,NULL::text AS replacement_runtime_instance_id;
CREATE TEMP TABLE runtime_instances AS SELECT 'session' AS worker_session_id,'runtime' AS runtime_instance_id,
1::bigint AS generation,'run' AS worker_run_id,1::bigint AS control_channel_epoch;
CREATE TEMP TABLE tasks AS SELECT 'task' AS task_id,'session' AS worker_session_id,'tenant' AS tenant_id,
'actor' AS initiator_user_id,'run' AS current_worker_run_id,'running' AS status,'manual' AS acceptance_mode;
CREATE TEMP TABLE worker_runs AS SELECT 'task' AS task_id,'session' AS worker_session_id,'run' AS worker_run_id,
'running' AS status,'deepseek-codex-first-report-v1' AS agent_profile_id,
  '{"working_copy_checkpoint_digest":"sha256:root"}'::jsonb AS start_snapshot;
CREATE TEMP TABLE worker_turn_settlements (worker_run_id text,agent_turn_id text,worker_session_id text,
tenant_id text,agent_session_id text,runtime_instance_id text,runtime_generation bigint,phase text);
CREATE TEMP TABLE agent_turns AS SELECT 'turn' AS agent_turn_id,'run' AS worker_run_id,
'session' AS worker_session_id,'agent' AS agent_session_id,'consumed' AS status,'prompt' AS mode,
now()+interval '24 hours' AS deadline_at,NULL::timestamptz AS terminal_at,NULL::text AS terminal_reason;`)
	if err != nil {
		t.Fatal(err)
	}
	const discover = `SELECT EXISTS (SELECT 1 FROM worker_sessions session JOIN runtime_instances runtime USING(worker_session_id)
 WHERE session.tenant_id=$1 AND session.user_id=ANY($2::text[])` + recoveryCandidateScopeSQL + `)`
	for _, tc := range []struct{ name, sql string }{
		{"current", ""},
		{"other owner", "UPDATE tasks SET initiator_user_id='other'"},
		{"different task", "UPDATE worker_sessions SET bound_task_id='other'"},
		{"stale run", "UPDATE tasks SET current_worker_run_id='other'"},
		{"released", "UPDATE worker_sessions SET active_worker_run_id=NULL"},
		{"other runtime owner", "UPDATE runtime_instances SET worker_run_id='other'"},
		{"missing checkpoint", "UPDATE worker_runs SET start_snapshot='{}'"},
		{"not consumed", "UPDATE agent_turns SET status='delivered'"},
		{"no agent", "UPDATE agent_turns SET agent_session_id=''"},
		{"unbound turn", "UPDATE agent_turns SET worker_session_id='other'"},
		{"other mode", "UPDATE agent_turns SET mode='interrupt'"},
		{"deadline", "UPDATE agent_turns SET deadline_at=now()-interval '1 second'"},
		{"completed", "UPDATE tasks SET status='completed'"},
		{"other profile", "UPDATE worker_runs SET agent_profile_id='other'"},
		{"auto", "UPDATE tasks SET acceptance_mode='auto'"},
		{"settling", "INSERT INTO worker_turn_settlements(agent_turn_id,phase) VALUES ('turn','pending')"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sp, err := tx.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer sp.Rollback(ctx)
			if tc.sql != "" {
				if _, err = sp.Exec(ctx, tc.sql); err != nil {
					t.Fatal(err)
				}
			}
			var ok bool
			if err := sp.QueryRow(ctx, discover, "tenant", []string{"actor"}, "session").Scan(&ok); err != nil {
				t.Fatal(err)
			}
			if ok != (tc.sql == "") {
				t.Fatalf("active recovery eligibility = %t", ok)
			}
			for _, pair := range [][2]string{{"turn", "agent"}, {"turn", "other"}, {"other", "agent"}} {
				if err := sp.QueryRow(ctx, checkInterruptedCodexSQL, "tenant", "session", "actor", "runtime", 1, "run", pair[1], pair[0], "incident", "fencing", 2).Scan(&ok); err != nil {
					t.Fatal(err)
				}
				if ok != (tc.sql == "" && pair == [2]string{"turn", "agent"}) {
					t.Fatalf("effect authorized %v: %v", pair, ok)
				}
			}
		})
	}

	for _, tc := range []struct {
		sql  string
		want bool
	}{
		{"UPDATE runtime_recovery_incidents SET failed_channel_epoch=2", false},
		{"UPDATE runtime_recovery_incidents SET revision=3", false},
		{"UPDATE runtime_recovery_incidents SET phase='exhausted'", false},
		{"UPDATE runtime_recovery_incidents SET agent_turn_id='other'", false},
		{"UPDATE runtime_recovery_incidents SET replacement_runtime_instance_id='replacement'", false},
		{"UPDATE runtime_recovery_incidents SET replacement_runtime_instance_id='replacement'; UPDATE worker_sessions SET active_runtime_instance_id='replacement'", true},
	} {
		sp, err := tx.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = sp.Exec(ctx, tc.sql); err != nil {
			t.Fatal(err)
		}
		var ok bool
		if err = sp.QueryRow(ctx, checkInterruptedCodexSQL, "tenant", "session", "actor", "runtime", 1, "run", "agent", "turn", "incident", "fencing", 2).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		if ok != tc.want {
			t.Fatalf("%s got %t", tc.sql, ok)
		}
		if err = sp.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}

	if _, err = tx.Exec(ctx, `UPDATE worker_sessions SET status='waiting_user';
UPDATE tasks SET status='waiting_user';
UPDATE worker_runs SET status='waiting_user';
UPDATE agent_turns SET status='failed',terminal_at=now(),terminal_reason='runtime_recovery_failed';
UPDATE runtime_recovery_incidents SET phase='exhausted',revision=5`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query, turn string
		want        bool
	}{
		{checkInterruptedCodexSQL, "turn", false},
		{checkExhaustedCodexSQL, "turn", true},
		{checkExhaustedCodexSQL, "other", false},
	} {
		var ok bool
		if err := tx.QueryRow(ctx, tc.query, "tenant", "session", "actor", "runtime", 1, "run", "agent", tc.turn, "incident", "exhausted", 5).Scan(&ok); err != nil || ok != tc.want {
			t.Fatalf("exhausted authorization %t, want %t: %v", ok, tc.want, err)
		}
	}
}
