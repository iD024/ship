package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/iD024/ship/internal/diagnose"
	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/host"
	"github.com/iD024/ship/internal/record"
	"github.com/iD024/ship/internal/secrets"
	"github.com/iD024/ship/internal/trace"
)

// The loader behind `ship timeline`, `ship watch`, `ship diagnose` and
// `ship debug bundle`. It only reads: the store, the trace and the checkout's
// .agents/hooks.json. Records older than the trace are rebuilt into trace-shaped lines
// (diagnose.Line.Synth), so the same commands work, degraded, on a 0.3.7 store.

// DebugScope says what to load. With no Item, Spec or Since it loads the newest item
// (its whole spec run when it belongs to one).
type DebugScope struct {
	Project string        // repository path (default: the current directory)
	Item    string        // one item
	Spec    string        // the newest run of this spec
	Since   time.Duration // every item active in the last Since
	Git     bool          // also ask git whether the run's branch and commits can be read
}

// item states loaded with their events.
type debugItem struct {
	st  *State
	evs []record.Event
	dir string
}

// DebugInput assembles the records in scope. It never writes.
func (e *Engine) DebugInput(sc DebugScope) (*diagnose.Input, error) {
	now := e.Now()
	pid, root := "", ""
	if sc.Item != "" {
		p, _, err := e.findItem(sc.Item)
		if err != nil {
			return nil, err
		}
		pid = p
		root, _ = e.projectRoot(pid)
	} else {
		r, err := filepath.Abs(sc.Project)
		if err != nil {
			return nil, err
		}
		if real, err := filepath.EvalSymlinks(r); err == nil {
			r = real
		}
		root = r
		if pid, err = projectIDAt(root); err != nil {
			return nil, err
		}
		if _, err := os.Stat(e.projectDir(pid)); err != nil {
			return nil, fmt.Errorf("no SHIP records for %s (project %s)", root, pid)
		}
	}
	all := e.loadDebugItems(pid)
	if len(all) == 0 {
		return nil, errors.New("no items recorded for this project yet")
	}
	in := &diagnose.Input{Now: now, Root: root, Project: pid, Packets: map[string]diagnose.Packet{}}
	sel := selectItems(all, sc, now, in)
	if len(sel) == 0 {
		return nil, errors.New("nothing in that scope: " + in.Scope)
	}
	// Window: from the first item's start to the last one's last event (now while open).
	in.From, in.To = sel[0].st.Created, sel[0].st.Updated
	for _, d := range sel {
		if d.st.Created.Before(in.From) {
			in.From = d.st.Created
		}
		up := d.st.Updated
		if !Terminal(d.st.Status) {
			up = now
		}
		if up.After(in.To) {
			in.To = up
		}
	}
	if sc.Since > 0 {
		in.From, in.To = now.Add(-sc.Since), now
	}
	in.From, in.To = in.From.Add(-time.Minute), in.To.Add(time.Minute)
	ids := map[string]bool{}
	for _, d := range sel {
		ids[d.st.Item] = true
		in.Items = append(in.Items, debugItemInfo(d.st))
	}
	sort.Slice(in.Items, func(i, j int) bool { return in.Items[i].Created.Before(in.Items[j].Created) })

	inWindow := func(t time.Time) bool { return !t.Before(in.From) && !t.After(in.To) }
	// Real trace lines: the project's (lines about these items, or about no item) and
	// the store root's (server lines).
	firstItemLine := map[string]time.Time{}
	var firstCall, firstHook, firstServer time.Time
	addReal := func(dir, label string) {
		for i, l := range trace.Read(dir) {
			if !inWindow(l.TS) || l.Item != "" && !ids[l.Item] {
				continue
			}
			if l.Project != "" && l.Project != pid && dir == e.Home && l.Kind != trace.KindServer {
				continue
			}
			in.Lines = append(in.Lines, diagnose.Line{Line: l, Ref: fmt.Sprintf("%s#%d", label, i+1)})
			if l.Item != "" && l.Kind != trace.KindCall && l.Kind != trace.KindHook {
				if t, ok := firstItemLine[l.Item]; !ok || l.TS.Before(t) {
					firstItemLine[l.Item] = l.TS
				}
			}
			first := func(p *time.Time) {
				if p.IsZero() || l.TS.Before(*p) {
					*p = l.TS
				}
			}
			switch {
			case l.Kind == trace.KindCall && l.Method == "tools/call":
				first(&firstCall)
			case l.Kind == trace.KindHook:
				first(&firstHook)
			case l.Kind == trace.KindServer || l.Method == "initialize" || l.Method == "tools/list":
				first(&firstServer)
			}
		}
	}
	addReal(e.projectDir(pid), "projects/"+pid+"/trace.jsonl")
	addReal(e.Home, "trace.jsonl")
	in.Degraded = len(firstItemLine) == 0 && firstCall.IsZero()

	real := append([]diagnose.Line(nil), in.Lines...)
	before := func(t, first time.Time) bool { return first.IsZero() || t.Before(first) }
	// Older records, up to where the trace takes over.
	for _, d := range sel {
		for _, l := range synthEvents(e, pid, d) {
			// An event appended while the trace was on already has its real line (written
			// a moment after the append): keep the rebuilt one only when none matches.
			if !hasRealTwin(real, l) {
				in.Lines = append(in.Lines, l)
			}
		}
		for _, l := range synthCalls(d) {
			if inWindow(l.TS) && before(l.TS, firstCall) {
				in.Lines = append(in.Lines, l)
			}
		}
	}
	for _, l := range synthServers(e) {
		if inWindow(l.TS) && before(l.TS, firstServer) {
			in.Lines = append(in.Lines, l)
		}
	}
	for _, l := range synthHookCalls(e, pid, ids) {
		if inWindow(l.TS) && before(l.TS, firstHook) {
			in.Lines = append(in.Lines, l)
		}
	}
	for _, l := range synthMeter(e, pid) {
		if inWindow(l.TS) {
			in.Lines = append(in.Lines, l)
		}
	}
	// The host's own log (Antigravity): read-only, optional, one note when absent.
	hl, notes := host.Lines(root, in.From, in.To)
	for _, l := range hl {
		in.Lines = append(in.Lines, diagnose.Line{Line: l, Synth: "host", Ref: l.File})
	}
	in.HostNotes = append(in.HostNotes, notes...)
	sort.SliceStable(in.Lines, func(i, j int) bool { return in.Lines[i].TS.Before(in.Lines[j].TS) })

	// Packets, failures, done checks.
	for _, d := range sel {
		e.collectPackets(pid, d, in.Packets)
		in.Failures = append(in.Failures, e.failures(pid, d, 60)...)
		if d.st.SpecRole == "intake" {
			for _, c := range d.st.SpecPlan.DoneChecks {
				in.PlanDoneChecks = appendNew(in.PlanDoneChecks, c.Command)
			}
		}
		if d.st.Approved != nil {
			for _, c := range d.st.Approved.DoneChecks {
				in.CharterDoneChecks = appendNew(in.CharterDoneChecks, c.Command)
			}
		}
		for _, c := range d.st.RunChecks {
			in.RunDoneChecks = appendNew(in.RunDoneChecks, c.Command)
		}
	}
	if len(in.PlanDoneChecks) == 0 { // a part's run whose intake is outside the selection
		for _, d := range all {
			if d.st.SpecRole == "intake" && d.st.Spec != "" && d.st.run() != "" && hasRun(sel, d.st.run()) {
				for _, c := range d.st.SpecPlan.DoneChecks {
					in.PlanDoneChecks = appendNew(in.PlanDoneChecks, c.Command)
				}
			}
		}
	}
	for _, d := range all {
		if now.Sub(d.st.Updated) < 14*24*time.Hour {
			in.History = append(in.History, e.failures(pid, d, 20)...)
		}
	}
	if b, err := os.ReadFile(filepath.Join(root, ".agents", "hooks.json")); err == nil && strings.Contains(string(b), "ship_guard") {
		in.GuardInstalled = true
	}
	e.debugFacts(pid, sel, sc, in)
	in.GroupAlive = func(pgid int) bool { return pgid > 0 && len(fsx.GroupMembers(pgid)) > 0 }
	in.Alive = func(pid int) bool { return pid > 0 && fsx.Alive(pid, "") }
	return in, nil
}

func hasRun(sel []*debugItem, run string) bool {
	for _, d := range sel {
		if d.st.run() == run {
			return true
		}
	}
	return false
}

func appendNew(s []string, v string) []string {
	v = strings.TrimSpace(v)
	if v == "" {
		return s
	}
	for _, x := range s {
		if x == v {
			return s
		}
	}
	return append(s, v)
}

func (e *Engine) loadDebugItems(pid string) []*debugItem {
	dirs, _ := filepath.Glob(filepath.Join(e.projectDir(pid), "items", "it_*"))
	var out []*debugItem
	for _, d := range dirs {
		lg, err := record.Open(d, filepath.Base(d))
		if err != nil {
			continue
		}
		evs, _, err := lg.Events()
		if err != nil || len(evs) == 0 {
			continue
		}
		out = append(out, &debugItem{st: Project(evs), evs: evs, dir: d})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].st.Created.Before(out[j].st.Created) })
	return out
}

// selectItems picks the items in scope and describes the scope on in.
func selectItems(all []*debugItem, sc DebugScope, now time.Time, in *diagnose.Input) []*debugItem {
	byRun := func(run, spec string) []*debugItem {
		var out []*debugItem
		for _, d := range all {
			if d.st.SpecRole != "" && d.st.run() == run && (spec == "" || d.st.Spec == spec) {
				out = append(out, d)
			}
		}
		return out
	}
	switch {
	case sc.Item != "":
		in.Scope = "item " + sc.Item
		for _, d := range all {
			if d.st.Item == sc.Item {
				return []*debugItem{d}
			}
		}
		return nil
	case sc.Spec != "":
		spec := filepath.ToSlash(filepath.Clean(sc.Spec))
		if filepath.IsAbs(sc.Spec) && in.Root != "" {
			if rel, err := filepath.Rel(in.Root, sc.Spec); err == nil {
				spec = filepath.ToSlash(rel)
			}
		}
		var newest *debugItem
		for _, d := range all {
			if d.st.Spec == spec && d.st.SpecRole != "" && (newest == nil || d.st.Created.After(newest.st.Created)) {
				newest = d
			}
		}
		if newest == nil {
			in.Scope = "spec " + spec
			return nil
		}
		in.Scope = fmt.Sprintf("spec %s (run %s)", spec, newest.st.run())
		return byRun(newest.st.run(), spec)
	case sc.Since > 0:
		in.Scope = "last " + sc.Since.String()
		var out []*debugItem
		for _, d := range all {
			if !Terminal(d.st.Status) || now.Sub(d.st.Updated) <= sc.Since {
				out = append(out, d)
			}
		}
		return out
	}
	// The default is the newest spec run in the repository, from intake to its last
	// part, even when a later plain item exists; with no spec run it is the newest item.
	var newest, newestSpec *debugItem
	for _, d := range all {
		if newest == nil || d.st.Updated.After(newest.st.Updated) {
			newest = d
		}
		if d.st.SpecRole != "" && d.st.run() != "" && (newestSpec == nil || d.st.Updated.After(newestSpec.st.Updated)) {
			newestSpec = d
		}
	}
	if newestSpec != nil {
		newest = newestSpec
	}
	if newest.st.SpecRole != "" && newest.st.run() != "" {
		in.Scope = fmt.Sprintf("last run: spec %s (run %s)", newest.st.Spec, newest.st.run())
		return byRun(newest.st.run(), newest.st.Spec)
	}
	in.Scope = "last item " + newest.st.Item
	return []*debugItem{newest}
}

func debugItemInfo(st *State) diagnose.Item {
	return diagnose.Item{ID: st.Item, Request: clip(st.Request, 120), Mode: st.Mode, Status: st.Status, Spec: st.Spec, Role: st.SpecRole,
		Part: st.SpecPart, Run: st.run(), Created: st.Created, Updated: st.Updated, Open: !Terminal(st.Status), Crew: st.Crew != nil || st.CrewPlanned}
}

// synthEvents rebuilds trace lines from an item's event log (the same mapping the live
// trace uses), plus the Builder events (claims, reports, rejections) the live trace
// gets as call lines.
func synthEvents(e *Engine, pid string, d *debugItem) []diagnose.Line {
	h := &handle{e: e, pid: pid, st: d.st}
	var out []diagnose.Line
	for _, ev := range d.evs {
		payload, ok := decodePayload(ev.Kind, ev.Payload)
		var l trace.Line
		switch {
		case ev.Kind == "task_packet":
			var a TaskAttempt
			_ = json.Unmarshal(ev.Payload, &a)
			l = h.traceLine(trace.KindConduct, "packet")
			l.Packet, l.Task, l.Attempt, l.Reason = a.Packet, a.Task, a.Attempt, a.Reason
			if p, _, err := e.readTaskPacket(a.Packet); err == nil {
				l.Count, l.Args = len(p.Writes), trace.Clip("writes="+strings.Join(p.Writes, ","), 300)
				if a.Reason == "fix" || p.Fix != "" {
					l.Text = trace.Text("fix: " + p.Fix)
				}
			}
		case ev.Kind == "task_claimed" || ev.Kind == "task_reported" || ev.Kind == "task_rejected" || ev.Kind == "task_report_failed" || ev.Kind == "task_write" || ev.Kind == "task_run":
			var m map[string]any
			_ = json.Unmarshal(ev.Payload, &m)
			l = h.traceLine(trace.KindCall, ev.Kind)
			l.Role = "builder"
			l.Packet, _ = m["packet"].(string)
			if ev.Kind == "task_run" {
				if evd, ok := m["evidence"].(map[string]any); ok {
					if evd["reused"] != nil {
						continue // the run it comes from has its line
					}
					c, _ := evd["command"].(string)
					v, _ := evd["verdict"].(string)
					l.Command, l.Text = trace.Clip(c, 200), v
					l.Error = v != evidence.Pass
				}
			} else if ev.Kind == "task_write" {
				p, _ := m["path"].(string)
				l.Text = trace.Clip(p, 200)
			} else {
				t, _ := m["text"].(string)
				if ev.Kind == "task_report_failed" {
					t, _ = m["error"].(string)
					l.Error = true
				}
				if t == "" {
					t, _ = m["summary"].(string)
				}
				l.Text = trace.Text(t)
			}
			l.Tool = map[string]string{"task_claimed": "ship_packet", "task_reported": "ship_report", "task_rejected": "ship_report", "task_report_failed": "ship_report", "task_write": "ship_write", "task_run": "ship_run"}[ev.Kind]
		case ok:
			var shown bool
			if l, shown = eventLine(h, ev.Kind, payload); !shown {
				continue
			}
			if ev.Kind != "conduct_step" {
				l.Step = ""
			}
		default:
			continue
		}
		l.TS = ev.TS
		if l.Role == "" {
			l.Role = ev.Actor
			if l.Role == "engine" || l.Role == "" {
				l.Role = "lead"
			}
		}
		l.Session = ev.Session
		l.Project = pid
		out = append(out, diagnose.Line{Line: l, Synth: "events", Ref: fmt.Sprintf("%s/events.jsonl#%d", d.st.Item, ev.Seq)})
	}
	return out
}

// decodePayload turns a stored payload back into the type the live append used.
func decodePayload(kind string, raw json.RawMessage) (any, bool) {
	dec := func(v any) (any, bool) {
		if json.Unmarshal(raw, v) != nil {
			return nil, false
		}
		return deref(v), true
	}
	switch kind {
	case "run_started":
		return dec(&OpenRun{})
	case "conduct_step":
		return dec(&ConductStep{})
	case "lead_takeover":
		return dec(&Takeover{})
	case "fix_grant":
		return dec(&FixGrant{})
	case "branch_commit":
		return dec(&BranchCommit{})
	case "setup_run":
		return dec(&SetupRun{})
	case "finish_attempt":
		var r FinishResult
		if json.Unmarshal(raw, &r) != nil {
			return nil, false
		}
		return &r, true
	case "run_finished":
		var m struct {
			RunID     string           `json:"run_id"`
			Abandoned bool             `json:"abandoned"`
			Reason    string           `json:"reason"`
			Evidence  *evidence.Record `json:"evidence"`
		}
		if json.Unmarshal(raw, &m) != nil {
			return nil, false
		}
		out := map[string]any{"run_id": m.RunID, "abandoned": m.Abandoned, "reason": m.Reason}
		if m.Evidence != nil {
			out["evidence"] = *m.Evidence
		}
		return out, true
	case "run_refused", "builder_reinvoke", "crew_solo", "status":
		m := map[string]string{}
		var loose map[string]any
		if json.Unmarshal(raw, &loose) != nil {
			return nil, false
		}
		for k, v := range loose {
			if s, ok := v.(string); ok {
				m[k] = s
			}
		}
		return m, true
	}
	if len(raw) == 0 {
		return map[string]any{}, true
	}
	return raw, true
}

func deref(v any) any {
	switch x := v.(type) {
	case *OpenRun:
		return *x
	case *ConductStep:
		return *x
	case *Takeover:
		return *x
	case *FixGrant:
		return *x
	case *BranchCommit:
		return *x
	case *SetupRun:
		return *x
	}
	return v
}

func readJSONLines(paths []string, each func([]byte)) {
	for _, p := range paths {
		fsx.JSONLines(p, each)
	}
}

func synthCalls(d *debugItem) []diagnose.Line {
	var out []diagnose.Line
	n := 0
	readJSONLines([]string{filepath.Join(d.dir, callsFile)}, func(b []byte) {
		n++
		var c callLine
		if json.Unmarshal(b, &c) != nil || c.TS.IsZero() {
			return
		}
		role, tool := "lead", c.Tool
		if strings.HasPrefix(tool, "builder:") {
			role, tool = "builder", strings.TrimPrefix(tool, "builder:")
		}
		out = append(out, diagnose.Line{Line: trace.Line{TS: c.TS, Kind: trace.KindCall, Method: "tools/call", Tool: tool, Role: role, Item: d.st.Item, MS: c.MS, Error: c.Error},
			Synth: "calls", Ref: fmt.Sprintf("%s/calls.jsonl#%d", d.st.Item, n)})
	})
	return out
}

func synthServers(e *Engine) []diagnose.Line {
	var out []diagnose.Line
	for _, l := range e.readServers() {
		method := "initialize"
		if l.Event == "tools_list" {
			method = "tools/list"
		}
		out = append(out, diagnose.Line{Line: trace.Line{TS: l.TS, Kind: trace.KindCall, Method: method, Role: l.Role, PID: l.PID, Count: l.Tools, Version: l.Version},
			Synth: "servers", Ref: "servers.jsonl"})
	}
	return out
}

func synthHookCalls(e *Engine, pid string, ids map[string]bool) []diagnose.Line {
	var out []diagnose.Line
	for _, c := range e.shipCallsAll(pid) {
		if c.Item != "" && !ids[c.Item] {
			continue
		}
		role := "lead"
		if c.Root != "" && c.Conversation != c.Root {
			role = "subagent"
		}
		dec := "allow"
		if c.Denied {
			dec = "deny"
		}
		out = append(out, diagnose.Line{Line: trace.Line{TS: c.TS, Kind: trace.KindHook, Event: "PreToolUse", Role: role, Tool: "mcp:ship/" + c.Tool,
			Item: c.Item, Packet: c.Packet, Conversation: c.Conversation, Decision: dec}, Synth: "hook-calls", Ref: "hook-calls.jsonl"})
	}
	return out
}

// shipCallsAll is shipCalls without the 7-day cut (an old run is still diagnosable).
func (e *Engine) shipCallsAll(pid string) []shipCall {
	var out []shipCall
	readJSONLines([]string{e.callsPath(pid)}, func(b []byte) {
		var c shipCall
		if json.Unmarshal(b, &c) == nil && c.Tool != "" {
			out = append(out, c)
		}
	})
	return out
}

func synthMeter(e *Engine, pid string) []diagnose.Line {
	var out []diagnose.Line
	p := e.meterPath(pid)
	readJSONLines([]string{p + ".1", p}, func(b []byte) {
		var m meterLine
		if json.Unmarshal(b, &m) != nil || m.TS.IsZero() {
			return
		}
		out = append(out, diagnose.Line{Line: trace.Line{TS: m.TS, Kind: "meter", Event: m.Class, Role: m.Actor, Tool: m.Tool, Text: trace.Clip(m.Path, 200)},
			Synth: "meter", Ref: "meter.jsonl"})
	})
	return out
}

func (e *Engine) collectPackets(pid string, d *debugItem, into map[string]diagnose.Packet) {
	claimed := map[string]bool{}
	for _, ev := range d.evs {
		if ev.Kind == "task_claimed" {
			var m struct{ Packet string }
			_ = json.Unmarshal(ev.Payload, &m)
			claimed[m.Packet] = true
		}
	}
	for _, ev := range d.evs {
		if ev.Kind != "task_packet" {
			continue
		}
		var a TaskAttempt
		if json.Unmarshal(ev.Payload, &a) != nil {
			continue
		}
		p := diagnose.Packet{ID: a.Packet, Item: d.st.Item, Task: a.Task, Attempt: a.Attempt, Reason: a.Reason, Created: ev.TS, Claimed: claimed[a.Packet],
			ByLead: a.Wave == 0} // a Builder's task is always part of a wave
		if tp, _, err := e.readTaskPacket(a.Packet); err == nil {
			p.Fix, p.Writes = tp.Fix, tp.Writes
		}
		into[a.Packet] = p
	}
}

// failures lists an item's failed check runs (engine runs and Builder runs) with the
// last n lines of their output.
func (e *Engine) failures(pid string, d *debugItem, n int) []diagnose.Failure {
	var out []diagnose.Failure
	for _, ev := range d.evs {
		if ev.Kind != "run_finished" && ev.Kind != "task_run" {
			continue
		}
		var m struct {
			RunID    string           `json:"run_id"`
			Evidence *evidence.Record `json:"evidence"`
		}
		if json.Unmarshal(ev.Payload, &m) != nil || m.Evidence == nil {
			continue
		}
		r := m.Evidence
		if r.Reused != "" || r.Verdict == evidence.Pass || r.Purpose == "explore" || r.Purpose == "red" && r.Verdict == evidence.Fail {
			continue
		}
		f := diagnose.Failure{Item: d.st.Item, RunID: m.RunID, Command: r.Command, Criterion: r.Criterion, Purpose: r.Purpose, Verdict: r.Verdict, Exit: r.Exit,
			TS: ev.TS, Ref: fmt.Sprintf("%s/events.jsonl#%d", d.st.Item, ev.Seq)}
		if r.OutputBlob != "" && filepath.Base(r.OutputBlob) == r.OutputBlob {
			if b, err := os.ReadFile(filepath.Join(e.projectDir(pid), "blobs", r.OutputBlob)); err == nil {
				f.Tail = tailLines(secrets.Redact(string(b)), n)
			}
		}
		out = append(out, f)
	}
	return out
}

// hasRealTwin reports whether a real trace line records the same thing as the rebuilt
// line l (same item, kind, event, tool, run and packet) within 2 s.
func hasRealTwin(real []diagnose.Line, l diagnose.Line) bool {
	for _, r := range real {
		sameEvent := r.Event == l.Event || l.Kind == trace.KindCall // a rebuilt Builder call (task_claimed …) vs its live call line
		if r.Item == l.Item && r.Kind == l.Kind && sameEvent && r.Tool == l.Tool && r.RunID == l.RunID &&
			(r.Packet == l.Packet || r.Packet == "" || l.Packet == "") {
			if d := r.TS.Sub(l.TS); d > -2*time.Second && d < 2*time.Second {
				return true
			}
		}
	}
	return false
}
