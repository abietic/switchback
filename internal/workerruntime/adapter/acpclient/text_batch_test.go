package acpclient_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// This peer pauses until the consumer has received its first display update.
// The rest of the burst crosses time, byte, tool, and message boundaries.
func writeTextBurst(enc *json.Encoder) {
	write := func(update map[string]any) {
		if err := enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "fixture-session", "update": update}}); err != nil {
			os.Exit(4)
		}
	}
	chunk := func(id, text string) map[string]any {
		return map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": id, "content": map[string]string{"type": "text", "text": text}}
	}
	write(chunk("a", "preview"))
	ack := filepath.Join(os.Getenv("SWITCHBACK_CORE_ROOT"), "preview-seen")
	for {
		if _, err := os.Stat(ack); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	for i := 0; i < 320; i++ {
		write(chunk("a", strings.Repeat("a", 40)))
	}
	write(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "tool", "title": "Edit", "kind": "edit"})
	write(chunk("b", "next"))
	metadata := chunk("b", "meta")
	metadata["_meta"] = map[string]string{"scope": "other"}
	write(metadata)
	write(chunk("b", "end"))
	write(chunk("c", "done"))
}

func TestCoreBatchesPlainTextBeforeControlDelivery(t *testing.T) {
	root := t.TempDir()
	var trace traceBuffer
	a, ctx := newPeerAdapter(t, root, "text-burst", &trace)
	openPeer(t, a, ctx, root)
	updates, err := a.Prompt(ctx, promptRequest())
	if err != nil {
		t.Fatal(err)
	}
	select {
	case u := <-updates:
		if u.Kind != "agent_message_chunk" || !bytes.Contains(u.Payload, []byte(`"text":"preview"`)) {
			t.Fatalf("first update: %s", u.Payload)
		}
		if err := os.WriteFile(filepath.Join(root, "preview-seen"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("first display was withheld while peer was idle")
	}
	var before strings.Builder
	var after []string
	tool, terminal := false, false
	groupCount := 0
	for u := range updates {
		switch u.Kind {
		case "agent_message_chunk":
			var v struct {
				MessageID string                `json:"messageId"`
				Meta      map[string]string     `json:"_meta"`
				Content   struct{ Text string } `json:"content"`
			}
			if err := json.Unmarshal(u.Payload, &v); err != nil {
				t.Fatal(err)
			}
			if tool {
				after = append(after, v.MessageID+":"+v.Meta["scope"]+":"+v.Content.Text)
			} else {
				groupCount++
				if len(v.Content.Text) > 8192 || v.MessageID != "a" {
					t.Fatalf("unexpected text batch")
				}
				before.WriteString(v.Content.Text)
			}
		case "tool_call":
			if tool || before.String() != strings.Repeat("a", 320*40) {
				t.Fatal("lost or reordered text before the tool")
			}
			tool = true
		case "terminal":
			if strings.Join(after, ",") != "b::next,b:other:meta,b::end,c::done" || !bytes.Contains(u.Payload, []byte("end_turn")) {
				t.Fatalf("terminal or message boundaries: %v %s", after, u.Payload)
			}
			terminal = true
		default:
			t.Fatalf("unexpected update %s", u.Kind)
		}
	}
	if !tool || !terminal || groupCount < 2 || groupCount >= 32 {
		t.Fatalf("tool=%v terminal=%v batches=%d", tool, terminal, groupCount)
	}
	if got := bytes.Count(trace.Bytes(), []byte(`\"sessionUpdate\":\"agent_message_chunk\"`)); got != 325 {
		t.Fatalf("raw text frames: %d", got)
	}
}
