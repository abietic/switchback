package docker

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/abietic/switchback/internal/platform/config"
	"github.com/abietic/switchback/internal/workerruntime/application"
)

func nativeVolume(tenantID, actorID string) (string, string, error) {
	// Account manager encodes the three server-selected ASCII identities with Python's JSON separators.
	values := []string{"codex", tenantID, actorID}
	encoded := make([]string, 0, len(values))
	for _, v := range values {
		if err := validateIdentity("account identity", v); err != nil {
			return "", "", err
		}
		b, _ := json.Marshal(v)
		encoded = append(encoded, string(b))
	}
	scope := fmt.Sprintf("%x", sha256.Sum256([]byte("["+strings.Join(encoded, ", ")+"]")))
	return "switchback-codex-account-" + scope, scope, nil
}

func nativeName(runtime string, generation uint64) string {
	return "switchback-native-holder-" + runtime + "-g" + strconv.FormatUint(generation, 10)
}

func (p *Provisioner) ensureNativeHolder(ctx context.Context, r application.RuntimeProvisionRequest, workerID string) error {
	if r.AgentProfile.ID != config.CodexSubscriptionV1 {
		return nil
	}
	if !p.options.SubscriptionEnabled {
		return fmt.Errorf("subscription profile disabled")
	}
	volume, scope, err := nativeVolume(r.SubscriptionTenant, r.SubscriptionActor)
	if err != nil {
		return err
	}
	inspected, err := p.engine.VolumeInspect(ctx, volume, client.VolumeInspectOptions{})
	if err != nil || inspected.Volume.Name != volume || inspected.Volume.Driver != "local" || len(inspected.Volume.Options) != 0 || inspected.Volume.Labels["com.switchback.codex-account"] != scope {
		return fmt.Errorf("personal Codex account volume unavailable")
	}
	name := nativeName(r.RuntimeInstanceID, r.Generation)
	labels := runtimeLabels(r)
	labels[labelManaged] = "native-account-holder"
	pids := int64(128)
	opts := client.ContainerCreateOptions{Name: name, Image: p.options.Image, Config: &container.Config{
		User: "0:0", WorkingDir: "/", Labels: labels, Entrypoint: []string{"/usr/bin/tini", "--", "python3", "-B", "/opt/switchback/native/holder.py"},
		Cmd: []string{r.SubscriptionTenant, r.SubscriptionActor, r.WorkerSessionID},
	}, HostConfig: &container.HostConfig{
		NetworkMode: container.NetworkMode("container:" + workerID), ReadonlyRootfs: true, CapDrop: []string{"ALL"}, CapAdd: []string{"CAP_KILL", "CAP_SETGID", "CAP_SETUID"},
		SecurityOpt: []string{"no-new-privileges"}, LogConfig: container.LogConfig{Type: "none"}, Tmpfs: map[string]string{"/tmp": "rw,nosuid,mode=1777,size=64m"},
		Resources: container.Resources{Memory: config.NativeHolderMemoryBytes, NanoCPUs: config.NativeHolderNanoCPUs, PidsLimit: &pids},
		Mounts: []mount.Mount{{Type: mount.TypeVolume, Source: volume, Target: "/home/switchback-agent", VolumeOptions: &mount.VolumeOptions{NoCopy: true}},
			{Type: mount.TypeVolume, Source: secretVolumeName(r), Target: "/run/switchback-secrets", VolumeOptions: &mount.VolumeOptions{NoCopy: true}}},
	}}
	existing, err := p.engine.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
	var id string
	if err == nil {
		c := existing.Container
		if !nativeHolderMatches(c, opts) {
			return fmt.Errorf("native holder identity conflict")
		}
		if c.State.Running {
			return nil
		}
		id = c.ID
	} else if cerrdefs.IsNotFound(err) {
		created, err := p.engine.ContainerCreate(ctx, opts)
		if err != nil {
			return dockerError("create native holder", err)
		}
		id = created.ID
	} else {
		return dockerError("inspect native holder", err)
	}
	_, err = p.engine.ContainerStart(ctx, id, client.ContainerStartOptions{})
	if err != nil {
		return dockerError("start native holder", err)
	}
	return nil
}

func nativeHolderMatches(c container.InspectResponse, want client.ContainerCreateOptions) bool {
	host := c.HostConfig
	if c.ID == "" || c.State == nil || c.Config == nil || host == nil {
		return false
	}
	return c.Config.Image == want.Image && c.Config.User == want.Config.User &&
		slices.Equal(c.Config.Cmd, want.Config.Cmd) && slices.Equal(c.Config.Entrypoint, want.Config.Entrypoint) &&
		matchesOwnedLabels(c.Config.Labels, want.Config.Labels) &&
		host.NetworkMode == want.HostConfig.NetworkMode && host.PidMode == "" &&
		(host.IpcMode == "" || host.IpcMode == "private") && !host.Privileged && host.ReadonlyRootfs &&
		!host.PublishAllPorts && len(host.PortBindings) == 0 && len(host.Binds) == 0 && len(host.VolumesFrom) == 0 &&
		len(host.Devices) == 0 && len(host.DeviceRequests) == 0 && host.LogConfig.Type == "none" &&
		slices.Equal(host.CapAdd, want.HostConfig.CapAdd) && slices.Equal(host.CapDrop, want.HostConfig.CapDrop) &&
		slices.Equal(host.SecurityOpt, want.HostConfig.SecurityOpt) && reflect.DeepEqual(host.Mounts, want.HostConfig.Mounts) &&
		reflect.DeepEqual(host.Tmpfs, want.HostConfig.Tmpfs) && host.Memory == want.HostConfig.Memory &&
		host.NanoCPUs == want.HostConfig.NanoCPUs && host.PidsLimit != nil && *host.PidsLimit == *want.HostConfig.PidsLimit
}

func (p *Provisioner) removeNativeHolder(ctx context.Context, r application.RuntimeCleanupRequest) error {
	c, err := p.engine.ContainerInspect(ctx, nativeName(r.RuntimeInstanceID, r.Generation), client.ContainerInspectOptions{})
	if cerrdefs.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	labels := c.Container.Config
	if labels == nil || labels.Labels[labelManaged] != "native-account-holder" || labels.Labels[labelRuntimeInstanceID] != r.RuntimeInstanceID || labels.Labels[labelRuntimeGeneration] != strconv.FormatUint(r.Generation, 10) || (r.ExpectedContainerID != "" && (c.Container.HostConfig == nil || string(c.Container.HostConfig.NetworkMode) != "container:"+r.ExpectedContainerID)) {
		return fmt.Errorf("native holder cleanup identity mismatch")
	}
	_, err = p.engine.ContainerRemove(ctx, c.Container.ID, client.ContainerRemoveOptions{Force: true})
	if err != nil && !cerrdefs.IsNotFound(err) {
		return errors.New("native holder cleanup failed")
	}
	return nil
}
