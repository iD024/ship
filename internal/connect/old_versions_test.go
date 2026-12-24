package connect

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// binStore is a store holding pinned binaries, oldest first, one minute apart, whose
// newest one is connected.
func binStore(t *testing.T, names ...string) (home string, m *Manifest) {
	t.Helper()
	home = t.TempDir()
	start := time.Now().Add(-24 * time.Hour)
	for i, n := range names {
		putFile(t, filepath.Join(home, "bin", n), "binary "+n)
		at := start.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(filepath.Join(home, "bin", n), at, at); err != nil {
			t.Fatal(err)
		}
	}
	m = &Manifest{Pinned: filepath.Join(home, "bin", names[len(names)-1])}
	if err := m.save(home); err != nil {
		t.Fatal(err)
	}
	return home, m
}

func putFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
}

func binNames(t *testing.T, home string) string {
	t.Helper()
	ents, err := os.ReadDir(filepath.Join(home, "bin"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return strings.Join(out, " ")
}

const (
	v1 = "ship-0.1.0-00000001"
	v2 = "ship-0.2.0-m2-00000002"
	v3 = "ship-0.3.0-00000003"
	v4 = "ship-0.4.0-00000004"
	v5 = "ship-0.5.0-00000005"
	v6 = "ship-0.6.0-00000006"
)

func lineOf(out, name string) string {
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, name) {
			return l
		}
	}
	return ""
}

func TestCleanOldVersionsKeepsCurrentAndTwoNewest(t *testing.T) {
	home, _ := binStore(t, v1, v2, v3, v4, v5, v6)
	putFile(t, filepath.Join(home, "bin", "notes.txt"), "not SHIP's")

	out, err := OldVersions{Home: home, Dry: true}.Clean()
	if err != nil {
		t.Fatal(err)
	}
	if got := binNames(t, home); strings.Count(got, "ship-") != 6 {
		t.Fatalf("a dry run removed something: %s", got)
	}
	if !strings.Contains(out, "Dry run") || !strings.Contains(out, "Would remove 3") {
		t.Fatalf("dry run says:\n%s", out)
	}
	if out, err = (OldVersions{Home: home}).Clean(); err != nil {
		t.Fatal(err)
	}
	if got, want := binNames(t, home), strings.Join([]string{"notes.txt", v4, v5, v6}, " "); got != want {
		t.Fatalf("left %q, want %q", got, want)
	}
	if !strings.Contains(lineOf(out, v6), "current") || !strings.Contains(lineOf(out, v5), "newest") || !strings.Contains(out, "Removed 3") {
		t.Fatalf("the reasons are missing:\n%s", out)
	}
	if out, err = (OldVersions{Home: home}).Clean(); err != nil || !strings.Contains(out, "Nothing to remove") {
		t.Fatalf("second run: %v\n%s", err, out)
	}
}

// runAs replaces path with a copy of this test binary and keeps it running until the test
// ends. A system tool won't do: Ubuntu 26.04's sleep goes by its file name, so a copy under
// another name exits at once.
func runAs(t *testing.T, path string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	at, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	putFile(t, path, string(data))
	if err := os.Chtimes(path, at.ModTime(), at.ModTime()); err != nil {
		t.Fatal(err)
	}
	c := exec.Command(path, "-test.run=^TestHoldForRunAs$")
	c.Args[0] = "held" // so that only the process's file names the binary
	c.Env = append(os.Environ(), "SHIP_TEST_HOLD=1")
	in, err := c.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); c.Process.Kill(); c.Wait() })
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "running\n" {
		t.Fatalf("the copy isn't running: %q, %v", line, err)
	}
}

// TestHoldForRunAs is the process runAs starts: it says that it runs and waits to be ended.
func TestHoldForRunAs(t *testing.T) {
	if os.Getenv("SHIP_TEST_HOLD") == "" {
		t.Skip("only runs as the process runAs starts")
	}
	fmt.Println("running")
	io.Copy(io.Discard, os.Stdin)
}

func TestCleanOldVersionsKeepsWhatIsInUse(t *testing.T) {
	old := "ship-0.0.9-00000009"
	for name, c := range map[string]struct {
		use  func(t *testing.T, o *OldVersions, m *Manifest)
		want string
	}{
		"workspace manifest": {func(t *testing.T, o *OldVersions, m *Manifest) {
			w := &WorkspaceManifest{Root: filepath.Join(t.TempDir(), "gone"), Binary: filepath.Join(o.Home, "bin", old), Files: map[string]*WFile{}}
			if err := w.save(o.Home); err != nil {
				t.Fatal(err)
			}
		}, "connected workspace"},
		"workspace hook": {func(t *testing.T, o *OldVersions, m *Manifest) {
			root := t.TempDir()
			w := &WorkspaceManifest{Root: root, Binary: m.Pinned, Files: map[string]*WFile{}}
			if err := w.save(o.Home); err != nil {
				t.Fatal(err)
			}
			putFile(t, filepath.Join(root, ".agents", "hooks.json"), `{"command":"`+filepath.Join(o.Home, "bin", old)+` hook Stop"}`)
		}, "connected workspace"},
		"workspace role": {func(t *testing.T, o *OldVersions, m *Manifest) {
			root := t.TempDir()
			w := &WorkspaceManifest{Root: root, Binary: m.Pinned, Files: map[string]*WFile{}}
			if err := w.save(o.Home); err != nil {
				t.Fatal(err)
			}
			putFile(t, filepath.Join(root, ".agents", "agents", "ship-builder.md"), "command: "+filepath.Join(o.Home, "bin", old))
		}, "connected workspace"},
		"open item": {func(t *testing.T, o *OldVersions, m *Manifest) {
			o.Items = map[string][]string{old: {"it_A", "it_B"}}
		}, "2 open items"},
		"running process": {func(t *testing.T, o *OldVersions, m *Manifest) {
			runAs(t, filepath.Join(o.Home, "bin", old))
		}, "running"},
		"Antigravity server": {func(t *testing.T, o *OldVersions, m *Manifest) {
			g := t.TempDir()
			o.Gemini = []string{g}
			putFile(t, filepath.Join(g, "config", "mcp_config.json"), `{"mcpServers":{"ship":{"command":"`+filepath.Join(o.Home, "bin", old)+`"}}}`)
		}, "Antigravity"},
		"command link": {func(t *testing.T, o *OldVersions, m *Manifest) {
			o.Link = filepath.Join(t.TempDir(), "ship")
			if err := os.Symlink(filepath.Join(o.Home, "bin", old), o.Link); err != nil {
				t.Fatal(err)
			}
		}, "ship command"},
		"undo target": {func(t *testing.T, o *OldVersions, m *Manifest) {
			m.PreviousLink = filepath.Join(o.Home, "bin", old)
			if err := m.save(o.Home); err != nil {
				t.Fatal(err)
			}
		}, "--undo"},
		"undo backup": {func(t *testing.T, o *OldVersions, m *Manifest) {
			b := filepath.Join(o.Home, "connect-backups", "x", "mcp_config.json")
			putFile(t, b, `{"command":"`+filepath.Join(o.Home, "bin", old)+`"}`)
			m.Backups = map[string]string{"/cfg/mcp_config.json": b}
			if err := m.save(o.Home); err != nil {
				t.Fatal(err)
			}
		}, "--undo"},
	} {
		t.Run(name, func(t *testing.T) {
			home, m := binStore(t, old, v1, v4, v5, v6)
			o := OldVersions{Home: home}
			c.use(t, &o, m)
			out, err := o.Clean()
			if err != nil {
				t.Fatal(err)
			}
			if got, want := binNames(t, home), strings.Join([]string{old, v4, v5, v6}, " "); got != want {
				t.Fatalf("left %q, want %q\n%s", got, want, out)
			}
			if l := lineOf(out, old); !strings.Contains(l, c.want) {
				t.Fatalf("reason %q, want one with %q", l, c.want)
			}
		})
	}
}

// When SHIP can't tell what is in use, it removes nothing.
func TestCleanOldVersionsRemovesNothingWhenUnsure(t *testing.T) {
	for name, breakIt := range map[string]func(t *testing.T, o *OldVersions, m *Manifest){
		"never connected": func(t *testing.T, o *OldVersions, m *Manifest) {
			os.Remove(filepath.Join(o.Home, "connect-manifest.json"))
		},
		"undo interrupted": func(t *testing.T, o *OldVersions, m *Manifest) { m.Undoing = true; m.save(o.Home) },
		"current missing":  func(t *testing.T, o *OldVersions, m *Manifest) { os.Remove(m.Pinned) },
		"damaged workspace manifest": func(t *testing.T, o *OldVersions, m *Manifest) {
			putFile(t, filepath.Join(o.Home, "workspaces", "x.json"), "{")
		},
		"unreadable config": func(t *testing.T, o *OldVersions, m *Manifest) {
			g := t.TempDir()
			o.Gemini = []string{g}
			os.MkdirAll(filepath.Join(g, "config", "mcp_config.json"), 0o755) // a folder can't be read as a file
		},
		"missing undo backup": func(t *testing.T, o *OldVersions, m *Manifest) {
			m.Backups = map[string]string{"/cfg/mcp_config.json": filepath.Join(o.Home, "nowhere")}
			m.save(o.Home)
		},
		"no process list": func(t *testing.T, o *OldVersions, m *Manifest) {
			was := procDir
			procDir = filepath.Join(o.Home, "no-proc")
			t.Cleanup(func() { procDir = was })
		},
	} {
		t.Run(name, func(t *testing.T) {
			home, m := binStore(t, v1, v2, v3, v4, v5, v6)
			o := OldVersions{Home: home}
			breakIt(t, &o, m)
			before := binNames(t, home)
			out, err := o.Clean()
			if err == nil || !strings.Contains(err.Error(), "nothing was removed") {
				t.Fatalf("err = %v\n%s", err, out)
			}
			if got := binNames(t, home); got != before {
				t.Fatalf("left %q, want %q", got, before)
			}
		})
	}
}

// An undo after the cleaning still works: removed binaries count as already gone.
func TestUndoAfterCleaningOldVersions(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	cfg := filepath.Join(root, "config")
	link := filepath.Join(root, "bin", "ship")
	for i, n := range []string{v1, v2, v3, v4, v5} {
		p := filepath.Join(home, "bin", n)
		if _, err := connect(cfg, home, p, []byte("skill"), false, true, []byte("binary "+n), link); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(time.Duration(i-10) * time.Minute)
		os.Chtimes(p, at, at)
	}
	if _, err := (OldVersions{Home: home, Link: link, Gemini: []string{root}}).Clean(); err != nil {
		t.Fatal(err)
	}
	if got, want := binNames(t, home), strings.Join([]string{v3, v4, v5}, " "); got != want {
		t.Fatalf("left %q, want %q", got, want)
	}
	if _, err := Undo(home); err != nil {
		t.Fatal(err)
	}
	if got := binNames(t, home); got != "" {
		t.Fatalf("undo left %q", got)
	}
	b, _ := json.Marshal(got(t, filepath.Join(cfg, "mcp_config.json")))
	if strings.Contains(string(b), "ship-0") {
		t.Fatalf("mcp config still names SHIP: %s", b)
	}
}

func got(t *testing.T, path string) string {
	t.Helper()
	b, _ := os.ReadFile(path)
	return string(b)
}
