package secretcheck

import "regexp"

// Match quoted spaces even when the current value ends before a closing quote.
const displayCredential = `(?:"(?:\\.|[^"\\\r\n])*"?|'[^'\r\n]*'?|\S+)`

const displayCredentialName = `[a-z0-9_-]*(?:token|secret|password|api[_-]?key)`

var displaySecretPatterns = []*regexp.Regexp{
	// Match quoted fields before their values can be partially replaced.
	regexp.MustCompile(`(?i)["'](?:` + displayCredentialName + `|authorization|(?:set-)?cookie)["']\s*:\s*` + displayCredential),
	// A Cookie header can contain multiple values separated by spaces.
	regexp.MustCompile(`(?i)\b(?:set-)?cookie[ \t]*:[^\r\n]*`),
	regexp.MustCompile(`(?i)\b(?:Bearer\s+|Authorization:[ \t]*Basic[ \t]+|X-API-Key:[ \t]*)` + displayCredential),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}`),
	regexp.MustCompile(`(?i)\b` + displayCredentialName + `[ \t]*=[ \t]*` + displayCredential),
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
