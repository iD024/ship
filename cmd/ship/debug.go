package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/iD024/ship/internal/diagnose"
	"github.com/iD024/ship/internal/engine"
	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/secrets"
	"github.com/iD024/ship/internal/trace"
)

// 0.3.8 debugging commands. They read the store and the trace for the owner; nothing
// here reaches an agent.

// dispatchDebug handles the 0.3.8 commands; handled is false for any other command.
func dispatchDebug(ctx context.Context, e *engine.Engine, cmd string, args []string) (handled bool, err error) {
	switch cmd {
	case "timeline":
		return true, cmdTimeline(ctx, e, args)
	case "watch":
		return true, cmdWatch(ctx, e, args)
	case "diagnose":
		return true, cmdDiagnose(ctx, e, args)
	case "debug":
		return true, cmdDebug(ctx, e, args)
	}
	return false, nil
}

// scopeFlags are the flags every reading command takes: [ITEM] [--spec PATH] [--last]
// [--since 2h] [--project DIR].
type scopeFlags struct {
	project, spec, since *string
	last                 *bool
}

func addScopeFlags(fs *flag.FlagSet) scopeFlags {
	return scopeFlags{
		project: fs.String("project", "", "repository path (default: current directory)"),
		spec:    fs.String("spec", "", "the newest run of this spec"),
		since:   fs.String("since", "", "every item active in this long (e.g. 2h, 30m)"),
		last:    fs.Bool("last", false, "the newest item, or its whole spec run (the default)"),
	}
}

func (s scopeFlags) scope(fs *flag.FlagSet) (engine.DebugScope, error) {
	sc := engine.DebugScope{Project: cwdRepo(*s.project), Spec: *s.spec, Item: fs.Arg(0)}
	if *s.since != "" {
		d, err := time.ParseDuration(*s.since)
		if err != nil || d <= 0 {
			return sc, fmt.Errorf("--since %q: use a duration like 2h or 30m", *s.since)
		}
		sc.Since = d
	}
	n := 0
	for _, b := range []bool{sc.Item != "", sc.Spec != "", sc.Since > 0, *s.last} {
		if b {
			n++
		}
	}
	if n > 1 || fs.NArg() > 1 {
		return sc, errors.New("give one of ITEM, --spec PATH, --last or --since D")
	}
	return sc, nil
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

const debugUsage = `usage: ship debug SUBCOMMAND
  ship debug bundle [ITEM|--spec PATH|--last|--since D] [--project DIR]
                                 one redacted markdown file with the whole timeline in .ship/debug/ to attach to a report
  ship debug clean --older 14d   remove old trace rotations, crash reports, full answers and bundles
  ship debug on [--full|--deep]  trace on; --full keeps whole answers and --deep the flight recorder for 24 h
  ship debug off                 trace off (also full and deep)
  ship debug dump                ask live SHIP servers for a goroutine dump (SIGUSR1)
`

func cmdDebug(ctx context.Context, e *engine.Engine, args []string) error {
	if len(args) == 0 {
		fmt.Print(debugUsage)
		return nil
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "bundle":
		return debugBundle(ctx, e, rest)
	case "clean", "on", "off", "dump":
		if e.Actor != "user" {
			return errors.New("`ship debug " + sub + "` is the owner's: run it yourself in your own terminal, not from an agent")
		}
	default:
		fmt.Print(debugUsage)
		return fmt.Errorf("unknown debug subcommand %q", sub)
	}
	switch sub {
	case "clean":
		return debugClean(e, rest)
	case "on", "off":
		return debugSwitch(e, sub, rest)
	}
	return debugDump(e)
}

// ---- on / off ----

func debugSwitch(e *engine.Engine, sub string, args []string) error {
	fs := flag.NewFlagSet("debug "+sub, flag.ContinueOnError)
	full := fs.Bool("full", false, "keep each answer's whole text for 24 h")
	deep := fs.Bool("deep", false, "keep the runtime flight recorder for 24 h")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	if sub == "off" {
		if *full || *deep {
			return errors.New("ship debug off takes no flags")
		}
		if err := trace.SaveSettings(e.Home, trace.Settings{Off: true}); err != nil {
			return err
		}
	} else {
		s := trace.LoadSettings(e.Home)
		s.Off = false
		now := time.Now()
		if *full {
			s.FullUntil = now.Add(trace.AutoOff)
		}
		if *deep {
			s.DeepUntil = now.Add(trace.AutoOff)
		}
		if err := trace.SaveSettings(e.Home, s); err != nil {
			return err
		}
	}
	fmt.Println(settingsWords(trace.LoadSettings(e.Home), time.Now()))
	return nil
}

func settingsWords(s trace.Settings, now time.Time) string {
	if s.Off {
		return "Tracing is off for every project (ship debug on turns it back on)."
	}
	out := "Tracing is on."
	until := func(name string, t time.Time) string {
		if now.Before(t) {
			return fmt.Sprintf(" %s on until %s (auto-off).", name, t.Local().Format("Mon 15:04"))
		}
		return fmt.Sprintf(" %s off.", name)
	}
	return out + until("Full answers", s.FullUntil) + until("Flight recorder", s.DeepUntil)
}

// ---- clean ----

func parseAge(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errors.New("give --older 14d (days, or a Go duration like 72h)")
	}
	if strings.HasSuffix(s, "d") {
		n, err := strconv.ParseFloat(strings.TrimSuffix(s, "d"), 64)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("--older %q: use 14d or 72h", s)
		}
		return time.Duration(n * float64(24*time.Hour)), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("--older %q: use 14d or 72h", s)
	}
	return d, nil
}

// debugDirs are the trace directories: the store root and every projects/<pid>/.
func debugDirs(home string) []string {
	dirs := []string{home}
	ents, _ := os.ReadDir(filepath.Join(home, "projects"))
	for _, en := range ents {
		if en.IsDir() {
			dirs = append(dirs, filepath.Join(home, "projects", en.Name()))
		}
	}
	return dirs
}

// projectRoots are the repositories the store knows (their project.json "root").
func projectRoots(home string) []string {
	var out []string
	ents, _ := os.ReadDir(filepath.Join(home, "projects"))
	for _, en := range ents {
		var m struct {
			Root string `json:"root"`
		}
		if b, err := os.ReadFile(filepath.Join(home, "projects", en.Name(), "project.json")); err == nil {
			_ = json.Unmarshal(b, &m)
		}
		if m.Root != "" {
			out = append(out, m.Root)
		}
	}
	return out
}

func debugClean(e *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("debug clean", flag.ContinueOnError)
	older := fs.String("older", "", "remove files older than this (14d, 72h)")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	age, err := parseAge(*older)
	if err != nil {
		return err
	}
	removed, freed := cleanOld(e.Home, projectRoots(e.Home), age, time.Now(), os.Stdout)
	if removed == 0 {
		fmt.Println("nothing older than", *older, "to remove")
		return nil
	}
	fmt.Printf("removed %d file%s, %s\n", removed, plural(removed), humanBytes(freed))
	return nil
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func humanBytes(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// cleanOld removes trace rotations, crash and trace-full files, journey pictures and bundles older than
// age. It never touches trace.jsonl itself or any other record.
func cleanOld(home string, roots []string, age time.Duration, now time.Time, w *os.File) (int, int64) {
	cut := now.Add(-age)
	n, freed := 0, int64(0)
	rm := func(p string, fi os.FileInfo) {
		if fi.IsDir() || !fi.ModTime().Before(cut) {
			return
		}
		if os.Remove(p) == nil {
			n++
			freed += fi.Size()
			fmt.Fprintln(w, "removed", p)
		}
	}
	for _, d := range debugDirs(home) {
		for i := 1; i <= 9; i++ {
			p := filepath.Join(d, fmt.Sprintf("%s.%d", trace.File, i))
			if fi, err := os.Lstat(p); err == nil {
				rm(p, fi)
			}
		}
		for _, sub := range []string{trace.CrashDir, trace.FullDir, "shots/*"} {
			files, _ := filepath.Glob(filepath.Join(d, sub, "*"))
			for _, p := range files {
				if fi, err := os.Lstat(p); err == nil {
					rm(p, fi)
				}
			}
		}
	}
	for _, r := range roots {
		ents, _ := os.ReadDir(filepath.Join(r, ".ship", "debug"))
		for _, en := range ents {
			if !strings.HasPrefix(en.Name(), "bundle-") {
				continue
			}
			if fi, err := en.Info(); err == nil {
				rm(filepath.Join(r, ".ship", "debug", en.Name()), fi)
			}
		}
	}
	return n, freed
}

// ---- dump ----

func debugDump(e *engine.Engine) error {
	cut := time.Now().Add(-48 * time.Hour)
	lines := trace.Read(e.Home)
	state := map[int]string{} // pid -> last event
	for _, l := range lines {
		if l.Kind != trace.KindServer || l.PID == 0 {
			continue
		}
		switch l.Event {
		case "start":
			if l.TS.After(cut) {
				state[l.PID] = "start"
			}
		case "exit", "stdin_closed", "signal":
			delete(state, l.PID)
		}
	}
	var sent []int
	for pid := range state {
		if !fsx.Alive(pid, "") || !shipProcess(pid) {
			continue
		}
		if syscall.Kill(pid, syscall.SIGUSR1) == nil {
			sent = append(sent, pid)
		}
	}
	if len(sent) == 0 {
		fmt.Println("no live SHIP servers found in the last 48 h")
		return nil
	}
	sort.Ints(sent)
	fmt.Printf("asked %d SHIP server%s for a goroutine dump (pid %s)\n", len(sent), plural(len(sent)), joinInts(sent))
	fmt.Println("dumps appear in", filepath.Join(e.Home, trace.CrashDir)+" (and in each project's crash/ folder)")
	return nil
}

func shipProcess(pid int) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	return err == nil && strings.Contains(string(bytes.ReplaceAll(b, []byte{0}, []byte(" "))), "ship")
}

// ---- bundle ----

func debugBundle(ctx context.Context, e *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("debug bundle", flag.ContinueOnError)
	sf := addScopeFlags(fs)
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	sc, err := sf.scope(fs)
	if err != nil {
		return err
	}
	sc.Git = true
	in, err := e.DebugInput(sc)
	if err != nil {
		return err
	}
	root := in.Root
	if root == "" {
		root = sc.Project
	}
	e.BundleFacts(in)
	path, err := writeBundle(ctx, root, in, time.Now())
	if err != nil {
		return err
	}
	fmt.Println(path)
	return nil
}

// writeBundle builds the bundle for in and writes it under root/.ship/debug/.
func writeBundle(ctx context.Context, root string, in *diagnose.Input, now time.Time) (string, error) {
	dir := filepath.Join(root, ".ship", "debug")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	// .ship/debug/ stays out of git: a .gitignore inside it holding * (the worktree
	// exclude list covers .ship/wt and .ship/runs only).
	gi := filepath.Join(dir, ".gitignore")
	if _, err := os.Stat(gi); err != nil {
		_ = os.WriteFile(gi, []byte("*\n"), 0o644)
	}
	body := bundleText(root, in)
	path := filepath.Join(dir, "bundle-"+now.Format("20060102-150405")+".md")
	return path, os.WriteFile(path, []byte(body), 0o644)
}

type section struct{ title, body string }

func bundleText(root string, in *diagnose.Input) string {
	var s []section
	s = append(s, section{"Versions", versionLines()})
	charter := "(no .ship/charter.json)"
	if b, err := os.ReadFile(filepath.Join(root, ".ship", "charter.json")); err == nil {
		charter = "```json\n" + string(b) + "\n```"
	}
	s = append(s, section{"Charter", charter})
	var sc strings.Builder
	sc.WriteString("Scope: " + in.Scope + "\n\n")
	for _, h := range diagnose.Header(in) {
		if strings.HasPrefix(h, "(degraded") {
			sc.WriteString(h + "\n")
		}
	}
	for _, it := range in.Items {
		fmt.Fprintf(&sc, "- %s %s %s: %s\n", it.ID, it.Part, it.Status, it.Request)
	}
	s = append(s, section{"Scope and items", sc.String()})
	s = append(s, section{"Findings", diagnose.RenderFindings(diagnose.Diagnose(in), in)})
	s = append(s, section{"Questions and replies", questionsAndReplies(in)}, section{"Tokens", in.Tokens})
	s = append(s, section{"Failing run output", failingRuns(in)})
	var host strings.Builder
	for _, l := range in.Lines {
		if l.Role == "host" {
			fmt.Fprintf(&host, "- %s %s %s %s\n", l.TS.Local().Format("15:04:05"), l.Kind, l.Event, l.Text)
		}
	}
	for _, n := range in.HostNotes {
		host.WriteString("- note: " + n + "\n")
	}
	s = append(s, section{"Host", host.String()})
	var tl bytes.Buffer
	diagnose.RenderTimeline(in, &tl)
	s = append(s, section{"Timeline", "```\n" + tl.String() + "\n```"})

	// Redact every section, then fit: a section over its share is cut, the timeline
	// (last) takes what is left.
	const head = "# SHIP debug bundle\n\n"
	var out strings.Builder
	out.WriteString(head)
	for _, sec := range s {
		body := secrets.Redact(sec.body)
		if strings.TrimSpace(body) == "" {
			body = "(none)"
		}
		room := bundleMax - out.Len() - len("## \n\n\n") - len(sec.title) - 64
		if sec.title == "Timeline" {
			// The timeline is kept whole: repeated rows are folded, not cut off.
			inner := fitTimeline(strings.TrimSuffix(strings.TrimPrefix(body, "```\n"), "\n```"), room-16)
			body = "```\n" + inner + "\n```"
		} else {
			most := bundleSectionMax
			if sec.title == "Findings" || sec.title == "Questions and replies" {
				most *= 2 // what the bundle is made for
			}
			room = min(room, most)
			if room < 200 {
				room = 200
			}
			body = truncateBytes(body, room, false)
		}
		out.WriteString("## " + sec.title + "\n\n" + body + "\n\n")
	}
	res := out.String()
	if len(res) > bundleMax {
		res = truncateBytes(res, bundleMax-32, false)
	}
	return res
}

// questionsAndReplies is what was asked of the owner and what they answered, oldest first.
func questionsAndReplies(in *diagnose.Input) string {
	var b strings.Builder
	if in.TalkNote != "" {
		b.WriteString(in.TalkNote + "\n")
	}
	for _, s := range in.Talk {
		fmt.Fprintf(&b, "- %s %s: %s\n", s.TS.Local().Format("Jan 2 15:04:05"), s.Who, s.Text)
	}
	return b.String()
}

func truncateBytes(s string, n int, closeFence bool) string {
	if len(s) <= n {
		return s
	}
	all := strings.Count(s, "\n")
	cut := max(0, n-64)
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	s = s[:cut]
	if i := strings.LastIndexByte(s, '\n'); i > 0 {
		s = s[:i]
	}
	s += fmt.Sprintf("\n… (truncated: %d more lines)", all-strings.Count(s, "\n"))
	if closeFence && strings.Count(s, "```")%2 == 1 {
		s += "\n```"
	}
	return s
}

func lastN(s string, n int) string {
	ls := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(ls) > n {
		ls = ls[len(ls)-n:]
	}
	return strings.Join(ls, "\n")
}

func joinInts(a []int) string {
	s := make([]string, len(a))
	for i, n := range a {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ", ")
}

// tracingLine is the CLI-only line `ship doctor` adds about the debug trace.
func tracingLine(e *engine.Engine, root string) string {
	if !e.TraceOn(root) {
		return `Tracing: off (SHIP_TRACE=off|ship debug off|"trace": false in .ship/project.json)`
	}
	s := trace.CachedSettings(e.Home)
	now := time.Now()
	onOff := func(b bool) string {
		if b {
			return "on"
		}
		return "off"
	}
	var storeSize int64
	files := 0
	for _, d := range debugDirs(e.Home) {
		storeSize += trace.Size(d)
		files += len(trace.Files(d))
	}
	proj := int64(0)
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	ents, _ := os.ReadDir(filepath.Join(e.Home, "projects"))
	for _, en := range ents {
		var m struct {
			Root string `json:"root"`
		}
		if b, err := os.ReadFile(filepath.Join(e.Home, "projects", en.Name(), "project.json")); err == nil && json.Unmarshal(b, &m) == nil && m.Root == root {
			proj = trace.Size(e.TraceDir(en.Name()))
		}
	}
	return fmt.Sprintf("Tracing: on (store %s in %d file%s; this project %s; full answers %s; flight recorder %s)",
		humanBytes(storeSize), files, plural(files), humanBytes(proj), onOff(s.Full(now)), onOff(s.Deep(now)))
}
