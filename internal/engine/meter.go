package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/record"
)

// Meter (M2.7): in an opted-in workspace the guard hook (PreToolUse, matcher *) sees
// every tool call of the Lead and of hooked subagents. It appends one line per call to
// the project's meter.jsonl in the SHIP store: the tool name, a class, a repo-relative
// path and a line range when the call names them. It never stores file contents,
// arguments or command output; paths outside the repository are recorded as "outside"
// (schema and skill reads keep only the server/tool or skill name). PreInvocation adds
// a "turn" line. The meter is outside every item's hash chain, so it can't affect
// proof, replay or verdicts, and a meter failure never changes a hook decision.
//
// Attribution happens when stats are read: a line belongs to an item when it falls
// inside that item's lifetime and no other item of the project was open at that time.
// {"meter": false} in .ship/project.json turns the meter off.

const (
	meterFile     = "meter.jsonl"
	meterMaxBytes = 4 << 20
)

type meterLine struct {
	TS    time.Time `json:"ts"`
	Tool  string    `json:"tool,omitempty"`
	Class string    `json:"class"`
	Path  string    `json:"path,omitempty"`
	Lines []int     `json:"lines,omitempty"`
	Actor string    `json:"actor,omitempty"` // lead | subagent
}

func (e *Engine) meterPath(pid string) string { return filepath.Join(e.projectDir(pid), meterFile) }

// meter records one hook event. Best-effort and silent.
func (e *Engine) meter(pid, root, event string, in *hookInput) {
	if !readProjectSettings(root).MeterOn() {
		return
	}
	l := meterLine{TS: e.Now().UTC(), Actor: "lead"}
	if in.RootConversationID != "" && in.ConversationID != "" && in.RootConversationID != in.ConversationID {
		l.Actor = "subagent"
	}
	switch event {
	case "PreInvocation":
		l.Class = "turn"
	case "PreToolUse":
		l.Tool = clip(in.ToolCall.Name, 64)
		var args map[string]any
		_ = json.Unmarshal(in.ToolCall.Args, &args)
		l.Class, l.Path, l.Lines = classify(root, in.Cwd, l.Tool, args)
	default:
		return
	}
	b, err := json.Marshal(l)
	if err != nil {
		return
	}
	p := e.meterPath(pid)
	if err := fsx.MkdirPrivate(filepath.Dir(p)); err != nil {
		return
	}
	if fi, err := os.Stat(p); err == nil && fi.Size() > meterMaxBytes {
		_ = os.Rename(p, p+".1")
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

var (
	readTools   = map[string]bool{"read_file": true, "view_file": true, "view_code_item": true, "view_file_outline": true, "read_url_content": true}
	searchTools = map[string]bool{"grep_search": true, "find_by_name": true, "list_dir": true, "codebase_search": true, "search_web": true, "list_directory": true, "glob": true, "grep": true}
	graphMCP    = map[string]bool{"codebase-memory-mcp": true, "codebase-memory": true, "graphify": true}
)

// classify maps a tool call to its class and a safe path.
func classify(root, cwd, tool string, args map[string]any) (class, path string, lines []int) {
	switch {
	case tool == "call_mcp_tool":
		srv, _ := args["ServerName"].(string)
		name, _ := args["ToolName"].(string)
		switch {
		case srv == "ship" || srv == "ship_review":
			return "ship", clip(srv+"/"+name, 64), nil
		case graphMCP[srv]:
			return "graph", clip(srv+"/"+name, 80), nil
		}
		return "other", clip(srv, 64), nil
	case tool == "run_command":
		return "run", "", nil
	case writeTool(tool):
		return "write", safePath(root, cwd, firstPath(args)), nil
	case searchTools[tool]:
		return "search", safePath(root, cwd, firstPath(args)), nil
	case readTools[tool]:
		raw := firstPath(args)
		abs := raw
		if abs != "" && !filepath.IsAbs(abs) && cwd != "" {
			abs = filepath.Join(cwd, abs)
		}
		slash := filepath.ToSlash(abs)
		switch {
		case strings.Contains(slash, "/antigravity/mcp/") && strings.HasSuffix(slash, ".json"):
			// The host's tool schema files: ~/.gemini/antigravity/mcp/<server>/<tool>.json.
			return "schema", filepath.Base(filepath.Dir(abs)) + "/" + strings.TrimSuffix(filepath.Base(abs), ".json"), nil
		case filepath.Base(abs) == "SKILL.md":
			return "skill", filepath.Base(filepath.Dir(abs)), nil
		}
		return "read", safePath(root, cwd, raw), lineRange(args)
	case tool == "invoke_subagent" || tool == "manage_subagents" || tool == "send_message":
		return "agent", "", nil
	}
	return "other", "", nil
}

func firstPath(args map[string]any) string {
	for _, k := range []string{"Path", "AbsolutePath", "TargetFile", "File", "FilePath", "SearchPath", "DirectoryPath", "SearchDirectory", "path", "file_path"} {
		if s, ok := args[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// safePath is the repo-relative path, "outside" for anything outside the repository,
// or "" when the call names no path.
func safePath(root, cwd, p string) string {
	if p == "" {
		return ""
	}
	if !filepath.IsAbs(p) {
		if cwd == "" {
			cwd = root
		}
		p = filepath.Join(cwd, p)
	}
	rel, err := filepath.Rel(root, filepath.Clean(p))
	if err != nil || !filepath.IsLocal(rel) {
		if filepath.Clean(p) == filepath.Clean(root) {
			return "."
		}
		return "outside"
	}
	return filepath.ToSlash(rel)
}

func lineRange(args map[string]any) []int {
	num := func(keys ...string) int {
		for _, k := range keys {
			if v, ok := args[k].(float64); ok && v > 0 {
				return int(v)
			}
		}
		return 0
	}
	a, b := num("StartLine", "start_line", "Offset"), num("EndLine", "end_line")
	if a > 0 && b >= a {
		return []int{a, b}
	}
	return nil
}

// readMeter returns the project's meter lines, oldest first (rotated file included).
func (e *Engine) readMeter(pid string) []meterLine {
	var out []meterLine
	for _, p := range []string{e.meterPath(pid) + ".1", e.meterPath(pid)} {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			var l meterLine
			if json.Unmarshal(sc.Bytes(), &l) == nil && l.Class != "" {
				out = append(out, l)
			}
		}
		f.Close()
	}
	return out
}

type span struct {
	item       string
	from, to   time.Time
	verifiedAt time.Time
}

// itemSpans are the lifetimes of a project's items: first event to terminal status (or
// now while open).
func (e *Engine) itemSpans(pid string) []span {
	dirs, _ := filepath.Glob(filepath.Join(e.projectDir(pid), "items", "it_*"))
	var out []span
	for _, d := range dirs {
		lg, err := record.Open(d, filepath.Base(d))
		if err != nil {
			continue
		}
		evs, _, err := lg.Events()
		if err != nil || len(evs) == 0 {
			continue
		}
		sp := span{item: filepath.Base(d), from: evs[0].TS, to: e.Now().UTC().Add(time.Hour)}
		for _, ev := range evs {
			if ev.Kind != "status" {
				continue
			}
			var p struct{ Status string }
			_ = ev.Decode(&p)
			if Terminal(p.Status) {
				sp.to = ev.TS
				if p.Status == StVerified {
					sp.verifiedAt = ev.TS
				}
			}
		}
		out = append(out, sp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].from.Before(out[j].from) })
	return out
}

// meterStats renders the meter section of `ship stats` for an item.
func (e *Engine) meterStats(pid string, st *State, shipCalls int) string {
	lines := e.readMeter(pid)
	spans := e.itemSpans(pid)
	var me *span
	for i := range spans {
		if spans[i].item == st.Item {
			me = &spans[i]
		}
	}
	if me == nil {
		return ""
	}
	owned := func(ts time.Time) bool {
		if ts.Before(me.from) || ts.After(me.to) {
			return false
		}
		for _, o := range spans {
			if o.item != me.item && !ts.Before(o.from) && !ts.After(o.to) {
				return false // another item was open: unattributed
			}
		}
		return true
	}
	// Edits after VERIFIED: writes after the item was verified, before the next item.
	var nextStart time.Time
	for _, o := range spans {
		if o.from.After(me.from) && o.item != me.item && (nextStart.IsZero() || o.from.Before(nextStart)) {
			nextStart = o.from
		}
	}
	// Calls just before ship_start (reading the skill and schemas, status checks) belong
	// to the item too: up to 15 minutes back, after the previous item ended.
	preFrom := me.from.Add(-15 * time.Minute)
	for _, o := range spans {
		if o.item != me.item && o.to.Before(me.from) && o.to.After(preFrom) {
			preFrom = o.to
		}
	}
	pre := map[string]int{}
	classes := map[string]int{}
	actors := map[string]int{}
	files := map[string]bool{}
	skills := map[string]bool{}
	schemas, graph, turns, total, unattributed, editsAfter, wholeReads, linesRead := 0, 0, 0, 0, 0, 0, 0, 0
	for _, l := range lines {
		if !me.verifiedAt.IsZero() && l.TS.After(me.verifiedAt) && (nextStart.IsZero() || l.TS.Before(nextStart)) && l.Class == "write" {
			editsAfter++
		}
		if l.TS.Before(me.from) && !l.TS.Before(preFrom) && l.Class != "turn" {
			pre[l.Class]++
		}
		if l.TS.Before(me.from) || l.TS.After(me.to) {
			continue
		}
		if !owned(l.TS) {
			unattributed++
			continue
		}
		if l.Class == "turn" {
			turns++
			continue
		}
		total++
		classes[l.Class]++
		actors[l.Actor]++
		switch l.Class {
		case "read":
			if l.Path != "" && l.Path != "outside" {
				files[l.Path] = true
			}
			if len(l.Lines) == 2 {
				linesRead += l.Lines[1] - l.Lines[0] + 1
			} else {
				wholeReads++
			}
		case "skill":
			skills[l.Path] = true
		case "schema":
			schemas++
		case "graph":
			graph++
		}
	}
	var b strings.Builder
	if total == 0 && turns == 0 {
		if shipCalls > 0 {
			b.WriteString("Meter: OFF (no hook seen). Opt the repo in with `ship connect antigravity --project DIR` to count every tool call.\n")
		}
		if unattributed > 0 {
			fmt.Fprintf(&b, "Meter: %d call(s) in this item's time went unattributed (another item was open).\n", unattributed)
		}
		return b.String()
	}
	fmt.Fprintf(&b, "Meter (all tool calls seen by the guard hook): %d calls in %d turns; by class: %s; by actor: %s.\n", total, turns, countList(classes), countList(actors))
	if len(pre) > 0 {
		n := 0
		for _, v := range pre {
			n += v
		}
		fmt.Fprintf(&b, "Meter before ship_start: %d calls (%s).\n", n, countList(pre))
	}
	fmt.Fprintf(&b, "Meter reads: %d distinct project files; %d lines in ranged reads, %d whole-file reads (lines unknown); schema reads %d; graph calls %d.\n", len(files), linesRead, wholeReads, schemas, graph)
	var read, notRead []string
	for s := range skills {
		read = append(read, s)
	}
	sort.Strings(read)
	for _, s := range st.Skills {
		if !skills[s] {
			notRead = append(notRead, s)
		}
	}
	fmt.Fprintf(&b, "Meter skills: read %s; named in the briefing but not read: %s.\n", orNone(read), orNone(notRead))
	if !me.verifiedAt.IsZero() {
		fmt.Fprintf(&b, "Meter edits after VERIFIED: %d.\n", editsAfter)
	}
	if unattributed > 0 {
		fmt.Fprintf(&b, "Meter: %d call(s) unattributed (another item was open at the time).\n", unattributed)
	}
	return b.String()
}

func orNone(xs []string) string {
	if len(xs) == 0 {
		return "none"
	}
	return strings.Join(xs, ", ")
}

// MeterQuota records the owner's reading of the App's quota indicator (event
// quota_reading) on the newest part of the current spec run, or on the run's intake
// when no part has started.
func (e *Engine) MeterQuota(ctx context.Context, project string, percent int) (string, error) {
	if e.Actor != "user" {
		return "", errors.New("the quota reading is the owner's: run `ship meter quota N` yourself in your own terminal")
	}
	if percent < 0 || percent > 100 {
		return "", fmt.Errorf("quota %d: give the percentage the App shows, 0 to 100", percent)
	}
	_, pid, _, err := e.ensureProject(ctx, project, false)
	if err != nil {
		return "", err
	}
	var run, item string
	part := false
	for _, st := range e.projectStates(pid) { // newest first
		if st.SpecRole == "" {
			continue
		}
		if run == "" {
			run = st.run()
		}
		if st.run() == run && !part && (item == "" || st.SpecRole == "part") {
			item, part = st.Item, st.SpecRole == "part"
		}
	}
	if item == "" {
		return "", errors.New("no spec run in this project: start one first")
	}
	release, err := e.begin(item, "a quota reading")
	if err != nil {
		return "", err
	}
	defer release()
	h, err := e.open(item, true, true)
	if err != nil {
		return "", err
	}
	defer h.log.Release(h.w)
	if err := h.append("quota_reading", "", map[string]int{"percent": percent}); err != nil {
		return "", err
	}
	return fmt.Sprintf("Recorded quota %d%% on %s.", percent, item), nil
}
