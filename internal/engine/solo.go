package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/snapshot"
	"github.com/iD024/ship/internal/worktree"
)

// Who builds a spec part is one recorded setting. It is decided when the
// part starts and read by ship_next, ship_finish, `ship decide` and the status;
// the Builder file appearing or going away mid-part changes the next part only. Going
// solo changes it in any state, and a worktree with unreported work is saved before it goes.

const (
	byLead     = "lead"
	byBuilders = "builders"

	whyNoBuilders = "Builders can't be used here"
	whyCharter    = "the charter's spec.runner is \"lead\""
	whySoloRun    = "the owner switched this run to solo"
	whySoloPart   = "the owner switched this part to solo"
	whyNotSeen    = "the Builders SHIP installed don't start in this conversation"

	wentSolo = "the Lead went solo" // why a crew_solo event superseded an attempt
)

// PartBuilder is the event part_builder: who builds this part from here on, and why.
type PartBuilder struct {
	Who string `json:"who"` // lead | builders
	Why string `json:"why,omitempty"`
	// Waves is the part's layout, fixed when it started. A later switch to the Lead keeps it.
	Waves []PartWave `json:"waves,omitempty"`

	Session string    `json:"-"`
	TS      time.Time `json:"-"`
}

// leadBuilds reports whether the Lead builds this part's tasks in the checkout.
func (s *State) leadBuilds() bool { return s.PartBuilder != nil && s.PartBuilder.Who == byLead }

// byOwner reports whether the owner chose the setting.
func (b PartBuilder) byOwner() bool { return b.Why == whySoloRun || b.Why == whySoloPart }

// whoBuilds is the recorded setting, or what it is to be for a part that has none: one
// that starts now, or one an older version left part-way, whose log says who was at work.
func (h *handle) whoBuilds() PartBuilder {
	if h.st.PartBuilder != nil {
		return *h.st.PartBuilder
	}
	all := h.e.projectStates(h.pid)
	c := h.st.Crew
	handed := slices.ContainsFunc(h.st.Tasks, func(t Task) bool { return h.st.Issued["do:"+t.ID] })
	_, statErr := os.Stat(builderRolePath(h.st.Root))
	switch {
	case ownerSolo(all, h.st.run()) != "":
		return PartBuilder{Who: byLead, Why: whySoloRun}
	case c != nil && c.Solo != "":
		return PartBuilder{Who: byLead, Why: whySoloPart}
	case h.charter.SpecRunner() == "lead":
		return PartBuilder{Who: byLead, Why: whyCharter}
	case c != nil && len(c.Waves) > 0:
		return PartBuilder{Who: byBuilders}
	case handed, statErr != nil:
		return PartBuilder{Who: byLead, Why: whyNoBuilders}
	case slices.ContainsFunc(all, func(st *State) bool {
		return st.SpecRole == "part" && st.run() == h.st.run() && st.PartBuilder != nil && st.PartBuilder.Why == whyNotSeen && h.e.sameConversation(st.PartBuilder.Session, st.PartBuilder.TS)
	}):
		return PartBuilder{Who: byLead, Why: whyNotSeen}
	}
	return PartBuilder{Who: byBuilders}
}

// setBuilder records who builds the part and its waves, once its tasks are known. A plan
// that is replaced before anyone started on it is laid out again.
func (h *handle) setBuilder(ctx context.Context) error {
	st := h.st
	if st.SpecRole != "part" || len(st.Tasks) == 0 {
		return nil
	}
	if pb := st.PartBuilder; pb != nil {
		started := st.Crew != nil && len(st.Crew.Attempts) > 0
		if pb.byOwner() || started || len(pb.Waves) == 0 || pb.covers(st.Tasks) {
			return nil
		}
		st.PartBuilder = nil
	}
	return h.append("part_builder", "", h.partLayout(ctx))
}

// leadTakesPart switches the part to the Lead, in whatever state it is, and returns what
// happened to the Builders' files. Repeating it finishes what an interruption left.
func (h *handle) leadTakesPart(ctx context.Context, why, reason string) (string, error) {
	if h.st.SpecRole == "part" && !(h.st.leadBuilds() && h.st.PartBuilder.byOwner()) {
		if err := h.append("part_builder", "", PartBuilder{Who: byLead, Why: why}); err != nil {
			return "", err
		}
	}
	if c := h.st.Crew; c == nil || c.Solo == "" {
		if err := h.append("crew_solo", "", map[string]any{"reason": clip(reason, 300), "keeps": true}); err != nil {
			return "", err
		}
	}
	return h.settleSolo(ctx)
}

// oldCrewOut reports an item outside a spec whose Builders' work isn't in the checkout. Up
// to 0.3.10 a build or debug item could have a crew.
func (s *State) oldCrewOut() bool {
	c := s.Crew
	return s.SpecRole != "part" && c != nil && len(c.Waves) > 0 && c.Solo == "" && c.Apply == nil
}

// takeOverCall is the call that puts an old crew's work in the checkout.
func takeOverCall(s *State) string {
	return fmt.Sprintf("call ship_start(project=%s, item=%s), which puts it there; then build what is left yourself", s.Root, s.Item)
}

// takeOldCrew stops such a crew when its item resumes, and finishes a stop that was
// interrupted. It returns what happened to the Builders' files.
func (h *handle) takeOldCrew(ctx context.Context) (string, error) {
	c := h.st.Crew
	if !h.st.oldCrewOut() && (h.st.SpecRole == "part" || c == nil || !c.Keeps) {
		return "", nil
	}
	if _, err := h.recoverEffects(ctx); err != nil {
		return "", err
	}
	if !h.st.oldCrewOut() {
		return h.settleSolo(ctx)
	}
	said, err := h.goSolo(ctx, "SHIP runs Builders only for a spec's parts")
	said, _, _ = strings.Cut(said, "\nNext: ")
	return said, err
}

// ---------- files a removed worktree still held ----------

// SavedWork is the event work_saved: where an attempt's files went when its worktree was
// removed before it reported, or before its report was merged. The latest event counts.
type SavedWork struct {
	Packet string   `json:"packet"`
	Ref    string   `json:"ref,omitempty"`
	Commit string   `json:"commit,omitempty"`
	Files  []string `json:"files,omitempty"` // everything the attempt changed
	Put    []string `json:"put,omitempty"`   // files now in the checkout
	Why    string   `json:"why,omitempty"`   // why the others aren't
	Done   bool     `json:"done,omitempty"`  // SHIP has tried to put them in the checkout
	// Before is the ref that keeps the checkout from before, when a file it changed went in.
	Before string `json:"before,omitempty"`
}

// left are the files that are only in the saved copy.
func (w *SavedWork) left() []string {
	var out []string
	for _, f := range w.Files {
		if !slices.Contains(w.Put, f) {
			out = append(out, f)
		}
	}
	return out
}

// line tells the reader where task's files are; "" when it had none.
func (w *SavedWork) line(task string) string {
	if w == nil || len(w.Files) == 0 {
		return ""
	}
	var b strings.Builder
	if len(w.Put) > 0 {
		fmt.Fprintf(&b, "%s's files so far are in your checkout: %s.", task, listFiles(w.Put, 12))
		if w.Before != "" {
			fmt.Fprintf(&b, " They went in beside changes made here; your files from before that are kept in %s.", w.Before)
		}
	}
	if l := w.left(); len(l) > 0 {
		if b.Len() > 0 {
			b.WriteString(" ")
		}
		fmt.Fprintf(&b, "%s's files kept in %s: %s", task, w.Ref, listFiles(l, 12))
		if w.Why != "" {
			b.WriteString(" (" + w.Why + ")")
		}
		fmt.Fprintf(&b, ". See one with `git show %s:PATH`.", w.Ref)
	}
	return b.String()
}

func savedPrefix(item string) string { return "refs/ship/saved/" + item + "/" }

func savedRef(item string, a *TaskAttempt) string {
	return fmt.Sprintf("%s%s-%d", savedPrefix(item), a.Task, a.Attempt)
}

// saveWork commits what attempt a's worktree holds to its task branch and keeps that
// commit under a ref of its own. An attempt that changed nothing saves nothing.
func (e *Engine) saveWork(ctx context.Context, r worktree.Repo, item string, a *TaskAttempt, c policy.Charter, share []string) (*SavedWork, error) {
	w := &SavedWork{Packet: a.Packet}
	if ok, err := r.WorktreeExists(ctx, a.Worktree); err != nil || !ok {
		return w, err
	}
	msg := fmt.Sprintf("SHIP: %s's unreported files (%s)", a.Task, a.Packet)
	commit, _, err := r.Commit(ctx, a.Worktree, msg, share)
	if err != nil { // a lock a killed git left there: read the files without the worktree's index
		tmp := e.tmpDir()
		if merr := fsx.MkdirPrivate(tmp); merr != nil {
			return nil, merr
		}
		snap, serr := snapshot.Compute(ctx, a.Worktree, c.ExtraInputs, slices.Concat(c.Scratch, share), tmp)
		if serr != nil {
			return nil, errors.Join(err, serr)
		}
		tree, serr := r.WithoutShared(ctx, snap.Tree, a.From, share)
		if serr != nil {
			return nil, errors.Join(err, serr)
		}
		if commit, err = r.Base(ctx, tree, a.From, msg); err != nil {
			return nil, err
		}
	}
	files, err := r.ChangedPaths(ctx, a.From, commit)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return w, nil
	}
	w.Commit, w.Files, w.Ref = commit, files, savedRef(item, a)
	return w, r.SetRef(ctx, w.Ref, commit)
}

// saveAttempt is saveWork for an open item, recorded once.
func (h *handle) saveAttempt(ctx context.Context, a *TaskAttempt) error {
	if a.Saved != nil {
		return nil
	}
	w, err := h.e.saveWork(ctx, h.repo(), h.st.Item, a, h.charter, h.shared())
	if err != nil {
		return fmt.Errorf("%s's files could not be saved, so its worktree %s stays: %w", a.Task, a.Worktree, err)
	}
	return h.append("work_saved", "", w)
}

// dropWorktree removes task's worktree after saving what an unreported attempt left there.
func (h *handle) dropWorktree(ctx context.Context, task, path string) error {
	r := h.repo()
	if h.st.Crew != nil {
		if a := h.st.Crew.Latest(task); a != nil && a.Report == nil && a.Wave > 0 && a.Worktree == path {
			if err := h.saveAttempt(ctx, a); err != nil {
				return err
			}
		}
	}
	if ok, err := r.WorktreeExists(ctx, path); err != nil {
		return err
	} else if !ok && hasFiles(path) { // git forgot the worktree: put the folder aside
		kept := path + ".kept-" + h.e.Now().UTC().Format("20060102-150405")
		return os.Rename(path, kept)
	}
	_, err := h.effect("remove", map[string]string{"path": path}, func() (map[string]string, error) {
		return nil, r.Remove(ctx, path)
	})
	return err
}

func hasFiles(dir string) bool {
	ents, _ := os.ReadDir(dir)
	return len(ents) > 0
}

// settleSolo puts the crew's work where the Lead can use it: integrated waves, then each
// task of an unfinished wave, reported or not. It removes the worktrees and returns one
// line per thing that moved. Every step is recorded, so a repeat does only what is left.
func (h *handle) settleSolo(ctx context.Context) (string, error) {
	c := h.st.Crew
	if c == nil || !c.Keeps {
		return "", nil
	}
	var said []string
	var open []string // attempts whose files still have to be placed, in plan order
	merged := integratedTasks(c)
	for _, t := range h.st.Tasks {
		a, err := h.soloWork(ctx, t.ID, merged[t.ID])
		if err != nil {
			said = append(said, err.Error())
			continue
		}
		if a == nil {
			continue
		}
		open = append(open, a.Packet)
	}
	if c = h.st.Crew; len(merged) > 0 && c.Apply == nil && c.Head() != c.Base {
		txt, err := h.applyBack(ctx)
		if err != nil {
			return "", err
		}
		txt, _, _ = strings.Cut(txt, "\nNext: ")
		said = append(said, txt)
	}
	for _, pk := range open {
		a := h.st.Crew.attempt(pk)
		w, err := h.placeWork(ctx, a)
		if err != nil {
			return "", err
		}
		if l := w.line(a.Task); l != "" {
			said = append(said, l)
		}
	}
	h.removeCrewWorktrees(ctx)
	return strings.Join(said, "\n"), nil
}

// soloWork is the attempt whose files go solo puts in the checkout for a task: the newest
// one that has any. A Builder that was started again and had written nothing yet doesn't
// hide what an earlier one left. nil means there is nothing (more) to place.
func (h *handle) soloWork(ctx context.Context, task string, merged bool) (*TaskAttempt, error) {
	var all []*TaskAttempt // newest first
	for _, a := range h.st.Crew.Attempts {
		if a.Task == task && a.Wave > 0 {
			if a.Saved != nil && a.Saved.Done {
				return nil, nil // placed before
			}
			all = append([]*TaskAttempt{a}, all...)
		}
	}
	for i, a := range all {
		if a.Report != nil && merged || a.Reason == "finish_fix" && (a.Report != nil || a.Superseded != wentSolo) {
			return nil, nil // in the integration already, or a fix that was given up
		}
		switch {
		case a.Saved != nil:
		case a.Report != nil:
			w := &SavedWork{Packet: a.Packet, Commit: a.Report.Commit, Files: a.Report.Files, Ref: savedRef(h.st.Item, a)}
			if err := h.repo().SetRef(ctx, w.Ref, w.Commit); err != nil {
				return nil, err
			}
			if err := h.append("work_saved", "", w); err != nil {
				return nil, err
			}
		case i > 0:
			continue // its worktree is the newest attempt's now
		default:
			if err := h.saveAttempt(ctx, a); err != nil {
				return nil, err
			}
		}
		if a = h.st.Crew.attempt(a.Packet); a.Saved != nil && len(a.Saved.Files) > 0 {
			return a, nil
		}
		if a.Reason == "finish_fix" {
			return nil, nil // the task's own work is in the checkout
		}
	}
	return nil, nil
}

// placeWork puts the saved files of attempt a that its task may write in the checkout,
// when they apply cleanly over what is there, and records the outcome.
func (h *handle) placeWork(ctx context.Context, a *TaskAttempt) (*SavedWork, error) {
	w := *a.Saved
	w.Done = true
	record := func() (*SavedWork, error) { return &w, h.append("work_saved", "", w) }
	if len(w.Files) == 0 {
		return record()
	}
	r, c := h.repo(), h.st.Crew
	// Tasks of a wave start from the last integration; a fix attempt may start later, from
	// a merge that never reached the checkout, so its whole task is compared.
	from := c.Head()
	if a.Reason == "finish_fix" {
		from = a.From
	}
	t, _ := h.task(a.Task)
	changed, err := r.ChangedPaths(ctx, from, w.Commit)
	if err != nil {
		return nil, err
	}
	inside := slices.DeleteFunc(changed, func(f string) bool { return !t.mayWrite(f) })
	if len(inside) == 0 {
		w.Why = "outside the task's files"
		return record()
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	differ, err := r.ChangedPaths(ctx, snap.Tree, w.Commit)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(inside, func(f string) bool { return slices.Contains(differ, f) }) {
		if ap := c.Apply; ap != nil && !ap.Applied {
			w.Why = "the crew's earlier work is held on " + ap.Branch
			return record()
		}
		patch, err := r.Diff(ctx, from, w.Commit, inside...)
		if err != nil {
			return nil, err
		}
		if err := r.ApplyCheck(ctx, patch); err != nil {
			w.Why = "they don't apply cleanly over your checkout"
			return record()
		}
		if w.Before, err = h.keepCheckout(ctx, a, from, snap.Tree, inside); err != nil {
			return nil, err
		}
		pf := filepath.Join(h.log.Dir, "saved-"+a.Packet+".patch")
		if err := fsx.WriteFileAtomic(pf, patch, 0o600); err != nil {
			return nil, err
		}
		if _, err := h.effect("apply", map[string]string{"patch": pf, "before_snapshot": snap.ID, "commit": w.Commit, "saved": a.Packet}, func() (map[string]string, error) {
			return nil, r.Apply(ctx, patch)
		}); err != nil {
			return nil, fmt.Errorf("putting %s's files in the checkout: %w", a.Task, err)
		}
	}
	w.Put = inside
	if len(w.left()) > 0 {
		w.Why = "outside the task's files"
	}
	return record()
}

// keepCheckout keeps the checkout as it is now under a ref, when the work about to go in
// changes a file that was also changed here since from. It returns the ref.
func (h *handle) keepCheckout(ctx context.Context, a *TaskAttempt, from, tree string, files []string) (string, error) {
	r := h.repo()
	here, err := r.ChangedPaths(ctx, from, tree)
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(files, func(f string) bool { return slices.Contains(here, f) }) {
		return "", nil
	}
	c, err := r.Base(ctx, tree, from, fmt.Sprintf("SHIP: the checkout before %s's files went in (%s)", a.Task, a.Packet))
	if err != nil {
		return "", err
	}
	ref := fmt.Sprintf("%scheckout-%s-%d", savedPrefix(h.st.Item), a.Task, a.Attempt)
	return ref, r.SetRef(ctx, ref, c)
}

// startedNote is what the Lead reads on a task a Builder had started.
func (h *handle) startedNote(task string) string {
	if h.st.Crew == nil {
		return ""
	}
	var w *SavedWork
	for _, a := range h.st.Crew.Attempts {
		if a.Task == task && a.Saved != nil && len(a.Saved.Files) > 0 {
			w = a.Saved
		}
	}
	if w == nil {
		return ""
	}
	s := "A Builder started this task."
	if len(w.Put) > 0 {
		s += " Its files are already in the checkout: " + strings.Join(w.Put, ", ") + ". Read them, then finish the task."
	}
	if l := w.left(); len(l) > 0 {
		s += fmt.Sprintf(" It also left %s in %s (`git show %s:PATH`).", strings.Join(l, ", "), w.Ref, w.Ref)
	}
	return s
}

// dropSaved removes the saved copies whose files all reached the checkout (the part is
// committed). A copy that holds something the checkout doesn't stays.
func (h *handle) dropSaved(ctx context.Context) {
	if h.st.Crew == nil {
		return
	}
	for _, a := range h.st.Crew.Attempts {
		if w := a.Saved; w != nil && w.Ref != "" && len(w.left()) == 0 {
			_ = h.repo().DeleteRef(ctx, w.Ref)
		}
	}
}

// retiredLine says where the files of task's replaced attempt are, for the reader of the
// new one; "" when it left none.
func (h *handle) retiredLine(task string) string {
	as := h.st.Crew.Attempts
	for i := len(as) - 2; i >= 0; i-- {
		if as[i].Task == task {
			return as[i].Saved.line(fmt.Sprintf("%s attempt %d", task, as[i].Attempt))
		}
	}
	return ""
}

// ---------- Builders that never start ----------

// buildersNeverStarted: SHIP installed the agents for this run and no Builder of it ever
// fetched a packet, so this conversation can't see them.
func (n *conductor) buildersNeverStarted() bool {
	for _, st := range n.e.projectStates(n.pid) {
		if st.run() != n.run {
			continue
		}
		if st.Crew != nil && slices.ContainsFunc(st.Crew.Attempts, func(a *TaskAttempt) bool { return !a.Claimed.IsZero() }) {
			return false
		}
	}
	return n.agentsInstalledHere()
}

// agentsInstalledHere reports whether this run's yes installed the agent files. The App
// reads them, and the hooks, when a message starts a turn; the turn of the yes is already
// running by then.
func (n *conductor) agentsInstalledHere() bool {
	return slices.ContainsFunc(n.e.projectStates(n.pid), func(st *State) bool {
		return st.run() == n.run && st.SpecReady != nil && st.SpecReady.Agents
	})
}

// goOwnerSolo records the owner's solo for the run and switches the open part to it.
func (n *conductor) goOwnerSolo(ctx context.Context, words string) error {
	h := n.h
	if err := h.append("lead_takeover", "", Takeover{Reason: reasonOwnerSolo, Words: clip(words, 300)}); err != nil {
		return err
	}
	txt, err := h.leadTakesPart(ctx, whySoloRun, "the owner said: "+clip(words, 200))
	if err != nil {
		return err
	}
	n.solo = true
	n.said = append(n.said, fmt.Sprintf("The owner switched the rest of this run to solo: you build each part yourself in the checkout, and SHIP still finishes and commits each part (%s).", clip(words, 120)))
	if txt != "" {
		n.said = append(n.said, txt)
	}
	return nil
}

// 0.3.9 A4: a run that goes solo is the owner's call, and it is recorded. The Lead
// never offers or takes solo on its own: the owner's words go in ship_next(solo=...),
// once per run, and the engine records them as a lead_takeover (reason owner_solo).

const reasonOwnerSolo = "owner_solo"

// ownerSolo returns the owner's words when this run was switched to solo ("" if not).
func ownerSolo(all []*State, run string) string {
	for _, st := range all {
		if st.SpecRole != "part" || st.run() != run {
			continue
		}
		for _, t := range st.Takeovers {
			if t.Reason == reasonOwnerSolo {
				return t.Words
			}
		}
	}
	return ""
}

// soloNote is the line the handoff shows on a part the owner switched to solo.
func soloNote(s *State) string {
	for _, t := range s.Takeovers {
		if t.Reason == reasonOwnerSolo {
			return fmt.Sprintf("Solo: the owner switched this run to the Lead building each part itself (%s).\n", clip(t.Words, 200))
		}
	}
	return ""
}

// integratedTasks are the tasks whose Builder work is already merged into the checkout.
func integratedTasks(c *Crew) map[string]bool {
	out := map[string]bool{}
	if c == nil {
		return out
	}
	for _, w := range c.Waves {
		if w.Integrated != nil {
			for _, id := range w.Integrated.Merged {
				out[id] = true
			}
		}
	}
	return out
}

// conductorPartGate refuses a Lead's ship_finish on a spec part when the checkout holds
// product edits the part's tasks may not write, or any product edit while its Builders
// are still out. The Conductor finishes parts itself and does not pass through here.
func (e *Engine) conductorPartGate(ctx context.Context, h *handle) string {
	s := h.st
	if !conductorDriven(s) || Terminal(s.Status) || len(s.Tasks) == 0 || s.BaseTree == "" {
		return ""
	}
	who := h.whoBuilds()
	if who.byOwner() {
		return ""
	}
	cannot := func(err error) string {
		return fmt.Sprintf("Refused: SHIP can't tell what changed in the checkout (git: %s), so it can't judge %s. Call ship_next: it repairs what it can, or says what the owner must do.", clip(err.Error(), 200), s.SpecPart)
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		return cannot(err)
	}
	paths, err := h.repo().ChangedPaths(ctx, s.BaseTree, snap.Tree)
	if err != nil {
		return cannot(err)
	}
	var files []string
	for _, p := range paths {
		if !strings.HasPrefix(p, ".ship/") && !e.tickedPlan(s, p) {
			files = append(files, p)
		}
	}
	if len(files) == 0 {
		return ""
	}
	if c := s.Crew; who.Who == byBuilders && c != nil && slices.ContainsFunc(c.Attempts, func(a *TaskAttempt) bool {
		return c.Current(a.Task) == a && a.Wave > 0 && a.Report == nil && a.Superseded == "" && s.Issued[a.Packet]
	}) {
		return fmt.Sprintf("Refused: Builders are still working on %s, and the checkout has product edits (%s). Don't edit product files while they are out. ship_next tells you what the part needs; if Builders can't do it, ask the owner.", s.SpecPart, listFiles(files, 6))
	}
	var outside []string
	for _, f := range files {
		if writerOf(s.Tasks, f) == "" {
			outside = append(outside, f)
		}
	}
	if len(outside) == 0 {
		return ""
	}
	return fmt.Sprintf("Refused: %s's tasks may not write %s. Put those files back. ship_next tells you what the part needs; if Builders can't do it, ask the owner.", s.SpecPart, listFiles(outside, 6))
}

// tickedPlan reports whether file f is the spec's plan file as SHIP wrote and ticked it.
func (e *Engine) tickedPlan(s *State, f string) bool {
	in := e.specViewOf(s.Project, s.Spec).planned
	if in == nil || in.SpecFiles == nil || in.SpecFiles.Plan.Path != f {
		return false
	}
	b, err := os.ReadFile(filepath.Join(s.Root, filepath.FromSlash(f)))
	return err == nil && planHash(b) == in.SpecFiles.Plan.SHA
}

// conductorDriven: a spec part item that ship_next has already stepped (it has conduct steps).
func conductorDriven(s *State) bool { return s.SpecRole == "part" && s.LastStep != nil }
