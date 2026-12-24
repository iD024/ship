package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHostLines(t *testing.T) {
	home := t.TempDir()
	t.Cleanup(setRoots(Roots{Home: home}))
	logs := filepath.Join(home, ".gemini", "antigravity", "log")
	if err := os.MkdirAll(logs, 0o755); err != nil {
		t.Fatal(err)
	}
	body := strings.Join([]string{
		`I1219 19:23:40.000001      9 server.go:1] Creating CLI server backend: workspaceDirs=[/home/u/App] x`,
		`E1219 19:24:27.391709    4386 mcp_manager.go:1541] failed to cleanly stop mcp instance "ship", continuing: signal: killed`,
		`E1219 19:24:28.000000    4386 mcp_manager.go:1541] failed to cleanly stop mcp instance "agentmemory", continuing`,
		`I1219 19:30:00.000000      9 conversation_manager.go:5] Streaming subagent updates for abc`,
		`I1219 19:31:00.000000      9 server.go:5] Starting ship-builder for /home/u/Other/thing`,
		`I1219 23:59:00.000000      9 mcp_manager.go:5] failed to cleanly stop mcp instance "ship_review"`,
	}, "\n") + "\n"
	f := filepath.Join(logs, "cli-20261219_192335.log")
	if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	loc := time.Local
	from := time.Date(2026, 12, 19, 19, 0, 0, 0, loc)
	to := time.Date(2026, 12, 19, 21, 0, 0, 0, loc)
	if err := os.Chtimes(f, to, to); err != nil {
		t.Fatal(err)
	}
	ls, notes := Lines("/home/u/App", from, to)
	if len(ls) != 2 || ls[0].Event != "mcp_stop" || ls[1].Event != "subagent_start" {
		t.Fatalf("lines %+v", ls)
	}
	if ls[0].Role != "host" || ls[0].Kind != "host" || ls[0].File != f || !ls[0].TS.Equal(time.Date(2026, 12, 19, 19, 24, 27, 391709000, loc)) {
		t.Fatalf("line %+v", ls[0])
	}
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "Antigravity CLI log: 2 lines from 1 files in "+logs) {
		t.Fatalf("notes %v", notes)
	}
	// Another workspace's process: dropped whole.
	if ls, notes := Lines("/home/u/Other", from, to); len(ls) != 0 || !strings.HasPrefix(notes[0], "Antigravity CLI log: not found") {
		t.Fatalf("other workspace: %+v %v", ls, notes)
	}
	// A window the file cannot overlap.
	if ls, notes := Lines("/home/u/App", to.Add(48*time.Hour), to.Add(49*time.Hour)); len(ls) != 0 || !strings.HasPrefix(notes[0], "Antigravity CLI log: not found") {
		t.Fatalf("late window: %+v %v", ls, notes)
	}
}

func writeCLILog(t *testing.T, dir string, at time.Time) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(dir, "cli-20261219_192335.log")
	body := `E1219 19:24:27.391709    4386 mcp_manager.go:1541] failed to cleanly stop mcp instance "ship", continuing: signal: killed` + "\n"
	if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(f, at, at)
	return f
}

func TestHostLinesWindowsProfiles(t *testing.T) {
	from := time.Date(2026, 12, 19, 19, 0, 0, 0, time.Local)
	to := from.Add(2 * time.Hour)
	// A Windows profile's CLI log is read in WSL, and the note names its folder.
	win := t.TempDir()
	home := t.TempDir()
	dir := filepath.Join(win, "Users", "me", ".gemini", "antigravity", "log")
	writeCLILog(t, dir, to)
	t.Cleanup(setRoots(Roots{Home: home, WSL: true, Windows: win}))
	ls, notes := Lines("/home/u/App", from, to)
	if len(ls) != 1 || len(notes) != 1 || !strings.Contains(notes[0], "in "+dir) {
		t.Fatalf("lines %v notes %v", ls, notes)
	}
	// The App's log folder is searched too.
	app := filepath.Join(win, "Users", "me", "AppData", "Roaming", "Antigravity", "logs", "20261219T190000")
	writeCLILog(t, app, to)
	_, notes = Lines("/home/u/App", from, to)
	if !strings.Contains(notes[0], app) {
		t.Fatalf("notes %v", notes)
	}
	// Not in WSL: the Windows folders are not looked at, and the note lists what was searched.
	t.Cleanup(setRoots(Roots{Home: home, WSL: false, Windows: win}))
	ls, notes = Lines("/home/u/App", from, to)
	if len(ls) != 0 || !strings.Contains(notes[0], "not found (searched "+filepath.Join(home, ".gemini")) || strings.Contains(notes[0], win) {
		t.Fatalf("lines %v notes %v", ls, notes)
	}
	// In WSL with nothing there: every searched folder is named.
	empty := t.TempDir()
	t.Cleanup(setRoots(Roots{Home: home, WSL: true, Windows: empty}))
	_, notes = Lines("/home/u/App", from, to)
	if !strings.Contains(notes[0], filepath.Join(empty, "Users", "*", ".gemini")) || !strings.Contains(notes[0], "Antigravity") {
		t.Fatalf("notes %v", notes)
	}
}
