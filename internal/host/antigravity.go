package host

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/iD024/ship/internal/trace"
)

// The Antigravity CLI writes one glog file per process, log/cli-YYYYMMDD_HHMMSS.log,
// lines like
//
//	E1219 19:24:27.391709    4386 mcp_manager.go:1541] failed to cleanly stop mcp instance "ship", ...
//
// (severity, MMDD, local time, thread id, source file:line, message). The line has no
// year; the file name gives it.

const (
	maxLines     = 500
	maxReadBytes = 20 << 20
)

var (
	glogRE     = regexp.MustCompile(`^[IWEF](\d{2})(\d{2}) (\d{2}):(\d{2}):(\d{2})\.(\d{6}) +\d+ ([^\]]+)\] (.*)$`)
	fileTimeRE = regexp.MustCompile(`^cli-(\d{4})(\d{2})(\d{2})_(\d{2})(\d{2})(\d{2})\.log$`)
	shipSrvRE  = regexp.MustCompile(`"(ship|ship_build|ship_review)"|for (ship|ship_build|ship_review):|\b(ship|ship_build|ship_review) server`)
	agentRE    = regexp.MustCompile(`ship-builder-lite|ship-builder|ship-reviewer`)
	workDirRE  = regexp.MustCompile(`workspaceDirs=\[([^\]\s]+)`)
	pathRE     = regexp.MustCompile(`(?:file://)?(/(?:home|mnt|Users|tmp)/[^\s"'\],]+)`)
)

// Roots says where the host's files can be. It is injectable so tests never touch a
// real home directory or /mnt/c.
type Roots struct {
	Home    string // the Linux home directory
	WSL     bool   // SHIP runs in WSL, so the Windows profiles are reachable
	Windows string // where the Windows C: drive is mounted ("/mnt/c")
}

// DefaultRoots reads the real machine: the home directory, WSL from the environment or
// /proc/version.
func DefaultRoots() Roots {
	r := Roots{Windows: "/mnt/c", WSL: inWSL()}
	if h, err := os.UserHomeDir(); err == nil {
		r.Home = h
	}
	return r
}

// CurrentRoots is what Lines and the conversation reader use; tests replace it.
var CurrentRoots = DefaultRoots

// logPatterns are the folder patterns searched for Antigravity CLI logs, in order: the
// CLI's own log folder under each .gemini, then the App's log folder of each Windows
// profile.
func logPatterns(r Roots) []string {
	var out []string
	if r.Home != "" {
		out = append(out, filepath.Join(r.Home, ".gemini", "antigravity*", "log"))
	}
	if r.WSL && r.Windows != "" {
		out = append(out,
			filepath.Join(r.Windows, "Users", "*", ".gemini", "antigravity*", "log"),
			filepath.Join(r.Windows, "Users", "*", "AppData", "Roaming", "Antigravity", "logs"),
			filepath.Join(r.Windows, "Users", "*", "AppData", "Roaming", "Antigravity", "logs", "*"),
		)
	}
	return out
}

// Lines returns host log lines about SHIP MCP instances and subagent starts for the
// repository root between from and to, with role "host", and one note per source
// ("Antigravity CLI log: not found"). The note names the folder the lines came from, the
// log that was read and says nothing, or the folders searched when there was none.
func Lines(root string, from, to time.Time) ([]trace.Line, []string) {
	r := CurrentRoots()
	pats := logPatterns(r)
	var files []string
	folders := map[string]bool{}
	for _, pat := range pats {
		dirs, _ := filepath.Glob(pat)
		for _, d := range dirs {
			m, _ := filepath.Glob(filepath.Join(d, "cli-*.log"))
			if len(m) > 0 {
				folders[d] = true
			}
			files = append(files, m...)
		}
	}
	want := normWorkspace(root)
	var out []trace.Line
	used, read := 0, int64(0)
	usedDirs := map[string]bool{}
	apps := appStarts(r, want, to)
	var silent []logSpan // read, and nothing about SHIP in it
	for _, f := range files {
		if len(out) >= maxLines || read >= maxReadBytes {
			break
		}
		fi, err := os.Stat(f)
		if err != nil || fi.ModTime().Before(from) {
			continue
		}
		start, ok := fileStart(filepath.Base(f))
		if ok && start.After(to) {
			continue
		}
		n := fi.Size()
		if n > maxReadBytes-read {
			n = maxReadBytes - read
		}
		read += n
		ls, sp := scanLog(f, start, n, want, from, to, maxLines-len(out))
		switch {
		case len(ls) > 0:
			used++
			usedDirs[filepath.Dir(f)] = true
			out = append(out, ls...)
		case !sp.first.IsZero() && !sp.last.Before(from) && !sp.first.After(to):
			silent = append(silent, sp)
		}
	}
	notes, own := appNotes(apps, silent, from)
	switch {
	case len(out) > 0:
		notes = append(notes, "Antigravity CLI log: "+strconv.Itoa(len(out))+" lines from "+strconv.Itoa(used)+" files in "+joinKeys(usedDirs))
	case own: // the App's note says what its log has
	case len(silent) > 0:
		var ls []string
		for _, sp := range silent {
			ls = append(ls, sp.String())
		}
		notes = append(notes, "Antigravity CLI log: read "+strings.Join(ls, ", ")+", which has no line about SHIP's servers or subagents. SHIP can't tell whether it belongs to this repository.")
	case len(folders) > 0:
		notes = append(notes, "Antigravity CLI log: not found for this repository and window (logs were in "+joinKeys(folders)+")")
	default:
		notes = append(notes, "Antigravity CLI log: not found (searched "+strings.Join(append(pats, appPatterns(r)...), ", ")+")")
	}
	for _, a := range apps {
		if !a.at.Before(from) {
			out = append(out, trace.Line{TS: a.at.UTC(), Kind: "host", Role: "host", Event: "app_start", Text: "the Antigravity App started for this repository" + a.versions(), File: a.file})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TS.Before(out[j].TS) })
	return out, notes
}

func joinKeys(m map[string]bool) string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return strings.Join(ks, ", ")
}

func fileStart(name string) (time.Time, bool) {
	m := fileTimeRE.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("20060102150405", strings.Join(m[1:], ""), time.Local)
	return t, err == nil
}

// scanLog reads up to limit bytes of one log and returns the matching lines in
// [from, to], with the time the log covers. A file whose own start-up line names another
// workspace is dropped whole, and so is any single line that names another workspace's path.
func scanLog(path string, start time.Time, limit int64, want string, from, to time.Time, room int) ([]trace.Line, logSpan) {
	span := logSpan{file: path, start: start}
	fh, err := os.Open(path)
	if err != nil {
		return nil, logSpan{}
	}
	defer fh.Close()
	sc := bufio.NewScanner(&limitedReader{f: fh, n: limit})
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	year := start.Year()
	if start.IsZero() {
		year = time.Now().Year()
	}
	var out []trace.Line
	for sc.Scan() && len(out) < room {
		line := sc.Text()
		m := glogRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if w := workDirRE.FindStringSubmatch(m[8]); w != nil && normWorkspace(w[1]) != want {
			return nil, logSpan{} // another workspace's process
		}
		ts, ok := lineTime(m, year, start)
		if ok {
			if span.first.IsZero() {
				span.first = ts
			}
			span.last = ts
		}
		if !ok || ts.Before(from) || ts.After(to) {
			continue
		}
		ev := classify(m[7], m[8])
		if ev == "" || namesOtherWorkspace(m[8], want) {
			continue
		}
		out = append(out, trace.Line{TS: ts.UTC(), Kind: "host", Role: "host", Event: ev, Text: trace.Clip(line, 300), File: path})
	}
	return out, span
}

func lineTime(m []string, year int, start time.Time) (time.Time, bool) {
	t, err := time.ParseInLocation("20060102150405.000000", strconv.Itoa(year)+m[1]+m[2]+m[3]+m[4]+m[5]+"."+m[6], time.Local)
	if err != nil {
		return time.Time{}, false
	}
	if !start.IsZero() && t.Before(start.Add(-24*time.Hour)) { // the file ran across New Year
		t = t.AddDate(1, 0, 0)
	}
	return t, true
}

// classify returns the short event code of a line worth keeping, or "".
func classify(src, msg string) string {
	switch {
	case strings.Contains(src, "mcp_manager") && shipSrvRE.MatchString(msg):
		switch {
		case strings.Contains(msg, "stop mcp instance"), strings.Contains(msg, "Failed to close MCP instance"):
			return "mcp_stop"
		case strings.Contains(msg, "closed unexpectedly"):
			return "mcp_closed"
		case strings.Contains(msg, "start"), strings.Contains(msg, "connect"):
			return "mcp_start"
		}
		return "other"
	case agentRE.MatchString(msg):
		return "subagent_start"
	case strings.Contains(src, "conversation_manager") && strings.Contains(msg, "Streaming subagent updates"):
		return "subagent_start"
	}
	return ""
}

// namesOtherWorkspace reports whether the line names a project path other than want.
func namesOtherWorkspace(msg, want string) bool {
	for _, m := range pathRE.FindAllStringSubmatch(msg, -1) {
		p := normWorkspace(m[1])
		if p != want && !strings.HasPrefix(p, want+"/") && strings.HasPrefix(p, "/home/") && strings.Count(p, "/") >= 4 {
			return true
		}
	}
	return false
}

// limitedReader reads at most n bytes of f.
type limitedReader struct {
	f *os.File
	n int64
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, os.ErrClosed
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.f.Read(p)
	l.n -= int64(n)
	return n, err
}

// GeminiBases are the .gemini directories to look in: the home directory's and, in
// WSL, every Windows profile's.
func GeminiBases() []string {
	r := CurrentRoots()
	var out []string
	if r.Home != "" {
		out = append(out, filepath.Join(r.Home, ".gemini"))
	}
	if r.WSL && r.Windows != "" {
		m, _ := filepath.Glob(filepath.Join(r.Windows, "Users", "*", ".gemini"))
		out = append(out, m...)
	}
	return out
}

func inWSL() bool {
	if os.Getenv("WSL_DISTRO_NAME") != "" {
		return true
	}
	b, err := os.ReadFile("/proc/version")
	return err == nil && strings.Contains(strings.ToLower(string(b)), "microsoft")
}
