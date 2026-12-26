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
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/spec"
	"github.com/iD024/ship/internal/trace"
)

// The Conductor. Next runs every code step of a spec build (setup,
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
	// Fix is the owner's words ("fix it") after an ask that the fix steps ran
	// out: it grants one more Builder fix. Hint is the Lead's diagnosis for that Builder.
	Fix  string `json:"fix,omitempty"`
	Hint string `json:"hint,omitempty"`
	// Solo is the owner's words switching the rest of the run to the Lead building each
	// part itself. Once per run; only the owner decides it.
	Solo string `json:"solo,omitempty"`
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
	newConv bool // the owner is asked to open a new conversation
}

type Invocation struct {
	Agent   string `json:"agent"`
	Message string `json:"message"`
}

type conductor struct {
	e         *Engine
	in        NextInput
	root      string
	run       string
	charter   policy.Charter
	until     time.Time
	realUntil time.Time // the same budget on the wall clock, so a frozen test clock can't hold a call open
	h         *handle
	release   func()
	part      spec.Part
	plan      spec.Plan
	solo      bool     // the owner switched this run to solo
	lead      bool     // the Lead builds the tasks (no Builder role, or spec.runner "lead")
	closed    bool     // the part is finished, summarized and committed
	said      []string // finished-part lines for the Lead to show
	more      bool     // parts remain after this one
	pid, rel  string   // the project and the spec file, for the plan file's ticks
}

// Next advances the spec build as far as code steps allow.
func (e *Engine) Next(ctx context.Context, in NextInput) (res NextResult, err error) {
	root, pid, _, err := e.ensureProject(ctx, in.Project, false)
	if err != nil {
		return NextResult{}, err
	}
	defer func() {
		if err == nil && res.Action == "ask" { // what a debug bundle shows as asked
			e.Trace(pid, root, trace.Line{Kind: trace.KindConduct, Event: "ask", SpecRun: res.Run, Text: trace.Clip(res.Ask, maxSaid)})
		}
	}()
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
	budget := time.Duration(wait) * time.Second
	if wait == 0 {
		budget = cmp.Or(e.knobs.nextWait, 60*time.Second)
	}
	n := &conductor{e: e, pid: pid, rel: rel, in: in, root: root, charter: charter, until: e.Now().Add(budget), realUntil: time.Now().Add(budget)}
	if v := e.specViewOf(pid, rel); v.planned != nil {
		if _, err := e.syncPlanFile(ctx, pid, v); err != nil { // a corrected name or check counts now
			return NextResult{}, err
		}
	}
	checked := -1 // closed parts at the last history check
	for range 100 {
		v := e.specViewOf(pid, rel)
		if v.planned == nil {
			return NextResult{}, fmt.Errorf("%s has no finished plan yet", rel)
		}
		n.run, n.plan = v.planned.run(), v.planned.SpecPlan
		n.solo = ownerSolo(v.all, n.run) != ""
		if in.Run != "" && in.Run != n.run {
			return NextResult{}, fmt.Errorf("run %s is not the current run of %s (%s)", in.Run, rel, n.run)
		}
		var cur *State
		closed := 0
		for _, p := range n.plan.Parts {
			if pi := v.parts[p.ID]; pi != nil && pi.run() == n.run && !pi.restarted() {
				if partClosed(pi, charter) {
					closed++
				} else if cur == nil {
					cur, n.part = pi, p
				}
			}
		}
		// Nothing goes on top of, or is reported from, a branch git can't read.
		if checked < 0 || cur == nil && checked != closed {
			checked = closed
			rep, err := e.repairRun(ctx, v, charter)
			switch {
			case err != nil:
				return NextResult{}, err
			case rep.Ask != "":
				return NextResult{Run: n.run, Step: "repair", Action: "ask", Ask: rep.Ask, Say: strings.Join(n.said, "\n"),
					Next: "Tell the owner this, wait for their answer, then call ship_next again. Don't touch the .git folder yourself."}, nil
			case rep.Said != "":
				n.said = append(n.said, rep.Said)
				continue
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
				var stop *setupStop
				if errors.As(err, &stop) {
					return NextResult{Run: n.run, Step: "setup", Action: "ask", Ask: stop.Error(), Say: strings.Join(n.said, "\n"),
						Next: "Tell the owner this, wait for them, then call ship_next again."}, nil
				}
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
		// What the Lead said was about the part that just closed.
		n.in.Done, n.in.Disclosures, n.in.Fix, n.in.Hint = "", "", "", ""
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
		return n.ask(n.part.ID, policyMessage(h.st))
	}
	if _, err := h.recoverEffects(ctx); err != nil {
		return nil, err
	}
	if r, err := n.stopForNewConversation(); r != nil || err != nil {
		return r, err
	}
	if said, err := h.ensureBase(ctx); err != nil {
		return n.ask(n.part.ID, err.Error())
	} else if said != "" {
		n.said = append(n.said, said)
	}
	if _, err := h.reapCutOff(); err != nil {
		return nil, err
	}
	n.closed = false
	if txt, err := h.takeCrew(ctx); err != nil {
		return nil, err
	} else if txt != "" {
		n.said = append(n.said, txt)
	}
	if err := h.setBuilder(); err != nil {
		return nil, err
	}
	if w := strings.TrimSpace(n.in.Solo); w != "" && !n.solo {
		if err := n.goOwnerSolo(w); err != nil {
			return nil, err
		}
	}
	for !n.closed {
		if n.e.Now().After(n.until) {
			return n.emit(n.part.ID, NextResult{Action: "wait", Next: waitLine})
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
	n.lead = st.leadBuilds() // the log may have changed since the last step: `ship decide ITEM go-solo`
	switch {
	case finished(st):
		return n.complete(ctx)
	case st.Status == StCancelled || st.Status == StException:
		return n.ask(n.part.ID, fmt.Sprintf("%s is %s (%s), so the spec build stopped. Ask the owner whether to build it again (%s, then ship_next) or to change the plan (ship_start(spec=%s, replan=true)).",
			n.part.ID, st.Status, clip(st.Summary, 200), chatCall(st.Item, "restart"), st.Spec))
	case len(st.Tasks) == 0:
		return n.ask(n.part.ID, n.part.ID+" has no tasks in the plan: replan it with tasks and criteria.")
	}
	o := st.lastHandout()
	if !n.lead && o != nil && o.Back == nil { // its Builder is writing
		return n.builderStep(ctx)
	}
	built := o != nil
	if n.lead {
		built = strings.TrimSpace(n.in.Done) != ""
	}
	err := runPartSetup(ctx, h, n.part, built)
	var sf *SetupFailure
	switch {
	case built && errors.As(err, &sf) && n.lead:
		return n.notDone(strings.TrimSpace(n.in.Done), sf.beforeChecks())
	case built && errors.As(err, &sf):
		return n.handFix(ctx, n.part.ID+" build", sf.beforeChecks(), "", sf.beforeChecks(), nil)
	case err != nil:
		return nil, err
	case n.lead:
		return n.leadStep(ctx)
	}
	return n.builderStep(ctx)
}

// ---------- the Lead builds (no Builder role, or spec.runner "lead") ----------

func (n *conductor) leadStep(ctx context.Context) (*NextResult, error) {
	h := n.h
	order, err := inOrder(h.st.Tasks)
	if err != nil {
		return nil, err
	}
	if n.in.Done == n.part.ID { // the whole part: SHIP goes on from the task it handed out
		i := slices.IndexFunc(order, func(id string) bool { return h.st.Issued["do:"+id] && !h.st.Issued["done:"+id] })
		n.in.Done = ""
		if i >= 0 {
			n.in.Done = order[i]
		}
	}
	if d := strings.TrimSpace(n.in.Done); d != "" && !h.st.Issued["done:"+d] {
		t, ok := h.task(d)
		if !ok {
			return nil, fmt.Errorf("done=%q: %s has no such task", d, n.part.ID)
		}
		if failure, err := n.proveTask(ctx, t, true); err != nil {
			return nil, err
		} else if failure != "" {
			return n.notDone(t.ID, failure)
		}
	}
	for _, id := range order {
		if !h.st.Issued["done:"+id] && !h.st.Crew.inCheckout(id) {
			t, _ := h.task(id)
			return n.doTask(ctx, t)
		}
	}
	return n.finishStep(ctx)
}

// notDone gives a task back to the Lead with what failed.
func (n *conductor) notDone(task, failure string) (*NextResult, error) {
	return n.emit(n.part.ID+" build "+task, NextResult{Action: "do", task: task, packets: []string{"do:" + task},
		Do:   fmt.Sprintf("%s isn't done yet. Its task text is further up; if you can't see it, call ship_next without done.\n\n%s%s", task, dataLine, failure),
		Next: fmt.Sprintf("Fix it, then call ship_next(done=%q).", task) + strings.TrimSuffix(n.h.checkHint(), ".") + fmt.Sprintf("(done=%q).", task)})
}

func (h *handle) nextStep() int {
	if h.st.LastStep != nil {
		return h.st.LastStep.Step + 1
	}
	return 1
}

// doTask hands task t to the Lead. The engine records each criterion's RED first.
func (n *conductor) doTask(ctx context.Context, t Task) (*NextResult, error) {
	h := n.h
	// A check that isn't a test runs before the work. A test's failure is recorded once the
	// Lead has written it; a task that has been started has no "before" here.
	if !h.st.Issued["do:"+t.ID] && h.untouched(ctx, t) {
		ran := map[string]*RunOutput{}
		for _, cr := range h.st.Criteria {
			if slices.Contains(t.Criteria, cr.ID) && cr.Class == "check" && statusOf(h.st, cr, "", h.charter.EnvKeys).needsRed(h.st, cr) {
				if _, err := h.runCrit(ctx, cr, "red", ran); err != nil {
					return nil, err
				}
			}
		}
	}
	why := cmp.Or(h.whoBuilds().Why, whyNoBuilders)
	r := NextResult{Action: "do", task: t.ID, packets: []string{"do:" + t.ID},
		Do:   fmt.Sprintf("Build this task yourself with your own tools (%s). Paths are relative to the repository root.\n\n%s", why, h.leadTask(t, strings.TrimSpace(n.in.Done), cmp.Or(h.startedNote(t.ID), h.st.builderNote()))),
		Next: fmt.Sprintf("Build %s, then call ship_next(done=%q). The engine runs its checks on your checkout.", t.ID, t.ID)}
	return n.emit(n.part.ID+" build "+t.ID, r)
}

// runCrit runs criterion c's check in the checkout and returns the failure output
// ("" when it passed). A RED run's verdict is for the caller to ignore. ran holds the results
// of the caller's loop (see checkOnce).
func (h *handle) runCrit(ctx context.Context, c Criterion, purpose string, ran map[string]*RunOutput) (string, error) {
	dir, rel, err := within(h.st.Root, c.Cwd)
	if err != nil {
		return "", err
	}
	out, err := h.checkOnce(ctx, dir, rel, RunInput{Item: h.st.Item, Command: c.Check, Cwd: c.Cwd, Criterion: c.ID, Purpose: purpose}, nil, ran, nil)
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

// disclosures is what a finish or review request carries: the Builder's reports and the
// Lead's own account.
func (n *conductor) disclosures() string {
	h := n.h
	builder, lead := h.st.builderDisclosures(), strings.TrimSpace(n.in.Disclosures)
	if builder != "" && lead != "" {
		return builder + "\n" + lead
	}
	return cmp.Or(builder, lead, h.st.Disclosures)
}

func (n *conductor) finishStep(ctx context.Context) (*NextResult, error) {
	h := n.h
	step := n.part.ID + " finish"
	disc := n.disclosures()
	if disc == "" && n.charter.Strict() {
		return n.ask(step, "Integrity is strict: "+n.part.ID+" can't finish without your disclosures (special cases, skipped checks, stubs, tests changed after RED; \"none\" if none).", "Call ship_next(disclosures=\"…\") with your honest account; or tell the owner.")
	}
	res, _, err := n.e.finishLocked(ctx, h, FinishInput{Summary: n.part.ID + ": " + n.part.Title, Disclosures: disc})
	if err != nil {
		return nil, err
	}
	if len(res.Missing) == 0 && (res.Status == StVerified || res.Status == StChecked) {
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
	switch {
	case len(failing) == 0:
		return n.ask(step, fmt.Sprintf("%s is NOT DONE:\n%s", n.part.ID, missing))
	case n.lead:
		return n.emit(step, NextResult{Action: "do", Do: "The part's checks fail in your checkout:\n" + missing, Next: "Fix it with your own tools, then call ship_next." + h.renameHint(failing)})
	}
	text, also := n.finishFix(ctx, res, failing)
	return n.handFix(ctx, step, missing, h.renameHint(failing), text, also)
}

// fixesGone asks the owner when the fix rounds of a part are used up.
func (n *conductor) fixesGone(step, missing, hint string) (*NextResult, error) {
	return n.ask(step, fmt.Sprintf("%s is NOT DONE and the fix steps are used up:\n%s", n.part.ID, missing),
		"Tell the owner what fails, in a few lines. If they say fix it, call ship_next(fix=\"<their words>\", hint=\"<your diagnosis, optional>\"): a Builder makes the fix. Don't edit product files yourself."+hint)
}

var reFilePath = regexp.MustCompile(`[A-Za-z0-9_./-]+\.[A-Za-z0-9]+`)

// finishFix is the text of a fix for a failed part finish, regressions too. It carries
// every failing check with the last 60 lines of its output: this part's criteria and done
// checks, and earlier parts' checks this part broke. also are the files outside the part
// that the output names, which the fix may change too; earlier parts' tests stay read-only,
// so a fix can't make a check pass by editing it.
func (n *conductor) finishFix(ctx context.Context, res *FinishResult, failing []string) (text string, also []string) {
	h := n.h
	var b strings.Builder
	var tails []string
	add := func(line, intro, tail string) {
		fmt.Fprintf(&b, "\n%s\n", line)
		if intro != "" {
			fmt.Fprintf(&b, "%sast lines of its output:\n%s\n", intro, indent(tail))
		}
		tails = append(tails, cmp.Or(tail, line))
	}
	said := map[string]string{} // an output, and the check that gave it first
	for _, ck := range checks(h.st, h.charter) {
		i := slices.IndexFunc(failing, func(f string) bool { return strings.HasPrefix(f, ck.label+":") })
		if i < 0 {
			continue
		}
		line := failing[i]
		if isJourney(ck.criterion.Check) { // the line has all it found
			add(line, "", "")
			continue
		}
		tail := ""
		if rec := statusOf(h.st, ck.criterion, "", h.charter.EnvKeys).last; rec != nil {
			tail = h.outputTail(*rec, 60)
		}
		if tail != "" && strings.Contains(line, " is fail on ") { // its hint is in the output
			line = fmt.Sprintf("%s: `%s` fails.", ck.label, ck.criterion.Check)
		}
		key := reNumber.ReplaceAllString(tail, "0")
		if first := said[key]; tail != "" && first != "" {
			add(line+" Same output as "+first+".", "", "")
			continue
		}
		said[key] = ck.label
		add(line, "L", tail)
	}
	for _, r := range res.Regressions {
		if isJourney(r.Command) {
			add(r.Line, "", "")
			continue
		}
		add(r.Line, "This is earlier part "+r.Part+"'s check: it passed before this part's change. L", tailLines(r.Tail, 60))
	}
	files := treeFiles(ctx, h.st.Root, res.Tree)
	for _, tail := range tails {
		for _, f := range namedFiles(tail, h.st.Root, files) {
			if !isTestPath(f) && writerOf(h.st.Tasks, f) == "" && !slices.Contains(also, f) {
				also = append(also, f)
			}
		}
	}
	return b.String(), also
}

// writerOf is the task whose writes cover f, or "".
func writerOf(tasks []Task, f string) string {
	for _, t := range tasks {
		if t.mayWrite(f) {
			return t.ID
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

// review asks for the independent review (R10): the reviewer's invocation, a wait while
// it is out, or the owner when the verdict needs them.
func (n *conductor) review(ctx context.Context, step string, res *FinishResult) (*NextResult, error) {
	h := n.h
	if res.Status == StReadyForReview {
		if show, reply, err := h.askReview(ctx); err != nil {
			return nil, err
		} else if show != "" && chatAcceptProblem(h.st, res.Snapshot) == "" {
			return n.ask(step, n.part.ID+" "+clip(n.part.Title, 80)+" is built and waits for the owner (its risk is "+h.st.Risk+"). What they accept:\n"+show,
				"Show the owner this, with its question, and end your turn. "+reply+" Then call ship_next.")
		}
	}
	rv := reviewAt(h.st, "code", res.Snapshot, n.e.Now())
	switch rv.Status {
	case "pending":
		out, err := n.reviewerOut(ctx, rv.Request.Packet)
		if err != nil {
			return nil, err
		}
		if out {
			return n.wait(step)
		}
		if len(n.h.st.Handed[rv.Request.Packet]) > maxReviewerRetries {
			return n.ask(step, n.noReviewer())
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
		Next: "Invoke ship-reviewer with exactly that message and nothing else, wait for its reply without editing files, then call ship_next again, also when it replies NO PACKET or the App says it is not found: ship_next tries once more, then says what to ask the owner. Never review the change yourself."})
}

// maxReviewerRetries is how many times ship_next starts the Reviewer again before asking.
const maxReviewerRetries = 1

// reviewerOut reports whether the Reviewer has the packet, or was started so recently that
// it may still fetch it: its first call is ship_packet, within seconds.
func (n *conductor) reviewerOut(ctx context.Context, packet string) (bool, error) {
	for {
		s := n.h.st
		at := s.Handed[packet]
		if len(at) == 0 {
			return false, nil
		}
		if r := s.requestByPacket(packet); r != nil && r.Fetched > 0 {
			return true, nil
		}
		left := n.e.reinvokeAfter() - n.e.Now().Sub(at[len(at)-1])
		if left <= 0 {
			return false, nil
		}
		if n.e.Now().Add(left).After(n.until) {
			return true, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(min(left, n.e.nextPollEvery())):
		}
		if err := n.h.reload(); err != nil {
			return false, err
		}
	}
}

// noReviewer is what the owner can do when the Reviewer does not start here.
func (n *conductor) noReviewer() string {
	st := n.h.st
	why := "The Reviewer didn't start: the App can't find ship-reviewer, or it starts without its SHIP tools."
	if n.agentsInstalledHere() {
		why = "The Reviewer SHIP installed after your yes can't start in this conversation yet."
	}
	return fmt.Sprintf("%s %s is built and needs its review. Open a new conversation in this folder (or reload the App's window) and send /ship continue; everything so far is kept. If it still doesn't start there, `ship doctor` shows what is missing, or you can go on without an independent review: %s.",
		why, n.part.ID, offer(st, n.h.charter, "", "waive", "review"))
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
	if h.closePart(ctx); h.closeErr != nil {
		return n.ask(n.part.ID+" commit", "The commit of "+n.part.ID+" to its ship branch failed: "+h.closeErr.Error()+". Tell the owner; say continue once it is fixed.")
	}
	n.said = append(n.said, h.partSay(ctx))
	n.said = append(n.said, advisoryNotes(h.st.LastFinish)...) // 0.3.9
	n.said = append(n.said, weakLines(h.st, h.charter.EnvKeys)...)
	n.closed = true
	if n.charter.Spec.PauseBetweenParts && n.more {
		return n.ask(n.part.ID, strings.Join(n.said, "\n")+"\nspec.pause_between_parts is on: ask the owner whether to continue with the next part.", "tell the owner the part is done and wait for them to say continue")
	}
	return nil, nil
}

// finalReport audits the whole spec and returns the done result (R11).
func (n *conductor) finalReport(ctx context.Context, v *specView) (NextResult, error) {
	last := v.finishedLast(n.plan)
	var err error
	n.part = *n.plan.Part(last.SpecPart)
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
	problems := n.h.specProblems(ctx, v, n.plan)
	rep := strings.TrimRight(specAudit(v, n.plan, n.charter, last.SpecPart, fin, problems), "\n")
	if len(problems) > 0 {
		r, err := n.ask("audit", rep, "Tell the owner what is missing, in a few lines. Don't call the spec verified. When it is sorted out, call ship_next again.")
		return *r, err
	}
	land, looks := "", ""
	if len(manualLines(n.plan)) > 0 && v.looksGood(n.run) == "" {
		looks = chatCall(last.Item, "looks-good")
		land = " End with the question whether it looks right. If they say so: " + looks + "."
	}
	if parts := v.committedParts(n.run); n.charter.SpecCommit() == "branch" && len(parts) > 0 {
		if i := strings.LastIndex(rep, "\nCommit: "); i >= 0 {
			rep = rep[:i]
		}
		bc := parts[len(parts)-1].BranchCommit
		line, moves := n.h.landLine(ctx, bc)
		rep += "\n" + line
		switch {
		case moves && looks != "": // one question, so that "looks good" answers it
			land = " End with one question: \"Does it look right? Then I move it to your branch, with no new commits.\" Name the branch. If they say it does: " + chatCall(last.Item, "commit") + ", then the same with ref=\"looks-good\"."
		case moves:
			land = " End with the question whether to move it there now. If they say yes: " + chatCall(last.Item, "commit") + "."
		}
	}
	if l := openLine(n.root, n.plan.App); l != "" {
		rep += "\nTo look at it: " + l
	}
	if l := n.h.writePages(ctx, v, n.plan); l != "" {
		rep += "\n" + l
	}
	if a := assumptionLines(n.plan); len(a) > 0 {
		rep += "\nAssumptions SHIP made:\n- " + strings.Join(a, "\n- ")
	}
	if a := v.answerLines(n.plan); len(a) > 0 {
		rep += "\nDecided before the build:\n- " + strings.Join(a, "\n- ")
	}
	if picked, _ := extrasOf(n.plan); len(picked) > 0 {
		rep += "\nExtras the owner picked:\n" + strings.TrimSpace(extraLines("", picked))
	}
	r, err := n.emit("audit", NextResult{Action: "done", Report: rep, Next: "If this run taught something the next spec needs, record it first, 3 at most: ship_record(kind=lesson, item=" + v.planned.Item + ", text=\"cue: <words a later spec will share>\\nlesson: <what to do or avoid>\"). Then tell the owner this report in plain words, in at most 15 lines and without ids: the verdict, how many of the spec's lines are proven (the extras apart) and each one that isn't, checks that changed since their yes, how to look at it, what needs their eyes, the assumptions and decisions, and the branch." + land})
	return *r, err
}

// ---------- results ----------

func (n *conductor) emit(step string, r NextResult) (*NextResult, error) {
	r.Run, r.Step = n.run, step
	r.Say = strings.Join(n.said, "\n")
	err := n.h.append("conduct_step", "", ConductStep{Step: n.h.nextStep(), Action: r.Action, Packets: r.packets, Task: r.task, NewConv: r.newConv})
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

func (n *conductor) wait(step string) (*NextResult, error) {
	return n.emit(step, NextResult{Action: "wait", Next: waitLine})
}

// waitLine is the whole wait step: ship_next itself waits up to its budget, so the
// Lead needs no polling and no commentary between calls.
const waitLine = "Call ship_next again; say nothing until it returns something to act on."

// nextPollEvery is how often a waiting ship_next looks at the item log for a Builder's report.
var nextPollEvery = time.Second
