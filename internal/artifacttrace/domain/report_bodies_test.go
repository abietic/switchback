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

func reportChunk(t *testing.T, s string) rawTraceEvent {
	t.Helper()
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return reportUpdate(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":` + string(data) + `}}`)
}

func TestNamedReportMarkerSurvivesLateToolUpdates(t *testing.T) {
	start := reportUpdate(`{"sessionUpdate":"tool_call","toolCallId":"a","kind":"execute","status":"in_progress"}`)
	finish := reportUpdate(`{"sessionUpdate":"tool_call_update","toolCallId":"a","status":"completed","rawOutput":{"exit_code":0}}`)
	const answer = ":::switchback-reports-v1\r\n" + `[{"key":"A","markdown":"# Analysis"},{"key":"B","markdown":"# Checks"}]`
	for _, split := range []int{0, 16, len(reportSetMarker) + 1, len(answer) - 1, len(answer)} {
		events := []rawTraceEvent{reportChunk(t, "Reading. "), start, reportChunk(t, answer[:split]), finish, reportChunk(t, answer[split:])}
		got, err := buildReports(BuildTurnEvidenceInput{}, events)
		if err != nil || len(got) != 2 || got[0].ReportKey != "A" || got[1].ReportKey != "B" ||
			!strings.HasPrefix(string(got[0].Payload), "# Analysis\n") || !strings.HasPrefix(string(got[1].Payload), "# Checks\n") {
			t.Fatalf("split %d: got %d named reports, err %v", split, len(got), err)
		}
		if _, err := buildReports(BuildTurnEvidenceInput{TargetReportKey: "A"}, events); err == nil {
			t.Fatalf("split %d bypassed the targeted report check", split)
		}
	}
	events := []rawTraceEvent{reportChunk(t, "Reading. "), start, reportChunk(t, answer[:16]), finish, reportChunk(t, answer[16:])}
	legacy, err := buildReports(BuildTurnEvidenceInput{LegacyReport: true}, events)
	if err != nil || len(legacy) != 1 || legacy[0].ReportKey != "" || !strings.HasPrefix(string(legacy[0].Payload), "Reading. "+answer) {
		t.Fatalf("unversioned replay changed: %v", err)
	}
	events = append(events, reportUpdate(`{"sessionUpdate":"tool_call","toolCallId":"b"}`), reportChunk(t, "Plain final report"))
	if got, err := buildReports(BuildTurnEvidenceInput{}, events); err != nil || len(got) != 1 || got[0].ReportKey != "" ||
		!strings.Contains(string(got[0].Payload), "Plain final report") {
		t.Fatalf("an earlier response replaced the last answer: %v", err)
	}
}

func TestNamedReportExampleInsideCodeFenceIsPlainMarkdown(t *testing.T) {
	start := reportUpdate(`{"sessionUpdate":"tool_call","toolCallId":"a","status":"in_progress"}`)
	progress := reportUpdate(`{"sessionUpdate":"tool_call_update","toolCallId":"a","status":"in_progress"}`)
	done := reportUpdate(`{"sessionUpdate":"tool_call_update","toolCallId":"a","status":"completed"}`)
	for _, fence := range []string{"```", "~~~~"} {
		prefix := "Example:\n" + fence + "text\n"
		example := reportSetMarker + "\n" + `[{"key":"A","markdown":"# Example"}]` + "\n" + fence + "\n"
		for _, events := range [][]rawTraceEvent{
			{start, reportChunk(t, prefix), progress, reportChunk(t, example), done, reportChunk(t, "Plain answer")},
			{start, reportChunk(t, prefix), done, reportChunk(t, example+"Plain answer")},
		} {
			got, err := buildReports(BuildTurnEvidenceInput{}, events)
			if err != nil || len(got) != 1 || got[0].ReportKey != "" ||
				!strings.HasPrefix(string(got[0].Payload), prefix+example+"Plain answer") {
				t.Fatalf("example changed report for %q: %v, %v", fence, got, err)
			}
		}
		// A later real report must still be decoded and its target enforced.
		events := []rawTraceEvent{start, reportChunk(t, prefix), progress, reportChunk(t, example), done, reportChunk(t, reportSetMarker+"\n"+`[{"key":"B","markdown":"Real"}]`)}
		if got, err := buildReports(BuildTurnEvidenceInput{}, events); err != nil || len(got) != 1 || got[0].ReportKey != "B" {
			t.Fatalf("real report after example: %+v, %v", got, err)
		}
		if _, err := buildReports(BuildTurnEvidenceInput{TargetReportKey: "A"}, events); err == nil {
			t.Fatal("accepted a different target after example")
		}
	}
}

func TestNamedReportsInsideAndAfterLists(t *testing.T) {
	start := reportUpdate(`{"sessionUpdate":"tool_call","toolCallId":"a"}`)
	progress := reportUpdate(`{"sessionUpdate":"tool_call_update","toolCallId":"a","status":"in_progress"}`)
	done := reportUpdate(`{"sessionUpdate":"tool_call_update","toolCallId":"a","status":"completed"}`)
	const answer = reportSetMarker + "\n" + `[{"key":"B","markdown":"Real"}]`
	for _, tc := range []struct{ open, indent, close string }{
		{"- ```text\n", "  ", "```"},
		{"1. ~~~text\n", "   ", "~~~"},
		{"- Example:\n\n    ```text\n", "    ", "```"},
	} {
		example := tc.indent + strings.ReplaceAll(answer, "\n", "\n"+tc.indent) + "\n" + tc.indent + tc.close + "\n"
		events := []rawTraceEvent{start, reportChunk(t, tc.open), progress, reportChunk(t, example), done, reportChunk(t, "Plain answer")}
		if got, err := buildReports(BuildTurnEvidenceInput{}, events); err != nil || len(got) != 1 ||
			got[0].ReportKey != "" || !strings.HasPrefix(string(got[0].Payload), tc.open+example+"Plain answer") {
			t.Errorf("example inside %q treated as real: %v", tc.open, err)
		}
		for _, prefix := range []string{tc.open + example, tc.open} {
			// Neither a closing fence nor a stray opener can hide a real
			// report set lacking a closing fence after its marker.
			events = []rawTraceEvent{start, reportChunk(t, prefix), done, reportChunk(t, answer)}
			if got, err := buildReports(BuildTurnEvidenceInput{}, events); err != nil || len(got) != 1 || got[0].ReportKey != "B" {
				t.Errorf("real report after %q not decoded: %v", prefix, err)
			}
			if _, err := buildReports(BuildTurnEvidenceInput{TargetReportKey: "A"}, events); err == nil {
				t.Errorf("accepted wrong key after %q", prefix)
			}
		}
	}
}

func TestSingleNamedReportPreservesBodyAndVerification(t *testing.T) {
	const body = "## Tests\n\nAll seven passed.\n核验结束"
	const wrapped = ":::switchback-reports-v1\n" + `[{"key":"checks","markdown":"## Tests\n\nAll seven passed.\n核验结束"}]`
	const suffix = "\n\nNo files changed.\n\n## Verification Appendix\n- Command withheld (completed, exit code 0) · `ca978112ca1bbdca`\n"
	for _, tc := range []struct{ answer, key string }{{body, ""}, {wrapped, "checks"}} {
		got, err := buildReports(BuildTurnEvidenceInput{NoFilesChanged: true}, []rawTraceEvent{
			reportUpdate(`{"sessionUpdate":"tool_call","toolCallId":"a","kind":"execute","status":"in_progress","rawInput":{"command":"run\nexit 0"}}`),
			reportUpdate(`{"sessionUpdate":"tool_call_update","toolCallId":"a","status":"completed","rawOutput":{"exit_code":0}}`),
			reportChunk(t, tc.answer),
		})
		if err != nil || len(got) != 1 || got[0].ReportKey != tc.key || string(got[0].Payload) != body+suffix {
			t.Errorf("report %q: %+v, %v", tc.key, got, err)
		}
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
