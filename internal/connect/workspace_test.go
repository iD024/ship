package connect

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/iD024/ship/assets"
)

const testBinary = "/home/u/.local/share/ship/bin/ship-0.2.0-abcd1234"

var testRole = []byte("---\nname: ship-reviewer\n---\nreview\n")

// rv wraps one reviewer template as the role list.
func rv(tmpl []byte) []Role { return []Role{{Name: "ship-reviewer", Tmpl: tmpl}} }

func readGroups(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	g := map[string]any{}
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

// A fresh repository gets both files; a rerun changes nothing; undo leaves the
// repository exactly as it was, created directories included.
func TestWorkspaceFreshInstallAndUndo(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n"), 0o644)
	original := tree(t, root)

	acts, err := Workspace(home, root, testBinary, rv(testRole), true, false)
	if err != nil || len(acts) != 2 {
		t.Fatalf("dry run: %v %v", acts, err)
	}
	if !maps.Equal(original, tree(t, root)) {
		t.Fatal("dry run changed the repository")
	}
	if _, err := Workspace(home, root, testBinary, rv(testRole), false, false); err != nil {
		t.Fatal(err)
	}
	g := readGroups(t, filepath.Join(root, ".agents", "hooks.json"))
	guard, _ := json.Marshal(g[GuardGroup])
	for _, want := range []string{testBinary + " hook PreToolUse", testBinary + " hook PreInvocation", testBinary + " hook Stop", `"enabled":true`} {
		if !strings.Contains(string(guard), want) {
			t.Fatalf("guard group lacks %q: %s", want, guard)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(root, ".agents", "agents", "ship-reviewer.md")); string(b) != string(testRole) {
		t.Fatalf("role file: %q", b)
	}
	acts, err = Workspace(home, root, testBinary, rv(testRole), false, false)
	if err != nil || len(acts) != 1 || acts[0] != "already up to date" {
		t.Fatalf("rerun: %v %v", acts, err)
	}
	if _, err := Workspace(home, root, "", nil, false, true); err != nil {
		t.Fatal(err)
	}
	if got := tree(t, root); !maps.Equal(original, got) {
		t.Fatalf("not restored\nwant %v\ngot  %v", original, got)
	}
	if acts, _ := Workspace(home, root, "", nil, false, true); !strings.HasPrefix(acts[0], "nothing to undo") {
		t.Fatalf("second undo: %v", acts)
	}
}

// Other hook groups survive install and undo, and edits made to them after SHIP
// installed are kept by undo.
func TestWorkspaceKeepsOtherHookGroups(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	hooks := filepath.Join(root, ".agents", "hooks.json")
	os.MkdirAll(filepath.Dir(hooks), 0o755)
	orig := `{"mine":{"enabled":true,"Stop":[{"type":"command","command":"echo hi"}]}}`
	os.WriteFile(hooks, []byte(orig), 0o644)

	if _, err := Workspace(home, root, testBinary, rv(testRole), false, false); err != nil {
		t.Fatal(err)
	}
	if g := readGroups(t, hooks); g["mine"] == nil || g[GuardGroup] == nil {
		t.Fatalf("groups after install: %v", g)
	}
	// Unchanged since SHIP wrote it: undo restores the original bytes.
	if _, err := Workspace(home, root, "", nil, false, true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(hooks); string(b) != orig {
		t.Fatalf("not restored: %s", b)
	}

	// Edited afterwards: undo removes only SHIP's group.
	if _, err := Workspace(home, root, testBinary, rv(testRole), false, false); err != nil {
		t.Fatal(err)
	}
	g := readGroups(t, hooks)
	g["later"] = map[string]any{"enabled": false}
	os.WriteFile(hooks, marshal(g), 0o644)
	acts, err := Workspace(home, root, "", nil, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(acts, "\n"), "keeping later edits") {
		t.Fatalf("acts: %v", acts)
	}
	g = readGroups(t, hooks)
	if g[GuardGroup] != nil || g["mine"] == nil || g["later"] == nil {
		t.Fatalf("groups after undo: %v", g)
	}
}

// SHIP never overwrites or deletes a role file it did not write, and an undo that
// would discard an edited role file changes nothing.
func TestWorkspaceProtectsUserFiles(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	role := filepath.Join(root, ".agents", "agents", "ship-reviewer.md")
	os.MkdirAll(filepath.Dir(role), 0o755)
	os.WriteFile(role, []byte("someone else's reviewer"), 0o644)
	if _, err := Workspace(home, root, testBinary, rv(testRole), false, false); err == nil || !strings.Contains(err.Error(), "not written by SHIP") {
		t.Fatalf("foreign role file: %v", err)
	}
	if b, _ := os.ReadFile(role); string(b) != "someone else's reviewer" {
		t.Fatal("foreign role file changed")
	}
	os.Remove(role)
	if _, err := Workspace(home, root, testBinary, rv(testRole), false, false); err != nil {
		t.Fatal(err)
	}
	// An upgrade of SHIP's own role file is allowed.
	if _, err := Workspace(home, root, testBinary, rv([]byte("v2 role")), false, false); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(role, []byte("v2 role, edited by hand"), 0o644)
	before := tree(t, root)
	if _, err := Workspace(home, root, "", nil, false, true); err == nil || !strings.Contains(err.Error(), "edited") {
		t.Fatalf("undo over edited role: %v", err)
	}
	if !maps.Equal(before, tree(t, root)) {
		t.Fatal("refused undo changed files")
	}

	bad := t.TempDir()
	os.MkdirAll(filepath.Join(bad, ".agents"), 0o755)
	os.WriteFile(filepath.Join(bad, ".agents", "hooks.json"), []byte("{not json"), 0o644)
	if _, err := Workspace(home, bad, testBinary, rv(testRole), false, false); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("invalid hooks.json: %v", err)
	}
	if _, err := Workspace(home, t.TempDir(), "", rv(testRole), false, false); err == nil || !strings.Contains(err.Error(), "install SHIP first") {
		t.Fatalf("no pinned binary: %v", err)
	}
}

// An install interrupted before any change can be retried or undone, and undo
// restores the repository; an interrupted undo finishes when run again.
func TestWorkspaceInterruptedAtEveryStep(t *testing.T) {
	for _, retry := range []bool{false, true} {
		for n := 1; ; n++ {
			root, home := t.TempDir(), t.TempDir()
			os.MkdirAll(filepath.Join(root, ".agents"), 0o755)
			os.WriteFile(filepath.Join(root, ".agents", "hooks.json"), []byte(`{"mine":{"enabled":true}}`), 0o644)
			original := tree(t, root)
			restore := failAt(n)
			_, err := Workspace(home, root, testBinary, rv(testRole), false, false)
			restore()
			if err == nil {
				if n < 3 {
					t.Fatalf("only %d mutation points", n)
				}
				break
			}
			if retry {
				if _, err := Workspace(home, root, testBinary, rv(testRole), false, false); err != nil {
					t.Fatalf("retry after %d: %v", n, err)
				}
			}
			if _, err := Workspace(home, root, "", nil, false, true); err != nil {
				t.Fatalf("undo after %d (retry %v): %v", n, retry, err)
			}
			got := tree(t, root)
			if b, _ := os.ReadFile(filepath.Join(root, ".agents", "hooks.json")); readGroupsBytes(b)["mine"] == nil {
				t.Fatalf("interruption %d: lost the user's group", n)
			}
			delete(got, filepath.Join(".agents", "hooks.json"))
			delete(original, filepath.Join(".agents", "hooks.json"))
			if !maps.Equal(original, got) {
				t.Fatalf("interruption %d (retry %v): not restored\nwant %v\ngot  %v", n, retry, original, got)
			}
		}
	}
	for n := 1; ; n++ {
		root, home := t.TempDir(), t.TempDir()
		original := tree(t, root)
		if _, err := Workspace(home, root, testBinary, rv(testRole), false, false); err != nil {
			t.Fatal(err)
		}
		restore := failAt(n)
		_, err := Workspace(home, root, "", nil, false, true)
		restore()
		if err == nil {
			break
		}
		if _, err := Workspace(home, root, testBinary, rv(testRole), false, false); err == nil || !strings.Contains(err.Error(), "interrupted") {
			t.Fatalf("reinstall during interrupted undo %d: %v", n, err)
		}
		if _, err := Workspace(home, root, "", nil, false, true); err != nil {
			t.Fatalf("undo rerun after %d: %v", n, err)
		}
		if got := tree(t, root); !maps.Equal(original, got) {
			t.Fatalf("undo interruption %d: not restored\nwant %v\ngot  %v", n, original, got)
		}
	}
}

func readGroupsBytes(b []byte) map[string]any {
	g := map[string]any{}
	json.Unmarshal(b, &g)
	return g
}

// The role file runs the pinned binary as its own reviewer server on this store, and a
// reinstall finds every opted-in repository.
func TestWorkspaceRendersReviewerServer(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	tmpl := assets.Reviewer
	if _, err := Workspace(home, root, testBinary, rv(tmpl), false, false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(root, ".agents", "agents", "ship-reviewer.md"))
	want := "command: \"" + testBinary + "\"\n    args:\n      - mcp\n      - --role\n      - reviewer\n      - --home\n      - \"" + home + "\""
	if !strings.Contains(string(b), want) {
		t.Fatalf("role file:\n%s\nwant %s", b, want)
	}
	if got := OptedIn(home); len(got) != 1 || got[0] != root {
		t.Fatalf("opted in: %v", got)
	}
	// A new pinned binary rewrites SHIP's own role file and hooks.
	acts, err := Workspace(home, root, testBinary+"-v2", rv(tmpl), false, false)
	if err != nil || len(acts) < 2 {
		t.Fatalf("upgrade: %v %v", acts, err)
	}
	if _, err := Workspace(home, root, "", nil, false, true); err != nil {
		t.Fatal(err)
	}
	if got := OptedIn(home); len(got) != 0 {
		t.Fatalf("after undo: %v", got)
	}
}

func TestWorkspaceUpgradePreservesAddedGroups(t *testing.T) {
	for _, original := range []bool{true, false} {
		home, root := t.TempDir(), t.TempDir()
		hooks := filepath.Join(root, ".agents", "hooks.json")
		if original {
			os.MkdirAll(filepath.Dir(hooks), 0755)
			os.WriteFile(hooks, []byte(`{"mine":{"enabled":true}}`), 0644)
		}
		if _, err := Workspace(home, root, testBinary, rv([]byte("role")), false, false); err != nil {
			t.Fatal(err)
		}
		groups := readGroups(t, hooks)
		groups["added"] = map[string]any{"enabled": true}
		delete(groups, "mine")
		if err := os.WriteFile(hooks, marshal(groups), 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := Workspace(home, root, testBinary+"2", rv([]byte("role2")), false, false); err != nil {
			t.Fatal(err)
		}
		if _, err := Workspace(home, root, "", nil, false, true); err != nil {
			t.Fatal(err)
		}
		got := readGroups(t, hooks)
		if got["added"] == nil || len(got) != 1 {
			t.Fatalf("lost groups: %v", got)
		}
	}
}

// A role file of an older version goes when this one has no such role, unless it was edited.
func TestWorkspaceRetiresAnOldRole(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	now := rv(assets.Reviewer)
	before := append(slices.Clone(now), Role{Name: "ship-builder-lite", Tmpl: assets.Builder})
	lite := filepath.Join(root, ".agents", "agents", "ship-builder-lite.md")
	install := func(roles []Role, dry bool) []string {
		t.Helper()
		acts, err := Workspace(home, root, testBinary, roles, dry, false)
		if err != nil {
			t.Fatal(err)
		}
		return acts
	}
	install(before, false)
	if acts := install(now, true); !strings.Contains(strings.Join(acts, "\n"), "remove "+lite) {
		t.Fatalf("dry run: %v", acts)
	}
	if _, err := os.Stat(lite); err != nil {
		t.Fatal("a dry run removed it")
	}
	install(now, false)
	if _, err := os.Stat(lite); !os.IsNotExist(err) {
		t.Fatalf("still there: %v", err)
	}
	if acts := install(now, false); len(acts) != 1 || acts[0] != "already up to date" {
		t.Fatalf("again: %v", acts)
	}

	install(before, false)
	os.WriteFile(lite, []byte("mine now"), 0o644)
	install(now, false)
	if b, _ := os.ReadFile(lite); string(b) != "mine now" {
		t.Fatal("an edited file was removed")
	}
}

// An opted-in repository from 0.2.x gains the Builder role on the next refresh; the
// Builder has the host's edit tools and no server, and its file says which SHIP wrote it; a user's own ship-builder.md stops the opt-in
// before anything is written; undo removes both roles.
func TestWorkspaceBuilderRole(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	original := tree(t, root)
	if _, err := Workspace(home, root, testBinary, rv(assets.Reviewer), false, false); err != nil {
		t.Fatal(err)
	}
	both := []Role{{Name: "ship-reviewer", Tmpl: assets.Reviewer}, {Name: "ship-builder", Tmpl: assets.Builder}}
	acts, err := Workspace(home, root, testBinary, both, false, false)
	if err != nil || len(acts) != 2 || !strings.Contains(acts[0], "ship-builder") {
		t.Fatalf("refresh: %v %v", acts, err)
	}
	builder := filepath.Join(root, ".agents", "agents", "ship-builder.md")
	b, _ := os.ReadFile(builder)
	if !strings.Contains(string(b), "tools: [read_file, write_file, edit_file]\n") || strings.Contains(string(b), "mcpServers") || !strings.Contains(string(b), "installed by \""+testBinary+"\"") {
		t.Fatalf("builder role:\n%s", b)
	}
	if _, err := Workspace(home, root, "", nil, false, true); err != nil {
		t.Fatal(err)
	}
	if got := tree(t, root); !maps.Equal(original, got) {
		t.Fatalf("undo left %v", got)
	}

	// The user's own builder role: nothing is written, not even the hooks.
	os.MkdirAll(filepath.Dir(builder), 0o755)
	os.WriteFile(builder, []byte("mine"), 0o644)
	if _, err := Workspace(home, root, testBinary, both, false, false); err == nil || !strings.Contains(err.Error(), "not written by SHIP") {
		t.Fatalf("own role file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".agents", "hooks.json")); !os.IsNotExist(err) {
		t.Fatal("hooks written before the role check")
	}
	os.Remove(builder)

	// An edited Builder role makes undo refuse, changing nothing.
	if _, err := Workspace(home, root, testBinary, both, false, false); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(builder, []byte("edited"), 0o644)
	if _, err := Workspace(home, root, "", nil, false, true); err == nil || !strings.Contains(err.Error(), "edited") {
		t.Fatalf("undo over an edited builder: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".agents", "agents", "ship-reviewer.md")); err != nil {
		t.Fatal("undo removed the reviewer although it refused")
	}
}
