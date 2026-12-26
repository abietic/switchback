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
