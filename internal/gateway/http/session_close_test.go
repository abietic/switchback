package gatewayhttp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	workerapp "github.com/abietic/switchback/internal/workerruntime/application"
)

func TestSessionCloseRoute(t *testing.T) {
	actor := FixedActor{TenantID: "tenant", UserID: "owner"}
	postBody := `{"expected_session_revision":8,"idempotency_key":"once"}`
	var received []workerapp.CloseSessionCommand
	var closeErr error
	opts := SessionCloseOptions{WorkspaceID: "workspace",
		ReadTarget: func(context.Context, workerapp.CloseSessionCommand) (workerapp.SessionCloseTarget, error) {
			return workerapp.SessionCloseTarget{Status: "idle", Revision: 8}, nil
		},
		Close: func(_ context.Context, c workerapp.CloseSessionCommand) (workerapp.CloseSessionResult, error) {
			received = append(received, c)
			return workerapp.CloseSessionResult{SessionID: c.SessionID, ClosedRevision: 9}, closeErr
		},
	}
	mux := http.NewServeMux()
	opts.register(mux, actor)
	submit := func(method, body, media, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://localhost:4173/api/v1/worker-sessions/session/close", strings.NewReader(body))
		r.Header.Set("Content-Type", media)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		reply := httptest.NewRecorder()
		mux.ServeHTTP(reply, r)
		return reply
	}
	if r := submit("GET", "", "", ""); r.Code != 200 || !strings.Contains(r.Body.String(), `"can_close":true`) {
		t.Fatal(r)
	}
	for _, tc := range []struct {
		body, media, origin string
		status              int
	}{
		{postBody, "text/plain", "", 415}, {postBody, "application/json", "https://another.invalid", 403},
		{postBody, "application/json", "http://localhost:4174", 403},
		{postBody, "application/json", "http://localhost", 403},
		{`{"actor":"other","expected_session_revision":8,"idempotency_key":"once"}`, "application/json", "", 400},
		{`{"expected_session_revision":8}`, "application/json", "", 400},
	} {
		if got := submit("POST", tc.body, tc.media, tc.origin).Code; got != tc.status {
			t.Fatalf("status %d want %d", got, tc.status)
		}
	}
	if len(received) != 0 {
		t.Fatal("invalid request reached close service")
	}
	reply := submit("POST", postBody, "application/json", "http://localhost:4173")
	want := workerapp.CloseSessionCommand{TenantID: "tenant", ActorID: "owner", WorkspaceID: "workspace", SessionID: "session", ExpectedRevision: 8, IdempotencyKey: "once"}
	if reply.Code != 200 || len(received) != 1 || received[0] != want || !strings.Contains(reply.Body.String(), `"closed_revision":9`) {
		t.Fatalf("reply=%v command=%v", reply, received)
	}
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{workerapp.ErrCloseStale, 409, "stale_target"}, {workerapp.ErrCloseBusy, 409, "command_conflict"}, {workerapp.ErrCloseKeyConflict, 409, "command_conflict"},
		{workerapp.ErrCloseTargetUnavailable, 404, "target_unavailable"}, {errors.New("internal detail"), 503, "command_service_unavailable"},
	} {
		closeErr = tc.err
		r := submit("POST", postBody, "application/json", "")
		if r.Code != tc.status || !strings.Contains(r.Body.String(), tc.code) || strings.Contains(r.Body.String(), "internal detail") {
			t.Fatal(r)
		}
	}
}
