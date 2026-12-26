package codexnative

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/abietic/switchback/internal/workerruntime/application"
)

func TestCommandExecutionCarriesObservedExitCodeOnly(t *testing.T) {
	for _, code := range []int{0, 7} {
		e := event{Tool: "commandExecution", ID: "call-1", Command: "make check", Status: "completed", ExitCode: &code}
		update := e.toolUpdate()
		result, ok := update["rawOutput"].(map[string]int)
		if update["kind"] != "execute" || !ok || len(result) != 1 || result["exit_code"] != code {
			t.Fatalf("command outcome = %+v", update)
		}
	}
	zero := 0
	for _, e := range []event{{Tool: "commandExecution"}, {Tool: "fileChange", ExitCode: &zero}} {
		if _, exists := e.toolUpdate()["rawOutput"]; exists {
			t.Fatalf("invented command result: %+v", e)
		}
	}
}

func TestInterruptIsBoundToActiveNativeTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var trace bytes.Buffer
	a := New(&trace)
	if _, err := a.Prompt(ctx, application.AgentPromptRequest{AgentTurnID: "turn"}); err == nil {
		t.Fatal("prompt before opening a session")
	}
	client, server := net.Pipe()
	defer server.Close()
	deadline, _ := ctx.Deadline()
	_ = server.SetDeadline(deadline)
	a.session = "owned"
	a.conn = &channel{Conn: client, lines: bufio.NewScanner(client)}
	done := make(chan error, 1)
	go func() {
		var req map[string]string
		dec, enc := json.NewDecoder(server), json.NewEncoder(server)
		if err := dec.Decode(&req); err != nil {
			done <- err
			return
		}
		if req["op"] != "prompt" || req["text"] != "test prompt" {
			t.Error("unexpected prompt")
		}
		if err := enc.Encode(event{Kind: "started", Turn: "native"}); err != nil {
			done <- err
			return
		}
		if err := dec.Decode(&req); err != nil {
			done <- err
			return
		}
		if req["op"] != "cancel" {
			t.Error("unexpected interrupt")
		}
		done <- enc.Encode(event{Kind: "terminal", Turn: "native", Status: "interrupted"})
	}()
	out, err := a.Prompt(ctx, application.AgentPromptRequest{AgentSessionID: "owned", AgentTurnID: "turn", Content: "test prompt"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Cancel(ctx, "owned", "previous"); err == nil {
		t.Fatal("stale interrupt accepted")
	}
	if err := a.Cancel(ctx, "owned", "turn"); err != nil {
		t.Fatal(err)
	}
	var updates []application.AgentUpdate
	for update := range out {
		updates = append(updates, update)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(updates) != 1 || updates[0].Kind != "terminal" || !strings.Contains(string(updates[0].Payload), "cancelled") {
		t.Fatalf("unexpected terminal updates: %v", updates)
	}
	if !strings.Contains(trace.String(), "native/terminal") || strings.Contains(trace.String(), "test prompt") {
		t.Fatal("unexpected native trace projection")
	}
}
