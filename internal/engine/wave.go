package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/fsx"
)

// The crew's waves, which ship_next drives: start a wave (worktrees and packets), merge it
// once every task reported (in plan order, running the merged tasks' checks on the merged
// code), and after the last one apply the integrated change to the owner's working tree.

// Crew limits beyond the charter's.
const (
	leadRetries    = 1 // per task, after a missed deadline or a refused report; more need the owner's retry-task
	conflictRetry  = 1 // automatic, per task
	integrationRun = "integration"
)

// crewLayout lays the recorded tasks out again, as at record time.
func (h *handle) crewLayout(ctx context.Context) (PlanLayout, error) {
	files, err := repoFiles(ctx, h.st.Root)
	if err != nil {
		return PlanLayout{}, err
	}
	l, _, err := LayoutPlan(h.st.Tasks, h.st.Criteria, files, h.charter.Team.Builders())
	if err != nil {
		return l, fmt.Errorf("the task plan no longer holds (%v); record it again", err)
	}
	if len(l.Waves) == 0 {
		return l, errors.New("the task plan has no wave for Builders")
	}
	return l, nil
}

// wavePlan is the layout fixed when the crew's first wave started.
func (c *Crew) wavePlan() [][]string {
	if len(c.Waves) == 0 {
		return nil
	}
	return c.Waves[0].Plan
}

func (h *handle) task(id string) (Task, bool) {
	for _, t := range h.st.Tasks {
		if t.ID == id {
			return t, true
		}
	}
	return Task{}, false
}

// owned maps each criterion to the task that owns it; unowned criteria are the
// integration criteria.
func (h *handle) owned() map[string]string {
	m := map[string]string{}
	for _, t := range h.st.Tasks {
		for _, c := range t.Criteria {
			m[c] = t.ID
		}
	}
	return m
}

// integrationCriteria are the criteria no task owns (lead-first tasks own theirs).
func (h *handle) integrationCriteria() []Criterion {
	own := h.owned()
	var out []Criterion
	for _, c := range h.st.Criteria {
		if own[c.ID] == "" {
			out = append(out, c)
		}
	}
	return out
}

// afterMergeChecks are the charter's and the plan's done checks, each once, minus the
// commands the wave's criteria already ran.
func (h *handle) afterMergeChecks(ran []Criterion) []requiredCheck {
	seen := map[string]bool{}
	for _, c := range ran {
		seen[c.Check+"\x00"+c.Cwd] = true
	}
	var out []requiredCheck
	add := func(name, cmd, cwd string) {
		if k := cmd + "\x00" + cwd; !seen[k] {
			seen[k] = true
			out = append(out, requiredCheck{criterion: Criterion{Check: cmd, Cwd: cwd}, label: "done check " + name})
		}
	}
	for _, d := range h.charter.DoneChecks {
		add(d.Name, d.Command, d.Cwd)
	}
	if h.st.SpecRole == "part" {
		if _, plan, ok := h.e.specViewOf(h.st.Project, h.st.Spec).planFor(h.st); ok {
			for _, d := range plan.DoneChecks {
				add(d.Name, d.Command, d.Cwd)
			}
		}
	}
	return out
}

// startWave makes worktrees and packets for wave n.
func (h *handle) startWave(ctx context.Context, n int, plan [][]string) error {
	r := h.repo()
	var from string
	first := h.st.Crew == nil || len(h.st.Crew.Waves) == 0
	fresh := !first && h.st.mixed()
	if first {
		for _, c := range h.integrationCriteria() {
			if st := statusOf(h.st, c, "", h.charter.EnvKeys); st.needsRed(h.st, c) && !derives(h.st, h.charter, c) {
				return fmt.Errorf("%s belongs to no task, so it is proven at integration: write its test in your checkout and run ship_run(purpose=red, criterion=%s) before the crew starts", c.ID, c.ID)
			}
		}
		if err := r.EnsureExclude(ctx); err != nil {
			return err
		}
	}
	if first || fresh {
		parent := "HEAD"
		if fresh { // keeps the earlier waves' commits reachable
			parent = h.st.Crew.Head()
		}
		snap, err := h.snapshot(ctx)
		if err != nil {
			return err
		}
		res, err := h.effect("base", map[string]string{"ref": baseRef(h.st.Item), "tree": snap.Tree}, func() (map[string]string, error) {
			c, err := r.Base(ctx, snap.Tree, parent, "SHIP base for "+h.st.Item)
			if err != nil {
				return nil, err
			}
			return map[string]string{"commit": c}, r.SetRef(ctx, baseRef(h.st.Item), c)
		})
		if err != nil {
			return fmt.Errorf("making the crew's base commit: %w", err)
		}
		from = res["commit"]
		if fresh {
			if err := r.SetRef(ctx, "refs/heads/"+integrationBranch(h.st.Item), from); err != nil {
				return err
			}
		}
	} else {
		from = h.st.Crew.Head()
	}
	ws := WaveState{N: n, Base: from, Tasks: plan[n-1], Fresh: fresh}
	if snap, err := h.snapshot(ctx); err == nil {
		ws.Checkout = snap.Tree // to notice checkout edits during the wave
	}
	if first {
		ws.Plan = plan
	}
	if err := h.append("wave_started", "", ws); err != nil {
		return err
	}
	for _, id := range plan[n-1] {
		t, _ := h.task(id)
		if err := h.issueAttempt(ctx, t, n, from, "", ""); err != nil {
			return fmt.Errorf("starting %s: %w", id, err)
		}
	}
	return nil
}

// taskMessage is the exact message a Builder is invoked with.
func taskMessage(packet string, t Task) string {
	return fmt.Sprintf("SHIP task packet %s for task %s (%s). Fetch it with ship_packet and follow it.", packet, t.ID, clip(t.Title, 80))
}

// issueAttempt starts a fresh attempt at task t in wave n from commit from: the task's
// branch is moved to from, its worktree recreated and a new packet recorded.
func (h *handle) issueAttempt(ctx context.Context, t Task, n int, from, reason, fix string) error {
	r := h.repo()
	path, branch := h.taskPath(t.ID), taskBranch(h.st.Item, t.ID)
	if dirExists(path) {
		if err := h.dropWorktree(ctx, t.ID, path); err != nil {
			return err
		}
	}
	if err := r.SetRef(ctx, "refs/heads/"+branch, from); err != nil {
		return err
	}
	if _, err := h.effect("add", map[string]string{"path": path, "branch": branch, "base": from}, func() (map[string]string, error) {
		return nil, r.Add(ctx, path, branch, from, h.shared())
	}); err != nil {
		return err
	}
	if len(t.Pre) > 0 {
		var err error
		if from, err = runTaskPre(ctx, h, t, path); err != nil {
			return err
		}
	}
	all := 0
	if h.st.Crew != nil {
		all, _ = h.st.Crew.AttemptsOf(t.ID)
	}
	if err := h.baseRuns(ctx, t, path); err != nil {
		return err
	}
	_, err := h.createTaskPacket(t, n, all+1, from, reason, fix)
	return err
}

// retriesLeft is how many Lead retries task id has left.
func (c *Crew) retriesLeft(id string) int {
	used := 0
	for _, a := range c.Attempts {
		if a.Task == id && a.Reason == "retry" {
			used++
		}
	}
	return leadRetries + c.Grants[id] - used
}

func (c *Crew) attemptsFor(id, reason string) int {
	n := 0
	for _, a := range c.Attempts {
		if a.Task == id && a.Reason == reason {
			n++
		}
	}
	return n
}

// retryTask supersedes a task's attempt and starts a fresh one.
func (h *handle) retryTask(ctx context.Context, w *WaveState, id, why string) error {
	t, ok := h.task(id)
	if !ok || !slices.Contains(w.Tasks, id) {
		return fmt.Errorf("task %q isn't in wave %d (%s)", id, w.N, strings.Join(w.Tasks, ", "))
	}
	c := h.st.Crew
	cur := c.Current(id)
	if cur != nil && cur.Report != nil && !h.heldTask(id) {
		return fmt.Errorf("%s already reported; nothing to retry", id)
	}
	if cur != nil && cur.HandIn != nil && c.Granted[id].Seq < cur.Seq {
		return fmt.Errorf("%s is built, but SHIP couldn't take its files (%s). Another Builder would end the same way: put the cause right and call ship_next, which hands the same files in again", id, clip(cur.HandIn.Error, 600))
	}
	if c.retriesLeft(id) <= 0 {
		return fmt.Errorf("%s used its retry. Another one is the owner's call. %s", id, h.retryAsk([]string{id}))
	}
	fix := "This is a retry"
	if cur != nil {
		fix += fmt.Sprintf(" of attempt %d", cur.Attempt)
		if err := h.append("task_superseded", "", map[string]string{"packet": cur.Packet, "reason": "the Lead retried it"}); err != nil {
			return err
		}
		if n := len(cur.Rejections); n > 0 {
			fix += ". Its last report was refused: " + clip(cur.Rejections[n-1], 600)
		}
	}
	if why != "" {
		fix += ". The Lead says: " + clip(why, 400)
	}
	from, err := h.integrationHead(ctx, w)
	if err != nil {
		return err
	}
	return h.issueAttempt(ctx, t, w.N, from, "retry", fix+".")
}

// heldTask reports whether task id is reported but blocked at integration with its
// automatic attempts used, so only the owner's grant lets it go again.
func (h *handle) heldTask(id string) bool {
	c := h.st.Crew
	return c.attemptsFor(id, "conflict") >= conflictRetry || c.attemptsFor(id, "fix") >= h.charter.FixAttempts()
}

// integrationHead is where the integration branch stands, or the wave's base before
// the first merge.
func (h *handle) integrationHead(ctx context.Context, w *WaveState) (string, error) {
	head, err := h.repo().RefCommit(ctx, "refs/heads/"+integrationBranch(h.st.Item))
	if err != nil {
		return "", err
	}
	if head == "" {
		return w.Base, nil
	}
	return head, nil
}

// integrate merges every reported task of wave w that isn't merged yet, runs the
// merged tasks' checks on the merged code, and either records the wave as integrated
// (then starts the next one, or applies the result) or starts the automatic retries. ask
// is the owner's question about the tasks that have none left.
func (h *handle) integrate(ctx context.Context, w *WaveState) (ask string, err error) {
	r := h.repo()
	mpath, ib := h.mergePath(), integrationBranch(h.st.Item)
	head, err := r.RefCommit(ctx, "refs/heads/"+ib)
	if err != nil {
		return "", err
	}
	if head == "" {
		head = w.Base
	}
	if ok, _ := r.WorktreeExists(ctx, mpath); !ok {
		if _, err := h.effect("add", map[string]string{"path": mpath, "branch": ib, "base": head}, func() (map[string]string, error) {
			return nil, r.Add(ctx, mpath, ib, head, h.shared())
		}); err != nil {
			return "", err
		}
	}
	if err := r.ResetTo(ctx, mpath, head); err != nil {
		return "", err
	}
	c := h.st.Crew
	var merged []string
	conflicts := map[string][]string{}
	for _, id := range w.Tasks {
		a := c.Current(id)
		if a == nil || a.Report == nil {
			return "", fmt.Errorf("internal: %s has no report", id)
		}
		if in, _ := r.IsAncestor(ctx, a.Report.Commit, head); in {
			merged = append(merged, id)
			continue
		}
		branch := taskBranch(h.st.Item, id)
		res, err := h.effect("merge", map[string]string{"path": mpath, "branch": ib, "from": head, "task": id}, func() (map[string]string, error) {
			nh, confl, err := r.Merge(ctx, mpath, []string{branch})
			if err != nil {
				return nil, err
			}
			if len(confl) > 0 {
				return map[string]string{"conflict": strings.Join(confl, "\n")}, nil
			}
			return map[string]string{"commit": nh}, nil
		})
		if err != nil {
			return "", fmt.Errorf("merging %s: %w", id, err)
		}
		if res["conflict"] != "" {
			conflicts[id] = strings.Split(res["conflict"], "\n")
			continue
		}
		head = res["commit"]
		merged = append(merged, id)
	}
	if len(conflicts) > 0 {
		var stuck, decide []string
		for _, id := range w.Tasks {
			paths, ok := conflicts[id]
			if !ok {
				continue
			}
			if c.attemptsFor(id, "conflict") >= conflictRetry {
				stuck = append(stuck, id)
				decide = append(decide, fmt.Sprintf("%s conflicts again in %s (branch %s kept)", id, strings.Join(paths, ", "), taskBranch(h.st.Item, id)))
				continue
			}
			t, _ := h.task(id)
			if err := h.issueAttempt(ctx, t, w.N, head, "conflict",
				fmt.Sprintf("Your earlier work conflicted with the other tasks' merged work in %s. This attempt starts from the merged code: redo your change on top of it, prove your criteria again and report.", strings.Join(paths, ", "))); err != nil {
				return "", err
			}
		}
		return h.integrationAsk(stuck, decide), nil
	}

	// Every task is merged: check the merged code.
	own := h.owned()
	var crits []Criterion
	for _, cr := range h.st.Criteria {
		if slices.Contains(w.Tasks, own[cr.ID]) || own[cr.ID] == "" && w.N == len(c.wavePlan()) {
			crits = append(crits, cr)
		}
	}
	var checks []string
	failedBy := map[string][]string{} // task -> failure text
	var unowned []string
	ran := onceIn{}
	for _, cr := range crits {
		rec, tail, err := ran.run(ctx, h.e, h.runCharter(ctx), h.pid, mpath, h.st.Item, cr, integrationRun)
		if err != nil {
			return "", fmt.Errorf("integration check %s: %w", cr.ID, err)
		}
		line := fmt.Sprintf("%s %s (%s)", cr.ID, rec.Verdict, testCount(rec.Tests))
		checks = append(checks, line)
		if evidence.IsPass(rec) {
			continue
		}
		text := fmt.Sprintf("%s (`%s`) failed on the merged code:\n%s", cr.ID, cr.Check, indent(strings.TrimSpace(tailOf(tail, 1500))))
		if own[cr.ID] == "" {
			unowned = append(unowned, cr.ID)
			continue
		}
		failedBy[own[cr.ID]] = append(failedBy[own[cr.ID]], text)
	}
	// The charter's and the plan's done checks run on the merged code too, so a break
	// shows before the next wave builds on it. They name no task: reported, not retried.
	for _, d := range h.afterMergeChecks(crits) {
		rec, _, err := ran.run(ctx, h.e, h.runCharter(ctx), h.pid, mpath, h.st.Item, d.criterion, integrationRun)
		if err != nil {
			return "", fmt.Errorf("integration check %s: %w", d.label, err)
		}
		checks = append(checks, fmt.Sprintf("%s %s (%s)", d.label, rec.Verdict, testCount(rec.Tests)))
	}
	if len(failedBy) > 0 {
		var stuck, decide []string
		for _, id := range w.Tasks {
			fails, ok := failedBy[id]
			if !ok {
				continue
			}
			if c.attemptsFor(id, "fix") >= h.charter.FixAttempts() {
				stuck = append(stuck, id)
				decide = append(decide, fmt.Sprintf("%s still fails at integration after its fix attempt", id))
				continue
			}
			t, _ := h.task(id)
			if err := h.issueAttempt(ctx, t, w.N, head, "fix",
				"Each task passed alone, but at integration "+strings.Join(fails, "\n")+"\nThis attempt starts from the merged code: make your criteria pass on it and report."); err != nil {
				return "", err
			}
		}
		return h.integrationAsk(stuck, decide), nil
	}
	if err := h.append("wave_integrated", "", Integration{Wave: w.N, Commit: head, Merged: merged, Checks: checks, Failed: unowned}); err != nil {
		return "", err
	}
	return "", h.afterIntegration(ctx, h.st.Crew.Wave(w.N))
}

// integrationAsk is the owner's question about tasks whose automatic attempts are used up.
func (h *handle) integrationAsk(ids, why []string) string {
	if len(ids) == 0 {
		return ""
	}
	return strings.Join(why, "; ") + ". " + h.retryAsk(ids)
}

// afterIntegration removes the integrated wave's task worktrees and starts the next
// wave, or applies the result after the last one.
func (h *handle) afterIntegration(ctx context.Context, w *WaveState) error {
	r := h.repo()
	for _, id := range w.Tasks {
		path := h.taskPath(id)
		if ok, _ := r.WorktreeExists(ctx, path); ok {
			if _, err := h.effect("remove", map[string]string{"path": path}, func() (map[string]string, error) {
				return nil, r.Remove(ctx, path)
			}); err != nil {
				return err
			}
		}
	}
	plan := h.st.Crew.wavePlan()
	if w.N < len(plan) && !h.st.mixed() { // a mixed part's next wave starts from the checkout
		return h.startWave(ctx, w.N+1, plan)
	}
	if a := h.st.Crew.Apply; a != nil && !a.Applied {
		return nil // held
	}
	_, err := h.applyBack(ctx)
	return err
}

// applyBack applies the integrated change to the owner's working tree when nothing
// they changed since wave 1 overlaps it and it applies cleanly; otherwise it holds it
// on the integration branch.
func (h *handle) applyBack(ctx context.Context) (string, error) {
	r := h.repo()
	c := h.st.Crew
	base, head := c.Base, c.Head()
	files, err := r.ChangedPaths(ctx, base, head)
	if err != nil {
		return "", err
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		return "", err
	}
	mine, err := r.ChangedPaths(ctx, base, snap.Tree)
	if err != nil {
		return "", err
	}
	var overlap, kept []string
	for _, p := range mine {
		if slices.Contains(files, p) {
			overlap = append(overlap, p)
		} else {
			kept = append(kept, p)
		}
	}
	hold := func(reason string) (string, error) {
		res := ApplyResult{Commit: head, Files: files, Overlap: overlap, Branch: integrationBranch(h.st.Item), Reason: reason}
		if err := h.append("integration_held", "", res); err != nil {
			return "", err
		}
		res.Seq = h.st.LastSeq
		return h.heldText(&res), nil
	}
	if len(overlap) > 0 {
		return hold("your checkout changed files the crew also changed since wave 1")
	}
	patch, err := r.Diff(ctx, base, head)
	if err != nil {
		return "", err
	}
	if err := r.ApplyCheck(ctx, patch); err != nil {
		return hold("the integrated change doesn't apply cleanly to your checkout (" + clip(err.Error(), 200) + ")")
	}
	pf := filepath.Join(h.log.Dir, "crew-apply.patch")
	if err := fsx.WriteFileAtomic(pf, patch, 0o600); err != nil {
		return "", err
	}
	if _, err := h.effect("apply", map[string]string{"patch": pf, "before_snapshot": snap.ID, "commit": head}, func() (map[string]string, error) {
		return nil, r.Apply(ctx, patch)
	}); err != nil {
		return "", fmt.Errorf("applying the crew's work: %w", err)
	}
	after, err := h.snapshot(ctx)
	if err != nil {
		return "", err
	}
	if err := h.append("integration_applied", after.ID, ApplyResult{Commit: head, Files: files, Snapshot: after.ID}); err != nil {
		return "", err
	}
	h.removeCrewWorktrees(ctx)
	var b strings.Builder
	fmt.Fprintf(&b, "Applied the crew's work to your checkout (working tree only; nothing staged or committed): %s.", listFiles(files, 12))
	if len(kept) > 0 {
		fmt.Fprintf(&b, " Your other changes are kept: %s.", listFiles(kept, 8))
	}
	b.WriteString(" The branches stay until `ship clean " + h.st.Item + "`.\nNext: " + NextAction(h.st, h.charter, after.ID))
	return b.String(), nil
}

func (h *handle) heldText(a *ApplyResult) string {
	s := "The crew's work is held on branch " + a.Branch + " (" + shortID(a.Commit) + "): " + a.Reason
	if len(a.Overlap) > 0 {
		s += " (" + listFiles(a.Overlap, 8) + ")"
	}
	return s + ". Nothing in your checkout was touched. Tell the user; they can merge the branch themselves, or put those files back and run `ship decide " + h.st.Item + " apply-integration`."
}

// removeCrewWorktrees removes every engine worktree of the item, saving unreported work
// first; branches stay, and so does a worktree whose files can't be saved.
func (h *handle) removeCrewWorktrees(ctx context.Context) {
	for _, dir := range h.e.crewDirs(h.pid, h.st.Root, h.st.Item) {
		ents, _ := os.ReadDir(dir)
		for _, en := range ents {
			path := filepath.Join(dir, en.Name())
			if !strings.Contains(en.Name(), ".kept-") {
				_ = h.dropWorktree(ctx, en.Name(), path)
			}
		}
	}
	h.e.pruneWtDirs(h.pid, h.st.Root, h.st.Item)
}

// goSolo stops the crew in any state: unreported attempts are superseded, their files
// saved and put in the checkout with the merged work, the worktrees removed; the Lead
// builds the remaining tasks in the checkout.
func (h *handle) goSolo(ctx context.Context, reason string) (string, error) {
	reason = cmp.Or(strings.TrimSpace(reason), wentSolo)
	moved, err := h.leadTakesPart(ctx, whySoloPart, reason)
	if err != nil {
		return "", err
	}
	if moved != "" {
		moved += "\n"
	}
	c := h.st.Crew
	integrated := integratedTasks(c)
	var left []string
	for _, t := range h.st.Tasks {
		if !integrated[t.ID] && !h.st.Issued["done:"+t.ID] {
			left = append(left, t.ID+" "+t.Title)
		}
	}
	return moved + fmt.Sprintf("The crew stopped (%s). The Lead builds what's left in the checkout, in plan order: %s. Their criteria and any RED a Builder recorded carry over.\nNext: %s", c.Solo, orNone(left), NextAction(h.st, h.charter, "")), nil
}

// driftPaths are the files in the owner's checkout that changed since wave w started.
func (h *handle) driftPaths(ctx context.Context, w *WaveState) []string {
	if w.Checkout == "" {
		return nil
	}
	snap, err := h.snapshot(ctx)
	if err != nil || snap.Tree == w.Checkout {
		return nil
	}
	changed, err := h.repo().ChangedPaths(ctx, w.Checkout, snap.Tree)
	if err != nil {
		return nil
	}
	return changed
}

// checkScripts says why Builders can't start on tasks whose checks run a script from the repository (./gradlew,
// ./mvnw, ./check.sh) that is missing or not executable in the checkout, or "".
// Builders write text files only, so they can't run `gradle wrapper`, add the wrapper's
// jar or set the executable bit; on ship-bench every Builder RED was "command not found".
func (h *handle) checkScripts(taskIDs []string) string {
	seen := map[string]bool{}
	var missing, plain []string
	for _, id := range taskIDs {
		t, _ := h.task(id)
		for _, cid := range t.Criteria {
			for _, c := range h.st.Criteria {
				if c.ID != cid {
					continue
				}
				f := strings.Fields(c.Check)
				if len(f) == 0 || !strings.HasPrefix(f[0], "./") {
					continue
				}
				rel := filepath.Join(c.Cwd, f[0])
				if seen[rel] {
					continue
				}
				seen[rel] = true
				fi, err := os.Stat(filepath.Join(h.st.Root, rel))
				switch {
				case err != nil:
					missing = append(missing, f[0])
				case fi.Mode()&0o111 == 0:
					plain = append(plain, f[0])
				}
			}
		}
	}
	if len(missing)+len(plain) == 0 {
		return ""
	}
	var why []string
	if len(missing) > 0 {
		why = append(why, strings.Join(missing, ", ")+" doesn't exist yet")
	}
	if len(plain) > 0 {
		why = append(why, strings.Join(plain, ", ")+" is not executable")
	}
	return "the crew can't start: the checks run " + strings.Join(why, " and ")
}
