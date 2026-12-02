package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/abietic/switchback/internal/platform/config"
	docker "github.com/abietic/switchback/internal/workerruntime/adapter/docker"
	worker "github.com/abietic/switchback/internal/workerruntime/adapter/postgres"
	app "github.com/abietic/switchback/internal/workerruntime/application"
	"github.com/jackc/pgx/v5/pgxpool"
)

func closeWorkerSession(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("close-worker-session", flag.ContinueOnError)
	var command app.CloseSessionCommand
	flags.StringVar(&command.SessionID, "session", "", "exact WorkerSession ID")
	flags.Uint64Var(&command.ExpectedRevision, "expected-revision", 0, "current WorkerSession revision")
	flags.StringVar(&command.IdempotencyKey, "idempotency-key", "", "stable key for this close and all retries")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || command.SessionID == "" || command.ExpectedRevision == 0 || command.IdempotencyKey == "" {
		return fmt.Errorf("supply --session, --expected-revision and --idempotency-key")
	}
	profile, err := config.LoadSingleUserLocalProfile(os.LookupEnv)
	if err != nil {
		return err
	}
	command.TenantID, command.ActorID = profile.TenantID, profile.ActorUserID
	command.WorkspaceID = os.Getenv("SWITCHBACK_WORKSPACE_ID")
	if command.WorkspaceID == "" {
		command.WorkspaceID = "workspace-local"
	}
	dsn := os.Getenv("SWITCHBACK_DATABASE_URL")
	if dsn == "" {
		return fmt.Errorf("SWITCHBACK_DATABASE_URL is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("invalid Switchback database configuration")
	}
	defer pool.Close()
	engine, err := docker.NewClient()
	if err != nil {
		return err
	}
	defer engine.Close()
	result, err := (app.CloseSessionService{Store: worker.NewRuntimeCleanupStore(pool), Engine: docker.NewCleanupProvisioner(engine)}).Close(ctx, command)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(result)
}
