// Package conduct runs a spec build headless (0.3.6 section 5.3): it calls the engine's
// Next in-process and starts the agents it asks for through an AgentRunner. The Builder's
// ship_report in the engine is the outcome of record; the runner only says whether the
// agent process worked.
package conduct

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/iD024/ship/internal/runner"
)

// Result is what a finished agent process reported.
type Result struct {
	Status         string `json:"status"`
	Response       string `json:"response"`
	Error          string `json:"error"`
	ConversationID string `json:"conversation_id"`
}

// AgentRunner starts one agent with one message and waits for it. It is the seam for other
// vendors; this release has only agy.
type AgentRunner interface {
	Run(ctx context.Context, agent, message string) (Result, error)
}

// ErrPrintedNothing is returned when agy exits 0 with empty stdout (a known issue when it
// has no terminal). Loop retries it once.
var ErrPrintedNothing = errors.New("agy printed nothing: known non-TTY issue")

// Agy runs `agy -p` in Dir.
type Agy struct {
	Bin         string // default "agy" (looked up on PATH)
	Dir         string // the project's working directory
	DeadlineMin int    // --print-timeout, the charter's builder_deadline_min
}

func (a Agy) bin() string {
	if a.Bin == "" {
		return "agy"
	}
	return a.Bin
}

// Run executes the agent with stdin /dev/null and the non-interactive environment.
func (a Agy) Run(ctx context.Context, agent, message string) (Result, error) {
	out, err := os.CreateTemp("", "ship-agy-*")
	if err != nil {
		return Result{}, err
	}
	defer os.Remove(out.Name())
	out.Close()
	cmd := strings.Join([]string{shq(a.bin()), "-p", shq(message), "--agent", shq(agent), "--output-format", "json", "--print-timeout", fmt.Sprintf("%dm", a.DeadlineMin)}, " ")
	res := runner.Run(ctx, runner.Spec{
		Command: cmd, Dir: a.Dir, OutputPath: out.Name(),
		Env:     append(os.Environ(), "AGY_CLI_DISABLE_AUTO_UPDATE=true"),
		Timeout: time.Duration(a.DeadlineMin+1) * time.Minute,
	})
	b, _ := os.ReadFile(out.Name())
	return parseAgy(res, b)
}

func parseAgy(res runner.Result, out []byte) (Result, error) {
	switch {
	case res.Outcome == runner.Canceled:
		return Result{}, context.Canceled
	case res.Outcome != runner.Exited:
		return Result{}, fmt.Errorf("agy %s (%s)", res.Outcome, res.Error)
	case res.Exit != 0:
		return Result{}, fmt.Errorf("agy exited %d: %s", res.Exit, tail(out))
	case len(bytes.TrimSpace(out)) == 0:
		return Result{}, ErrPrintedNothing
	}
	r, ok := ParseEnvelope(out)
	switch {
	case !ok:
		return Result{}, fmt.Errorf("agy printed no JSON envelope: %s", tail(out))
	case !strings.EqualFold(r.Status, "SUCCESS"):
		return r, fmt.Errorf("agy status %q: %s", r.Status, r.Error)
	}
	return r, nil
}

// ParseEnvelope finds the JSON envelope in agy's output (the last line or block that
// parses, so stderr noise before it is ignored).
func ParseEnvelope(out []byte) (Result, bool) {
	var r Result
	s := bytes.TrimSpace(out)
	if json.Unmarshal(s, &r) == nil {
		return r, true
	}
	lines := bytes.Split(s, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		if t := bytes.TrimSpace(lines[i]); len(t) > 0 && t[0] == '{' && json.Unmarshal(t, &r) == nil {
			return r, true
		}
	}
	if i := bytes.IndexByte(s, '{'); i >= 0 && json.Unmarshal(s[i:], &r) == nil {
		return r, true
	}
	return Result{}, false
}

// Usage returns the output of `agy usage`, or "" when the command is missing or fails.
func (a Agy) Usage(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, a.bin(), "usage")
	c.Dir = a.Dir
	c.Env = append(os.Environ(), "AGY_CLI_DISABLE_AUTO_UPDATE=true")
	b, err := c.Output()
	if err != nil {
		return ""
	}
	return string(b)
}

func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func tail(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 400 {
		s = "..." + s[len(s)-400:]
	}
	return s
}
