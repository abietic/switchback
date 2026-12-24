package localproduct

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abietic/switchback/internal/platform/config"
	workerapp "github.com/abietic/switchback/internal/workerruntime/application"
)

func TestCodexRelayRecoveryRequiresExactSettledSession(t *testing.T) {
	root := t.TempDir()
	c, err := LoadConfig(mapLookup(map[string]string{
		"SWITCHBACK_DATABASE_URL": "postgres://local@localhost/switchback",
		"SWITCHBACK_DATA_ROOT":    root, "SWITCHBACK_ENGINE_DATA_ROOT": root, "SWITCHBACK_WORKSPACE_SOURCE_ROOT": root,
		"SWITCHBACK_M1_WORKER_DELIVERY_ENABLED": "1", "SWITCHBACK_FIRST_REPORT_RELAY_TOKEN_FILE": filepath.Join(root, "token"),
		"SWITCHBACK_FIRST_REPORT_ENGINE_ID": "engine", "SWITCHBACK_WORKER_IMAGE": "switchback-worker:local",
		"SWITCHBACK_WORKER_NETWORK": "worker-control", "SWITCHBACK_BACKEND_GRPC_TARGET": "backend:9090",
		"SWITCHBACK_BACKEND_HTTP_BASE_URL": "http://backend:8080",
	}))
	if err != nil {
		t.Fatal(err)
	}
	c.RuntimeRecoveryEnabled = true
	c.CodexRecoverySession = "worker-session-" + strings.Repeat("c", 32)
	if c.Validate() == nil {
		t.Fatal("unbound repository admitted")
	}
	c.repositoryDigest = strings.Repeat("a", 64)
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*Config){
		func(c *Config) { c.CodexRecoverySession = "*" },
		func(c *Config) { c.CodexRecoverySession = "" },
		func(c *Config) { c.YHCAgentProfileEnabled = true },
		func(c *Config) { c.RuntimeRecoveryEnabled = false },
		func(c *Config) { c.RelayTokenFile = "" },
		func(c *Config) { c.DeepSeekCredentialFile = filepath.Join(root, "direct") },
	} {
		invalid := c
		mutate(&invalid)
		if invalid.Validate() == nil {
			t.Fatal("unsafe configuration accepted")
		}
	}
	env := runtimeEnvironment{configuration: c}
	if env.credentialFile(config.DeepSeekFirstReportV1) != c.RelayTokenFile || env.credentialFile(config.DeepSeekYHCFirstReportV1) != "" || env.credentialFile(config.DeepSeekCodexOpenAIV1) != "" {
		t.Fatal("relay credential escaped its profile")
	}
	effect := localRuntimeRecoveryEffects{runner: &runtimeRunner{configuration: c}}
	initial := workerapp.RuntimeRecoveryState{
		WorkerSessionID: c.CodexRecoverySession, TenantID: c.Profile.TenantID, UserID: c.Profile.ActorUserID,
		AgentSessionID: "session", AgentProfileID: config.DeepSeekFirstReportV1,
		RuntimeWorkerRunID: "current", TaskStatus: "delivered", WorkingCopyCheckpointDigest: "sha256:" + c.repositoryDigest,
	}
	for _, mutate := range []func(*workerapp.RuntimeRecoveryState){
		func(s *workerapp.RuntimeRecoveryState) { s.WorkerSessionID = "other" },
		func(s *workerapp.RuntimeRecoveryState) { s.UserID = "other" },
		func(s *workerapp.RuntimeRecoveryState) { s.TenantID = "other" },
		func(s *workerapp.RuntimeRecoveryState) { s.AgentSessionID = "" },
		func(s *workerapp.RuntimeRecoveryState) { s.RuntimeWorkerRunID = "" },
		func(s *workerapp.RuntimeRecoveryState) { s.TaskStatus = "running" },
		func(s *workerapp.RuntimeRecoveryState) {
			s.WorkingCopyCheckpointDigest = "sha256:" + strings.Repeat("b", 64)
		},
		func(s *workerapp.RuntimeRecoveryState) { s.WorkerRunID = "active" },
		func(s *workerapp.RuntimeRecoveryState) { s.AgentTurnID = "active" },
		func(s *workerapp.RuntimeRecoveryState) { s.AgentProfileID = config.DeepSeekYHCFirstReportV1 },
	} {
		s := initial
		mutate(&s)
		if err := effect.checkRelayOwner(context.Background(), s); err == nil {
			t.Fatal("unauthorized recovery reached Engine")
		}
	}
}

func TestCodexRelayRecoveryNeverDispatchesQueuedWork(t *testing.T) {
	runner := &runtimeRunner{configuration: Config{CodexRecoverySession: "worker-session-" + strings.Repeat("d", 32)}}
	runner.startupReady.Store(true)
	recovered := false
	forbid := func(context.Context) error { t.Fatal("recovery-only backend dispatched new work"); return nil }
	err := runner.runOnceWith(context.Background(), runtimeRunOnceDependencies{
		reconcileSettlement: func(context.Context) (string, bool, error) { return "", false, nil },
		startAdoption:       func(context.Context) (bool, error) { return false, nil },
		detectFailures:      func(context.Context) error { return nil },
		reconcileRecovery: func(context.Context) (workerapp.RuntimeRecoveryState, bool, error) {
			recovered = true
			return workerapp.RuntimeRecoveryState{}, true, nil
		},
		cleanupTerminal: func(context.Context) error { return nil },
		startQueuedTask: forbid, executeTurn: forbid,
	})
	if err != nil || !recovered {
		t.Fatalf("recovery ran=%t error=%v", recovered, err)
	}
}
