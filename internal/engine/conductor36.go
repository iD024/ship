package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/spec"
)

// 0.3.6 section 3.1: the Conductor. Next runs every code step of a spec build (setup,
// merges, checks, finish, the commit to a ship branch) and returns to the Lead only
// agent steps, owner questions and the final report. The blueprint is computed from the
// item logs on every call, so a call after any interruption continues where it stopped.

type NextInput struct {
	Project string `json:"project"`
	Spec    string `json:"spec,omitempty"`   // default: newest planned spec of the project
	Run     string `json:"run,omitempty"`    // default: the spec's current run
	WaitS   int    `json:"wait_s,omitempty"` // budget for code steps in this call, default 60, max 300
	Done    string `json:"done,omitempty"`   // "lead" fallback only: task id the Lead finished itself
	// Disclosures is the Lead's account for work it built itself; integrity "strict" needs it.
	Disclosures string `json:"disclosures,omitempty"`
	// Fix (0.3.7) is the owner's words ("fix it") after an ask that the fix steps ran
	// out: it grants one more Builder fix. Hint is the Lead's diagnosis for that Builder.
	Fix  string `json:"fix,omitempty"`
	Hint string `json:"hint,omitempty"`
}

type NextResult struct {
	Run    string       `json:"run"`
	Step   string       `json:"step"`
	Action string       `json:"action"` // invoke | wait | ask | do | done | stopped
	Invoke []Invocation `json:"invoke,omitempty"`
	Do     string       `json:"do,omitempty"`
	Ask    string       `json:"ask,omitempty"`
	Say    string       `json:"say,omitempty"`
	Report string       `json:"report,omitempty"`
	Next   string       `json:"next"`

	packets []string // handed out by this result (recorded in conduct_step)
	task    string
}

type Invocation struct {
	Agent   string `json:"agent"`
	Message string `json:"message"`
}

const noToolsNext = "If a Builder replies NO TOOLS, just call ship_next: it starts that Builder again."

// reinvokeAfter is how long an invoked Builder may go without claiming its packet before
// ship_next treats it as a start that never saw its tools (NO TOOLS) and invokes it again
// (0.3.7). A Builder's first call is ship_packet, so a running one claims within seconds.
var reinvokeAfter = 15 * time.Second

// maxReinvokes is how many times ship_next starts the same Builder again before asking.
const maxReinvokes = 2

const (
	agentBuilder = "ship-builder"
	agentLite    = "ship-builder-lite"
)

// builderFor picks the subagent for an attempt at task t (0.3.6 section 4.1). The lite
// Builder (the fast model) takes a first attempt at a small task: at most 2 files, at
// most 3 criteria, no sensitive or UI path, no pre commands. It needs its role file, and
// every later attempt (escalate, retry, fix) goes to ship-builder.
func (h *handle) builderFor(t Task, attempt int, reason string) string {
	mode := h.charter.Team.BuilderModelMode()
	if mode == "inherit" || attempt > 1 || reason != "" {
		return agentBuilder
	}
	if _, err := os.Stat(liteRolePath(h.st.Root)); err != nil {
		return agentBuilder
	}
	if mode == "flash" {
		return agentLite
	}
	sens := append([]string{".ship/**"}, h.charter.Sensitive...)
	if len(t.Writes) > 2 || len(t.Criteria) > 3 || len(t.Pre) > 0 || len(policy.SensitiveMatches(t.Writes, sens)) > 0 {
		return agentBuilder
	}
	for _, w := range t.Writes {
		if isGlob(w) || isUIPath(w, h.charter.UI) {
			return agentBuilder
		}
	}
	return agentLite
}

// escalateTask retires a lite attempt that failed and issues one attempt on ship-builder.
// It is an extra attempt (reason "escalate"): the Lead's retries stay untouched.
func (h *handle) escalateTask(ctx context.Context, w *WaveState, a *TaskAttempt, why string) error {
	t, _ := h.task(a.Task)
	if err := h.append("task_superseded", "", map[string]string{"packet": a.Packet, "reason": "escalated to " + agentBuilder}); err != nil {
		return err
	}
	fix := "The first attempt (on the small-task model) " + why + "."
	if n := len(a.Rejections); n > 0 {
		fix += " Its last report was refused: " + clip(a.Rejections[n-1], 600)
	}
	from, err := h.integrationHead(ctx, w)
	if err != nil {
		return err
	}
	_, err = h.issueAttempt(ctx, t, w.N, from, "escalate", fix)
	return err
}

// takeover records the in-flight tasks whose files the checkout changed since wave w
// started, once per task and file set, and tells the owner in one line. The apply step
// holds any edit that collides with the crew's work.
func (n *conductor) takeover(ctx context.Context, w *WaveState) error {
	h := n.h
	changed := h.driftPaths(ctx, w)
	for _, id := range w.Tasks {
		t, _ := h.task(id)
		var files []string
		for _, f := range changed {
			if slices.ContainsFunc(t.Writes, func(x string) bool { return x == f || isGlob(x) && policy.MatchGlob(x, f) }) {
				files = append(files, f)
			}
		}
		if len(files) == 0 || slices.ContainsFunc(h.st.Takeovers, func(k Takeover) bool { return k.Task == id && k.Wave == w.N && slices.Equal(k.Files, files) }) {
			continue
		}
		if err := h.append("lead_takeover", "", Takeover{Task: id, Wave: w.N, Files: files}); err != nil {
			return err
		}
		n.said = append(n.said, fmt.Sprintf("Your checkout changed %s while %s was out; SHIP keeps your edit and holds the Builder's work if they collide.", listFiles(files, 6), id))
	}
	return nil
}

type conductor struct {
	e        *Engine
	in       NextInput
	root     string
	run      string
	charter  policy.Charter
	until    time.Time
	h        *handle
	release  func()
	part     spec.Part
	plan     spec.Plan
	lead     bool     // the Lead builds the tasks (no Builder role, or spec.runner "lead")
	closed   bool     // the part is finished, summarized and committed
	said     []string // finished-part lines for the Lead to show
	more     bool     // parts remain after this one
	pid, rel string   // the project and the spec file, for the plan file's ticks
}

// Next advances the spec build as far as code steps allow.
func (e *Engine) Next(ctx context.Context, in NextInput) (NextResult, error) {
	root, pid, _, err := e.ensureProject(ctx, in.Project, false)
	if err != nil {
		return NextResult{}, err
	}
	rel := in.Spec
	if rel == "" {
		for _, st := range e.projectStates(pid) {
			if st.SpecRole == "intake" && st.Status == StAnswered && st.SpecSrc != nil {
				rel = st.Spec
				break
			}
		}
		if rel == "" {
			return NextResult{}, errors.New("no planned spec in this project: run /ship build SPEC and finish the intake first")
		}
	}
	if rel, _, err = resolveSpecFile(root, rel); err != nil {
		return NextResult{}, err
	}
	charter, _, err := policy.Load(root)
	if err != nil {
		return NextResult{}, err
	}
	wait := min(max(in.WaitS, 0), 300)
	if wait == 0 {
		wait = 60
	}
	n := &conductor{e: e, pid: pid, rel: rel, in: in, root: root, charter: charter, until: e.Now().Add(time.Duration(wait) * time.Second)}
	for range 100 {
		v := e.specViewOf(pid, rel)
		if v.planned == nil {
			return NextResult{}, fmt.Errorf("%s has no finished plan yet", rel)
		}
		n.run, n.plan = v.planned.run(), v.planned.SpecPlan
		if in.Run != "" && in.Run != n.run {
			return NextResult{}, fmt.Errorf("run %s is not the current run of %s (%s)", in.Run, rel, n.run)
		}
		var cur *State
		closed := 0
		for _, p := range n.plan.Parts {
			if pi := v.parts[p.ID]; pi != nil && pi.run() == n.run {
				if partClosed(pi, charter) {
					closed++
				} else if cur == nil {
					cur, n.part = pi, p
				}
			}
		}
		if cur == nil {
			if closed == len(n.plan.Parts) {
				return n.finalReport(ctx, v)
			}
			next, blocked := v.next(n.plan)
			if next == "" {
				return NextResult{Run: n.run, Step: "waiting", Action: "ask", Ask: v.idle(n.plan, blocked), Say: strings.Join(n.said, "\n"),
					Next: "tell the owner this, and call ship_next again after they answer"}, nil
			}
			if _, err := e.startPart(ctx, StartInput{Project: in.Project, Part: next}, v); err != nil {
				return NextResult{}, err
			}
			continue
		}
		n.more = closed+1 < len(n.plan.Parts)
		res, err := n.drivePart(ctx, cur.Item)
		if err != nil || res != nil {
			if res == nil {
				return NextResult{}, err
			}
			return *res, err
		}
	}
	return NextResult{}, errors.New("the conductor made no progress; run `ship status` and tell the owner")
}

func partClosed(pi *State, c policy.Charter) bool {
	return finished(pi) && pi.PartSummary != "" && (c.SpecCommit() == "off" || pi.BranchCommit != nil)
}

// drivePart holds the part item's lock and runs its steps; nil, nil means the part is closed.
func (n *conductor) drivePart(ctx context.Context, item string) (*NextResult, error) {
	var err error
	if n.release, err = n.e.begin(item, "ship_next"); err != nil {
		return nil, err
	}
	defer func() { n.release() }()
	if n.h, err = n.e.open(item, true, false); err != nil {
		return nil, err
	}
	h := n.h
	if h.policyPending {
		return n.ask(n.part.ID, policyMessage(item))
	}
	if _, err := h.recoverEffects(ctx); err != nil {
		return nil, err
	}
	if _, err := h.reapCutOff(); err != nil {
		return nil, err
	}
	n.closed = false
	_, statErr := os.Stat(builderRolePath(n.root))
	n.lead = statErr != nil || n.charter.SpecRunner() == "lead"
	for !n.closed {
		if n.e.Now().After(n.until) {
			return n.emit(n.part.ID, NextResult{Action: "wait", Next: "call ship_next again: the step budget of this call ended and it resumes where it stopped"})
		}
		r, err := n.step(ctx)
		var sf *SetupFailure
		if errors.As(err, &sf) {
			r, err = n.ask(n.part.ID+" setup", sf.Error(), "tell the owner; they can fix the environment and say continue")
		}
		if r != nil || err != nil {
			return r, err
		}
	}
	return nil, nil
}

// step does one step of the part's blueprint; nil, nil means "go round again".
func (n *conductor) step(ctx context.Context) (*NextResult, error) {
	h := n.h
	st := h.st
	switch {
	case finished(st):
		return n.complete(ctx)
	case st.Status == StCancelled || st.Status == StException:
		return n.ask(n.part.ID, fmt.Sprintf("%s is %s, so the spec build stopped. Restart it with ship_start(spec=%s, part=%s), or replan.", n.part.ID, st.Status, st.Spec, n.part.ID))
	case len(st.Tasks) == 0:
		return n.ask(n.part.ID, n.part.ID+" has no tasks in the plan: replan it with tasks and criteria.")
	}
	if !n.lead && !st.CrewPlanned {
		if err := h.recordTasks(&planResult{tasks: st.Tasks, crew: true}); err != nil {
			return nil, err
		}
	}
	if err := runPartSetup(ctx, h, n.part); err != nil {
		return nil, err
	}
	if n.lead {
		return n.leadStep(ctx)
	}
	return n.crewStep(ctx)
}

// ---------- Builders ----------

func (n *conductor) crewStep(ctx context.Context) (*NextResult, error) {
	h := n.h
	c := h.st.Crew
	if c != nil {
		var out, fresh []*TaskAttempt
		for _, a := range c.Attempts {
			if c.Current(a.Task) == a && a.Report == nil {
				out = append(out, a)
				if !h.st.Issued[a.Packet] {
					fresh = append(fresh, a)
				}
			}
		}
		if len(fresh) > 0 {
			return n.invoke(fresh)
		}
		if len(out) > 0 {
			if r, err := n.unstarted(ctx, out); r != nil || err != nil {
				return r, err
			}
			for _, a := range out {
				if a.Agent == agentLite && a.Reason != "finish_fix" && (n.e.Now().After(a.Deadline) || len(a.Rejections) >= 2) {
					why := "missed its deadline"
					if !n.e.Now().After(a.Deadline) {
						why = "had its report refused twice"
					}
					return nil, h.escalateTask(ctx, c.Wave(a.Wave), a, why)
				}
				if n.e.Now().After(a.Deadline) && a.Reason != "finish_fix" && c.retriesLeft(a.Task) > 0 {
					_, err := h.retryTask(ctx, c.Wave(a.Wave), a.Task, "its Builder missed the deadline")
					return nil, err
				}
			}
			states, _ := h.taskStates(ctx, c.Wave(out[0].Wave))
			return n.wait(fmt.Sprintf("%s wave %d", n.part.ID, out[0].Wave), "Builders are out:\n"+states)
		}
	}
	step := n.part.ID + " wave 1"
	if c == nil || len(c.Waves) == 0 {
		plan, err := h.conductorWaves(ctx)
		if err != nil {
			return nil, err
		}
		if err := h.checkScripts(plan[0]); err != nil {
			why, _, _ := strings.Cut(err.Error(), ". Builders write")
			return n.ask(step, why+". Add a setup command that creates it (for example `gradle wrapper`) to the part's setup in the plan, or create it yourself, then say continue.")
		}
		_, err = h.startWave(ctx, 1, plan)
		return nil, err
	}
	w := c.Waves[len(c.Waves)-1]
	step = fmt.Sprintf("%s wave %d", n.part.ID, w.N)
	switch {
	case w.Integrated == nil:
		for _, id := range w.Tasks {
			if c.Current(id) == nil { // a start that stopped half-way (a pre command failed)
				t, _ := h.task(id)
				if _, err := h.issueAttempt(ctx, t, w.N, w.Base, "", ""); err != nil {
					return nil, err
				}
				return nil, nil
			}
		}
		if err := n.takeover(ctx, w); err != nil {
			return nil, err
		}
		text, err := h.integrate(ctx, w)
		if err != nil {
			return nil, err
		}
		n.e.tickPlanFile(n.pid, n.rel)
		if cc := h.st.Crew; cc.Wave(w.N).Integrated == nil && !slices.ContainsFunc(cc.Attempts, func(a *TaskAttempt) bool { return cc.Current(a.Task) == a && a.Report == nil }) {
			why := clip(text, 800)
			if _, after, ok := strings.Cut(text, "Needs the user: "); ok {
				why, _, _ = strings.Cut(after, ". Ask them")
			}
			return n.ask(step, fmt.Sprintf("%s can't be integrated: %s. Tell the owner: `ship decide %s retry-task TASK` allows one more attempt.", step, why, h.st.Item))
		}
		return nil, nil
	case w.N < len(c.wavePlan()) || c.Apply == nil:
		_, err := h.afterIntegration(ctx, w)
		return nil, err
	case !c.Apply.Applied:
		return n.ask(step, h.heldText(c.Apply))
	}
	return n.finishStep(ctx)
}

// unstarted handles invoked Builders that never claimed their packet (0.3.7): ship_next is
// called once the Builders replied, so an unclaimed packet is a start that never saw its
// tools. A packet invoked moments ago gets a short wait (inside this call's budget) for
// its claim; after reinvokeAfter it is invoked again, at most maxReinvokes times, then the
// owner is asked to restart the App.
func (n *conductor) unstarted(ctx context.Context, out []*TaskAttempt) (*NextResult, error) {
	h := n.h
	for {
		var again []*TaskAttempt
		wait := time.Duration(0)
		for _, a := range out {
			if !a.Claimed.IsZero() || !h.st.Issued[a.Packet] || n.e.Now().After(a.Deadline) {
				continue // claimed, not handed out yet, or past its deadline (retry/escalate decide)
			}
			since := a.Created
			if r := h.st.Reinvoked[a.Packet]; len(r) > 0 {
				since = r[len(r)-1]
			}
			if age := n.e.Now().Sub(since); age < reinvokeAfter {
				wait = max(wait, reinvokeAfter-age)
				continue
			}
			again = append(again, a)
		}
		if len(again) > 0 {
			for _, a := range again {
				if len(h.st.Reinvoked[a.Packet]) >= maxReinvokes {
					return n.ask(n.part.ID+" builders", fmt.Sprintf("The Builder for %s started %d times without seeing its SHIP tools (NO TOOLS). Restart the Antigravity App (or reconnect the ship_build server), then say continue.", a.Task, maxReinvokes+1))
				}
			}
			for _, a := range again {
				if err := h.append("builder_reinvoke", "", map[string]string{"packet": a.Packet, "task": a.Task}); err != nil {
					return nil, err
				}
			}
			return n.invoke(again)
		}
		if wait == 0 || n.e.Now().Add(wait).After(n.until) {
			return nil, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
		if err := h.reload(); err != nil {
			return nil, err
		}
		c := h.st.Crew
		out = out[:0]
		for _, a := range c.Attempts {
			if c.Current(a.Task) == a && a.Report == nil {
				out = append(out, a)
			}
		}
	}
}

func (n *conductor) invoke(atts []*TaskAttempt) (*NextResult, error) {
	h := n.h
	r := NextResult{Action: "invoke", Next: "Invoke each Builder with exactly its message, all in this turn so they run at the same time. Then wait for their replies without polling or editing files, and call ship_next again. " + noToolsNext}
	step := fmt.Sprintf("%s wave %d", n.part.ID, atts[0].Wave)
	if atts[0].Reason == "finish_fix" {
		step = n.part.ID + " finish fix"
	}
	for _, a := range atts {
		t, _ := h.task(a.Task)
		r.Invoke = append(r.Invoke, Invocation{Agent: cmp.Or(a.Agent, agentBuilder), Message: taskMessage(a.Packet, t)})
		r.packets = append(r.packets, a.Packet)
	}
	return n.emit(step, r)
}

// conductorWaves lays the part's tasks out: the plan's layout when ParallelPart allows
// it (team.parallel "on", or "auto" and the part qualifies) and every task is in it, else
// one task per wave in plan order (dependencies first).
func (h *handle) conductorWaves(ctx context.Context) ([][]string, error) {
	if h.charter.Team.ParallelMode() != "off" {
		if l, err := h.crewLayout(ctx); err == nil {
			total := 0
			for _, x := range l.Waves {
				total += len(x)
			}
			if par, _ := ParallelPart(l, h.st.Tasks, h.charter.Team.ParallelMode()); par && total == len(h.st.Tasks) {
				return l.Waves, nil
			}
		}
	}
	var out [][]string
	done := map[string]bool{}
	for len(done) < len(h.st.Tasks) {
		before := len(done)
		for _, t := range h.st.Tasks {
			if !done[t.ID] && !slices.ContainsFunc(t.DependsOn, func(d string) bool { return !done[d] }) {
				done[t.ID] = true
				out = append(out, []string{t.ID})
				break
			}
		}
		if len(done) == before {
			return nil, errors.New("the part's tasks depend on each other in a cycle")
		}
	}
	return out, nil
}

// ---------- the Lead builds (no Builder role, or spec.runner "lead") ----------

func (n *conductor) leadStep(ctx context.Context) (*NextResult, error) {
	h := n.h
	if d := strings.TrimSpace(n.in.Done); d != "" && !h.st.Issued["done:"+d] {
		t, ok := h.task(d)
		if !ok {
			return nil, fmt.Errorf("done=%q: %s has no such task", d, n.part.ID)
		}
		var fails []string
		for _, cr := range h.st.Criteria {
			if slices.Contains(t.Criteria, cr.ID) {
				f, err := h.runCrit(ctx, cr, "green")
				if err != nil {
					return nil, err
				}
				if f != "" {
					fails = append(fails, fmt.Sprintf("%s (`%s`):\n%s", cr.ID, cr.Check, indent(f)))
				}
			}
		}
		if len(fails) > 0 {
			return n.doTask(ctx, t, "Your checks fail in the checkout:\n"+strings.Join(fails, "\n"))
		}
		if err := h.append("conduct_step", "", ConductStep{Step: h.nextStep(), Action: "did", Packets: []string{"done:" + d}, Task: d}); err != nil {
			return nil, err
		}
		n.e.tickPlanFile(n.pid, n.rel)
	}
	waves, err := h.conductorWaves(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range slices.Concat(waves...) {
		if !h.st.Issued["done:"+id] {
			t, _ := h.task(id)
			return n.doTask(ctx, t, "")
		}
	}
	return n.finishStep(ctx)
}

func (h *handle) nextStep() int {
	if h.st.LastStep != nil {
		return h.st.LastStep.Step + 1
	}
	return 1
}

// doTask hands task t to the Lead. The engine records each criterion's RED first.
func (n *conductor) doTask(ctx context.Context, t Task, failure string) (*NextResult, error) {
	h := n.h
	if !h.st.Issued["do:"+t.ID] {
		for _, cr := range h.st.Criteria {
			if slices.Contains(t.Criteria, cr.ID) && cr.ExpectRed && statusOf(h.st, cr, "", h.charter.EnvKeys).needsRed(h.st, cr) {
				if _, err := h.runCrit(ctx, cr, "red"); err != nil {
					return nil, err
				}
			}
		}
	}
	all, _ := h.st.Crew.attemptsOrZero(t.ID)
	p, err := h.createTaskPacket(t, 0, all+1, "", "", failure)
	if err != nil {
		return nil, err
	}
	p.Worktree = h.st.Root
	why := "no Builder role is installed (the owner runs `ship connect antigravity`)"
	if n.charter.SpecRunner() == "lead" {
		why = "the charter's spec.runner is \"lead\""
	}
	r := NextResult{Action: "do", task: t.ID, packets: []string{"do:" + t.ID},
		Do:   fmt.Sprintf("Build this task yourself in the checkout, with your own tools (%s). Paths are relative to the repository root; ignore the worktree and ship_* calls below.\n\n%s", why, RenderTaskPacket(p)),
		Next: fmt.Sprintf("Build %s, then call ship_next(done=%q). The engine runs its checks on your checkout.", t.ID, t.ID)}
	return n.emit(n.part.ID+" build "+t.ID, r)
}

func (c *Crew) attemptsOrZero(task string) (int, int) {
	if c == nil {
		return 0, 0
	}
	return c.AttemptsOf(task)
}

// runCrit runs criterion c's check in the checkout and returns the failure output
// ("" when it passed). A RED run's verdict is for the caller to ignore.
func (h *handle) runCrit(ctx context.Context, c Criterion, purpose string) (string, error) {
	dir, rel, err := within(h.st.Root, c.Cwd)
	if err != nil {
		return "", err
	}
	out, err := h.execute(ctx, c.Check, dir, rel, RunInput{Item: h.st.Item, Command: c.Check, Cwd: c.Cwd, Criterion: c.ID, Purpose: purpose}, nil, nil)
	switch {
	case err != nil:
		return "", err
	case out.Refused != "":
		return out.Refused, nil
	case evidence.IsPass(out.Evidence):
		return "", nil
	}
	return clip(strings.TrimSpace(tailOf(out.Tail, 1500)), 1500) + "\n(" + failHint(out.Tail) + ")", nil
}

// ---------- finish, review, commit ----------

// disclosures is what a finish or review request carries: the Builders' reports, or the
// Lead's own account. Under strict integrity a crew with nothing to report says so.
func (n *conductor) disclosures() string {
	h := n.h
	d := crewDisclosures(h.st.Crew)
	switch {
	case d != "":
		return d
	case strings.TrimSpace(n.in.Disclosures) != "":
		return strings.TrimSpace(n.in.Disclosures)
	case n.charter.Strict() && !n.lead && h.st.Crew != nil && len(h.st.Crew.Attempts) > 0:
		return "Builders reported nothing skipped and no risks."
	}
	return h.st.Disclosures
}

func (n *conductor) finishStep(ctx context.Context) (*NextResult, error) {
	h := n.h
	step := n.part.ID + " finish"
	prev, applied := h.st.LastFinish, false
	if fa := latestFinishFix(h.st.Crew); fa != nil && fa.Report != nil && !n.fixApplied(fa) {
		if err := n.applyFix(ctx, fa); err != nil {
			return n.ask(step, err.Error())
		}
		applied = true
	}
	disc := n.disclosures()
	if disc == "" && n.charter.Strict() {
		return n.ask(step, "Integrity is strict: "+n.part.ID+" can't finish without your disclosures (special cases, skipped checks, stubs, tests changed after RED; \"none\" if none).", "Call ship_next(disclosures=\"…\") with your honest account; or tell the owner.")
	}
	res, _, err := n.e.finishLocked(ctx, h, FinishInput{Summary: n.part.ID + ": " + n.part.Title, Disclosures: disc})
	if err != nil {
		return nil, err
	}
	if len(res.Missing) == 0 && (res.Status == StVerified || res.Status == StChecked) {
		if !applied {
			if err := n.noteCheckoutEdits(ctx, prev, res); err != nil {
				return nil, err
			}
		}
		return n.complete(ctx)
	}
	missing := strings.Join(res.Missing, "\n")
	if res.Status == StReadyForReview || strings.Contains(missing, "ship_review_request") {
		return n.review(ctx, step, res)
	}
	var failing []string
	for _, m := range res.Missing {
		if strings.Contains(m, "on the current snapshot (") || strings.Contains(m, " fails now:") {
			failing = append(failing, m)
		}
	}
	used := 0
	if c := h.st.Crew; c != nil {
		for _, a := range c.Attempts {
			if a.Reason == "finish_fix" {
				used++
			}
		}
	}
	allowed := h.charter.FixAttempts() + len(h.st.FixGrants)
	if g := strings.TrimSpace(n.in.Fix); g != "" && !n.lead && len(failing) > 0 && used >= allowed &&
		!slices.ContainsFunc(h.st.FixGrants, func(x FixGrant) bool { return x.Text == g }) {
		if err := h.append("fix_grant", "", FixGrant{Text: g, Hint: strings.TrimSpace(n.in.Hint)}); err != nil {
			return nil, err
		}
		allowed++
	}
	if len(failing) == 0 || n.lead || used >= allowed {
		if n.lead && len(failing) > 0 {
			return n.emit(step, NextResult{Action: "do", Do: "The part's checks fail in your checkout:\n" + missing, Next: "Fix it with your own tools, then call ship_next."})
		}
		if len(failing) > 0 {
			return n.ask(step, fmt.Sprintf("%s is NOT DONE and the fix steps are used up:\n%s", n.part.ID, missing),
				"Tell the owner what fails, in a few lines. If they say fix it, call ship_next(fix=\"<their words>\", hint=\"<your diagnosis, optional>\"): a Builder makes the fix. Don't edit product files yourself.")
		}
		return n.ask(step, fmt.Sprintf("%s is NOT DONE:\n%s", n.part.ID, missing))
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	t, text := n.finishFix(ctx, res, failing, snap.Tree)
	if used >= h.charter.FixAttempts() && len(h.st.FixGrants) > 0 {
		g := h.st.FixGrants[len(h.st.FixGrants)-1]
		text += "\nThe owner asked for this fix: " + clip(g.Text, 200) + "\n"
		if g.Hint != "" {
			text += "The Lead's diagnosis (check it against the output, don't trust it): " + clip(g.Hint, 1200) + "\n"
		}
	}
	r, ref := h.repo(), fmt.Sprintf("refs/ship/%s/fix%d", h.st.Item, used+1)
	out, err := h.effect("base", map[string]string{"ref": ref, "tree": snap.Tree}, func() (map[string]string, error) {
		c, err := r.Base(ctx, snap.Tree, "HEAD", "SHIP finish-fix base for "+h.st.Item)
		if err != nil {
			return nil, err
		}
		return map[string]string{"commit": c}, r.SetRef(ctx, ref, c)
	})
	if err != nil {
		return nil, err
	}
	_, err = h.issueAttempt(ctx, t, h.st.Crew.Latest(t.ID).Wave, out["commit"], "finish_fix", text)
	return nil, err
}

var reFilePath = regexp.MustCompile(`[A-Za-z0-9_./-]+\.[A-Za-z0-9]+`)

// noteCheckoutEdits records a lead_takeover (reason after_ask) when a part finish passes
// on a tree that differs from the failed finish before it and no Builder fix was applied
// in between: someone edited the checkout by hand, and the stats should say so.
func (n *conductor) noteCheckoutEdits(ctx context.Context, prev, res *FinishResult) error {
	if prev == nil || prev.Tree == "" || res.Tree == "" || prev.Tree == res.Tree || prev.Status == StVerified || prev.Status == StChecked || len(prev.Missing) == 0 {
		return nil
	}
	paths, err := n.h.repo().ChangedPaths(ctx, prev.Tree, res.Tree)
	if err != nil {
		return nil
	}
	var files []string
	for _, p := range paths {
		if !strings.HasPrefix(p, ".ship/") {
			files = append(files, p)
		}
	}
	if len(files) == 0 {
		return nil
	}
	return n.h.append("lead_takeover", "", Takeover{Files: files, Reason: "after_ask"})
}

// finishFix writes the fix packet for a failed part finish (0.3.7: regressions too). It
// carries every failing check with the last 60 lines of its output: this part's criteria
// and done checks, and earlier parts' checks this part broke. The task is the one that
// owns the first failing criterion, else the one that writes the first source file the
// output names, else the last. The fix may write every file of this part's tasks, and
// the non-test files the output names, earlier parts' included; earlier parts' tests stay
// read-only so a fix can't make a check pass by editing it.
func (n *conductor) finishFix(ctx context.Context, res *FinishResult, failing []string, tree string) (Task, string) {
	h := n.h
	t := h.st.Tasks[len(h.st.Tasks)-1]
	picked := false
	var b strings.Builder
	b.WriteString("The part's finish gate failed on the checkout after the crew's work was applied. Fix only what the output below shows.\n")
	var tails []string
	for _, ck := range checks(h.st, h.charter) {
		line := ""
		for _, f := range failing {
			if strings.HasPrefix(f, ck.label+":") {
				line = f
			}
		}
		if line == "" {
			continue
		}
		if !picked && ck.criterion.ID != "" {
			if id := h.owned()[ck.criterion.ID]; id != "" {
				t, _ = h.task(id)
				picked = true
			}
		}
		tail := ""
		if rec := statusOf(h.st, ck.criterion, "", h.charter.EnvKeys).last; rec != nil {
			tail = h.outputTail(*rec, 60)
		}
		fmt.Fprintf(&b, "\n%s\nLast lines of its output:\n%s\n", line, indent(tail))
		tails = append(tails, tail)
	}
	if res != nil {
		for _, r := range res.Regressions {
			tail := tailLines(r.Tail, 60)
			fmt.Fprintf(&b, "\n%s\nThis is earlier part %s's check: it passed before this part's change. Last lines of its output:\n%s\n", r.Line, r.Part, indent(tail))
			tails = append(tails, tail)
		}
	}
	files := treeFiles(ctx, h.st.Root, tree)
	var named []string
	for _, tail := range tails {
		for _, f := range namedFiles(tail, h.st.Root, files) {
			if !slices.Contains(named, f) {
				named = append(named, f)
			}
		}
	}
	partWrites := func(f string) bool {
		for _, ot := range h.st.Tasks {
			if slices.ContainsFunc(ot.Writes, func(w string) bool { return w == f || isGlob(w) && policy.MatchGlob(w, f) }) {
				return true
			}
		}
		return false
	}
	if !picked {
		for _, f := range named {
			if isTestPath(f) {
				continue
			}
			if id := writerOf(h.st.Tasks, f); id != "" {
				t, _ = h.task(id)
				break
			}
		}
	}
	t.Writes = slices.Clone(t.Writes)
	for _, ot := range h.st.Tasks {
		for _, w := range ot.Writes {
			if !slices.Contains(t.Writes, w) {
				t.Writes = append(t.Writes, w)
			}
		}
	}
	var outside []string
	for _, f := range named {
		if isTestPath(f) || partWrites(f) || slices.Contains(t.Writes, f) {
			continue
		}
		t.Writes = append(t.Writes, f)
		outside = append(outside, f)
	}
	if len(outside) > 0 {
		fmt.Fprintf(&b, "\nYou may also change these files the output names, which are outside this part: %s. Change only what the failure needs. Earlier parts' tests are read-only: make them pass, don't edit them.\n", strings.Join(outside, ", "))
	}
	return t, b.String()
}

// writerOf is the task whose writes cover f, or "".
func writerOf(tasks []Task, f string) string {
	for _, ot := range tasks {
		if slices.ContainsFunc(ot.Writes, func(w string) bool { return w == f || isGlob(w) && policy.MatchGlob(w, f) }) {
			return ot.ID
		}
	}
	return ""
}

// treeFiles lists the paths of a tree.
func treeFiles(ctx context.Context, root, tree string) []string {
	if tree == "" {
		return nil
	}
	out, err := gitCmd(ctx, root, "ls-tree", "-r", "--name-only", "-z", tree)
	if err != nil {
		return nil
	}
	return strings.FieldsFunc(out, func(r rune) bool { return r == 0 })
}

// namedFiles are the repository files an output names, resolved against files (the
// tree's paths): repository-relative paths, absolute paths under root, and stack-trace
// forms such as package:app/x.dart (a unique path suffix).
func namedFiles(tail, root string, files []string) []string {
	var out []string
	for _, f := range reFilePath.FindAllString(tail, -1) {
		f = strings.TrimPrefix(strings.TrimPrefix(f, root+"/"), "./")
		if slices.Contains(files, f) {
			out = append(out, f)
			continue
		}
		f = strings.TrimLeft(f, "/")
		if !strings.Contains(f, "/") {
			continue // a bare file name is too ambiguous
		}
		var hit []string
		for _, c := range files {
			if strings.HasSuffix(c, "/"+f) {
				hit = append(hit, c)
			}
		}
		if len(hit) == 0 { // package:app/x.dart names lib/x.dart; the first segment is the package
			if _, rest, ok := strings.Cut(f, "/"); ok && strings.Contains(rest, "/") {
				for _, c := range files {
					if strings.HasSuffix(c, "/"+rest) || c == rest {
						hit = append(hit, c)
					}
				}
			}
		}
		if len(hit) == 1 {
			out = append(out, hit[0])
		}
	}
	return out
}

// tailLines is the last n lines of s.
func tailLines(s string, n int) string {
	ls := strings.Split(strings.TrimSpace(s), "\n")
	return strings.Join(ls[max(0, len(ls)-n):], "\n")
}

// outputTail is the last n lines of a run's stored output.
func (h *handle) outputTail(r evidence.Record, n int) string {
	data, err := os.ReadFile(filepath.Join(h.e.projectDir(h.pid), "blobs", r.OutputBlob))
	if err != nil {
		return ""
	}
	ls := strings.Split(strings.TrimSpace(string(data)), "\n")
	return strings.Join(ls[max(0, len(ls)-n):], "\n")
}

func latestFinishFix(c *Crew) *TaskAttempt {
	if c == nil {
		return nil
	}
	for i := len(c.Attempts) - 1; i >= 0; i-- {
		if a := c.Attempts[i]; a.Reason == "finish_fix" && c.Current(a.Task) == a {
			return a
		}
	}
	return nil
}

func (n *conductor) fixApplied(a *TaskAttempt) bool {
	for _, ef := range n.h.st.Effects {
		if ef.Op == "apply" && ef.Done && ef.Error == "" && ef.Args["fix"] == a.Packet {
			return true
		}
	}
	return false
}

// applyFix applies a finish-fix attempt's diff to the checkout.
func (n *conductor) applyFix(ctx context.Context, a *TaskAttempt) error {
	h := n.h
	r := h.repo()
	patch, err := r.Diff(ctx, a.From, a.Report.Commit)
	if err != nil {
		return err
	}
	if err := r.ApplyCheck(ctx, patch); err != nil {
		return fmt.Errorf("the fix for %s doesn't apply to your checkout (%s). Tell the owner; the branch %s holds it", n.part.ID, clip(err.Error(), 200), a.Branch)
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		return err
	}
	pf := filepath.Join(h.log.Dir, "finish-fix-"+a.Packet+".patch")
	if err := fsx.WriteFileAtomic(pf, patch, 0o600); err != nil {
		return err
	}
	if _, err := h.effect("apply", map[string]string{"patch": pf, "before_snapshot": snap.ID, "commit": a.Report.Commit, "fix": a.Packet}, func() (map[string]string, error) {
		return nil, r.Apply(ctx, patch)
	}); err != nil {
		return fmt.Errorf("applying the fix: %w", err)
	}
	h.removeCrewWorktrees(ctx)
	return nil
}

// review asks for the independent review (R10): the reviewer's invocation, a wait while
// it is out, or the owner when the verdict needs them.
func (n *conductor) review(ctx context.Context, step string, res *FinishResult) (*NextResult, error) {
	h := n.h
	rv := reviewAt(h.st, "code", res.Snapshot, n.e.Now())
	switch rv.Status {
	case "pending":
		if h.st.Issued[rv.Request.Packet] {
			return n.wait(step, "The Reviewer has packet "+rv.Request.Packet+".")
		}
		return n.reviewer(step, rv.Request.Packet)
	case "none", "stale", "timed_out":
		item, disc := h.st.Item, n.disclosures()
		txt, err := n.unlocked(func() (string, error) {
			return n.e.RequestReview(ctx, ReviewRequestInput{Item: item, Disclosures: disc})
		})
		if err != nil {
			return nil, err
		}
		if pk := rePacketRef.FindString(txt); pk != "" {
			return n.reviewer(step, pk)
		}
		return n.ask(step, txt)
	}
	return n.ask(step, fmt.Sprintf("%s needs the owner: %s.\n%s", n.part.ID, rv.describe(), strings.Join(res.Missing, "\n")))
}

func (n *conductor) reviewer(step, packet string) (*NextResult, error) {
	return n.emit(step, NextResult{Action: "invoke", Invoke: []Invocation{{Agent: "ship-reviewer", Message: "Review SHIP packet " + packet + "."}}, packets: []string{packet},
		Next: "Invoke ship-reviewer with exactly that message and nothing else, wait for its reply without editing files, then call ship_next again. If it replies NO PACKET, invoke it once more."})
}

// unlocked runs fn (a call that takes the item's lock itself) with the lock released.
func (n *conductor) unlocked(fn func() (string, error)) (string, error) {
	item := n.h.st.Item
	n.release()
	out, err := fn()
	var err2 error
	if n.release, err2 = n.e.begin(item, "ship_next"); err2 != nil {
		n.release = func() {}
		return "", err2
	}
	if n.h, err2 = n.e.open(item, true, false); err2 != nil {
		return "", err2
	}
	return out, err
}

// complete closes a verified part: its summary, then its commit on the ship branch.
func (n *conductor) complete(ctx context.Context) (*NextResult, error) {
	h := n.h
	if h.st.PartSummary == "" {
		if _, err := h.recordPartSummary(ctx); err != nil {
			return nil, err
		}
	}
	if h.charter.SpecCommit() == "branch" && h.st.BranchCommit == nil {
		if _, err := h.commitToBranch(ctx, h.shipBranch(ctx), ""); err != nil {
			return n.ask(n.part.ID+" commit", "The commit of "+n.part.ID+" to its ship branch failed: "+err.Error()+". Tell the owner; say continue once it is fixed.")
		}
	}
	if h.st.BranchCommit != nil {
		h.tidyCrew(ctx)
	}
	n.e.tickPlanFile(n.pid, n.rel)
	n.said = append(n.said, h.partSay(ctx))
	n.closed = true
	if n.charter.Spec.PauseBetweenParts && n.more {
		return n.ask(n.part.ID, strings.Join(n.said, "\n")+"\nspec.pause_between_parts is on: ask the owner whether to continue with the next part.", "tell the owner the part is done and wait for them to say continue")
	}
	return nil, nil
}

// finalReport audits the whole spec and returns the done result (R11).
func (n *conductor) finalReport(ctx context.Context, v *specView) (NextResult, error) {
	last := v.parts[n.plan.Parts[len(n.plan.Parts)-1].ID]
	var err error
	n.part = n.plan.Parts[len(n.plan.Parts)-1]
	if n.release, err = n.e.begin(last.Item, "ship_next"); err != nil {
		return NextResult{}, err
	}
	defer func() { n.release() }()
	if n.h, err = n.e.open(last.Item, true, false); err != nil {
		return NextResult{}, err
	}
	fin := &FinishResult{}
	if last.LastFinish != nil {
		fin = last.LastFinish
	}
	rep := strings.TrimRight(specAudit(v, n.plan, fin), "\n")
	if n.charter.SpecCommit() == "branch" && last.BranchCommit != nil {
		if i := strings.LastIndex(rep, "\nCommit: "); i >= 0 {
			rep = rep[:i]
		}
		bc := last.BranchCommit
		rep += fmt.Sprintf("\nCommitted on branch %s (tip %s). To take it into your branch, the owner runs `ship commit --spec %s` (`--dry-run` shows what it would do): it moves the branch to %s when the files match, with no new commits.", bc.Branch, shortID(bc.Commit), n.rel, bc.Branch)
	}
	if a := assumptionLines(n.plan); len(a) > 0 {
		rep += "\nAssumptions SHIP made:\n- " + strings.Join(a, "\n- ")
	}
	if m := manualLines(n.plan); len(m) > 0 {
		rep += "\nNeeds your eyes (no check can judge these):\n- " + strings.Join(m, "\n- ")
	}
	r, err := n.emit("audit", NextResult{Action: "done", Report: rep, Next: "Tell the owner this report: the verdict, the proof per acceptance line, the assumptions, and the branch to merge. Then record at most 3 lessons for the next spec: ship_record(kind=lesson, item=" + v.planned.Item + ", text=\"cue: <words a later spec will share>\\nlesson: <what to do or avoid>\")."})
	return *r, err
}

// ---------- results ----------

func (n *conductor) emit(step string, r NextResult) (*NextResult, error) {
	r.Run, r.Step = n.run, step
	r.Say = strings.Join(n.said, "\n")
	err := n.h.append("conduct_step", "", ConductStep{Step: n.h.nextStep(), Action: r.Action, Packets: r.packets, Task: r.task})
	return &r, err
}

// ask returns an owner question; an optional third argument replaces the next line.
func (n *conductor) ask(step, text string, next ...string) (*NextResult, error) {
	nx := "Tell the owner this, wait for their answer, then call ship_next again."
	if len(next) > 0 {
		nx = next[0]
	}
	return n.emit(step, NextResult{Action: "ask", Ask: text, Next: nx})
}

func (n *conductor) wait(step, text string) (*NextResult, error) {
	return n.emit(step, NextResult{Action: "wait", Next: text + "\nWait for the replies without polling or editing files, then call ship_next again. " + noToolsNext})
}

// tidyCrew removes a committed part's crew worktrees and branches (0.3.7). One hidden ref,
// refs/ship/keep/<item>, stays on the integration commit so the Builders' commits named
// in packets and events remain reachable. Failures are ignored: `ship clean` still works.
func (h *handle) tidyCrew(ctx context.Context) {
	r := h.repo()
	h.removeCrewWorktrees(ctx)
	if c, _ := r.RefCommit(ctx, "refs/heads/"+integrationBranch(h.st.Item)); c != "" {
		if err := r.SetRef(ctx, "refs/ship/keep/"+h.st.Item, c); err != nil {
			return
		}
	}
	bs, err := r.Branches(ctx, "ship/"+h.st.Item+"/")
	if err != nil {
		return
	}
	for _, b := range bs {
		_ = r.DeleteBranch(ctx, b)
	}
}
