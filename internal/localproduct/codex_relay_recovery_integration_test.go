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
  'completed' AS status,'deepseek-codex-first-report-v1' AS agent_profile_id;
CREATE TEMP TABLE worker_turn_settlements AS SELECT 'run' AS worker_run_id, 'turn' AS agent_turn_id,
  'session' AS worker_session_id, 'tenant' AS tenant_id, 'agent' AS agent_session_id,
  'runtime' AS runtime_instance_id, 1::bigint AS runtime_generation,'completed' AS phase;
CREATE TEMP TABLE agent_turns AS SELECT 'turn' AS agent_turn_id,'run' AS worker_run_id,
  'session' AS worker_session_id,'agent' AS agent_session_id,'completed' AS status;`)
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
