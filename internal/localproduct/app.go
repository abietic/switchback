package localproduct

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	artifactlocal "github.com/abietic/switchback/internal/artifacttrace/adapter/localfile"
	artifactpostgres "github.com/abietic/switchback/internal/artifacttrace/adapter/postgres"
	artifactapp "github.com/abietic/switchback/internal/artifacttrace/application"
	artifacthttp "github.com/abietic/switchback/internal/artifacttrace/http"
	projectionpostgres "github.com/abietic/switchback/internal/eventingprojection/adapter/postgres"
	projectionapp "github.com/abietic/switchback/internal/eventingprojection/application"
	frontierhttp "github.com/abietic/switchback/internal/frontier/http"
	frontiersse "github.com/abietic/switchback/internal/frontier/sse"
	gatewaypostgres "github.com/abietic/switchback/internal/gateway/adapter/postgres"
	gatewayhttp "github.com/abietic/switchback/internal/gateway/http"
	"github.com/abietic/switchback/internal/platform/config"
	platformpostgres "github.com/abietic/switchback/internal/platform/postgres"
	"github.com/abietic/switchback/internal/taskorchestration/adapter/arguspatch"
	taskpostgres "github.com/abietic/switchback/internal/taskorchestration/adapter/postgres"
	taskapp "github.com/abietic/switchback/internal/taskorchestration/application"
)

type App struct {
	configuration    Config
	pool             *pgxpool.Pool
	ownsPool         bool
	handler          http.Handler
	outbox           platformpostgres.OutboxDispatcher
	runtime          *runtimeRunner
	assistant        *assistantRunner
	argusReview      *argusReviewRunner
	patchReview      *patchReviewRunner
	observability    observabilityBackgroundRunner
	telemetry        *telemetryRunner
	fragmentHistory  artifactapp.FragmentHistory
	fragmentCoverage artifactapp.FragmentCoverageReader
}

func New(ctx context.Context, configuration Config) (*App, error) {
	if err := configuration.Validate(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(configuration.DataRoot, 0o700); err != nil {
		return nil, fmt.Errorf("prepare Switchback data root: %w", err)
	}
	pool, err := pgxpool.New(ctx, configuration.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("open PostgreSQL: %w", err)
	}
	fail := func(err error) (*App, error) {
		pool.Close()
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		return fail(fmt.Errorf("ping PostgreSQL: %w", err))
	}
	app, err := newWithPool(ctx, configuration, pool)
	if err != nil {
		return fail(err)
	}
	app.ownsPool = true
	return app, nil
}

func newWithPool(ctx context.Context, configuration Config, pool *pgxpool.Pool) (*App, error) {
	if pool == nil {
		return nil, fmt.Errorf("PostgreSQL pool is required")
	}
	if err := requireSchema(ctx, pool, configuration.Assistant.Enabled); err != nil {
		return nil, err
	}
	if configuration.ExecutionEnabled {
		if err := requireWorkerProjectionAccess(ctx, pool); err != nil {
			return nil, err
		}
	}
	if configuration.FirstReportEngineID != "" {
		var slotsReady bool
		if err := pool.QueryRow(ctx, `SELECT to_regclass('first_report_engine_slot') IS NOT NULL`).Scan(&slotsReady); err != nil {
			return nil, fmt.Errorf("inspect Engine capacity schema: %w", err)
		}
		if !slotsReady {
			return nil, fmt.Errorf("Engine capacity needs migration 000031 before Backend startup")
		}
	}
	objects, err := artifactlocal.NewObjectStore(configuration.DataRoot)
	if err != nil {
		return nil, err
	}
	ids := randomIDs{}
	now := time.Now
	profiles := config.ProductionProfileRegistry()
	iterationCatalog, catalogErr := newReviewProjectsCatalog(configuration.ReviewProjectsCatalog, configuration.ProjectID, configuration.WorkspaceID, configuration.WorkspaceRevisionID, configuration.repositoryDigest, configuration.WorkspaceSourceRoot)
	if catalogErr != nil {
		return nil, catalogErr
	}
	var iterationVerifier gatewayhttp.ProjectIterationVerifier
	if iterationCatalog != nil {
		iterationVerifier = iterationCatalog.VerifyIteration
	}
	commands, err := gatewaypostgres.NewCommandService(gatewaypostgres.CommandServiceOptions{
		Pool: pool, IDs: ids, Now: now, ProjectID: configuration.ProjectID, Profiles: profiles,
		NetworkProfile: configuration.NetworkProfile, Assistant: configuration.Assistant,
		CodexSubscriptionEnabled: configuration.CodexSubscriptionEnabled,
		FirstReportMode:          configuration.RelayTokenFile != "", YHCAgentProfileEnabled: configuration.YHCAgentProfileEnabled,
		YHCCodingEnabled:         configuration.YHCCodingEnabled,
		CurrentSourceDigest:      configuration.checkedSourceDigest,
		ProjectIterationVerifier: iterationVerifier,
		YHCReportRecoveryOnly:    configuration.RelayTokenFile != "" && configuration.RuntimeRecoveryEnabled,
		Workspace: taskapp.WorkspaceRevisionEvidence{
			TenantID: configuration.Profile.TenantID, WorkspaceID: configuration.WorkspaceID,
			WorkspaceRevisionID: configuration.WorkspaceRevisionID, ResolutionID: "resolution-local",
			ResolutionRevision: 1, MembershipRevision: 1, Readable: true,
			SourceDigest: configuration.repositoryDigest,
		},
	})
	if err != nil {
		return nil, err
	}
	projectionStore := projectionpostgres.NewStore(pool)
	views, err := projectionapp.NewViewContinuityReader(
		projectionStore,
		projectionapp.ViewContinuityReaderOptions{Now: now, ReplayLimit: 128},
	)
	if err != nil {
		return nil, fmt.Errorf("compose Frontier View reader: %w", err)
	}
	transientDisplay, err := projectionapp.NewTransientBroker(projectionapp.TransientPolicy{
		MaxItems: 256, MaxBytes: 1 << 20,
	})
	if err != nil {
		return nil, err
	}
	materializer := projectionpostgres.Materializer{
		Pool: pool, Projector: projectionapp.Projector{Store: projectionStore}, Objects: objects,
		Views: views, ScopedUsers: configuration.SubscriptionUsers != nil, UserID: configuration.Profile.ActorUserID, Now: now,
	}
	app := &App{configuration: configuration, pool: pool, telemetry: newTelemetryRunner(configuration)}
	if configuration.ArgusPatchReviewConfig != "" {
		if configuration.ReviewProjectsCatalog != "" {
			return nil, fmt.Errorf("automatic patch review is disabled with project snapshots; use manual Accept")
		}
		if _, err := pool.Exec(ctx, "SELECT receipt FROM argus_patch_review_jobs LIMIT 0"); err != nil {
			return nil, fmt.Errorf("automatic patch review requires migration 000032: %w", err)
		}
		app.patchReview, err = newPatchReviewRunner(configuration, pool, objects)
		if err != nil {
			return nil, fmt.Errorf("compose Argus patch review: %w", err)
		}
	}
	closeOptions := app.sessionCloseOptions()
	handlers := make(map[string]http.Handler)
	for _, actor := range configuration.actorIDs() {
		userViews := materializer
		userViews.UserID = actor
		if err := userViews.Bootstrap(ctx, configuration.Profile.TenantID); err != nil {
			return nil, err
		}
		handler, err := app.actorHTTP(configuration, projectionStore, pool, commands, objects, views, transientDisplay, actor, closeOptions)
		if err != nil {
			return nil, err
		}
		handlers[actor] = handler
	}
	if configuration.SubscriptionUsers != nil {
		app.handler = configuration.SubscriptionUsers.Handler(handlers)
	} else {
		app.handler = handlers[configuration.Profile.ActorUserID]
	}
	app.outbox = platformpostgres.OutboxDispatcher{
		Pool:       pool,
		Publisher:  materializer,
		LeaseOwner: "localproduct-outbox", LeaseDuration: 30 * time.Second, BatchSize: 64, Now: now,
	}
	if configuration.Assistant.Enabled {
		app.assistant, err = newAssistantRunner(configuration, pool, profiles, ids, now)
		if err != nil {
			return nil, fmt.Errorf("compose local Assistant: %w", err)
		}
	}
	if configuration.ArgusReviewConfig != "" {
		app.argusReview, err = newArgusReviewRunner(configuration, pool, objects)
		if err != nil {
			return nil, fmt.Errorf("compose Argus report review: %w", err)
		}
	}
	app.observability = activateObservability(ctx, newObservabilityRunner(configuration, pool, objects))
	if configuration.ExecutionEnabled {
		app.runtime, err = newRuntimeRunner(configuration, pool, objects, materializer, transientDisplay)
		if err != nil {
			return nil, fmt.Errorf("compose local Worker Runtime: %w", err)
		}
	}
	app.fragmentHistory = artifactpostgres.NewFragmentHistoryStore(pool, configuration.Profile.TenantID, configuration.Profile.ActorUserID, objects, app.runtime)
	app.fragmentCoverage = artifactpostgres.NewFragmentCoverageStore(pool, configuration.Profile.TenantID, configuration.Profile.ActorUserID)
	return app, nil
}

func (app *App) actorHTTP(configuration Config, projectionStore *projectionpostgres.Store, pool *pgxpool.Pool, commands *gatewaypostgres.CommandService, objects *artifactlocal.ObjectStore, views *projectionapp.ViewContinuityReader, transientDisplay *projectionapp.TransientBroker, actor string, closeOptions gatewayhttp.SessionCloseOptions) (http.Handler, error) {
	delivery := taskpostgres.NewDeliveryStore(pool)
	var patches taskapp.PatchReviewReader
	if configuration.ArgusPatchReviewDir != "" {
		patches = arguspatch.Reader{Directory: configuration.ArgusPatchReviewDir, Targets: delivery}
	} else if runner := app.patchReview; runner != nil {
		patches = arguspatch.Reader{Targets: delivery, Receipts: taskpostgres.PatchReviewSource{
			Store: delivery, Profile: runner.profile, Base: runner.base, Clean: runner.clean,
		}}
	}
	projectCatalog, catalogErr := newReviewProjectsCatalog(configuration.ReviewProjectsCatalog, configuration.ProjectID, configuration.WorkspaceID, configuration.WorkspaceRevisionID, configuration.repositoryDigest, configuration.WorkspaceSourceRoot)
	if catalogErr != nil {
		return nil, catalogErr
	}
	var publicProjectCatalog gatewayhttp.ProjectCatalog
	if projectCatalog != nil {
		publicProjectCatalog = &projectCatalogWithTasks{base: projectCatalog, pool: pool}
	}
	gateway, err := gatewayhttp.NewHandlerWithOptions(gatewayhttp.HandlerOptions{
		Actor:          gatewayhttp.FixedActor{TenantID: configuration.Profile.TenantID, UserID: actor},
		Commands:       commands,
		Assistant:      commands,
		CreateOptions:  commands.TaskCreateOptions,
		ProjectCatalog: publicProjectCatalog,
		SessionClose:   closeOptions,
		DeliveryReview: gatewayhttp.DeliveryReviewOptions{
			Store: delivery, Patches: patches, WorkspaceID: configuration.WorkspaceID,
			TokenSHA256: configuration.ReviewTokenSHA256,
		},
	})
	if err != nil {
		return nil, err
	}
	viewer := projectionapp.Viewer{TenantID: configuration.Profile.TenantID, UserID: actor}
	stream, err := frontiersse.NewHandler(frontiersse.Options{
		Viewer: viewer, Views: views,
		Transient: transientDisplay,
	})
	if err != nil {
		return nil, err
	}
	frontier, err := frontierhttp.NewHandler(frontierhttp.Options{
		Viewer: viewer, Views: views,
		Streams: stream, Timeline: projectionStore,
		Diagnostics: projectionStore, WorkspaceID: configuration.WorkspaceID,
		GrafanaBrowserBaseURL:  configuration.GrafanaBrowserBaseURL,
		LangfuseBrowserBaseURL: configuration.LangfuseBrowserBaseURL,
		LangfuseProjectID:      configuration.LangfuseProjectID,
	})
	if err != nil {
		return nil, err
	}
	artifactContent, err := artifacthttp.NewContentHandler(artifacthttp.FixedViewer{
		TenantID: configuration.Profile.TenantID, UserID: actor,
	}, artifactpostgres.ContentReader{Pool: pool}, objects)
	if err != nil {
		return nil, err
	}
	return productHandler{gateway: gateway, frontier: frontier, artifactContent: artifactContent}, nil
}

func (app *App) Handler() http.Handler { return app.handler }

func (app *App) Close() {
	if app != nil && app.runtime != nil {
		app.runtime.Close()
	}
	if app != nil && app.pool != nil && app.ownsPool {
		app.pool.Close()
	}
}

func (app *App) Run(ctx context.Context) error {
	if app == nil || app.pool == nil {
		return fmt.Errorf("local product is not configured")
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if app.telemetry != nil {
		done := make(chan struct{})
		go func() { defer close(done); app.telemetry.Run(runCtx) }()
		defer func() { cancel(); <-done }()
	}
	if app.observability != nil {
		done := make(chan struct{})
		go func() { defer close(done); app.observability.Run(runCtx) }()
		defer func() { cancel(); <-done }()
	}
	if app.patchReview != nil {
		done := make(chan struct{})
		go func() { defer close(done); runReviewLoop(runCtx, app.patchReview.runOnce) }()
		defer func() { cancel(); <-done }()
	}
	if app.argusReview != nil {
		done := make(chan struct{})
		go func() { defer close(done); app.argusReview.Run(runCtx) }()
		defer func() { cancel(); <-done }()
	}
	errors := make(chan error, 3)
	go func() { errors <- app.runOutbox(runCtx) }()
	if app.runtime != nil {
		go func() { errors <- app.runtime.Run(runCtx) }()
	}
	if app.assistant != nil {
		go func() { errors <- app.assistant.Run(runCtx) }()
	}
	select {
	case <-ctx.Done():
		return nil
	case err := <-errors:
		return err
	}
}

func (app *App) runOutbox(ctx context.Context) error {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if _, err := app.outbox.RunOnce(ctx); err != nil && !errors.Is(err, context.Canceled) {
				slog.Error("dispatch Outbox to Frontier projection", "error", err)
			}
		}
	}
}

// The first Display checkpoint also prunes both replay windows, even when
// empty. A denied DELETE would otherwise disable capture for the entire turn.
// Task projection also resolves assistant bindings for direct Task commands.
func requireWorkerProjectionAccess(ctx context.Context, pool *pgxpool.Pool) error {
	var missing string
	err := pool.QueryRow(ctx, `
SELECT coalesce(string_agg(permission, ', ' ORDER BY permission), '')
FROM (VALUES
 ('DELETE projection_deltas', has_table_privilege(to_regclass('projection_deltas'), 'DELETE')),
 ('DELETE projection_command_receipts', has_table_privilege(to_regclass('projection_command_receipts'), 'DELETE')),
 ('SELECT assistant_creation_intent_bindings.intent_id', has_column_privilege(to_regclass('assistant_creation_intent_bindings'), 'intent_id', 'SELECT')),
 ('SELECT assistant_creation_intent_bindings.conversation_id', has_column_privilege(to_regclass('assistant_creation_intent_bindings'), 'conversation_id', 'SELECT'))
) required(permission, allowed)
WHERE allowed IS NOT TRUE`).Scan(&missing)
	if err != nil {
		return fmt.Errorf("inspect Worker projection access: %w", err)
	}
	if missing != "" {
		return fmt.Errorf("Worker projection access missing: %s", missing)
	}
	return nil
}

func requireSchema(ctx context.Context, pool *pgxpool.Pool, assistantEnabled bool) error {
	var ready bool
	if err := pool.QueryRow(ctx, `
SELECT to_regclass('tasks') IS NOT NULL
   AND to_regclass('view_projections') IS NOT NULL
	   AND to_regclass('artifact_refs') IS NOT NULL
   AND to_regclass('delivery_reviews') IS NOT NULL
   AND to_regclass('argus_report_review_jobs') IS NOT NULL
	   AND to_regclass('worker_user_commands') IS NOT NULL
	   AND to_regclass('worker_approval_requests') IS NOT NULL
	   AND to_regclass('display_checkpoints') IS NOT NULL
	   AND to_regclass('worker_timeline_turns') IS NOT NULL
	   AND to_regclass('runtime_control_channels') IS NOT NULL
	   AND to_regclass('runtime_control_messages') IS NOT NULL
	   AND to_regclass('worker_turn_settlements') IS NOT NULL`).Scan(&ready); err != nil {
		return fmt.Errorf("inspect PostgreSQL schema: %w", err)
	}
	if !ready {
		return fmt.Errorf("PostgreSQL schema is incomplete; apply Switchback migrations before startup")
	}
	if !assistantEnabled {
		return nil
	}
	if err := pool.QueryRow(ctx, `
SELECT to_regclass('assistant_conversations') IS NOT NULL
   AND to_regclass('assistant_runs') IS NOT NULL
   AND to_regclass('assistant_context_packs') IS NOT NULL
   AND to_regclass('assistant_task_drafts') IS NOT NULL
   AND to_regclass('assistant_readiness_assessments') IS NOT NULL`).Scan(&ready); err != nil {
		return fmt.Errorf("inspect Assistant PostgreSQL schema: %w", err)
	}
	if !ready {
		return fmt.Errorf("Assistant PostgreSQL schema is incomplete; apply Switchback migrations before startup")
	}
	return nil
}

type productHandler struct {
	gateway         http.Handler
	frontier        http.Handler
	artifactContent http.Handler
}

func (handler productHandler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	if strings.HasPrefix(request.URL.Path, "/api/v1/artifacts/") && strings.HasSuffix(request.URL.Path, "/content") {
		handler.artifactContent.ServeHTTP(response, request)
		return
	}
	if request.URL.Path != "/api/v1/views" && len(request.URL.Path) >= len("/api/v1/views/") &&
		request.URL.Path[:len("/api/v1/views/")] == "/api/v1/views/" {
		handler.frontier.ServeHTTP(response, request)
		return
	}
	handler.gateway.ServeHTTP(response, request)
}
