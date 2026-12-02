package docker

import (
	"context"
	"fmt"
	"github.com/abietic/switchback/internal/workerruntime/application"
	"github.com/moby/moby/client"
)

// NewCleanupProvisioner provides only the operations used by the local maintenance command.
func NewCleanupProvisioner(engine *client.Client) *Provisioner { return &Provisioner{engine: engine} }

func (p *Provisioner) cleanupEngineID(ctx context.Context) (string, error) {
	e, ok := p.engine.(engineInfoReader)
	if !ok {
		return "", fmt.Errorf("Docker Engine identity unavailable")
	}
	info, err := e.Info(ctx, client.InfoOptions{})
	if err != nil {
		return "", err
	}
	if info.Info.ID == "" {
		return "", fmt.Errorf("Docker Engine returned an empty identity")
	}
	return info.Info.ID, nil
}

// ResolveCloseEngine proves ownership before closing. Legacy deployments without
// a persisted Engine ID must present the actual labelled container on this Engine.
func (p *Provisioner) ResolveCloseEngine(ctx context.Context, pinned string, r application.RuntimeCleanupRequest) (string, error) {
	actual, err := p.cleanupEngineID(ctx)
	if err != nil {
		return "", err
	}
	if pinned != "" && actual != pinned {
		return "", fmt.Errorf("wrong Docker Engine for WorkerSession")
	}
	_, exists, err := p.inspectCleanupContainer(ctx, r)
	if err != nil {
		return "", err
	}
	if pinned == "" && (!exists || r.ExpectedContainerID == "") {
		return "", fmt.Errorf("cannot establish ownership of missing or unidentified runtime on an unpinned Engine")
	}
	return actual, nil
}
