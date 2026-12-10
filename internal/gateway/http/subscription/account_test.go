package subscription

import (
	"bufio"
	"crypto/sha256"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAccountControlsFollowAuthenticatedOwner(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "sbctl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	pass := strings.Repeat("x", 32)
	users := &Users{tenant: "tenant", controlRoot: root, digests: map[string][32]byte{"a": sha256.Sum256([]byte(pass)), "b": sha256.Sum256([]byte(pass + "b"))}}
	handlers := map[string]http.Handler{"a": http.NotFoundHandler(), "b": http.NotFoundHandler()}
	mux := users.Handler(handlers, nil)
	for _, actor := range []string{"a", "b"} {
		dir := filepath.Join(root, controlScope("tenant", actor))
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		l, err := net.Listen("unix", filepath.Join(dir, "ctl"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				line, _ := bufio.NewReader(c).ReadString('\n')
				if line == "status\n" && actor == "b" {
					fmt.Fprintln(c, `{"state":"connected"}`)
				} else {
					fmt.Fprintln(c, `{"state":"awaiting_authorization","user_code":"TEST-0123","extra":"fixture"}`)
				}
				c.Close()
			}
		}()
	}
	for _, row := range []struct {
		user, token, method, path, body, want string
		code                                  int
	}{
		{"a", pass, "POST", "/api/v1/subscription/reconnect", "{}", "TEST-0123", 200},
		{"b", pass + "b", "GET", "/api/v1/subscription", "", "connected", 200},
		{"b", pass + "b", "POST", "/api/v1/subscription/connect", `{"actor":"a"}`, "", 400},
		{"a", pass, "GET", "/api/v1/subscription?user=b", "", "", 400},
		{"a", pass, "HEAD", "/api/v1/subscription", "", "", 204},
		{"b", pass, "GET", "/api/v1/subscription", "", "", 401},
	} {
		req := httptest.NewRequest(row.method, "https://switchback.test"+row.path, strings.NewReader(row.body))
		req.SetBasicAuth(row.user, row.token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != row.code || !strings.Contains(w.Body.String(), row.want) || strings.Contains(w.Body.String(), "fixture") || row.user == "b" && strings.Contains(w.Body.String(), "TEST-0123") {
			t.Fatalf("%s %s %s status=%d", row.user, row.method, row.path, w.Code)
		}
	}
}
