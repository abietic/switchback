package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	contractsv1 "github.com/abietic/switchback/internal/contracts/v1"
)

type reportBody struct {
	Key      string `json:"key"`
	Markdown string `json:"markdown"`
}

const reportSetMarker = ":::switchback-reports-v1"

// Examples can start on a list item or an indented continuation line.
var reportFence = regexp.MustCompile(`^[ \t]*(?:(?:[-+*]|[0-9]{1,9}[.)])[ \t]+)*(\x60{3,}|~{3,})(.*)$`)

// Only a matching pair around the marker makes it an example. A stray
// opening or closing fence in earlier progress must not bypass validation
// of the final report keys.
func inReportCodeFence(text string, boundary int) bool {
	var open string
	for line := range strings.Lines(text) {
		before := boundary > 0
		boundary -= len(line)
		if !before && open == "" {
			return false
		}
		match := reportFence.FindStringSubmatch(strings.TrimRight(line, "\r\n"))
		if match == nil {
			continue
		}
		fence, info := match[1], match[2]
		if open == "" {
			if fence[0] != '`' || !strings.Contains(info, "`") {
				open = fence
			}
		} else if strings.HasPrefix(fence, open) && strings.TrimSpace(info) == "" {
			if !before {
				return true
			}
			open = ""
		}
	}
	return false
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
