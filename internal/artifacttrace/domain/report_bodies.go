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
