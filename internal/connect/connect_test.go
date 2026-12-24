package connect

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// wire connects an already installed binary: everything InstallAntigravity does except
// copying the binary and the PATH link.
func wire(cfgDir, home, pinned string, skill []byte, dry, allowMCP bool) ([]string, error) {
	return connect(cfgDir, home, pinned, skill, dry, allowMCP, nil, "")
}

func TestConnectAndUndo(t *testing.T) {
	root, home, legacy := t.TempDir(), t.TempDir(), t.TempDir()
	cfg := filepath.Join(root, "config")
	os.MkdirAll(filepath.Join(root, "antigravity-cli"), 0o755)
	settings := `{"model":"m","permissions":{"allow":["command(git)"]}}`
	os.WriteFile(filepath.Join(root, "antigravity-cli", "settings.json"), []byte(settings), 0o644)
	os.WriteFile(filepath.Join(legacy, "SKILL.md"), []byte("old"), 0o644)
	os.MkdirAll(filepath.Join(cfg, "skills"), 0o755)
	os.Symlink(legacy, filepath.Join(cfg, "skills", "ship"))
	// An old copy that also declares "name: ship" would shadow the new skill.
	shadow := filepath.Join(cfg, "skills", "ship.backup.2026")
	os.MkdirAll(shadow, 0o755)
	os.WriteFile(filepath.Join(shadow, "SKILL.md"), []byte("---\nname: ship\ndescription: old\n---\n"), 0o644)
	other := filepath.Join(cfg, "skills", "graphify")
	os.MkdirAll(other, 0o755)
	os.WriteFile(filepath.Join(other, "SKILL.md"), []byte("---\nname: graphify\n---\n"), 0o644)
	mcp := `{"mcpServers":{"other":{"command":"x"}}}`
	hooks := `{"ship_guard":{"enabled":true,"Stop":[{"command":"python3 ` + cfg + `/skills/ship/hooks/stop.py"}]},"rtk_compression":{"enabled":true,"PreToolUse":[{"hooks":[{"command":"python3 ` + cfg + `/skills/ship/hooks/rtk_tool_interceptor.py"}]}]}}`
	os.WriteFile(filepath.Join(cfg, "mcp_config.json"), []byte(mcp), 0o644)
	os.WriteFile(filepath.Join(cfg, "hooks.json"), []byte(hooks), 0o644)

	if _, err := wire(cfg, home, "/pinned/ship", []byte("new skill"), true, true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(cfg, "mcp_config.json")); string(b) != mcp {
		t.Fatal("dry run changed files")
	}
	if _, err := wire(cfg, home, "/pinned/ship", []byte("new skill"), false, true); err != nil {
		t.Fatal(err)
	}
	// Connecting twice must keep the original backups.
	if _, err := wire(cfg, home, "/pinned/ship2", []byte("new skill 2"), false, true); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.ReadFile(filepath.Join(root, "antigravity-cli", "settings.json")); strings.Count(string(st), "mcp(ship/*)") != 1 || !strings.Contains(string(st), "command(git)") {
		t.Fatalf("settings = %s", st)
	}
	b, _ := os.ReadFile(filepath.Join(cfg, "mcp_config.json"))
	if !strings.Contains(string(b), `"/pinned/ship2"`) || !strings.Contains(string(b), `"other"`) {
		t.Fatalf("mcp = %s", b)
	}
	if s, _ := os.ReadFile(filepath.Join(cfg, "skills", "ship", "SKILL.md")); string(s) != "new skill 2" {
		t.Fatal("skill not installed")
	}
	if s, _ := os.ReadFile(filepath.Join(legacy, "SKILL.md")); string(s) != "old" {
		t.Fatal("legacy skill touched")
	}
	if _, err := os.Stat(shadow); !os.IsNotExist(err) {
		t.Fatal("a second skill named ship must be moved out of skills/")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("unrelated skills must stay")
	}
	h, _ := os.ReadFile(filepath.Join(cfg, "hooks.json"))
	if !strings.Contains(string(h), `"enabled": false`) || !strings.Contains(string(h), legacy+"/hooks/rtk_tool_interceptor.py") {
		t.Fatalf("hooks = %s", h)
	}
	if _, err := Undo(home); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(cfg, "mcp_config.json")); string(b) != mcp {
		t.Fatal("undo did not restore mcp config")
	}
	if l, _ := os.Readlink(filepath.Join(cfg, "skills", "ship")); l != legacy {
		t.Fatalf("undo did not restore the skill link: %q", l)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "antigravity-cli", "settings.json")); string(b) != settings {
		t.Fatal("undo did not restore settings")
	}
	if b, _ := os.ReadFile(filepath.Join(cfg, "hooks.json")); string(b) != hooks {
		t.Fatal("undo did not restore hooks")
	}
	if b, _ := os.ReadFile(filepath.Join(shadow, "SKILL.md")); !strings.Contains(string(b), "name: ship") {
		t.Fatal("undo did not restore the shadowing skill")
	}
}

func TestFreshConnectUndo(t *testing.T) {
	cfg, home := t.TempDir(), t.TempDir()
	for _, version := range []string{"v1", "v2"} {
		if _, err := wire(cfg, home, "/fixture", []byte(version), false, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Undo(home); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"mcp_config.json", "hooks.json", "skills/ship"} {
		if _, err := os.Lstat(filepath.Join(cfg, path)); !os.IsNotExist(err) {
			t.Errorf("undo left %s", path)
		}
	}
}

func TestPartialConnectCanRecover(t *testing.T) {
	cfg, home := t.TempDir(), t.TempDir()
	original := []byte(`{"existing":true}`)
	config := filepath.Join(cfg, "mcp_config.json")
	if err := os.WriteFile(config, original, 0600); err != nil {
		t.Fatal(err)
	}
	obstacle := filepath.Join(cfg, "skills")
	if err := os.WriteFile(obstacle, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := wire(cfg, home, "/fixture", []byte("skill"), false, false); err == nil {
		t.Fatal("expected failed connection")
	}
	if err := os.Remove(obstacle); err != nil {
		t.Fatal(err)
	}
	if _, err := wire(cfg, home, "/fixture", []byte("skill"), false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := Undo(home); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(config); err != nil || string(b) != string(original) {
		t.Fatalf("original lost: %q %v", b, err)
	}
}

func TestInstallRecoveryWithPriorLink(t *testing.T) {
	user, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", user)
	link := filepath.Join(user, ".local", "bin", "ship")
	if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("original", link); err != nil {
		t.Fatal(err)
	}
	hooks := filepath.Join(user, ".gemini", "config", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(hooks), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hooks, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallAntigravity(home, "fixture", []byte("skill"), false, false); err == nil {
		t.Fatal("expected malformed hooks error")
	}
	pinned, err := os.Readlink(link)
	if err != nil || pinned == "original" {
		t.Fatal("expected partially installed binary", err)
	}
	if _, err := Undo(home); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(link); err != nil || got != "original" {
		t.Fatal(got, err)
	}
	if _, err := os.Stat(pinned); !os.IsNotExist(err) {
		t.Fatal("created binary left behind")
	}
	if got, err := os.ReadFile(hooks); err != nil || string(got) != "broken" {
		t.Fatal("unexpected hook change")
	}
}

func TestUndoRefusesUserFileWithoutChangingAnything(t *testing.T) {
	cfg, home := t.TempDir(), t.TempDir()
	skill := filepath.Join(cfg, "skills", "ship")
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := wire(cfg, home, "/fixture", []byte("new"), false, false); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(skill, "user-file")
	if err := os.WriteFile(extra, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := tree(t, cfg)
	if _, err := Undo(home); err == nil || !strings.Contains(err.Error(), "user-file") {
		t.Fatalf("undo must refuse to discard a user file: %v", err)
	}
	if after := tree(t, cfg); !maps.Equal(before, after) {
		t.Fatalf("a refused undo changed files:\n%v\n%v", before, after)
	}
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	if _, err := Undo(home); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(skill, "SKILL.md")); err != nil || string(got) != "original" {
		t.Fatal("original skill lost")
	}
}

// fixtureConfig builds a realistic Antigravity configuration in a temporary home.
func fixtureConfig(t *testing.T) (root, cfg, link string) {
	t.Helper()
	root = t.TempDir()
	cfg = filepath.Join(root, "config")
	legacy := filepath.Join(root, "legacy-ship")
	files := map[string]string{
		"antigravity-cli/settings.json":        `{"permissions":{"allow":["command(git)"]}}`,
		"legacy-ship/SKILL.md":                 "---\nname: ship\n---\nold",
		"config/skills/ship.backup.1/SKILL.md": "---\nname: ship\n---\nshadow",
		"config/skills/graphify/SKILL.md":      "---\nname: graphify\n---\n",
		"config/mcp_config.json":               `{"mcpServers":{"other":{"command":"x"}}}`,
		"config/hooks.json":                    `{"ship_guard":{"enabled":true,"Stop":[{"command":"python3 ` + cfg + `/skills/ship/hooks/stop.py"}]}}`,
	}
	for p, c := range files {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(legacy, filepath.Join(cfg, "skills", "ship")); err != nil {
		t.Fatal(err)
	}
	link = filepath.Join(root, "bin", "ship")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/previous/ship", link); err != nil {
		t.Fatal(err)
	}
	return root, cfg, link
}

// tree records every path under root: file contents, link targets and directories.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		switch {
		case fi.Mode()&os.ModeSymlink != 0:
			target, _ := os.Readlink(p)
			out[rel] = "-> " + target
		case fi.IsDir():
			out[rel] = "dir"
		default:
			b, _ := os.ReadFile(p)
			out[rel] = string(b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func failAt(n int) func() {
	calls := 0
	mutate = func(desc string) error {
		calls++
		if calls == n {
			return errors.New("simulated interruption before " + desc)
		}
		return nil
	}
	return func() { mutate = func(string) error { return nil } }
}

func install(root, cfg, home, link, skill string) error {
	_, err := connect(cfg, home, filepath.Join(home, "bin", "ship-"+skill), []byte(skill), false, true, []byte("binary "+skill), link)
	return err
}

// An installation interrupted before any one of its changes can be either retried or
// undone, and undo always returns every file to its original state.
func TestInstallInterruptedAtEveryStep(t *testing.T) {
	for _, retry := range []bool{false, true} {
		for n := 1; ; n++ {
			root, cfg, link := fixtureConfig(t)
			home := t.TempDir()
			original := tree(t, root)
			restore := failAt(n)
			err := install(root, cfg, home, link, "v1")
			restore()
			if err == nil {
				if n < 5 {
					t.Fatalf("only %d mutation points", n)
				}
				break
			}
			if retry {
				if err := install(root, cfg, home, link, "v1"); err != nil {
					t.Fatalf("retry after interruption %d: %v", n, err)
				}
				if s, _ := os.ReadFile(filepath.Join(cfg, "skills", "ship", "SKILL.md")); string(s) != "v1" {
					t.Fatalf("retry after interruption %d did not install the skill", n)
				}
			}
			if _, err := Undo(home); err != nil {
				t.Fatalf("undo after interruption %d (retry %v): %v", n, retry, err)
			}
			if got := tree(t, root); !maps.Equal(original, got) {
				t.Fatalf("interruption %d (retry %v): not restored\nwant %v\ngot  %v", n, retry, original, got)
			}
			if bins, _ := os.ReadDir(filepath.Join(home, "bin")); len(bins) > 0 {
				t.Fatalf("interruption %d (retry %v): installed binary left behind", n, retry)
			}
		}
	}
}

// An undo interrupted before any one of its changes finishes when run again, and a
// reconnect is refused until it does.
func TestUndoInterruptedAtEveryStep(t *testing.T) {
	for n := 1; ; n++ {
		root, cfg, link := fixtureConfig(t)
		home := t.TempDir()
		original := tree(t, root)
		if err := install(root, cfg, home, link, "v1"); err != nil {
			t.Fatal(err)
		}
		if err := install(root, cfg, home, link, "v2"); err != nil {
			t.Fatal(err)
		}
		restore := failAt(n)
		_, err := Undo(home)
		restore()
		if err == nil {
			if n < 5 {
				t.Fatalf("only %d undo steps", n)
			}
			break
		}
		if err := install(root, cfg, home, link, "v3"); err == nil || !strings.Contains(err.Error(), "undo") {
			t.Fatalf("reconnect over an interrupted undo: %v", err)
		}
		if _, err := Undo(home); err != nil {
			t.Fatalf("retry undo after interruption %d: %v", n, err)
		}
		if got := tree(t, root); !maps.Equal(original, got) {
			t.Fatalf("interruption %d: not restored\nwant %v\ngot  %v", n, original, got)
		}
	}
}

// Configuration edits the owner makes after installing (or between reconnects) survive
// undo; only SHIP's own entries are removed.
func TestUndoKeepsLaterConfigEdits(t *testing.T) {
	for _, reconnect := range []bool{false, true} {
		root, cfg, link := fixtureConfig(t)
		home := t.TempDir()
		if err := install(root, cfg, home, link, "v1"); err != nil {
			t.Fatal(err)
		}
		mcpPath := filepath.Join(cfg, "mcp_config.json")
		var m map[string]any
		b, _ := os.ReadFile(mcpPath)
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		m["mcpServers"].(map[string]any)["added"] = map[string]any{"command": "y"}
		b, _ = json.Marshal(m)
		if err := os.WriteFile(mcpPath, b, 0o644); err != nil {
			t.Fatal(err)
		}
		settings := filepath.Join(root, "antigravity-cli", "settings.json")
		if err := os.WriteFile(settings, []byte(`{"model":"later","permissions":{"allow":["command(git)","mcp(ship/*)"]}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if reconnect {
			if err := install(root, cfg, home, link, "v2"); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := Undo(home); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(mcpPath)
		if !strings.Contains(string(got), `"added"`) || !strings.Contains(string(got), `"other"`) || strings.Contains(string(got), `"ship"`) {
			t.Fatalf("reconnect %v: mcp config = %s", reconnect, got)
		}
		st, _ := os.ReadFile(settings)
		if !strings.Contains(string(st), "later") || strings.Contains(string(st), "mcp(ship/*)") || !strings.Contains(string(st), "command(git)") {
			t.Fatalf("reconnect %v: settings = %s", reconnect, st)
		}
		if l, _ := os.Readlink(link); l != "/previous/ship" {
			t.Fatalf("link = %q", l)
		}
	}
}

// An edited file SHIP cannot merge stops the undo before anything changes.
func TestUndoRefusesEditedHooks(t *testing.T) {
	root, cfg, link := fixtureConfig(t)
	home := t.TempDir()
	if err := install(root, cfg, home, link, "v1"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "hooks.json"), []byte(`{"mine":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	before := tree(t, root)
	if _, err := Undo(home); err == nil || !strings.Contains(err.Error(), "hooks.json") {
		t.Fatalf("undo overwrote an edited hooks file: %v", err)
	}
	if after := tree(t, root); !maps.Equal(before, after) {
		t.Fatal("a refused undo changed files")
	}
	if err := install(root, cfg, home, link, "v1"); err != nil {
		t.Fatalf("a refused undo must leave the install usable: %v", err)
	}
}

// Manifests written by the original M1 installer have no journal; undo restores their
// backups the way M1 did.
func TestUndoLegacyManifest(t *testing.T) {
	cfg, home := t.TempDir(), t.TempDir()
	mcpPath := filepath.Join(cfg, "mcp_config.json")
	backup := filepath.Join(home, "connect-backups", "old", "mcp_config.json")
	if err := os.MkdirAll(filepath.Dir(backup), 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(backup, []byte(`{"original":true}`), 0o600)
	os.WriteFile(mcpPath, []byte(`{"installed":true}`), 0o644)
	legacy := `{"when":"2026-12-11T00:00:00Z","pinned":"/p","backup_dir":"` + filepath.Dir(backup) + `","backups":{"` + mcpPath + `":"` + backup + `"},"moved_skill":"","legacy_target":"","skill_dir":"` + filepath.Join(cfg, "skills", "ship") + `"}`
	if err := os.WriteFile(filepath.Join(home, "connect-manifest.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Undo(home); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(mcpPath); string(b) != `{"original":true}` {
		t.Fatalf("legacy undo: %s", b)
	}
}

// A legacy global ship-critic or ship-reviewer subagent would compete with the
// project's ship-reviewer: connect moves it aside and undo puts it back.
func TestConnectMovesLegacyAgentsAside(t *testing.T) {
	root, cfg, link := fixtureConfig(t)
	home := t.TempDir()
	agents := filepath.Join(cfg, "agents")
	os.MkdirAll(filepath.Join(agents, "ship-reviewer"), 0o755)
	os.WriteFile(filepath.Join(agents, "ship-critic.md"), []byte("---\nname: ship-critic\n---\n"), 0o644)
	os.WriteFile(filepath.Join(agents, "ship-reviewer", "agent.md"), []byte("---\nname: ship-reviewer\n---\n"), 0o644)
	os.WriteFile(filepath.Join(agents, "helper.md"), []byte("---\nname: helper\n---\n"), 0o644)
	original := tree(t, root)
	if err := install(root, cfg, home, link, "v1"); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"ship-critic.md", "ship-reviewer"} {
		if _, err := os.Lstat(filepath.Join(agents, gone)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s still in place", gone)
		}
	}
	if _, err := os.Stat(filepath.Join(agents, "helper.md")); err != nil {
		t.Fatal("unrelated agent moved")
	}
	if _, err := Undo(home); err != nil {
		t.Fatal(err)
	}
	if got := tree(t, root); !maps.Equal(original, got) {
		t.Fatalf("not restored\nwant %v\ngot  %v", original, got)
	}
}
