package secretcheck

import (
	"strings"
	"testing"
)

func TestRedactDisplayTextCoversQuotedCredentials(t *testing.T) {
	for _, input := range []string{
		"TOKEN='private example' make check", `run --access-token "private example"`,
		"curl -H 'X-API-Key: example'", `curl -H "Authorization: Basic example"`,
		"curl -u user:example", "curl --user 'user:private example'",
		`{"api_key":"example","state":"ready"}`, `{"password":"private example"}`,
		"{\"access_token\" :\n \"private example\"}", `"clientSecret":"private \"example\""`,
		`API_KEY = 'private example'`, "Cookie: session=private; second=example",
		"Set-Cookie: session=example; Path=/", `{"cookie":"a=private; b=example"}`,
		"Bearer\nexample", "run --token\nexample", "TOKEN='private example",
	} {
		got := RedactDisplayText(input)
		if !strings.Contains(got, "[REDACTED]") || strings.Contains(got, "example") || strings.Contains(got, "private") {
			t.Errorf("partial credential displayed: %q", got)
		}
	}
	for _, plain := range []string{"python3 -u -m unittest", "make check", "go test -run TestToken ./...", `{"token_count":7,"cookies_enabled":false}`} {
		if got := RedactDisplayText(plain); got != plain {
			t.Errorf("ordinary command changed: %q", got)
		}
	}
}
