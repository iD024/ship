package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/record"
	"github.com/iD024/ship/internal/trace"
)

// One Builder builds a part, in the checkout, with the host's own edit tools. SHIP hands it
// a file, compares the checkout before and after, runs the commands and the checks, and
// hands what fails to the same Builder as another file. It has no SHIP tools to wait for
// and no terminal. A Builder that does nothing twice leaves the part to the Lead.

const agentBuilder = "ship-builder"

const (
	workTask   = "task"
	workFix    = "fix"
	workAnswer = "answer" // the answer to its question: the file stays the same

	idleHandouts = 2 // so many in a row without a change, and the Lead builds
	fixRounds    = 2 // unless the charter's conduct.fix_attempts says otherwise
)

// Handout is the event handout: work given to the part's Builder.
type Handout struct {
	N     int      `json:"n"`
	Kind  string   `json:"kind"`            // task | fix | answer
	Again bool     `json:"again,omitempty"` // the same file once more, the last Builder did nothing
	File  string   `json:"file"`
	Tasks []string `json:"tasks"`
	Also  []string `json:"also,omitempty"` // files outside the part a fix may change
	Tree  string   `json:"tree"`           // the checkout before
	// Own are SHIP's settings and git's hooks before, by path: git may ignore them.
	Own map[string]string `json:"own,omitempty"`

	TS   time.Time `json:"-"`
	Back *Handback `json:"-"`
}

// Handback is the event handback: what came of the handout N.
type Handback struct {
	N       int      `json:"n"`
	Done    bool     `json:"done,omitempty"` // it reported DONE
	Blocked string   `json:"blocked,omitempty"`
	Skipped string   `json:"skipped,omitempty"`
	Risks   string   `json:"risks,omitempty"`
	Changed []string `json:"changed,omitempty"` // the part's files that changed meanwhile
	PutBack []string `json:"put_back,omitempty"`
	Kept    string   `json:"kept,omitempty"` // the ref with the files that were put back
	Asked   []string `json:"asked,omitempty"`
}

func foldHandout(s *State, e record.Event) {
	if p, ok := decoded[Handout](e); ok {
		p.TS = e.TS
		s.Handouts = append(s.Handouts, &p)
	}
}

func foldHandback(s *State, e record.Event) {
	p, ok := decoded[Handback](e)
	if o := s.lastHandout(); ok && o != nil && o.N == p.N {
		o.Back = &p
		if len(p.Changed) > 0 {
			s.ReworkSeq = e.Seq
		}
	}
}

func (s *State) lastHandout() *Handout {
	if len(s.Handouts) == 0 {
		return nil
	}
	return s.Handouts[len(s.Handouts)-1]
}

// builderOut reports whether the part's Builder has work it hasn't answered.
func (s *State) builderOut() bool {
	o := s.lastHandout()
	return s.oneBuilder() && o != nil && o.Back == nil
}

// idle is how many handouts in a row came back without a change.
func (s *State) idle() int {
	n := 0
	for i := len(s.Handouts) - 1; i >= 0; i-- {
		if o := s.Handouts[i]; o.Back == nil || len(o.Back.Changed) > 0 || o.answered() {
			break
		}
		n++
	}
	return n
}

// reAboutCheck is a Builder's question about how its work is checked, not about the work.
var reAboutCheck = regexp.MustCompile(`(?i)\b(checks?|tests?|command)\b`)

// answered reports whether the Builder went on after the answer to its question. It may
// have had nothing left to change.
func (o *Handout) answered() bool { return o.Kind == workAnswer && o.Back != nil && o.Back.Done }

// builderChanged are the part's files its Builder changed so far.
func (s *State) builderChanged() []string {
	var out []string
	for _, o := range s.Handouts {
		if o.Back != nil {
			out = append(out, o.Back.Changed...)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// builderDisclosures is what the part's Builder said it skipped and sees as a risk.
func (s *State) builderDisclosures() string {
	var out []string
	for _, o := range s.Handouts {
		if b := o.Back; b != nil {
			for _, l := range []string{prefixed("skipped: ", b.Skipped), prefixed("risks: ", b.Risks)} {
				if l != "" && !slices.Contains(out, l) {
					out = append(out, l)
				}
			}
		}
	}
	return strings.Join(out, "\n")
}

// builderStep does the next thing for a part that its one Builder builds.
func (n *conductor) builderStep(ctx context.Context) (*NextResult, error) {
	h := n.h
	o := h.st.lastHandout()
	if o != nil && o.Back == nil {
		return n.takeBack(ctx, o)
	}
	if g := strings.TrimSpace(n.in.Fix); g != "" { // before the checks run once more
		if used, allowed := n.fixesUsed(); used >= allowed {
			if err := h.grantFix(g, n.in.Hint); err != nil {
				return nil, err
			}
		}
	}
	if o != nil && (o.Back.Blocked != "" || !o.Back.Done && len(o.Back.Changed) == 0) {
		return n.again(ctx, o)
	}
	waves := h.st.PartBuilder.Waves
	for i, w := range waves {
		var left []Task
		for _, id := range w.Tasks {
			if t, ok := h.task(id); ok && !h.st.Issued["done:"+id] && !h.st.Crew.inCheckout(id) {
				left = append(left, t)
			}
		}
		if len(left) == 0 {
			continue
		}
		if o == nil || !slices.Contains(o.Tasks, left[0].ID) {
			if why := h.checkScripts(left); why != "" {
				return n.ask(n.part.ID+" builder", n.part.ID+"'s Builder can't start: its checks run "+why+". It has no terminal. Add a setup command that creates it (for example `gradle wrapper`) to the part's setup in the plan, or create it yourself, then say continue.")
			}
			return n.handTasks(ctx, i, left)
		}
		// The last file's checks run with the part's own, in finishStep.
		check := i < len(waves)-1 || len(o.Back.Changed) == 0
		for _, t := range left {
			if failure, err := n.proveTask(ctx, t, check); err != nil {
				return nil, err
			} else if failure != "" {
				return n.handFix(ctx, n.part.ID+" build", failure, n.h.checkHint(), failure, nil)
			}
		}
	}
	return n.finishStep(ctx)
}

// proveTask runs the task's commands, and with check its criteria, in the checkout. It
// returns what failed; a task without a failure is recorded as done.
func (n *conductor) proveTask(ctx context.Context, t Task, check bool) (string, error) {
	h := n.h
	failure, outside, err := h.runLeadCommands(ctx, t)
	if err != nil || failure != "" {
		return failure, err
	}
	if len(outside) > 0 {
		n.said = append(n.said, fmt.Sprintf("%s's commands also changed %s, outside the task's files; they are still in your checkout.", t.ID, listFiles(outside, 6)))
	}
	type failed struct{ ids, checks, output string }
	var fails []*failed
	ran := map[string]*RunOutput{}
	for _, cr := range h.st.Criteria {
		if check && slices.Contains(t.Criteria, cr.ID) {
			f, err := h.runCrit(ctx, cr, "green", ran)
			if err != nil {
				return "", err
			}
			if f == "" {
				continue
			}
			i := slices.IndexFunc(fails, func(o *failed) bool { return o.checks == cr.Check && o.output == f })
			if i < 0 {
				fails = append(fails, &failed{cr.ID, cr.Check, f})
			} else { // criteria that share a command share its output
				fails[i].ids += ", " + cr.ID
			}
		}
	}
	if len(fails) > 0 {
		text := "Your checks fail in the checkout:"
		for _, f := range fails {
			text += fmt.Sprintf("\n%s (`%s`):\n%s", f.ids, f.checks, indent(f.output))
		}
		return text, nil
	}
	if err := h.append("conduct_step", "", ConductStep{Step: h.nextStep(), Action: "did", Packets: []string{"done:" + t.ID}, Task: t.ID}); err != nil {
		return "", err
	}
	return "", nil
}

// ---------- handing out ----------

func (h *handle) taskFileName(group int) string {
	suffix := ""
	if group > 0 {
		suffix = strconv.Itoa(group + 1)
	}
	return workDir(h.st.Item) + h.st.SpecPart + "-task" + suffix + ".md"
}

func (n *conductor) handTasks(ctx context.Context, group int, tasks []Task) (*NextResult, error) {
	h := n.h
	for _, t := range tasks {
		for i, c := range t.Pre {
			if h.st.setupDone(h.st.SpecPart, t.ID, i) {
				continue
			}
			if err := runSetupCmd(ctx, h, h.st.Root, SetupRun{Part: h.st.SpecPart, Task: t.ID, Index: i}, c); err != nil {
				return nil, err
			}
		}
	}
	return n.handOut(ctx, Handout{Kind: workTask, File: h.taskFileName(group), Tasks: taskIDs(tasks)}, h.taskFile(tasks))
}

// checkScripts names the scripts of the repository (./gradlew, ./check.sh) that the tasks'
// checks run and that are missing or not executable, or "".
func (h *handle) checkScripts(tasks []Task) string {
	var why []string
	for _, t := range tasks {
		for _, c := range h.st.Criteria {
			f := strings.Fields(c.Check)
			if !slices.Contains(t.Criteria, c.ID) || len(f) == 0 || !strings.HasPrefix(f[0], "./") {
				continue
			}
			w := ""
			if fi, err := os.Stat(filepath.Join(h.st.Root, c.Cwd, f[0])); err != nil {
				w = f[0] + ", which doesn't exist yet"
			} else if fi.Mode()&0o111 == 0 {
				w = f[0] + ", which is not executable"
			}
			if w != "" && !slices.Contains(why, w) {
				why = append(why, w)
			}
		}
	}
	return strings.Join(why, "; ")
}

func taskIDs(ts []Task) []string {
	var out []string
	for _, t := range ts {
		out = append(out, t.ID)
	}
	return out
}

// fixesUsed counts the fix rounds of the part, and allowed is how many it may have.
func (n *conductor) fixesUsed() (used, allowed int) {
	st := n.h.st
	for _, o := range st.Handouts {
		if o.Kind == workFix && !o.Again {
			used++
		}
	}
	allowed = fixRounds
	if n.h.charter.Conduct.FixAttempts != nil {
		allowed = n.h.charter.FixAttempts()
	}
	return used, allowed + len(st.FixGrants)
}

// handFix gives the Builder what fails (failure), or tells the owner what is missing when its
// rounds are used up. A Builder that changed nothing gets its last file again: a new one
// would say the same.
func (n *conductor) handFix(ctx context.Context, step, missing, hint, failure string, also []string) (*NextResult, error) {
	h := n.h
	if o := h.st.lastHandout(); o != nil && o.Back != nil && len(o.Back.Changed) == 0 && !o.answered() {
		return n.again(ctx, o)
	}
	used, allowed := n.fixesUsed()
	if used >= allowed {
		return n.fixesGone(step, missing, hint)
	}
	waves := h.st.PartBuilder.Waves
	task := h.taskFileName(0)
	if _, err := os.Stat(filepath.Join(h.st.Root, filepath.FromSlash(task))); err != nil { // the part came from an older version
		if err := h.writeWork(ctx, task, h.taskFile(h.st.Tasks)); err != nil {
			return nil, err
		}
	}
	tasks := waves[len(waves)-1].Tasks
	if o := h.st.lastHandout(); o != nil {
		tasks = o.Tasks
	}
	file := fmt.Sprintf("%s%s-fix%d.md", workDir(h.st.Item), h.st.SpecPart, used+1)
	return n.handOut(ctx, Handout{Kind: workFix, File: file, Tasks: tasks, Also: also}, h.fixFile(used+1, task, failure, h.grantNote(), also))
}

func (h *handle) grantFix(words, hint string) error {
	if slices.ContainsFunc(h.st.FixGrants, func(x FixGrant) bool { return x.Text == words }) {
		return nil
	}
	return h.append("fix_grant", "", FixGrant{Text: words, Hint: strings.TrimSpace(hint)})
}

// grantNote passes on the owner's "fix it" and the Lead's diagnosis.
func (h *handle) grantNote() string {
	if len(h.st.FixGrants) == 0 {
		return ""
	}
	g := h.st.FixGrants[len(h.st.FixGrants)-1]
	s := "\nThe owner asked for this fix: " + clip(g.Text, 200) + "\n"
	if g.Hint != "" {
		s += "The Lead's diagnosis (check it against the output, don't trust it): " + clip(g.Hint, 1200) + "\n"
	}
	return s + "\n"
}

// again follows up on a Builder that changed nothing or asked something: the same file once
// more, the answer to its question, or, when that didn't help either, the Lead.
func (n *conductor) again(ctx context.Context, o *Handout) (*NextResult, error) {
	h := n.h
	if h.st.idle() >= idleHandouts {
		why := whyIdle
		if o.Back.Blocked != "" {
			why = whyStuck
		}
		if err := h.append("part_builder", "", PartBuilder{Who: byLead, Why: why}); err != nil {
			return nil, err
		}
		n.said = append(n.said, fmt.Sprintf("You build %s: %s.", n.part.ID, why))
		return nil, nil
	}
	next := Handout{Kind: o.Kind, Again: true, File: o.File, Tasks: o.Tasks, Also: o.Also}
	if o.Back.Blocked != "" {
		next.Kind, next.Again = workAnswer, false
	}
	return n.handOut(ctx, next, "")
}

// handOut records the checkout as it is, writes the file (text "" keeps the one there) and
// tells the Lead whom to give it to.
func (n *conductor) handOut(ctx context.Context, o Handout, text string) (*NextResult, error) {
	h := n.h
	if text != "" {
		if err := h.writeWork(ctx, o.File, text); err != nil {
			return nil, err
		}
	}
	h.dropReport()
	snap, err := h.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	h.keepTree(ctx, "builder", snap.Tree)
	o.N, o.Tree, o.Own = len(h.st.Handouts)+1, snap.Tree, h.guarded(ctx)
	if err := h.append("handout", "", o); err != nil {
		return nil, err
	}
	l := h.traceLine(trace.KindConduct, "handout")
	l.Attempt, l.Reason, l.Text = o.N, o.Kind, trace.Text(o.File)
	h.trace(l)
	return n.showHandout(h.st.lastHandout())
}

func handoutKey(o *Handout) string { return "handout:" + strconv.Itoa(o.N) }

// showHandout is what the Lead does with handout o. Neither the work nor what failed is in it.
func (n *conductor) showHandout(o *Handout) (*NextResult, error) {
	id := n.part.ID
	then := fmt.Sprintf(" When it has answered, call ship_next(done=%q).", id)
	r := NextResult{packets: []string{handoutKey(o)}}
	if o.Kind == workAnswer {
		q := n.h.st.Handouts[len(n.h.st.Handouts)-2].Back.Blocked
		r.Action, r.Do = "do", fmt.Sprintf("%s's Builder asks: %s\nAnswer from the spec or the plan. If they don't say, ask the owner first.", id, clip(q, 200))
		r.Next = "Send the answer to the same Builder and tell it to go on." + then
		if reAboutCheck.MatchString(q) {
			r.Do += n.h.checkHint()
		}
		return n.emit(id+" builder question", r)
	}
	r.Action = "invoke"
	r.Invoke = []Invocation{{Agent: agentBuilder, Message: "Read `" + o.File + "` and do it."}}
	r.Next = "Start it with exactly this message; don't open the file." + then
	if o.N > 1 && !o.Again {
		r.Next = "Send this to the same Builder; it knows the part. If this conversation has none, start one with it." + then
	}
	step := id + " builder"
	if o.Kind == workFix {
		step = id + " fix"
	}
	return n.emit(step, r)
}

// ---------- taking back ----------

// takeBack waits for the answer to handout o and records what the Builder did.
func (n *conductor) takeBack(ctx context.Context, o *Handout) (*NextResult, error) {
	h := n.h
	if !h.st.Issued[handoutKey(o)] {
		return n.showHandout(o)
	}
	rep, err := &builderReport{Done: true}, error(nil)
	if !h.st.settledByOwner(o) {
		rep, err = n.awaitReport(ctx)
	}
	if err != nil {
		return nil, err
	}
	if rep == nil {
		return n.emit(n.part.ID+" builder", NextResult{Action: "wait", Next: fmt.Sprintf(
			"%s's Builder hasn't reported. If it is working, wait for its answer without polling. Once it has answered, or if this conversation has no such Builder, call ship_next(done=%q).", n.part.ID, n.part.ID)})
	}
	n.in.Done = ""
	snap, err := h.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	back, err := n.whatChanged(ctx, o, snap.Tree, rep.Files)
	if err != nil {
		return nil, err
	}
	back.N, back.Done, back.Blocked, back.Skipped, back.Risks = o.N, rep.Done, rep.Blocked, rep.Skipped, rep.Risks
	if len(back.PutBack) > 0 {
		kind := "builder-" + strconv.Itoa(o.N)
		h.keepTree(ctx, kind, snap.Tree)
		if err := h.putBack(ctx, o.Tree, back.PutBack); err != nil {
			return nil, err
		}
		back.Kept = keepRef(h.st.Item, kind)
		n.said = append(n.said, fmt.Sprintf("%s's Builder also changed %s, outside the part's files. SHIP put them back; its version is kept as %s.", n.part.ID, listFiles(back.PutBack, 4), back.Kept))
	}
	if err := h.append("handback", "", back); err != nil {
		return nil, err
	}
	if len(back.Asked) > 0 {
		return n.ask(n.part.ID+" builder", fmt.Sprintf("%s changed while %s's Builder worked, outside the part's files. Is that your edit? Then it stays, and the build goes on.", listFiles(back.Asked, 4), n.part.ID),
			"Ask the owner. If it isn't theirs, undo that change with your own tools. Then call ship_next.")
	}
	return nil, nil
}

// awaitReport waits for the Builder's report. It is nil when none came in time, and empty
// when the Lead says the Builder is done without one.
func (n *conductor) awaitReport(ctx context.Context) (*builderReport, error) {
	for {
		rep := n.h.builderReport()
		if rep == nil && strings.TrimSpace(n.in.Done) != "" {
			rep = &builderReport{}
		}
		left := min(time.Until(n.realUntil), n.until.Sub(n.e.Now()))
		if rep != nil || left <= 0 {
			return rep, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(min(left, n.e.nextPollEvery())):
		}
	}
}

// whatChanged sorts what changed in the checkout since handout o: the part's files, others
// that the report names (reported), and others the owner has to be asked about.
func (n *conductor) whatChanged(ctx context.Context, o *Handout, tree string, reported []string) (back Handback, err error) {
	h := n.h
	changed, err := h.repo().ChangedPaths(ctx, o.Tree, tree)
	if err != nil {
		return back, err
	}
	_, plan := specFilePaths(h.st.Spec)
	for _, f := range changed {
		switch {
		case strings.HasPrefix(f, ".ship/") || f == plan || o.Own[f] != "":
		case h.partMayWrite(o, f):
			back.Changed = append(back.Changed, f)
		case slices.Contains(reported, f):
			back.PutBack = append(back.PutBack, f)
		default:
			back.Asked = append(back.Asked, f)
		}
	}
	own := h.guarded(ctx)
	for _, files := range []map[string]string{o.Own, own} { // changed or gone, and new
		for f := range files {
			if own[f] != o.Own[f] {
				back.Asked = append(back.Asked, f)
			}
		}
	}
	slices.Sort(back.Asked)
	known := n.askedBefore()
	back.Asked = slices.DeleteFunc(slices.Compact(back.Asked), func(f string) bool { return slices.Contains(known, f) })
	return back, nil
}

// partMayWrite reports whether f belongs to the part, or to the fix that is out.
func (h *handle) partMayWrite(o *Handout, f string) bool {
	may := func(f string) bool {
		return slices.Contains(o.Also, f) || slices.ContainsFunc(h.st.Tasks, func(t Task) bool { return t.mayWrite(f) })
	}
	m := policy.LockfileManifest(f)
	return may(f) || m != "" && may(m)
}

// askedBefore are the files the owner was asked about in this run: once is enough.
func (n *conductor) askedBefore() []string {
	var out []string
	for _, st := range append(n.e.projectStates(n.pid), n.h.st) {
		for _, o := range st.Handouts {
			if o.Back != nil && st.run() == n.run {
				out = append(out, o.Back.Asked...)
			}
		}
	}
	return out
}

// guarded are SHIP's settings and git's hooks and configuration, by path, with a hash.
func (h *handle) guarded(ctx context.Context) map[string]string {
	out := map[string]string{}
	add := func(name, path string) {
		if b, err := os.ReadFile(path); err == nil {
			sum := sha256.Sum256(b)
			out[name] = hex.EncodeToString(sum[:8])
		}
	}
	for _, f := range protectedRel {
		add(f, filepath.Join(h.st.Root, filepath.FromSlash(f)))
	}
	if common, err := gitRead(ctx, h.st.Root, "rev-parse", "--path-format=absolute", "--git-common-dir"); err == nil {
		add(".git/config", filepath.Join(common, "config"))
		ents, _ := os.ReadDir(filepath.Join(common, "hooks"))
		for _, e := range ents {
			add(".git/hooks/"+e.Name(), filepath.Join(common, "hooks", e.Name()))
		}
	}
	return out
}

// putBack makes files what they are in tree, and removes those it doesn't have.
func (h *handle) putBack(ctx context.Context, tree string, files []string) error {
	root := h.st.Root
	had, err := treeBlobs(ctx, root, tree)
	if err != nil {
		return err
	}
	var restore []string
	for _, f := range files {
		if had[f] != "" {
			restore = append(restore, f)
			continue
		}
		p := filepath.Join(root, filepath.FromSlash(f))
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		for d := filepath.Dir(p); d != root && os.Remove(d) == nil; d = filepath.Dir(d) { // folders it made
		}
	}
	if len(restore) == 0 {
		return nil
	}
	index := filepath.Join(h.e.tmpDir(), "put-back-"+h.st.Item)
	defer os.Remove(index)
	env := []string{"GIT_INDEX_FILE=" + index}
	if _, err := gitCmdEnv(ctx, root, env, "read-tree", tree); err != nil {
		return err
	}
	_, err = gitCmdEnv(ctx, root, env, slices.Concat([]string{"checkout-index", "-f", "--"}, restore)...)
	return err
}

// builderNote tells the Lead what a Builder left in a part the Lead takes over.
func (s *State) builderNote() string {
	if len(s.Handouts) == 0 {
		return ""
	}
	return "A Builder was given this part first" + cmp.Or(prefixed(" and changed ", listFiles(s.builderChanged(), 12)), "") + ". Read what is in the checkout before you go on."
}
