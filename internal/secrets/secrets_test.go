package secrets

import (
	"strings"
	"testing"
)

func TestScanAndRedact(t *testing.T) {
	lines := []string{
		"config.go:3: key := \"AKIAABCDEFGHIJKLMNOP\"",
		"app.env:1: API_KEY=\"abcd1234efgh5678ijkl\"",
		"README.md:2: no secrets here, just a token word",
		"fixtures/fake.txt:1: ghp_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"mcp.json:4: https://mcp.tavily.com/mcp/?tavilyApiKey=tvly-dev-abcdefghijklmnopqrstu",
	}
	f := ScanLines(lines, []string{"fixtures/"})
	if len(f) != 3 || f[0].Rule != "aws-access-key" || f[1].Rule != "generic-assignment" || f[2].Rule != "tavily-key" {
		t.Fatalf("findings = %+v", f)
	}
	if strings.Contains(f[0].Preview, "AKIAABCDEFGHIJKLMNOP") {
		t.Fatal("preview must be redacted")
	}
	r := Redact("token ghp_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa and password: \"hunter2hunter2\"")
	if strings.Contains(r, "ghp_a") || strings.Contains(r, "hunter2hunter2") {
		t.Fatalf("not redacted: %s", r)
	}
}
