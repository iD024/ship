// Package snapshot computes three separate identities:
//
//   - Snapshot (sn_…): the content of a worktree = git tree of tracked + untracked,
//     non-ignored files (via a temporary index; the real index is never touched), minus
//     untracked files matching the charter's scratch globs (notes, never code under test)
//   - digests of declared extra inputs (e.g. ignored .env.test).
//   - Environment (en_…): what the command runs with = OS, kernel, the resolved tool binary
//     (path, size, mtime) and declared env vars.
//   - Evidence (ev_…, in package evidence): one engine run on a (snapshot, environment, command).
//
// Evidence counts for a check only when its snapshot and environment both equal the current ones.
package snapshot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/policy"
)

// Snapshot is the content identity of a worktree.
type Snapshot struct {
	ID     string            `json:"id"`
	Tree   string            `json:"tree"`
	Extras map[string]string `json:"extras,omitempty"`
}

// Git runs a git command with a deadline and no prompts; returns trimmed stdout.
func Git(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "git", slices.Concat(fsx.GitDurable, args)...)
	c.Dir = dir
	c.Env = slices.Concat(os.Environ(), []string{"GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "GIT_PAGER=cat", "LC_ALL=C"}, fsx.GitEnv(dir), env)
	c.WaitDelay = 2 * time.Second
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimRight(out.String(), "\n"), nil
}

// RepoRoot returns the top-level directory of the git worktree containing dir.
func RepoRoot(ctx context.Context, dir string) (string, error) {
	r, err := Git(ctx, dir, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("not a git repository (SHIP needs git; run `git init`): %w", err)
	}
	return r, nil
}

// HeadCommit returns HEAD's commit id, or "" for a repo without commits.
func HeadCommit(ctx context.Context, root string) string {
	h, err := Git(ctx, root, nil, "rev-parse", "--verify", "-q", "HEAD")
	if err != nil {
		return ""
	}
	return h
}

// Compute returns the snapshot of the worktree at root. tmpDir holds the temporary index.
// Untracked files matching a scratch glob are left out; tracked files always count.
func Compute(ctx context.Context, root string, extras, scratch []string, tmpDir string) (Snapshot, error) {
	idxPath, err := Git(ctx, root, nil, "rev-parse", "--git-path", "index")
	if err != nil {
		return Snapshot{}, err
	}
	if !filepath.IsAbs(idxPath) {
		idxPath = filepath.Join(root, idxPath)
	}
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return Snapshot{}, err
	}
	tmp, err := os.CreateTemp(tmpDir, "index-*")
	if err != nil {
		return Snapshot{}, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	// Reuse the real index's stat cache (much faster on big repos). The copy must keep the
	// original index's mtime, or git's racy-entry check is defeated and a same-size edit made
	// in the same second as the last index write would be missed.
	src, err := os.Open(idxPath)
	switch {
	case errors.Is(err, os.ErrNotExist):
		// Git initializes a missing index, but rejects a zero-length one.
		if err := tmp.Close(); err != nil {
			return Snapshot{}, err
		}
		if err := os.Remove(tmpName); err != nil {
			return Snapshot{}, err
		}
	case err != nil:
		tmp.Close()
		return Snapshot{}, err
	default:
		st, err := src.Stat()
		if err == nil {
			_, err = io.Copy(tmp, src)
		}
		src.Close()
		if err = errors.Join(err, tmp.Close()); err != nil {
			return Snapshot{}, err
		}
		if err := os.Chtimes(tmpName, st.ModTime(), st.ModTime()); err != nil {
			return Snapshot{}, err
		}
	}
	env := []string{"GIT_INDEX_FILE=" + tmpName}
	// Untracked as the real index sees it: a scratch file someone staged is tracked work.
	// Untracked tool output (.dart_tool/, node_modules/, a Flutter build/) is left
	// out too, so a check's own caches never void its proof.
	// Only the kept untracked files are ever hashed into .git. A whole untracked
	// directory of tool output (node_modules/) is dropped by its path without being listed.
	keep, err := keptUntracked(ctx, root, scratch)
	if err != nil {
		return Snapshot{}, err
	}
	// Tracked files: modifications and deletions, exactly as `add -A` recorded them.
	if _, err := Git(ctx, root, env, "add", "-u"); err != nil {
		return Snapshot{}, err
	}
	if len(keep) > 0 {
		if err := gitStdin(ctx, root, env, strings.Join(keep, "\x00")+"\x00", "update-index", "--add", "-z", "--stdin"); err != nil {
			return Snapshot{}, err
		}
	}
	tree, err := Git(ctx, root, env, "write-tree")
	if err != nil {
		return Snapshot{}, err
	}
	s := Snapshot{Tree: tree}
	if len(extras) > 0 {
		s.Extras = map[string]string{}
		for _, p := range extras {
			d, err := fileDigest(filepath.Join(root, p))
			if err != nil {
				return Snapshot{}, err
			}
			s.Extras[p] = d
		}
	}
	s.ID = IDFor(tree, s.Extras)
	return s, nil
}

// ScratchFiles returns the files matching any scratch glob.
func ScratchFiles(files, globs []string) []string {
	var out []string
	for _, f := range files {
		if f == "" {
			continue
		}
		for _, g := range globs {
			if policy.MatchGlob(g, f) {
				out = append(out, f)
				break
			}
		}
	}
	return out
}

// IDFor is the snapshot id of a tree plus the digests of the charter's extra inputs.
func IDFor(tree string, extras map[string]string) string {
	h := sha256.New()
	fmt.Fprintf(h, "tree:%s\n", tree)
	keys := make([]string, 0, len(extras))
	for k := range extras {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, p := range keys {
		fmt.Fprintf(h, "extra:%s=%s\n", p, extras[p])
	}
	return "sn_" + hex.EncodeToString(h.Sum(nil))[:20]
}

// Cosmetic reports whether two trees differ only by blank lines, trailing whitespace or
// line-ending characters inside files that exist in both with the same mode. Indentation,
// added, deleted, renamed and mode-changed files are real changes. Equal trees are cosmetic.
func Cosmetic(ctx context.Context, root, from, to string) (bool, error) {
	if from == "" || to == "" {
		return false, nil
	}
	if from == to {
		return true, nil
	}
	raw, err := Git(ctx, root, nil, "diff-tree", "-r", "--no-commit-id", "--no-renames", "-z", from, to)
	if err != nil {
		return false, err
	}
	parts := strings.Split(raw, "\x00")
	for i := 0; i+1 < len(parts); i += 2 {
		f := strings.Fields(strings.TrimPrefix(parts[i], ":"))
		if len(f) < 5 || f[0] != f[1] || f[4] != "M" {
			return false, nil
		}
	}
	out, err := Git(ctx, root, nil, "diff", "--no-color", "--no-ext-diff", "--no-renames", "-U0",
		"--ignore-blank-lines", "--ignore-space-at-eol", "--ignore-cr-at-eol", from, to)
	if err != nil {
		return false, err
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "@@") || strings.HasPrefix(l, "Binary files") {
			return false, nil
		}
	}
	return true, nil
}

func fileDigest(p string) (string, error) {
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return "missing", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.IsDir() {
		return dirDigest(p)
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil))[:16], nil
}

// ChangedFiles lists paths that differ between two trees ("" = empty tree).
func ChangedFiles(ctx context.Context, root, from, to string) ([]string, error) {
	if from == to {
		return nil, nil
	}
	if from == "" {
		from = emptyTree(ctx, root)
	}
	out, err := Git(ctx, root, nil, "diff-tree", "-r", "--no-commit-id", "--name-only", "-z", from, to)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range strings.Split(out, "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	return files, nil
}

// Change is one changed path between two trees, with rename detection.
type Change struct {
	Status string // A, M, D, R (renamed), C (copied), T (type change)
	Path   string
	From   string // the old path of a rename or copy
}

// NameStatus lists changes between two trees with rename detection.
func NameStatus(ctx context.Context, root, from, to string) ([]Change, error) {
	if from == to {
		return nil, nil
	}
	out, err := Git(ctx, root, nil, "diff-tree", "-r", "-M", "--no-commit-id", "--name-status", "-z", from, to)
	if err != nil {
		return nil, err
	}
	f := strings.Split(out, "\x00")
	var res []Change
	for i := 0; i < len(f); i++ {
		st := f[i]
		if st == "" {
			continue
		}
		c := Change{Status: st[:1]}
		if (c.Status == "R" || c.Status == "C") && i+2 < len(f) {
			c.From, c.Path = f[i+1], f[i+2]
			i += 2
		} else if i+1 < len(f) {
			c.Path = f[i+1]
			i++
		}
		res = append(res, c)
	}
	return res, nil
}

// DiffPaths is the unified diff between two trees limited to paths.
func DiffPaths(ctx context.Context, root, from, to string, paths []string) (string, error) {
	args := []string{"diff-tree", "-r", "-p", "-M", "--no-color", "--no-ext-diff", from, to, "--"}
	for _, p := range paths {
		args = append(args, filepath.ToSlash(p))
	}
	return Git(ctx, root, nil, args...)
}

// AddedLines returns the lines added between two trees, as "path:line: text" entries.
func AddedLines(ctx context.Context, root, from, to string) ([]string, error) {
	if from == to {
		return nil, nil
	}
	if from == "" {
		from = emptyTree(ctx, root)
	}
	out, err := Git(ctx, root, nil, "diff-tree", "-r", "-p", "-U0", "--no-color", "--no-ext-diff", from, to)
	if err != nil {
		return nil, err
	}
	var res []string
	file := ""
	line := 0
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(l, "+++ "):
			file = strings.TrimPrefix(strings.TrimPrefix(l, "+++ "), "b/")
		case strings.HasPrefix(l, "@@"):
			// @@ -a,b +c,d @@
			if i := strings.Index(l, "+"); i >= 0 {
				var c int
				fmt.Sscanf(l[i+1:], "%d", &c)
				line = c
			}
		case strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++"):
			res = append(res, fmt.Sprintf("%s:%d: %s", file, line, l[1:]))
			line++
		}
	}
	return res, nil
}

func emptyTree(ctx context.Context, root string) string {
	t, err := Git(ctx, root, nil, "hash-object", "-t", "tree", "/dev/null")
	if err != nil {
		return "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	}
	return t
}

// Env is the environment identity of a command.
type Env struct {
	ID   string            `json:"id"`
	Desc map[string]string `json:"desc"`
}

// EnvFor computes the environment identity for running command in dir with PATH from env.
func EnvFor(command, dir string, env []string, keys []string) Env {
	d := map[string]string{"os": runtime.GOOS + "/" + runtime.GOARCH}
	if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		d["kernel"] = strings.TrimSpace(string(b))
	}
	lookup := func(k string) string {
		for i := len(env) - 1; i >= 0; i-- {
			if strings.HasPrefix(env[i], k+"=") {
				return env[i][len(k)+1:]
			}
		}
		return ""
	}
	for _, k := range keys {
		d["env:"+k] = lookup(k)
	}
	if tool := firstWord(command); tool != "" {
		d["tool"] = tool
		if p, err := resolve(tool, dir, lookup("PATH")); err == nil {
			d["tool_path"] = p
			if st, err := os.Stat(p); err == nil {
				d["tool_stat"] = fmt.Sprintf("%d@%d", st.Size(), st.ModTime().Unix())
			}
		} else {
			d["tool_path"] = "unresolved"
		}
	}
	ks := make([]string, 0, len(d))
	for k := range d {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	h := sha256.New()
	for _, k := range ks {
		fmt.Fprintf(h, "%s=%s\n", k, d[k])
	}
	return Env{ID: "en_" + hex.EncodeToString(h.Sum(nil))[:20], Desc: d}
}

// FirstWord is the tool a command runs (VAR=value prefixes and env/time/exec skipped).
func FirstWord(cmd string) string { return firstWord(cmd) }

func firstWord(cmd string) string {
	for _, w := range strings.Fields(cmd) {
		if strings.Contains(w, "=") && !strings.HasPrefix(w, "=") && !strings.ContainsAny(w[:strings.Index(w, "=")], "/.") {
			continue // VAR=value prefix
		}
		switch w {
		case "env", "time", "exec", "nice", "command", "(", "{":
			continue
		}
		return strings.Trim(w, "();{}")
	}
	return ""
}

func resolve(tool, dir, path string) (string, error) {
	if strings.Contains(tool, "/") {
		p := tool
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		if _, err := os.Stat(p); err != nil {
			return "", err
		}
		return p, nil
	}
	for _, d := range filepath.SplitList(path) {
		if d == "" {
			continue
		}
		p := filepath.Join(d, tool)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			if r, err := filepath.EvalSymlinks(p); err == nil {
				return r, nil
			}
			return p, nil
		}
	}
	return "", errors.New("not found")
}

// Diff returns the unified diff between two trees (rename detection on, no color).
func Diff(ctx context.Context, root, from, to string) (string, error) {
	if from == to {
		return "", nil
	}
	if from == "" {
		from = emptyTree(ctx, root)
	}
	return Git(ctx, root, nil, "diff-tree", "-r", "-p", "-M", "--no-color", "--no-ext-diff", from, to)
}

// ShowFile returns a file's content in a tree. The path must be relative and inside
// the repository.
func ShowFile(ctx context.Context, root, tree, path string) (string, error) {
	if !filepath.IsLocal(path) {
		return "", fmt.Errorf("path %q is not inside the repository", path)
	}
	return Git(ctx, root, nil, "show", tree+":"+filepath.ToSlash(path))
}

// PathMode returns the git mode of path in tree ("100644", "100755", "120000",
// "040000", "160000"), or "" when the tree has no such path.
func PathMode(ctx context.Context, root, tree, path string) (string, error) {
	if !filepath.IsLocal(path) {
		return "", fmt.Errorf("path %q is not inside the repository", path)
	}
	out, err := Git(ctx, root, nil, "ls-tree", "-z", tree, "--", filepath.ToSlash(path))
	if err != nil {
		return "", err
	}
	out = strings.TrimRight(out, "\x00")
	if out == "" {
		return "", nil
	}
	mode, _, _ := strings.Cut(out, " ")
	return mode, nil
}

// Grep searches a tree with `git grep` (extended regex, line numbers, binary files
// skipped). It returns "path:line:text" lines; no match is an empty result, not an
// error. limit caps the lines returned (0 = no cap); truncated reports whether more existed.
func Grep(ctx context.Context, root, tree, pattern string, words, fixed bool, paths []string, limit int) (lines []string, truncated bool, err error) {
	args := []string{"grep", "-n", "-I", "--no-color"}
	if fixed {
		args = append(args, "-F")
	} else {
		args = append(args, "-E")
	}
	if words {
		args = append(args, "-w")
	}
	args = append(args, "-e", pattern, tree)
	if len(paths) > 0 {
		args = append(args, "--")
		for _, p := range paths {
			if !filepath.IsLocal(p) {
				return nil, false, fmt.Errorf("path %q is not inside the repository", p)
			}
			args = append(args, filepath.ToSlash(p))
		}
	}
	out, gerr := Git(ctx, root, nil, args...)
	if gerr != nil {
		// git grep exits 1 when nothing matched.
		if strings.Contains(gerr.Error(), "exit status 1:") && !strings.Contains(gerr.Error(), "fatal") {
			return nil, false, nil
		}
		return nil, false, gerr
	}
	for _, l := range strings.Split(out, "\n") {
		if l == "" {
			continue
		}
		l = strings.TrimPrefix(l, tree+":")
		if limit > 0 && len(lines) >= limit {
			return lines, true, nil
		}
		lines = append(lines, l)
	}
	return lines, false, nil
}

// keptUntracked lists the untracked, non-ignored files that count toward a snapshot: not
// scratch notes, not tool output. Directories that are untracked as a whole come back
// collapsed from git; one that is tool output is dropped unlisted, any other is expanded.
func keptUntracked(ctx context.Context, root string, scratch []string) ([]string, error) {
	out, err := Git(ctx, root, nil, "ls-files", "-z", "--others", "--exclude-standard", "--directory")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range strings.Split(out, "\x00") {
		switch {
		case e == "":
		case !strings.HasSuffix(e, "/"):
			files = append(files, e)
		case len(policy.ToolArtifacts(root, []string{e + "x"})) > 0:
			// Whole directory is tool output (the probe name is no artifact file name).
		default:
			sub, err := Git(ctx, root, nil, "ls-files", "-z", "--others", "--exclude-standard", "--", e)
			if err != nil {
				return nil, err
			}
			for _, f := range strings.Split(sub, "\x00") {
				if f == "" {
					continue
				}
				// A nested repository is listed as its directory; add records it as a gitlink.
				files = append(files, strings.TrimSuffix(f, "/"))
			}
		}
	}
	skip := map[string]bool{}
	for _, f := range ScratchFiles(files, scratch) {
		skip[f] = true
	}
	for _, f := range policy.ToolArtifacts(root, files) {
		skip[f] = true
	}
	keep := files[:0:0]
	for _, f := range files {
		if !skip[f] {
			keep = append(keep, f)
		}
	}
	return keep, nil
}

// gitStdin runs git with input on stdin, with the same deadline and environment as Git.
func gitStdin(ctx context.Context, dir string, env []string, input string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "git", slices.Concat(fsx.GitDurable, args)...)
	c.Dir = dir
	c.Env = slices.Concat(os.Environ(), []string{"GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "GIT_PAGER=cat", "LC_ALL=C"}, fsx.GitEnv(dir), env)
	c.WaitDelay = 2 * time.Second
	c.Stdin = strings.NewReader(input)
	var errb bytes.Buffer
	c.Stderr = &errb
	if err := c.Run(); err != nil {
		return fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return nil
}

// dirDigest digests a directory (an asset folder named in a plan) by each file's path,
// size and modification time, so a changed or replaced file changes the digest without
// reading every byte at each snapshot.
func dirDigest(dir string) (string, error) {
	h := sha256.New()
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real // a worktree links the folder in
	}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		fmt.Fprintf(h, "%s\x00%d\x00%d\n", filepath.ToSlash(rel), fi.Size(), fi.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		return "", err
	}
	return "dir:" + hex.EncodeToString(h.Sum(nil))[:16], nil
}
