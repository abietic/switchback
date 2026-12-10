// Package subscription binds an enrolled platform user to the dedicated subscription API.
package subscription

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

type connectionView struct {
	State string `json:"state"`
	Code  string `json:"user_code,omitempty"`
}

var deviceCode = regexp.MustCompile(`^[A-Z0-9-]{6,24}$`)

func controlScope(tenant, actor string) string {
	// Enrollment restricts both IDs to ASCII. Match the account volume's existing Python JSON encoding.
	return fmt.Sprintf("%x", sha256.Sum256([]byte(`["codex", `+strconv.Quote(tenant)+", "+strconv.Quote(actor)+"]")))
}

func (u *Users) account(w http.ResponseWriter, r *http.Request, actor, action string) {
	if r.URL.RawQuery != "" {
		http.Error(w, "unexpected query", http.StatusBadRequest)
		return
	}
	if r.Method == http.MethodPost {
		var req map[string]json.RawMessage
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32))
		if err := dec.Decode(&req); err != nil || req == nil || len(req) != 0 || dec.Decode(new(any)) != io.EOF {
			http.Error(w, "expected an empty JSON object", http.StatusBadRequest)
			return
		}
	}
	socket := filepath.Join(u.controlRoot, controlScope(u.tenant, actor), "ctl")
	dial := net.Dialer{Timeout: 2 * time.Second}
	conn, err := dial.DialContext(r.Context(), "unix", socket)
	view := connectionView{State: "unavailable"}
	if err == nil {
		defer conn.Close()
		if err = conn.SetDeadline(time.Now().Add(35 * time.Second)); err == nil {
			_, err = io.WriteString(conn, action+"\n")
		}
		if err == nil {
			var candidate connectionView
			line, readErr := bufio.NewReaderSize(conn, 512).ReadSlice('\n')
			if readErr == nil && json.Unmarshal(line, &candidate) == nil && candidate.valid() {
				view = candidate
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	if view.State == "unavailable" {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	_ = json.NewEncoder(w).Encode(view)
}

func (v connectionView) valid() bool {
	switch v.State {
	case "awaiting_authorization":
		return deviceCode.MatchString(v.Code)
	case "connected", "disconnected", "starting", "failed", "busy", "unavailable":
		return v.Code == ""
	}
	return false
}
