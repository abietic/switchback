// Package codexnative binds a trusted Codex app-server holder to one Worker session.
package codexnative

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/abietic/switchback/internal/workerruntime/application"
)

const socketPath = "/run/switchback-secrets/native.sock"

type event struct {
	Kind     string           `json:"kind"`
	Thread   string           `json:"thread,omitempty"`
	Turn     string           `json:"turn,omitempty"`
	Model    string           `json:"model,omitempty"`
	Text     string           `json:"text,omitempty"`
	Tool     string           `json:"tool,omitempty"`
	ID       string           `json:"id,omitempty"`
	Status   string           `json:"status,omitempty"`
	Command  string           `json:"command,omitempty"`
	ExitCode *int             `json:"exitCode,omitempty"`
	Tokens   map[string]int64 `json:"tokens,omitempty"`
	Error    string           `json:"error,omitempty"`
}

func (e event) toolUpdate() map[string]any {
	update := map[string]any{
		"sessionUpdate": "tool_call_update", "toolCallId": e.ID, "title": e.Tool,
		"status": e.Status, "rawInput": map[string]string{"command": e.Command},
	}
	if e.Tool == "commandExecution" {
		update["kind"] = "execute"
		if e.ExitCode != nil {
			update["rawOutput"] = map[string]int{"exit_code": *e.ExitCode}
		}
	}
	return update
}

type channel struct {
	net.Conn
	lines *bufio.Scanner
}

func (c *channel) send(v any) error { return json.NewEncoder(c.Conn).Encode(v) }
func (c *channel) next() (event, error) {
	var e event
	if !c.lines.Scan() {
		if err := c.lines.Err(); err != nil {
			return e, err
		}
		return e, io.EOF
	}
	err := json.Unmarshal(c.lines.Bytes(), &e)
	return e, err
}

type Adapter struct {
	mu                   sync.Mutex
	init                 application.AgentInitializeRequest
	trace                io.Writer
	session, turn, model string
	conn                 *channel
	closed               bool
}

func New(trace io.Writer) *Adapter { return &Adapter{trace: trace} }
func (a *Adapter) Initialize(_ context.Context, r application.AgentInitializeRequest) (application.AgentCapabilities, error) {
	a.init = r
	return application.AgentCapabilities{ProtocolVersion: "codex-app-server-v2", Prompt: true, Cancel: true, LoadSession: true, ResumeSession: true, Raw: json.RawMessage(`{"transport":"native","codex_version":"0.144.1"}`)}, nil
}
func (a *Adapter) Authenticate(context.Context, string) error { return nil } // The holder verifies the account on every connection.

func (a *Adapter) open(ctx context.Context, previous string) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var conn net.Conn
	for {
		var err error
		conn, err = (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
		if err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("native holder unavailable: %w", ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	c := &channel{Conn: conn, lines: bufio.NewScanner(conn)}
	c.lines.Buffer(make([]byte, 64<<10), 4<<20)
	deadline, _ := ctx.Deadline()
	_ = c.SetDeadline(deadline)
	if err := c.send(map[string]string{"op": "open", "thread": previous}); err != nil {
		c.Close()
		return err
	}
	ready, err := c.next()
	if err != nil || ready.Kind != "ready" || ready.Thread == "" || (previous != "" && ready.Thread != previous) {
		c.Close()
		return fmt.Errorf("native subscription session unavailable (%s)", ready.Error)
	}
	_ = c.SetDeadline(time.Time{})
	a.conn, a.session, a.model = c, ready.Thread, ready.Model
	return nil
}
func (a *Adapter) OpenSession(ctx context.Context, r application.AgentSessionRequest) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.conn != nil || a.session != "" || a.init.WorkerSessionID == "" || r.WorkerSessionID != a.init.WorkerSessionID || r.WorkingCopyPath != "/workspace" || r.LoadExisting != (r.AgentSessionID != "") {
		return "", errors.New("invalid native session binding")
	}
	if err := a.open(ctx, r.AgentSessionID); err != nil {
		return "", err
	}
	return a.session, nil
}

func (a *Adapter) record(direction, method string, params map[string]any) error {
	frame, err := json.Marshal(map[string]any{"method": method, "params": params})
	if err != nil {
		return err
	}
	return json.NewEncoder(a.trace).Encode(map[string]string{"type": "codex.native_projection", "direction": direction, "frame": string(frame)})
}

func (a *Adapter) Prompt(ctx context.Context, r application.AgentPromptRequest) (<-chan application.AgentUpdate, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.session == "" || r.AgentSessionID != a.session || r.AgentTurnID == "" || a.turn != "" {
		return nil, errors.New("invalid native turn binding")
	}
	if a.conn == nil {
		if err := a.open(ctx, a.session); err != nil {
			return nil, err
		}
	}
	authority := map[string]any{"agent_turn_id": r.AgentTurnID, "runtime_id": a.init.RuntimeID, "runtime_generation": a.init.Generation, "worker_session_id": a.init.WorkerSessionID}
	err := a.record("client_to_agent", "turn/start", map[string]any{"sessionId": a.session, "model": a.model, "_meta": map[string]any{"switchback": authority}})
	if err != nil {
		return nil, err
	}
	if err := a.conn.send(map[string]string{"op": "prompt", "text": r.Content}); err != nil {
		return nil, err
	}
	a.turn = r.AgentTurnID
	updates := make(chan application.AgentUpdate, 8)
	go a.consume(ctx, a.conn, r, updates)
	return updates, nil
}

func (a *Adapter) consume(ctx context.Context, c *channel, r application.AgentPromptRequest, out chan<- application.AgentUpdate) {
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	defer close(out)
	finish := func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.conn == c {
			c.Close()
			a.conn = nil
			a.turn = ""
		}
	}
	defer finish()
	publish := func(kind string, v any) bool {
		b, _ := json.Marshal(v)
		select {
		case out <- application.AgentUpdate{Kind: kind, Payload: b}:
			return true
		case <-ctx.Done():
			return false
		}
	}
	nativeTurn := ""
	code := "native_connection_lost"
	for {
		e, err := c.next()
		if err != nil {
			break
		}
		if e.Kind == "error" {
			code = "native_service_unavailable"
			if nativeTurn != "" && e.Error == "native_connection_lost" {
				code = "native_connection_lost"
			}
			break
		}
		if e.Kind == "started" && nativeTurn == "" {
			nativeTurn = e.Turn
		}
		if nativeTurn == "" || e.Turn != nativeTurn {
			code = "native_turn_mismatch"
			break
		}
		params := map[string]any{"sessionId": r.AgentSessionID, "agentTurnId": r.AgentTurnID, "native": e}
		var update map[string]any
		switch e.Kind {
		case "message":
			update = map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": e.Text}}
		case "tool":
			update = e.toolUpdate()
		case "usage", "started", "terminal":
		default:
			code = "native_protocol_error"
			finish()
			publish("error", map[string]string{"code": code})
			return
		}
		if update != nil {
			params["update"] = update
		}
		if err := a.record("agent_to_client", "native/"+e.Kind, params); err != nil {
			code = "native_trace_failed"
			break
		}
		if update != nil && !publish(update["sessionUpdate"].(string), update) {
			return
		}
		if e.Kind == "terminal" {
			finish()
			switch e.Status {
			case "completed":
				publish("terminal", map[string]string{"stop_reason": "end_turn"})
			case "interrupted":
				publish("terminal", map[string]string{"stop_reason": "cancelled"})
			default:
				code = "native_turn_failed"
				if e.Error != "" {
					code = "native_" + e.Error
				}
				publish("error", map[string]string{"code": code})
			}
			return
		}
	}
	finish()
	publish("error", map[string]string{"code": code})
}
func (a *Adapter) Cancel(_ context.Context, sessionID, turnID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.conn == nil || sessionID != a.session || turnID != a.turn || strings.TrimSpace(turnID) == "" {
		return errors.New("stale native interrupt")
	}
	return a.conn.send(map[string]string{"op": "cancel"})
}
func (a *Adapter) Close(context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	if a.conn != nil {
		return a.conn.Close()
	}
	return nil
}
