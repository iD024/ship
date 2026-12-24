// Package trace is SHIP's debug log: one JSON line per thing the engine did
// (a tool call, a hook decision, a server start or stop, a run, a Conductor step, a git
// effect, a gate refusal, a slow call), written beside the item records in the store.
//
// The trace is a side effect for the owner. Nothing in it ever reaches an agent, it lies
// outside every item's hash chain (like meter.jsonl), and writing it is best-effort: a
// failure is swallowed and never changes a result, a gate or a hook decision.
//
// Lines are bounded and private: arguments are summarised, clipped and redacted, answers
// are kept as their size, first line and a hash, and files rotate at MaxBytes. Set
// SHIP_TRACE=off, or "trace": false in a project's .ship/project.json, to turn it off.
package trace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/secrets"
)

// File is the trace file name in a project's store directory (or the store root, for
// server lines written before a project is known).
const File = "trace.jsonl"

// Kinds of line.
const (
	KindCall    = "call"    // one MCP tool call (or initialize / tools/list)
	KindHook    = "hook"    // one hook decision
	KindServer  = "server"  // ship mcp start, stdin closed, signal, exit, panic
	KindRun     = "run"     // a recorded command: start, end, refused, orphaned
	KindConduct = "conduct" // a Conductor step: packet handed out, NO TOOLS retry, fix, takeover, ask
	KindGit     = "git"     // a commit, a branch update, a refusal with git's message
	KindGate    = "gate"    // a finish or review refused, and why
	KindSlow    = "slow"    // a call still running after SlowAfter
	KindEvent   = "event"   // any other item event worth a line on the timeline
)

// Line is one trace line. Field names follow the OpenTelemetry MCP and GenAI semantic
// conventions where they exist (mcp.method.name, gen_ai.tool.name, mcp.session.id,
// jsonrpc.request.id); the rest are SHIP's own ids, so every line of one run joins up.
type Line struct {
	TS    time.Time `json:"ts"`
	Kind  string    `json:"kind"`
	Event string    `json:"event,omitempty"` // start, end, initialize, tools_list, stdin_closed, signal, exit, panic; a hook event; an item event kind
	Role  string    `json:"role,omitempty"`  // lead | builder | reviewer | user | host

	// Identity: the same ids on every line of one run.
	PID          int    `json:"server.pid,omitempty"` // the SHIP process that wrote the line
	Version      string `json:"ship.version,omitempty"`
	Project      string `json:"project,omitempty"`
	Spec         string `json:"spec,omitempty"`     // spec path, repository-relative
	SpecRun      string `json:"spec.run,omitempty"` // run id of a spec build
	Item         string `json:"item,omitempty"`
	Step         string `json:"step,omitempty"`
	Packet       string `json:"packet,omitempty"`
	Task         string `json:"task,omitempty"`
	Conversation string `json:"conversation,omitempty"`

	// MCP call fields.
	Method      string `json:"mcp.method.name,omitempty"`
	Tool        string `json:"gen_ai.tool.name,omitempty"`
	Session     string `json:"mcp.session.id,omitempty"`
	RequestID   string `json:"jsonrpc.request.id,omitempty"`
	Args        string `json:"args,omitempty"`         // SummarizeArgs: keys and short values, redacted
	AnswerBytes int    `json:"answer.bytes,omitempty"` // size of the answer text
	AnswerFirst string `json:"answer.first,omitempty"` // its first line, clipped, redacted
	AnswerHash  string `json:"answer.sha,omitempty"`   // 12 hex of its sha256
	Error       bool   `json:"error,omitempty"`
	ErrorText   string `json:"error.text,omitempty"`
	MS          int64  `json:"ms,omitempty"`

	// Hook fields.
	Decision string `json:"decision,omitempty"` // allow | deny | continue | inject
	Reason   string `json:"reason,omitempty"`   // a short code: run_command_open_item, protected_path, …

	// Run fields.
	RunID    string `json:"run.id,omitempty"`
	Command  string `json:"command,omitempty"` // clipped, redacted
	Purpose  string `json:"purpose,omitempty"`
	Exit     *int   `json:"exit,omitempty"`
	PGID     int    `json:"pgid,omitempty"`
	Killed   bool   `json:"killed,omitempty"`
	Orphaned bool   `json:"orphaned,omitempty"`
	Log      string `json:"log,omitempty"`

	// Conductor fields.
	Action  string `json:"action,omitempty"` // invoke | wait | ask | do | done | stopped | did
	Attempt int    `json:"attempt,omitempty"`

	// Free text: a refusal, git's message, a fix packet's text summary. Clipped, redacted.
	Text  string `json:"text,omitempty"`
	File  string `json:"file,omitempty"`  // a crash file, goroutine dump or full-answer file
	Count int    `json:"count,omitempty"` // tools listed, files changed, …
}

// MaxBytes is where a trace file rotates; Keep rotated files are kept.
var (
	MaxBytes int64 = 8 << 20
	Keep           = 3
)

// Limits on one line's free-text fields.
const (
	maxArgs   = 300
	maxFirst  = 200
	maxText   = 300
	maxString = 60
)

// Off reports whether tracing is switched off for this process (SHIP_TRACE=off).
func Off() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SHIP_TRACE"))) {
	case "off", "0", "false", "no":
		return true
	}
	return false
}

var mu sync.Mutex

// Append writes l to dir/trace.jsonl. Best-effort: every failure is swallowed. It holds
// an in-process mutex and a file lock on dir/.trace.lock, so servers and hooks writing
// at once never interleave a line, and rotates the file once it passes MaxBytes.
func Append(dir string, l Line) {
	if dir == "" || Off() {
		return
	}
	defer func() { _ = recover() }() // tracing never breaks the caller
	if l.TS.IsZero() {
		l.TS = time.Now()
	}
	l.TS = l.TS.UTC()
	b, err := json.Marshal(l)
	if err != nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	if fsx.MkdirPrivate(dir) != nil {
		return
	}
	lock, err := fsx.LockFile(filepath.Join(dir, ".trace.lock"))
	if err != nil {
		return
	}
	defer lock.Unlock()
	p := filepath.Join(dir, File)
	if fi, err := os.Stat(p); err == nil && fi.Size()+int64(len(b)) > MaxBytes {
		rotate(p)
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

// rotate shifts p.(Keep-1) to p.Keep, …, p to p.1, dropping the oldest.
func rotate(p string) {
	_ = os.Remove(fmt.Sprintf("%s.%d", p, Keep))
	for i := Keep - 1; i >= 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d", p, i), fmt.Sprintf("%s.%d", p, i+1))
	}
	_ = os.Rename(p, p+".1")
}

// Files returns dir's trace files that exist, oldest first.
func Files(dir string) []string {
	var out []string
	for i := Keep; i >= 1; i-- {
		p := filepath.Join(dir, fmt.Sprintf("%s.%d", File, i))
		if _, err := os.Stat(p); err == nil {
			out = append(out, p)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, File)); err == nil {
		out = append(out, filepath.Join(dir, File))
	}
	return out
}

// Read returns every line in dir's trace files, oldest first. Unreadable lines are
// skipped.
func Read(dir string) []Line {
	var out []Line
	for _, p := range Files(dir) {
		out = append(out, ReadFile(p)...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TS.Before(out[j].TS) })
	return out
}

// ReadFile returns the lines of one trace file.
func ReadFile(p string) []Line {
	var out []Line
	fsx.JSONLines(p, func(b []byte) {
		var l Line
		if json.Unmarshal(b, &l) == nil && !l.TS.IsZero() {
			out = append(out, l)
		}
	})
	return out
}

// Tail returns the last n lines of dir's trace (for crash files).
func Tail(dir string, n int) []Line {
	all := Read(dir)
	if len(all) > n {
		all = all[len(all)-n:]
	}
	return all
}

// Size is the total size in bytes of dir's trace files.
func Size(dir string) int64 {
	var n int64
	for _, p := range Files(dir) {
		if fi, err := os.Stat(p); err == nil {
			n += fi.Size()
		}
	}
	return n
}

// Clip trims s to n bytes (on a rune boundary), redacts secrets and folds it onto one
// line.
func Clip(s string, n int) string {
	s = strings.Join(strings.Fields(secrets.Redact(s)), " ")
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// Text clips a free-text field (a refusal, git's message).
func Text(s string) string { return Clip(s, maxText) }

// SummarizeArgs turns a tool call's JSON arguments into sorted "k=v" pairs of at most
// 300 bytes: strings clipped at 60 characters, arrays as "[N items]", objects as
// "{N keys}", everything through secrets.Redact. File contents never appear whole.
func SummarizeArgs(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return Clip(string(raw), maxString)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		v := summarizeValue(m[k])
		part := k + "=" + v
		if b.Len() > 0 {
			part = " " + part
		}
		if b.Len()+len(part) > maxArgs {
			b.WriteString(" …")
			break
		}
		b.WriteString(part)
	}
	return b.String()
}

func summarizeValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		s := Clip(x, maxString)
		if strings.ContainsAny(s, " \"") {
			return fmt.Sprintf("%q", s)
		}
		return s
	case []any:
		return fmt.Sprintf("[%d items]", len(x))
	case map[string]any:
		return fmt.Sprintf("{%d keys}", len(x))
	case float64:
		return fmt.Sprintf("%g", x)
	case bool:
		return fmt.Sprintf("%t", x)
	}
	return fmt.Sprintf("%v", v)
}

// Hash is the first 12 hex digits of text's sha256.
func Hash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:6])
}

// Answer records an answer's size, hash and redacted first line on l.
func Answer(l *Line, text string) {
	l.AnswerBytes = len(text)
	l.AnswerHash = Hash(text)
	first := text
	if i := strings.IndexByte(first, '\n'); i >= 0 {
		first = first[:i]
	}
	l.AnswerFirst = Clip(first, maxFirst)
}

// Int returns a pointer to n (for Line.Exit).
func Int(n int) *int { return &n }
