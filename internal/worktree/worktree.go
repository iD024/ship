// Package worktree runs SHIP's git operations: the base commit of a snapshot, temporary
// worktrees under .ship/wt/ for test runs, and the part commits on the run's branch. Every
// git call has a deadline, no stdin, no prompts, no pager and its own process group, which
// is killed when the deadline passes. The owner's branch, index and working tree are never
// changed.
package worktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/iD024/ship/internal/fsx"
)

// ExcludeLine keeps SHIP's worktrees out of the owner's git status and snapshots.
const ExcludeLine = ".ship/wt/"

// RunsExcludeLine keeps the run logs older versions wrote (.ship/runs/<run>/conduct.log)
// out of snapshots.
const RunsExcludeLine = ".ship/runs/"

// Identity of commits SHIP makes.
const (
	BaseAuthor = "SHIP"
	Email      = "ship@noreply.invalid"
)

// ErrTimeout is returned when a git call outlives its deadline and is killed.
var ErrTimeout = errors.New("git timed out and was stopped")

// Repo is the owner's repository.
type Repo struct {
	Root    string
	GitBin  string        // default "git"
	Timeout time.Duration // default 60s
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

var baseEnv = []string{"GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "GIT_PAGER=cat", "PAGER=cat", "LC_ALL=C", "GIT_ASKPASS=", "SSH_ASKPASS=", "GIT_MERGE_AUTOEDIT=no"}

func identity(name string) []string {
	return []string{"GIT_AUTHOR_NAME=" + name, "GIT_AUTHOR_EMAIL=" + Email, "GIT_COMMITTER_NAME=" + name, "GIT_COMMITTER_EMAIL=" + Email}
}

// run executes git in dir and returns its stdout. A non-zero exit is an error carrying
// stderr; a deadline kills the whole process group.
func (r Repo) run(ctx context.Context, dir string, timeout time.Duration, env []string, stdin []byte, args ...string) ([]byte, error) {
	full := slices.Concat([]string{"-c", "core.pager=cat", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, fsx.GitDurable, args)
	c := exec.Command(r.bin(), full...)
	c.Dir = dir
	c.Env = slices.Concat(os.Environ(), baseEnv, fsx.GitEnv(dir), env)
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
		p, err := r.RefCommit(ctx, parent)
		if err != nil {
			return "", err
		}
		if p != "" {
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

var reHexID = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// RefCommit returns the commit a ref, branch or commit id names, or "" if none. A ref that
// exists but whose file or commit git can't read (a crash damaged it) is an error, so it is
// never taken for a missing one.
func (r Repo) RefCommit(ctx context.Context, ref string) (string, error) {
	out, err := r.git(ctx, r.Root, 0, nil, "rev-parse", "--verify", "-q", ref+"^{commit}")
	var ee *ExitError
	if !errors.As(err, &ee) {
		return out, err
	}
	if reHexID.MatchString(ref) {
		return "", nil
	}
	id, err := r.git(ctx, r.Root, 0, nil, "rev-parse", "--verify", "-q", ref)
	if err == nil {
		return "", &UnreadableRef{Ref: ref, Err: fmt.Errorf("it points at commit %.12s, which is damaged or missing", id)}
	}
	if errors.As(err, &ee) && !strings.Contains(ee.Stderr, "broken") {
		if ref != "HEAD" {
			return "", nil
		}
		// An unborn branch still has a name; a damaged branch file doesn't resolve at all.
		if _, serr := r.git(ctx, r.Root, 0, nil, "symbolic-ref", "-q", "HEAD"); serr == nil {
			return "", nil
		}
	}
	if !errors.As(err, &ee) {
		return "", err
	}
	return "", &UnreadableRef{Ref: ref, Err: err}
}

// UnreadableRef is a ref that exists but that git can't follow to a commit.
type UnreadableRef struct {
	Ref string
	Err error
}

func (e *UnreadableRef) Error() string { return e.Ref + " can't be read: " + e.Err.Error() }
func (e *UnreadableRef) Unwrap() error { return e.Err }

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
	share = slices.Clone(share)
	slices.Sort(share) // an outer folder before one inside it
	for _, d := range share {
		src := filepath.Join(r.Root, d)
		dst := filepath.Join(path, d)
		if fi, err := os.Stat(src); err != nil || !fi.IsDir() || throughLink(path, d) {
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

// throughLink reports whether a folder above rel in the worktree at path is a link: rel is
// there already, and a path below a link means nothing to git.
func throughLink(path, rel string) bool {
	for d := filepath.Dir(filepath.Clean(rel)); d != "." && d != string(filepath.Separator); d = filepath.Dir(d) {
		if fi, err := os.Lstat(filepath.Join(path, d)); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// unstage gives the shared folders in an index the content they have at rev.
func (r Repo) unstage(ctx context.Context, dir string, env []string, rev string, share []string) error {
	if len(share) == 0 {
		return nil
	}
	_, err := r.git(ctx, dir, 0, env, slices.Concat([]string{"--literal-pathspecs", "reset", "-q", rev, "--"}, share)...)
	return err
}

// WithoutShared is tree with the shared folders as they are at rev: a snapshot of a
// worktree may hold the links SHIP made there.
func (r Repo) WithoutShared(ctx context.Context, tree, rev string, share []string) (string, error) {
	if len(share) == 0 {
		return tree, nil
	}
	tmp, err := os.MkdirTemp("", "ship-index-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(tmp, "index")}
	if _, err := r.git(ctx, r.Root, 0, env, "read-tree", tree); err != nil {
		return "", err
	}
	if err := r.unstage(ctx, r.Root, env, rev, share); err != nil {
		return "", err
	}
	return r.git(ctx, r.Root, 0, env, "write-tree")
}

// ResetTo moves the worktree at path, and its branch, to commit.
func (r Repo) ResetTo(ctx context.Context, path, commit string) error {
	_, err := r.git(ctx, path, 0, nil, "reset", "-q", "--hard", commit)
	return err
}

// PutBack makes files in the worktree at path what they are in tree, removing the ones the
// tree doesn't have and the directories that leaves empty.
func (r Repo) PutBack(ctx context.Context, path, tree string, files []string) error {
	out, err := r.git(ctx, r.Root, 0, nil, "ls-tree", "-r", "--name-only", "-z", tree)
	if err != nil {
		return err
	}
	in := map[string]bool{}
	for _, f := range strings.Split(out, "\x00") {
		in[f] = true
	}
	var old []string
	for _, f := range files {
		if in[f] {
			old = append(old, f)
			continue
		}
		if err := os.RemoveAll(filepath.Join(path, filepath.FromSlash(f))); err != nil {
			return err
		}
		for d := filepath.Dir(filepath.FromSlash(f)); d != "."; d = filepath.Dir(d) {
			if os.Remove(filepath.Join(path, d)) != nil {
				break
			}
		}
	}
	for len(old) > 0 {
		n := min(len(old), 200)
		args := append([]string{"--literal-pathspecs", "restore", "--source=" + tree, "--worktree", "--"}, old[:n]...)
		if _, err := r.git(ctx, path, 0, nil, args...); err != nil {
			return err
		}
		old = old[n:]
	}
	return nil
}

// ChangedPaths lists the paths changed from one commit to another, with renames split
// into a deletion and an addition.
func (r Repo) ChangedPaths(ctx context.Context, from, to string) ([]string, error) {
	out, err := r.git(ctx, r.Root, 0, nil, "diff", "--name-only", "--no-renames", "-z", from, to)
	if err != nil {
		return nil, err
	}
	var ps []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			ps = append(ps, p)
		}
	}
	return ps, nil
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
