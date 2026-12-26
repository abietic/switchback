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
