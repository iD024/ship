package journey

import (
	"cmp"
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/runner"
)

// The browser packages live in SHIP's own store, once for every project, at the versions in
// tool/package-lock.json. A project's own packages are never touched.

//go:embed tool/package.json tool/package-lock.json
var tool embed.FS

// toolKey names the folder of the packages; change it with the versions.
const toolKey = "playwright-1.66.1-axe-4.14.1"

const installWait = 5 * time.Minute

func toolDir(home string) string { return filepath.Join(home, "browser", toolKey) }

// What Missing returns.
const (
	NoNode     = "node"          // Node.js or npm isn't installed; SHIP can't provide it
	NoTool     = "tool"          // the packages
	NoChromium = "chromium"      // a browser
	NoBoth     = "tool+chromium" // the packages and a browser
)

// Missing says what journeys lack on this machine, or "".
func Missing(home string) string {
	for _, p := range []string{"node", "npm"} {
		if _, err := exec.LookPath(p); err != nil {
			return NoNode
		}
	}
	noTool, noBrowser := !hasTool(toolDir(home)), len(executables(home)) == 0
	switch {
	case noTool && noBrowser:
		return NoBoth
	case noTool:
		return NoTool
	case noBrowser:
		return NoChromium
	}
	return ""
}

func hasTool(dir string) bool {
	for _, f := range []string{"playwright-core/package.json", "axe-core/axe.min.js"} {
		if _, err := os.Stat(filepath.Join(dir, "node_modules", filepath.FromSlash(f))); err != nil {
			return false
		}
	}
	return true
}

// Find returns the browser to run journeys with. An error says what is missing.
func Find(home string) (Browser, error) {
	switch Missing(home) {
	case NoNode:
		return Browser{}, errors.New("Node.js and npm are needed to open a browser, and they aren't installed")
	case NoTool, NoBoth:
		return Browser{}, errors.New("SHIP's browser tool isn't installed")
	case NoChromium:
		return Browser{}, errors.New("no Chrome or Chromium was found")
	}
	node, err := exec.LookPath("node")
	return Browser{Node: node, Dir: toolDir(home), Exes: executables(home)}, err
}

// executables are the browsers on this machine, in the order to try them: an installed one,
// the one SHIP downloaded, then those Playwright downloaded for another program, which SHIP
// only reads.
func executables(home string) []string {
	var out []string
	for _, n := range []string{"google-chrome-stable", "google-chrome", "chromium", "chromium-browser"} {
		if p, err := exec.LookPath(n); err == nil {
			out = append(out, p)
		}
	}
	out = append(out, downloaded(filepath.Join(toolDir(home), "browsers"))...)
	cache := os.Getenv("PLAYWRIGHT_BROWSERS_PATH")
	if !filepath.IsAbs(cache) {
		dir, err := os.UserCacheDir()
		if err != nil {
			return out
		}
		cache = filepath.Join(dir, "ms-playwright")
	}
	return append(out, downloaded(cache)...)
}

var reRevision = regexp.MustCompile(`-([0-9]+)$`)

// downloaded lists the complete browsers in a Playwright browsers folder: the small headless
// one before the full one, the newest first.
func downloaded(dir string) []string {
	var out []string
	for _, kind := range []struct{ dirs, exe string }{
		{"chromium_headless_shell-*", "chrome-headless-shell*/chrome-headless-shell"},
		{"chromium_headless_shell-*", "chrome-*/headless_shell"},
		{"chromium-*", "chrome-*/chrome"},
	} {
		revs, _ := filepath.Glob(filepath.Join(dir, kind.dirs))
		slices.SortFunc(revs, func(a, b string) int { return cmp.Compare(revision(b), revision(a)) })
		for _, r := range revs {
			if _, err := os.Stat(filepath.Join(r, "INSTALLATION_COMPLETE")); err != nil {
				continue
			}
			exes, _ := filepath.Glob(filepath.Join(r, filepath.FromSlash(kind.exe)))
			out = append(out, exes...)
		}
	}
	return out
}

func revision(dir string) int {
	m := reRevision.FindStringSubmatch(dir)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// Install downloads what is missing into SHIP's store. Install scripts of the packages stay
// off, and a download that breaks off leaves nothing half done behind.
func Install(ctx context.Context, home string) error {
	ctx, cancel := context.WithTimeout(ctx, installWait)
	defer cancel()
	parent := filepath.Dir(toolDir(home))
	if err := fsx.MkdirPrivate(parent); err != nil {
		return err
	}
	lock, err := fsx.LockFile(filepath.Join(parent, ".lock"))
	if err != nil {
		return err
	}
	defer lock.Unlock()
	need := Missing(home)
	if need == NoNode {
		return errors.New("Node.js and npm aren't installed")
	}
	if need == NoTool || need == NoBoth {
		if err := installTool(ctx, parent, toolDir(home)); err != nil {
			return fmt.Errorf("the browser tool couldn't be downloaded: %w", err)
		}
	}
	if need == NoChromium || need == NoBoth {
		dir := toolDir(home)
		env := append(os.Environ(), "PLAYWRIGHT_BROWSERS_PATH="+filepath.Join(dir, "browsers"))
		if err := download(ctx, dir, env, "node node_modules/playwright-core/cli.js install --only-shell chromium"); err != nil {
			return fmt.Errorf("Chromium couldn't be downloaded: %w", err)
		}
		if len(executables(home)) == 0 {
			return errors.New("Chromium was downloaded, but its program isn't where it should be")
		}
	}
	return nil
}

func installTool(ctx context.Context, parent, dir string) error {
	tmp, err := os.MkdirTemp(parent, ".new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for _, f := range []string{"package.json", "package-lock.json"} {
		b, err := tool.ReadFile("tool/" + f)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(tmp, f), b, 0o600); err != nil {
			return err
		}
	}
	if err := download(ctx, tmp, os.Environ(), "npm ci --ignore-scripts --no-audit --no-fund"); err != nil {
		return err
	}
	if !hasTool(tmp) {
		return errors.New("npm ran, but the packages aren't there")
	}
	// What is there now is incomplete, or Missing wouldn't have said so. A browser stays.
	old := filepath.Join(dir, "browsers")
	if _, err := os.Stat(old); err == nil {
		if err := os.Rename(old, filepath.Join(tmp, "browsers")); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.Rename(tmp, dir)
}

// download runs one command that fetches something; its error is the line that says why.
func download(ctx context.Context, dir string, env []string, command string) error {
	log := filepath.Join(dir, "install.log")
	defer os.Remove(log)
	r := runner.Run(ctx, runner.Spec{Command: command, Dir: dir, Env: env, OutputPath: log, Timeout: installWait, Grace: stopGrace})
	switch {
	case r.Outcome == runner.Exited && r.Exit == 0:
		return nil
	case r.Outcome != runner.Exited:
		return fmt.Errorf("it was stopped (%s)", r.Outcome)
	}
	b, _ := os.ReadFile(log)
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); strings.Contains(strings.ToLower(l), "error") {
			return errors.New(l[:min(len(l), 200)])
		}
	}
	return fmt.Errorf("exit code %d", r.Exit)
}

// ---------- old versions ----------

// Use notes that a SHIP version uses the packages, so that Unused can tell who still needs
// them. A failure only makes them look unused to a later clean of an older version.
func Use(home, version string) {
	if hasTool(toolDir(home)) {
		p := filepath.Join(toolDir(home), "used-by-"+version)
		if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
			_ = os.WriteFile(p, nil, 0o600)
		}
	}
}

// Unused lists the package folders that no installed version needs: not this version's, and
// not one that kept says is still installed.
func Unused(home string, kept func(version string) bool) ([]string, error) {
	dirs, err := filepath.Glob(filepath.Join(home, "browser", "playwright-*"))
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(dirs, func(d string) bool {
		marks, _ := filepath.Glob(filepath.Join(d, "used-by-*"))
		return d == toolDir(home) || slices.ContainsFunc(marks, func(m string) bool {
			return kept(strings.TrimPrefix(filepath.Base(m), "used-by-"))
		})
	}), nil
}
