package host

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// The Antigravity App starts one agy process per window and writes what that prints
// to exthostN/output_logging_YYYYMMDDTHHMMSS/N-Antigravity.log in its own log folder: which
// repository it is for, and its versions. The process itself writes the usual CLI log, in a
// file named after the same second. So the App's log names the CLI log of this repository.

// appStart is one start of the App's agy for the repository.
type appStart struct {
	at          time.Time
	server, cli string
	file        string
}

func (a appStart) versions() string {
	var v []string
	if a.server != "" {
		v = append(v, "server "+a.server)
	}
	if a.cli != "" {
		v = append(v, "CLI "+a.cli)
	}
	if len(v) == 0 {
		return ""
	}
	return " (" + strings.Join(v, ", ") + ")"
}

// logSpan is a CLI log that was read, and the time its lines cover.
type logSpan struct {
	file               string
	start, first, last time.Time
}

func (s logSpan) String() string {
	return s.file + " (" + s.first.Format("15:04") + " to " + s.last.Format("15:04") + ")"
}

var (
	outputRE  = regexp.MustCompile(`^output_logging_(\d{8}T\d{6})$`)
	addDirRE  = regexp.MustCompile(`--add-dir=(\S+)`)
	versionRE = regexp.MustCompile(`^\[HUB STDOUT\]\s+(Server|CLI) version:\s+([0-9][0-9A-Za-z.+-]*)\s*$`)
)

// appPatterns are the App's log folders: its server's in Linux (a WSL or SSH window) and, in
// WSL, those of each Windows profile.
func appPatterns(r Roots) []string {
	var out []string
	if r.Home != "" {
		out = append(out, filepath.Join(r.Home, ".antigravity*-server", "data", "logs"))
	}
	if r.WSL && r.Windows != "" {
		out = append(out, filepath.Join(r.Windows, "Users", "*", "AppData", "Roaming", "Antigravity*", "logs"))
	}
	return out
}

// appStarts lists the starts for want up to `to`, oldest first. It reads three kinds of line
// and no others: the log also has the App's address with its sign-in token.
func appStarts(r Roots, want string, to time.Time) []appStart {
	for _, p := range appPatterns(r) { // Linux first: a Windows drive is slow to list
		if out := appStartsIn(p, want, to); len(out) > 0 {
			return out
		}
	}
	return nil
}

func appStartsIn(pattern, want string, to time.Time) []appStart {
	// One folder per start of the App, named after its time; the newest few are enough.
	runs, _ := filepath.Glob(filepath.Join(pattern, "2*T*"))
	runs = slices.DeleteFunc(runs, func(d string) bool { return filepath.Base(d) > to.In(time.Local).Format("20060102T150405") })
	sort.Slice(runs, func(i, j int) bool { return filepath.Base(runs[i]) > filepath.Base(runs[j]) })
	var files []string
	for _, d := range runs[:min(5, len(runs))] {
		for _, sub := range []string{"exthost*", filepath.Join("window*", "exthost*")} {
			m, _ := filepath.Glob(filepath.Join(d, sub, "output_logging_*", "*-Antigravity.log"))
			files = append(files, m...)
		}
	}
	var out []appStart
	for _, f := range files {
		m := outputRE.FindStringSubmatch(filepath.Base(filepath.Dir(f)))
		if m == nil {
			continue
		}
		at, err := time.ParseInLocation("20060102T150405", m[1], time.Local)
		if err != nil || at.After(to) {
			continue
		}
		fh, err := os.Open(f)
		if err != nil {
			continue
		}
		a, ours := appStart{at: at, file: f}, false
		sc := bufio.NewScanner(io.LimitReader(fh, 1<<20))
		for sc.Scan() {
			l := sc.Text()
			if strings.HasPrefix(l, "[LAUNCH] Spawning ") {
				for _, d := range addDirRE.FindAllStringSubmatch(l, -1) {
					ours = ours || normWorkspace(d[1]) == want
				}
			} else if v := versionRE.FindStringSubmatch(l); v != nil {
				if v[1] == "Server" {
					a.server = v[2]
				} else {
					a.cli = v[2]
				}
			}
		}
		fh.Close()
		if ours {
			out = append(out, a)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	return out
}

// appNotes says which App ran for the repository in the window (the last start before it and
// those in it) and what its log has. own: the log of the App that ran was read and is silent.
func appNotes(apps []appStart, silent []logSpan, from time.Time) (notes []string, own bool) {
	first := 0
	for i, a := range apps {
		if !a.at.After(from) {
			first = i
		}
	}
	for _, a := range apps[min(first, len(apps)):] {
		s := "Antigravity App" + a.versions() + ": started " + a.at.Format("15:04:05") + " for this repository."
		for _, l := range silent {
			if d := l.start.Sub(a.at); d > -5*time.Second && d < 2*time.Minute {
				s += " Its log " + l.String() + " was read: no line about SHIP's servers or subagents in this window."
				own = true
				break
			}
		}
		notes = append(notes, s)
	}
	return notes, own
}
