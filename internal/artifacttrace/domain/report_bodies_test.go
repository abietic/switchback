package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNamedReportsAndTargetInheritance(t *testing.T) {
	const marker = ":::switchback-reports-v1\n"
	bodies, err := decodeReportBodies(marker+`[{"key":"B","markdown":"same"},{"key":"A","markdown":"same"}]`, "")
	if err != nil || len(bodies) != 2 || bodies[0].Key != "A" || bodies[1].Key != "B" {
		t.Fatalf("named reports: %+v %v", bodies, err)
	}
	for _, key := range []string{"", "B"} {
		got, err := decodeReportBodies("# Updated", key)
		if err != nil || len(got) != 1 || got[0] != (reportBody{key, "# Updated"}) {
			t.Fatalf("plain report: %+v %v", got, err)
		}
	}
	for _, data := range []string{`[]`, `[{"key":"A","markdown":"replacement"}]`,
		`[{"key":"B","markdown":"x"},{"key":"B","markdown":"y"}]`, `[{"key":"../B","markdown":"text"}]`,
		`[{"key":"B","markdown":" "}]`, `[{"key":"B","markdown":"text"}] extra`} {
		if _, err := decodeReportBodies(marker+data, "B"); err == nil {
			t.Errorf("accepted invalid named rework %s", data)
		}
	}
}

func TestNamedReportMarkerSurvivesLateToolUpdates(t *testing.T) {
	message := func(text string) rawTraceEvent {
		body, err := json.Marshal(text)
		if err != nil {
			t.Fatal(err)
		}
		return reportUpdate(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":` + string(body) + `}}`)
	}
	start := reportUpdate(`{"sessionUpdate":"tool_call","toolCallId":"a","kind":"execute","status":"in_progress"}`)
	finish := reportUpdate(`{"sessionUpdate":"tool_call_update","toolCallId":"a","status":"completed","rawOutput":{"exit_code":0}}`)
	const answer = ":::switchback-reports-v1\r\n" + `[{"key":"A","markdown":"# Analysis"},{"key":"B","markdown":"# Checks"}]`
	for _, split := range []int{0, 16, len(reportSetMarker) + 1, len(answer) - 1, len(answer)} {
		events := []rawTraceEvent{message("Reading. "), start, message(answer[:split]), finish, message(answer[split:])}
		got, err := buildReports(BuildTurnEvidenceInput{}, events)
		if err != nil || len(got) != 2 || got[0].ReportKey != "A" || got[1].ReportKey != "B" ||
			!strings.HasPrefix(string(got[0].Payload), "# Analysis\n") || !strings.HasPrefix(string(got[1].Payload), "# Checks\n") {
			t.Fatalf("split %d: got %d named reports, err %v", split, len(got), err)
		}
		if _, err := buildReports(BuildTurnEvidenceInput{TargetReportKey: "A"}, events); err == nil {
			t.Fatalf("split %d bypassed the targeted report check", split)
		}
	}
	events := []rawTraceEvent{message("Reading. "), start, message(answer[:16]), finish, message(answer[16:])}
	legacy, err := buildReports(BuildTurnEvidenceInput{LegacyReport: true}, events)
	if err != nil || len(legacy) != 1 || legacy[0].ReportKey != "" || !strings.HasPrefix(string(legacy[0].Payload), "Reading. "+answer) {
		t.Fatalf("unversioned replay changed: %v", err)
	}
	events = append(events, reportUpdate(`{"sessionUpdate":"tool_call","toolCallId":"b"}`), message("Plain final report"))
	if got, err := buildReports(BuildTurnEvidenceInput{}, events); err != nil || len(got) != 1 || got[0].ReportKey != "" ||
		!strings.Contains(string(got[0].Payload), "Plain final report") {
		t.Fatalf("an earlier response replaced the last answer: %v", err)
	}
}

func TestFinalNamedReportsFollowToolProgress(t *testing.T) {
	event := func(kind, text string) rawTraceEvent {
		frame, err := json.Marshal(map[string]any{"method": "session/update", "params": map[string]any{"update": map[string]any{"sessionUpdate": kind, "content": map[string]string{"type": "text", "text": text}}}})
		if err != nil {
			t.Fatal(err)
		}
		return rawTraceEvent{Type: "acp.raw_frame", Direction: "agent_to_client", Frame: string(frame)}
	}
	result, err := buildReports(BuildTurnEvidenceInput{NoFilesChanged: true}, []rawTraceEvent{event("agent_message_chunk", "Checking inputs. "), event("tool_call", ""),
		event("agent_message_chunk", ":::switchback-reports-v1\n"), event("agent_message_chunk", `[{"key":"A","markdown":"# Analysis"}]`)})
	if err != nil || len(result) != 1 || result[0].ReportKey != "A" || !strings.HasPrefix(string(result[0].Payload), "# Analysis\n") {
		t.Fatalf("final named report %+v: %v", result, err)
	}
}
