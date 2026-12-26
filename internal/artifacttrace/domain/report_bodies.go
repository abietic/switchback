package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	contractsv1 "github.com/abietic/switchback/internal/contracts/v1"
)

type reportBody struct {
	Key      string `json:"key"`
	Markdown string `json:"markdown"`
}

const reportSetMarker = ":::switchback-reports-v1"

// inReportCodeFence checks the Markdown preceding a possible report header.
// A closing fence uses the opening character, is at least as long and has
// no info string. Only scan when a tool boundary actually precedes a marker.
func inReportCodeFence(prefix string) bool {
	var open string
	for line := range strings.Lines(prefix) {
		s := strings.TrimLeft(line, " ")
		if len(line)-len(s) > 3 || len(s) < 3 || (s[0] != '`' && s[0] != '~') {
			continue
		}
		n := 1
		for n < len(s) && s[n] == s[0] {
			n++
		}
		if n < 3 {
			continue
		}
		if open == "" {
			if s[0] != '`' || !strings.Contains(s[n:], "`") {
				open = s[:n]
			}
		} else if strings.HasPrefix(s, open) && strings.TrimSpace(s[n:]) == "" {
			open = ""
		}
	}
	return open != ""
}

func decodeReportBodies(text, targetKey string) ([]reportBody, error) {
	if targetKey != "" && !contractsv1.ValidReportKey(targetKey) {
		return nil, errors.New("invalid frozen target report key")
	}
	header, payload, _ := strings.Cut(text, "\n")
	if strings.TrimSuffix(header, "\r") != reportSetMarker {
		return []reportBody{{Key: targetKey, Markdown: text}}, nil
	}
	decoder := json.NewDecoder(strings.NewReader(payload))
	decoder.DisallowUnknownFields()
	var bodies []reportBody
	if err := decoder.Decode(&bodies); err != nil {
		return nil, fmt.Errorf("decode named reports: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, errors.New("trailing content after report set")
	}
	if len(bodies) == 0 || len(bodies) > contractsv1.MaxReportsPerTurn {
		return nil, errors.New("invalid report count")
	}
	seen := make(map[string]bool, len(bodies))
	for _, body := range bodies {
		if !contractsv1.ValidReportKey(body.Key) || seen[body.Key] || strings.TrimSpace(body.Markdown) == "" {
			return nil, errors.New("named reports require unique canonical keys and nonempty Markdown")
		}
		if targetKey != "" && body.Key != targetKey {
			return nil, errors.New("report key differs from targeted report")
		}
		seen[body.Key] = true
	}
	sort.Slice(bodies, func(i, j int) bool { return bodies[i].Key < bodies[j].Key })
	return bodies, nil
}
