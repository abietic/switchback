package application_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	projectionapp "github.com/abietic/switchback/internal/eventingprojection/application"
)

func TestACPDisplayStreamConvergesTransientAgentTextToDurableCheckpoint(t *testing.T) {
	stream := displayStream(t)
	base := time.Date(2026, time.July, 25, 14, 0, 0, 0, time.UTC)
	started, err := stream.Start(base)
	if err != nil || started.CheckpointVersion != 1 || len(started.Parts) != 0 {
		t.Fatalf("start checkpoint=%+v error=%v", started, err)
	}
	first := applyDisplay(t, stream, 1, "agent_message_chunk",
		`{"messageId":"message-1","content":{"type":"text","text":"**Done"}}`, base.Add(time.Second))
	second := applyDisplay(t, stream, 2, "agent_message_chunk",
		`{"messageId":"message-1","content":{"type":"text","text":"**\n"}}`, base.Add(2*time.Second))
	hidden := applyDisplay(t, stream, 3, "agent_thought_chunk",
		`{"content":{"type":"text","text":"private chain of thought"}}`, base.Add(3*time.Second))
	if first.Transient == nil || second.Transient == nil || first.Checkpoint != nil ||
		second.Checkpoint != nil || hidden != (projectionapp.DisplayEmission{}) {
		t.Fatalf("text emissions first=%+v second=%+v hidden=%+v", first, second, hidden)
	}
	terminal := applyDisplay(t, stream, 4, "terminal",
		`{"stop_reason":"end_turn"}`, base.Add(4*time.Second))
	if terminal.Checkpoint == nil || terminal.Checkpoint.CheckpointVersion != 2 ||
		terminal.Checkpoint.Status != "completed" || len(terminal.Checkpoint.Parts) != 1 {
		t.Fatalf("terminal checkpoint = %+v", terminal.Checkpoint)
	}
	var payload struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(terminal.Checkpoint.Parts[0].Payload, &payload); err != nil ||
		payload.Content != "**Done**\n" ||
		terminal.Checkpoint.Parts[0].LifecycleStatus != "completed" {
		t.Fatalf("text part=%+v payload=%+v error=%v", terminal.Checkpoint.Parts[0], payload, err)
	}
	encoded, _ := json.Marshal(terminal.Checkpoint)
	if strings.Contains(string(encoded), "private chain of thought") {
		t.Fatal("hidden reasoning entered the durable DisplayCheckpoint")
	}
}

func TestACPDisplayStreamCheckpointsSafeToolLifecycleAndTruncatesOutput(t *testing.T) {
	stream := displayStream(t)
	base := time.Date(2026, time.July, 25, 14, 0, 0, 0, time.UTC)
	if _, err := stream.Start(base); err != nil {
		t.Fatal(err)
	}
	start := applyDisplay(t, stream, 1, "tool_call", `{
  "toolCallId":"call-1",
  "status":"in_progress",
  "kind":"execute",
  "title":"curl -H 'Authorization: Bearer secret-token-value' https://example.com",
  "locations":[{"path":"/workspace/really/long/file.go","line":12}],
  "rawInput":{"command":"echo sk-secret123456789","cwd":"/workspace","unsafe":"never"}
}`, base.Add(time.Second))
	longOutput := strings.Repeat("界", 120) + " sk-secret123456789"
	finish := applyDisplay(t, stream, 2, "tool_call_update", fmt.Sprintf(`{
  "toolCallId":"call-1",
  "status":"completed",
  "rawOutput":{"formatted_output":%q,"exit_code":0}
}`, longOutput), base.Add(3*time.Second))
	if start.Checkpoint == nil || finish.Checkpoint == nil ||
		start.Checkpoint.CheckpointVersion != 2 || finish.Checkpoint.CheckpointVersion != 3 {
		t.Fatalf("Tool checkpoints start=%+v finish=%+v", start, finish)
	}
	encoded, _ := json.Marshal(finish.Checkpoint.Parts[0])
	content := string(encoded)
	for _, forbidden := range []string{
		"secret-token-value", "sk-secret123456789", `"command"`, `"unsafe"`,
	} {
		if strings.Contains(content, forbidden) {
			t.Fatalf("safe Tool part exposed %q: %s", forbidden, content)
		}
	}
	for _, required := range []string{
		`"tool_call_ref":"5d7963c4f471e142"`, `"exit_code":0`,
		`"title":"Run command"`, `"cwd":"/workspace"`, `"duration_ms":2000`,
		`"path":"/workspace/really/long/file.go"`, `[truncated]`, `"output_truncated":true`,
	} {
		if !strings.Contains(content, required) {
			t.Fatalf("safe Tool part omitted %q: %s", required, content)
		}
	}
}

func TestToolLogPreviewKeepsBothEndsWithinBudget(t *testing.T) {
	const first, last = "BEGIN first test\n", "\nRan 321 tests\nFAILED (failures=1)\n"
	const defaultLimit = 16 << 10
	for _, tc := range []struct {
		name   string
		limit  int
		middle string
	}{
		{"under budget", 0, strings.Repeat("x", defaultLimit-len(first+last)-1)},
		{"exact budget", 0, strings.Repeat("x", defaultLimit-len(first+last))},
		{"one byte over", 0, strings.Repeat("x", defaultLimit-len(first+last)+1)},
		{"long log", 0, strings.Repeat("x", 4*defaultLimit)},
		{"whole rows", 256, strings.Repeat("测试一行 🧪\n", 60)},
		{"long UTF-8 line", 256, strings.Repeat("界🧪", 65)},
		{"redacted under budget", 256, "TOKEN=" + strings.Repeat("x", 512)},
		{"overlapping credentials", 0, strings.Repeat("row\n", 4200) + "ACCESS_TOKEN=Bearer unpublished-value\nAuthorization: ApiKey unpublished-value"},
		{"tail credentials", 0, strings.Repeat("row\n", 4200) + "{\"api_key\":\"unpublished-value\"}\nCookie: session=unpublished-value"},
		{"credentials", 256, "TOKEN=unpublished-value\n" + strings.Repeat("z", 310) + "\nAuthorization: Bearer unpublished-value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			limit := tc.limit
			if limit == 0 {
				limit = defaultLimit
			}
			stream := displayStreamWithPolicy(t, projectionapp.ACPDisplayPolicy{MaxToolOutputBytes: tc.limit})
			at := time.Now().UTC()
			if _, err := stream.Start(at); err != nil {
				t.Fatal(err)
			}
			log := first + tc.middle + last
			applyDisplay(t, stream, 1, "tool_call", `{"toolCallId":"log","kind":"execute","status":"in_progress"}`, at)
			raw, _ := json.Marshal(map[string]any{"toolCallId": "log", "rawOutput": map[string]any{
				"formatted_output": log, "exit_code": 3,
			}})
			applyDisplay(t, stream, 2, "tool_call_update", string(raw), at)
			finish := applyDisplay(t, stream, 3, "tool_call_update", `{"toolCallId":"log","status":"failed"}`, at)
			var got struct {
				Output    string `json:"output"`
				Truncated *bool  `json:"output_truncated"`
				Exit      int    `json:"exit_code"`
			}
			if err := json.Unmarshal(finish.Checkpoint.Parts[0].Payload, &got); err != nil {
				t.Fatal(err)
			}
			expected := log
			if tc.name == "redacted under budget" {
				expected = first + "[REDACTED]" + last
			}
			if got.Truncated == nil || *got.Truncated != (len(expected) > limit) || got.Exit != 3 || len(got.Output) > limit {
				t.Fatalf("unexpected log metadata: input=%d display=%d limit=%d exit=%d", len(log), len(got.Output), limit, got.Exit)
			}
			if len(expected) <= limit {
				if got.Output != expected {
					t.Fatal("short or redacted log changed")
				}
				return
			}
			head, tail, ok := strings.Cut(got.Output, "\n[truncated]\n")
			if !ok || !strings.HasPrefix(head, first) || !strings.HasSuffix(tail, last) || strings.Contains(got.Output, "\ufffd") {
				t.Fatal("truncation lost log boundaries or split a Unicode character")
			}
			if tc.name == "whole rows" && (!strings.HasSuffix(head, "🧪") || !strings.HasPrefix(tail, "测试")) {
				t.Fatal("short rows were split")
			}
			if strings.Contains(got.Output, "unpublished-value") || strings.Contains(log, "unpublished-value") && strings.Count(got.Output, "[REDACTED]") != 2 {
				t.Fatal("credentials at the two ends were not redacted")
			}
		})
	}
}

func TestACPDisplayKeepsOutcomesForTheSameCallOnly(t *testing.T) {
	stream := displayStream(t)
	base := time.Now().UTC()
	if _, err := stream.Start(base); err != nil {
		t.Fatal(err)
	}
	applyDisplay(t, stream, 1, "tool_call", `{"toolCallId":"a","kind":"execute","status":"in_progress","rawOutput":{"formatted_output":"example"}}`, base)
	applyDisplay(t, stream, 2, "tool_call_update", `{"toolCallId":"a","rawOutput":{"exit_code":3}}`, base)
	applyDisplay(t, stream, 3, "tool_call_update", `{"toolCallId":"a","status":"completed"}`, base)
	finish := applyDisplay(t, stream, 4, "tool_call_update", `{"toolCallId":"b","status":"completed","rawOutput":{"exit_code":"0"}}`, base)
	if finish.Checkpoint == nil || len(finish.Checkpoint.Parts) != 2 {
		t.Fatalf("tool parts: %+v", finish.Checkpoint)
	}
	a, b := string(finish.Checkpoint.Parts[0].Payload), string(finish.Checkpoint.Parts[1].Payload)
	if !strings.Contains(a, `"exit_code":3`) || !strings.Contains(a, "example") ||
		!strings.Contains(a, "ca978112ca1bbdca") || !strings.Contains(b, "3e23e8160039594a") || strings.Contains(b, "exit_code") {
		t.Fatalf("unexpected tool outcomes: %s, %s", a, b)
	}
}

func TestACPDisplayStreamMarksUnfinishedTextFailedOnRuntimeLoss(t *testing.T) {
	stream := displayStream(t)
	now := time.Now().UTC()
	if _, err := stream.Start(now); err != nil {
		t.Fatal(err)
	}
	applyDisplay(t, stream, 1, "agent_message_chunk", `{"messageId":"m1","content":{"type":"text","text":"Unfinished"}}`, now)
	terminal, err := stream.Terminate("runtime_lost", now)
	if err != nil || terminal.Checkpoint == nil || len(terminal.Checkpoint.Parts) != 1 ||
		terminal.Checkpoint.Status != "failed" || terminal.Checkpoint.Parts[0].LifecycleStatus != "failed" {
		t.Fatalf("interrupted display=%+v err=%v", terminal.Checkpoint, err)
	}
	if err := projectionapp.ValidateDisplayCheckpoint(*terminal.Checkpoint); err != nil {
		t.Fatal(err)
	}
}

func TestACPDisplayStreamKeepsCheckpointOrderedAcrossClockRollback(t *testing.T) {
	stream := displayStream(t)
	base := time.Date(2026, time.July, 25, 14, 0, 0, 0, time.UTC)
	if _, err := stream.Start(base); err != nil {
		t.Fatal(err)
	}
	lastAt := base.Add(2 * time.Second)
	applyDisplay(t, stream, 1, "agent_message_chunk",
		`{"messageId":"message-1","content":{"type":"text","text":"Done."}}`, lastAt)
	terminal, err := stream.Terminate("end_turn", base.Add(time.Second))
	if err != nil || terminal.Checkpoint == nil || len(terminal.Checkpoint.Parts) != 1 {
		t.Fatalf("terminal emission=%+v error=%v", terminal, err)
	}
	if err := projectionapp.ValidateDisplayCheckpoint(*terminal.Checkpoint); err != nil {
		t.Fatal(err)
	}
	part := terminal.Checkpoint.Parts[0]
	if terminal.Checkpoint.Status != "completed" || !terminal.Checkpoint.CheckpointedAt.Equal(lastAt) ||
		!part.CreatedAt.Equal(lastAt) || !part.UpdatedAt.Equal(lastAt) || part.LifecycleStatus != "completed" {
		t.Fatalf("terminal checkpoint=%+v part=%+v", terminal.Checkpoint, part)
	}
	late, err := stream.AppendArtifacts([]projectionapp.DisplayArtifact{{
		ArtifactID: "artifact-report-1", Type: "report", Label: "Stage report",
		Href: "/api/v1/views/artifact_detail/artifact-report-1",
	}}, base.Add(time.Second))
	if err != nil || len(late.Parts) != 2 || !late.CheckpointedAt.Equal(lastAt) ||
		!late.Parts[1].CreatedAt.Equal(lastAt) {
		t.Fatalf("late Artifact checkpoint=%+v error=%v", late, err)
	}
}

func TestACPDisplayStreamDeduplicatesUpdatesAndAppendsLateArtifacts(t *testing.T) {
	stream := displayStream(t)
	base := time.Date(2026, time.July, 25, 14, 0, 0, 0, time.UTC)
	if _, err := stream.Start(base); err != nil {
		t.Fatal(err)
	}
	update := projectionapp.NormalizedDisplayUpdate{
		Sequence: 1, Kind: "terminal", Payload: json.RawMessage(`{"stop_reason":"end_turn"}`),
		ObservedAt: base.Add(time.Second),
	}
	first, err := stream.Apply(update)
	if err != nil || first.Checkpoint == nil {
		t.Fatalf("terminal emission=%+v error=%v", first, err)
	}
	replayed, err := stream.Apply(update)
	if err != nil || replayed != (projectionapp.DisplayEmission{}) {
		t.Fatalf("duplicate emission=%+v error=%v", replayed, err)
	}
	conflict := update
	conflict.Payload = json.RawMessage(`{"stop_reason":"cancelled"}`)
	if _, err := stream.Apply(conflict); !errors.Is(err, projectionapp.ErrDisplayCheckpointConflict) {
		t.Fatalf("conflicting duplicate error=%v", err)
	}
	late, err := stream.AppendArtifacts([]projectionapp.DisplayArtifact{{
		ArtifactID: "artifact-report-1", Type: "report", Label: "Stage report",
		Href: "/api/v1/views/artifact_detail/artifact-report-1",
	}}, base.Add(2*time.Second))
	if err != nil || late.CheckpointVersion != first.Checkpoint.CheckpointVersion+1 ||
		late.Status != "completed" || len(late.Parts) != 1 ||
		late.Parts[0].PartType != "artifact" {
		t.Fatalf("late Artifact checkpoint=%+v error=%v", late, err)
	}
}

func TestACPDisplayStreamSeparatesKnownModelDiagnosticFromAgentContent(t *testing.T) {
	stream := displayStream(t)
	base := time.Date(2026, time.July, 25, 14, 0, 0, 0, time.UTC)
	if _, err := stream.Start(base); err != nil {
		t.Fatal(err)
	}
	emission := applyDisplay(t, stream, 1, "agent_message_chunk", `{
  "messageId":"message-1",
  "content":{"type":"text","text":"Warning: Model metadata for `+"`switchback-codex`"+` not found. Defaulting to fallback metadata; this can degrade performance and cause issues. ## Result\nDone."}
}`, base.Add(time.Second))
	if emission.Transient == nil || emission.Checkpoint == nil ||
		len(emission.Checkpoint.Parts) != 2 {
		t.Fatalf("diagnostic emission=%+v", emission)
	}
	encoded, _ := json.Marshal(emission.Checkpoint.Parts)
	content := string(encoded)
	if strings.Contains(content, "Model metadata for") ||
		!strings.Contains(content, `"code":"model_metadata_fallback"`) ||
		!strings.Contains(content, `## Result\nDone.`) {
		t.Fatalf("diagnostic parts=%s", content)
	}
}

func displayStream(t *testing.T) *projectionapp.ACPDisplayStream {
	t.Helper()
	return displayStreamWithPolicy(t, projectionapp.ACPDisplayPolicy{MaxTextBytes: 4096, MaxToolOutputBytes: 256, MaxLocations: 4})
}

func displayStreamWithPolicy(t *testing.T, policy projectionapp.ACPDisplayPolicy) *projectionapp.ACPDisplayStream {
	t.Helper()
	stream, err := projectionapp.NewACPDisplayStream(projectionapp.DisplayStreamIdentity{
		TenantID: "tenant-local", UserID: "user-local", WorkspaceID: "workspace-local",
		WorkerSessionID: "session-1", WorkerRunID: "run-1", AgentTurnID: "turn-1",
		AgentSessionID: "agent-session-1", RuntimeGeneration: 1,
	}, policy)
	if err != nil {
		t.Fatal(err)
	}
	return stream
}

func applyDisplay(
	t *testing.T,
	stream *projectionapp.ACPDisplayStream,
	sequence uint64,
	kind, payload string,
	at time.Time,
) projectionapp.DisplayEmission {
	t.Helper()
	emission, err := stream.Apply(projectionapp.NormalizedDisplayUpdate{
		Sequence: sequence, Kind: kind, Payload: json.RawMessage(payload), ObservedAt: at,
	})
	if err != nil {
		t.Fatal(err)
	}
	return emission
}

func TestAppendTerminalArtifactsRejectsMismatchedHistory(t *testing.T) {
	stream := displayStream(t)
	now := time.Date(2026, 12, 17, 12, 54, 29, 941497000, time.UTC)
	start, err := stream.Start(now)
	if err != nil {
		t.Fatal(err)
	}
	links := []projectionapp.DisplayArtifact{
		{ArtifactID: "report", Type: "report", Href: "/api/v1/views/artifact_detail/report"},
		{ArtifactID: "patch", Type: "patch", Href: "/api/v1/views/artifact_detail/patch"},
	}
	applyDisplay(t, stream, 1, "agent_message_chunk", `{"messageId":"first","content":{"type":"text","text":"ok"}}`, now)
	emission, err := stream.Terminate("end_turn", now)
	if err != nil {
		t.Fatal(err)
	}
	base := *emission.Checkpoint
	recovered := displayStream(t)
	for _, change := range []func(*projectionapp.DisplayCheckpoint){
		func(c *projectionapp.DisplayCheckpoint) { *c = start },
		func(c *projectionapp.DisplayCheckpoint) { c.UserID = "other" },
		func(c *projectionapp.DisplayCheckpoint) { c.WorkerRunID = "other" },
		func(c *projectionapp.DisplayCheckpoint) { c.AgentTurnID = "other" },
		func(c *projectionapp.DisplayCheckpoint) {
			c.TraceCursorRef = json.RawMessage(`{"agent_session_id":"agent-session-1","runtime_generation":2}`)
		},
	} {
		bad := base
		change(&bad)
		if _, err := recovered.AppendTerminalArtifacts(bad, links, now); !errors.Is(err, projectionapp.ErrDisplayCheckpointConflict) {
			t.Fatalf("accepted wrong terminal: %v", err)
		}
	}
	first, err := recovered.AppendTerminalArtifacts(base, links[:1], now.Add(-time.Second))
	if err != nil {
		t.Fatal(err)
	}
	both, err := recovered.AppendTerminalArtifacts(first, links, now.Add(-time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(base.Parts) != 1 || len(first.Parts) != 2 || len(both.Parts) != 3 || both.CheckpointVersion != base.CheckpointVersion+2 ||
		both.LastObservedTransientSequence != base.LastObservedTransientSequence || !both.CheckpointedAt.Equal(now) ||
		string(both.TraceCursorRef) != string(base.TraceCursorRef) || string(both.Parts[0].Payload) != string(base.Parts[0].Payload) {
		t.Fatal("recovery changed history, cursor or time")
	}
	want, _ := projectionapp.DisplayCheckpointDigest(both)
	again, err := recovered.AppendTerminalArtifacts(both, links, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if digest, _ := projectionapp.DisplayCheckpointDigest(again); digest != want {
		t.Fatal("replay changed an existing checkpoint")
	}
	links[0].Href = links[1].Href
	if _, err := recovered.AppendTerminalArtifacts(both, links, now); !errors.Is(err, projectionapp.ErrDisplayCheckpointConflict) {
		t.Fatalf("conflicting link: %v", err)
	}
}
