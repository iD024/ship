// Package worktree runs the git operations behind SHIP's parallel Builders: a base
// commit built from the current snapshot, one worktree per task under .ship/wt/, task
// commits, the integration merge, and applying the integrated change back to the
// owner's checkout. Every git call has a deadline, no stdin, no prompts, no pager and
// its own process group, which is killed when the deadline passes.
//
// The owner's branch, index and working tree are never changed, except by Apply, which
// writes the integrated diff to the working tree only (no commit, no staging).
package worktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/policy"
)

// ExcludeLine keeps SHIP's worktrees out of the owner's git status and snapshots.
const ExcludeLine = ".ship/wt/"

// RunsExcludeLine keeps `ship conduct`'s run logs (.ship/runs/<run>/conduct.log) out of
// snapshots: a log written during a review would otherwise change the code under review.
const RunsExcludeLine = ".ship/runs/"

// Identity of commits SHIP makes.
const (
	BaseAuthor    = "SHIP"
	BuilderAuthor = "SHIP builder"
	Email         = "ship@noreply.invalid"
)

// ErrTimeout is returned when a git call outlives its deadline and is killed.
var ErrTimeout = errors.New("git timed out and was stopped")

// LockedError reports a git index lock SHIP found and left alone.
type LockedError struct{ Path string }

func (e *LockedError) Error() string {
	return "git index is locked (" + e.Path + "): another git process is running, or one died and left the lock. SHIP never deletes it; remove it yourself once no git process is running"
}

// Repo is the owner's repository.
type Repo struct {
	Root         string
	GitBin       string        // default "git"
	Timeout      time.Duration // default 60s
	MergeTimeout time.Duration // default 120s
}

func (r Repo) bin() string {
	if r.GitBin != "" {
		return r.GitBin
	}
	return "git"
}

func (r Repo) timeout(t time.Duration) time.Duration {
	if t > 0 {
		return t
	}
	if r.Timeout > 0 {
		return r.Timeout
	}
	return 60 * time.Second
}

func (r Repo) mergeTimeout() time.Duration {
	if r.MergeTimeout > 0 {
		return r.MergeTimeout
	}
	return 120 * time.Second
}

var baseEnv = []string{"GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "GIT_PAGER=cat", "PAGER=cat", "LC_ALL=C", "GIT_ASKPASS=", "SSH_ASKPASS=", "GIT_MERGE_AUTOEDIT=no"}

func identity(name string) []string {
	return []string{"GIT_AUTHOR_NAME=" + name, "GIT_AUTHOR_EMAIL=" + Email, "GIT_COMMITTER_NAME=" + name, "GIT_COMMITTER_EMAIL=" + Email}
}

// run executes git in dir and returns its stdout. A non-zero exit is an error carrying
// stderr; a deadline kills the whole process group.
func (r Repo) run(ctx context.Context, dir string, timeout time.Duration, env []string, stdin []byte, args ...string) ([]byte, error) {
	full := append([]string{"-c", "core.pager=cat", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)
	c := exec.Command(r.bin(), full...)
	c.Dir = dir
	c.Env = append(append(os.Environ(), baseEnv...), env...)
	if stdin != nil {
		c.Stdin = bytes.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := c.Start(); err != nil {
		return nil, fmt.Errorf("git %s: %v", strings.Join(args, " "), err)
	}
	pgid := c.Process.Pid
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	timer := time.NewTimer(r.timeout(timeout))
	defer timer.Stop()
	var err error
	select {
	case err = <-done:
	case <-timer.C:
		killGroup(pgid)
		<-done
		return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), ErrTimeout)
	case <-ctx.Done():
		killGroup(pgid)
		<-done
		return nil, ctx.Err()
	}
	// Nothing git started may outlive it.
	if len(fsx.GroupMembers(pgid)) > 0 {
		killGroup(pgid)
	}
	if err != nil {
		return out.Bytes(), &ExitError{Args: args, Err: err, Stderr: strings.TrimSpace(errb.String())}
	}
	return out.Bytes(), nil
}

// ExitError is a git call that ran and failed.
type ExitError struct {
	Args   []string
	Err    error
	Stderr string
}

func (e *ExitError) Error() string {
	return fmt.Sprintf("git %s: %v: %s", strings.Join(e.Args, " "), e.Err, e.Stderr)
}

func killGroup(pgid int) {
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	for i := 0; i < 80 && len(fsx.GroupMembers(pgid)) > 0; i++ {
		time.Sleep(25 * time.Millisecond)
	}
}

// git runs git and returns trimmed stdout.
func (r Repo) git(ctx context.Context, dir string, timeout time.Duration, env []string, args ...string) (string, error) {
	out, err := r.run(ctx, dir, timeout, env, nil, args...)
	return strings.TrimRight(string(out), "\n"), err
}

// EnsureExclude adds ExcludeLine and RunsExcludeLine to the repository's info/exclude once.
func (r Repo) EnsureExclude(ctx context.Context) error {
	common, err := r.git(ctx, r.Root, 0, nil, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	p := filepath.Join(common, "info", "exclude")
	b, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	have := strings.Split(string(b), "\n")
	var add string
	for _, want := range []string{ExcludeLine, RunsExcludeLine} {
		if !slices.ContainsFunc(have, func(l string) bool { return strings.TrimSpace(l) == want }) {
			add += want + "\n"
		}
	}
	if add == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	pre := ""
	if len(b) > 0 && !bytes.HasSuffix(b, []byte("\n")) {
		pre = "\n"
	}
	_, err = f.WriteString(pre + "# SHIP Builders' worktrees and run logs\n" + add)
	return errors.Join(err, f.Close())
}

// Base makes a commit of tree with parent (a commit or "HEAD"; none in an empty
// repository) without touching any branch, index or working tree.
func (r Repo) Base(ctx context.Context, tree, parent, msg string) (string, error) {
	args := []string{"commit-tree", tree, "-m", msg}
	if parent != "" {
		if p, _ := r.RefCommit(ctx, parent); p != "" {
			args = append(args, "-p", p)
		}
	}
	return r.git(ctx, r.Root, 0, identity(BaseAuthor), args...)
}

// SetRef points ref at commit.
func (r Repo) SetRef(ctx context.Context, ref, commit string) error {
	_, err := r.git(ctx, r.Root, 0, nil, "update-ref", ref, commit)
	return err
}

// DeleteRef removes ref; a missing ref is not an error.
func (r Repo) DeleteRef(ctx context.Context, ref string) error {
	if c, _ := r.RefCommit(ctx, ref); c == "" {
		return nil
	}
	_, err := r.git(ctx, r.Root, 0, nil, "update-ref", "-d", ref)
	return err
}

// RefCommit returns the commit a ref, branch or commit id names, or "" if none.
func (r Repo) RefCommit(ctx context.Context, ref string) (string, error) {
	out, err := r.git(ctx, r.Root, 0, nil, "rev-parse", "--verify", "-q", ref+"^{commit}")
	var ee *ExitError
	if errors.As(err, &ee) {
		return "", nil
	}
	return out, err
}

// CommitExists reports whether id names a commit in the repository.
func (r Repo) CommitExists(ctx context.Context, id string) (bool, error) {
	c, err := r.RefCommit(ctx, id)
	return c != "", err
}

func sameDir(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}

// WorktreeExists reports whether git lists a worktree at path and its directory exists.
func (r Repo) WorktreeExists(ctx context.Context, path string) (bool, error) {
	out, err := r.git(ctx, r.Root, 0, nil, "worktree", "list", "--porcelain")
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(path); err != nil {
		return false, nil
	}
	for _, l := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(l, "worktree "); ok && sameDir(p, path) {
			return true, nil
		}
	}
	return false, nil
}

// Add creates a worktree at path on branch, starting the branch at base unless it
// already exists (recovery reuses a committed branch). Directories in share that exist
// in the checkout are linked into the worktree so checks run without installing.
func (r Repo) Add(ctx context.Context, path, branch, base string, share []string) error {
	if ok, err := r.WorktreeExists(ctx, path); err != nil {
		return err
	} else if !ok {
		// A worktree deleted by hand leaves a stale entry that blocks re-adding.
		if _, err := r.git(ctx, r.Root, 0, nil, "worktree", "prune"); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if c, _ := r.RefCommit(ctx, "refs/heads/"+branch); c != "" {
			_, err = r.git(ctx, r.Root, 0, nil, "worktree", "add", "-q", path, branch)
		} else {
			_, err = r.git(ctx, r.Root, 0, nil, "worktree", "add", "-q", "-b", branch, path, base)
		}
		if err != nil {
			return err
		}
	}
	for _, d := range share {
		src := filepath.Join(r.Root, d)
		dst := filepath.Join(path, d)
		if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
			continue
		}
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.Symlink(src, dst); err != nil {
			return err
		}
	}
	return nil
}

func (r Repo) checkLock(ctx context.Context, dir string) error {
	gd, err := r.git(ctx, dir, 0, nil, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	lock := filepath.Join(gd, "index.lock")
	if _, err := os.Stat(lock); err == nil {
		return &LockedError{Path: lock}
	}
	return nil
}

// Commit commits everything changed in the worktree at path as the SHIP builder,
// leaving out the shared directories. It returns the branch's commit and whether a
// new commit was made.
func (r Repo) Commit(ctx context.Context, path, msg string, share []string) (string, bool, error) {
	if err := r.checkLock(ctx, path); err != nil {
		return "", false, err
	}
	args := []string{"add", "-A", "--", "."}
	for _, d := range share {
		args = append(args, ":(exclude)"+d)
	}
	// 0.3.5: untracked tool output stays out of the commit, as it stays out of snapshots.
	others, err := r.git(ctx, path, 0, nil, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return "", false, err
	}
	skip := policy.ToolArtifacts(path, strings.Split(others, "\x00"))
	if _, err := r.git(ctx, path, 0, nil, args...); err != nil {
		return "", false, err
	}
	for len(skip) > 0 {
		n := min(len(skip), 200)
		if _, err := r.git(ctx, path, 0, nil, append([]string{"--literal-pathspecs", "rm", "-q", "--cached", "--ignore-unmatch", "--"}, skip[:n]...)...); err != nil {
			return "", false, err
		}
		skip = skip[n:]
	}
	staged, err := r.git(ctx, path, 0, nil, "diff", "--cached", "--name-only")
	if err != nil {
		return "", false, err
	}
	if staged != "" {
		if _, err := r.git(ctx, path, 0, identity(BuilderAuthor), "commit", "-q", "--no-verify", "-m", msg); err != nil {
			return "", false, err
		}
	}
	head, err := r.git(ctx, path, 0, nil, "rev-parse", "HEAD")
	return head, staged != "", err
}

// Merge merges branches, in order, into the worktree at path with --no-ff. On a
// conflict it aborts, resets the worktree to where it started and returns the
// conflicting paths; the branches are kept. It returns the worktree's commit.
func (r Repo) Merge(ctx context.Context, path string, branches []string) (string, []string, error) {
	if err := r.checkLock(ctx, path); err != nil {
		return "", nil, err
	}
	start, err := r.git(ctx, path, 0, nil, "rev-parse", "HEAD")
	if err != nil {
		return "", nil, err
	}
	for _, b := range branches {
		_, err := r.git(ctx, path, r.mergeTimeout(), identity(BaseAuthor), "merge", "-q", "--no-ff", "--no-edit", "--no-verify", "-m", "SHIP integration: merge "+b, b)
		if err == nil {
			continue
		}
		var ee *ExitError
		if !errors.As(err, &ee) {
			r.git(ctx, path, 0, nil, "merge", "--abort")
			r.git(ctx, path, 0, nil, "reset", "-q", "--hard", start)
			return "", nil, err
		}
		conflicts, _ := r.git(ctx, path, 0, nil, "diff", "--name-only", "--diff-filter=U")
		r.git(ctx, path, 0, nil, "merge", "--abort")
		if _, rerr := r.git(ctx, path, 0, nil, "reset", "-q", "--hard", start); rerr != nil {
			return "", nil, rerr
		}
		var out []string
		for _, c := range strings.Split(conflicts, "\n") {
			if c != "" {
				out = append(out, c)
			}
		}
		if len(out) == 0 {
			return "", nil, err
		}
		return start, out, nil
	}
	head, err := r.git(ctx, path, 0, nil, "rev-parse", "HEAD")
	return head, nil, err
}

// ResetTo moves the worktree at path, and its branch, to commit.
func (r Repo) ResetTo(ctx context.Context, path, commit string) error {
	_, err := r.git(ctx, path, 0, nil, "reset", "-q", "--hard", commit)
	return err
}

// Diff returns a binary patch from one commit to another.
func (r Repo) Diff(ctx context.Context, from, to string) ([]byte, error) {
	return r.run(ctx, r.Root, 0, nil, nil, "diff", "--binary", "--full-index", "--no-color", "--no-ext-diff", from, to)
}

// ChangedPaths lists the paths changed from one commit to another, with renames split
// into a deletion and an addition.
func (r Repo) ChangedPaths(ctx context.Context, from, to string) ([]string, error) {
	out, err := r.git(ctx, r.Root, 0, nil, "diff", "--name-only", "--no-renames", from, to)
	if err != nil {
		return nil, err
	}
	var ps []string
	for _, p := range strings.Split(out, "\n") {
		if p != "" {
			ps = append(ps, p)
		}
	}
	return ps, nil
}

// ApplyCheck reports whether patch applies cleanly to the checkout's working tree.
func (r Repo) ApplyCheck(ctx context.Context, patch []byte) error {
	if len(patch) == 0 {
		return nil
	}
	_, err := r.run(ctx, r.Root, 0, nil, patch, "apply", "--check", "--binary", "--whitespace=nowarn", "-")
	return err
}

// Apply writes patch to the checkout's working tree only: nothing is staged or committed.
func (r Repo) Apply(ctx context.Context, patch []byte) error {
	if len(patch) == 0 {
		return nil
	}
	_, err := r.run(ctx, r.Root, 0, nil, patch, "apply", "--binary", "--whitespace=nowarn", "-")
	return err
}

// Remove deletes the worktree at path and prunes its entry; its branch stays.
func (r Repo) Remove(ctx context.Context, path string) error {
	if ok, _ := r.WorktreeExists(ctx, path); ok {
		if _, err := r.git(ctx, r.Root, 0, nil, "worktree", "remove", "--force", "--force", path); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(path); err != nil {
		return err
	}
	_, err := r.git(ctx, r.Root, 0, nil, "worktree", "prune")
	return err
}

// DeleteBranch removes a local branch; a missing branch is not an error.
func (r Repo) DeleteBranch(ctx context.Context, branch string) error {
	if c, _ := r.RefCommit(ctx, "refs/heads/"+branch); c == "" {
		return nil
	}
	_, err := r.git(ctx, r.Root, 0, nil, "branch", "-q", "-D", branch)
	return err
}

// Branches lists local branches under prefix (e.g. "ship/").
func (r Repo) Branches(ctx context.Context, prefix string) ([]string, error) {
	out, err := r.git(ctx, r.Root, 0, nil, "for-each-ref", "--format=%(refname:short)", "refs/heads/"+prefix)
	if err != nil {
		return nil, err
	}
	var bs []string
	for _, b := range strings.Split(out, "\n") {
		if b != "" {
			bs = append(bs, b)
		}
	}
	return bs, nil
}

// IsAncestor reports whether commit a is an ancestor of (or equal to) commit b.
func (r Repo) IsAncestor(ctx context.Context, a, b string) (bool, error) {
	_, err := r.git(ctx, r.Root, 0, nil, "merge-base", "--is-ancestor", a, b)
	if err == nil {
		return true, nil
	}
	var ee *ExitError
	var xe *exec.ExitError
	if errors.As(err, &ee) && errors.As(ee.Err, &xe) && xe.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

// ReverseApplies reports whether patch is already in the checkout's working tree: its
// reverse applies cleanly. Recovery uses it to tell whether an interrupted apply landed.
func (r Repo) ReverseApplies(ctx context.Context, patch []byte) bool {
	if len(patch) == 0 {
		return true
	}
	_, err := r.run(ctx, r.Root, 0, nil, patch, "apply", "--check", "--reverse", "--binary", "--whitespace=nowarn", "-")
	return err == nil
}

// FileStat is one file's line counts from `git diff --numstat`. Binary files count 0/0.
type FileStat struct {
	Path           string
	Added, Removed int
}

// NumStat lists the lines added and removed per file from one tree or commit to another.
func (r Repo) NumStat(ctx context.Context, from, to string) ([]FileStat, error) {
	out, err := r.git(ctx, r.Root, 0, nil, "diff", "--numstat", "--no-renames", from, to)
	if err != nil {
		return nil, err
	}
	var fs []FileStat
	for _, l := range strings.Split(out, "\n") {
		f := strings.SplitN(l, "\t", 3)
		if len(f) != 3 {
			continue
		}
		a, _ := strconv.Atoi(f[0])
		d, _ := strconv.Atoi(f[1])
		fs = append(fs, FileStat{Path: f[2], Added: a, Removed: d})
	}
	return fs, nil
}

// Show returns a file's content at a commit or tree, or "" when it doesn't exist there.
func (r Repo) Show(ctx context.Context, rev, path string) (string, error) {
	out, err := r.run(ctx, r.Root, 0, nil, nil, "show", rev+":"+path)
	var ee *ExitError
	if errors.As(err, &ee) {
		return "", nil
	}
	return string(out), err
}
