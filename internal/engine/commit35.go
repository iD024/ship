package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// 0.3.5: ship commit builds the commit from the item's finish tree with a temporary
// index. Drift is judged on the item's own files, so a later part of the same spec that
// edited a shared file, or any change to other files, never blocks an earlier part.

// errAlreadyCommitted marks the "nothing to do" refusal so a spec commit can pass over it.
var errAlreadyCommitted = errors.New("already committed")

// Commit commits the files a finished item changed, and only those. It is the owner's
// command: the Lead never commits. The item must be VERIFIED or CHECKED. The checkout,
// the index entries of other files and the owner's other changes stay as they are, and
// nothing is pushed, amended or switched.
func (e *Engine) Commit(ctx context.Context, item, message string, dryRun bool) (*CommitResult, error) {
	return e.commitItem(ctx, item, message, dryRun, nil)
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
	if s.LastFinish == nil || s.LastFinish.Snapshot == "" || s.LastFinish.Tree == "" {
		return nil, fmt.Errorf("%s has no recorded finish to commit from", item)
	}
	files, err := ownFiles(ctx, h, s)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("%s changed no files, so there is nothing to commit", item)
	}
	finish, err := treeEntries(ctx, s.Root, s.LastFinish.Tree, files)
	if err != nil {
		return nil, err
	}
	head, herr := treeEntries(ctx, s.Root, "HEAD", files)
	atFinish := herr == nil
	for _, f := range files {
		if head[f] != finish[f] {
			atFinish = false
			break
		}
	}
	if atFinish || stCommitted(ctx, s) {
		return nil, fmt.Errorf("%w: %s's files are already committed (HEAD is %s); nothing to do", errAlreadyCommitted, item, shortID(h.gitOut(ctx, "rev-parse", "HEAD")))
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
	owned := func(st *State) map[string]bool {
		m := map[string]bool{}
		fs, _ := ownFiles(ctx, h, st)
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
	before := h.gitOut(ctx, "rev-parse", "--verify", "-q", "HEAD")
	out, err := h.effect("owner_commit", map[string]string{"from": before, "branch": "HEAD", "files": strings.Join(files, "\n")}, func() (map[string]string, error) {
		c, err := commitFromTree(ctx, s.Root, before, message, files, finish)
		if err != nil {
			return nil, err
		}
		return map[string]string{"commit": c}, nil
	})
	if err != nil {
		return nil, fmt.Errorf("the commit did not complete: %w. Nothing was committed and your checkout is untouched; fix the cause (your git identity) and run it again", err)
	}
	res.Commit = out["commit"]
	return res, nil
}

// commitFromTree commits HEAD's tree with the given files replaced by their finish-tree
// versions, through a temporary index, on top of from. The working tree is never
// touched; afterwards the real index is reset to the new commit for those files.
func commitFromTree(ctx context.Context, root, from, message string, files []string, finish map[string]string) (string, error) {
	commit, err := buildCommit(ctx, root, from, message, files, finish)
	if err != nil {
		return "", err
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
func buildCommit(ctx context.Context, root, from, message string, files []string, finish map[string]string) (string, error) {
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
	if err != nil {
		return "", err
	}
	args := []string{"commit-tree", "-m", message, strings.TrimSpace(tree)}
	if from != "" {
		args = append(args, "-p", from)
	}
	commit, err := gitCmdEnv(ctx, root, nil, args...)
	return strings.TrimSpace(commit), err
}

var reNotSlug = regexp.MustCompile(`[^a-z0-9]+`)

// runCommits lists, oldest first, the commits on branch with this run's (and part's) trailer.
func (h *handle) runCommits(ctx context.Context, branch, run, part string) []string {
	if h.gitOut(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+branch) == "" {
		return nil
	}
	args := []string{"log", "--reverse", "--format=%H", "--all-match", "--grep=^Ship-Run: " + run + "$"}
	if part != "" {
		args = append(args, "--grep=^Ship-Part: "+part+"$")
	}
	return strings.Fields(h.gitOut(ctx, append(args, "refs/heads/"+branch)...))
}

// shipBranch is ship/<spec file name>, with the run's last six characters added when that
// branch holds another run's work.
func (h *handle) shipBranch(ctx context.Context) string {
	name := path.Base(h.st.Spec)
	slug := strings.Trim(reNotSlug.ReplaceAllString(strings.ToLower(strings.TrimSuffix(name, path.Ext(name))), "-"), "-")
	if slug == "" {
		slug = "spec"
	}
	branch, run := "ship/"+slug, h.st.run()
	if h.gitOut(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+branch) != "" && len(h.runCommits(ctx, branch, run, "")) == 0 {
		branch += "-" + run[max(0, len(run)-6):]
	}
	return branch
}

// commitToBranch commits the finished part's files on top of the branch tip (the checkout's
// HEAD for the run's first part). It only moves refs/heads/<branch>; a rerun finds the
// part's commit by its Ship-Run and Ship-Part trailers.
func (h *handle) commitToBranch(ctx context.Context, branch, msg string) (string, error) {
	s, run, part := h.st, h.st.run(), h.st.SpecPart
	mine := h.runCommits(ctx, branch, run, "")
	tip := h.gitOut(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+branch)
	if part == "" || tip != "" && len(mine) == 0 {
		return "", fmt.Errorf("%s is not a spec part, or %s belongs to another run (use shipBranch)", s.Item, branch)
	}
	// On a repository with no commit yet, HEAD is "" and the run's first part becomes the
	// root commit of the branch (Base "").
	parent, base := tip, h.gitOut(ctx, "rev-parse", "--verify", "-q", "HEAD")
	if len(mine) > 0 {
		base = h.gitOut(ctx, "rev-parse", mine[0]+"^")
	} else {
		parent = base
	}
	commit := ""
	if done := h.runCommits(ctx, branch, run, part); len(done) > 0 {
		commit = done[len(done)-1]
	} else {
		files, err := ownFiles(ctx, h, s)
		if err == nil && len(files) == 0 {
			err = fmt.Errorf("%s changed no files, so there is nothing to commit", s.Item)
		}
		if err != nil {
			return "", err
		}
		finish, err := treeEntries(ctx, s.Root, s.LastFinish.Tree, files)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(msg) == "" {
			msg = DraftCommitMessage(s)
		}
		msg = strings.TrimRight(msg, "\n") + "\n\nShip-Run: " + run + "\nShip-Part: " + part + "\n"
		out, err := h.effect("branch_commit", map[string]string{"branch": branch, "from": parent, "files": strings.Join(files, "\n")}, func() (map[string]string, error) {
			c, err := buildCommit(ctx, s.Root, parent, msg, files, finish)
			if err != nil {
				return nil, err
			}
			_, err = gitCmd(ctx, s.Root, "update-ref", "-m", "ship: part "+part, "refs/heads/"+branch, c, tip)
			return map[string]string{"commit": c}, err
		})
		if err != nil {
			return "", fmt.Errorf("the commit to %s did not complete: %w. Nothing on your checkout changed", branch, err)
		}
		commit = out["commit"]
	}
	if bc := h.st.BranchCommit; bc == nil || bc.Commit != commit {
		return commit, h.append("branch_commit", "", BranchCommit{Branch: branch, Commit: commit, Base: base, Part: part, Run: run})
	}
	return commit, nil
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
	// Landed (0.3.7) says the branch was fast-forwarded to the run's ship/<spec> branch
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
	if e.Actor != "user" {
		return nil, errors.New("ship commit is run by the user")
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
			res.Parts = append(res.Parts, part)
			continue
		}
		cr, err := e.commitItem(ctx, st.Item, "", dryRun, pending)
		switch {
		case errors.Is(err, errAlreadyCommitted):
			part.Note = "Already committed."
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

// ---------- landing a ship/<spec> branch (0.3.7) ----------

// landBranch fast-forwards the checked-out branch to the run's ship/<spec> branch when
// that is exactly what the owner has: HEAD is still where the run's first part commit
// started (or the branch has no commit yet), and every file the run committed is on disk
// as the branch has it. The branch ref moves (old value checked) and the index entries of
// those files follow; the working tree is never written. It returns "" with a note when
// the run has no branch or the fast path doesn't apply, so the parts are committed anew.
func (e *Engine) landBranch(ctx context.Context, root string, v *specView, dryRun bool) (landed, note string, err error) {
	var bc *BranchCommit
	base := ""
	run := v.planned.run()
	for _, p := range v.planned.SpecPlan.Parts {
		st := v.parts[p.ID]
		if st == nil || st.BranchCommit == nil || st.BranchCommit.Run != run {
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
	git := func(args ...string) string {
		out, err := gitCmd(ctx, root, args...)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(out)
	}
	tip := git("rev-parse", "--verify", "-q", "refs/heads/"+bc.Branch)
	if tip == "" {
		return "", fmt.Sprintf("The branch %s is gone, so the parts are committed anew.", bc.Branch), nil
	}
	headRef := git("symbolic-ref", "-q", "HEAD")
	head := git("rev-parse", "--verify", "-q", "HEAD")
	switch {
	case head == tip:
		return fmt.Sprintf("Already landed: %s is at %s (%s).", strings.TrimPrefix(headRef, "refs/heads/"), bc.Branch, shortID(tip)), "", nil
	case headRef == "":
		return "", "HEAD is detached, so the parts are committed anew instead of moving a branch to " + bc.Branch + ".", nil
	case head != base:
		return "", fmt.Sprintf("Your branch moved since the run started (it was %s), so the parts are committed anew on top of it instead of moving it to %s.", cmp.Or(shortID(base), "unborn"), bc.Branch), nil
	}
	var files []string
	if base == "" {
		files = strings.FieldsFunc(git("ls-tree", "-r", "--name-only", "-z", tip), func(r rune) bool { return r == 0 })
	} else {
		files = strings.FieldsFunc(git("diff", "--name-only", "-z", "--no-renames", base, tip), func(r rune) bool { return r == 0 })
	}
	want, err := treeEntries(ctx, root, tip, files)
	if err != nil {
		return "", "", err
	}
	var differ []string
	for _, f := range files {
		ent, onDisk := want[f], ""
		if fi, err := os.Lstat(filepath.Join(root, f)); err == nil && !fi.IsDir() {
			onDisk = git("hash-object", "--path="+f, "--", f)
		}
		_, blob, _ := strings.Cut(ent, " ")
		if blob != onDisk {
			differ = append(differ, f)
		}
	}
	if len(differ) > 0 {
		return "", "", fmt.Errorf("%s differs from %s in %s, so it can't be landed as is. Nothing was changed. Put those files back (or commit them yourself), then run it again", "your checkout", bc.Branch, listFiles(differ, 8))
	}
	name := strings.TrimPrefix(headRef, "refs/heads/")
	n := git("rev-list", "--count", tip)
	if base != "" {
		n = git("rev-list", "--count", base+".."+tip)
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
	return fmt.Sprintf("Landed: %s now points at %s (%s, %s commit(s)), the same commits as the branch. Your files were not touched.", name, bc.Branch, shortID(tip), n), "", nil
}
