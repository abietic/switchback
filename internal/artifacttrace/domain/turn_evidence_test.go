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
	got, err := buildReports(events, true, "")
	if err != nil {
		t.Fatal(err)
	}
	want := "Checking. Done.\n\nNo files changed.\n\n## Verification Appendix\n" +
		"- ACP search (completed, exit code 0)\n- ACP read (completed, exit code 0)\n"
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
	got, err := buildReports(events, false, "")
	if err != nil {
		t.Fatal(err)
	}
	want := "## Verification Appendix\n- ACP read (failed, exit code 2)\n" +
		"- ACP search (completed)\n- ACP read (status unknown)\n- `grep needle file` (completed)\n"
	if text := string(got[0].Payload); text != want {
		t.Fatalf("report = %q, want %q", text, want)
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
