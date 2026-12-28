// Package localproduct composes the single-user M1 product from production ports and adapters.
package localproduct

import (
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/abietic/switchback/internal/gateway/http/subscription"
	"github.com/abietic/switchback/internal/platform/config"
)

var codexRecoverySessionID = regexp.MustCompile(`^worker-session-[0-9a-f]{32}$`)

const (
	defaultProjectID           = "project-local"
	defaultWorkspaceID         = "workspace-local"
	defaultWorkspaceRevisionID = "workspace-revision-local-v1"
	defaultGRPCAddress         = "0.0.0.0:9090"
)

type Config struct {
	Profile                  config.SingleUserLocalProfile
	NetworkProfile           config.RuntimeNetworkProfile
	Assistant                config.AssistantSettings
	DatabaseURL              string
	DataRoot                 string
	EngineDataRoot           string
	WorkspaceSourceRoot      string
	repositoryDigest         string
	ProjectID                string
	WorkspaceID              string
	WorkspaceRevisionID      string
	ReviewProjectsCatalog    string
	WorkerImage              string
	WorkerNetwork            string
	BackendGRPCTarget        string
	BackendHTTPBaseURL       string
	GRPCAddress              string
	KimiCredentialFile       string
	DeepSeekCredentialFile   string
	RelayTokenFile           string
	ReviewTokenSHA256        string
	ArgusReviewConfig        string
	ArgusPatchReviewDir      string
	ArgusPatchReviewConfig   string
	FirstReportEngineID      string
	CodexSubscriptionEnabled bool
	SubscriptionUsers        *subscription.Users
	SubscriptionSlots        int
	SubscriptionTLSCert      string
	SubscriptionTLSKey       string
	YHCAgentProfileEnabled   bool
	YHCCodingEnabled         bool
	LangfuseBaseURL          string
	LangfusePublicKey        string
	LangfuseSecretKey        string
	LangfuseBrowserBaseURL   string
	LangfuseProjectID        string
	TelemetryAddress         string
	AlloyPushURL             string
	GrafanaBrowserBaseURL    string
	AssistantLiteLLMBaseURL  string
	AssistantLiteLLMAPIKey   string
	ExecutionEnabled         bool
	WorkerDisplayEnabled     bool
	RuntimeRecoveryEnabled   bool
	CodexRecoverySession     string
}

func LoadConfig(lookup config.LookupEnv) (Config, error) {
	profile, err := config.LoadSingleUserLocalProfile(lookup)
	if err != nil {
		return Config{}, err
	}
	profiles := config.ProductionProfileRegistry()
	assistant, err := config.LoadAssistantSettings(lookup, profiles)
	if err != nil {
		return Config{}, err
	}
	networkProfile, err := config.ProductionRuntimeNetworkProfiles().ResolveForDeployment(profile.Name)
	if err != nil {
		return Config{}, err
	}
	result := Config{
		Profile:                 profile,
		NetworkProfile:          networkProfile,
		Assistant:               assistant,
		DatabaseURL:             value(lookup, "SWITCHBACK_DATABASE_URL", ""),
		DataRoot:                value(lookup, "SWITCHBACK_DATA_ROOT", ""),
		EngineDataRoot:          value(lookup, "SWITCHBACK_ENGINE_DATA_ROOT", ""),
		WorkspaceSourceRoot:     value(lookup, "SWITCHBACK_WORKSPACE_SOURCE_ROOT", ""),
		ProjectID:               value(lookup, "SWITCHBACK_PROJECT_ID", defaultProjectID),
		WorkspaceID:             value(lookup, "SWITCHBACK_WORKSPACE_ID", defaultWorkspaceID),
		WorkspaceRevisionID:     value(lookup, "SWITCHBACK_WORKSPACE_REVISION_ID", defaultWorkspaceRevisionID),
		ReviewProjectsCatalog:   value(lookup, "SWITCHBACK_REVIEW_PROJECTS_CATALOG", ""),
		WorkerImage:             value(lookup, "SWITCHBACK_WORKER_IMAGE", ""),
		WorkerNetwork:           value(lookup, "SWITCHBACK_WORKER_NETWORK", ""),
		BackendGRPCTarget:       value(lookup, "SWITCHBACK_BACKEND_GRPC_TARGET", ""),
		BackendHTTPBaseURL:      value(lookup, "SWITCHBACK_BACKEND_HTTP_BASE_URL", ""),
		GRPCAddress:             value(lookup, "SWITCHBACK_GRPC_ADDRESS", defaultGRPCAddress),
		KimiCredentialFile:      value(lookup, "SWITCHBACK_KIMI_CREDENTIAL_FILE", ""),
		DeepSeekCredentialFile:  value(lookup, "SWITCHBACK_DEEPSEEK_CREDENTIAL_FILE", ""),
		RelayTokenFile:          value(lookup, "SWITCHBACK_FIRST_REPORT_RELAY_TOKEN_FILE", ""),
		ReviewTokenSHA256:       value(lookup, "SWITCHBACK_DELIVERY_REVIEW_TOKEN_SHA256", ""),
		ArgusPatchReviewDir:     value(lookup, "SWITCHBACK_ARGUS_PATCH_REVIEW_DIR", ""),
		ArgusPatchReviewConfig:  value(lookup, "SWITCHBACK_ARGUS_PATCH_REVIEW_CONFIG", ""),
		ArgusReviewConfig:       value(lookup, "SWITCHBACK_ARGUS_REPORT_REVIEW_CONFIG", ""),
		FirstReportEngineID:     value(lookup, "SWITCHBACK_FIRST_REPORT_ENGINE_ID", ""),
		LangfuseBaseURL:         value(lookup, "LANGFUSE_BASE_URL", ""),
		LangfusePublicKey:       value(lookup, "LANGFUSE_PUBLIC_KEY", ""),
		LangfuseSecretKey:       value(lookup, "LANGFUSE_SECRET_KEY", ""),
		LangfuseBrowserBaseURL:  value(lookup, "SWITCHBACK_LANGFUSE_BROWSER_BASE_URL", ""),
		LangfuseProjectID:       value(lookup, "SWITCHBACK_LANGFUSE_PROJECT_ID", ""),
		TelemetryAddress:        value(lookup, "SWITCHBACK_TELEMETRY_ADDRESS", ""),
		AlloyPushURL:            value(lookup, "SWITCHBACK_ALLOY_PUSH_URL", ""),
		GrafanaBrowserBaseURL:   value(lookup, "SWITCHBACK_GRAFANA_BROWSER_BASE_URL", ""),
		AssistantLiteLLMBaseURL: value(lookup, "SWITCHBACK_ASSISTANT_LITELLM_BASE_URL", ""),
		AssistantLiteLLMAPIKey:  value(lookup, "SWITCHBACK_ASSISTANT_LITELLM_API_KEY", ""),
	}
	if root := value(lookup, "SWITCHBACK_REPOSITORY_SNAPSHOT", ""); root != "" {
		if err := result.loadRepositorySnapshot(root); err != nil {
			return Config{}, err
		}
	}
	result.ExecutionEnabled, err = boolValue(lookup, "SWITCHBACK_M1_WORKER_DELIVERY_ENABLED", false)
	if err != nil {
		return Config{}, err
	}
	result.WorkerDisplayEnabled, err = boolValue(lookup, "SWITCHBACK_WORKER_DISPLAY_PROJECTION_ENABLED", true)
	if err != nil {
		return Config{}, err
	}
	result.CodexRecoverySession = value(lookup, "SWITCHBACK_RELAY_CODEX_RECOVERY_SESSION", "")
	result.RuntimeRecoveryEnabled, err = boolValue(lookup, "SWITCHBACK_SINGLE_RUNTIME_RECOVERY_ENABLED", false)
	if err != nil {
		return Config{}, err
	}
	result.CodexSubscriptionEnabled, err = boolValue(lookup, "SWITCHBACK_CODEX_SUBSCRIPTION_ENABLED", false)
	if err != nil {
		return Config{}, err
	}
	result.YHCAgentProfileEnabled, err = boolValue(lookup, "SWITCHBACK_YHC_AGENT_PROFILE_ENABLED", false)
	if err != nil {
		return Config{}, err
	}
	result.YHCCodingEnabled, err = boolValue(lookup, "SWITCHBACK_YHC_CODING_ENABLED", false)
	if err != nil {
		return Config{}, err
	}
	switch value(lookup, "SWITCHBACK_SUBSCRIPTION_SLOTS", "1") {
	case "1":
		result.SubscriptionSlots = 1
	case "2":
		result.SubscriptionSlots = 2
	default:
		return Config{}, fmt.Errorf("subscription slots must be 1 or 2")
	}
	if file, present := lookup("SWITCHBACK_SUBSCRIPTION_USERS_FILE"); present {
		result.SubscriptionUsers, err = subscription.LoadUsers(file, result.Profile.TenantID, result.WorkspaceID)
		if err != nil {
			return Config{}, err
		}
		result.SubscriptionTLSCert = value(lookup, "SWITCHBACK_SUBSCRIPTION_TLS_CERT", "")
		result.SubscriptionTLSKey = value(lookup, "SWITCHBACK_SUBSCRIPTION_TLS_KEY", "")
	}
	if err := result.Validate(); err != nil {
		return Config{}, err
	}
	return result, nil
}

func (configuration Config) Validate() error {
	if configuration.Assistant.Enabled {
		profile, err := config.ProductionProfileRegistry().ResolveAssistant(
			configuration.Assistant.ModelProfile,
		)
		if err != nil {
			return fmt.Errorf("Assistant model profile is invalid: %w", err)
		}
		if profile.DeploymentScope != "" &&
			profile.DeploymentScope != configuration.Profile.Name {
			return fmt.Errorf("Assistant model profile is not allowed for the deployment profile")
		}
	}
	networkProfile, err := config.ProductionRuntimeNetworkProfiles().ResolveForDeployment(
		configuration.Profile.Name,
	)
	if err != nil || configuration.NetworkProfile != networkProfile {
		return fmt.Errorf("runtime network profile does not match the deployment profile")
	}
	for name, current := range map[string]string{
		"database URL":          configuration.DatabaseURL,
		"project id":            configuration.ProjectID,
		"workspace id":          configuration.WorkspaceID,
		"workspace revision id": configuration.WorkspaceRevisionID,
	} {
		if !canonical(current) {
			return fmt.Errorf("%s is required", name)
		}
	}
	databaseURL, err := url.Parse(configuration.DatabaseURL)
	if err != nil || (databaseURL.Scheme != "postgres" && databaseURL.Scheme != "postgresql") || databaseURL.Host == "" {
		return fmt.Errorf("database URL must use PostgreSQL")
	}
	if err := absolutePath("data root", configuration.DataRoot); err != nil {
		return err
	}
	if configuration.ArgusPatchReviewConfig != "" {
		if configuration.ArgusPatchReviewDir != "" || configuration.SubscriptionUsers != nil || configuration.repositoryDigest == "" {
			return fmt.Errorf("automatic patch review requires a single-user repository snapshot and a single receipt source")
		}
		if err := absolutePath("Argus patch review config", configuration.ArgusPatchReviewConfig); err != nil {
			return err
		}
	}
	if configuration.ArgusPatchReviewDir != "" {
		if err := absolutePath("Argus patch review directory", configuration.ArgusPatchReviewDir); err != nil {
			return err
		}
	}
	if configuration.ArgusReviewConfig != "" {
		if err := absolutePath("Argus review config", configuration.ArgusReviewConfig); err != nil {
			return err
		}
	}
	if configuration.SubscriptionSlots < 0 || configuration.SubscriptionSlots > 2 || (configuration.SubscriptionSlots == 2 && configuration.SubscriptionUsers == nil) {
		return fmt.Errorf("dual slots require authenticated subscription users")
	}
	if configuration.SubscriptionUsers != nil {
		if !configuration.CodexSubscriptionEnabled || configuration.Assistant.Enabled || configuration.ArgusReviewConfig != "" {
			return fmt.Errorf("multiple users require a subscription-only deployment")
		}
		if err := absolutePath("subscription TLS certificate", configuration.SubscriptionTLSCert); err != nil {
			return err
		}
		if err := absolutePath("subscription TLS key", configuration.SubscriptionTLSKey); err != nil {
			return err
		}
	}
	if configuration.CodexSubscriptionEnabled && (!configuration.ExecutionEnabled || configuration.FirstReportEngineID == "" || configuration.RelayTokenFile != "" || configuration.KimiCredentialFile != "" || configuration.DeepSeekCredentialFile != "") {
		return fmt.Errorf("subscription deployment requires Worker delivery, a pinned Engine and exclusively the user connection")
	}
	if configuration.YHCCodingEnabled && (configuration.RelayTokenFile == "" || configuration.repositoryDigest == "") {
		return fmt.Errorf("YHC coding requires the isolated relay and a verified repository snapshot")
	}
	if configuration.YHCAgentProfileEnabled && configuration.RelayTokenFile == "" {
		return fmt.Errorf("YHC AgentProfile requires the isolated first-report relay")
	}
	if id := configuration.CodexRecoverySession; id != "" {
		if !codexRecoverySessionID.MatchString(id) || configuration.RelayTokenFile == "" || !configuration.RuntimeRecoveryEnabled ||
			configuration.repositoryDigest == "" || configuration.YHCAgentProfileEnabled || configuration.YHCCodingEnabled {
			return fmt.Errorf("Codex relay recovery requires a pinned repository, a single Session and an exclusive relay")
		}
	}
	if configuration.RelayTokenFile != "" {
		if !configuration.ExecutionEnabled || configuration.Assistant.Enabled {
			return fmt.Errorf("first-report relay requires Worker delivery with Assistant disabled")
		}
		if configuration.RuntimeRecoveryEnabled && configuration.CodexRecoverySession == "" && (!configuration.YHCAgentProfileEnabled || configuration.YHCCodingEnabled) {
			return fmt.Errorf("first-report relay requires the dedicated YHC report profile or a pinned Codex Session for Runtime recovery")
		}
		if configuration.KimiCredentialFile != "" || configuration.DeepSeekCredentialFile != "" {
			return fmt.Errorf("first-report relay requires direct provider credentials to be absent")
		}
		if !canonical(configuration.FirstReportEngineID) || len(configuration.FirstReportEngineID) > 128 {
			return fmt.Errorf("first-report relay requires the qualified Docker Engine ID")
		}
		if err := absolutePath("first-report relay token file", configuration.RelayTokenFile); err != nil {
			return err
		}
	}
	if configuration.ExecutionEnabled {
		for name, current := range map[string]string{
			"Worker image":          configuration.WorkerImage,
			"Worker network":        configuration.WorkerNetwork,
			"Backend gRPC target":   configuration.BackendGRPCTarget,
			"Backend HTTP base URL": configuration.BackendHTTPBaseURL,
		} {
			if !canonical(current) {
				return fmt.Errorf("%s is required when Worker delivery is enabled", name)
			}
		}
		paths := map[string]string{
			"engine data root":      configuration.EngineDataRoot,
			"Workspace source root": configuration.WorkspaceSourceRoot,
		}
		if configuration.RelayTokenFile == "" && !configuration.CodexSubscriptionEnabled {
			paths["Kimi credential file"] = configuration.KimiCredentialFile
			paths["DeepSeek credential file"] = configuration.DeepSeekCredentialFile
		}
		for name, current := range paths {
			if err := absolutePath(name, current); err != nil {
				return err
			}
		}
		if err := hostPort("Backend gRPC target", configuration.BackendGRPCTarget); err != nil {
			return err
		}
		backendURL, err := url.Parse(configuration.BackendHTTPBaseURL)
		if err != nil || backendURL.Scheme != "http" || backendURL.Host == "" || backendURL.User != nil ||
			backendURL.Path != "" || backendURL.RawQuery != "" || backendURL.Fragment != "" {
			return fmt.Errorf("Backend HTTP base URL must be one internal HTTP origin")
		}
	}
	if configuration.RuntimeRecoveryEnabled && !configuration.ExecutionEnabled {
		return fmt.Errorf("single Runtime recovery requires Worker delivery")
	}
	if configuration.Assistant.Enabled {
		if !canonical(configuration.AssistantLiteLLMAPIKey) {
			return fmt.Errorf("Assistant LiteLLM API key is required when Assistant is enabled")
		}
		assistantURL, err := url.Parse(configuration.AssistantLiteLLMBaseURL)
		if err != nil || (assistantURL.Scheme != "http" && assistantURL.Scheme != "https") ||
			assistantURL.Host == "" || assistantURL.User != nil ||
			assistantURL.Path != "" && assistantURL.Path != "/" ||
			assistantURL.RawQuery != "" || assistantURL.Fragment != "" {
			return fmt.Errorf("Assistant LiteLLM base URL must be one HTTP(S) origin")
		}
	}
	return hostPort("gRPC address", configuration.GRPCAddress)
}

func (configuration Config) observabilityConfiguration() (bool, string) {
	if configuration.LangfuseBaseURL == "" && configuration.LangfusePublicKey == "" && configuration.LangfuseSecretKey == "" {
		return false, ""
	}
	for _, value := range []string{configuration.LangfuseBaseURL, configuration.LangfusePublicKey, configuration.LangfuseSecretKey} {
		if !canonical(value) {
			return false, "observability_config_invalid"
		}
	}
	endpoint, err := url.Parse(configuration.LangfuseBaseURL)
	if err != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") || endpoint.Hostname() == "" || endpoint.User != nil || (endpoint.Path != "" && endpoint.Path != "/") || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return false, "observability_config_invalid"
	}
	return true, ""
}

func value(lookup config.LookupEnv, name, fallback string) string {
	if current, ok := lookup(name); ok {
		return current
	}
	return fallback
}

func boolValue(lookup config.LookupEnv, name string, fallback bool) (bool, error) {
	current, ok := lookup(name)
	if !ok {
		return fallback, nil
	}
	switch current {
	case "0":
		return false, nil
	case "1":
		return true, nil
	default:
		return false, fmt.Errorf("%s must be 0 or 1", name)
	}
}

func absolutePath(name, current string) error {
	if current == "" || !filepath.IsAbs(current) || filepath.Clean(current) != current {
		return fmt.Errorf("%s must be a clean absolute path", name)
	}
	return nil
}

func hostPort(name, current string) error {
	host, port, err := net.SplitHostPort(current)
	if err != nil || host == "" || port == "" {
		return fmt.Errorf("%s must be host:port", name)
	}
	return nil
}

func canonical(current string) bool {
	return current != "" && strings.TrimSpace(current) == current && !strings.ContainsAny(current, "\r\n\x00")
}
