package localproduct

import (
	"context"

	gatewayhttp "github.com/abietic/switchback/internal/gateway/http"
	dockeradapter "github.com/abietic/switchback/internal/workerruntime/adapter/docker"
	workerpostgres "github.com/abietic/switchback/internal/workerruntime/adapter/postgres"
	workerapp "github.com/abietic/switchback/internal/workerruntime/application"
)

func (app *App) sessionCloseOptions() gatewayhttp.SessionCloseOptions {
	store := workerpostgres.NewRuntimeCleanupStore(app.pool)
	return gatewayhttp.SessionCloseOptions{
		WorkspaceID: app.configuration.WorkspaceID,
		ReadTarget:  store.ReadCloseTarget,
		Close: func(ctx context.Context, cmd workerapp.CloseSessionCommand) (workerapp.CloseSessionResult, error) {
			service := workerapp.CloseSessionService{Store: store}
			if app.runtime != nil {
				service.Engine = app.runtime.provisioner
			} else {
				// A Core with execution disabled may still own an earlier Runtime.
				engine, err := dockeradapter.NewClient()
				if err != nil {
					return workerapp.CloseSessionResult{}, err
				}
				defer engine.Close()
				service.Engine = dockeradapter.NewCleanupProvisioner(engine)
			}
			return service.Close(ctx, cmd)
		},
	}
}
