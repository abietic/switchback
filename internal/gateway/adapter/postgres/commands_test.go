package postgres

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	contractsv1 "github.com/abietic/switchback/internal/contracts/v1"
	gatewayhttp "github.com/abietic/switchback/internal/gateway/http"
	"github.com/abietic/switchback/internal/platform/config"
	taskapp "github.com/abietic/switchback/internal/taskorchestration/application"
)

func TestNewCommandServiceRequiresExactCurrentAssistantProfile(t *testing.T) {
	profiles := config.ProductionProfileRegistry()
	current, ok := profiles.Assistant(config.KimiCodeAssistantOpenAIV1)
	if !ok {
		t.Fatal("current Kimi Code Assistant profile missing")
	}

	tests := []struct {
		name string
		ref  config.AssistantModelProfileRef
	}{
		{
			name: "unknown ID",
			ref: config.AssistantModelProfileRef{
				ID:       "unknown-assistant-profile",
				Revision: current.Revision,
				Digest:   current.Digest,
			},
		},
		{
			name: "stale revision one",
			ref: config.AssistantModelProfileRef{
				ID:       current.ID,
				Revision: 1,
				Digest:   "sha256:395f6949fc8ad3464f61e2dd6c90778ef22e190738d00bf13ed32789d0c6456c",
			},
		},
		{
			name: "digest mismatch",
			ref: config.AssistantModelProfileRef{
				ID:       current.ID,
				Revision: current.Revision,
				Digest:   "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			options := validCommandServiceOptions(t)
			options.Assistant.ModelProfile = test.ref
			if _, err := NewCommandService(options); err == nil {
				t.Fatal("NewCommandService accepted non-current Assistant profile")
			}
		})
	}

	options := validCommandServiceOptions(t)
	options.Assistant.ModelProfile = current.Ref()
	if service, err := NewCommandService(options); err != nil || service == nil {
		t.Fatalf("NewCommandService rejected current registry-owned Assistant profile: service=%+v error=%v",
			service, err)
	}
}

func TestCreateTaskRejectsMissingDigestForSelectedCatalogTarget(t *testing.T) {
	options := validCommandServiceOptions(t)
	options.Workspace.SourceDigest = "sha256:" + strings.Repeat("a", 64)
	called := false
	options.ProjectIterationVerifier = func(context.Context, gatewayhttp.FixedActor, string, string, string, string) error {
		called = true
		return nil
	}
	service, err := NewCommandService(options)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.CreateTask(context.Background(), gatewayhttp.FixedActor{TenantID: "tenant-local", UserID: "alice"}, gatewayhttp.DirectTaskInput{
		ProjectID: "registered-project", WorkspaceID: options.Workspace.WorkspaceID,
		WorkspaceRevisionID: options.Workspace.WorkspaceRevisionID, Target: contractsv1.TaskTarget{Kind: "workspace", Ref: options.Workspace.WorkspaceRevisionID},
	})
	if err != gatewayhttp.ErrTargetUnavailable || called {
		t.Fatalf("missing digest was not rejected before admission: err=%v verifier_called=%v", err, called)
	}
	_, err = service.CreateTask(context.Background(), gatewayhttp.FixedActor{TenantID: "tenant-local", UserID: "alice"}, gatewayhttp.DirectTaskInput{
		ProjectID: options.ProjectID, WorkspaceID: options.Workspace.WorkspaceID,
		WorkspaceRevisionID: options.Workspace.WorkspaceRevisionID, Target: contractsv1.TaskTarget{Kind: "workspace", Ref: options.Workspace.WorkspaceRevisionID},
	})
	if err != gatewayhttp.ErrTargetUnavailable || called {
		t.Fatalf("default project missing digest fell back to legacy snapshot: err=%v verifier_called=%v", err, called)
	}
}

func TestNewCommandServiceKeepsAssistantDisabledConfigurationValid(t *testing.T) {
	options := validCommandServiceOptions(t)
	options.Profiles = config.ProfileRegistry{}
	options.Assistant = config.AssistantSettings{}
	if service, err := NewCommandService(options); err != nil || service == nil {
		t.Fatalf("NewCommandService rejected Assistant-disabled configuration: service=%+v error=%v",
			service, err)
	}
}

func TestDirectTaskCreateOptionsMatchAdmissionMode(t *testing.T) {
	for _, tc := range []struct {
		name        string
		firstReport bool
		yhcEnabled  bool
		coding      bool
		recovery    bool
		profileIDs  []string
	}{
		{"core", false, false, false, false, []string{config.DeepSeekCodexOpenAIV1, config.KimiCodexAnthropicV1}},
		{"isolated codex", true, false, false, false, []string{config.DeepSeekFirstReportV1}},
		{"isolated YHC coding", true, false, true, false, []string{config.DeepSeekFirstReportV1, config.DeepSeekYHCCodingV1}},
		{"isolated yhc", true, true, false, false, []string{config.DeepSeekFirstReportV1, config.DeepSeekYHCFirstReportV1}},
		{"YHC recovery", true, true, false, true, []string{config.DeepSeekYHCFirstReportV1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := validCommandServiceOptions(t)
			options.FirstReportMode = tc.firstReport
			options.YHCAgentProfileEnabled = tc.yhcEnabled
			options.YHCCodingEnabled = tc.coding
			options.YHCReportRecoveryOnly = tc.recovery
			service, err := NewCommandService(options)
			if err != nil {
				t.Fatal(err)
			}
			current := service.TaskCreateOptions()
			if current.ProjectID != options.ProjectID || current.WorkspaceID != options.Workspace.WorkspaceID ||
				current.WorkspaceRevisionID != options.Workspace.WorkspaceRevisionID || len(current.AgentProfiles) != len(tc.profileIDs) {
				t.Fatalf("unexpected direct Task options: %+v", current)
			}
			for i, profileID := range tc.profileIDs {
				if current.AgentProfiles[i].ID != profileID || current.AgentProfiles[i].Label == "" {
					t.Fatalf("unexpected profile %d: %+v", i, current.AgentProfiles[i])
				}
			}
		})
	}
}

func validCommandServiceOptions(t *testing.T) CommandServiceOptions {
	t.Helper()
	network, err := config.ProductionRuntimeNetworkProfiles().ResolveForDeployment(
		config.SingleUserLocalProfileName,
	)
	if err != nil {
		t.Fatal(err)
	}
	profiles := config.ProductionProfileRegistry()
	current, ok := profiles.Assistant(config.KimiCodeAssistantOpenAIV1)
	if !ok {
		t.Fatal("current Kimi Code Assistant profile missing")
	}
	return CommandServiceOptions{
		Pool:           &pgxpool.Pool{},
		IDs:            commandServiceIDs{},
		Now:            func() time.Time { return time.Date(2026, 7, 29, 12, 0, 0, 0, time.UTC) },
		ProjectID:      "project-local",
		Profiles:       profiles,
		NetworkProfile: network,
		Workspace: taskapp.WorkspaceRevisionEvidence{
			TenantID:            "tenant-local",
			WorkspaceID:         "workspace-local",
			WorkspaceRevisionID: "workspace-revision-local-v1",
			ResolutionID:        "resolution-local",
			ResolutionRevision:  1,
			MembershipRevision:  1,
			Readable:            true,
		},
		Assistant: config.AssistantSettings{
			Enabled:                 true,
			ModelProfile:            current.Ref(),
			ReadinessPolicyRevision: config.DefaultAssistantReadinessPolicy,
			TriggerPolicyRevision:   config.DefaultAssistantTriggerPolicy,
			ContextBudgetTokens:     8192,
			RequestTimeout:          time.Minute,
			MaxRecentTurns:          24,
		},
	}
}

type commandServiceIDs struct{}

func (commandServiceIDs) NewID(prefix string) (string, error) {
	return prefix + "-1", nil
}
