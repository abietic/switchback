package secretcheck

import "regexp"

// Match quoted spaces even when the current value ends before a closing quote.
const displayCredential = `(?:"(?:\\.|[^"\\\r\n])*"?|'[^'\r\n]*'?|\S+)`

var displaySecretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(?:Bearer\s+|Authorization:[ \t]*Basic[ \t]+|X-API-Key:[ \t]*)` + displayCredential),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}`),
	regexp.MustCompile(`(?i)\b[A-Z0-9_]*(?:TOKEN|SECRET|PASSWORD|API_KEY)=` + displayCredential),
	regexp.MustCompile(`(?i)--(?:(?:access[-_])?token|password|secret|api[-_]key)(?:=|\s+)` + displayCredential),
	regexp.MustCompile(`(?:^|\s)(?:-u[ \t]*|--user(?:=|[ \t]+))(?:"[^"\r\n]*:[^"\r\n]*"?|'[^'\r\n]*:[^'\r\n]*'?|[^\s:]+:\S+)`),
}

// RedactDisplayText masks common credential forms in human-readable output.
// It does not replace the exact runtime token checks on persisted evidence.
func RedactDisplayText(value string) string {
	for _, pattern := range displaySecretPatterns {
		value = pattern.ReplaceAllString(value, "[REDACTED]")
	}
	return value
}

// Keep preview-only rules out of RedactDisplayText. Frozen report builders
// use its exact result to decide whether to include a command label.
const displayCredentialName = `[a-z0-9_-]*(?:token|secret|password|api[_-]?key)`

var toolOutputPatterns = []*regexp.Regexp{
	// Match quoted fields before their values can be partially replaced.
	regexp.MustCompile(`(?i)["'](?:` + displayCredentialName + `|authorization|(?:set-)?cookie)["']\s*:\s*` + displayCredential),
	// A Cookie header can contain multiple values separated by spaces.
	regexp.MustCompile(`(?i)\b(?:set-)?cookie[ \t]*:[^\r\n]*`),
	regexp.MustCompile(`(?i)\b` + displayCredentialName + `[ \t]*=[ \t]*` + displayCredential),
}

// RedactToolOutput masks credentials before selecting either end of a log.
func RedactToolOutput(value string) string {
	for _, pattern := range toolOutputPatterns {
		value = pattern.ReplaceAllString(value, "[REDACTED]")
	}
	return RedactDisplayText(value)
}
