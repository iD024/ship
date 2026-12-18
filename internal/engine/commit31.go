package engine

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// CommitResult is what `ship commit` did (or, with DryRun, would do).
type CommitResult struct {
	Item    string
	Files   []string
	Message string
	Commit  string
	DryRun  bool
}

// Render formats the result for the terminal.
func (r CommitResult) Render() string {
	var b strings.Builder
	if r.DryRun {
		fmt.Fprintf(&b, "Would commit %d file(s) from %s:\n", len(r.Files), r.Item)
	} else {
		fmt.Fprintf(&b, "Committed %s: %d file(s) from %s.\n", shortID(r.Commit), len(r.Files), r.Item)
	}
	for _, f := range r.Files {
		b.WriteString("  " + f + "\n")
	}
	b.WriteString("Message:\n  " + strings.ReplaceAll(strings.TrimRight(r.Message, "\n"), "\n", "\n  ") + "\n")
	if r.DryRun {
		b.WriteString("Nothing was changed. Run it without --dry-run to commit.\n")
	} else {
		b.WriteString("Built from the item's finished files, so no git hooks were run. Your other changes are untouched, and nothing was pushed.\n")
	}
	return b.String()
}

// DraftCommitMessage is the commit message the Lead suggests and `ship commit` uses
// when the owner gives none: the item's summary, else its request, then its criteria.
func DraftCommitMessage(s *State) string {
	subject := strings.TrimSpace(s.Summary)
	if subject == "" {
		subject = strings.TrimSpace(s.Request)
	}
	subject = clip(strings.Join(strings.Fields(subject), " "), 72)
	var b strings.Builder
	b.WriteString(subject + "\n")
	if len(s.Criteria) > 0 {
		b.WriteString("\n")
		for _, c := range s.Criteria {
			b.WriteString("- " + clip(strings.Join(strings.Fields(c.Expect), " "), 100) + "\n")
		}
	}
	b.WriteString("\nSHIP item " + s.Item)
	if s.Status == StChecked {
		b.WriteString(" (checked, not reviewed)")
	}
	b.WriteString("\n")
	return b.String()
}

func (h *handle) gitOut(ctx context.Context, args ...string) string {
	out, err := gitCmd(ctx, h.st.Root, args...)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// gitCmd runs git in dir as the owner would: their configuration and hooks apply, it
// never prompts or opens an editor, and it gives up after two minutes.
func gitCmd(ctx context.Context, dir string, args ...string) (string, error) {
	return gitCmdEnv(ctx, dir, nil, args...)
}

func gitCmdEnv(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, "git", append([]string{"-c", "core.pager=cat"}, args...)...)
	c.Dir = dir
	c.Env = append(append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "LC_ALL=C"), env...)
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		msg := strings.TrimSpace(errb.String() + " " + out.String())
		if ctx.Err() != nil {
			msg = "timed out after 2 minutes"
		}
		return out.String(), fmt.Errorf("git %s: %s", args[0], clip(msg, 600))
	}
	return out.String(), nil
}
