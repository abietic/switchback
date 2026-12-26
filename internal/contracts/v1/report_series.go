package contractsv1

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
)

const MaxReportsPerTurn = 16

var reportKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func ValidReportKey(key string) bool { return reportKeyPattern.MatchString(key) }

// ToolExitCode returns only integer evidence supplied by the tool. A missing
// or malformed optional result says nothing about process success.
func ToolExitCode(output json.RawMessage) *int {
	var result struct {
		ExitCode *int `json:"exit_code"`
	}
	if len(output) == 0 || json.Unmarshal(output, &result) != nil {
		return nil
	}
	return result.ExitCode
}

// ToolCallRef is a display hint for matching an appendix row to a tool
// within the same Turn. Never use this shortened value as an identity.
func ToolCallRef(id string) string {
	if id == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(id))
	return fmt.Sprintf("%x", sum[:8])
}

// ArtifactSlot distinguishes named reports in the same Turn. Unkeyed legacy
// reports and patches retain their existing slots and object paths.
func ArtifactSlot(kind, key string) string {
	if key == "" {
		return kind
	}
	return fmt.Sprintf("%s-%x", kind, key)
}

// FrozenReportID derives replayable per-report identities from the Turn's frozen seed.
func FrozenReportID(seed, key, primaryKey string) string {
	if key == primaryKey {
		return seed
	}
	return fmt.Sprintf("artifact-report-%x", sha256.Sum256([]byte(seed+"\x00"+key)))
}

// TerminalReportKey validates the frozen slots and returns the primary report
// for legacy Turn-level observations. The smallest key uses the frozen report ID.
func TerminalReportKey(refs []ArtifactRef) (string, error) {
	return validateArtifactSet(refs, true)
}

// Stage results may deliver reports alone or a patch alone.
func ValidateStageArtifactSet(refs []ArtifactRef) error {
	_, err := validateArtifactSet(refs, false)
	return err
}

func validateArtifactSet(refs []ArtifactRef, terminal bool) (string, error) {
	if len(refs) == 0 || len(refs) > MaxReportsPerTurn+1 {
		return "", fmt.Errorf("invalid terminal artifact count")
	}
	var primary string
	patch := false
	reports := make(map[string]bool)
	ids := make(map[string]bool)
	for _, ref := range refs {
		if ids[ref.ArtifactID] {
			return "", fmt.Errorf("duplicate artifact id")
		}
		ids[ref.ArtifactID] = true
		switch ref.Type {
		case "report":
			if reports[ref.ReportKey] {
				return "", fmt.Errorf("duplicate report key")
			}
			if len(reports) == 0 || ref.ReportKey < primary {
				primary = ref.ReportKey
			}
			reports[ref.ReportKey] = true
		case "patch":
			if patch {
				return "", fmt.Errorf("duplicate patch")
			}
			patch = true
		default:
			return "", fmt.Errorf("unexpected terminal artifact type")
		}
	}
	if (terminal && (!patch || len(reports) == 0)) || len(reports) > MaxReportsPerTurn || (len(reports) > 1 && reports[""]) {
		return "", fmt.Errorf("expected report set and patch")
	}
	return primary, nil
}
