package engine

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// claudeCall is a tool call as Claude Code's hook reports it; agent is the subagent's type.
func claudeCall(agent, name string, input map[string]any, cwd string) map[string]any {
	m := map[string]any{"session_id": "s1", "cwd": cwd, "hook_event_name": "PreToolUse", "tool_name": name, "tool_input": input, "tool_use_id": "t1"}
	if agent != "" {
		m["agent_id"], m["agent_type"] = "a1", agent
	}
	return m
}

func (e *Engine) claudeSays(t *testing.T, event string, in map[string]any, allowRun bool) (decision, text string) {
	t.Helper()
	var r struct {
		Decision, Reason   string
		HookSpecificOutput struct {
			HookEventName, PermissionDecision, PermissionDecisionReason, AdditionalContext string
		}
	}
	out := e.HookClaude(ctx, event, hookIn(t, in), allowRun)
	if err := json.Unmarshal(out, &r); err != nil {
		t.Fatalf("not JSON: %q", out)
	}
	h := r.HookSpecificOutput
	if h.HookEventName != "" && h.HookEventName != event {
		t.Fatalf("%s answered for %s", event, h.HookEventName)
	}
	return r.Decision + h.PermissionDecision, r.Reason + h.PermissionDecisionReason + h.AdditionalContext
}

func TestClaudeGuardTools(t *testing.T) {
	t.Parallel()
	repo, home := shopRepo(t), t.TempDir()
	e := newEngine(t, home)
	bash := func(c string) map[string]any { return map[string]any{"command": c} }
	file := func(p string) map[string]any { return map[string]any{"file_path": p, "content": "x"} }
	if d, _ := e.claudeSays(t, "PreToolUse", claudeCall("", "Bash", bash("go test ./..."), repo), false); d != "" {
		t.Fatal("before SHIP works here there is nothing to guard:", d)
	}
	if d, _ := e.claudeSays(t, "PreToolUse", claudeCall("", claudeShip+"ship_start", nil, repo), false); d != "allow" {
		t.Fatal("ship_start asks:", d)
	}
	start(t, e, repo, "build", "routine")
	for _, c := range []struct {
		agent, tool string
		in          map[string]any
		run         bool
		want        string
	}{
		{"", "Bash", bash("go test ./..."), false, "deny"},
		{"", "Bash", bash("git status --short && git diff | head -50"), false, ""},
		{"", "Bash", bash("ship decide x review-accept --reason ok"), false, "deny"},
		{"", "Bash", bash("cat a; ship connect claude"), false, "deny"},
		{"", "Bash", bash("ship status"), false, ""},
		{"", "Write", file(filepath.Join(repo, "price.go")), false, ""},
		{"", "Write", file(filepath.Join(repo, ".ship", "charter.json")), false, "deny"},
		{"", "Edit", file(filepath.Join(home, "projects", "x")), false, "deny"},
		{"", claudeShip + "ship_record", nil, false, "allow"},
		{"", claudeShip + "ship_run", nil, false, ""},
		{"", claudeShip + "ship_finish", nil, false, ""},
		{"", claudeShip + "ship_run", nil, true, "allow"},
		{"", claudeReview + "ship_packet", nil, true, "deny"},
		{"general-purpose", claudeReview + "ship_report", nil, true, "deny"},
		{claudeReviewer, claudeReview + "ship_report", nil, false, "allow"},
		{claudeBuilder, "Write", file(filepath.Join(repo, "price.go")), false, "deny"},
		{"", "Read", file(filepath.Join(repo, ".ship", "charter.json")), false, ""},
	} {
		d, why := e.claudeSays(t, "PreToolUse", claudeCall(c.agent, c.tool, c.in, repo), c.run)
		if d != c.want {
			t.Errorf("%s %s %v: %q (%s), want %q", c.agent, c.tool, c.in, d, why, c.want)
		}
		if d == "deny" && !strings.HasPrefix(why, "SHIP") {
			t.Errorf("%s: no reason: %q", c.tool, why)
		}
	}
	if out := string(e.HookClaude(ctx, "PreToolUse", strings.NewReader("{"), true)); out != "{}\n" {
		t.Fatalf("broken input: %q", out)
	}
}

func TestClaudeGuardBuilder(t *testing.T) {
	t.Parallel()
	f := newConduct(t, autoCharter, true, twoParts())
	path, _ := f.handed(t, f.next(t, NextInput{}))
	dir := filepath.Dir(path)
	for file, want := range map[string]string{
		"a.txt": "allow", dir + "/P1-report.md": "allow", "b.txt": "deny", dir + "/P1-task.md": "deny", "../x": "deny", ".ship/charter.json": "deny",
	} {
		if d, why := f.e.claudeSays(t, "PreToolUse", claudeCall(claudeBuilder, "Write", map[string]any{"file_path": filepath.Join(f.repo, file)}, f.repo), false); d != want {
			t.Errorf("%s: %q (%s), want %s", file, d, why, want)
		}
	}
}

func TestClaudeGuardPromptAndStop(t *testing.T) {
	t.Parallel()
	repo := shopRepo(t)
	e := newEngine(t, t.TempDir())
	start(t, e, repo, "build", "routine")
	prompt := func(p string) string {
		_, text := e.claudeSays(t, "UserPromptSubmit", map[string]any{"session_id": "s1", "cwd": repo, "prompt": p}, false)
		return text
	}
	if s := prompt("<task-notification><task-id>x</task-id></task-notification>"); s != "" {
		t.Fatal("a finished subagent is no prompt:", s)
	}
	if s := prompt("hello"); !strings.Contains(s, "is open in this workspace") || !strings.Contains(s, "/ship:ship continue") {
		t.Fatal("no note:", s)
	}
	if s := prompt("hello again"); s != "" {
		t.Fatal("the note comes once:", s)
	}
	stop := map[string]any{"session_id": "s1", "cwd": repo}
	if d, _ := e.claudeSays(t, "Stop", stop, false); d != "" {
		t.Fatal("this conversation did no SHIP work:", d)
	}
	e.claudeSays(t, "PreToolUse", claudeCall("", claudeShip+"ship_run", nil, repo), false)
	stop["background_tasks"] = []map[string]string{{"id": "a1", "type": "subagent", "status": "running"}}
	if d, _ := e.claudeSays(t, "Stop", stop, false); d != "" {
		t.Fatal("waiting for a Builder is no end:", d)
	}
	delete(stop, "background_tasks")
	if d, why := e.claudeSays(t, "Stop", stop, false); d != "block" || !strings.Contains(why, "ship_finish") {
		t.Fatal(d, why)
	}
	stop["stop_hook_active"] = true
	if d, _ := e.claudeSays(t, "Stop", stop, false); d != "" {
		t.Fatal("asked twice")
	}
}

func TestLooksAround(t *testing.T) {
	for cmd, want := range map[string]bool{
		"ls -la src && cat package.json":                      true,
		`grep -rn "foo|bar" src | head -20`:                   true,
		"git -C /r log --oneline -5; git diff HEAD~1 -- a.go": true,
		"sed -n '1,80p' a.go":                                 true,
		"find . -name '*.go' 2>/dev/null | wc -l":             true,
		"":                        false,
		"npm test":                false,
		"cat a > b":               false,
		"ls $(rm x)":              false,
		`echo "$(rm x)"`:          false,
		"ls & rm x":               false,
		"ls\nrm x":                false,
		"find . -delete":          false,
		"find . -exec rm {} +":    false,
		"git diff --output=x":     false,
		"git branch -D x":         false,
		"git -c core.pager=x log": false,
		"git checkout .":          false,
		"sed -i s/a/b/ f":         false,
		"sed -n 'w x' f":          false,
		"sort -o a b":             false,
		"rg --pre sh x":           false,
		"tail -f log":             false,
		"X=1 ls":                  false,
		"cat 'a":                  false,
	} {
		if got := looksAround(cmd); got != want {
			t.Errorf("looksAround(%q) = %v", cmd, got)
		}
	}
}
