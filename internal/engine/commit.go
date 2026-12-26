package engine

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/trace"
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

// gitOut is git's trimmed output, or "" when git failed. Use it only for text that is shown:
// a decision needs refTip, gitRead or gitCmd, which keep the error.
func (h *handle) gitOut(ctx context.Context, args ...string) string {
	out, _ := gitRead(ctx, h.st.Root, args...)
	return out
}

// gitRead is git's trimmed output; a failure is an error, never an empty answer.
func gitRead(ctx context.Context, root string, args ...string) (string, error) {
	out, err := gitCmd(ctx, root, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// gitCmd runs git in dir as the owner would: their configuration and hooks apply, it
// never prompts or opens an editor, and it gives up after two minutes.
func gitCmd(ctx context.Context, dir string, args ...string) (string, error) {
	return gitCmdEnv(ctx, dir, nil, args...)
}

func gitCmdEnv(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	return gitCmdIn(ctx, dir, env, "", args...)
}

// gitError is a git call that ran and failed; Code is its exit status (-1 when it was stopped).
type gitError struct {
	Text string
	Code int
}

func (e *gitError) Error() string { return e.Text }

func gitCmdIn(ctx context.Context, dir string, env []string, stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, "git", slices.Concat([]string{"-c", "core.pager=cat"}, fsx.GitDurable, args)...)
	c.Dir = dir
	c.Env = slices.Concat(os.Environ(), []string{"GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "LC_ALL=C"}, fsx.GitEnv(dir), env)
	if stdin != "" {
		c.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		code := -1
		var xe *exec.ExitError
		if errors.As(err, &xe) {
			code = xe.ExitCode()
		}
		msg := strings.TrimSpace(errb.String() + " " + out.String())
		if ctx.Err() != nil {
			msg, code = "timed out after 2 minutes", -1
		}
		return out.String(), &gitError{Text: fmt.Sprintf("git %s: %s", args[0], clip(msg, 600)), Code: code}
	}
	return out.String(), nil
}

// Ship commit builds the commit from the item's finish tree with a temporary
// index. Drift is judged on the item's own files, so a later part of the same spec that
// edited a shared file, or any change to other files, never blocks an earlier part.

// errAlreadyCommitted marks the "nothing to do" refusal so a spec commit can pass over it.
var errAlreadyCommitted = errors.New("already committed")

// errNoChanges marks an item that changed no files: a spec commit passes over it too.
var errNoChanges = errors.New("no changes")

// Commit commits the files a finished item changed, and only those. It is the owner's
// command: the Lead never commits. The item must be VERIFIED or CHECKED. The checkout,
// the index entries of other files and the owner's other changes stay as they are, and
// nothing is pushed, amended or switched.
func (e *Engine) Commit(ctx context.Context, item, message string, dryRun bool) (*CommitResult, error) {
	res, err := e.commitItem(ctx, item, message, dryRun, nil)
	if err != nil {
		e.TraceItem(item, trace.Line{Kind: trace.KindGit, Event: "refused", Error: true, Text: trace.Text(err.Error())})
	}
	return res, err
}

// ownFiles are the files an item changed: base tree to finish tree, SHIP's worktrees aside.
func ownFiles(ctx context.Context, h *handle, s *State) ([]string, error) {
	if s.LastFinish == nil || s.LastFinish.Tree == "" || s.BaseTree == "" {
		return nil, nil
	}
	paths, err := h.repo().ChangedPaths(ctx, s.BaseTree, s.LastFinish.Tree)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, p := range paths {
		if !strings.HasPrefix(p, ".ship/wt/") {
			files = append(files, p)
		}
	}
	return files, nil
}

// treeEntries maps each path to "mode blob" in rev (absent when rev doesn't have it).
func treeEntries(ctx context.Context, root, rev string, files []string) (map[string]string, error) {
	out := map[string]string{}
	for len(files) > 0 {
		n := min(len(files), 200)
		args := append([]string{"ls-tree", "-r", "-z", rev, "--"}, files[:n]...)
		raw, err := gitCmd(ctx, root, args...)
		if err != nil {
			return nil, err
		}
		for _, rec := range strings.Split(raw, "\x00") {
			meta, path, ok := strings.Cut(rec, "\t")
			if !ok {
				continue
			}
			if f := strings.Fields(meta); len(f) == 3 {
				out[path] = f[0] + " " + f[2]
			}
		}
		files = files[n:]
	}
	return out, nil
}

// stCommitted reports whether a finished owner_commit of the item's last finish is in
// HEAD's history.
func stCommitted(ctx context.Context, st *State) bool {
	for _, id := range st.EffectOrder {
		ef := st.Effects[id]
		if ef == nil || ef.Op != "owner_commit" || !ef.Done || ef.Error != "" || ef.Result["commit"] == "" {
			continue
		}
		if st.LastFinish != nil && ef.Seq < st.LastFinish.Seq {
			continue
		}
		if _, err := gitCmd(ctx, st.Root, "merge-base", "--is-ancestor", ef.Result["commit"], "HEAD"); err == nil {
			return true
		}
	}
	return false
}

func finished(st *State) bool { return st.Status == StVerified || st.Status == StChecked }

// commitItem is Commit. pending are earlier items of the same spec that a dry run
// pretends to have committed already.
func (e *Engine) commitItem(ctx context.Context, item, message string, dryRun bool, pending []*State) (*CommitResult, error) {
	if e.Actor != "user" {
		return nil, errCommitByUser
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
		cmd, why := e.reviewOffer(ctx, item)
		if cmd == "" {
			return nil, fmt.Errorf("%s waits for your review, and it can't be accepted now: %s. Have the agent run ship_finish again first", item, why)
		}
		return nil, fmt.Errorf("%s is waiting for your review: accept it (%s) before committing", item, cmd)
	default:
		return nil, fmt.Errorf("%s is %s, not finished: only a VERIFIED or CHECKED item is committed", item, s.Status)
	}
	if s.Mode != "build" && s.Mode != "debug" {
		return nil, fmt.Errorf("%s is a %s item: it has no changes to commit", item, s.Mode)
	}
	if s.LastFinish == nil || s.LastFinish.Snapshot == "" || s.LastFinish.Tree == "" {
		return nil, fmt.Errorf("%s has no recorded finish to commit from", item)
	}
	files, err := ownFiles(ctx, h, s)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("%w: %s changed no files, so there is nothing to commit", errNoChanges, item)
	}
	before, err := refTip(ctx, s.Root, "HEAD") // "" on an unborn branch
	if err != nil {
		return nil, fmt.Errorf("your branch can't be read: %w. Nothing was committed", err)
	}
	finish, err := treeEntries(ctx, s.Root, s.LastFinish.Tree, files)
	if err != nil {
		return nil, err
	}
	head := map[string]string{}
	if before != "" {
		if head, err = treeEntries(ctx, s.Root, before, files); err != nil {
			return nil, fmt.Errorf("your last commit can't be read: %w. Nothing was committed", err)
		}
	}
	atFinish := before != ""
	for _, f := range files {
		if head[f] != finish[f] {
			atFinish = false
			break
		}
	}
	if atFinish || stCommitted(ctx, s) {
		return nil, fmt.Errorf("%w: %s's files are already committed (HEAD is %s); nothing to do", errAlreadyCommitted, item, shortID(before))
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	var siblings []*State
	if s.Spec != "" && s.SpecRole == "part" {
		for _, st := range e.projectStates(h.pid) {
			if st.Item != s.Item && st.Spec == s.Spec && st.SpecRole == "part" && finished(st) {
				siblings = append(siblings, st)
			}
		}
	}
	var ownErr error
	owned := func(st *State) map[string]bool {
		m := map[string]bool{}
		fs, err := ownFiles(ctx, h, st)
		if err != nil && ownErr == nil {
			ownErr = fmt.Errorf("the files of %s can't be read: %w. Nothing was committed", st.Item, err)
		}
		for _, f := range fs {
			m[f] = true
		}
		return m
	}
	// Drift: an own file that no longer matches the finish tree, unless a later part of
	// the same spec also owns it (that part edited it on top, as planned).
	cur, err := treeEntries(ctx, s.Root, snap.Tree, files)
	if err != nil {
		return nil, err
	}
	laterOwns := map[string]bool{}
	for _, st := range siblings {
		if st.Created.After(s.Created) {
			for f := range owned(st) {
				laterOwns[f] = true
			}
		}
	}
	var drift []string
	for _, f := range files {
		if cur[f] != finish[f] && !laterOwns[f] {
			drift = append(drift, f)
		}
	}
	if len(drift) > 0 {
		return nil, fmt.Errorf("the checkout changed since %s finished (%s). Nothing was committed. Put those files back, or start a new item for them", item, listFiles(drift, 8))
	}
	// Base: HEAD must still hold what the item started from, or what it finished with.
	base, err := treeEntries(ctx, s.Root, s.BaseTree, files)
	if err != nil {
		return nil, err
	}
	earlierOwner := map[string]string{}
	for _, st := range siblings {
		if st.Created.Before(s.Created) && !stCommitted(ctx, st) {
			for f := range owned(st) {
				earlierOwner[f] = st.Item
			}
		}
	}
	pend := map[string]bool{}
	for _, st := range pending {
		for f := range owned(st) {
			pend[f] = true
		}
	}
	if ownErr != nil {
		return nil, ownErr
	}
	for _, f := range files {
		if head[f] == base[f] || head[f] == finish[f] || pend[f] {
			continue
		}
		if it := earlierOwner[f]; it != "" {
			return nil, fmt.Errorf("%s changes %s on top of %s, which is not committed yet: commit the earlier part first (or run ship commit --spec). Nothing was committed", item, f, it)
		}
		return nil, fmt.Errorf("HEAD changed %s since %s started, so the item's version can't be committed on top of it. Nothing was committed", f, item)
	}
	if strings.TrimSpace(message) == "" {
		message = DraftCommitMessage(s)
	}
	res := &CommitResult{Item: item, Files: files, Message: message, DryRun: dryRun}
	if dryRun {
		return res, nil
	}
	// An unborn branch (no commit yet) gets the item's files as its first commit.
	out, err := h.effect("owner_commit", map[string]string{"from": before, "branch": "HEAD", "files": strings.Join(files, "\n")}, func() (map[string]string, error) {
		c, err := commitFromTree(ctx, s.Root, nil, before, message, files, finish)
		if err != nil {
			return nil, err
		}
		return map[string]string{"commit": c}, nil
	})
	if err != nil {
		return nil, fmt.Errorf("the commit did not complete: %w. Nothing was committed and your checkout is untouched; fix the cause (your git identity) and run it again", err)
	}
	res.Commit = out["commit"]
	dropTrees(ctx, s.Root, item)
	return res, nil
}

// commitFromTree commits HEAD's tree with the given files replaced by their finish-tree
// versions, through a temporary index, on top of from. The working tree is never
// touched; afterwards the real index is reset to the new commit for those files. who is the
// committer's environment (nil: the owner's own git identity, which must then exist).
func commitFromTree(ctx context.Context, root string, who []string, from, message string, files []string, finish map[string]string) (string, error) {
	commit, lost, err := buildReadable(ctx, root, who, from, message, files, finish)
	if err != nil {
		return "", err
	}
	if len(lost) > 0 {
		return "", lostFiles(lost)
	}
	subject, _, _ := strings.Cut(strings.TrimSpace(message), "\n")
	// from "" (an unborn branch): the empty old value makes update-ref refuse if a commit
	// appeared meanwhile.
	if _, err := gitCmdEnv(ctx, root, nil, "update-ref", "-m", "commit: "+subject, "HEAD", commit, from); err != nil {
		return "", err
	}
	// Make the real index agree with the new HEAD for these files. The commit already
	// exists, so a failure here only leaves a stale index entry.
	for len(files) > 0 {
		n := min(len(files), 200)
		if _, err := gitCmdEnv(ctx, root, nil, append([]string{"reset", "-q", commit, "--"}, files[:n]...)...); err != nil {
			break
		}
		files = files[n:]
	}
	return commit, nil
}

// buildCommit writes the commit object (from's tree with the files at their finish-tree
// versions) in a temporary index. No ref, index or file changes. An empty from (a
// repository with no commit yet) starts from the empty tree and makes a root commit.
func buildCommit(ctx context.Context, root string, who []string, from, message string, files []string, finish map[string]string) (string, error) {
	tree, err := buildTree(ctx, root, from, files, finish)
	if err != nil {
		return "", err
	}
	args := []string{"commit-tree", "-m", message, tree}
	if from != "" {
		args = append(args, "-p", from)
	}
	out, err := gitCmdEnv(ctx, root, who, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// buildTree writes from's tree ("" is the empty tree) with files at the versions in finish.
func buildTree(ctx context.Context, root, from string, files []string, finish map[string]string) (string, error) {
	dir, err := os.MkdirTemp("", "ship-commit-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(dir, "index")}
	readTree := []string{"read-tree", from}
	if from == "" {
		readTree = []string{"read-tree", "--empty"}
	}
	if _, err := gitCmdEnv(ctx, root, env, readTree...); err != nil {
		return "", err
	}
	var add, del []string
	for _, f := range files {
		if ent := finish[f]; ent != "" {
			mode, blob, _ := strings.Cut(ent, " ")
			add = append(add, "--cacheinfo", mode+","+blob+","+f)
		} else {
			del = append(del, f)
		}
	}
	for len(add) > 0 {
		n := min(len(add), 300)
		if _, err := gitCmdEnv(ctx, root, env, append([]string{"update-index", "--add"}, add[:n]...)...); err != nil {
			return "", err
		}
		add = add[n:]
	}
	for len(del) > 0 {
		n := min(len(del), 200)
		if _, err := gitCmdEnv(ctx, root, env, append([]string{"update-index", "--force-remove", "--"}, del[:n]...)...); err != nil {
			return "", err
		}
		del = del[n:]
	}
	tree, err := gitCmdEnv(ctx, root, env, "write-tree")
	return strings.TrimSpace(tree), err
}

var reNotSlug = regexp.MustCompile(`[^a-z0-9]+`)

// runCommits lists, oldest first, the commits on branch with this run's (and part's) trailer.
// A branch git can't read is an error, never "no commits".
func (h *handle) runCommits(ctx context.Context, branch, run, part string) ([]string, error) {
	if tip, err := refTip(ctx, h.st.Root, "refs/heads/"+branch); err != nil || tip == "" {
		return nil, err
	}
	args := []string{"log", "--reverse", "--format=%H", "--all-match", "--grep=^Ship-Run: " + run + "$"}
	if part != "" {
		args = append(args, "--grep=^Ship-Part: "+part+"$")
	}
	out, err := gitRead(ctx, h.st.Root, append(args, "refs/heads/"+branch)...)
	if err != nil {
		return nil, newUnreadable("the history of "+branch, err)
	}
	return strings.Fields(out), nil
}

// shipBranch is ship/<spec file name>, with the run's last six characters added when that
// branch holds another run's work, or can't be read. A run keeps the branch its earlier
// parts were committed to.
func (h *handle) shipBranch(ctx context.Context) string {
	for _, st := range h.e.specViewOf(h.st.Project, h.st.Spec).parts {
		if bc := st.BranchCommit; bc != nil && bc.Run == h.st.run() && bc.Commit != "" {
			return bc.Branch
		}
	}
	name := path.Base(h.st.Spec)
	slug := strings.Trim(reNotSlug.ReplaceAllString(strings.ToLower(strings.TrimSuffix(name, path.Ext(name))), "-"), "-")
	if slug == "" {
		slug = "spec"
	}
	branch, run := "ship/"+slug, h.st.run()
	tip, err := refTip(ctx, h.st.Root, "refs/heads/"+branch)
	mine, merr := h.runCommits(ctx, branch, run, "")
	if err != nil || merr != nil || tip != "" && len(mine) == 0 {
		branch += "-" + run[max(0, len(run)-6):]
	}
	return branch
}

// commitToBranch commits the finished part's files on top of the branch tip (the checkout's
// HEAD for the run's first part). It only moves refs/heads/<branch>; a rerun finds the
// part's commit by its Ship-Run and Ship-Part trailers.
func (h *handle) commitToBranch(ctx context.Context, branch, msg string) (string, error) {
	c, err := h.commitToBranch0(ctx, branch, msg)
	if err != nil {
		l := h.traceLine(trace.KindGit, "refused")
		l.Error, l.Text = true, trace.Text(branch+": "+err.Error())
		h.trace(l)
	}
	return c, err
}

func (h *handle) commitToBranch0(ctx context.Context, branch, msg string) (string, error) {
	s, run, part := h.st, h.st.run(), h.st.SpecPart
	tip, err := refTip(ctx, s.Root, "refs/heads/"+branch)
	if err != nil {
		return "", err
	}
	mine, err := h.runCommits(ctx, branch, run, "")
	if err != nil {
		return "", err
	}
	if part == "" || tip != "" && len(mine) == 0 {
		return "", fmt.Errorf("%s is not a spec part, or %s belongs to another run (use shipBranch)", s.Item, branch)
	}
	// On a repository with no commit yet, HEAD is "" and the run's first part becomes the
	// root commit of the branch (Base "").
	parent, base := tip, ""
	if len(mine) > 0 {
		ps, err := gitRead(ctx, s.Root, "rev-list", "--parents", "-n", "1", mine[0])
		if err != nil {
			return "", newUnreadable(branch, err)
		}
		if f := strings.Fields(ps); len(f) > 1 {
			base = f[1]
		}
	} else {
		if base, err = refTip(ctx, s.Root, "HEAD"); err != nil {
			return "", fmt.Errorf("your branch can't be read: %w", err)
		}
		parent = base
	}
	done, err := h.runCommits(ctx, branch, run, part)
	if err != nil {
		return "", err
	}
	if len(done) > 0 {
		commit := done[len(done)-1]
		if bc := s.BranchCommit; bc != nil && bc.Commit == commit {
			return commit, nil
		}
		return commit, h.append("branch_commit", "", BranchCommit{Branch: branch, Commit: commit, Base: base, Part: part, Run: run})
	}
	files, extra, left, finish, err := h.partFiles(ctx, parent)
	if err != nil {
		return "", err
	}
	if len(files) == 0 { // the branch already has everything this part finished with
		return "", h.append("branch_commit", "", BranchCommit{Branch: branch, Base: base, Part: part, Run: run, None: true, Left: left})
	}
	if strings.TrimSpace(msg) == "" {
		msg = DraftCommitMessage(s)
	}
	out, err := h.effect("branch_commit", map[string]string{"branch": branch, "from": parent, "files": strings.Join(files, "\n")}, func() (map[string]string, error) {
		c, lost, err := buildReadable(ctx, s.Root, commitIdentity(ctx, s.Root), parent, partMessage(s, msg), files, finish)
		if err != nil {
			return nil, err
		}
		if len(lost) > 0 {
			return nil, lostFiles(lost)
		}
		_, err = gitCmd(ctx, s.Root, "update-ref", "-m", "ship: part "+part, "refs/heads/"+branch, c, tip)
		return map[string]string{"commit": c}, err
	})
	if err != nil {
		return "", fmt.Errorf("the commit to %s did not complete: %w. Nothing on your checkout changed", branch, err)
	}
	commit := out["commit"]
	return commit, h.append("branch_commit", "", BranchCommit{Branch: branch, Commit: commit, Base: base, Part: part, Run: run, Left: left, Extra: extra})
}

func lostFiles(files []string) error {
	return fmt.Errorf("the recorded version of %s is damaged in git and your checkout no longer has it", listFiles(files, 6))
}

// partMessage is a part commit's message: its subject names the part, and the trailers tie
// the commit to its run and part.
func partMessage(s *State, msg string) string {
	if !strings.HasPrefix(msg, s.SpecPart+":") {
		subject, rest, _ := strings.Cut(msg, "\n")
		msg = clip(s.SpecPart+": "+subject, 72) + "\n" + rest
	}
	return strings.TrimRight(msg, "\n") + "\n\nShip-Run: " + s.run() + "\nShip-Part: " + s.SpecPart + "\n"
}

// partFiles works out the part's commit against the branch it goes on: files are
// those that differ from parent and that the part's tasks may write, also when they were
// already there before the item started, or that the part changed (extra names the ones no
// task may write, such as a setup command's output). Other files that differ are returned as
// left, once per run, to be named and never committed. finish holds the entries of the
// part's finish tree.
func (h *handle) partFiles(ctx context.Context, parent string) (files, extra, left []string, finish map[string]string, err error) {
	s := h.st
	if s.LastFinish == nil || s.LastFinish.Tree == "" {
		return nil, nil, nil, nil, fmt.Errorf("%s has no recorded finish to commit from", s.Item)
	}
	if finish, err = treeBlobs(ctx, s.Root, s.LastFinish.Tree); err != nil {
		if cur, herr := h.e.healCheckout(ctx, s.Root, h.runCharter(ctx)); herr != nil || cur != s.LastFinish.Tree {
			return nil, nil, nil, nil, fmt.Errorf("the record of the files %s finished with was lost, and your checkout has changed since: %w. Finish it again", s.SpecPart, err)
		}
		if finish, err = treeBlobs(ctx, s.Root, s.LastFinish.Tree); err != nil {
			return nil, nil, nil, nil, err
		}
	}
	was := map[string]string{}
	if parent != "" {
		if was, err = treeBlobs(ctx, s.Root, parent); err != nil {
			return nil, nil, nil, nil, err
		}
	}
	own, err := ownFiles(ctx, h, s)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	// A part committed late never puts back what a later part of the run already committed.
	skip, named := map[string]bool{}, map[string]bool{}
	for _, st := range h.e.specViewOf(s.Project, s.Spec).parts {
		bc := st.BranchCommit
		if st.Item == s.Item || bc == nil || bc.Run != s.run() {
			continue
		}
		for _, f := range bc.Left {
			named[f] = true
		}
		if bc.Commit != "" && st.Created.After(s.Created) {
			out, err := gitCmd(ctx, s.Root, "diff-tree", "-r", "--root", "--no-commit-id", "--name-only", "-z", bc.Commit)
			if err != nil {
				return nil, nil, nil, nil, newUnreadable(bc.Branch, err)
			}
			for _, f := range strings.Split(out, "\x00") {
				skip[f] = true
			}
		}
	}
	for _, m := range []map[string]string{finish, was} {
		for f := range m {
			if finish[f] == was[f] || skip[f] || strings.HasPrefix(f, ".ship/wt/") {
				continue
			}
			skip[f] = true
			switch {
			case writerOf(s.Tasks, f) != "":
				files = append(files, f)
			case slices.Contains(own, f):
				files = append(files, f)
				if len(s.Tasks) > 0 && !shipOwnFile(f) {
					extra = append(extra, f)
				}
			case len(s.Tasks) > 0 && !named[f] && !shipOwnFile(f) && f != s.Spec:
				left = append(left, f)
			}
		}
	}
	slices.Sort(files)
	slices.Sort(extra)
	slices.Sort(left)
	return files, extra, left, finish, nil
}

// shipOwnFile names files SHIP itself writes in a project: they are never worth a mention.
func shipOwnFile(f string) bool {
	return strings.HasPrefix(f, ".ship/") || strings.HasPrefix(f, ".agents/") || strings.HasPrefix(f, "docs/ship/")
}

// ---------- ship commit --spec ----------

// SpecCommitPart is one part's outcome in a spec commit.
type SpecCommitPart struct {
	Part, Item string
	Result     *CommitResult
	Note       string // already committed / not finished
}

// SpecCommitResult is what `ship commit --spec` did (or would do).
type SpecCommitResult struct {
	Spec   string
	DryRun bool
	Parts  []SpecCommitPart
	// Landed says the branch was fast-forwarded to the run's ship/<spec> branch
	// instead of committing the parts anew; Note explains a fallback to new commits.
	Landed, Note string
}

// Committed counts the commits made (or that would be made).
func (r *SpecCommitResult) Committed() int {
	if r.Landed != "" {
		return 0
	}
	n := 0
	for _, p := range r.Parts {
		if p.Result != nil {
			n++
		}
	}
	return n
}

// Render formats one block per part.
func (r *SpecCommitResult) Render() string {
	var b strings.Builder
	if r.Landed != "" {
		return r.Landed + "\n"
	}
	if r.Note != "" {
		b.WriteString(r.Note + "\n\n")
	}
	for _, p := range r.Parts {
		fmt.Fprintf(&b, "Part %s (%s):\n", p.Part, p.Item)
		if p.Result != nil {
			b.WriteString(p.Result.Render())
		} else {
			b.WriteString(p.Note + "\n")
		}
		b.WriteString("\n")
	}
	switch {
	case len(r.Parts) == 0:
		fmt.Fprintf(&b, "%s has no parts to commit yet.\n", r.Spec)
	case r.Committed() == 0:
		b.WriteString("Nothing to commit: every finished part is already committed.\n")
	case r.DryRun:
		fmt.Fprintf(&b, "Would make %d commit(s). Nothing was changed.\n", r.Committed())
	}
	return b.String()
}

// CommitSpec commits every VERIFIED or CHECKED part of a spec that is not committed yet,
// in plan order, one commit each with its drafted message. It stops at the first
// refusal and returns what it did before it, together with the refusal as the error.
func (e *Engine) CommitSpec(ctx context.Context, project, path string, dryRun bool) (*SpecCommitResult, error) {
	res, err := e.commitSpec(ctx, project, path, dryRun)
	if err != nil {
		e.TraceCall("", project, trace.Line{Kind: trace.KindGit, Event: "refused", Spec: path, Error: true, Text: trace.Text(err.Error())})
	} else if text := res.landing(); text != "" { // 0.3.10
		e.TraceCall("", project, trace.Line{Kind: trace.KindGit, Event: "landed", Spec: path, Text: trace.Text(text)})
	}
	return res, err
}

// landing says what a spec commit changed in git ("" = nothing).
func (r *SpecCommitResult) landing() string {
	switch {
	case r.DryRun || strings.HasPrefix(r.Landed, alreadyLanded):
		return ""
	case r.Landed != "":
		return r.Landed
	}
	var ids []string
	for _, p := range r.Parts {
		if p.Result != nil {
			ids = append(ids, p.Part)
		}
	}
	if len(ids) == 0 {
		return ""
	}
	return "committed " + joinAnd(ids) + " anew"
}

var errCommitByUser = errors.New("ship commit is run by the user in their own terminal; a command typed with ! in Claude Code counts as the agent's")

const alreadyLanded = "Already landed: "

func (e *Engine) commitSpec(ctx context.Context, project, path string, dryRun bool) (*SpecCommitResult, error) {
	if e.Actor != "user" {
		return nil, errCommitByUser
	}
	root, pid, _, err := e.ensureProject(ctx, project, false)
	if err != nil {
		return nil, err
	}
	rel, _, err := resolveSpecFile(root, path)
	if err != nil {
		return nil, err
	}
	v := e.specViewOf(pid, rel)
	if v.planned == nil {
		return nil, fmt.Errorf("%s has no finished plan yet; there is nothing to commit", rel)
	}
	res := &SpecCommitResult{Spec: rel, DryRun: dryRun}
	if landed, note, err := e.landBranch(ctx, root, v, dryRun); err != nil {
		return nil, err
	} else if landed != "" {
		res.Landed = landed
		return res, nil
	} else {
		res.Note = note
	}
	var pending []*State
	for _, p := range v.planned.SpecPlan.Parts {
		st := v.parts[p.ID]
		if st == nil {
			continue
		}
		part := SpecCommitPart{Part: p.ID, Item: st.Item}
		if !finished(st) {
			part.Note = fmt.Sprintf("%s is %s: not committed.", st.Item, st.Status)
			if !Terminal(st.Status) {
				part.Note = "Not committed. " + v.openPart(p.ID) + "."
			}
			res.Parts = append(res.Parts, part)
			continue
		}
		cr, err := e.commitItem(ctx, st.Item, "", dryRun, pending)
		switch {
		case errors.Is(err, errAlreadyCommitted):
			part.Note = "Already committed."
		case errors.Is(err, errNoChanges):
			part.Note = "No changes to commit."
		case err != nil:
			part.Note = "Refused: " + err.Error()
			res.Parts = append(res.Parts, part)
			return res, fmt.Errorf("part %s (%s) was not committed: %w", p.ID, st.Item, err)
		default:
			part.Result = cr
			if dryRun {
				pending = append(pending, st)
			}
		}
		res.Parts = append(res.Parts, part)
	}
	return res, nil
}

// ---------- landing a ship/<spec> branch ----------

// openPart says why a started part can't be landed yet, and what the owner does about it.
func (v *specView) openPart(id string) string {
	st := v.parts[id]
	if st.Status != StReadyForReview {
		return fmt.Sprintf("%s is not finished (%s is %s): say continue to the agent", id, st.Item, st.Status)
	}
	cmd, why := v.e.reviewOffer(context.Background(), st.Item)
	if cmd == "" {
		return fmt.Sprintf("%s waits for your review, but can't be accepted as it is (%s): say continue to the agent", id, why)
	}
	return fmt.Sprintf("%s waits for your review: accept it with %s", id, cmd)
}

// landBranch fast-forwards the checked-out branch to the run's ship/<spec> branch when
// that is exactly what the owner has: HEAD is still where the run's first part commit
// started (or the branch has no commit yet), and every file the run committed is on disk
// as the branch has it. The branch ref moves (old value checked) and the index entries of
// those files follow; the working tree is never written. It returns "" with a note when
// the run has no branch or the fast path doesn't apply, so the parts are committed anew.
func (e *Engine) landBranch(ctx context.Context, root string, v *specView, dryRun bool) (landed, note string, err error) {
	var bc *BranchCommit
	base := ""
	var items, uncommitted, open []string
	run := v.planned.run()
	for _, p := range v.planned.SpecPlan.Parts {
		st := v.parts[p.ID]
		if st == nil || st.run() != run {
			continue
		}
		if finished(st) {
			items = append(items, st.Item)
		} else if !Terminal(st.Status) {
			open = append(open, v.openPart(p.ID))
		}
		if st.BranchCommit == nil && finished(st) {
			uncommitted = append(uncommitted, p.ID)
		}
		if st.BranchCommit == nil || st.BranchCommit.Run != run || st.BranchCommit.Commit == "" {
			continue
		}
		if bc == nil {
			base = st.BranchCommit.Base
		}
		bc = st.BranchCommit
	}
	if bc == nil {
		return "", "", nil
	}
	if len(uncommitted) > 0 {
		return "", "", fmt.Errorf("%s finished but has no commit on %s yet. Nothing was changed. Say continue to the agent (ship_next commits it), then run this again", joinAnd(uncommitted), bc.Branch)
	}
	// The files of an open part are in the checkout and not on the branch, so comparing
	// them would blame the files instead of naming the part.
	if len(open) > 0 {
		return "", "", fmt.Errorf("%s can't be landed yet. Nothing was changed. %s. Then run this again", bc.Branch, strings.Join(open, ". "))
	}
	// A git error never reads as an empty answer here. It stops the landing.
	stop := func(err error) (string, string, error) {
		return "", "", fmt.Errorf("%w. Nothing was changed. Say continue to the agent: ship_next repairs %s from SHIP's records. Then run this again", err, bc.Branch)
	}
	tip, err := refTip(ctx, root, "refs/heads/"+bc.Branch)
	if err != nil {
		return stop(err)
	}
	if tip == "" {
		return "", fmt.Sprintf("The branch %s is gone, so the parts are committed anew.", bc.Branch), nil
	}
	if err := checkHistory(ctx, root, tip, base, bc.Branch); err != nil {
		return stop(err)
	}
	head, err := refTip(ctx, root, "HEAD")
	if err != nil {
		return stop(err)
	}
	headRef, err := gitRead(ctx, root, "symbolic-ref", "-q", "HEAD")
	var ge *gitError
	if err != nil && !(errors.As(err, &ge) && ge.Code == 1) { // 1: a detached HEAD
		return stop(err)
	}
	switch {
	case head == tip:
		dropTrees(ctx, root, items...)
		return fmt.Sprintf(alreadyLanded+"%s is at %s (%s).", strings.TrimPrefix(headRef, "refs/heads/"), bc.Branch, shortID(tip)), "", nil
	case headRef == "":
		return "", "HEAD is detached, so the parts are committed anew instead of moving a branch to " + bc.Branch + ".", nil
	case head != base:
		return "", fmt.Sprintf("Your branch moved since the run started (it was %s), so the parts are committed anew on top of it instead of moving it to %s.", cmp.Or(shortID(base), "unborn"), bc.Branch), nil
	}
	list := []string{"ls-tree", "-r", "--name-only", "-z", tip}
	if base != "" {
		list = []string{"diff", "--name-only", "-z", "--no-renames", base, tip}
	}
	raw, err := gitCmd(ctx, root, list...)
	if err != nil {
		return stop(newUnreadable(bc.Branch, err))
	}
	files := strings.FieldsFunc(raw, func(r rune) bool { return r == 0 })
	want, err := treeEntries(ctx, root, tip, files)
	if err != nil {
		return stop(newUnreadable(bc.Branch, err))
	}
	var differ []string
	for _, f := range files {
		onDisk, err := hashFile(ctx, root, f, false)
		if err != nil {
			return stop(err)
		}
		if blobOf(want[f]) != onDisk && !e.tickedPlan(v.planned, f) {
			differ = append(differ, f)
		}
	}
	if len(differ) > 0 {
		return "", "", fmt.Errorf("%s differs from %s in %s, so it can't be landed as is. Nothing was changed. Put those files back (or commit them yourself), then run it again", "your checkout", bc.Branch, listFiles(differ, 8))
	}
	name := strings.TrimPrefix(headRef, "refs/heads/")
	span := tip
	if base != "" {
		span = base + ".." + tip
	}
	n, err := gitRead(ctx, root, "rev-list", "--count", span)
	if err != nil {
		return stop(newUnreadable(bc.Branch, err))
	}
	if dryRun {
		return fmt.Sprintf("Would move %s to %s (%s, %s commit(s)); your files already match it. Nothing was changed.", name, bc.Branch, shortID(tip), n), "", nil
	}
	if _, err := gitCmd(ctx, root, "update-ref", "-m", "ship: land "+bc.Branch, headRef, tip, base); err != nil {
		return "", "", fmt.Errorf("moving %s to %s failed: %w. Nothing was changed", name, bc.Branch, err)
	}
	for len(files) > 0 {
		k := min(len(files), 200)
		if _, err := gitCmd(ctx, root, append([]string{"reset", "-q", tip, "--"}, files[:k]...)...); err != nil {
			break // the ref moved; a stale index entry only shows as a staged change
		}
		files = files[k:]
	}
	dropTrees(ctx, root, items...)
	return fmt.Sprintf("Landed: %s now points at %s (%s, %s commit(s)), the same commits as the branch. Your files were not touched.", name, bc.Branch, shortID(tip), n), "", nil
}
