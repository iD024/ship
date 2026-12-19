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

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/worktree"
)

// M3: ship_wave, the Lead's one crew tool. Each call does whatever comes next: start a
// wave (worktrees and packets, and the exact messages to send), report each task's
// state while Builders work, integrate a wave once every task reported (merge in plan
// order, run the merged tasks' checks on the merged code), start the next wave, and
// after the last one apply the integrated change to the owner's working tree.

// WaveInput is ship_wave's input.
type WaveInput struct {
	Item   string `json:"item"`
	Retry  string `json:"retry,omitempty"`  // a task id: start a fresh attempt
	Solo   bool   `json:"solo,omitempty"`   // stop the crew; the Lead builds the rest
	Reason string `json:"reason,omitempty"` // why, for retry and solo
}

// Crew limits beyond the charter's.
const (
	leadRetries    = 1 // per task, by the Lead; more need ship decide ITEM retry-task
	conflictRetry  = 1 // automatic, per task
	fixAttempts    = 1 // automatic, per task, after an integration failure
	integrationRun = "integration"
)

// Wave advances the item's crew by one step.
func (e *Engine) Wave(ctx context.Context, in WaveInput) (string, error) {
	release, err := e.begin(in.Item, "ship_wave")
	if err != nil {
		return "", err
	}
	defer release()
	h, err := e.open(in.Item, true, false)
	if err != nil {
		return "", err
	}
	if Terminal(h.st.Status) {
		return "", fmt.Errorf("item is %s; start a new item", h.st.Status)
	}
	if h.policyPending {
		return "", errors.New(policyMessage(h.st.Item))
	}
	if len(h.st.Tasks) == 0 {
		return "", errors.New("this item has no task plan: send tasks with the criteria, ship_record(kind=criteria, criteria=[…], tasks=[…])")
	}
	c := h.st.Crew
	if c != nil && c.Solo != "" {
		return "", fmt.Errorf("the crew stopped (%s); build the remaining tasks in your checkout. Next: %s", c.Solo, NextAction(h.st, h.charter, ""))
	}
	if c != nil && c.Apply != nil && c.Apply.Applied {
		return "The crew is done and its work is in your checkout. Next: " + NextAction(h.st, h.charter, ""), nil
	}
	notes, err := h.recoverEffects(ctx)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for _, n := range notes {
		out.WriteString(n + "\n")
	}
	if in.Solo {
		txt, err := h.goSolo(ctx, in.Reason)
		return out.String() + txt + h.warning(), err
	}
	if !h.st.CrewPlanned {
		return "", fmt.Errorf("this plan doesn't run as a crew (%s). Build the tasks yourself, in plan order", orUnknown(h.st.CrewWhy))
	}
	c = h.st.Crew
	if c == nil || len(c.Waves) == 0 {
		if in.Retry != "" {
			return "", errors.New("no wave has started yet: call ship_wave(item) without retry")
		}
		plan, err := h.crewWaves(ctx)
		if err != nil {
			return "", err
		}
		txt, err := h.startWave(ctx, 1, plan)
		return out.String() + txt + h.warning(), err
	}
	w := c.Waves[len(c.Waves)-1]
	if w.Integrated != nil {
		// A later wave or the apply didn't happen (interrupted): do it now.
		txt, err := h.afterIntegration(ctx, w)
		return out.String() + txt + h.warning(), err
	}
	if in.Retry != "" {
		txt, err := h.retryTask(ctx, w, in.Retry, in.Reason)
		return out.String() + txt + h.warning(), err
	}
	out.WriteString(h.checkoutDrift(ctx, w))
	states, all := h.taskStates(ctx, w)
	if !all {
		if err := h.append("crew_poll", "", map[string]int{"wave": w.N}); err != nil {
			return "", err
		}
		out.WriteString(fmt.Sprintf("Wave %d is still running:\n%s\nWait for the Builders' replies without polling, then call ship_wave(item) again.", w.N, states))
		return out.String() + h.warning(), nil
	}
	txt, err := h.integrate(ctx, w)
	return out.String() + txt + h.warning(), err
}

// crewWaves lays the recorded tasks out again, as at record time.
func (h *handle) crewWaves(ctx context.Context) ([][]string, error) {
	l, err := h.crewLayout(ctx)
	return l.Waves, err
}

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

// wavePlan is the layout fixed when wave 1 started.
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

// startWave makes worktrees and packets for wave n and returns the messages to send.
func (h *handle) startWave(ctx context.Context, n int, plan [][]string) (string, error) {
	r := h.repo()
	var from string
	if n == 1 {
		if err := h.checkScripts(plan[0]); err != nil {
			return "", err
		}
		for _, c := range h.integrationCriteria() {
			if st := statusOf(h.st, c, "", h.charter.EnvKeys); st.needsRed(h.st, c) {
				return "", fmt.Errorf("%s belongs to no task, so it is proven at integration: write its test in your checkout and run ship_run(purpose=red, criterion=%s) before the crew starts", c.ID, c.ID)
			}
		}
		if err := r.EnsureExclude(ctx); err != nil {
			return "", err
		}
		snap, err := h.snapshot(ctx)
		if err != nil {
			return "", err
		}
		res, err := h.effect("base", map[string]string{"ref": baseRef(h.st.Item), "tree": snap.Tree}, func() (map[string]string, error) {
			c, err := r.Base(ctx, snap.Tree, "HEAD", "SHIP base for "+h.st.Item)
			if err != nil {
				return nil, err
			}
			return map[string]string{"commit": c}, r.SetRef(ctx, baseRef(h.st.Item), c)
		})
		if err != nil {
			return "", fmt.Errorf("making the crew's base commit: %w", err)
		}
		from = res["commit"]
	} else {
		from = h.st.Crew.Head()
	}
	ws := WaveState{N: n, Base: from, Tasks: plan[n-1]}
	if snap, err := h.snapshot(ctx); err == nil {
		ws.Checkout = snap.Tree // to notice checkout edits during the wave
	}
	if n == 1 {
		ws.Plan = plan
	}
	if err := h.append("wave_started", "", ws); err != nil {
		return "", err
	}
	var msgs []string
	for _, id := range plan[n-1] {
		t, _ := h.task(id)
		p, err := h.issueAttempt(ctx, t, n, from, "", "")
		if err != nil {
			return "", fmt.Errorf("starting %s: %w", id, err)
		}
		msgs = append(msgs, invokeLine(p, t))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Wave %d of %d started: %d Builder(s), each in its own worktree from %s, due by %s.\n", n, len(plan), len(msgs), shortID(from), h.e.Now().Add(h.builderDeadline()).Format("15:04"))
	b.WriteString(invokeText(msgs))
	return b.String(), nil
}

func invokeLine(p *TaskPacket, t Task) string {
	return fmt.Sprintf("- %s: \"%s\"", t.ID, taskMessage(p.ID, t))
}

// taskMessage is the exact message a Builder is invoked with.
func taskMessage(packet string, t Task) string {
	return fmt.Sprintf("SHIP task packet %s for task %s (%s). Fetch it with ship_packet and follow it.", packet, t.ID, clip(t.Title, 80))
}

func invokeText(msgs []string) string {
	return "Invoke the ship-builder subagent once per line, all in this turn so they work at the same time, each with exactly its message:\n" +
		strings.Join(msgs, "\n") +
		"\nThen wait for their replies without polling or editing files. A Builder that replies NO TOOLS: invoke it once more with the same message (free; not a retry). When every Builder has replied, call ship_wave(item) again."
}

// issueAttempt starts a fresh attempt at task t in wave n from commit from: the task's
// branch is moved to from, its worktree recreated and a new packet recorded.
func (h *handle) issueAttempt(ctx context.Context, t Task, n int, from, reason, fix string) (*TaskPacket, error) {
	r := h.repo()
	path, branch := taskWorktree(h.st.Root, h.st.Item, t.ID), taskBranch(h.st.Item, t.ID)
	if ok, _ := r.WorktreeExists(ctx, path); ok {
		if _, err := h.effect("remove", map[string]string{"path": path}, func() (map[string]string, error) {
			return nil, r.Remove(ctx, path)
		}); err != nil {
			return nil, err
		}
	} else if err := os.RemoveAll(path); err != nil {
		return nil, err
	}
	if err := r.SetRef(ctx, "refs/heads/"+branch, from); err != nil {
		return nil, err
	}
	if _, err := h.effect("add", map[string]string{"path": path, "branch": branch, "base": from}, func() (map[string]string, error) {
		return nil, r.Add(ctx, path, branch, from, h.charter.Team.Shared())
	}); err != nil {
		return nil, err
	}
	if len(t.Pre) > 0 {
		var err error
		if from, err = runTaskPre(ctx, h, t, path); err != nil {
			return nil, err
		}
	}
	all := 0
	if h.st.Crew != nil {
		all, _ = h.st.Crew.AttemptsOf(t.ID)
	}
	return h.createTaskPacket(t, n, all+1, from, reason, fix)
}

// taskStates describes each task of wave w and reports whether all have reported.
func (h *handle) taskStates(ctx context.Context, w *WaveState) (string, bool) {
	c, now := h.st.Crew, h.e.Now()
	r := h.repo()
	var lines []string
	all := true
	for _, id := range w.Tasks {
		a := c.Current(id)
		var s string
		switch {
		case a == nil:
			s, all = "no live attempt: ship_wave(item, retry=\""+id+"\")", false
		case a.Report != nil:
			s = fmt.Sprintf("reported (%s; %s)", shortID(a.Report.Commit), listFiles(a.Report.Files, 6))
		case !worktreeThere(ctx, r, a.Worktree):
			s, all = fmt.Sprintf("lost: its worktree %s is gone. ship_wave(item, retry=\"%s\") starts it again", a.Worktree, id), false
		case now.After(a.Deadline):
			s, all = fmt.Sprintf("timed out at %s: ship_wave(item, retry=\"%s\"), or solo=true to build the rest yourself", a.Deadline.Local().Format("15:04"), id), false
		case a.ClaimSession == "":
			s, all = fmt.Sprintf("not started (no ship_packet call since %s). If its Builder replied NO TOOLS, invoke it once more with the same message; that is not a retry", a.Created.Local().Format("15:04")), false
		case now.Sub(a.LastSide) > h.heartbeat():
			s, all = fmt.Sprintf("stalled: no SHIP call for %d min (last %s). If its Builder stopped, ship_wave(item, retry=\"%s\")", int(now.Sub(a.LastSide)/time.Minute), a.LastSide.Local().Format("15:04"), id), false
		default:
			s, all = fmt.Sprintf("running: %d write(s), %d run(s), last call %s, due %s", a.Writes, len(a.Runs), a.LastSide.Local().Format("15:04"), a.Deadline.Local().Format("15:04")), false
			if n := len(a.Rejections); n > 0 {
				s += "; last report refused: " + clip(a.Rejections[n-1], 200)
			}
		}
		if a != nil && a.Attempt > 1 {
			s = fmt.Sprintf("attempt %d, ", a.Attempt) + s
		}
		lines = append(lines, "- "+id+": "+s)
	}
	return strings.Join(lines, "\n"), all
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
func (h *handle) retryTask(ctx context.Context, w *WaveState, id, why string) (string, error) {
	id = strings.TrimSpace(id)
	t, ok := h.task(id)
	if !ok || !slices.Contains(w.Tasks, id) {
		return "", fmt.Errorf("task %q isn't in wave %d (%s)", id, w.N, strings.Join(w.Tasks, ", "))
	}
	c := h.st.Crew
	cur := c.Current(id)
	held := h.heldTask(id)
	if cur != nil && cur.Report != nil && !held {
		return "", fmt.Errorf("%s already reported; nothing to retry. Call ship_wave(item) to integrate", id)
	}
	if c.retriesLeft(id) <= 0 {
		return "", fmt.Errorf("%s used its retry. Ask the user: `ship decide %s retry-task %s` allows one more, or ship_wave(item, solo=true) to build the rest yourself", id, h.st.Item, id)
	}
	fix := "This is a retry"
	if cur != nil {
		fix += fmt.Sprintf(" of attempt %d", cur.Attempt)
		if err := h.append("task_superseded", "", map[string]string{"packet": cur.Packet, "reason": "the Lead retried it"}); err != nil {
			return "", err
		}
		if n := len(cur.Rejections); n > 0 {
			fix += ". Its last report was refused: " + clip(cur.Rejections[n-1], 600)
		}
	}
	if strings.TrimSpace(why) != "" {
		fix += ". The Lead says: " + clip(strings.TrimSpace(why), 400)
	}
	from, err := h.integrationHead(ctx, w)
	if err != nil {
		return "", err
	}
	p, err := h.issueAttempt(ctx, t, w.N, from, "retry", fix+".")
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Retry of %s started (attempt %d, from %s).\n", id, p.Attempt, shortID(from)) + invokeText([]string{invokeLine(p, t)}), nil
}

// heldTask reports whether task id is reported but blocked at integration with its
// automatic attempts used, so only the owner's grant lets it go again.
func (h *handle) heldTask(id string) bool {
	c := h.st.Crew
	return c.attemptsFor(id, "conflict") >= conflictRetry || c.attemptsFor(id, "fix") >= h.fixLimit()
}

// fixLimit is the automatic fix attempts per task at integration: the charter's
// conduct.fix_attempts for spec parts, one elsewhere.
func (h *handle) fixLimit() int {
	if h.st.SpecRole == "part" {
		return h.charter.FixAttempts()
	}
	return fixAttempts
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
// (then starts the next one, or applies the result) or starts the automatic retries.
func (h *handle) integrate(ctx context.Context, w *WaveState) (string, error) {
	r := h.repo()
	mpath, ib := mergeWorktree(h.st.Root, h.st.Item), integrationBranch(h.st.Item)
	head, err := r.RefCommit(ctx, "refs/heads/"+ib)
	if err != nil {
		return "", err
	}
	if head == "" {
		head = w.Base
	}
	if ok, _ := r.WorktreeExists(ctx, mpath); !ok {
		if _, err := h.effect("add", map[string]string{"path": mpath, "branch": ib, "base": head}, func() (map[string]string, error) {
			return nil, r.Add(ctx, mpath, ib, head, h.charter.Team.Shared())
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
	var b strings.Builder
	if len(conflicts) > 0 {
		fmt.Fprintf(&b, "Wave %d: merged %s.\n", w.N, orNone(merged))
		var msgs, decide []string
		for _, id := range w.Tasks {
			paths, ok := conflicts[id]
			if !ok {
				continue
			}
			if c.attemptsFor(id, "conflict") >= conflictRetry {
				decide = append(decide, fmt.Sprintf("%s conflicts again in %s (branch %s kept)", id, strings.Join(paths, ", "), taskBranch(h.st.Item, id)))
				continue
			}
			t, _ := h.task(id)
			p, err := h.issueAttempt(ctx, t, w.N, head, "conflict",
				fmt.Sprintf("Your earlier work conflicted with the other tasks' merged work in %s. This attempt starts from the merged code: redo your change on top of it, prove your criteria again and report.", strings.Join(paths, ", ")))
			if err != nil {
				return "", err
			}
			fmt.Fprintf(&b, "%s conflicted in %s: an automatic retry from the merged code started.\n", id, strings.Join(paths, ", "))
			msgs = append(msgs, invokeLine(p, t))
		}
		if len(msgs) > 0 {
			b.WriteString(invokeText(msgs) + "\n")
		}
		if len(decide) > 0 {
			b.WriteString(h.decisionText(decide))
		}
		return strings.TrimRight(b.String(), "\n"), nil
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
	for _, cr := range crits {
		rec, tail, err := runCriterionIn(ctx, h.e, h.charter, h.pid, mpath, h.st.Item, cr, integrationRun)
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
		rec, tail, err := runCriterionIn(ctx, h.e, h.charter, h.pid, mpath, h.st.Item, d.criterion, integrationRun)
		if err != nil {
			return "", fmt.Errorf("integration check %s: %w", d.label, err)
		}
		checks = append(checks, fmt.Sprintf("%s %s (%s)", d.label, rec.Verdict, testCount(rec.Tests)))
		if !evidence.IsPass(rec) {
			fmt.Fprintf(&b, "%s (`%s`) fails on the merged code (wave %d of %d); fix it before the work is applied:\n%s\n", d.label, d.criterion.Check, w.N, len(c.wavePlan()), indent(strings.TrimSpace(tailOf(tail, 1500))))
		}
	}
	if len(failedBy) > 0 {
		fmt.Fprintf(&b, "Wave %d merged (%s) but its checks fail on the merged code: %s.\n", w.N, shortID(head), strings.Join(checks, "; "))
		var msgs, decide []string
		for _, id := range w.Tasks {
			fails, ok := failedBy[id]
			if !ok {
				continue
			}
			if c.attemptsFor(id, "fix") >= h.fixLimit() {
				decide = append(decide, fmt.Sprintf("%s still fails at integration after its fix attempt", id))
				continue
			}
			t, _ := h.task(id)
			p, err := h.issueAttempt(ctx, t, w.N, head, "fix",
				"Each task passed alone, but at integration "+strings.Join(fails, "\n")+"\nThis attempt starts from the merged code: make your criteria pass on it and report.")
			if err != nil {
				return "", err
			}
			fmt.Fprintf(&b, "%s gets one fix attempt from the merged code.\n", id)
			msgs = append(msgs, invokeLine(p, t))
		}
		if len(msgs) > 0 {
			b.WriteString(invokeText(msgs) + "\n")
		}
		if len(decide) > 0 {
			b.WriteString(h.decisionText(decide))
		}
		return strings.TrimRight(b.String(), "\n"), nil
	}
	in := Integration{Wave: w.N, Commit: head, Merged: merged, Checks: checks, Failed: unowned}
	if err := h.append("wave_integrated", "", in); err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "Wave %d integrated at %s: %s merged; checks on the merged code: %s.\n", w.N, shortID(head), strings.Join(merged, ", "), orNone(checks))
	if len(unowned) > 0 {
		fmt.Fprintf(&b, "Integration criteria %s still fail on the merged code: fix them in your checkout after the work is applied; finish reruns them.\n", strings.Join(unowned, ", "))
	}
	for _, id := range w.Tasks {
		if a := c.Current(id); a != nil && a.Report != nil {
			if deps := newDependencies(ctx, h.repo(), a.From, a.Report.Commit); len(deps) > 0 {
				fmt.Fprintf(&b, "%s adds a dependency: %s. Check it is needed (a note, not a block).\n", id, strings.Join(deps, ", "))
			}
		}
		if a := c.Current(id); a != nil && a.Report != nil && (a.Report.Skipped != "" || a.Report.Risks != "") {
			fmt.Fprintf(&b, "%s says (a claim to check): %s\n", id, clip(strings.TrimSpace(a.Report.Skipped+" "+a.Report.Risks), 300))
		}
	}
	txt, err := h.afterIntegration(ctx, h.st.Crew.Wave(w.N))
	return b.String() + txt, err
}

func (h *handle) decisionText(why []string) string {
	return "Needs the user: " + strings.Join(why, "; ") + ". Ask them to choose `ship decide " + h.st.Item + " retry-task TASK` (one more attempt), or ship_wave(item, solo=true) to build the rest yourself. Don't retry on your own."
}

// afterIntegration removes the integrated wave's task worktrees and starts the next
// wave, or applies the result after the last one.
func (h *handle) afterIntegration(ctx context.Context, w *WaveState) (string, error) {
	r := h.repo()
	for _, id := range w.Tasks {
		path := taskWorktree(h.st.Root, h.st.Item, id)
		if ok, _ := r.WorktreeExists(ctx, path); ok {
			if _, err := h.effect("remove", map[string]string{"path": path}, func() (map[string]string, error) {
				return nil, r.Remove(ctx, path)
			}); err != nil {
				return "", err
			}
		}
	}
	plan := h.st.Crew.wavePlan()
	if w.N < len(plan) {
		return h.startWave(ctx, w.N+1, plan)
	}
	if a := h.st.Crew.Apply; a != nil && !a.Applied {
		return h.heldText(a), nil
	}
	return h.applyBack(ctx)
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

// removeCrewWorktrees removes every engine worktree of the item; branches stay.
func (h *handle) removeCrewWorktrees(ctx context.Context) {
	r := h.repo()
	dir := filepath.Join(h.st.Root, ".ship", "wt", h.st.Item)
	ents, _ := os.ReadDir(dir)
	for _, en := range ents {
		path := filepath.Join(dir, en.Name())
		_, _ = h.effect("remove", map[string]string{"path": path}, func() (map[string]string, error) {
			return nil, r.Remove(ctx, path)
		})
	}
	_ = os.Remove(dir)
	_ = os.Remove(filepath.Join(h.st.Root, ".ship", "wt"))
}

// goSolo stops the crew: unreported attempts are superseded, worktrees removed, and
// any integrated work applied; the Lead builds the remaining tasks in the checkout.
func (h *handle) goSolo(ctx context.Context, reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "the Lead went solo"
	}
	c := h.st.Crew
	integrated := map[string]bool{}
	if c != nil {
		for _, w := range c.Waves {
			if w.Integrated != nil {
				for _, id := range w.Integrated.Merged {
					integrated[id] = true
				}
			}
		}
	}
	if err := h.append("crew_solo", "", map[string]string{"reason": clip(reason, 300)}); err != nil {
		return "", err
	}
	var b strings.Builder
	if len(integrated) > 0 && (c.Apply == nil || !c.Apply.Applied) && c.Head() != c.Base {
		txt, err := h.applyBack(ctx)
		if err != nil {
			return "", err
		}
		b.WriteString(txt + "\n")
	}
	h.removeCrewWorktrees(ctx)
	var left []string
	for _, t := range h.st.Tasks {
		if !integrated[t.ID] {
			left = append(left, t.ID+" "+t.Title)
		}
	}
	fmt.Fprintf(&b, "The crew stopped (%s). Build these tasks yourself in your checkout, in plan order: %s. Their criteria and any RED a Builder recorded carry over.\nNext: %s", reason, orNone(left), NextAction(h.st, h.charter, ""))
	return b.String(), nil
}

func worktreeThere(ctx context.Context, r worktree.Repo, path string) bool {
	ok, err := r.WorktreeExists(ctx, path)
	return ok || err != nil // unknown counts as there: a git hiccup isn't a lost task
}

// checkoutDrift reports files in the owner's checkout that changed since wave w started.
// A Builder could write there with an absolute path; SHIP can't tell who did it, so it
// says what changed. The apply step decides whether the change collides.
func (h *handle) checkoutDrift(ctx context.Context, w *WaveState) string {
	changed := h.driftPaths(ctx, w)
	if len(changed) == 0 {
		return ""
	}
	return fmt.Sprintf("Your checkout changed during wave %d: %s (by you, or a Builder writing outside its worktree; SHIP can't tell which). Overlap with the crew's files holds the apply.\n", w.N, listFiles(changed, 8))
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

// checkScripts refuses a crew whose checks run a script from the repository (./gradlew,
// ./mvnw, ./check.sh) that is missing or not executable in the checkout (0.3.5).
// Builders write text files only, so they can't run `gradle wrapper`, add the wrapper's
// jar or set the executable bit; on ship-bench every Builder RED was "command not found".
func (h *handle) checkScripts(taskIDs []string) error {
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
		return nil
	}
	var why []string
	if len(missing) > 0 {
		why = append(why, strings.Join(missing, ", ")+" doesn't exist yet")
	}
	if len(plain) > 0 {
		why = append(why, strings.Join(plain, ", ")+" is not executable")
	}
	return fmt.Errorf("the crew can't start: the checks run %s. Builders write text files only: they can't run a generator (gradle wrapper, mvn wrapper:wrapper, flutter create), add binary files or set the executable bit. Make it yourself with ship_run first (for example `gradle wrapper` for ./gradlew, or chmod +x), then call ship_wave again", strings.Join(why, " and "))
}
