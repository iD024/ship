package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/iD024/ship/assets"
)

// The guard in Claude Code: `ship hook --host claude EVENT`. The rules are guard.go's; this
// file reads Claude Code's events into the same input and writes the answers its way. As
// there, a problem never blocks a tool call. What Claude Code adds:
//   - SHIP's own tools need no permission prompt, except those that run commands (allowRun:
//     those neither).
//   - A Builder writes its part's files and its report without a prompt, and nothing else.
//   - Claude Code has a terminal tool where Antigravity's Lead has search tools, so commands
//     that only look around stay allowed while an item is open.
//   - The hooks fire in the Reviewer too, which its agent type names.

const (
	claudeShip     = "mcp__plugin_ship_ship__"
	claudeReview   = "mcp__plugin_ship_ship_review__"
	claudeBuilder  = "ship:ship-builder"
	claudeReviewer = "ship:ship-reviewer"
)

type claudeHook struct {
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	AgentID        string `json:"agent_id"`
	AgentType      string `json:"agent_type"`
	ToolName       string `json:"tool_name"`
	ToolUseID      string `json:"tool_use_id"`
	Prompt         string `json:"prompt"`
	StopHookActive bool   `json:"stop_hook_active"`
	LastMessage    string `json:"last_assistant_message"`
	ToolInput      struct {
		Command      string `json:"command"`
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
	} `json:"-"`
	RawInput        json.RawMessage `json:"tool_input"`
	BackgroundTasks []struct {
		Status string `json:"status"`
	} `json:"background_tasks"`
}

// neutral is the event as guard.go knows it.
func (c *claudeHook) neutral(event string) *hookInput {
	in := &hookInput{ConversationID: c.SessionID, RootConversationID: c.SessionID, HookEventName: event, Cwd: c.Cwd,
		LastUserInput: c.Prompt, TranscriptPath: c.TranscriptPath, ContinuationActive: c.StopHookActive, LastMessage: c.LastMessage}
	if c.AgentID != "" {
		in.ConversationID = c.AgentID
	}
	in.ToolCall.ID = c.ToolUseID
	set := func(name string, args any) {
		in.ToolCall.Name = name
		in.ToolCall.Args, _ = json.Marshal(args)
	}
	mcp := func(server, tool string) {
		set("call_mcp_tool", map[string]any{"ServerName": server, "ToolName": tool, "Arguments": c.RawInput})
	}
	switch name := c.ToolName; {
	case name == "Bash" || name == "PowerShell":
		set("run_command", map[string]any{"CommandLine": c.ToolInput.Command})
	case name == "Write":
		set("write_file", map[string]any{"file_path": c.ToolInput.FilePath})
	case name == "Edit" || name == "NotebookEdit":
		set("edit_file", map[string]any{"file_path": c.ToolInput.FilePath + c.ToolInput.NotebookPath})
	case strings.HasPrefix(name, claudeReview):
		mcp("ship_review", strings.TrimPrefix(name, claudeReview))
	case strings.HasPrefix(name, claudeShip):
		mcp("ship", strings.TrimPrefix(name, claudeShip))
	}
	return in
}

// HookClaude answers one hook event of Claude Code. It never returns an error: problems
// become "no answer", which leaves the call to Claude Code's own permissions.
func (e *Engine) HookClaude(ctx context.Context, event string, stdin io.Reader, allowRun bool) []byte {
	raw, err := readHookInput(stdin)
	var c claudeHook
	if err == nil {
		err = json.Unmarshal(raw, &c)
	}
	if err != nil {
		e.beat("", event, err, false)
		return noAnswer
	}
	_ = json.Unmarshal(c.RawInput, &c.ToolInput)
	if event == "UserPromptSubmit" {
		if strings.HasPrefix(strings.TrimSpace(c.Prompt), "<task-notification>") {
			return noAnswer // a subagent finished; the user said nothing
		}
		event = "PreInvocation"
	}
	if event == "Stop" && slices.ContainsFunc(c.BackgroundTasks, func(t struct {
		Status string `json:"status"`
	}) bool {
		return t.Status == "running"
	}) {
		return noAnswer // the turn ends to wait for a Builder or the Reviewer
	}
	in := c.neutral(event)
	var out []byte
	if root := e.claudeRoot(&c); root != "" {
		started := e.Now()
		var herr error
		out, herr = e.claudeDecide(ctx, event, root, &c, in)
		e.beat(root, event, herr, bytes.Contains(out, []byte(`"decision":"deny"`)))
		e.traceHook(root, event, in, out, herr, e.Now().Sub(started))
		if pid, err := projectIDAt(root); err == nil {
			e.meter(pid, root, event, in)
		}
		if herr != nil {
			return noAnswer
		}
	} else if event == "PreToolUse" {
		out = c.reviewerOnly()
		if real, err := filepath.EvalSymlinks(c.Cwd); err == nil && strings.HasPrefix(c.ToolName, claudeShip) {
			e.beat(real, event, nil, false) // the first ship_start here: the guard works
		}
	}
	if out == nil && event == "PreToolUse" && c.freeTool(allowRun) {
		out = []byte(`{"decision":"allow"}`)
	}
	return claudeAnswer(out)
}

var noAnswer = []byte("{}\n")

// claudeRoot is the project the event belongs to: where the tool writes or the session
// works. A project without SHIP files counts once SHIP has worked in it.
func (e *Engine) claudeRoot(c *claudeHook) string {
	from := []string{c.Cwd}
	if p := c.ToolInput.FilePath + c.ToolInput.NotebookPath; filepath.IsAbs(p) {
		from = []string{filepath.Dir(p), c.Cwd}
	}
	root := shipRoot("", from)
	if root == "" {
		for _, start := range from {
			for d := filepath.Clean(start); filepath.IsAbs(start); d = filepath.Dir(d) {
				if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
					real, _ := filepath.EvalSymlinks(d)
					if _, err := os.Stat(e.projectDir(localProjectID(real))); err == nil {
						return real
					}
					break
				}
				if d == filepath.Dir(d) {
					break
				}
			}
		}
		return ""
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		return real
	}
	return root
}

// claudeDecide is the answer in guard.go's words, or nil.
func (e *Engine) claudeDecide(ctx context.Context, event, root string, c *claudeHook, in *hookInput) ([]byte, error) {
	if event != "PreToolUse" {
		return e.hookDecide(ctx, event, root, in)
	}
	if strings.HasPrefix(c.ToolName, claudeReview) {
		return c.reviewerOnly(), nil
	}
	if in.ToolCall.Name == "run_command" && c.ToolName == "Bash" && looksAround(c.ToolInput.Command) {
		return nil, nil
	}
	out, err := e.hookDecide(ctx, event, root, in)
	if err != nil || out != nil || !writeTool(in.ToolCall.Name) {
		return out, err
	}
	target := c.ToolInput.FilePath + c.ToolInput.NotebookPath
	if !filepath.IsAbs(target) {
		target = filepath.Join(c.Cwd, target)
	}
	target = canonical(target)
	if rel, err := filepath.Rel(canonical(claudeFolder()), target); err == nil && filepath.IsLocal(rel) {
		return deny("SHIP: SHIP's own folder in Claude Code is protected. Only the owner changes it, with `ship connect claude`."), nil
	}
	if c.AgentType == claudeBuilder {
		return e.builderWrites(root, target)
	}
	return nil, nil
}

// builderWrites answers for a Builder's write: its part's files and its report, no others.
func (e *Engine) builderWrites(root, target string) ([]byte, error) {
	pid, err := projectIDAt(root)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return nil, err
	}
	rel = filepath.ToSlash(rel)
	for _, st := range e.projectStates(pid) {
		if Terminal(st.Status) || !st.builderOut() {
			continue
		}
		if rel == reportFile(st) || (&handle{st: st}).partMayWrite(st.lastHandout(), rel) {
			return []byte(`{"decision":"allow"}`), nil
		}
		return deny("SHIP: " + rel + " isn't one of this task's files. Write only those and the report; if the part truly needs it, say so in the report."), nil
	}
	return deny("SHIP: no part waits for a Builder. Answer \"NO FILE\" and stop."), nil
}

// reviewerOnly keeps the review server for the Reviewer.
func (c *claudeHook) reviewerOnly() []byte {
	if strings.HasPrefix(c.ToolName, claudeReview) && c.AgentType != claudeReviewer {
		return deny("SHIP: the ship_review server belongs to the ship-reviewer subagent. Start ship-reviewer with the packet message instead.")
	}
	return nil
}

// freeTool reports whether the tool is SHIP's own and needs no prompt. Those that run the
// project's commands ask, like any command, until the owner allows them.
func (c *claudeHook) freeTool(allowRun bool) bool {
	if strings.HasPrefix(c.ToolName, claudeReview) {
		return true
	}
	tool, ok := strings.CutPrefix(c.ToolName, claudeShip)
	return ok && (allowRun || tool != "ship_run" && tool != "ship_next" && tool != "ship_finish")
}

// claudeAnswer turns an answer of guard.go into Claude Code's.
func claudeAnswer(out []byte) []byte {
	var a struct {
		Decision, Reason string
		InjectSteps      []struct {
			SystemMessage struct{ SystemMessage string }
		}
	}
	if len(out) == 0 || json.Unmarshal(out, &a) != nil {
		return noAnswer
	}
	reason := assets.ClaudeWords(a.Reason)
	var v any
	switch {
	case len(a.InjectSteps) > 0:
		v = map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "UserPromptSubmit", "additionalContext": assets.ClaudeWords(a.InjectSteps[0].SystemMessage.SystemMessage)}}
	case a.Decision == "continue":
		v = map[string]string{"decision": "block", "reason": reason}
	case a.Decision == "allow" || a.Decision == "deny":
		v = map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "PreToolUse", "permissionDecision": a.Decision, "permissionDecisionReason": cmpOr(reason, "SHIP: part of its own work")}}
	default:
		return noAnswer
	}
	b, _ := json.Marshal(v)
	return append(b, '\n')
}

// ---------- commands that only look ----------

var lookCommands = map[string]*regexp.Regexp{ // command → arguments that make it more than looking
	"ls": nil, "cat": nil, "head": nil, "wc": nil, "pwd": nil, "cd": nil, "echo": nil, "which": nil, "stat": nil, "du": nil, "cut": nil, "tr": nil,
	"diff": nil, "cmp": nil, "basename": nil, "dirname": nil, "realpath": nil, "true": nil, "test": nil, "jq": nil, "grep": nil, "egrep": nil,
	"tail": regexp.MustCompile(`^(-\w*[fF]|--follow)`),
	"sort": regexp.MustCompile(`^(-\w*o|--output|--compress)`),
	"rg":   regexp.MustCompile(`^--(pre|hostname-bin)`),
	"find": regexp.MustCompile(`^-(exec|ok|delete|fprint|fls)`),
}

var (
	lookGit    = regexp.MustCompile(`^(status|log|diff|show|ls-files|ls-tree|blame|rev-parse|grep|shortlog|describe|cat-file)$`)
	gitActs    = regexp.MustCompile(`^(--output|--ext-diff|--textconv|-O|--open)`)
	reSedPrint = regexp.MustCompile(`^[\d,$ ]+p$`)
)

// looksAround reports whether a shell command only reads. What it can't tell is false.
func looksAround(cmd string) bool {
	segments, ok := shellWords(cmd)
	if !ok || len(segments) == 0 {
		return false
	}
	for _, words := range segments {
		if len(words) == 0 {
			return false
		}
		name, args := words[0], words[1:]
		if name == "git" {
			if len(args) > 2 && args[0] == "-C" {
				args = args[2:]
			}
			if len(args) == 0 || !lookGit.MatchString(args[0]) && !slices.Equal(args, []string{"branch"}) && !slices.Equal(args, []string{"branch", "--show-current"}) ||
				slices.ContainsFunc(args, gitActs.MatchString) {
				return false
			}
			continue
		}
		if name == "sed" {
			if len(args) < 2 || args[0] != "-n" || !reSedPrint.MatchString(args[1]) || slices.ContainsFunc(args[2:], func(a string) bool { return strings.HasPrefix(a, "-") }) {
				return false
			}
			continue
		}
		acts, known := lookCommands[name]
		if !known || acts != nil && slices.ContainsFunc(args, acts.MatchString) {
			return false
		}
	}
	return true
}

// shellWords splits a command line into its commands and their words. ok is false when it
// holds anything beyond plain words, quotes, pipes and lists.
func shellWords(cmd string) (segments [][]string, ok bool) {
	cmd = strings.NewReplacer("2>/dev/null", "", "2>&1", "").Replace(cmd)
	var words []string
	var word strings.Builder
	started := false
	endWord := func() {
		if started {
			words = append(words, word.String())
			word.Reset()
			started = false
		}
	}
	var quote byte
	for i := 0; i < len(cmd); i++ {
		b := cmd[i]
		switch {
		case quote == '\'' && b != '\'' || quote == '"' && !strings.ContainsRune("\"$`\\", rune(b)):
			word.WriteByte(b)
		case quote != 0 && b == quote:
			quote = 0
		case b == '\\' && i+1 < len(cmd) && cmd[i+1] != '\n':
			if quote == '"' {
				word.WriteByte(b)
			}
			i++
			word.WriteByte(cmd[i])
			started = true
		case quote != 0:
			return nil, false
		case b == '\'' || b == '"':
			quote, started = b, true
		case b == ' ' || b == '\t':
			endWord()
		case b == ';' || b == '|' || b == '&' && i+1 < len(cmd) && cmd[i+1] == '&':
			if b != ';' && i+1 < len(cmd) && cmd[i+1] == b {
				i++
			}
			endWord()
			segments, words = append(segments, words), nil
		case strings.ContainsRune("$`<>&()\n\r#{}!", rune(b)):
			return nil, false
		default:
			word.WriteByte(b)
			started = true
		}
	}
	endWord()
	if len(words) > 0 {
		segments = append(segments, words)
	}
	return segments, quote == 0
}
