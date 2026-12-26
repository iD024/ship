package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/snapshot"
	"github.com/iD024/ship/internal/spec"
	"github.com/iD024/ship/internal/trace"
)

// 0.3.10 fix 1, protect the work. A crash can empty or lose git objects SHIP reported as
// written. This file finds that out before anything is trusted, repairs what it can (the
// recorded finish trees and the owner's own checkout hold the content) and otherwise says
// plainly what is missing. It never deletes an object: a damaged file is moved aside to
// <git dir>/ship-damaged/, and only so that git can write the same content again.

// refTip resolves a ref (HEAD or refs/…): "" and no error when it doesn't exist, an error
// when it exists but git can't read it. It does not say the commit itself is readable.
func refTip(ctx context.Context, root, ref string) (string, error) {
	out, err := gitCmd(ctx, root, "rev-parse", "--verify", "-q", ref)
	if err == nil {
		return strings.TrimSpace(out), nil
	}
	var ge *gitError
	if errors.As(err, &ge) && ge.Code == 1 && !strings.Contains(ge.Text, "broken") {
		if ref != "HEAD" {
			return "", nil
		}
		// An unborn branch still has a name; a damaged branch file doesn't resolve at all.
		if _, serr := gitCmd(ctx, root, "symbolic-ref", "-q", "HEAD"); serr == nil {
			return "", nil
		}
	}
	return "", fmt.Errorf("%s can't be read: %w", strings.TrimPrefix(ref, "refs/heads/"), err)
}

var (
	reOid     = regexp.MustCompile(`\b[0-9a-f]{40}(?:[0-9a-f]{24})?\b`)
	reOidPath = regexp.MustCompile(`\bobjects/([0-9a-f]{2})/([0-9a-f]{38}(?:[0-9a-f]{24})?)\b`)
)

// oidsIn returns the objects a git message names, by id or (newer git) only by their file.
func oidsIn(msg string) []string {
	ids := reOid.FindAllString(reOidPath.ReplaceAllString(msg, "$1$2"), -1)
	slices.Sort(ids)
	return slices.Compact(ids)
}

// unreadable is a git history or tree with damaged or missing objects.
type unreadable struct {
	What string
	Oids []string
	Err  error
}

func (e *unreadable) Error() string {
	s := e.What + " can't be read"
	if len(e.Oids) > 0 {
		s += " (git object " + shortID(e.Oids[0]) + " is damaged or missing)"
	}
	return s
}

func (e *unreadable) Unwrap() error { return e.Err }

func newUnreadable(what string, err error) *unreadable {
	return &unreadable{What: what, Oids: oidsIn(err.Error()), Err: err}
}

// missingObjects returns the ids git can't read, by their headers. (With a custom format
// that asks for no type or size, git would not open the objects at all.)
func missingObjects(ctx context.Context, root string, oids []string) ([]string, error) {
	if len(oids) == 0 {
		return nil, nil
	}
	out, err := gitCmdIn(ctx, root, nil, strings.Join(oids, "\n")+"\n", "cat-file", "--batch-check")
	if err != nil {
		return nil, err
	}
	var bad []string
	for _, l := range strings.Split(out, "\n") {
		if id, ok := strings.CutSuffix(l, " missing"); ok {
			bad = append(bad, id)
		}
	}
	return bad, nil
}

// checkHistory reports whether every object that tip adds on top of base ("" = nothing) can
// be read. The error is an *unreadable naming what.
func checkHistory(ctx context.Context, root, tip, base, what string) error {
	args := []string{"rev-list", "--objects", tip}
	if base != "" {
		args = append(args, "^"+base)
	}
	out, err := gitCmd(ctx, root, args...)
	if err != nil {
		return newUnreadable(what, err)
	}
	var oids []string
	for _, l := range strings.Split(out, "\n") {
		if id, _, _ := strings.Cut(l, " "); id != "" {
			oids = append(oids, id)
		}
	}
	bad, err := missingObjects(ctx, root, oids)
	if err != nil {
		return newUnreadable(what, err)
	}
	if len(bad) > 0 {
		return &unreadable{What: what, Oids: bad}
	}
	return nil
}

// treeBlobs maps each path of a tree to "mode blob".
func treeBlobs(ctx context.Context, root, tree string) (map[string]string, error) {
	raw, err := gitCmd(ctx, root, "ls-tree", "-r", "-z", tree)
	if err != nil {
		return nil, newUnreadable("tree "+shortID(tree), err)
	}
	out := map[string]string{}
	for _, rec := range strings.Split(raw, "\x00") {
		meta, path, ok := strings.Cut(rec, "\t")
		if f := strings.Fields(meta); ok && len(f) == 3 {
			out[path] = f[0] + " " + f[2]
		}
	}
	return out, nil
}

func blobOf(entry string) string { _, b, _ := strings.Cut(entry, " "); return b }

// checkTree reports whether a tree and everything in it can be read.
func checkTree(ctx context.Context, root, tree string) error {
	ents, err := treeBlobs(ctx, root, tree)
	if err != nil {
		return err
	}
	bad, err := missingObjects(ctx, root, blobIDs(ents))
	if err != nil {
		return newUnreadable("tree "+shortID(tree), err)
	}
	if len(bad) > 0 {
		return &unreadable{What: "tree " + shortID(tree), Oids: bad}
	}
	return nil
}

func blobIDs(ents map[string]string) []string {
	var ids []string
	for _, e := range ents {
		if b := blobOf(e); b != "" && !strings.HasPrefix(e, "160000 ") { // a submodule's commit lives elsewhere
			ids = append(ids, b)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// setAside moves a damaged loose object (or ref file) out of git's way, into
// <git dir>/ship-damaged/. git keeps an existing object file even when it is empty, so
// without this the same content could never be written again. A readable object is never
// touched. It reports whether something moved.
func setAside(ctx context.Context, root, oid string) bool {
	if !reOid.MatchString(oid) {
		return false
	}
	if _, err := gitCmd(ctx, root, "cat-file", "-t", oid); err == nil {
		return false
	}
	return moveAside(ctx, root, filepath.Join("objects", oid[:2], oid[2:]), oid)
}

func moveAside(ctx context.Context, root, gitPath, name string) bool {
	common, err := gitRead(ctx, root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return false
	}
	from := filepath.Join(common, gitPath)
	if fi, err := os.Lstat(from); err != nil || !fi.Mode().IsRegular() {
		return false
	}
	dir := filepath.Join(common, "ship-damaged")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	return os.Rename(from, filepath.Join(dir, fmt.Sprintf("%s.%d", name, time.Now().UnixNano()))) == nil
}

// healBlobs writes the damaged blobs among ents again from the checkout, for each path whose
// file still has exactly that content. It returns the paths it could not restore.
func healBlobs(ctx context.Context, root string, ents map[string]string) ([]string, error) {
	bad, err := missingObjects(ctx, root, blobIDs(ents))
	if err != nil || len(bad) == 0 {
		return nil, err
	}
	var paths, lost []string
	for p, e := range ents {
		if slices.Contains(bad, blobOf(e)) {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	restored := map[string]bool{}
	for _, p := range paths {
		if want := blobOf(ents[p]); !restored[want] {
			restored[want] = healBlob(ctx, root, p, want)
		}
	}
	for _, p := range paths {
		if !restored[blobOf(ents[p])] {
			lost = append(lost, p)
		}
	}
	return lost, nil
}

func healBlob(ctx context.Context, root, path, want string) bool {
	id, err := hashFile(ctx, root, path, false)
	if err != nil || id != want {
		return false
	}
	setAside(ctx, root, want)
	id, err = hashFile(ctx, root, path, true)
	return err == nil && id == want
}

// hashFile is the blob id of a checkout file ("" when there is none), written to git with write.
func hashFile(ctx context.Context, root, path string, write bool) (string, error) {
	full := filepath.Join(root, filepath.FromSlash(path))
	fi, err := os.Lstat(full)
	if errors.Is(err, os.ErrNotExist) || err == nil && fi.IsDir() {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	args := []string{"hash-object"}
	if write {
		args = append(args, "-w")
	}
	if fi.Mode()&os.ModeSymlink != 0 { // a link's blob is its target
		to, err := os.Readlink(full)
		if err != nil {
			return "", err
		}
		out, err := gitCmdIn(ctx, root, nil, to, append(args, "--stdin")...)
		return strings.TrimSpace(out), err
	}
	return gitRead(ctx, root, append(args, "--path="+path, "--", path)...)
}

// healCheckout makes the checkout's snapshot readable: its objects are written again where a
// crash damaged them (the files themselves are the source). It returns the snapshot's tree.
func (e *Engine) healCheckout(ctx context.Context, root string, c policy.Charter) (string, error) {
	compute := func() (string, error) {
		snap, err := snapshot.Compute(ctx, root, c.ExtraInputs, c.Scratch, e.tmpDir())
		if err != nil {
			return "", err
		}
		ents, err := treeBlobs(ctx, root, snap.Tree)
		if err != nil {
			return "", err
		}
		if lost, err := healBlobs(ctx, root, ents); err != nil {
			return "", err
		} else if len(lost) > 0 {
			return "", fmt.Errorf("the git copies of %s are damaged and could not be written again", listFiles(lost, 5))
		}
		return snap.Tree, nil
	}
	last := ""
	for {
		tree, err := settle(ctx, root, compute)
		if err == nil || err.Error() == last {
			return tree, err
		}
		// A tracked file whose blob is gone: git names the path, the checkout has the content.
		last = err.Error()
		if m := reInvalidObject.FindStringSubmatch(last); m == nil || !healBlob(ctx, root, m[2], m[1]) {
			return "", err
		}
	}
}

var reInvalidObject = regexp.MustCompile(`invalid object \d+ ([0-9a-f]{40,64}) for '([^']+)'`)

// buildReadable is buildCommit whose result was read back: damaged objects the commit reuses
// are written again (files from the checkout, trees by git itself). lost names files whose
// recorded content is in neither git nor the checkout.
func buildReadable(ctx context.Context, root string, who []string, parent, msg string, files []string, ents map[string]string) (commit string, lost []string, err error) {
	want := map[string]string{}
	for _, f := range files {
		if ents[f] != "" {
			want[f] = ents[f]
		}
	}
	if lost, err = healBlobs(ctx, root, want); err != nil || len(lost) > 0 {
		return "", lost, err
	}
	commit, err = settle(ctx, root, func() (string, error) {
		c, err := buildCommit(ctx, root, who, parent, msg, files, ents)
		if err != nil {
			return "", err
		}
		return c, checkHistory(ctx, root, c, parent, "the new commit")
	})
	return commit, nil, err
}

// settle runs build until its result can be read, moving aside each damaged object it
// names: git reuses an object file that exists, so a damaged one is written again only once
// it is out of the way. It gives up when nothing more can be moved.
func settle(ctx context.Context, root string, build func() (string, error)) (string, error) {
	for {
		id, err := build()
		if err == nil {
			return id, nil
		}
		moved := false
		for _, oid := range oidsIn(errorChain(err)) {
			moved = setAside(ctx, root, oid) || moved
		}
		if !moved {
			return "", err
		}
	}
}

// errorChain is an error's text with the git output beneath an *unreadable.
func errorChain(err error) string {
	s := err.Error()
	var u *unreadable
	if errors.As(err, &u) {
		s += " " + strings.Join(u.Oids, " ")
		if u.Err != nil {
			s += " " + u.Err.Error()
		}
	}
	return s
}

// ---------- hidden refs ----------

// keepRef names the hidden ref that holds an item's base or finish tree, so git's own
// housekeeping can't remove it.
func keepRef(item, kind string) string { return "refs/ship/tree/" + item + "/" + kind }

func (h *handle) keepTree(ctx context.Context, kind, tree string) {
	if tree == "" {
		return
	}
	if _, err := gitCmd(ctx, h.st.Root, "update-ref", keepRef(h.st.Item, kind), tree); err != nil {
		h.trace(trace.Line{Kind: trace.KindGit, Event: "keep_failed", Error: true, Text: trace.Text(err.Error())})
	}
}

// dropTrees removes the hidden refs of items whose work has landed or was given up.
func dropTrees(ctx context.Context, root string, items ...string) {
	for _, it := range items {
		refs, _ := gitCmd(ctx, root, "for-each-ref", "--format=%(refname)", keepRef(it, ""))
		for _, ref := range strings.Fields(refs) {
			_, _ = gitCmd(ctx, root, "update-ref", "-d", ref)
		}
	}
}

// ---------- an item's base ----------

// ensureBase checks that the item's base tree can be read, writing its objects again from
// the checkout where that is enough. A base that is really lost is replaced: the files this
// item's tasks may write are compared with the run's branch, everything else counts as
// unchanged. It returns a line for the Lead when it changed something.
func (h *handle) ensureBase(ctx context.Context) (string, error) {
	st := h.st
	bad := func(tree string) bool { return tree != "" && checkTree(ctx, st.Root, tree) != nil }
	if !bad(st.BaseTree) && !bad(st.LoweredTree) {
		return "", nil
	}
	cur, err := h.e.healCheckout(ctx, st.Root, h.runCharter(ctx))
	if err != nil {
		return "", fmt.Errorf("the files %s started from can't be read, and neither can your checkout's: %w", st.Item, err)
	}
	for _, tree := range []string{st.BaseTree, st.LoweredTree} {
		if tree != "" {
			if ents, err := treeBlobs(ctx, st.Root, tree); err == nil {
				if _, err := healBlobs(ctx, st.Root, ents); err != nil {
					return "", err
				}
			}
		}
	}
	if !bad(st.BaseTree) && !bad(st.LoweredTree) {
		h.trace(trace.Line{Kind: trace.KindGit, Event: "healed", Text: trace.Text("base of " + st.Item)})
		return "", nil
	}
	tree, from, err := h.newBase(ctx, cur)
	if err != nil {
		return "", fmt.Errorf("the files %s started from were lost, and no new starting point could be made: %w", st.Item, err)
	}
	if err := h.append("item_rebased", "", ItemRebased{Tree: tree, Was: st.BaseTree, From: from}); err != nil {
		return "", err
	}
	h.keepTree(ctx, "base", tree)
	return fmt.Sprintf("SHIP's record of the files %s started from was lost in a crash. It now compares with %s instead; nothing in your checkout changed.", cmpOr(st.SpecPart, st.Item), from), nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// newBase makes a base tree for an item whose own is lost. from says what it compares with.
func (h *handle) newBase(ctx context.Context, cur string) (tree, from string, err error) {
	st := h.st
	ref := ""
	if st.SpecRole == "part" {
		if branch := h.shipBranch(ctx); branch != "" {
			if tip, err := refTip(ctx, st.Root, "refs/heads/"+branch); err == nil && tip != "" && checkTree(ctx, st.Root, tip) == nil {
				ref, from = tip, "the branch "+branch
			}
		}
	}
	for _, c := range []string{st.BaseCommit, "HEAD"} {
		if ref == "" && c != "" {
			if t, err := refTip(ctx, st.Root, c); err == nil && t != "" && checkTree(ctx, st.Root, t) == nil {
				ref, from = t, "commit "+shortID(t)
			}
		}
	}
	was := map[string]string{}
	if ref != "" {
		if was, err = treeBlobs(ctx, st.Root, ref); err != nil {
			return "", "", err
		}
	} else {
		from = "an empty project"
	}
	if len(st.Tasks) == 0 {
		if ref == "" {
			return "", from, errors.New("the repository has no readable commit to compare with")
		}
		t, err := gitRead(ctx, st.Root, "rev-parse", ref+"^{tree}")
		return t, from, err
	}
	now, err := treeBlobs(ctx, st.Root, cur)
	if err != nil {
		return "", "", err
	}
	var files []string
	for _, m := range []map[string]string{now, was} {
		for f := range m {
			if now[f] != was[f] && writerOf(st.Tasks, f) != "" && !slices.Contains(files, f) {
				files = append(files, f)
			}
		}
	}
	t, err := settle(ctx, st.Root, func() (string, error) {
		t, err := buildTree(ctx, st.Root, cur, files, was)
		if err != nil {
			return "", err
		}
		return t, checkTree(ctx, st.Root, t)
	})
	return t, from, err
}

// ItemRebased is the event item_rebased: the item's lost base tree was replaced.
type ItemRebased struct {
	Tree string `json:"tree"`
	Was  string `json:"was,omitempty"`
	From string `json:"from,omitempty"`
}

// ---------- closing a part ----------

// closePart records a finished part's summary and commits it to the run's branch, in the
// call that finished it. Both steps are skipped once done. A failure is kept in
// closeErr: the finish stands, the result says NOT COMMITTED and ship_next tries again.
func (h *handle) closePart(ctx context.Context) {
	h.closeErr = nil
	if h.st.SpecRole != "part" || !finished(h.st) {
		return
	}
	h.closeErr = func() error {
		if h.st.PartSummary == "" {
			if _, err := h.recordPartSummary(ctx); err != nil {
				return err
			}
		}
		if h.charter.SpecCommit() != "branch" {
			return nil
		}
		if h.st.BranchCommit == nil {
			if v := h.e.specViewOf(h.pid, h.st.Spec); v.planned != nil && v.planned.run() == h.st.run() {
				if rep, err := h.e.repairRun(ctx, v, h.charter); err != nil {
					return err
				} else if rep.Ask != "" {
					return errors.New(rep.Ask)
				}
			}
			if _, err := h.commitToBranch(ctx, h.shipBranch(ctx), ""); err != nil {
				return err
			}
		}
		return nil
	}()
}

// commitLine says what became of a finished part's commit, or "".
func (h *handle) commitLine() string {
	bc := h.st.BranchCommit
	switch {
	case h.closeErr != nil:
		return h.st.SpecPart + " is NOT COMMITTED: " + h.closeErr.Error() + ". Tell the owner; ship_next tries again."
	case h.st.SpecRole != "part" || !finished(h.st) || bc == nil:
		return ""
	}
	return h.st.SpecPart + ": " + bc.line() + "."
}

// specProblems is what keeps a spec whose parts all finished from being verified: a part
// without a commit, a branch git can't read, or a file of the plan that isn't on the branch.
// It is empty when spec commits are off, or when the run has landed.
func (h *handle) specProblems(ctx context.Context, v *specView, plan spec.Plan) []string {
	if h.charter.SpecCommit() != "branch" || v.planned == nil {
		return nil
	}
	run, root := v.planned.run(), h.st.Root
	var out, open []string
	for _, p := range plan.Parts {
		if st := v.parts[p.ID]; st != nil && st.run() == run && finished(st) && st.BranchCommit == nil {
			open = append(open, p.ID)
		}
	}
	if len(open) > 0 {
		out = append(out, fmt.Sprintf("%s finished but has no commit yet: call ship_next, it commits it.", joinAnd(open)))
	}
	parts := v.committedParts(run)
	if len(parts) == 0 {
		return out
	}
	bc := parts[len(parts)-1].BranchCommit
	if _, err := gitCmd(ctx, root, "merge-base", "--is-ancestor", bc.Commit, "HEAD"); err == nil {
		return out // landed: the owner's own branch has it
	}
	tip, err := refTip(ctx, root, "refs/heads/"+bc.Branch)
	switch {
	case err == nil && tip == "":
		err = fmt.Errorf("the branch %s is gone", bc.Branch)
	case err == nil:
		err = checkHistory(ctx, root, tip, parts[0].BranchCommit.Base, bc.Branch)
	}
	if err != nil {
		return append(out, err.Error()+": call ship_next, it repairs the branch.")
	}
	if len(open) > 0 {
		return out // their files are the ones that differ
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		return append(out, "The checkout can't be read: "+err.Error()+".")
	}
	now, err := treeBlobs(ctx, root, snap.Tree)
	if err != nil {
		return append(out, "The checkout can't be read: "+err.Error()+".")
	}
	was, err := treeBlobs(ctx, root, tip)
	if err != nil {
		return append(out, err.Error()+".")
	}
	var tasks, waiting []Task
	for _, st := range v.parts {
		if st.run() != run {
			continue
		}
		tasks = append(tasks, st.Tasks...)
		if !finished(st) { // its files come to the branch when the part finishes
			waiting = append(waiting, st.Tasks...)
		}
	}
	var differ []string
	for _, m := range []map[string]string{now, was} {
		for f := range m {
			if now[f] != was[f] && !slices.Contains(differ, f) && writerOf(tasks, f) != "" && writerOf(waiting, f) == "" {
				differ = append(differ, f)
			}
		}
	}
	if len(differ) > 0 {
		slices.Sort(differ)
		out = append(out, fmt.Sprintf("Files of the plan differ from %s, so they are not committed: %s. The owner puts them back, or starts a new item for that change.", bc.Branch, listFiles(differ, 8)))
	}
	return out
}

// landLine says where the finished run is and what the owner's own branch still needs.
func (h *handle) landLine(ctx context.Context, bc *BranchCommit) (line string, moves bool) {
	name := cmpOr(h.gitOut(ctx, "symbolic-ref", "--short", "-q", "HEAD"), "Your checkout (no branch)")
	out := fmt.Sprintf("Committed on branch %s (tip %s).", bc.Branch, shortID(bc.Commit))
	if _, err := gitCmd(ctx, h.st.Root, "merge-base", "--is-ancestor", bc.Commit, "HEAD"); err == nil {
		return out + " " + name + " has it already.", false
	}
	return out + fmt.Sprintf(" %s has not moved yet. Say yes here to move it to %s, with no new commits, or run `ship commit --spec %s` in your own terminal.", name, bc.Branch, h.st.Spec), true
}

// ---------- the run's branch ----------

// runRepair is what repairRun did, or the question it needs answered.
type runRepair struct {
	Said string
	Ask  string
}

// committedParts are the run's parts with a recorded commit, oldest first.
func (v *specView) committedParts(run string) []*State {
	var out []*State
	for _, st := range v.parts {
		if bc := st.BranchCommit; bc != nil && bc.Run == run && bc.Commit != "" && !bc.None {
			out = append(out, st)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out
}

// repairRun checks that the run's branch can be read, back to where the run started, and
// repairs it when a crash damaged it: a lost branch is set back to its last recorded commit
// and lost commits are built again from the parts' recorded finish trees (or the checkout).
// What can't be rebuilt becomes a question that names the part and the files.
func (e *Engine) repairRun(ctx context.Context, v *specView, c policy.Charter) (runRepair, error) {
	var res runRepair
	if v.planned == nil {
		return res, nil
	}
	run := v.planned.run()
	parts := v.committedParts(run)
	if err := e.dropUnrecorded(ctx, v, run, parts); err != nil {
		return res, err
	}
	if len(parts) == 0 {
		return res, nil
	}
	root, last := v.root, parts[len(parts)-1].BranchCommit
	base, ref := parts[0].BranchCommit.Base, "refs/heads/"+last.Branch
	tip, terr := refTip(ctx, root, ref)
	if terr == nil && tip == "" {
		// The owner may have deleted the branch after landing it.
		if _, err := gitCmd(ctx, root, "merge-base", "--is-ancestor", last.Commit, "HEAD"); err == nil {
			return res, nil
		}
	}
	if terr == nil && tip != "" && checkHistory(ctx, root, tip, base, last.Branch) == nil {
		return res, nil
	}
	if terr == nil && tip != "" && tip != last.Commit {
		if _, err := gitCmd(ctx, root, "cat-file", "-e", tip+"^{commit}"); err == nil {
			res.Ask = fmt.Sprintf("The branch %s has a commit SHIP didn't make (%s) on top of history that git can't read any more. SHIP won't move the branch away from that commit. Tell the owner: copy what that commit holds somewhere safe and point %s back at %s, then say continue.", last.Branch, shortID(tip), last.Branch, shortID(last.Commit))
			return res, nil
		}
	}
	if base != "" {
		if err := checkHistory(ctx, root, base, base+"^@", "the commit your branch was on"); err != nil {
			if _, e2 := gitCmd(ctx, root, "cat-file", "-e", base+"^{tree}"); e2 != nil {
				res.Ask = fmt.Sprintf("The commit this run started from (%s, your own history) can't be read any more, so SHIP can't rebuild %s on it. Restore it from another clone or a backup, then say continue.", shortID(base), last.Branch)
				return res, nil
			}
		}
	}
	// Writing the checkout's objects again repairs most of it: the last part's files are there.
	_, _ = e.healCheckout(ctx, root, withAssets(ctx, c, root, parts[len(parts)-1].RunAssets))
	parent, moved := base, false
	var rebuilt []string
	for i, st := range parts {
		bc := st.BranchCommit
		prev := base
		if i > 0 {
			prev = parts[i-1].BranchCommit.Commit
		}
		if !moved && checkHistory(ctx, root, bc.Commit, prev, bc.Branch) == nil {
			parent = bc.Commit
			continue
		}
		moved = true
		setAside(ctx, root, bc.Commit)
		commit, lost, err := e.rebuildPart(ctx, st, c, parent)
		switch {
		case len(lost) > 0:
			res.Ask = fmt.Sprintf("%s's commit on %s was lost in a crash, and the version of %s that %s finished with is in neither git nor your checkout. Put that version back (an editor's history or a backup may have it), then say continue. Nothing was changed.", st.SpecPart, bc.Branch, listFiles(lost, 6), st.SpecPart)
			return res, nil
		case err != nil:
			res.Ask = fmt.Sprintf("%s's commit on %s was lost in a crash and SHIP could not build it again: %s. Nothing was changed.", st.SpecPart, bc.Branch, clip(err.Error(), 300))
			return res, nil
		}
		parts[i] = withCommit(st, commit)
		rebuilt = append(rebuilt, st.SpecPart)
		parent = commit
	}
	if terr != nil {
		moveAside(ctx, root, ref, strings.ReplaceAll(last.Branch, "/", "-")+".ref")
		tip = ""
	}
	if tip != parent {
		if _, err := gitCmd(ctx, root, "update-ref", "-m", "ship: repaired after a crash", ref, parent, tip); err != nil {
			return res, fmt.Errorf("the repaired branch %s could not be set: %w", last.Branch, err)
		}
	}
	for _, st := range parts {
		if !slices.Contains(rebuilt, st.SpecPart) {
			continue
		}
		if err := e.recordCommit(ctx, st.Item, *st.BranchCommit); err != nil {
			return res, err
		}
	}
	if len(rebuilt) == 0 {
		res.Said = fmt.Sprintf("The branch %s was lost in a crash; SHIP rebuilt it from its recorded commits.", last.Branch)
	} else {
		res.Said = fmt.Sprintf("Git lost part of %s in a crash; SHIP rebuilt the commit of %s from the recorded files.", last.Branch, joinAnd(rebuilt))
	}
	e.TraceItem(parts[len(parts)-1].Item, trace.Line{Kind: trace.KindGit, Event: "repaired", Text: trace.Text(res.Said)})
	return res, nil
}

// dropUnrecorded takes back a part's commit that a crash cut off: the branch had moved to it,
// SHIP hadn't recorded it yet, and git can't read it. The part's recorded intent names the
// branch and where it was, so the branch goes back there (or goes away, when the part made
// it) and the part is committed again under the same name. A commit that can be read is
// left alone: commitToBranch finds it by its trailers.
func (e *Engine) dropUnrecorded(ctx context.Context, v *specView, run string, parts []*State) error {
	var st *State
	var ef *Effect
	for _, s := range v.parts {
		if s.run() == run && finished(s) && s.BranchCommit == nil {
			for _, id := range s.EffectOrder {
				if x := s.Effects[id]; x != nil && x.Op == "branch_commit" {
					st, ef = s, x
				}
			}
		}
	}
	if st == nil {
		return nil
	}
	branch, from := ef.Args["branch"], ef.Args["from"]
	if len(parts) > 0 && from != parts[len(parts)-1].BranchCommit.Commit {
		return nil
	}
	root, ref := v.root, "refs/heads/"+branch
	tip, terr := refTip(ctx, root, ref)
	if terr == nil {
		if tip == "" || tip == from {
			return nil
		}
		err := checkHistory(ctx, root, tip, from, branch)
		if err == nil {
			return nil
		}
		if !slices.Contains(reOid.FindAllString(errorChain(err), -1), tip) {
			// The commit itself can be read: it is this part's only if it says so.
			body, err := gitRead(ctx, root, "log", "-1", "--format=on %P%n%B", tip)
			if err != nil || !strings.HasPrefix(body, "on "+from+"\n") || !strings.Contains(body, "\nShip-Run: "+run+"\nShip-Part: "+st.SpecPart) {
				return nil
			}
		}
	}
	back := from
	if len(parts) == 0 {
		back = "" // the run's first commit made the branch
	}
	if terr != nil {
		moveAside(ctx, root, ref, strings.ReplaceAll(branch, "/", "-")+".ref")
		tip = ""
	}
	var err error
	switch {
	case back != "":
		_, err = gitCmd(ctx, root, "update-ref", "-m", "ship: repaired after a crash", ref, back, tip)
	case tip != "":
		_, err = gitCmd(ctx, root, "update-ref", "-d", ref, tip)
	}
	if err != nil {
		return fmt.Errorf("the branch %s could not be set back after a crash: %w", branch, err)
	}
	setAside(ctx, root, tip)
	e.TraceItem(st.Item, trace.Line{Kind: trace.KindGit, Event: "repaired", Text: trace.Text(fmt.Sprintf("%s's commit %s on %s was lost before it was recorded; it is made again", st.SpecPart, shortID(tip), branch))})
	return nil
}

func withCommit(st *State, commit string) *State {
	s, bc := *st, *st.BranchCommit
	bc.Commit, bc.Rebuilt = commit, st.BranchCommit.Commit
	s.BranchCommit = &bc
	return &s
}

func (e *Engine) recordCommit(ctx context.Context, item string, bc BranchCommit) error {
	release, err := e.begin(item, "a branch repair")
	if err != nil {
		return err
	}
	defer release()
	h, err := e.open(item, true, true) // a finished item: no session is working on it
	if err != nil {
		return err
	}
	defer h.log.Release(h.w)
	return h.append("branch_commit", "", bc)
}

// rebuildPart builds a part's commit again on parent from its recorded finish tree.
func (e *Engine) rebuildPart(ctx context.Context, st *State, c policy.Charter, parent string) (commit string, lost []string, err error) {
	if st.LastFinish == nil || st.LastFinish.Tree == "" {
		return "", nil, errors.New("it has no recorded finish")
	}
	tree := st.LastFinish.Tree
	var files []string
	for _, id := range st.EffectOrder {
		if ef := st.Effects[id]; ef != nil && ef.Op == "branch_commit" && ef.Args["files"] != "" {
			files = strings.Split(ef.Args["files"], "\n")
		}
	}
	ents, err := treeBlobs(ctx, st.Root, tree)
	if err != nil {
		cur, herr := e.healCheckout(ctx, st.Root, withAssets(ctx, c, st.Root, st.RunAssets))
		if herr != nil || cur != tree {
			return "", nil, fmt.Errorf("the record of its finished files is gone too, and your checkout has moved on since (%w)", err)
		}
		if ents, err = treeBlobs(ctx, st.Root, tree); err != nil {
			return "", nil, err
		}
	}
	if len(files) == 0 {
		h := &handle{e: e, pid: st.Project, st: st}
		if files, err = ownFiles(ctx, h, st); err != nil {
			return "", nil, err
		}
	}
	return buildReadable(ctx, st.Root, commitIdentity(ctx, st.Root), parent, partMessage(st, DraftCommitMessage(st)), files, ents)
}
