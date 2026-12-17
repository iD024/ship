package engine

import (
	"bytes"
	"context"
	"errors"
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
		b.WriteString("Your other changes are untouched, and nothing was pushed.\n")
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

// Commit commits the files a finished item changed, and only those. It is the owner's
// command: the Lead never commits. The item must be VERIFIED or CHECKED, and the checkout
// must still be exactly what the item finished on. It stages and commits the item's own
// files (your other changes stay as they are), runs your repository's hooks, and never
// pushes, amends or switches branch.
func (e *Engine) Commit(ctx context.Context, item, message string, dryRun bool) (*CommitResult, error) {
	if e.Actor != "user" {
		return nil, errors.New("ship commit is run by the user")
	}
	item = strings.TrimSpace(item)
	if !strings.HasPrefix(item, "it_") || strings.ContainsAny(item, "/\\ .") {
		return nil, errors.New("usage: ship commit ITEM [--message TEXT] [--dry-run] (an it_… id)")
	}
	release, err := e.begin(item, "a commit")
	if err != nil {
		return nil, err
	}
	defer release()
	h, err := e.open(item, true, true)
	if err != nil {
		return nil, err
	}
	defer h.log.Release(h.w)
	s := h.st
	switch s.Status {
	case StVerified, StChecked:
	case StReadyForReview:
		return nil, fmt.Errorf("%s is waiting for your review: accept it (`ship decide %s review-accept`) before committing", item, item)
	default:
		return nil, fmt.Errorf("%s is %s, not finished: only a VERIFIED or CHECKED item is committed", item, s.Status)
	}
	if s.Mode != "build" && s.Mode != "debug" {
		return nil, fmt.Errorf("%s is a %s item: it has no changes to commit", item, s.Mode)
	}
	if s.LastFinish == nil || s.LastFinish.Snapshot == "" {
		return nil, fmt.Errorf("%s has no recorded finish to commit from", item)
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	r := h.repo()
	if snap.ID != s.LastFinish.Snapshot {
		changed, _ := r.ChangedPaths(ctx, s.LastFinish.Tree, snap.Tree)
		return nil, fmt.Errorf("the checkout changed since %s finished (%s). Nothing was committed. Put those files back, or start a new item for them", item, listFiles(changed, 8))
	}
	paths, err := r.ChangedPaths(ctx, s.BaseTree, snap.Tree)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, p := range paths {
		if !strings.HasPrefix(p, ".ship/wt/") {
			files = append(files, p)
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("%s changed no files, so there is nothing to commit", item)
	}
	if st, err := gitCmd(ctx, h.st.Root, append([]string{"status", "--porcelain", "--"}, files...)...); err == nil && strings.TrimSpace(st) == "" {
		return nil, fmt.Errorf("%s's files are already committed (HEAD is %s); nothing to do", item, shortID(h.gitOut(ctx, "rev-parse", "HEAD")))
	}
	if strings.TrimSpace(message) == "" {
		message = DraftCommitMessage(s)
	}
	res := &CommitResult{Item: item, Files: files, Message: message, DryRun: dryRun}
	if dryRun {
		return res, nil
	}
	if bad := h.gitOut(ctx, "rev-parse", "--abbrev-ref", "HEAD"); bad == "" {
		return nil, errors.New("this repository has no commit yet to build on; make the first commit yourself")
	}
	before := h.gitOut(ctx, "rev-parse", "HEAD")
	out, err := h.effect("owner_commit", map[string]string{"from": before, "branch": "HEAD", "files": strings.Join(files, "\n")}, func() (map[string]string, error) {
		add := append([]string{"add", "-A", "--"}, files...)
		if _, err := gitCmd(ctx, h.st.Root, add...); err != nil {
			return nil, err
		}
		commit := append([]string{"commit", "-q", "-m", message, "--"}, files...)
		if _, err := gitCmd(ctx, h.st.Root, commit...); err != nil {
			return nil, err
		}
		return map[string]string{"commit": h.gitOut(ctx, "rev-parse", "HEAD")}, nil
	})
	if err != nil {
		return nil, fmt.Errorf("the commit did not complete: %w. Your files are staged but nothing was committed; fix the cause (a hook, your git identity) and run it again", err)
	}
	res.Commit = out["commit"]
	return res, nil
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
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, "git", append([]string{"-c", "core.pager=cat"}, args...)...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "LC_ALL=C")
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
