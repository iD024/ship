package connect

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pluginFiles(binary string, allowRun bool) map[string][]byte {
	run := ""
	if allowRun {
		run = " --allow-run"
	}
	return map[string][]byte{"skills/ship/SKILL.md": []byte("skill"), "hooks/hooks.json": []byte(binary + run)}
}

// claudeUser is an owner's folder with Claude Code's settings and, with old, an earlier
// skill folder named ship.
func claudeUser(t *testing.T, old bool) (root string, c func() *Claude) {
	t.Helper()
	root = t.TempDir()
	putFile(t, filepath.Join(root, ".claude", "settings.json"), "{\n  \"model\": \"x\", \"n\": 1.0,\n  \"hooks\": {\"a\": \"b && c\"}\n}\n")
	if old {
		putFile(t, filepath.Join(root, ".claude", "skills", "ship", "SKILL.md"), "mine")
	}
	return root, func() *Claude {
		return &Claude{Home: filepath.Join(root, "store"), Dir: filepath.Join(root, ".claude"), Link: filepath.Join(root, "bin", "ship"), Version: "1", Binary: []byte("engine"), Short: true}
	}
}

// owned is what the owner has outside SHIP's store.
func owned(t *testing.T, root string) map[string]string {
	t.Helper()
	all := tree(t, root)
	maps.DeleteFunc(all, func(p, _ string) bool { return strings.HasPrefix(p, "store") || p == "bin" || p == ".claude/skills" })
	return all
}

func TestClaudeInstallAndUndo(t *testing.T) {
	for _, old := range []bool{false, true} {
		root, c := claudeUser(t, old)
		before := tree(t, root)
		dry := c()
		dry.Dry = true
		if acts, err := dry.Install(pluginFiles); err != nil || len(acts) < 4 {
			t.Fatalf("dry run: %v, %v", acts, err)
		}
		if after := tree(t, root); !maps.Equal(after, before) {
			t.Fatalf("a dry run changed something:\n%v\n%v", before, after)
		}
		before = owned(t, root)
		for range 2 { // connecting again changes nothing the undo needs
			if acts, err := c().Install(pluginFiles); err != nil {
				t.Fatal(acts, err)
			}
		}
		m, err := LoadClaude(filepath.Join(root, "store"))
		if err != nil || m == nil {
			t.Fatal(m, err)
		}
		if s := got(t, filepath.Join(m.Dir, "hooks", "hooks.json")); s != m.Pinned {
			t.Fatalf("the folder doesn't name the pinned binary: %s", s)
		}
		if s := got(t, filepath.Join(root, "bin", "ship")); s != "engine" {
			t.Fatal("no ship command")
		}
		if s := got(t, filepath.Join(root, ".claude", "settings.json")); strings.Count(s, shortSetting) != 1 || !strings.Contains(s, `"n": 1.0`) {
			t.Fatalf("settings:\n%s", s)
		}
		if acts, err := c().Undo(); err != nil {
			t.Fatal(acts, err)
		}
		if after := owned(t, root); !maps.Equal(after, before) {
			t.Fatalf("the undo left:\n%v\nwant\n%v", after, before)
		}
		if _, err := c().Undo(); err == nil {
			t.Fatal("a second undo has nothing to do")
		}
	}
}

func TestClaudeInterruptedAtEveryStep(t *testing.T) {
	for _, undo := range []bool{false, true} {
		for n := 1; ; n++ {
			root, c := claudeUser(t, true)
			before := owned(t, root)
			if undo {
				if _, err := c().Install(pluginFiles); err != nil {
					t.Fatal(err)
				}
			}
			restore := failAt(n)
			var err error
			if undo {
				_, err = c().Undo()
			} else {
				_, err = c().Install(pluginFiles)
			}
			restore()
			if err == nil {
				if n < 4 {
					t.Fatalf("only %d steps", n-1)
				}
				break
			}
			if !undo && n%2 == 0 { // finish the install first in every other case
				if _, err := c().Install(pluginFiles); err != nil {
					t.Fatalf("step %d: %v", n, err)
				}
			}
			if acts, err := c().Undo(); err != nil {
				t.Fatalf("step %d: %v %v", n, acts, err)
			}
			if after := owned(t, root); !maps.Equal(after, before) {
				t.Fatalf("undo %v, step %d:\n%v\nwant\n%v", undo, n, after, before)
			}
		}
	}
}

func TestClaudeKeepsWhatTheOwnerEdited(t *testing.T) {
	root, c := claudeUser(t, false)
	if _, err := c().Install(pluginFiles); err != nil {
		t.Fatal(err)
	}
	skill := filepath.Join(root, ".claude", "skills", "ship", "skills", "ship", "SKILL.md")
	for i, step := range []func() ([]string, error){func() ([]string, error) { return c().Install(pluginFiles) }, func() ([]string, error) { return c().Undo() }} {
		putFile(t, skill, "edited")
		if _, err := step(); err != nil {
			t.Fatal(err)
		}
		kept, _ := filepath.Glob(filepath.Join(root, "store", "connect-backups", "*", "claude-skills-ship", "skills", "ship", "SKILL.md"))
		if len(kept) != i+1 || got(t, kept[i]) != "edited" {
			t.Fatalf("step %d lost the edit: %v", i, kept)
		}
	}
}

func TestClaudeLeavesAForeignShipCommand(t *testing.T) {
	root, c := claudeUser(t, false)
	link := filepath.Join(root, "bin", "ship")
	os.MkdirAll(filepath.Dir(link), 0o755)
	os.Symlink("/elsewhere/ship", link)
	if _, err := c().Install(pluginFiles); err != nil {
		t.Fatal(err)
	}
	if _, err := c().Undo(); err != nil {
		t.Fatal(err)
	}
	if to, _ := os.Readlink(link); to != "/elsewhere/ship" {
		t.Fatalf("the ship command now points to %q", to)
	}
}

func TestClaudeBesideAntigravity(t *testing.T) {
	root, c := claudeUser(t, false)
	home, link := filepath.Join(root, "store"), filepath.Join(root, "bin", "ship")
	cfg := filepath.Join(root, ".gemini", "config")
	same := filepath.Join(home, "bin", "ship-1-"+digest([]byte("engine"))[:8])
	both := func() {
		t.Helper()
		if _, err := connect(cfg, home, same, []byte("skill"), false, false, []byte("engine"), link); err != nil {
			t.Fatal(err)
		}
		if _, err := c().Install(pluginFiles); err != nil {
			t.Fatal(err)
		}
	}
	both()
	if _, err := Undo(home); err != nil {
		t.Fatal(err)
	}
	if got(t, link) != "engine" {
		t.Fatal("Claude Code lost its binary or the ship command with Antigravity's undo")
	}
	if _, err := c().Undo(); err != nil {
		t.Fatal(err)
	}
	if exists(link) || exists(same) {
		t.Fatal("the last undo left the binary or the ship command")
	}
	both()
	if _, err := c().Undo(); err != nil {
		t.Fatal(err)
	}
	if got(t, link) != "engine" {
		t.Fatal("Antigravity lost its binary with Claude Code's undo")
	}
}

func TestCleanOldVersionsKeepsClaudesBinary(t *testing.T) {
	root, c := claudeUser(t, false)
	home := filepath.Join(root, "store")
	if _, err := c().Install(pluginFiles); err != nil {
		t.Fatal(err)
	}
	out, err := OldVersions{Home: home, Dry: true}.Clean()
	if err != nil || !strings.Contains(out, "Claude Code runs it") {
		t.Fatal(out, err)
	}
}
