package contractsv1

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ReworkTarget identifies the frozen artifact verified at Task continuation.
type ReworkTarget struct {
	ReportKey         string `json:"report_key,omitempty"`
	ArtifactID        string `json:"artifact_id"`
	ArtifactSHA256    string `json:"artifact_sha256"`
	SourceWorkerRunID string `json:"source_worker_run_id"`
}

func ValidateArtifactID(id string) error { return requireID("artifact_id", id) }

func (target ReworkTarget) Validate() error {
	if target.ReportKey != "" && !ValidReportKey(target.ReportKey) {
		return fmt.Errorf("invalid target report_key")
	}
	if err := ValidateArtifactID(target.ArtifactID); err != nil {
		return err
	}
	if err := requireID("source_worker_run_id", target.SourceWorkerRunID); err != nil {
		return err
	}
	return requireSHA256("artifact_sha256", target.ArtifactSHA256, false)
}

type TurnPromptContent struct {
	Text            string        `json:"text"`
	InteractionKind string        `json:"interaction_kind,omitempty"`
	ReworkTarget    *ReworkTarget `json:"rework_target,omitempty"`
}

// Older turns contain text alone. Other Turn metadata is owned by its producer.
func DecodeTurnPromptContent(raw json.RawMessage) (TurnPromptContent, error) {
	var fields struct {
		Text            string          `json:"text"`
		InteractionKind json.RawMessage `json:"interaction_kind"`
		ReworkTarget    json.RawMessage `json:"rework_target"`
	}
	err := json.Unmarshal(raw, &fields)
	if err != nil && !json.Valid(raw) {
		return TurnPromptContent{}, err
	}
	content := TurnPromptContent{Text: fields.Text}
	if len(fields.ReworkTarget) == 0 {
		// Legacy timeline projection extracted any text it could read. Execution
		// still rejects a missing prompt through WorkerPrompt.
		return content, nil
	}
	if err != nil {
		return TurnPromptContent{}, err
	}
	if err := json.Unmarshal(fields.InteractionKind, &content.InteractionKind); err != nil {
		return TurnPromptContent{}, err
	}

	target, err := decodeStrict(fields.ReworkTarget, ReworkTarget.Validate)
	if err != nil {
		return TurnPromptContent{}, err
	}
	if content.InteractionKind != "rework" {
		return TurnPromptContent{}, fmt.Errorf("unexpected rework target on AgentTurn")
	}
	content.ReworkTarget = &target
	return content, nil
}

const MaxWorkerPromptBytes = 256 << 10

var ErrReworkPromptTooLarge = errors.New("targeted rework exceeds Worker prompt limit")

func (content TurnPromptContent) WorkerPrompt() (string, error) {
	text := strings.TrimSpace(content.Text)
	if text == "" {
		return "", fmt.Errorf("delivered AgentTurn content is empty")
	}
	if content.ReworkTarget == nil {
		return text, nil
	}
	target, err := json.Marshal(content.ReworkTarget)
	if err != nil {
		return "", err
	}
	prompt := "Switchback verified rework target:\n" + string(target) + "\n\nUser feedback:\n" + text
	if len(prompt) > MaxWorkerPromptBytes {
		return "", ErrReworkPromptTooLarge
	}
	return prompt, nil
}
