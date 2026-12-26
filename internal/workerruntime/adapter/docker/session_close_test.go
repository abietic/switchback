package docker_test

import (
	"context"
	"errors"
	"testing"

	app "github.com/abietic/switchback/internal/workerruntime/application"
	"github.com/moby/moby/api/types/system"
	"github.com/moby/moby/client"
)

type closeEngine struct{ cleanupEngine }

func (*closeEngine) Info(context.Context, client.InfoOptions) (client.SystemInfoResult, error) {
	return client.SystemInfoResult{Info: system.Info{ID: "engine-1"}}, nil
}

func TestWorkerSessionCloseTargetsOwningEngine(t *testing.T) {
	e := &closeEngine{}
	p := newProvisioner(t, e, &recordingVerifier{})
	ctx := context.Background()
	r := app.RuntimeCleanupRequest{RuntimeInstanceID: "runtime-1", ExpectedContainerID: "container-runtime-1", Generation: 1}
	if _, err := p.ResolveCloseEngine(ctx, "", r); err == nil {
		t.Fatal("absence on unknown engine is not ownership")
	}
	if _, err := p.ResolveCloseEngine(ctx, "engine-2", r); err == nil {
		t.Fatal("accepted wrong pinned engine")
	}
	if id, err := p.ResolveCloseEngine(ctx, "engine-1", r); err != nil || id != "engine-1" {
		t.Fatalf("pinned retired runtime: %q %v", id, err)
	}
	e.containerExists = true
	e.volumeExists = true
	if _, err := p.ResolveCloseEngine(ctx, "", r); err != nil {
		t.Fatal(err)
	}
	r.EngineID = "engine-2"
	if _, err := p.Cleanup(ctx, r); !errors.Is(err, app.ErrRuntimeEngineMismatch) || !e.containerExists || !e.volumeExists {
		t.Fatalf("wrong Engine should reject before touching the container or volume: %v", err)
	}
	r.EngineID = "engine-1"
	obs, err := p.Cleanup(ctx, r)
	if err != nil || !obs.Confirmed || e.containerExists || e.volumeExists {
		t.Fatalf("cleanup failed: %+v %v", obs, err)
	}
}
