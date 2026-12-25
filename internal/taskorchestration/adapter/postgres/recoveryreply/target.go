// Package recoveryreply supplies the same eligibility read for Worker detail
// and Task continuation. Only the latter runs under the Task lifecycle locks.
package recoveryreply

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/abietic/switchback/internal/platform/config"
)

type Target struct {
	TenantID, UserID, TaskID, SessionID, RunID, TurnID string
	RuntimeID                                          string
}

// Eligible ties the failure to the current replacement, not just to a previous
// recovery on this Session. A generic waiting_user or a lost channel is not a
// prompt authorization.
func (t Target) Eligible(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, now time.Time) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `SELECT EXISTS (
 SELECT 1 FROM tasks t
 JOIN worker_sessions s ON s.worker_session_id=t.worker_session_id AND s.bound_task_id=t.task_id
 JOIN worker_runs w ON w.worker_run_id=t.current_worker_run_id AND w.task_id=t.task_id
   AND w.worker_session_id=s.worker_session_id AND s.active_worker_run_id=w.worker_run_id
 JOIN agent_turns a ON a.worker_run_id=w.worker_run_id AND a.worker_session_id=s.worker_session_id
 JOIN runtime_instances r ON r.runtime_instance_id=s.active_runtime_instance_id AND r.generation=s.runtime_generation
   AND r.worker_session_id=s.worker_session_id AND r.worker_run_id=w.worker_run_id
 JOIN runtime_recovery_incidents i ON i.worker_session_id=s.worker_session_id AND i.tenant_id=t.tenant_id
   AND i.worker_run_id=w.worker_run_id AND i.agent_turn_id=a.agent_turn_id
   AND i.replacement_runtime_instance_id=r.runtime_instance_id AND i.replacement_generation=r.generation
   AND i.replacement_channel_epoch=r.control_channel_epoch
 JOIN runtime_control_channels c ON c.runtime_instance_id=r.runtime_instance_id
   AND c.worker_session_id=s.worker_session_id AND c.runtime_generation=r.generation
   AND c.channel_epoch=r.control_channel_epoch
 WHERE t.tenant_id=$1 AND t.initiator_user_id=$2 AND t.task_id=$3 AND t.acceptance_mode='manual'
   AND s.tenant_id=t.tenant_id AND s.user_id=t.initiator_user_id AND s.workspace_id=t.workspace_id
   AND s.worker_session_id=$4 AND w.worker_run_id=$5 AND a.agent_turn_id=$6 AND r.runtime_instance_id=$7
   AND t.status='waiting_user' AND s.status='waiting_user' AND w.status='waiting_user'
   AND s.absolute_expires_at>$8 AND w.agent_profile_id=$9
   AND a.status='failed' AND a.terminal_reason='recovery_continuity_unproven'
   AND a.agent_session_id<>'' AND a.mode IN ('prompt','queue')
   AND t.waiting_reason->>'code'=a.terminal_reason AND i.outcome_reason=a.terminal_reason
   AND i.phase='recovered' AND i.continuity_status='unproven' AND i.fence_status='confirmed'
   AND r.status='active' AND c.status='connected'
   AND NOT EXISTS (SELECT FROM worker_turn_settlements WHERE agent_turn_id=a.agent_turn_id)
 )`, t.TenantID, t.UserID, t.TaskID, t.SessionID, t.RunID, t.TurnID, t.RuntimeID, now, config.DeepSeekFirstReportV1).Scan(&ok)
	return ok, err
}
