package engine

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/trace"
)

// The engine's side of the debug trace. Every line is written for the owner and
// never reaches an agent; a failure to write one is swallowed. See internal/trace.

// TraceDir is where a project's trace lives in the store: projects/<pid>/, or the store
// root for lines written before a project is known.
func (e *Engine) TraceDir(pid string) string {
	if pid == "" {
		return e.Home
	}
	return e.projectDir(pid)
}

// TraceOn reports whether this process writes trace lines for a repository root ("" =
// no project known): SHIP_TRACE=off, `ship debug off` and "trace": false in the
// project's .ship/project.json each turn it off.
func (e *Engine) TraceOn(root string) bool {
	if trace.Off() || trace.CachedSettings(e.Home).Off {
		return false
	}
	return !trace.ProjectOff(root)
}

// Trace writes one line for project pid (root is its checkout, for the project switch),
// filling in this process's identity. Best-effort.
func (e *Engine) Trace(pid, root string, l trace.Line) {
	if e == nil || !e.TraceOn(root) {
		return
	}
	defer func() { _ = recover() }()
	if l.TS.IsZero() {
		l.TS = e.Now()
	}
	if l.Role == "" {
		l.Role = e.role()
	}
	if l.PID == 0 {
		l.PID = os.Getpid()
	}
	l.Version = Version
	if l.Session == "" {
		l.Session = e.Session
	}
	if l.Project == "" {
		l.Project = pid
	}
	trace.Append(e.TraceDir(pid), l)
}

// TraceItem writes one line about an item, finding its project and spec ids. A line for
// an unknown item goes to the store root.
func (e *Engine) TraceItem(item string, l trace.Line) {
	if e == nil {
		return
	}
	defer func() { _ = recover() }()
	l.Item = item
	pid, root := "", ""
	if item != "" {
		if p, _, err := e.findItem(item); err == nil {
			pid = p
			if meta, err := e.projectRoot(pid); err == nil {
				root = meta
			}
		}
	}
	e.Trace(pid, root, l)
}

// projectRoot reads the checkout path recorded in projects/<pid>/project.json.
func (e *Engine) projectRoot(pid string) (string, error) {
	b, err := os.ReadFile(e.projectDir(pid) + "/project.json")
	if err != nil {
		return "", err
	}
	var m struct {
		Root string `json:"root"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return "", err
	}
	return m.Root, nil
}

func (e *Engine) role() string {
	switch e.Actor {
	case "", "lead":
		return "lead"
	}
	return e.Actor
}

// traceLine fills a line with the ids of an opened item.
func (h *handle) traceLine(kind, event string) trace.Line {
	l := trace.Line{Kind: kind, Event: event, Item: h.st.Item, Spec: h.st.Spec, SpecRun: h.st.run()}
	if h.st.LastStep != nil {
		l.Step = fmt.Sprint(h.st.LastStep.Step)
	}
	return l
}

func (h *handle) trace(l trace.Line) { h.e.Trace(h.pid, h.st.Root, l) }

// traceEvent writes the trace line for an event just appended to the item's log (if the
// event kind is one the timeline shows). The trace is outside the hash chain: this runs
// after the append and never changes its result.
func (h *handle) traceEvent(kind string, payload any) {
	defer func() { _ = recover() }()
	if !h.e.TraceOn(h.st.Root) {
		return
	}
	l, ok := eventLine(h, kind, payload)
	if !ok {
		return
	}
	h.trace(l)
}

// eventLine maps an item event to a trace line; ok is false for events the timeline
// doesn't show.
func eventLine(h *handle, kind string, payload any) (trace.Line, bool) {
	switch p := payload.(type) {
	case OpenRun: // run_started
		l := h.traceLine(trace.KindRun, "start")
		l.RunID, l.Command, l.PGID = p.RunID, trace.Clip(p.Command, 200), p.PGID
		return l, true
	case ConductStep:
		l := h.traceLine(trace.KindConduct, "step")
		l.Step, l.Action, l.Task = fmt.Sprint(p.Step), p.Action, p.Task
		l.Packet = strings.Join(p.Packets, ",")
		l.Count = len(p.Packets)
		return l, true
	case Takeover:
		l := h.traceLine(trace.KindConduct, "takeover")
		l.Task, l.Count, l.Text = p.Task, len(p.Files), trace.Text(p.Reason+" "+strings.Join(p.Files, ", "))
		return l, true
	case FixGrant:
		l := h.traceLine(trace.KindConduct, "fix_grant")
		l.Text = trace.Text(p.Text)
		return l, true
	case BranchCommit:
		l := h.traceLine(trace.KindGit, "commit")
		l.Text = trace.Text(fmt.Sprintf("%s %s on %s (base %s)", p.Part, cmp.Or(short(p.Commit), "no changes"), p.Branch, short(p.Base)))
		return l, true
	case SetupRun:
		l := h.traceLine(trace.KindRun, "setup")
		l.Command, l.Error, l.Task = trace.Clip(p.Command, 200), !p.OK, p.Task
		return l, true
	case *FinishResult:
		return finishLine(h, p), true
	case FinishResult:
		return finishLine(h, &p), true
	}
	switch kind {
	case "run_finished":
		if m, _ := payload.(map[string]any); m != nil {
			if r, ok := m["evidence"].(evidence.Record); ok && r.Reused != "" {
				return trace.Line{}, false // the run it comes from has its line
			}
		}
		return runFinishedLine(h, payload), true
	case "run_refused":
		m, _ := payload.(map[string]string)
		l := h.traceLine(trace.KindRun, "refused")
		l.Command, l.Reason, l.Text = trace.Clip(m["command"], 200), m["class"], trace.Text(m["why"])
		return l, true
	case "builder_reinvoke":
		m, _ := payload.(map[string]string)
		l := h.traceLine(trace.KindConduct, "no_tools_retry")
		l.Packet, l.Task = m["packet"], m["task"]
		return l, true
	case "crew_solo":
		m, _ := payload.(map[string]string)
		l := h.traceLine(trace.KindConduct, "solo")
		l.Text = trace.Text(m["reason"])
		return l, true
	case "integration_held":
		return h.traceLine(trace.KindConduct, "integration_held"), true
	case "effect_done":
		l := h.traceLine(trace.KindGit, "effect")
		l.Text = trace.Text(compactJSON(payload))
		return l, true
	case "review_requested":
		return h.traceLine(trace.KindGate, "review_requested"), true
	case "status":
		m, _ := payload.(map[string]string)
		l := h.traceLine(trace.KindEvent, "status")
		l.Text = trace.Text(m["status"] + ": " + m["summary"])
		return l, true
	case "spec_run", "part_summary", "run_checks", "waiver", "review_accepted", "design_approved", "charter_approved",
		"budget_hit", "blocker", "unblocked", "quota_reading", "wave_started", "wave_integrated", "crew_grant", "task_superseded",
		"integration_applied", "risk_raised", "risk_lowered":
		l := h.traceLine(trace.KindEvent, kind)
		l.Text = trace.Text(compactJSON(payload))
		return l, true
	}
	return trace.Line{}, false
}

func finishLine(h *handle, r *FinishResult) trace.Line {
	l := h.traceLine(trace.KindGate, "finish")
	l.Decision = r.Status
	if len(r.Missing) > 0 {
		l.Decision = "refused"
		l.Text = trace.Text(r.Status + ": " + strings.Join(r.Missing, "; "))
		l.Count = len(r.Missing)
	}
	return l
}

func runFinishedLine(h *handle, payload any) trace.Line {
	l := h.traceLine(trace.KindRun, "end")
	m, _ := payload.(map[string]any)
	l.RunID, _ = m["run_id"].(string)
	if ab, _ := m["abandoned"].(bool); ab {
		l.Orphaned = true
		r, _ := m["reason"].(string)
		if r == "" {
			r = "abandoned"
		}
		l.Text = trace.Text(r)
	}
	var rec *evidence.Record
	switch x := m["evidence"].(type) {
	case evidence.Record:
		rec = &x
	case *evidence.Record:
		rec = x
	}
	if rec != nil {
		l.Command, l.Purpose, l.Exit, l.MS = trace.Clip(rec.Command, 200), rec.Purpose, trace.Int(rec.Exit), rec.DurationMs
		l.Text = rec.Verdict
		if rec.Criterion != "" {
			l.Text += " " + rec.Criterion
		}
		l.Error = rec.Exit != 0
		l.Killed = rec.Verdict == evidence.Timeout || rec.Verdict == evidence.Canceled || rec.Verdict == evidence.OutputLimit
	}
	return l
}

func short(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

func compactJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// tracePacket writes the line for a task packet just handed out: its task, attempt, why
// it exists (a fix packet's fix text, clipped) and the files it may write.
func (h *handle) tracePacket(p *TaskPacket, reason string) {
	defer func() { _ = recover() }()
	l := h.traceLine(trace.KindConduct, "packet")
	l.Packet, l.Task, l.Attempt, l.Reason = p.ID, p.Task, p.Attempt, reason
	l.Count = len(p.Writes)
	l.Args = trace.Clip("writes="+strings.Join(p.Writes, ","), 300)
	if reason == "fix" || p.Fix != "" {
		l.Text = trace.Text("fix: " + p.Fix)
	}
	h.trace(l)
}

// TraceCall writes the line for one MCP tool call: under the item's project when the
// call names an item, else under the project the call names (a checkout path), else in
// the store root.
func (e *Engine) TraceCall(item, project string, l trace.Line) {
	if e == nil {
		return
	}
	defer func() { _ = recover() }()
	if item != "" {
		e.TraceItem(item, l)
		return
	}
	if project != "" {
		if root, err := filepath.Abs(project); err == nil {
			if real, err := filepath.EvalSymlinks(root); err == nil {
				root = real
			}
			if pid, err := projectIDAt(root); err == nil {
				if _, err := os.Stat(e.projectDir(pid)); err == nil {
					e.Trace(pid, root, l)
					return
				}
			}
		}
	}
	e.Trace("", "", l)
}

// ItemProjectDir is the trace directory of an item's project ("" when unknown).
func (e *Engine) ItemProjectDir(item string) string {
	if item == "" {
		return ""
	}
	pid, _, err := e.findItem(item)
	if err != nil {
		return ""
	}
	return e.projectDir(pid)
}

// traceHook writes the line for one hook decision: the event, the tool, the decision and
// a short reason code. It runs after the decision is made and never changes it.
func (e *Engine) traceHook(root, event string, in *hookInput, out []byte, herr error, d time.Duration) {
	defer func() { _ = recover() }()
	if !e.TraceOn(root) {
		return
	}
	pid, err := projectIDAt(root)
	if err != nil {
		pid = ""
	}
	if pid != "" {
		if _, err := os.Stat(e.projectDir(pid)); err != nil {
			pid = "" // a workspace SHIP never started in: keep its lines in the store root
		}
	}
	decision, code := hookOutcome(event, out)
	l := trace.Line{Kind: trace.KindHook, Event: event, Role: hookRole(in), Decision: decision, Reason: code, MS: d.Milliseconds(),
		Conversation: clip(in.ConversationID, 64), Tool: clip(in.ToolCall.Name, 64)}
	if in.ToolCall.Name == "call_mcp_tool" {
		var a struct{ ServerName, ToolName string }
		_ = json.Unmarshal(in.ToolCall.Args, &a)
		l.Tool = clip("mcp:"+a.ServerName+"/"+a.ToolName, 64)
	}
	if herr != nil {
		l.Error, l.ErrorText = true, trace.Text(herr.Error())
	}
	e.Trace(pid, root, l)
}

// hookRole says whose conversation fired the hook: the Lead's (its own root) or a
// subagent's.
func hookRole(in *hookInput) string {
	if in.RootConversationID != "" && in.RootConversationID != in.ConversationID {
		return "subagent"
	}
	return "lead"
}

// hookOutcome reads a hook answer back as a decision and a reason code.
func hookOutcome(event string, out []byte) (decision, code string) {
	var a struct {
		Decision    string `json:"decision"`
		Reason      string `json:"reason"`
		InjectSteps []any  `json:"injectSteps"`
	}
	_ = json.Unmarshal(out, &a)
	switch {
	case len(a.InjectSteps) > 0:
		return "inject", "open_item_note"
	case a.Decision == "":
		if event == "Stop" {
			return "stop", ""
		}
		return "allow", ""
	}
	r := a.Reason
	switch {
	case strings.Contains(r, "ship_review server belongs"):
		code = "ship_review_server"
	case strings.Contains(r, "reviews are submitted by the isolated"):
		code = "report_not_reviewer"
	case strings.Contains(r, "read-only item"):
		code = "read_only_item"
	case strings.Contains(r, "is protected"):
		code = "protected_path"
	case strings.Contains(r, "is the owner's command"):
		code = "owner_command"
	case strings.Contains(r, "Run builds, tests and scripts with ship_run"):
		code = "run_command_open_item"
	case strings.Contains(r, "SHIP check before you stop"):
		code = "stop_check"
	case a.Decision == "deny":
		code = "deny_other"
	}
	return a.Decision, code
}
