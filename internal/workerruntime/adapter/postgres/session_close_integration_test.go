//go:build integration

package postgres_test

import (
	"context"
	app "github.com/abietic/switchback/internal/workerruntime/application"
	"testing"

	"github.com/abietic/switchback/internal/testsupport/postgrestest"
	worker "github.com/abietic/switchback/internal/workerruntime/adapter/postgres"
)

func TestCloseWorkerSessionIsOwnerScopedAndReleasesOneSlot(t *testing.T) {
	pool := postgrestest.Open(t)
	ctx := context.Background()
	_, err := pool.Exec(ctx, `INSERT INTO worker_session_continuity_quotas VALUES ('tenant','owner',10,1,1,'policy',now());
 INSERT INTO worker_sessions (worker_session_id,tenant_id,user_id,workspace_id,workspace_revision_id,working_copy_id,status,quota_reservation_revision,idle_expires_at,absolute_expires_at,created_at,updated_at)
 VALUES ('session','tenant','owner','workspace','revision','copy','interactive',1,now()+interval '2 days',now()+interval '14 days',now(),now())`)
	if err != nil {
		t.Fatal(err)
	}
	closer := app.CloseSessionService{Store: worker.NewRuntimeCleanupStore(pool)}
	cmd := app.CloseSessionCommand{TenantID: "tenant", ActorID: "owner", WorkspaceID: "workspace", SessionID: "session", ExpectedRevision: 1, IdempotencyKey: "close-once"}
	for _, mutate := range []func(*app.CloseSessionCommand){
		func(c *app.CloseSessionCommand) { c.ActorID = "other" }, func(c *app.CloseSessionCommand) { c.TenantID = "other" },
		func(c *app.CloseSessionCommand) { c.WorkspaceID = "other" }, func(c *app.CloseSessionCommand) { c.ExpectedRevision++ },
	} {
		bad := cmd
		mutate(&bad)
		if _, err := closer.Close(ctx, bad); err == nil {
			t.Fatalf("accepted invalid scope or revision: %+v", bad)
		}
	}
	if _, err := pool.Exec(ctx, "UPDATE worker_sessions SET bound_task_id='bound' WHERE worker_session_id='session'"); err != nil {
		t.Fatal(err)
	}
	if _, err := closer.Close(ctx, cmd); err == nil {
		t.Fatal("accepted a bound session")
	}
	if _, err := pool.Exec(ctx, "UPDATE worker_sessions SET bound_task_id=NULL"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO session_dispatch_permits
    (permit_id,worker_session_id,target_kind,target_id,queue_revision,expected_session_revision,runtime_generation,capacity_admission_ref,status,idempotency_key,expires_at,created_at)
    VALUES('p1','session','standalone_run','r1',1,1,1,'admission','active','permit',now()+interval '1 minute',now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := closer.Close(ctx, cmd); err == nil {
		t.Fatal("accepted an active dispatch permit")
	}
	if _, err := pool.Exec(ctx, "UPDATE session_dispatch_permits SET status='revoked' WHERE permit_id='p1'"); err != nil {
		t.Fatal(err)
	}
	errors := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { _, err := closer.Close(ctx, cmd); errors <- err }()
	}
	for i := 0; i < 2; i++ {
		if err := <-errors; err != nil {
			t.Fatal(err)
		}
	}
	var quota, closures, receipts int
	if err := pool.QueryRow(ctx, `SELECT reserved_count,(SELECT count(*) FROM outbox_events WHERE event_type='WorkerSessionClosed.v1'),(SELECT count(*) FROM idempotency_results WHERE operation='close_worker_session') FROM worker_session_continuity_quotas`).Scan(&quota, &closures, &receipts); err != nil {
		t.Fatal(err)
	}
	if quota != 0 || closures != 1 || receipts != 1 {
		t.Fatalf("quota=%d close events=%d receipts=%d", quota, closures, receipts)
	}
	cmd.ExpectedRevision++
	if _, err := closer.Close(ctx, cmd); err == nil {
		t.Fatal("key accepted changed input")
	}
}
