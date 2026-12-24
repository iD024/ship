package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

const launchLog = `[INSTALL] Using cached binary version v1.6.3 (skipping version check).
[LAUNCH] Spawning /home/u/.gemini/bin/agy (v1.6.3) --hub --hub-port=45227 --app_data_dir=antigravity --add-dir=ROOT
[HUB STDOUT]   Server version:  2.42.0
[HUB STDOUT]   CLI version:  1.6.3
[HUB STDOUT]   ➜  Open in your browser:  http://localhost:45227/#t=5ec4e7
[LAUNCH] Server at http://127.0.0.1:45227 is READY after 2 attempt(s).
`

const quietLog = `I1224 00:06:18.000001    3780 server.go:1] Language server version: 2.42.0
W1224 00:14:51.000000    9048 hooks.go:468] failed to parse hooks for plugin at /home/u/.gemini/config/plugins/x
I1224 00:28:10.000000    3780 http_helpers.go:930] URL: https://example.com
`

// The third run's bundle said "not found". The App's log was there and had been read; this
// version of the App writes nothing about MCP servers or subagents into it.
func TestM310AppLogIsNamedWhenItIsSilent(t *testing.T) {
	home := t.TempDir()
	t.Cleanup(setRoots(Roots{Home: home}))
	// Folder names are local times; SHIP's window is in UTC, here on the day before.
	old := time.Local
	time.Local = time.FixedZone("IST", 19800)
	t.Cleanup(func() { time.Local = old })
	from := time.Date(2026, 12, 24, 0, 8, 7, 0, time.Local).UTC()
	to := time.Date(2026, 12, 24, 0, 24, 44, 0, time.Local).UTC()
	win := filepath.Join(home, ".antigravity-ide-server", "data", "logs", "20261224T000514")
	put(t, filepath.Join(win, "exthost1", "output_logging_20261224T000516", "2-Antigravity.log"), strings.ReplaceAll(launchLog, "ROOT", "/home/u/Other"))
	put(t, filepath.Join(win, "exthost4", "output_logging_20261224T000617", "2-Antigravity.log"), strings.ReplaceAll(launchLog, "ROOT", "/home/u/Shop"))
	hub := filepath.Join(home, ".gemini", "antigravity", "log", "cli-20261224_000617.log")
	put(t, hub, quietLog)

	ls, notes := Lines("/home/u/Shop", from, to)
	all := strings.Join(notes, "\n")
	if len(ls) != 0 {
		t.Fatalf("%+v", ls)
	}
	for _, w := range []string{"Antigravity App", "started 00:06:17 for this repository", "server 2.42.0", "CLI 1.6.3", hub, "00:06 to 00:28", "no line about SHIP"} {
		if !strings.Contains(all, w) {
			t.Errorf("lacks %q:\n%s", w, all)
		}
	}
	for _, w := range []string{"not found", "5ec4e7", "http"} {
		if strings.Contains(all, w) {
			t.Errorf("has %q:\n%s", w, all)
		}
	}

	// The App started again in the middle of the run: that is a line of the timeline.
	put(t, filepath.Join(win, "exthost5", "output_logging_20261224T001500", "2-Antigravity.log"), strings.ReplaceAll(launchLog, "ROOT", "/home/u/Shop"))
	ls, notes = Lines("/home/u/Shop", from, to)
	if len(ls) != 1 || ls[0].Event != "app_start" || !ls[0].TS.Equal(time.Date(2026, 12, 24, 0, 15, 0, 0, time.Local)) || !strings.Contains(ls[0].Text, "2.42.0") || strings.Contains(ls[0].Text, "5ec4e7") {
		t.Errorf("%+v\n%v", ls, notes)
	}

	// Another repository's App, and a log nobody can attribute.
	_, notes = Lines("/home/u/Third", from, to)
	if all := strings.Join(notes, "\n"); strings.Contains(all, "for this repository from") || !strings.Contains(all, "no line about SHIP") || !strings.Contains(all, hub) || !strings.Contains(all, "can't tell whether") {
		t.Errorf("%s", all)
	}
}

func TestM310AppLogPlacesSearched(t *testing.T) {
	home := t.TempDir()
	t.Cleanup(setRoots(Roots{Home: home}))
	_, notes := Lines("/home/u/Shop", time.Now().Add(-time.Hour), time.Now())
	all := strings.Join(notes, "\n")
	for _, w := range []string{"not found", filepath.Join(home, ".gemini", "antigravity*", "log"), filepath.Join(home, ".antigravity*-server", "data", "logs")} {
		if !strings.Contains(all, w) {
			t.Errorf("lacks %q:\n%s", w, all)
		}
	}
}
