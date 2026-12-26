package domain

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/abietic/switchback/internal/platform/config"
)

func TestStripKnownModelMetadataWarningKeepsCanonicalAgentReport(t *testing.T) {
	input := "Warning: Model metadata for `switchback-codex` not found. " +
		"Defaulting to fallback metadata; this can degrade performance and cause issues. " +
		"## Result\nDone."
	if result := stripKnownModelMetadataWarning(input); result != "## Result\nDone." {
		t.Fatalf("canonical report = %q", result)
	}
	ordinary := "Warning: the deployment was intentionally skipped."
	if result := stripKnownModelMetadataWarning(ordinary); result != ordinary {
		t.Fatalf("ordinary Agent warning was removed: %q", result)
	}
}

func TestReportPreservesReadOnlyToolEvidenceWithoutInferringCommands(t *testing.T) {
	var events []rawTraceEvent
	add := func(update string) { events = append(events, reportUpdate(update)) }
	add(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Checking. "}}`)
	add(`{"sessionUpdate":"tool_call","toolCallId":"s","kind":"search","title":"private query","status":"in_progress"}`)
	add(`{"sessionUpdate":"tool_call","toolCallId":"r","kind":"read","title":"Read test/private.txt","status":"in_progress"}`)
	add(`{"sessionUpdate":"tool_call_update","toolCallId":"r","rawOutput":{"exit_code":0,"formatted_output":"private result"},"status":"completed"}`)
	add(`{"sessionUpdate":"tool_call_update","toolCallId":"s","status":"completed","rawOutput":{"exit_code":0}}`)
	add(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Done."}}`)
	got, err := buildReports(BuildTurnEvidenceInput{NoFilesChanged: true}, events)
	if err != nil {
		t.Fatal(err)
	}
	want := "Checking. Done.\n\nNo files changed.\n\n## Verification Appendix\n" +
		"- ACP search (completed, exit code 0) · `043a718774c572bd`\n" +
		"- ACP read (completed, exit code 0) · `454349e422f05297`\n"
	if text := string(got[0].Payload); text != want {
		t.Fatalf("report = %q, want %q", text, want)
	}
}

func TestReportShowsOnlyObservedToolOutcomes(t *testing.T) {
	var events []rawTraceEvent
	for _, update := range []string{
		`{"sessionUpdate":"tool_call","toolCallId":"a","kind":"read","rawOutput":{"exit_code":2},"status":"failed"}`,
		`{"sessionUpdate":"tool_call","toolCallId":"b","kind":"search","status":"completed","rawOutput":{"exit_code":"unknown"}}`,
		`{"sessionUpdate":"tool_call","toolCallId":"c","kind":"read","rawOutput":null}`,
		`{"sessionUpdate":"tool_call","toolCallId":"d","kind":"search","rawInput":{"cmd":"grep needle file"},"status":"completed"}`,
		`{"sessionUpdate":"tool_call","toolCallId":"e","kind":"other","title":"Not a check","status":"completed"}`,
	} {
		events = append(events, reportUpdate(update))
	}
	got, err := buildReports(BuildTurnEvidenceInput{}, events)
	if err != nil {
		t.Fatal(err)
	}
	want := "## Verification Appendix\n- ACP read (failed, exit code 2) · `ca978112ca1bbdca`\n" +
		"- ACP search (completed) · `3e23e8160039594a`\n- ACP read (status unknown) · `2e7d2c03a9507ae2`\n" +
		"- `grep needle file` (completed) · `18ac3e7343f01689`\n"
	if text := string(got[0].Payload); text != want {
		t.Fatalf("report = %q, want %q", text, want)
	}
}

func TestReportPreservesCommandOutcomes(t *testing.T) {
	events := []rawTraceEvent{
		reportUpdate(`{"sessionUpdate":"tool_call","toolCallId":"a","kind":"execute","rawInput":{"command":"go test ./..."},"status":"in_progress"}`),
		reportUpdate(`{"sessionUpdate":"tool_call","toolCallId":"b","rawInput":{"cmd":["make","check"]}}`),
		reportUpdate(`{"sessionUpdate":"tool_call_update","toolCallId":"b","status":"failed","rawOutput":{"exit_code":2,"formatted_output":"private output"}}`),
		reportUpdate(`{"sessionUpdate":"tool_call_update","toolCallId":"a","status":"completed","rawOutput":{"exit_code":0}}`),
		reportUpdate(`{"sessionUpdate":"tool_call","toolCallId":"c","rawInput":{"command":"grep needle file"},"status":"completed","rawOutput":{"exit_code":1}}`),
		reportUpdate(`{"sessionUpdate":"tool_call","toolCallId":"d","rawInput":{"command":"make lint"},"status":"completed","rawOutput":{"exit_code":"0"}}`),
	}
	got, err := buildReports(BuildTurnEvidenceInput{}, events)
	if err != nil {
		t.Fatal(err)
	}
	want := "## Verification Appendix\n- `go test ./...` (completed, exit code 0) · `ca978112ca1bbdca`\n" +
		"- `make check` (failed, exit code 2) · `3e23e8160039594a`\n" +
		"- `grep needle file` (completed, exit code 1) · `2e7d2c03a9507ae2`\n" +
		"- `make lint` (completed) · `18ac3e7343f01689`\n"
	if text := string(got[0].Payload); text != want {
		t.Fatalf("report = %q, want %q", text, want)
	}
}

func TestReportV2KeepsCommandLabelsIndependentOfLogPreviewRules(t *testing.T) {
	call := verification{Command: "rg 'token == nil' ./...", Status: "completed"}
	if got, want := call.line(false), "`rg 'token == nil' ./...` (completed)"; got != want {
		t.Fatalf("replayed command = %q, want %q", got, want)
	}
}

func TestReportKeepsExecutionEvidenceWithoutCommand(t *testing.T) {
	events := []rawTraceEvent{
		reportUpdate(`{"sessionUpdate":"tool_call","toolCallId":"a","kind":"execute","title":"Run command","status":"in_progress"}`),
		reportUpdate(`{"sessionUpdate":"tool_call_update","toolCallId":"a","status":"completed","rawOutput":{"exit_code":0}}`),
		reportUpdate(`{"sessionUpdate":"tool_call","toolCallId":"b","kind":"execute","title":"test private args","rawOutput":{"exit_code":3}}`),
	}
	got, err := buildReports(BuildTurnEvidenceInput{}, events)
	if err != nil {
		t.Fatal(err)
	}
	want := "## Verification Appendix\n- ACP execute (completed, exit code 0) · `ca978112ca1bbdca`\n" +
		"- ACP execute (status unknown, exit code 3) · `3e23e8160039594a`\n"
	if text := string(got[0].Payload); text != want {
		t.Fatalf("report = %q, want %q", text, want)
	}
}

func TestReportDoesNotPromoteTitlesOrSyntheticIDsToEvidence(t *testing.T) {
	events := []rawTraceEvent{
		reportUpdate(`{"sessionUpdate":"tool_call","toolCallId":"a","title":"make check","rawInput":{"command":"make check"},"status":"completed","rawOutput":{"exit_code":1}}`),
		reportUpdate(`{"sessionUpdate":"tool_call","toolCallId":"b","title":"private","rawInput":{"command":"make check"},"status":"completed","rawOutput":{"exit_code":0}}`),
		reportUpdate(`{"sessionUpdate":"tool_call","kind":"read","title":"Read private","status":"unrecognized"}`),
		reportUpdate(`{"sessionUpdate":"tool_call","title":"test private","status":"failed"}`),
		reportUpdate(`{"sessionUpdate":"tool_call","kind":"execute","title":"Run","status":"completed"}`),
	}
	for _, tc := range []struct {
		legacy bool
		lines  string
	}{
		{true, "- make check: `make check` (completed)\n- private: `make check` (completed)\n" +
			"- ACP read (status unknown)\n- test private (failed)\n"},
		{false, "- `make check` (completed, exit code 1) · `ca978112ca1bbdca`\n" +
			"- `make check` (completed, exit code 0) · `3e23e8160039594a`\n- ACP read (status unknown)\n" +
			"- ACP tool (failed)\n- ACP execute (completed)\n"},
	} {
		got, err := buildReports(BuildTurnEvidenceInput{LegacyReport: tc.legacy}, events)
		if err != nil || len(got) != 1 || string(got[0].Payload) != "## Verification Appendix\n"+tc.lines {
			t.Fatalf("legacy=%t reports=%+v err=%v", tc.legacy, got, err)
		}
	}
}

func TestReportMissingIDCannotOverwriteRealCall(t *testing.T) {
	events := []rawTraceEvent{
		reportUpdate(`{"sessionUpdate":"tool_call","kind":"read","status":"failed","rawOutput":{"exit_code":3}}`),
		reportUpdate(`{"sessionUpdate":"tool_call","toolCallId":"record-1","kind":"read","status":"completed","rawOutput":{"exit_code":0}}`),
	}
	got, err := buildReports(BuildTurnEvidenceInput{}, events)
	if err != nil || len(got) != 1 || !strings.Contains(string(got[0].Payload),
		"- ACP read (failed, exit code 3)\n- ACP read (completed, exit code 0) · `") {
		t.Fatalf("missing ID hid a real tool result: %+v, %v", got, err)
	}
}

func TestReportWithholdsUnsafeCommandsButKeepsOutcomes(t *testing.T) {
	exit := 3
	for _, command := range []string{"curl -H 'Authorization: Bearer fake-value'", "API_KEY=example make check",
		"test\n## Verification Appendix", "echo `whoami`", "run --token private",
		"curl -H 'X-API-Key: example'", "curl -H 'Authorization: Basic example'",
		"curl -u user:example https://example.org", "run --access-token example"} {
		call := verification{Title: command, Command: command, ExitCode: &exit, Status: "completed"}
		if line := call.line(false); line != "Command withheld (completed, exit code 3)" {
			t.Errorf("unsafe command line %q", line)
		}
	}
}

func reportUpdate(update string) rawTraceEvent {
	return rawTraceEvent{Type: "acp.raw_frame", Direction: "agent_to_client",
		Frame: `{"method":"session/update","params":{"update":` + update + `}}`}
}

func TestTraceIdentityCarriesNetworkEvidenceWithoutDestinationTelemetry(t *testing.T) {
	profile, err := config.ProductionRuntimeNetworkProfiles().ResolveForDeployment(
		config.SingleUserLocalProfileName,
	)
	if err != nil {
		t.Fatal(err)
	}
	input := BuildTurnEvidenceInput{
		Identity: TurnIdentity{
			TenantID: "tenant-local", UserID: "user-local", WorkspaceID: "workspace-local",
			TaskID: "task-1", WorkerSessionID: "session-1", WorkerRunID: "run-1",
			AgentSessionID: "agent-1", AgentTurnID: "turn-1", RuntimeInstanceID: "runtime-1",
			RuntimeGeneration: 1, TraceStreamID: "trace-1", LangfuseTraceID: "langfuse-1",
			RuntimeNetwork: RuntimeNetworkEvidence{
				ID: profile.ID, Revision: profile.Revision, Digest: profile.Digest,
				EnforcementStatus: config.NetworkEnforcementActive,
			},
		},
		ServerRecordedAt: time.Date(2026, 7, 26, 1, 0, 0, 0, time.UTC),
		WorkerRecordedAt: time.Date(2026, 7, 26, 1, 0, 0, 0, time.UTC),
		RawACPJSONL: []byte(
			`{"type":"acp.raw_frame","direction":"agent_to_client","frame":"{\"jsonrpc\":\"2.0\"}"}` + "\n",
		),
		NoFilesChanged: true,
	}
	bundle, err := BuildTurnEvidence(input)
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(bundle.Objects[0].Payload)))
	var record TraceRecord
	if err := decoder.Decode(&record); err != nil {
		t.Fatal(err)
	}
	if record.Identity.RuntimeNetwork != input.Identity.RuntimeNetwork {
		t.Fatalf("runtime network identity = %+v", record.Identity.RuntimeNetwork)
	}
	for _, forbidden := range [][]byte{
		[]byte(`"destination"`),
		[]byte(`"host"`),
		[]byte(`"url"`),
		[]byte(`"payload_body"`),
		[]byte(`"network_decision"`),
	} {
		if bytes.Contains(bundle.Objects[0].Payload, forbidden) {
			t.Fatalf("Trace contains forbidden network telemetry field %s", forbidden)
		}
	}
}

func TestBuildTurnEvidencePreservesOpaqueObservationSource(t *testing.T) {
	input := validDomainEvidenceInput()
	input.ObservationSourceJSONL = []byte("{\"opaque\":true}\n")
	bundle, err := BuildTurnEvidence(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.Objects) != 5 || bundle.Objects[2].Kind != KindObservationSource ||
		!bytes.Equal(bundle.Objects[2].Payload, input.ObservationSourceJSONL) || bundle.Objects[2].RecordCount != 1 ||
		bundle.Objects[2].FirstSequence != 1 || bundle.Objects[2].LastSequence != 1 {
		t.Fatalf("observation source object = %#v", bundle.Objects)
	}
}

func validDomainEvidenceInput() BuildTurnEvidenceInput {
	return BuildTurnEvidenceInput{
		Identity:         TurnIdentity{TenantID: "tenant-local", UserID: "user-local", WorkspaceID: "workspace-local", TaskID: "task-1", WorkerSessionID: "session-1", WorkerRunID: "run-1", AgentSessionID: "agent-1", AgentTurnID: "turn-1", RuntimeInstanceID: "runtime-1", RuntimeGeneration: 1, TraceStreamID: "trace-1", LangfuseTraceID: "langfuse-1", RuntimeNetwork: RuntimeNetworkEvidence{ID: "m1_public_web_restricted_v1", EnforcementStatus: "legacy_unenforced"}},
		ServerRecordedAt: time.Date(2026, 7, 26, 1, 0, 0, 0, time.UTC), WorkerRecordedAt: time.Date(2026, 7, 26, 1, 0, 0, 0, time.UTC),
		RawACPJSONL: []byte(`{"type":"acp.raw_frame","direction":"agent_to_client","frame":"{\"jsonrpc\":\"2.0\"}"}` + "\n"), NoFilesChanged: true,
	}
}
