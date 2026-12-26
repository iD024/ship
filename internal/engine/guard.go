package engine

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iD024/ship/internal/fsx"
)

// Host guard: `ship hook <event>` answers Antigravity hook events.
//
// Hooks are a second line of enforcement, never the authority: Antigravity lets a tool
// call through when a hook crashes, times out or prints something it doesn't
// understand (verified on agy 1.5.29, docs/history/m2-probes.md). Every rule below is also
// enforced, or made visible, by the engine's own gates. The hook therefore always
// exits 0, answers quickly, reads at most 1 MiB of input within 2 s, and on any
// internal problem answers "allow" and records the error so briefings can say the
// guard is DEGRADED.
//
// Rules in a SHIP workspace (project file or workspace hooks):
//   - PreToolUse run_command while an item is open: deny, pointing to ship_run
//     (a plain `ship …` CLI command is allowed: it is the documented fallback).
//     `ship decide` and `ship connect` are owner commands: denied in every agent
//     terminal, item open or not.
//   - PreToolUse writes to SHIP's protected files (.ship/charter.json,
//     .ship/project.json, .ship/standards.md, .agents/hooks.json, the reviewer role
//     file, or anything in the SHIP store): deny.
//   - PreToolUse call_mcp_tool for ship_*: recorded with the calling conversation.
//     ship_report is denied: on Antigravity (probed on agy 1.5.29, CLI and App)
//     workspace hooks fire in the Lead and in default subagents but not in a subagent
//     with inheritCustomizations: false, which is how ship-reviewer is declared. So a
//     hooked conversation is never the independent Reviewer, the dedicated server
//     supplies its own role. Missing hook events cannot establish identity.
//   - PreInvocation: once per conversation, a one-line note that an item is open.
//   - Stop: at most one continuation, only in a conversation that used SHIP and whose
//     last SHIP call was neither ship_finish nor ship_handoff; never when an earlier
//     Stop hook already continued (continuationActive).

const (
	hookInputLimit = 1 << 20
	hookReadWait   = 2 * time.Second
	guardFresh     = 30 * time.Minute
)

type hookInput struct {
	ConversationID     string   `json:"conversationId"`
	RootConversationID string   `json:"rootConversationId"`
	HookEventName      string   `json:"hookEventName"`
	Cwd                string   `json:"cwd"`
	WorkspacePaths     []string `json:"workspacePaths"`
	LastUserInput      string   `json:"lastUserInput"`
	TranscriptPath     string   `json:"transcriptPath"`
	ToolCall           struct {
		ID   string          `json:"id"`
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"toolCall"`
	InvocationNum      int    `json:"invocationNum"`
	ContinuationActive bool   `json:"continuationActive"`
	FullyIdle          *bool  `json:"fullyIdle"`
	TerminationReason  string `json:"terminationReason"`
	LastMessage        string `json:"-"` // what the agent wrote last, where the host says it
}

// Heartbeat is the per-workspace record of hook activity.
type Heartbeat struct {
	Root      string    `json:"root"`
	Last      time.Time `json:"last"`
	LastEvent string    `json:"last_event"`
	Events    int       `json:"events"`
	LastError string    `json:"last_error,omitempty"`
	ErrorAt   time.Time `json:"error_at,omitempty"`
	Denied    int       `json:"denied"`
}

func (e *Engine) hooksDir() string { return filepath.Join(e.Home, "hooks") }

func rootKey(root string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(root)))
	return hex.EncodeToString(sum[:8])
}

// readHookInput reads stdin with a size cap and a deadline; a host that keeps stdin
// open never blocks the hook (the M0 guard waited 30 s on exactly that).
func readHookInput(r io.Reader) ([]byte, error) {
	type res struct {
		b   []byte
		err error
	}
	ch := make(chan res, 1)
	go func() {
		b, err := io.ReadAll(io.LimitReader(bufio.NewReader(r), hookInputLimit+1))
		ch <- res{b, err}
	}()
	select {
	case x := <-ch:
		if len(x.b) > hookInputLimit {
			return nil, errors.New("hook input over 1 MiB")
		}
		return x.b, x.err
	case <-time.After(hookReadWait):
		return nil, errors.New("hook input not closed within 2 s")
	}
}

// Hook answers one hook event. It never returns an error: problems become "allow"
// plus a recorded error.
func (e *Engine) Hook(ctx context.Context, event string, stdin io.Reader) []byte {
	allow := hookDefault(event)
	raw, err := readHookInput(stdin)
	var in hookInput
	if err == nil {
		err = json.Unmarshal(raw, &in)
	}
	root := ""
	if err == nil {
		root = shipRoot(in.Cwd, in.WorkspacePaths)
		if root == "" {
			root = upward(in.Cwd, in.WorkspacePaths, filepath.Join(".agents", "hooks.json"))
		}
		if resolved, err := filepath.EvalSymlinks(root); root != "" && err == nil {
			root = resolved
		}
	}
	if root == "" {
		if err != nil {
			e.beat("", event, err, false)
		}
		return allow
	}
	started := e.Now()
	out, herr := e.hookDecide(ctx, event, root, &in)
	e.beat(root, event, herr, bytes.Contains(out, []byte(`"decision":"deny"`)))
	e.traceHook(root, event, &in, out, herr, e.Now().Sub(started)) // never changes the decision
	if pid, err := projectIDAt(root); err == nil {
		e.meter(pid, root, event, &in) // never changes the decision
	}
	if herr != nil || out == nil {
		return allow
	}
	return out
}

func hookDefault(event string) []byte {
	switch event {
	case "PreToolUse":
		return []byte(`{"decision":"allow"}` + "\n")
	case "Stop":
		return []byte(`{"decision":"stop"}` + "\n")
	}
	return []byte("{}\n")
}

// shipRoot finds the nearest directory with .ship/project.json above the agent's
// working directory or a workspace path, without calling git.
func shipRoot(cwd string, ws []string) string {
	return upward(cwd, ws, filepath.Join(".ship", "project.json"))
}

// upward finds the nearest directory holding the regular file rel, above cwd or a
// workspace path.
func upward(cwd string, ws []string, rel string) string {
	for _, start := range append([]string{cwd}, ws...) {
		if start == "" || !filepath.IsAbs(start) {
			continue
		}
		for d := filepath.Clean(start); ; d = filepath.Dir(d) {
			if fi, err := os.Stat(filepath.Join(d, rel)); err == nil && fi.Mode().IsRegular() {
				return d
			}
			if d == filepath.Dir(d) {
				break
			}
		}
	}
	return ""
}

func (e *Engine) hookDecide(ctx context.Context, event, root string, in *hookInput) ([]byte, error) {
	pid, err := projectIDAt(root)
	if err != nil {
		return nil, err
	}
	switch event {
	case "PreToolUse":
		return e.preToolUse(pid, root, in)
	case "PreInvocation":
		return e.preInvocation(pid, in)
	case "Stop":
		return e.stopHook(pid, in)
	}
	return nil, nil
}

func projectIDAt(root string) (string, error) {
	b, err := os.ReadFile(filepath.Join(root, ".ship", "project.json"))
	if errors.Is(err, os.ErrNotExist) {
		return localProjectID(root), nil
	}
	if err != nil {
		return "", err
	}
	var p projectFile
	if json.Unmarshal(b, &p) != nil || p.ID == "" || p.ID == "." || strings.ContainsAny(p.ID, "*?[]\\") || filepath.Base(p.ID) != p.ID || !filepath.IsLocal(p.ID) {
		return "", errors.New("invalid .ship/project.json")
	}
	return p.ID, nil
}

// openItems lists the project's non-terminal items, newest first.
func (e *Engine) openItems(pid string) []ItemSummary {
	items, _ := e.ListItems(pid)
	var out []ItemSummary
	for _, it := range items {
		if !Terminal(it.Status) {
			out = append(out, it)
		}
	}
	return out
}

func deny(reason string) []byte {
	b, _ := json.Marshal(map[string]string{"decision": "deny", "reason": reason})
	return append(b, '\n')
}

var (
	reShipCLI      = regexp.MustCompile(`^\s*(?:\S*/)?ship(?:\s|$)`)
	reShipOwnerCLI = regexp.MustCompile(`(?:^|[\s;&|(` + "`" + `])(?:\S*/)?ship\s+(decide|connect)\b`)
)

func (e *Engine) preToolUse(pid, root string, in *hookInput) ([]byte, error) {
	name := in.ToolCall.Name
	var args map[string]any
	_ = json.Unmarshal(in.ToolCall.Args, &args)
	if name == "call_mcp_tool" {
		if srv, _ := args["ServerName"].(string); srv == "ship_review" {
			return deny("SHIP: the ship_review server belongs to the isolated ship-reviewer subagent. Invoke ship-reviewer with the packet message instead."), nil
		}
		if srv, _ := args["ServerName"].(string); srv == "ship" {
			tool, _ := args["ToolName"].(string)
			e.recordShipCall(pid, in, tool, in.ToolCall.Args, tool == "ship_report")
			if e.noteAccept(in) {
				return deny("SHIP: only the Lead's own conversation can pass on the owner's acceptance of a review."), nil
			}
			if tool == "ship_report" {
				// Hooks fire in the Lead and in default subagents, not in the isolated
				// ship-reviewer (inheritCustomizations: false), so a report seen here
				// came from a conversation that is not the independent Reviewer.
				return deny("SHIP: reviews are submitted by the isolated ship-reviewer subagent, not by this conversation. Invoke the ship-reviewer subagent with only \"Review SHIP packet " + rePacketRef.FindString(string(in.ToolCall.Args)) + "\" and wait for its message; or ask the owner to accept the work in review."), nil
			}
		}
		return nil, nil
	}
	if writeTool(name) {
		if it := e.readOnlyItem(pid, in); it != nil && !(it.SpecRole == "intake" && intakeWritesOnlyPlanFiles(root, in.Cwd, args)) {
			return deny("SHIP: this conversation is working on a read-only item. Start a separate Build or Debug item for edits."), nil
		}
		for _, base := range []string{root, in.Cwd} {
			if p := e.protectedTarget(root, base, args); p != "" {
				return deny("SHIP: " + p + " is protected. Only the owner may change it."), nil
			}
		}
	}
	if name == "run_command" {
		cmd, _ := args["CommandLine"].(string)
		if m := reShipOwnerCLI.FindStringSubmatch(cmd); m != nil {
			return deny("SHIP: `ship " + m[1] + "` is the owner's command. Agents never run it; ask the owner to run it in their own terminal."), nil
		}
		if reShipCLI.MatchString(cmd) && !strings.ContainsAny(cmd, ";&|`$<>\n") {
			return nil, nil
		}
		if open := e.openItems(pid); len(open) > 0 {
			return deny(fmt.Sprintf("SHIP item %s is open in this workspace. Run builds, tests and scripts with ship_run (terminal results don't count as proof and can hang). To look around, use the file tools or ship_run(purpose=explore).", open[0].Item)), nil
		}
	}
	return nil, nil
}

var protectedRel = []string{".ship/charter.json", ".ship/project.json", ".ship/standards.md", ".agents/hooks.json", ".agents/agents/ship-reviewer.md"}

func writeTool(name string) bool {
	switch name {
	case "write_file", "edit_file", "write_to_file", "replace_file_content", "multi_replace_file_content", "delete_file", "move_file", "rename_file", "create_file":
		return true
	}
	return false
}

// Resolve the longest existing ancestor, including a symlink to the store
// above a new directory that has not been created yet.
func canonical(path string) string {
	path, _ = filepath.Abs(path)
	suffix := ""
	for {
		if real, err := filepath.EvalSymlinks(path); err == nil {
			return filepath.Join(real, suffix)
		}
		if path == filepath.Dir(path) {
			return filepath.Join(path, suffix)
		}
		suffix = filepath.Join(filepath.Base(path), suffix)
		path = filepath.Dir(path)
	}
}

func (e *Engine) protectedTarget(root, base string, args map[string]any) string {
	home := canonical(e.Home)
	var inspect func(any) string
	inspect = func(value any) string {
		switch v := value.(type) {
		case []any:
			for _, entry := range v {
				if found := inspect(entry); found != "" {
					return found
				}
			}
		case map[string]any:
			for key, entry := range v {
				path, ok := entry.(string)
				if !ok {
					if found := inspect(entry); found != "" {
						return found
					}
					continue
				}
				switch strings.ToLower(strings.ReplaceAll(key, "_", "")) {
				case "path", "file", "filepath", "targetfile", "targetpath", "absolutepath", "filename", "sourcepath", "destinationpath", "destination", "newpath", "oldpath":
				default:
					continue
				}
				if path == "" {
					continue
				}
				if !filepath.IsAbs(path) {
					path = filepath.Join(base, path)
				}
				path = canonical(path)
				if path == home || strings.HasPrefix(path, home+string(filepath.Separator)) {
					return "the SHIP store"
				}
				for _, rel := range protectedRel {
					if path == canonical(filepath.Join(root, rel)) {
						return rel
					}
				}
			}
		}
		return ""
	}
	return inspect(args)
}

// intakeWritesOnlyPlanFiles reports whether every path a write tool targets is a plan file
// (docs/ship/<name>.json) an intake may write.
func intakeWritesOnlyPlanFiles(root, cwd string, args map[string]any) bool {
	var paths []string
	var walk func(any)
	walk = func(value any) {
		switch v := value.(type) {
		case []any:
			for _, x := range v {
				walk(x)
			}
		case map[string]any:
			for key, x := range v {
				if s, ok := x.(string); ok {
					switch strings.ToLower(strings.ReplaceAll(key, "_", "")) {
					case "path", "file", "filepath", "targetfile", "targetpath", "absolutepath", "filename", "sourcepath", "destinationpath", "destination", "newpath", "oldpath":
						paths = append(paths, s)
					}
					continue
				}
				walk(x)
			}
		}
	}
	walk(args)
	if len(paths) == 0 {
		return false
	}
	for _, p := range paths {
		if !filepath.IsAbs(p) && cwd != "" {
			p = filepath.Join(cwd, p)
		}
		if !intakeWritablePath(root, p) {
			return false
		}
	}
	return true
}

// readOnlyItem is the open read-only item the conversation is working on, or nil.
func (e *Engine) readOnlyItem(pid string, in *hookInput) *ItemSummary {
	calls := e.shipCalls(pid)
	for i := len(calls) - 1; i >= 0; i-- {
		c := calls[i]
		if c.Denied || c.Conversation == "" || (c.Conversation != in.ConversationID && c.Conversation != in.RootConversationID) {
			continue
		}
		if c.Item == "" && c.Tool != "ship_start" {
			continue
		}
		for _, it := range e.openItems(pid) {
			if c.Item != "" && c.Item != it.Item {
				continue
			}
			if c.Mode != "" && c.Mode != it.Mode {
				continue
			}
			if readOnly(it.Mode) {
				it := it
				return &it
			}
			return nil
		}
		return nil
	}
	return nil
}

// shipCall is one ship_* MCP call seen by the hook.
type shipCall struct {
	Item         string    `json:"item,omitempty"`
	Mode         string    `json:"mode,omitempty"`
	TS           time.Time `json:"ts"`
	Conversation string    `json:"conversation"`
	Root         string    `json:"root_conversation"`
	Tool         string    `json:"tool"`
	Packet       string    `json:"packet,omitempty"`
	Denied       bool      `json:"denied,omitempty"` // the hook refused it: it never ran
}

var rePacketRef = regexp.MustCompile(`pk_[0-9A-Z]{20}`)

func (e *Engine) callsPath(pid string) string {
	return filepath.Join(e.projectDir(pid), "hook-calls.jsonl")
}

func (e *Engine) recordShipCall(pid string, in *hookInput, tool string, raw json.RawMessage, denied bool) {
	var args struct {
		Arguments struct{ Item, Mode, Packet string }
	}
	_ = json.Unmarshal(raw, &args)
	c := shipCall{TS: e.Now().UTC(), Conversation: clip(in.ConversationID, 128), Root: clip(in.RootConversationID, 128), Tool: clip(tool, 64), Packet: rePacketRef.FindString(args.Arguments.Packet), Denied: denied}
	if strings.HasPrefix(args.Arguments.Item, "it_") {
		c.Item = clip(args.Arguments.Item, 64)
	}
	if tool == "ship_start" && Modes[args.Arguments.Mode] {
		c.Mode = args.Arguments.Mode
	}
	lock, err := fsx.LockFile(e.callsPath(pid) + ".lock")
	if err != nil {
		return
	}
	defer lock.Unlock()
	calls := append(e.shipCalls(pid), c)
	if len(calls) > 512 {
		calls = calls[len(calls)-512:]
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, call := range calls {
		_ = enc.Encode(call)
	}
	_ = fsx.WriteFileAtomic(e.callsPath(pid), buf.Bytes(), 0600)
}

func (e *Engine) shipCalls(pid string) []shipCall {
	var out []shipCall
	for _, c := range e.shipCallsAll(pid) {
		if e.Now().Sub(c.TS) < 7*24*time.Hour {
			out = append(out, c)
		}
	}
	return out
}

// reportProvenance says which conversation submitted a packet's report, as the hooks
// saw it. guardOn means the workspace hooks are installed and seen firing.
func (e *Engine) reportProvenance(pid, packet string, guardOn bool) string {
	calls := e.shipCalls(pid)
	for i := len(calls) - 1; i >= 0; i-- {
		c := calls[i]
		if c.Tool != "ship_report" || c.Packet != packet || c.Denied {
			continue
		}
		if c.Conversation != "" && c.Root != "" && c.Conversation != c.Root {
			return "hooked subagent conversation " + shortID(c.Conversation) + " (not the isolated reviewer; the guard's deny failed open)"
		}
		return "the Lead's own conversation (the guard's deny failed open)"
	}
	if guardOn {
		return "unconfirmed (guard active, no matching report observed)"
	}
	return "not observed (guard not on)"
}

func (e *Engine) preInvocation(pid string, in *hookInput) ([]byte, error) {
	if in.ConversationID == "" || in.RootConversationID != "" && in.RootConversationID != in.ConversationID {
		return nil, nil // subagents get their own instructions
	}
	open := e.openItems(pid)
	if len(open) == 0 || slices.ContainsFunc(e.shipCalls(pid), func(c shipCall) bool { return c.Conversation == in.ConversationID }) {
		return nil, nil // a conversation that works with SHIP knows
	}
	dir := filepath.Join(e.hooksDir(), "notified")
	if err := fsx.MkdirPrivate(dir); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, en := range entries {
		if fi, err := en.Info(); err == nil && fi.Mode().IsRegular() && e.Now().Sub(fi.ModTime()) > 7*24*time.Hour {
			_ = os.Remove(filepath.Join(dir, en.Name()))
		}
	}
	it := open[0]
	for _, o := range open {
		if o.Status != StReadyForReview { // prefer an item the Lead can act on
			it = o
			break
		}
	}
	msg := fmt.Sprintf("SHIP: item %s (%s/%s, %s) is open in this workspace: %s. For work on it use /ship continue (ship_start continue=true); run commands with ship_run, not the terminal.", it.Item, it.Mode, it.Risk, it.Status, clip(it.Request, 120))
	if it.Status == StReadyForReview {
		// The Lead can't finish an item that waits for the owner; pointing it at
		// /ship continue only invites a duplicate.
		msg = fmt.Sprintf("SHIP: item %s (%s/%s) is waiting for the owner's review: %s. Only the owner can close it (`ship status %s` shows how); mention it once if the user's request is about the same thing. Run commands with ship_run during /ship work, not the terminal.", it.Item, it.Mode, it.Risk, clip(it.Request, 120), it.Item)
	}
	// Inject again only when the note changes (another item, a new status), so an
	// unchanged note costs nothing after the first turn of a conversation.
	sum := sha256.Sum256([]byte(msg))
	digest := hex.EncodeToString(sum[:8])
	marker := filepath.Join(dir, rootKey(pid+"-"+in.ConversationID))
	if prev, err := os.ReadFile(marker); err == nil && (len(prev) == 0 || string(prev) == digest) {
		// An empty marker was written by 0.2.6, which notified once per conversation.
		return nil, nil
	}
	if err := fsx.WriteFileAtomic(marker, []byte(digest), 0o600); err != nil {
		return nil, err
	}
	b, _ := json.Marshal(map[string]any{"injectSteps": []any{map[string]any{"systemMessage": map[string]any{"systemMessage": msg}}}})
	return append(b, '\n'), nil
}

func (e *Engine) stopHook(pid string, in *hookInput) ([]byte, error) {
	if in.ContinuationActive || in.TerminationReason != "" && in.TerminationReason != "NO_TOOL_CALL" {
		return nil, nil
	}
	if in.RootConversationID != "" && in.RootConversationID != in.ConversationID {
		return nil, nil
	}
	var last *shipCall
	calls := e.shipCalls(pid)
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].Conversation == in.ConversationID {
			last = &calls[i]
			break
		}
	}
	open := e.openItems(pid)
	if last == nil || len(open) == 0 {
		return nil, nil
	}
	it := open[max(0, slices.IndexFunc(open, func(o ItemSummary) bool { return o.Item == last.Item }))]
	if it.asks || it.waits {
		return nil, nil // SHIP itself said to end the turn here, or to wait for its subagent
	}
	if it.SpecRole == "part" && asksOwner(in) {
		return nil, nil
	}
	switch last.Tool {
	case "ship_finish", "ship_handoff", "ship_status", "ship_start", "ship_doctor", "ship_review_request":
		return nil, nil
	}
	reason := "SHIP check before you stop: if you are telling the user the work is done, call ship_finish first and report its result. If you are stopping at a checkpoint, end with the item id and the next step from ship_status. Then stop."
	if it.SpecRole == "part" {
		reason = "SHIP check before you stop: the build of the spec isn't over. Call ship_next and do what it says. If you wait for the owner's answer, end with your question."
	}
	b, _ := json.Marshal(map[string]string{"decision": "continue", "reason": reason})
	return append(b, '\n'), nil
}

// asksOwner reports whether the agent's last message ends with a question.
func asksOwner(in *hookInput) bool {
	said := in.LastMessage
	if said == "" {
		msgs, _ := conversation(in.TranscriptPath)
		if len(msgs) == 0 || !msgs[len(msgs)-1].Agent {
			return false
		}
		said = msgs[len(msgs)-1].Words
	}
	said = strings.TrimSpace(said)
	return strings.Contains(said[max(0, len(said)-400):], "?")
}

// beat records hook activity for a workspace; errors make the guard DEGRADED.
func (e *Engine) beat(root, event string, herr error, denied bool) {
	if err := fsx.MkdirPrivate(e.hooksDir()); err != nil {
		return
	}
	key := "unknown"
	if root != "" {
		key = rootKey(root)
	}
	path := filepath.Join(e.hooksDir(), key+".json")
	lock, err := fsx.LockFile(path + ".lock")
	if err != nil {
		return
	}
	defer lock.Unlock()
	var hb Heartbeat
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &hb)
	}
	hb.Root, hb.Last, hb.LastEvent = root, e.Now().UTC(), event
	hb.Events++
	if denied {
		hb.Denied++
	}
	if herr != nil {
		hb.LastError, hb.ErrorAt = clip(herr.Error(), 300), hb.Last
	}
	b, _ := json.Marshal(hb)
	_ = fsx.WriteFileAtomic(path, b, 0o600)
}

// GuardStatus describes host enforcement for a workspace: OFF (no SHIP hooks
// installed), INSTALLED (not seen firing recently), ON, or DEGRADED (recent errors).
func (e *Engine) GuardStatus(root string) string {
	b, err := os.ReadFile(filepath.Join(root, ".agents", "hooks.json"))
	var hooks map[string]struct{ Enabled bool }
	if e.Host != HostClaude && (err != nil || json.Unmarshal(b, &hooks) != nil || !hooks["ship_guard_m2"].Enabled) {
		return "Guard: OFF (checked mode: the engine enforces its gates through ship_* tools; nothing stops terminal use). Run every build/test command with ship_run, never in the terminal."
	}
	var hb Heartbeat
	if b, err := os.ReadFile(filepath.Join(e.hooksDir(), rootKey(root)+".json")); err == nil {
		_ = json.Unmarshal(b, &hb)
	}
	now := e.Now()
	switch {
	case !hb.ErrorAt.IsZero() && now.Sub(hb.ErrorAt) < guardFresh:
		return "Guard: DEGRADED (a SHIP hook failed " + now.Sub(hb.ErrorAt).Round(time.Minute).String() + " ago: " + clip(hb.LastError, 120) + "; failed hooks let tool calls through). The engine's gates still decide. Use ship_run for every command."
	case hb.Last.IsZero() || now.Sub(hb.Last) > guardFresh:
		return "Guard: INSTALLED but not seen firing recently (hooks may not run on this surface). The engine's gates still decide. Use ship_run for every command."
	}
	return "Guard: ON (workspace hooks: terminal commands are refused while an item is open, SHIP's protected files can't be written; hooks fail open, so the engine's gates still decide). Use ship_run for every command."
}
