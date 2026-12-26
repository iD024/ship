package journey

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/runner"
)

//go:embed driver.mjs
var driver []byte

// startWait is how long the app may take to answer.
var startWait = 60 * time.Second

const (
	journeyWait = 3 * time.Minute
	stopGrace   = time.Second // shorter than the grace SHIP gives this command
	appLines    = 20          // of the app's output, when it didn't start
)

// Browser is what drives the pages: node, the folder with the browser packages, and the
// browsers to try, best first.
type Browser struct {
	Node string
	Dir  string
	Exes []string

	Started   func(pid, pgid int) // told when the app's own process starts
	noSandbox bool                // tests running as root only
}

// Outcome of a journey.
type Outcome string

const (
	Passed      Outcome = "passed"
	Failed      Outcome = "failed"
	Unavailable Outcome = "unavailable" // there was no working browser: neither a pass nor a failure
)

// Finding is one thing the browser saw. Step is the step it stopped (from 1), or 0.
type Finding struct {
	Kind   string `json:"kind"`
	Width  int    `json:"width"`
	Step   int    `json:"step"`
	Text   string `json:"text"`
	widths []int
}

// Result of one run of a journey.
type Result struct {
	Journey  Journey
	Outcome  Outcome
	Fails    []Finding
	Notes    []Finding
	Why      string // Unavailable
	Duration time.Duration
}

// Run opens the app that is in root, does the journey at every width and stops everything it
// started. shots is the folder for a picture of the last page at each width, or "".
func Run(ctx context.Context, root string, a App, j Journey, b Browser, shots string) (res Result, err error) {
	res.Journey = j
	if p := slices.Concat(a.Problems(), j.Problems()); len(p) > 0 {
		return res, errors.New(strings.Join(p, "\n"))
	}
	start := time.Now()
	defer func() { res.Duration = time.Since(start) }()
	tmp, err := os.MkdirTemp("", "ship-journey-")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(tmp)

	base, stop, problem := open(ctx, root, a, tmp, b.Started)
	defer stop()
	if problem != "" {
		res.Outcome, res.Fails = Failed, []Finding{{Text: problem}}
		return res, ctx.Err()
	}
	found, err := drive(ctx, b, j, base, shots, tmp)
	if err != nil {
		return res, err
	}
	res.take(found)
	return res, nil
}

// open serves the app and returns its address and what stops it. problem says why it didn't
// come up.
func open(ctx context.Context, root string, a App, tmp string, started func(pid, pgid int)) (base string, stop func(), problem string) {
	if a.Static != "" {
		return serve(root, a.Static)
	}
	nothing := func() {}
	env := os.Environ()
	addr := a.URL
	if strings.Contains(addr, "$PORT") {
		port, err := freePort()
		if err != nil {
			return "", nothing, "there is no free port: " + err.Error()
		}
		addr = strings.Replace(addr, "$PORT", port, 1)
		env = append(slices.DeleteFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "PORT=") }), "PORT="+port)
	}
	addr = strings.TrimRight(addr, "/")
	u, err := url.Parse(addr)
	if err != nil {
		return "", nothing, err.Error()
	}
	if answers(u.Host) {
		return "", nothing, fmt.Sprintf("port %s is already in use, so the journey would test another program. Stop that program, or write $PORT in the app's url and let the app use it", u.Port())
	}

	appCtx, cancel := context.WithCancel(ctx)
	ended := make(chan runner.Result, 1)
	log := filepath.Join(tmp, "app.log")
	go func() {
		ended <- runner.Run(appCtx, runner.Spec{Command: a.Start, Dir: root, Env: env, OutputPath: log, Timeout: startWait + journeyWait, Grace: stopGrace, OnStart: started})
	}()
	gone := false
	stop = func() {
		cancel()
		if !gone {
			<-ended
		}
	}
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	late := time.After(startWait)
	for {
		if resp, err := client.Get(addr + "/"); err == nil {
			resp.Body.Close()
			return addr, stop, ""
		}
		select {
		case r := <-ended:
			gone = true
			if ctx.Err() != nil {
				return "", stop, "stopped"
			}
			return "", stop, fmt.Sprintf("the app stopped before it answered: `%s` ended with exit code %d.%s", a.Start, r.Exit, tail(log))
		case <-late:
			return "", stop, fmt.Sprintf("the app didn't answer at %s within %d s. Does `%s` use the PORT it is given?%s", addr, int(startWait.Seconds()), a.Start, tail(log))
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// serve serves a folder of finished files.
func serve(root, folder string) (base string, stop func(), problem string) {
	stop = func() {}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", stop, err.Error()
	}
	dir, err := filepath.EvalSymlinks(filepath.Join(realRoot, filepath.FromSlash(folder)))
	if err != nil {
		return "", stop, fmt.Sprintf("the folder %s isn't there", folder)
	}
	if r, err := filepath.Rel(realRoot, dir); err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", stop, fmt.Sprintf("the folder %s is outside the project", folder)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", stop, err.Error()
	}
	s := &http.Server{Handler: http.FileServer(http.Dir(dir))}
	go s.Serve(l)
	return "http://" + l.Addr().String(), func() { s.Close() }, ""
}

func freePort() (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer l.Close()
	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port), nil
}

func answers(host string) bool {
	c, err := net.DialTimeout("tcp", host, time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// tail is the end of the app's output.
func tail(log string) string {
	b, _ := os.ReadFile(log)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if lines[0] == "" && len(lines) == 1 {
		return " It printed nothing."
	}
	return " Its last output:\n" + strings.Join(lines[max(0, len(lines)-appLines):], "\n")
}

// drive runs the browser script and returns what it found.
func drive(ctx context.Context, b Browser, j Journey, base, shots, tmp string) ([]Finding, error) {
	script, err := b.script()
	if err != nil {
		return nil, err
	}
	if shots != "" {
		if shots, err = filepath.Abs(shots); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(shots, 0o755); err != nil {
			return nil, err
		}
	}
	steps := make([]Step, len(j.Steps))
	for i, s := range j.Steps {
		if steps[i], err = ParseStep(s); err != nil {
			return nil, err
		}
	}
	job, _ := json.Marshal(map[string]any{"id": j.ID, "base": base, "browsers": b.Exes, "sandbox": !b.noSandbox, "widths": j.Widths(), "shots": shots, "steps": steps})
	in, out := filepath.Join(tmp, "job.json"), filepath.Join(tmp, "found.jsonl")
	if err := os.WriteFile(in, job, 0o600); err != nil {
		return nil, err
	}
	env := append(os.Environ(), "SHIP_NODE="+b.Node, "SHIP_DRIVER="+script, "SHIP_JOB="+in)
	r := runner.Run(ctx, runner.Spec{Command: `exec "$SHIP_NODE" "$SHIP_DRIVER" <"$SHIP_JOB"`, Dir: tmp, Env: env, OutputPath: out, Timeout: journeyWait, Grace: stopGrace})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		return nil, err
	}
	var found []Finding
	var other []string // what the script didn't mean to say
	done := false
	for sc := bufio.NewScanner(bytes.NewReader(raw)); sc.Scan(); {
		var f Finding
		if json.Unmarshal(sc.Bytes(), &f) != nil || f.Kind == "" {
			other = append(other, sc.Text())
			continue
		}
		done = done || f.Kind == "done" || f.Kind == "unavailable"
		found = append(found, f)
	}
	if !done {
		// The script or the browser broke down. That says nothing about the app.
		why := fmt.Sprintf("the browser stopped (%s)", r.Outcome)
		if i := slices.IndexFunc(other, func(l string) bool { return strings.Contains(l, "Error") }); i >= 0 {
			why += ": " + strings.TrimSpace(other[i])
		}
		return []Finding{{Kind: "unavailable", Text: why}}, nil
	}
	return found, nil
}

// script is the path of the browser script, next to the packages it uses.
func (b Browser) script() (string, error) {
	sum := sha256.Sum256(driver)
	p := filepath.Join(b.Dir, "driver-"+hex.EncodeToString(sum[:4])+".mjs")
	if have, err := os.ReadFile(p); err == nil && bytes.Equal(have, driver) {
		return p, nil
	}
	return p, fsx.WriteFileAtomic(p, driver, 0o600)
}

// take sorts what the browser found; the same at both widths is said once.
func (r *Result) take(found []Finding) {
	r.Outcome = Passed
	for _, f := range found {
		list := &r.Notes
		switch f.Kind {
		case "unavailable":
			r.Outcome, r.Why, r.Fails, r.Notes = Unavailable, f.Text, nil, nil
			return
		case "fail":
			r.Outcome, list = Failed, &r.Fails
		case "note":
		default:
			continue
		}
		if i := slices.IndexFunc(*list, func(o Finding) bool { return o.Step == f.Step && o.Text == f.Text }); i >= 0 {
			(*list)[i].widths = append((*list)[i].widths, f.Width)
			continue
		}
		f.widths = []int{f.Width}
		*list = append(*list, f)
	}
}

func (r Result) String() string {
	var b strings.Builder
	name := r.Journey.ID + " " + r.Journey.Title
	switch r.Outcome {
	case Unavailable:
		return fmt.Sprintf("NOT CHECKED %s: %s\n", name, r.Why)
	case Passed:
		fmt.Fprintf(&b, "PASS %s (%d steps at %s, %.1f s)\n", name, len(r.Journey.Steps), at(r.Journey.Widths()), r.Duration.Seconds())
	default:
		fmt.Fprintf(&b, "FAIL %s\n", name)
	}
	for _, f := range r.Fails {
		b.WriteString("- " + r.line(f) + "\n")
	}
	for _, f := range r.Notes {
		b.WriteString("note: " + r.line(f) + "\n")
	}
	return b.String()
}

func (r Result) line(f Finding) string {
	s := f.Text
	if f.Step > 0 && f.Step <= len(r.Journey.Steps) {
		s = fmt.Sprintf("step %d, %s: %s", f.Step, r.Journey.Steps[f.Step-1], f.Text)
	}
	if len(f.widths) > 0 && !slices.Contains(f.widths, 0) {
		s += " (at " + at(f.widths) + ")"
	}
	return s
}

func at(ws []int) string {
	var out []string
	for _, w := range ws {
		out = append(out, strconv.Itoa(w))
	}
	return strings.Join(out, " and ") + " px"
}
