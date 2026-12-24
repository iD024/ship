package engine

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iD024/ship/internal/diagnose"
	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/record"
	"github.com/iD024/ship/internal/trace"
)

// What `ship diagnose` reads beside the timeline's lines. It only reads: the
// item event logs, the bytes of SHIP's own logs and, when asked (DebugScope.Git), git.

// debugFacts fills in the owner's decisions, who was given each task, the parts' commits,
// the damage a crash left in the logs and what git can't read.
func (e *Engine) debugFacts(pid string, sel []*debugItem, sc DebugScope, in *diagnose.Input) {
	for _, d := range sel {
		in.Decisions = append(in.Decisions, decisionsOf(d, in.Lines)...)
	}
	slices.SortStableFunc(in.Decisions, func(a, b diagnose.Decision) int { return a.TS.Compare(b.TS) })
	for _, d := range sel {
		in.Reports = append(in.Reports, reportsOf(d, in.Lines)...)
	}
	slices.SortStableFunc(in.Reports, func(a, b diagnose.Report) int { return a.TS.Compare(b.TS) })
	for i := range in.Items {
		for _, d := range sel {
			if d.st.Item == in.Items[i].ID && d.st.SpecRole == "part" {
				partFacts(d, &in.Items[i])
			}
		}
	}
	logs := [][2]string{}
	for _, dir := range []string{e.projectDir(pid), e.Home} {
		for _, p := range trace.Files(dir) {
			logs = append(logs, [2]string{p, filepath.Base(p)})
		}
	}
	for _, p := range []string{e.meterPath(pid), e.callsPath(pid)} {
		logs = append(logs, [2]string{p, filepath.Base(p)})
	}
	for _, d := range sel {
		for _, n := range []string{"events.jsonl", callsFile} {
			logs = append(logs, [2]string{filepath.Join(d.dir, n), d.st.Item + "/" + n})
		}
	}
	for _, l := range logs {
		for _, g := range logDamage(l[0], l[1]) {
			if (g.After.IsZero() || !g.After.Before(in.From)) && !g.Before.After(in.To) {
				in.Damage = append(in.Damage, g)
			}
		}
	}
	if sc.Git && in.Root != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		in.Unreadable = unreadableOf(ctx, in.Root, sel, in.Now)
	}
}

// reportsOf lists an item's reports that didn't go through: SHIP's own records of them, and
// for those without one (a Reviewer's, or a run before SHIP recorded them) the traced calls.
func reportsOf(d *debugItem, lines []diagnose.Line) []diagnose.Report {
	var out []diagnose.Report
	passed := map[string]time.Time{}
	for _, ev := range d.evs {
		var p struct{ Packet, Text, Error string }
		if ev.Kind != "task_reported" && ev.Kind != "task_rejected" && ev.Kind != "task_report_failed" || json.Unmarshal(ev.Payload, &p) != nil {
			continue
		}
		if ev.Kind == "task_reported" {
			passed[p.Packet] = ev.TS
			continue
		}
		out = append(out, diagnose.Report{TS: ev.TS, Packet: p.Packet, Role: "builder", Err: cmp.Or(p.Error, p.Text), Refused: ev.Kind == "task_rejected",
			Ref: fmt.Sprintf("%s/events.jsonl#%d", d.st.Item, ev.Seq)})
	}
	own := len(out)
	for _, l := range lines {
		if l.Item != d.st.Item || l.Kind != trace.KindCall || l.Tool != "ship_report" || l.Synth != "" || l.Packet == "" {
			continue
		}
		if !l.Error {
			passed[l.Packet] = l.TS
			continue
		}
		if !slices.ContainsFunc(out[:own], func(r diagnose.Report) bool {
			return r.Packet == l.Packet && l.TS.Sub(r.TS).Abs() < 5*time.Second
		}) {
			out = append(out, diagnose.Report{TS: l.TS, Packet: l.Packet, Role: l.Role, Err: cmp.Or(l.ErrorText, l.AnswerFirst), Ref: l.Ref})
		}
	}
	for i := range out {
		r := &out[i]
		r.Item, r.Part = d.st.Item, d.st.SpecPart
		if d.st.Crew != nil {
			if a := d.st.Crew.attempt(r.Packet); a != nil {
				r.Task = a.Task
			}
		}
		if at := passed[r.Packet]; at.After(r.TS) {
			r.Later = at
		}
	}
	return out
}

// decisionsOf lists what the owner decided for an item, in the terminal or in chat, and the
// commands that took the item over and recorded nothing. lines may hold why (a refused
// `ship decide` is traced since 0.3.10).
func decisionsOf(d *debugItem, lines []diagnose.Line) []diagnose.Decision {
	var out []diagnose.Decision
	add := func(ev record.Event, chat bool, what, why string) {
		out = append(out, diagnose.Decision{TS: ev.TS, Item: d.st.Item, Part: d.st.SpecPart, What: strings.TrimSpace(what), Why: strings.TrimPrefix(why, "user: "), Chat: chat,
			Ref: fmt.Sprintf("%s/events.jsonl#%d", d.st.Item, ev.Seq)})
	}
	recent := func(ev record.Event, what string) bool { // the same decision's second event
		return len(out) > 0 && out[len(out)-1].What == what && ev.TS.Sub(out[len(out)-1].TS) < 5*time.Second
	}
	for i, ev := range d.evs {
		var p struct {
			Ref, Text, Source, Reason, Status, Summary, Risk, Task, Who string
			Words, Proof                                                string
		}
		_ = json.Unmarshal(ev.Payload, &p)
		if ev.Kind == "decision" && p.Source == "user_chat" {
			if dec, ok := parseDecision(p.Ref); ok {
				add(ev, true, dec.ref(), p.Text)
			}
			continue
		}
		if ev.Kind == "review_accepted" && p.Source == "user_chat" {
			add(ev, true, "review-accept", p.Text)
			out[len(out)-1].Proof = p.Proof
			continue
		}
		if ev.Kind == "crew_solo" && ev.Actor != "user" {
			// 0.3.9 recorded the owner's "go solo" in chat only as the reason.
			if words, ok := strings.CutPrefix(p.Reason, "the owner said: "); ok && !recent(ev, "go-solo") {
				add(ev, true, "go-solo", words)
			}
			continue
		}
		if ev.Actor != "user" {
			continue
		}
		switch ev.Kind {
		case "lease_acquired":
			// The next event says what the command did; another lease means nothing.
			if i+1 < len(d.evs) && d.evs[i+1].Actor == "user" && d.evs[i+1].Kind != "lease_acquired" {
				continue
			}
			add(ev, false, "", "")
			n := &out[len(out)-1]
			n.NoEffect = true
			for _, l := range lines {
				if gap := l.TS.Sub(ev.TS); l.Item == d.st.Item && l.Kind == trace.KindGate && l.Event == "decide" && gap > -5*time.Second && gap < 60*time.Second {
					n.What, n.Why, _ = strings.Cut(l.Text, ": ")
					break
				}
			}
		case "waiver":
			if p.Ref == "close" {
				add(ev, false, "close-with-exception", p.Text)
			} else {
				add(ev, false, "waive "+p.Ref, p.Text)
			}
		case "risk_lowered":
			add(ev, false, "lower-risk "+p.Risk, p.Reason)
		case "charter_approved":
			add(ev, false, "approve-charter", p.Reason)
		case "review_accepted":
			add(ev, false, "review-accept", p.Text)
		case "finding_dismissed":
			add(ev, false, "dismiss-finding "+p.Ref, p.Text)
		case "decision":
			add(ev, false, p.Ref, p.Text)
		case "unblocked":
			if p.Ref != "max_runs" { // extend-budget has its own decision event
				add(ev, false, "unblock", p.Text)
			}
		case "crew_grant":
			add(ev, false, "retry-task "+p.Task, p.Reason)
		case "crew_solo", "part_builder":
			if !recent(ev, "go-solo") && (ev.Kind == "crew_solo" || p.Who == byLead) {
				add(ev, false, "go-solo", "")
			}
			if ev.Kind == "crew_solo" {
				out[len(out)-1].Why = strings.TrimPrefix(p.Reason, "the owner stopped the crew: ")
			}
		case "integration_applied":
			add(ev, false, "apply-integration", "")
		case "status":
			if p.Status == StCancelled {
				add(ev, false, "cancel", strings.TrimPrefix(p.Summary, "cancelled by user: "))
			}
		}
	}
	return out
}

// partFacts fills in a part's commit and who was given its tasks.
func partFacts(d *debugItem, it *diagnose.Item) {
	st := d.st
	it.Finished = finished(st)
	it.Commits = st.Approved == nil || st.Approved.SpecCommit() == "branch"
	if bc := st.BranchCommit; bc != nil {
		it.Commit, it.NoChange = bc.Commit, bc.None
	}
	task := map[string]string{} // packet -> task; a packet that only fixes a finished part's checks is nobody's task
	for _, ev := range d.evs {
		ref := fmt.Sprintf("%s/events.jsonl#%d", st.Item, ev.Seq)
		switch ev.Kind {
		case "branch_commit":
			it.Committed = ev.TS
		case "task_packet":
			var a TaskAttempt
			if json.Unmarshal(ev.Payload, &a) == nil && a.Reason != "fix" {
				task[a.Packet] = a.Task
			}
		case "conduct_step":
			var s ConductStep
			if json.Unmarshal(ev.Payload, &s) != nil {
				continue
			}
			for _, p := range s.Packets {
				b := diagnose.Build{TS: ev.TS, Task: task[p], By: "builders", Packet: p, Ref: ref}
				if t, ok := strings.CutPrefix(p, "do:"); ok {
					b = diagnose.Build{TS: ev.TS, Task: t, By: "lead", Ref: ref}
				} else if t, ok := strings.CutPrefix(p, "done:"); ok {
					b = diagnose.Build{TS: ev.TS, Task: t, By: "lead", Done: true, Ref: ref}
				}
				if b.Task != "" && (b.By == "lead" || s.Action == "invoke") {
					it.Builds = append(it.Builds, b)
				}
			}
		}
	}
}

// logDamage finds the stretches of NUL bytes in a log and the times of the lines around them.
func logDamage(path, name string) []diagnose.Damage {
	data, err := os.ReadFile(path)
	if err != nil || bytes.IndexByte(data, 0) < 0 {
		return nil
	}
	stamp := func(lines [][]byte, last bool) (t time.Time) {
		for i := range lines {
			l := lines[i]
			if last {
				l = lines[len(lines)-1-i]
			}
			var m struct{ TS time.Time }
			if json.Unmarshal(bytes.TrimSpace(l), &m) == nil && !m.TS.IsZero() {
				return m.TS
			}
		}
		return t
	}
	var out []diagnose.Damage
	for at := 0; ; {
		i := bytes.IndexByte(data[at:], 0)
		if i < 0 {
			return out
		}
		from := at + i
		to := from
		for to < len(data) && data[to] == 0 {
			to++
		}
		g := diagnose.Damage{File: name, Bytes: to - from, Before: stamp(bytes.Split(data[max(0, from-1<<20):from], []byte("\n")), true), After: stamp(bytes.SplitN(data[to:min(len(data), to+1<<20)], []byte("\n"), 200), false)}
		if !g.Before.IsZero() || !g.After.IsZero() {
			out = append(out, g)
		}
		at = to
	}
}

// unreadableOf asks git for the run's branches, the parts' recorded commits and the files
// the items started from. Trees that nothing refers to go away by themselves after two
// weeks (git gc), so older items' starting files are not looked at.
func unreadableOf(ctx context.Context, root string, sel []*debugItem, now time.Time) []diagnose.Unreadable {
	var out []diagnose.Unreadable
	add := func(st *State, what string, err error) {
		text := err.Error()
		var u *unreadable
		if errors.As(err, &u) {
			for _, o := range u.Oids {
				if !strings.Contains(text, shortID(o)) {
					text += ", " + shortID(o)
				}
			}
		}
		out = append(out, diagnose.Unreadable{Item: st.Item, Part: st.SpecPart, What: what, Err: clip(text, 300)})
	}
	if _, err := gitCmd(ctx, root, "rev-parse", "--git-dir"); err != nil {
		return nil // not a repository (any more): nothing to say about its branches
	}
	base, last := map[string]string{}, map[string]*State{}
	for _, d := range sel { // oldest first
		if bc := d.st.BranchCommit; bc != nil && bc.Commit != "" && !bc.None {
			if last[bc.Branch] == nil {
				base[bc.Branch] = bc.Base
			}
			last[bc.Branch] = d.st
		}
	}
	for branch, st := range last {
		tip, err := refTip(ctx, root, "refs/heads/"+branch)
		if err == nil && tip != "" {
			err = checkHistory(ctx, root, tip, base[branch], branch)
		}
		if err != nil {
			add(st, "the branch "+branch, err)
		}
	}
	bare := begunWithoutGit(root, sel)
	for _, d := range sel {
		st := d.st
		if bc := st.BranchCommit; bc != nil && bc.Commit != "" && !bc.None {
			if bad, err := missingObjects(ctx, root, []string{bc.Commit}); err == nil && len(bad) > 0 {
				add(st, fmt.Sprintf("%s's commit", st.SpecPart), fmt.Errorf("commit %s, recorded on %s, is damaged or missing", shortID(bc.Commit), bc.Branch))
			}
		}
		if st.BaseTree != "" && !bare(st) && (!Terminal(st.Status) || now.Sub(st.Created) < 14*24*time.Hour) {
			if err := checkTree(ctx, root, st.BaseTree); err != nil {
				add(st, fmt.Sprintf("the files %s started from", cmpOr(st.SpecPart, st.Item)), fmt.Errorf("the files it started from: %w", err))
			}
		}
	}
	return out
}

// begunWithoutGit tells which intakes read their spec before the folder had git. Their
// snapshots were in a private place that SHIP removes with the git init, so the repository
// never had the files they started from.
func begunWithoutGit(root string, sel []*debugItem) func(*State) bool {
	var last time.Time // when the newest of them began
	if fsx.HasGit(root) {
		for _, d := range sel {
			if w := d.st.SpecSetup; w != nil && w.Git && d.st.Created.After(last) {
				last = d.st.Created
			}
		}
	}
	return func(st *State) bool { return st.SpecRole == "intake" && !st.Created.After(last) }
}
