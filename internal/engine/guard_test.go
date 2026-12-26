package engine

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func hookIn(t *testing.T, m map[string]any) io.Reader {
	t.Helper()
	b, _ := json.Marshal(m)
	return strings.NewReader(string(b))
}

func tool(conv, root, name string, args map[string]any, cwd string) map[string]any {
	return map[string]any{"conversationId": conv, "rootConversationId": root, "cwd": cwd, "hookEventName": "PreToolUse", "toolCall": map[string]any{"id": "c1", "name": name, "args": args}}
}

func decision(t *testing.T, out []byte) (string, string) {
	t.Helper()
	var r struct{ Decision, Reason string }
	if err := json.Unmarshal(out, &r); err != nil {
		t.Fatalf("hook output is not JSON: %q", out)
	}
	return r.Decision, r.Reason
}

func TestHookPreToolUse(t *testing.T) {
	t.Parallel()
	repo, home := shopRepo(t), t.TempDir()
	e := newEngine(t, home)
	sub := filepath.Join(repo, "sub")
	os.MkdirAll(sub, 0o755)
	// Before SHIP is used in the repo there is nothing to guard.
	if d, _ := decision(t, e.Hook(ctx, "PreToolUse", hookIn(t, tool("c", "c", "run_command", map[string]any{"CommandLine": "go test ./..."}, repo)))); d != "allow" {
		t.Fatal(d)
	}
	item := start(t, e, repo, "build", "routine")
	cases := []struct {
		name, tool string
		args       map[string]any
		want       string
	}{
		{"terminal while open", "run_command", map[string]any{"CommandLine": "go test ./..."}, "deny"},
		{"ship CLI allowed", "run_command", map[string]any{"CommandLine": "ship status"}, "allow"},
		{"ship CLI by path", "run_command", map[string]any{"CommandLine": "/home/x/.local/bin/ship handoff " + item}, "allow"},
		{"ship CLI chained", "run_command", map[string]any{"CommandLine": "ship status && go test ./..."}, "deny"},
		{"owner decide", "run_command", map[string]any{"CommandLine": "ship decide " + item + " review-accept --reason ok"}, "deny"},
		{"owner decide hidden", "run_command", map[string]any{"CommandLine": "cd /tmp; ~/.local/bin/ship  decide x waive y"}, "deny"},
		{"owner connect", "run_command", map[string]any{"CommandLine": "ship connect antigravity --undo"}, "deny"},
		{"reviewer server", "call_mcp_tool", map[string]any{"ServerName": "ship_review", "ToolName": "ship_packet", "Arguments": map[string]any{}}, "deny"},
		{"lead report", "call_mcp_tool", map[string]any{"ServerName": "ship", "ToolName": "ship_report", "Arguments": map[string]any{"packet": "pk_0123456789ABCDEFGHJK"}}, "deny"},
		{"charter write", "write_file", map[string]any{"TargetFile": filepath.Join(repo, ".ship", "charter.json")}, "deny"},
		{"charter relative", "edit_file", map[string]any{"Path": ".ship/charter.json"}, "deny"},
		{"hooks file", "write_file", map[string]any{"TargetFile": filepath.Join(repo, ".agents", "hooks.json")}, "deny"},
		{"store", "write_file", map[string]any{"TargetFile": filepath.Join(home, "projects", "x")}, "deny"},
		{"ordinary write", "write_file", map[string]any{"TargetFile": filepath.Join(repo, "price.go")}, "allow"},
		{"read charter", "read_file", map[string]any{"Path": filepath.Join(repo, ".ship", "charter.json")}, "allow"},
		{"mcp", "call_mcp_tool", map[string]any{"ServerName": "ship", "ToolName": "ship_status", "Arguments": map[string]any{}}, "allow"},
	}
	for _, c := range cases {
		d, why := decision(t, e.Hook(ctx, "PreToolUse", hookIn(t, tool("c", "c", c.tool, c.args, sub))))
		if d != c.want {
			t.Errorf("%s: got %s (%s), want %s", c.name, d, why, c.want)
		}
		if d == "deny" && !strings.Contains(why, "SHIP") {
			t.Errorf("%s: deny without a reason", c.name)
		}
	}
	// Symlinked path to the charter is still protected.
	os.Symlink(filepath.Join(repo, ".ship"), filepath.Join(repo, "alias"))
	if d, _ := decision(t, e.Hook(ctx, "PreToolUse", hookIn(t, tool("c", "c", "write_file", map[string]any{"TargetFile": filepath.Join(repo, "alias", "charter.json")}, repo)))); d != "deny" {
		t.Fatal("symlink alias of the charter must be protected")
	}
	// Once the item is finished the terminal is allowed again.
	New(home, "user").Decide(ctx, item, "cancel", "", "done")
	if d, _ := decision(t, e.Hook(ctx, "PreToolUse", hookIn(t, tool("c", "c", "run_command", map[string]any{"CommandLine": "go test ./..."}, repo)))); d != "allow" {
		t.Fatal("no open item: terminal allowed")
	}
}

func TestHookFailsOpenAndReportsDegraded(t *testing.T) {
	repo, home := shopRepo(t), t.TempDir()
	e := newEngine(t, home)
	start(t, e, repo, "build", "routine")
	writeHooks(t, repo)
	if st := e.GuardStatus(repo); !strings.Contains(st, "INSTALLED") {
		t.Fatalf("installed, never fired: %s", st)
	}
	e.Hook(ctx, "PreInvocation", hookIn(t, map[string]any{"conversationId": "a", "cwd": repo}))
	if st := e.GuardStatus(repo); !strings.HasPrefix(st, "Guard: ON") {
		t.Fatalf("%s", st)
	}
	write(t, repo, ".agents/hooks.json", `{"ship_guard_m2":{"enabled":false}}`)
	if st := e.GuardStatus(repo); !strings.HasPrefix(st, "Guard: OFF") {
		t.Fatal(st)
	}
	writeHooks(t, repo)
	// Garbage, oversized and never-closed input: allow, never block or hang.
	for _, in := range []io.Reader{strings.NewReader("not json"), strings.NewReader(strings.Repeat("x", hookInputLimit+10))} {
		if d, _ := decision(t, e.Hook(ctx, "PreToolUse", in)); d != "allow" {
			t.Fatal(d)
		}
	}
	pr, pw := io.Pipe()
	defer pw.Close()
	t0 := time.Now()
	if d, _ := decision(t, e.Hook(ctx, "PreToolUse", pr)); d != "allow" || time.Since(t0) > 3*time.Second {
		t.Fatalf("open stdin: %s after %s", d, time.Since(t0))
	}
	// A broken project file inside a SHIP workspace degrades the guard.
	os.WriteFile(filepath.Join(repo, ".ship", "project.json"), []byte("{"), 0o644)
	if d, _ := decision(t, e.Hook(ctx, "PreToolUse", hookIn(t, tool("c", "c", "run_command", map[string]any{"CommandLine": "x"}, repo)))); d != "allow" {
		t.Fatal(d)
	}
	if st := e.GuardStatus(repo); !strings.Contains(st, "DEGRADED") {
		t.Fatalf("%s", st)
	}
	if st := New(home, "lead").GuardStatus(t.TempDir()); !strings.Contains(st, "OFF") {
		t.Fatal(st)
	}
}

func writeHooks(t *testing.T, repo string) {
	write(t, repo, ".agents/hooks.json", `{"ship_guard_m2":{"enabled":true,"PreToolUse":[{"matcher":"*","hooks":[{"command":"ship hook PreToolUse"}]}]}}`)
}

func TestHookPreInvocationOncePerConversation(t *testing.T) {
	t.Parallel()
	repo, home := shopRepo(t), t.TempDir()
	e := newEngine(t, home)
	in := func(conv, root string) []byte {
		return e.Hook(ctx, "PreInvocation", hookIn(t, map[string]any{"conversationId": conv, "rootConversationId": root, "cwd": repo}))
	}
	if string(in("a", "a")) != "{}\n" {
		t.Fatal("no open item: nothing injected")
	}
	item := start(t, e, repo, "build", "routine")
	out := string(in("a", "a"))
	if !strings.Contains(out, item) || !strings.Contains(out, "injectSteps") {
		t.Fatalf("%s", out)
	}
	if string(in("a", "a")) != "{}\n" || string(in("sub", "a")) != "{}\n" {
		t.Fatal("inject once per conversation, never into subagents")
	}
}

func TestHookStopNudgesOnce(t *testing.T) {
	t.Parallel()
	repo, home := shopRepo(t), t.TempDir()
	e := newEngine(t, home)
	item := start(t, e, repo, "build", "routine")
	stop := func(conv string, cont bool) string {
		d, _ := decision(t, e.Hook(ctx, "Stop", hookIn(t, map[string]any{"conversationId": conv, "rootConversationId": conv, "cwd": repo, "continuationActive": cont, "terminationReason": "NO_TOOL_CALL"})))
		return d
	}
	call := func(conv, toolName string) {
		e.Hook(ctx, "PreToolUse", hookIn(t, tool(conv, conv, "call_mcp_tool", map[string]any{"ServerName": "ship", "ToolName": toolName, "Arguments": map[string]any{"item": item}}, repo)))
	}
	if stop("x", false) != "stop" {
		t.Fatal("a conversation that never used SHIP is left alone")
	}
	call("a", "ship_run")
	if stop("a", false) != "continue" {
		t.Fatal("stopping after a run without finish or handoff: one nudge")
	}
	if stop("a", true) != "stop" {
		t.Fatal("never twice (continuationActive)")
	}
	call("a", "ship_handoff")
	if stop("a", false) != "stop" {
		t.Fatal("after a handoff the stop is fine")
	}
}

// SHIP tells the Lead to show the plan and end the turn; its own hook must not keep it going.
func TestHookLetsASpecLeadAskTheOwner(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	stop := func(toolName, item string) (string, string) {
		e.Hook(ctx, "PreToolUse", hookIn(t, tool("a", "a", "call_mcp_tool", map[string]any{"ServerName": "ship", "ToolName": toolName, "Arguments": map[string]any{"item": item}}, repo)))
		return decision(t, e.Hook(ctx, "Stop", hookIn(t, map[string]any{"conversationId": "a", "rootConversationId": "a", "cwd": repo, "terminationReason": "NO_TOOL_CALL"})))
	}
	if d, why := stop("ship_record", item); d != "stop" {
		t.Fatalf("the plan waits for the owner's yes: %s %s", d, why)
	}
	if r, _, err := e.Finish(ctx, FinishInput{Item: planned(t, e, repo, true)}); err == nil && r.Status != StAnswered {
		t.Fatal(r)
	}
	part, _ := startPartItem(t, e, repo)
	if d, why := stop("ship_next", ""); d != "continue" || !strings.Contains(why, "ship_next") || strings.Contains(why, "ship_finish") {
		t.Fatalf("a part is open: %s %s", d, why)
	}
	h, _ := e.open(part, true, false)
	if err := h.append("conduct_step", "", ConductStep{Step: 1, Action: "ask"}); err != nil {
		t.Fatal(err)
	}
	if d, why := stop("ship_next", ""); d != "stop" {
		t.Fatalf("ship_next said to ask the owner: %s %s", d, why)
	}
}

func TestHookRecordsReviewerProvenance(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	pk := requestReview(t, e, item, "")
	// A hooked conversation (the Lead or a default subagent) cannot submit the report.
	out := e.Hook(ctx, "PreToolUse", hookIn(t, tool("sub-1", "lead-1", "call_mcp_tool", map[string]any{"ServerName": "ship", "ToolName": "ship_report", "Arguments": map[string]any{"packet": pk}}, repo)))
	if d, why := decision(t, out); d != "deny" || !strings.Contains(why, "Review SHIP packet "+pk) {
		t.Fatalf("hooked report: %s %s", d, why)
	}
	// The denied call never ran, so it says nothing about who sent the real report.
	if _, err := reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "x"}); err != nil {
		t.Fatal(err)
	}
	h, _ := e.open(item, false, false)
	if p := h.st.reportFor(pk).Provenance; strings.Contains(p, "hooked") {
		t.Fatalf("a denied call was taken as the report's source: %q", p)
	}

	// A missing hook event cannot prove who submitted the report.
	e2, item2, repo2 := provenStandard(t, "standard")
	os.MkdirAll(filepath.Join(repo2, ".agents"), 0o755)
	os.WriteFile(filepath.Join(repo2, ".agents", "hooks.json"), []byte(`{"ship_guard_m2":{"enabled":true}}`), 0o644)
	e2.Hook(ctx, "PreToolUse", hookIn(t, tool("lead-2", "lead-2", "read_file", map[string]any{"Path": "x"}, repo2)))
	pk2 := requestReview(t, e2, item2, "")
	if _, err := reviewer(e2).Report(ctx, ReportInput{Packet: pk2, Verdict: "pass", Summary: "x"}); err != nil {
		t.Fatal(err)
	}
	h2, _ := e2.open(item2, false, false)
	if p := h2.st.reportFor(pk2).Provenance; !strings.Contains(p, "unconfirmed") {
		t.Fatalf("provenance with guard on %q", p)
	}
}
