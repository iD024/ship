// Package secrets finds likely secrets in text (diff lines, command output) and redacts them.
// It is a small built-in scanner; it is not a replacement for gitleaks.
package secrets

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

type rule struct {
	name string
	re   *regexp.Regexp
}

var rules = []rule{
	{"private-key", regexp.MustCompile(`-----BEGIN (?:RSA |EC |DSA |OPENSSH |PGP |ENCRYPTED )?PRIVATE KEY-----`)},
	{"aws-access-key", regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{"github-token", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{60,})\b`)},
	{"gitlab-token", regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`)},
	{"slack-token", regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}\b`)},
	{"google-api-key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`)},
	{"google-oauth-token", regexp.MustCompile(`\bya29\.[0-9A-Za-z_-]{20,}`)},
	{"stripe-key", regexp.MustCompile(`\b(?:sk|rk)_live_[0-9A-Za-z]{20,}\b`)},
	{"anthropic-key", regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{20,}`)},
	{"openai-key", regexp.MustCompile(`\bsk-(?:proj-)?[A-Za-z0-9_-]{32,}`)},
	{"tavily-key", regexp.MustCompile(`\btvly-[A-Za-z0-9_-]{20,}`)},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)},
	{"generic-assignment", regexp.MustCompile(`(?i)\b(?:api[_-]?key|secret|access[_-]?token|auth[_-]?token|password|passwd)\b["']?\s*[:=]\s*["']([^"'\s$<>{}]{12,})["']`)},
}

// Finding is one likely secret.
type Finding struct {
	Rule     string `json:"rule"`
	Location string `json:"location"` // "path:line" for diff lines
	Preview  string `json:"preview"`  // redacted line
}

// ScanLines scans "path:line: text" entries (from snapshot.AddedLines). allow lists path prefixes to skip.
func ScanLines(lines []string, allow []string) []Finding {
	var out []Finding
	for _, l := range lines {
		loc, text := l, l
		if i := strings.Index(l, ": "); i > 0 {
			loc, text = l[:i], l[i+2:]
		}
		if allowed(loc, allow) {
			continue
		}
		for _, r := range rules {
			if r.re.MatchString(text) {
				out = append(out, Finding{Rule: r.name, Location: loc, Preview: truncate(Redact(text), 160)})
				break
			}
		}
	}
	return out
}

// Redact replaces likely secrets in s with [REDACTED:rule].
func Redact(s string) string {
	for _, r := range rules {
		if r.name == "generic-assignment" {
			s = r.re.ReplaceAllStringFunc(s, func(m string) string {
				sub := r.re.FindStringSubmatch(m)
				return strings.Replace(m, sub[1], "[REDACTED:"+r.name+"]", 1)
			})
			continue
		}
		s = r.re.ReplaceAllString(s, "[REDACTED:"+r.name+"]")
	}
	return s
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func allowed(location string, allow []string) bool {
	for _, prefix := range allow {
		if prefix != "" && strings.HasPrefix(location, prefix) {
			return true
		}
	}
	return false
}

// Gitleaks scans the same added text with the optional local CLI. Never forward
// tool output into the event log: reports may contain the original secret.
// It runs in dir (the repository root) so a repository .gitleaks.toml applies. A scan
// that cannot complete fails closed: an installed scanner is mandatory once present.
func Gitleaks(ctx context.Context, dir string, lines, allow []string) (bool, error) {
	tool, err := exec.LookPath("gitleaks")
	if errors.Is(err, exec.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("gitleaks lookup failed: %w", err)
	}
	var data strings.Builder
	for _, line := range lines {
		loc, text, ok := strings.Cut(line, ": ")
		if !ok || allowed(loc, allow) {
			continue
		}
		data.WriteString(text)
		data.WriteByte('\n')
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, "stdin", "--no-banner", "--redact", "--exit-code", "42")
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	cmd.Stdin = strings.NewReader(data.String())
	// Output is discarded: a report could repeat the secret.
	if err := cmd.Run(); err != nil {
		if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 42 {
			return true, errors.New("gitleaks detected possible secrets in added lines (output withheld; run gitleaks yourself to inspect, or ask the owner to waive for this snapshot)")
		}
		if ctx.Err() != nil {
			return true, errors.New("gitleaks scan did not finish within 30s")
		}
		return true, fmt.Errorf("gitleaks is installed but the scan failed (%v); SHIP uses `gitleaks stdin` (gitleaks 8.19 or later). Fix or remove gitleaks", err)
	}
	return true, nil
}
