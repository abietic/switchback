package contractsv1

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLegacyPromptAndMalformedReworkTarget(t *testing.T) {
	legacy := `{"text":"  please review\n\nArtifact: report-1 ","interaction_kind":"rework"}`
	content, err := DecodeTurnPromptContent(json.RawMessage(legacy))
	if err != nil || content.ReworkTarget != nil {
		t.Fatalf("legacy content=%+v err=%v", content, err)
	}
	prompt, err := content.WorkerPrompt()
	if err != nil || prompt != strings.TrimSpace(content.Text) {
		t.Fatalf("legacy prompt=%q err=%v", prompt, err)
	}
	for _, target := range []string{"null", "{}", `{"artifact_id":"r","source_worker_run_id":"w","artifact_sha256":"wrong"}`} {
		raw := `{"text":"hello","interaction_kind":"rework","rework_target":` + target + "}"
		if _, err := DecodeTurnPromptContent(json.RawMessage(raw)); err == nil {
			t.Errorf("accepted malformed binding %s", target)
		}
	}
}
