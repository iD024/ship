package diagnose

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/iD024/ship/internal/trace"
)

// GapAfter is the silence, while an item is open, that earns a "no SHIP call" row.
const GapAfter = 5 * time.Minute

// slowCall is the length of one call the timeline marks as slow.
const slowCall = 30 * time.Second

// Row is one line of the merged timeline: a time, whose it is, one plain sentence and
// the trace lines it stands for (so the HTML view can show the JSON underneath).
type Row struct {
	TS   time.Time `json:"ts"`
	Role string    `json:"role"`
	Text string    `json:"text"`
	Warn bool      `json:"warn,omitempty"`
	Item string    `json:"item,omitempty"`
	// Lines are the trace lines the row stands for (several when folded).
	Lines []Line `json:"-"`
	// Failure is the failed run whose output tail belongs under this row.
	Failure *Failure `json:"-"`
}

// Ref names where the row's first line came from.
func (r Row) Ref() string {
	if len(r.Lines) > 0 {
		return r.Lines[0].Ref
	}
	return ""
}

// Timeline merges every line of in into rows, oldest first, one sentence each, folding
// noise and inserting a row for each long silence while an item is open.
func Timeline(in *Input) []Row {
	if in == nil {
		return nil
	}
	b := &builder{in: in, ends: map[string]bool{}, runCmd: map[string]string{}, partOf: map[string]string{}}
	for _, it := range in.Items {
		if it.Part != "" {
			b.partOf[it.ID] = it.Part
		}
	}
	lines := append([]Line(nil), in.Lines...)
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].TS.Before(lines[j].TS) })
	lines = dropEchoes(lines)
	b.stops = map[int]bool{}
	for _, l := range lines {
		if l.Kind == trace.KindServer && l.PID != 0 {
			switch l.Event {
			case "stdin_closed", "signal", "exit":
				b.stops[l.PID] = true
			case "start":
				if l.Role == "" || l.Role == "lead" {
					b.starts = append(b.starts, l)
				}
			}
		}
		if l.Kind == trace.KindRun && l.RunID != "" {
			if l.Event == "end" {
				b.ends[l.RunID] = true
			}
			if l.Command != "" {
				b.runCmd[l.RunID] = l.Command
			}
		}
	}
	for _, f := range in.Failures {
		f := f
		b.fails = append(b.fails, &f)
	}
	for _, l := range lines {
		b.add(l)
	}
	b.flushNoise()
	b.flushWrites()
	return b.rows
}

// dropEchoes removes the calls.jsonl lines (Synth "calls") that only repeat a line rebuilt
// from the item's events a moment away (the Builder's ship_write is also a task_write
// event). A failed call stays: its failure is the news.
func dropEchoes(lines []Line) []Line {
	var out []Line
	for i, l := range lines {
		if l.Synth == "calls" && !l.Error && echoed(lines, i) {
			continue
		}
		if l.Synth == "events" && twinned(lines, i) {
			continue
		}
		out = append(out, l)
	}
	return out
}

// twinned: a real trace line says the same thing about the same item within 2 s, so
// the line rebuilt from the item's events adds nothing.
func twinned(lines []Line, i int) bool {
	l := lines[i]
	same := func(o Line) bool {
		return o.Synth == "" && o.Kind == l.Kind && o.Event == l.Event && o.Item == l.Item &&
			o.RunID == l.RunID && o.Packet == l.Packet && o.Tool == l.Tool
	}
	for j := i - 1; j >= 0 && l.TS.Sub(lines[j].TS) <= 2*time.Second; j-- {
		if same(lines[j]) {
			return true
		}
	}
	for j := i + 1; j < len(lines) && lines[j].TS.Sub(l.TS) <= 2*time.Second; j++ {
		if same(lines[j]) {
			return true
		}
	}
	return false
}

func echoed(lines []Line, i int) bool {
	l := lines[i]
	for j := i - 1; j >= 0 && l.TS.Sub(lines[j].TS) <= 3*time.Second; j-- {
		if echoOf(l, lines[j]) {
			return true
		}
	}
	for j := i + 1; j < len(lines) && lines[j].TS.Sub(l.TS) <= 3*time.Second; j++ {
		if echoOf(l, lines[j]) {
			return true
		}
	}
	return false
}

func echoOf(call, o Line) bool {
	if o.Synth == "calls" || o.Item != call.Item {
		return false
	}
	switch call.Tool {
	case "ship_run":
		return o.Kind == trace.KindRun || (o.Kind == trace.KindCall && o.Tool == "ship_run")
	case "ship_finish":
		return o.Kind == trace.KindGate && o.Event == "finish"
	case "ship_packet", "ship_write", "ship_report":
		return o.Kind == trace.KindCall && o.Tool == call.Tool
	case "ship_next":
		return o.Kind == trace.KindConduct && o.Event == "step"
	}
	return false
}

type builder struct {
	in     *Input
	rows   []Row
	ends   map[string]bool   // run ids with an end line
	stops  map[int]bool      // server pids with a stdin_closed, signal or exit line
	starts []Line            // lead server start lines, oldest first
	runCmd map[string]string // run id -> its command
	partOf map[string]string // item -> P3
	fails  []*Failure

	// folded noise waiting for the next row
	noise      map[string]int
	noiseFirst Line
	noiseN     int
	noiseLines []Line

	// task_write lines of the packet being collapsed
	wr      *Row
	wrN     int
	wrKey   string
	lastTS  time.Time
	lastSet bool
}

func (b *builder) emit(r Row) {
	b.flushWrites()
	if b.noiseN > 0 && !b.noiseFirst.TS.IsZero() && r.TS.Sub(b.noiseFirst.TS) < 30*time.Second && r.TS.Sub(b.noiseFirst.TS) >= 0 {
		// counted into this row
		r.Text += "   [" + b.noiseSummary() + "]"
		r.Lines = append(append([]Line(nil), b.noiseLines...), r.Lines...)
		b.noise, b.noiseN, b.noiseLines = nil, 0, nil
	}
	b.flushNoise()
	b.push(r)
}

func (b *builder) push(r Row) {
	if b.lastSet && !r.TS.IsZero() {
		if gap := r.TS.Sub(b.lastTS); gap > GapAfter && b.itemOpenAt(b.lastTS) {
			b.rows = append(b.rows, Row{TS: b.lastTS, Role: "host", Warn: false,
				Text: fmt.Sprintf("⏸ %s with no SHIP call", minutes(gap))})
		}
	}
	if !r.TS.IsZero() {
		b.lastTS, b.lastSet = r.TS, true
	}
	b.rows = append(b.rows, r)
}

// itemOpenAt: some item in scope was open (created, not yet terminal) at t. An item that
// is open now was open at every time after it was created.
func (b *builder) itemOpenAt(t time.Time) bool {
	if len(b.in.Items) == 0 {
		return false
	}
	for _, it := range b.in.Items {
		if !it.Created.IsZero() && t.Before(it.Created) {
			continue
		}
		if it.Open || it.Updated.IsZero() || t.Before(it.Updated) {
			return true
		}
	}
	return false
}

func (b *builder) noiseKey(key string, l Line) {
	if b.noise == nil {
		b.noise = map[string]int{}
		b.noiseFirst = l
	}
	b.noise[key]++
	b.noiseN++
	if len(b.noiseLines) < 50 {
		b.noiseLines = append(b.noiseLines, l)
	}
}

func (b *builder) noiseSummary() string {
	var parts []string
	for _, k := range []string{"reads", "schema lookups", "skill reads", "hook allows", "handshakes"} {
		if n := b.noise[k]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, countName(k, n)))
		}
	}
	for k, n := range b.noise {
		switch k {
		case "reads", "schema lookups", "skill reads", "hook allows", "handshakes":
		default:
			parts = append(parts, fmt.Sprintf("%d %s", n, countName(k, n)))
		}
	}
	return strings.Join(parts, ", ")
}

func (b *builder) flushNoise() {
	if b.noiseN == 0 {
		return
	}
	first := b.noiseFirst
	lines := b.noiseLines
	text := "· " + b.noiseSummary()
	b.noise, b.noiseN, b.noiseLines = nil, 0, nil
	b.push(Row{TS: first.TS, Role: roleOf(first), Item: first.Item, Text: text, Lines: lines})
}

func countName(k string, n int) string {
	if n != 1 {
		return k
	}
	switch k {
	case "reads":
		return "read"
	case "schema lookups":
		return "schema lookup"
	case "skill reads":
		return "skill read"
	case "hook allows":
		return "hook allow"
	case "handshakes":
		return "handshake"
	}
	return k
}

func (b *builder) flushWrites() {
	if b.wr == nil {
		return
	}
	r := *b.wr
	r.Text = fmt.Sprintf("%s wrote %d file%s", r.Text, b.wrN, plural(b.wrN))
	b.wr, b.wrN, b.wrKey = nil, 0, ""
	b.push(r)
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func minutes(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	if m < 1 {
		m = 1
	}
	return fmt.Sprintf("%d min", m)
}

// dur formats a duration the way a person reads it.
func dur(d time.Duration) string {
	switch {
	case d < time.Second:
		return fmt.Sprintf("%d ms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%.1f s", d.Seconds())
	case d < time.Hour:
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}

func roleOf(l Line) string {
	switch l.Role {
	case "":
		if l.Kind == trace.KindServer {
			return "server"
		}
		return "lead"
	case "engine":
		return "lead"
	}
	if l.Kind == trace.KindServer {
		return "server"
	}
	return l.Role
}

// who is the sentence's subject for a Builder or Reviewer line.
func (b *builder) who(l Line) string {
	task := l.Task
	if task == "" && l.Packet != "" {
		task = b.in.Packets[l.Packet].Task
	}
	switch l.Role {
	case "builder":
		if task != "" {
			return "Builder " + task
		}
		return "Builder"
	case "reviewer":
		return "Reviewer"
	case "subagent":
		return "Subagent"
	}
	return ""
}

func (b *builder) failureFor(l Line) *Failure {
	if l.RunID == "" {
		return nil
	}
	for _, f := range b.fails {
		if f.RunID == l.RunID {
			return f
		}
	}
	return nil
}

func (b *builder) add(l Line) {
	role := roleOf(l)
	row := Row{TS: l.TS, Role: role, Item: l.Item, Lines: []Line{l}}
	switch l.Kind {
	case "meter":
		switch l.Event {
		case "schema":
			b.noiseKey("schema lookups", l)
		case "skill":
			b.noiseKey("skill reads", l)
		default:
			b.noiseKey("reads", l)
		}
		return
	case trace.KindHook:
		if l.Decision == "allow" || l.Decision == "continue" || l.Decision == "" {
			b.noiseKey("hook allows", l)
			return
		}
		row.Text, row.Warn = hookText(l)
	case trace.KindCall:
		if l.Method == "initialize" || l.Method == "tools_list" || l.Method == "tools/list" {
			b.noiseKey("handshakes", l)
			return
		}
		if l.Tool == "ship_write" && l.Role == "builder" && !l.Error {
			key := l.Item + "/" + l.Packet
			if b.wr != nil && b.wrKey == key {
				b.wrN++
				b.wr.Lines = append(b.wr.Lines, l)
				return
			}
			b.flushNoise()
			b.flushWrites()
			w := who(b, l)
			b.wr, b.wrN, b.wrKey = &Row{TS: l.TS, Role: role, Item: l.Item, Text: w, Lines: []Line{l}}, 1, key
			return
		}
		row.Text, row.Warn = b.callText(l)
	case trace.KindServer:
		row.Text, row.Warn = serverText(l)
		if l.Event == "start" && b.killed(l) {
			row.Text, row.Warn = row.Text+": no stop line, and a later server took over (killed by the host?)", true
		}
	case trace.KindRun:
		row.Text, row.Warn = b.runText(l)
		if l.Event == "end" {
			row.Failure = b.failureFor(l)
		}
	case trace.KindConduct:
		row.Text, row.Warn = b.conductText(l)
	case trace.KindGit:
		row.Text, row.Warn = gitText(l)
	case trace.KindGate:
		row.Text, row.Warn = gateText(l)
	case trace.KindSlow:
		row.Text = fmt.Sprintf("⚠ %s still running after %s", orStr(l.Tool, "a call"), dur(time.Duration(l.MS)*time.Millisecond))
		row.Warn = true
	case trace.KindEvent:
		row.Text = eventText(l)
		if l.Event == "review_accepted" {
			row.Text = b.acceptText(l)
		}
	default:
		row.Text = strings.TrimSpace(l.Kind + " " + l.Event + " " + l.Text)
	}
	if row.Warn && !strings.HasPrefix(row.Text, "⚠") {
		row.Text = "⚠ " + row.Text
	}
	b.emit(row)
}

func who(b *builder, l Line) string {
	if w := b.who(l); w != "" {
		return w
	}
	return "Builder"
}

func hookText(l Line) (string, bool) {
	tool := strings.TrimPrefix(l.Tool, "mcp:ship/")
	switch l.Decision {
	case "deny":
		s := "hook denied " + orStr(tool, "a tool")
		if l.Reason != "" {
			s += " (" + l.Reason + ")"
		}
		return s, true
	case "inject":
		return "hook added a note for the agent (" + orStr(l.Reason, "open_item_note") + ")", false
	case "stop":
		return "stop hook ran", false
	}
	s := "hook " + l.Decision
	if tool != "" {
		s += " " + tool
	}
	return s, l.Error
}

func (b *builder) callText(l Line) (string, bool) {
	tool := orStr(l.Tool, l.Method)
	if l.Error {
		s := tool + " failed"
		if l.ErrorText != "" {
			s += ": " + trace.Clip(l.ErrorText, 140)
		}
		if w := b.who(l); w != "" {
			s = w + " " + s
		}
		return s, true
	}
	slow := l.MS >= slowCall.Milliseconds()
	var s string
	switch tool {
	case "ship_next":
		s = "ship_next → " + orStr(l.Action, trace.Clip(l.AnswerFirst, 80))
		if l.Task != "" {
			s += " " + l.Task
		} else if l.Packet != "" {
			s += " " + l.Packet
		}
		var ctx []string
		if p := b.partOf[l.Item]; p != "" {
			ctx = append(ctx, p)
		}
		if l.Step != "" {
			ctx = append(ctx, "step "+l.Step)
		}
		if len(ctx) > 0 {
			s += " (" + strings.Join(ctx, ", ") + ")"
		}
	case "ship_packet":
		s = who(b, l) + " fetched " + orStr(l.Packet, "its packet")
	case "ship_report":
		s = who(b, l) + " reported" + tail(l.Text, l.AnswerFirst)
	case "ship_run":
		if l.Command != "" {
			s = who(b, l) + " ran " + trace.Clip(l.Command, 80) + tail(l.Text, "")
		} else {
			s = b.subject(l) + "called ship_run" + tail("", l.AnswerFirst)
		}
	case "ship_write":
		s = who(b, l) + " wrote " + orStr(l.Text, "a file")
	case "ship_start", "ship_finish", "ship_status", "ship_record", "ship_wave", "ship_review", "ship_review_request",
		"ship_handoff", "ship_search", "ship_edit", "ship_build", "ship_run_wait", "ship_doctor":
		s = b.subject(l) + "called " + tool
		if l.AnswerFirst != "" {
			s += " → " + trace.Clip(l.AnswerFirst, 100)
		}
	default:
		s = b.subject(l) + "called " + tool
		if l.AnswerFirst != "" {
			s += " → " + trace.Clip(l.AnswerFirst, 100)
		}
	}
	if slow {
		s += " (slow: " + dur(time.Duration(l.MS)*time.Millisecond) + ")"
	}
	return s, slow
}

// subject prefixes a sentence with who did it, unless it is the Lead (the default).
func (b *builder) subject(l Line) string {
	if w := b.who(l); w != "" {
		return w + " "
	}
	return ""
}

func tail(a, b string) string {
	if a = strings.TrimSpace(a); a != "" {
		return ": " + trace.Clip(a, 100)
	}
	if b = strings.TrimSpace(b); b != "" {
		return ": " + trace.Clip(b, 100)
	}
	return ""
}

func serverText(l Line) (string, bool) {
	pid := ""
	if l.PID != 0 {
		pid = fmt.Sprintf(" pid %d", l.PID)
	}
	switch l.Event {
	case "start":
		role := orStr(l.Role, "lead")
		v := ""
		if l.Version != "" {
			v = ", " + l.Version
		}
		return fmt.Sprintf("server start%s (%s%s)", pid, role, v), false
	case "stdin_closed":
		return "server" + pid + " stopped: the host closed its input", false
	case "signal":
		return "server" + pid + " got a signal: " + orStr(l.Text, "?"), true
	case "exit":
		return "server" + pid + " exited" + tail(l.Text, ""), false
	case "panic":
		s := "panic in " + orStr(l.Tool, "a call")
		if l.Text != "" {
			s += ": " + l.Text
		}
		if l.File != "" {
			s += " (report " + l.File + ")"
		}
		return s, true
	case "dump":
		return "goroutine dump written" + tail(l.File, ""), false
	}
	return strings.TrimSpace("server " + l.Event + pid + " " + l.Text), l.Error
}

func (b *builder) runText(l Line) (string, bool) {
	cmd := trace.Clip(orStr(l.Command, b.runCmd[l.RunID]), 50)
	switch l.Event {
	case "start":
		if l.RunID != "" && !b.ends[l.RunID] {
			// no end line: either still running or lost
			if l.PGID > 0 && b.in.GroupAlive != nil && b.in.GroupAlive(l.PGID) && !b.in.Now.IsZero() && b.in.Now.Sub(l.TS) > time.Minute {
				return fmt.Sprintf("run %s started and has no end; its process group %d is still alive", cmd, l.PGID), true
			}
			if !b.in.Now.IsZero() && b.in.Now.Sub(l.TS) > 10*time.Minute {
				return fmt.Sprintf("run %s never ended (no end recorded)", cmd), true
			}
		}
		return fmt.Sprintf("run %s started", cmd), false
	case "end":
		if l.Orphaned {
			why := strings.TrimSpace(l.Text)
			if why == "" || why == "abandoned" {
				why = "its SHIP server stopped"
			}
			return fmt.Sprintf("run %s never ended (orphaned: %s)", orStr(cmd, l.RunID), why), true
		}
		verdict := strings.Fields(l.Text)
		v := "ended"
		if len(verdict) > 0 {
			v += " " + verdict[0]
		} else if l.Exit != nil {
			if *l.Exit == 0 {
				v += " pass"
			} else {
				v += fmt.Sprintf(" fail (exit %d)", *l.Exit)
			}
		}
		s := fmt.Sprintf("run %s %s", orStr(cmd, l.RunID), v)
		if l.MS > 0 {
			s += " in " + dur(time.Duration(l.MS)*time.Millisecond)
		}
		warn := l.Killed || l.Error
		if l.Killed {
			s += " (killed)"
		} else if l.Purpose == "red" && len(verdict) > 0 && verdict[0] == "fail" {
			return s + ", as it should: the test comes before its code", false
		}
		return s, warn
	case "refused":
		s := "run refused: " + cmd
		if l.Reason != "" {
			s += " (" + l.Reason + ")"
		}
		if l.Text != "" {
			s += ": " + trace.Clip(l.Text, 120)
		}
		return s, true
	case "setup":
		if l.Error {
			return "setup command failed: " + cmd, true
		}
		return "setup command ran: " + cmd, false
	}
	return strings.TrimSpace("run " + l.Event + " " + cmd), l.Error
}

func (b *builder) conductText(l Line) (string, bool) {
	task := orStr(l.Task, b.in.Packets[l.Packet].Task)
	switch l.Event {
	case "step":
		s := "Conductor step " + l.Step + ": " + orStr(l.Action, "?")
		if l.Task != "" {
			s += " " + l.Task
		}
		if l.Packet != "" {
			s += " " + l.Packet
		}
		return s, false
	case "packet":
		s := fmt.Sprintf("packet %s for %s handed out", orStr(l.Packet, "?"), orStr(task, "a task"))
		if b.in.Packets[l.Packet].ByLead {
			s = fmt.Sprintf("%s is the Lead's to build (packet %s)", orStr(task, "a task"), l.Packet)
		}
		if l.Attempt > 1 {
			s += fmt.Sprintf(" (attempt %d", l.Attempt)
			if l.Reason != "" {
				s += ", " + l.Reason
			}
			s += ")"
		} else if l.Reason != "" {
			s += " (" + l.Reason + ")"
		}
		if l.Reason == "fix" || strings.HasPrefix(l.Text, "fix:") {
			fix := strings.TrimSpace(strings.TrimPrefix(l.Text, "fix:"))
			if fix == "" && b.in.Packets[l.Packet].Fix != "" {
				fix = b.in.Packets[l.Packet].Fix
			}
			if emptyFix(fix) {
				return s + ": the fix text is empty", true
			}
			return s + ": " + trace.Clip(fix, 120), false
		}
		return s, false
	case "no_tools_retry":
		return fmt.Sprintf("NO TOOLS retry: %s did not call SHIP, invoked again", orStr(task, orStr(l.Packet, "a Builder"))), true
	case "takeover":
		return "takeover of " + orStr(l.Task, "a task") + ": " + trace.Clip(l.Text, 140), true
	case "fix_grant":
		return "fix granted: " + trace.Clip(l.Text, 140), false
	case "solo":
		return "crew stopped, going solo: " + trace.Clip(l.Text, 120), true
	case "integration_held":
		return "integration held: Builder work waits for you", true
	}
	return strings.TrimSpace("conductor " + l.Event + " " + l.Text), l.Error
}

// emptyFix: a fix packet whose text says nothing (empty, or only the stock lines).
func emptyFix(fix string) bool {
	fix = strings.TrimSpace(fix)
	if fix == "" {
		return true
	}
	low := strings.ToLower(fix)
	for _, s := range []string{"fix:", "the review failed", "fix the findings", "address the findings", "see findings"} {
		low = strings.ReplaceAll(low, s, "")
	}
	return strings.TrimSpace(strings.Trim(low, " .:;-")) == ""
}

func gitText(l Line) (string, bool) {
	switch l.Event {
	case "commit":
		return "git commit " + l.Text, l.Error
	case "effect":
		var m struct {
			Op     string `json:"op"`
			Result struct {
				Commit string `json:"commit"`
			} `json:"result"`
		}
		if json.Unmarshal([]byte(l.Text), &m) == nil && m.Op != "" {
			s := "git " + m.Op
			if m.Op == "add" || m.Op == "remove" {
				s = "git worktree " + m.Op
			}
			if c := m.Result.Commit; c != "" {
				if len(c) > 8 {
					c = c[:8]
				}
				s += " " + c
			}
			return s, l.Error
		}
		return "git: " + trace.Clip(l.Text, 140), l.Error
	}
	s := "git " + l.Event
	if l.Text != "" {
		s += ": " + trace.Clip(l.Text, 140)
	}
	if l.Error || strings.Contains(l.Event, "refus") {
		return "git refused: " + trace.Clip(orStr(l.Text, l.ErrorText), 160), true
	}
	return s, false
}

func gateText(l Line) (string, bool) {
	switch l.Event {
	case "finish":
		if l.Decision == "refused" {
			return "finish refused: " + trace.Clip(l.Text, 200), true
		}
		return "finish → " + orStr(l.Decision, "done"), false
	case "review_requested":
		return "review requested", false
	}
	if strings.Contains(l.Event, "refus") || l.Decision == "refused" || l.Decision == "deny" {
		return l.Event + " refused: " + trace.Clip(l.Text, 200), true
	}
	return strings.TrimSpace(l.Event + " " + l.Text), l.Error
}

// acceptText tells an acceptance from the item's own record: the trace cuts the event's text
// before the owner's words.
func (b *builder) acceptText(l Line) string {
	for _, d := range b.in.Decisions {
		if d.isAccept() && d.Item == l.Item && d.TS.Sub(l.TS).Abs() < 2*time.Second {
			return "review accepted " + d.accepted()
		}
	}
	return "review accepted"
}

func eventText(l Line) string {
	switch l.Event {
	case "status":
		return "status " + l.Text
	case "spec_run":
		return "spec run recorded"
	case "part_summary":
		return "part summary written"
	case "run_checks":
		return "done checks recorded: " + trace.Clip(l.Text, 140)
	}
	s := strings.ReplaceAll(l.Event, "_", " ")
	var m map[string]any
	if json.Unmarshal([]byte(l.Text), &m) == nil {
		if w, ok := m["wave"]; ok {
			s += fmt.Sprintf(" %v", w)
		}
		if ts, ok := m["tasks"].([]any); ok && len(ts) > 0 {
			var names []string
			for _, t := range ts {
				names = append(names, fmt.Sprint(t))
			}
			s += " (" + strings.Join(names, ", ") + ")"
		}
		if len(m) > 0 {
			if _, wave := m["wave"]; !wave {
				var kv []string
				keys := make([]string, 0, len(m))
				for k := range m {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					switch v := m[k].(type) {
					case string:
						if v != "" && len(v) <= 40 {
							kv = append(kv, k+"="+v)
						}
					case float64, bool:
						kv = append(kv, fmt.Sprintf("%s=%v", k, v))
					}
				}
				if len(kv) > 0 {
					s += ": " + strings.Join(kv, " ")
				}
			}
		}
		return s
	}
	if l.Text != "" {
		s += ": " + trace.Clip(l.Text, 90)
	}
	return s
}

// ---- rendering ----

// Header is the lines above the timeline: scope, window, items, degradation, notes.
func Header(in *Input) []string {
	var out []string
	out = append(out, "Scope: "+orStr(in.Scope, "(none)"))
	if !in.From.IsZero() || !in.To.IsZero() {
		out = append(out, fmt.Sprintf("Window: %s to %s", fmtTime(in.From), fmtTime(in.To)))
	}
	if len(in.Items) == 0 {
		out = append(out, "Items: none")
	} else {
		out = append(out, "Items:")
		for _, it := range in.Items {
			s := "  " + it.ID
			if it.Part != "" {
				s += "  " + it.Part
			}
			s += "  " + orStr(it.Status, "?")
			if it.Request != "" {
				s += "  " + trace.Clip(it.Request, 60)
			}
			out = append(out, s)
		}
	}
	if in.Degraded {
		out = append(out, "(degraded: built from records older than the trace)")
	}
	for _, n := range in.HostNotes {
		out = append(out, "Host: "+n)
	}
	return out
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return "?"
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

// RenderTimeline writes the header and the timeline for a person.
func RenderTimeline(in *Input, w io.Writer) {
	for _, h := range Header(in) {
		fmt.Fprintln(w, h)
	}
	fmt.Fprintln(w)
	WriteRows(w, Timeline(in), time.Time{})
	if in != nil && len(Timeline(in)) == 0 {
		fmt.Fprintln(w, "(no lines in this scope)")
	}
}

// WriteRows prints rows newer than after (all when after is zero), with a date line
// whenever the day changes. It returns the time of the last row printed.
func WriteRows(w io.Writer, rows []Row, after time.Time) time.Time {
	last := after
	day := ""
	for _, r := range rows {
		if !after.IsZero() && !r.TS.After(after) {
			continue
		}
		d := r.TS.Local().Format("2006-01-02")
		if d != day {
			day = d
			fmt.Fprintf(w, "--- %s ---\n", r.TS.Local().Format("Mon 2 Jan 2006"))
		}
		fmt.Fprintf(w, "%s  %-8s %s\n", r.TS.Local().Format("15:04:05"), r.Role, r.Text)
		if r.Failure != nil && r.Failure.Tail != "" {
			for _, ln := range lastLines(r.Failure.Tail, 5) {
				fmt.Fprintf(w, "%s    | %s\n", strings.Repeat(" ", 9), ln)
			}
		}
		if r.TS.After(last) {
			last = r.TS
		}
	}
	return last
}

func lastLines(s string, n int) []string {
	ls := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(ls) > n {
		ls = ls[len(ls)-n:]
	}
	return ls
}

// killed reports whether a lead server start has no stop line and a later lead server
// started: the host killed it.
func (b *builder) killed(l Line) bool {
	if l.PID == 0 || b.stops[l.PID] || l.Role != "" && l.Role != "lead" {
		return false
	}
	for _, o := range b.starts {
		if o.TS.After(l.TS) && o.PID != l.PID {
			return true
		}
	}
	return false
}
