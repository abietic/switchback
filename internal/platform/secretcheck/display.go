package secretcheck

import "regexp"

var displaySecretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]+`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}`),
	regexp.MustCompile(`(?i)\b[A-Z0-9_]*(?:TOKEN|SECRET|PASSWORD|API_KEY)=\S+`),
	regexp.MustCompile(`(?i)--(?:token|password|secret|api[-_]key)(?:=|\s+)\S+`),
}

// RedactDisplayText masks common credential forms in human-readable output.
// It does not replace the exact runtime token checks on persisted evidence.
func RedactDisplayText(value string) string {
	for _, pattern := range displaySecretPatterns {
		value = pattern.ReplaceAllString(value, "[REDACTED]")
	}
	return value
}
