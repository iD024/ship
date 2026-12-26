package journey

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// machine is a PATH with only the given programs besides the shell's, and an empty cache.
func machine(t *testing.T, programs map[string]string) (home string) {
	t.Helper()
	bin := t.TempDir()
	for name, script := range programs {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"sh", "bash", "mkdir", "touch", "cat", "chmod"} {
		if err := os.Symlink("/bin/"+p, filepath.Join(bin, p)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("PLAYWRIGHT_BROWSERS_PATH", "")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	return t.TempDir()
}

const (
	npmWorks = `echo "$@" > ran; mkdir -p node_modules/playwright-core node_modules/axe-core; touch node_modules/playwright-core/package.json node_modules/axe-core/axe.min.js`
	// node, asked to install the browser.
	nodeWorks = `d="$PLAYWRIGHT_BROWSERS_PATH/chromium_headless_shell-1260"; mkdir -p "$d/chrome-headless-shell-linux64"; touch "$d/chrome-headless-shell-linux64/chrome-headless-shell" "$d/INSTALLATION_COMPLETE"`
)

func browserAt(t *testing.T, dir, rev, exe string, complete bool) string {
	t.Helper()
	p := filepath.Join(dir, rev, exe)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	files := []string{p}
	if complete {
		files = append(files, filepath.Join(dir, rev, "INSTALLATION_COMPLETE"))
	}
	for _, f := range files {
		if err := os.WriteFile(f, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func TestInstallToolAndChromium(t *testing.T) {
	home := machine(t, map[string]string{"npm": npmWorks, "node": nodeWorks})
	if m := Missing(home); m != NoBoth {
		t.Fatal(m)
	}
	if _, err := Find(home); err == nil {
		t.Fatal("found nothing without an error")
	}
	if err := Install(context.Background(), home); err != nil {
		t.Fatal(err)
	}
	b, err := Find(home)
	if err != nil || Missing(home) != "" || len(b.Exes) != 1 || !strings.HasPrefix(b.Exes[0], b.Dir) || !strings.HasPrefix(b.Dir, home) {
		t.Fatalf("%+v %v", b, err)
	}
	if ran, _ := os.ReadFile(filepath.Join(b.Dir, "ran")); !strings.Contains(string(ran), "ci --ignore-scripts") {
		t.Errorf("npm %s", ran)
	}
	if left, _ := filepath.Glob(filepath.Join(home, "browser", ".new-*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestInstallTakesTheBrowserThatIsThere(t *testing.T) {
	home := machine(t, map[string]string{"npm": npmWorks, "node": "exit 9", "chromium": ""})
	if m := Missing(home); m != NoTool {
		t.Fatal(m)
	}
	if err := Install(context.Background(), home); err != nil { // node, which would download one, fails
		t.Fatal(err)
	}
}

func TestInstallFails(t *testing.T) {
	home := machine(t, map[string]string{"npm": "echo npm notice; echo 'npm error network ENOTFOUND'; exit 1", "node": nodeWorks})
	if err := Install(context.Background(), home); err == nil || !strings.Contains(err.Error(), "ENOTFOUND") {
		t.Fatal(err)
	}
	if Missing(home) != NoBoth {
		t.Error("a failed download counts as installed")
	}
	if left, _ := os.ReadDir(filepath.Join(home, "browser")); len(left) != 1 { // the lock
		t.Errorf("left behind: %v", left)
	}
	home = machine(t, map[string]string{"node": ""})
	if Missing(home) != NoNode || Install(context.Background(), home) == nil {
		t.Error("no npm")
	}
}

func TestExecutablesOrder(t *testing.T) {
	home := machine(t, map[string]string{"google-chrome": "", "chromium": ""})
	cache := t.TempDir()
	t.Setenv("PLAYWRIGHT_BROWSERS_PATH", cache)
	own := browserAt(t, filepath.Join(toolDir(home), "browsers"), "chromium_headless_shell-1260", "chrome-headless-shell-linux64/chrome-headless-shell", true)
	full := browserAt(t, cache, "chromium-1300", "chrome-linux64/chrome", true)
	nine := browserAt(t, cache, "chromium_headless_shell-999", "chrome-linux/headless_shell", true)
	newest := browserAt(t, cache, "chromium_headless_shell-1254", "chrome-headless-shell-linux64/chrome-headless-shell", true)
	browserAt(t, cache, "chromium_headless_shell-1255", "chrome-headless-shell-linux64/chrome-headless-shell", false)
	browserAt(t, cache, "firefox-1400", "firefox/firefox", true)
	got := executables(home)
	if len(got) != 6 || filepath.Base(got[0]) != "google-chrome" || filepath.Base(got[1]) != "chromium" || !slices.Equal(got[2:], []string{own, newest, nine, full}) {
		t.Fatalf("%s", strings.Join(got, "\n"))
	}
}

func TestUnused(t *testing.T) {
	home := t.TempDir()
	for _, f := range []string{"playwright-1.60.0-axe-4.10.0/used-by-0.4.0", "playwright-1.61.0-axe-4.10.0/used-by-0.4.1", "playwright-1.61.0-axe-4.10.0/used-by-0.4.0", toolKey + "/x"} {
		p := filepath.Join(home, "browser", f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, nil, 0o600)
	}
	got, err := Unused(home, func(v string) bool { return v == "0.4.1" })
	if err != nil || len(got) != 1 || !strings.Contains(got[0], "1.60.0") {
		t.Fatalf("%v %v", got, err)
	}
}
