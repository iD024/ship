package journey

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const port = "http://localhost:$PORT"

// node stands in for node and the browser script: it writes these lines.
func node(t *testing.T, script string) Browser {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "node")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return Browser{Node: p, Dir: dir}
}

const allDone = `echo '{"kind":"done"}'`

// server is an app of one line: it answers on PORT, from a child of the shell, as npm start
// does. Its command line names tag, so that a leftover can be found.
func server(tag string) App {
	return App{Start: `sh -c 'node -e "require(\"http\").createServer((q,s)=>s.end(\"hi\")).listen(process.env.PORT)" ` + tag + `; true'`, URL: port}
}

func leftover(tag string) bool {
	return exec.Command("pgrep", "-f", tag).Run() == nil
}

func mustRun(t *testing.T, ctx context.Context, root string, a App, j Journey, b Browser) Result {
	t.Helper()
	r, err := Run(ctx, root, a, j, b, "")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRunStopsTheApp(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		script string
		want   Outcome
	}{
		"pass": {allDone, Passed},
		"fail": {`echo '{"kind":"fail","width":360,"step":2,"text":"no"}'; ` + allDone, Failed},
	} {
		tag := "ship-test-app-" + name + "-" + filepath.Base(t.TempDir())
		b, group := node(t, c.script), 0
		b.Started = func(_, pgid int) { group = pgid }
		r := mustRun(t, context.Background(), t.TempDir(), server(tag), good(), b)
		if r.Outcome != c.want || group == 0 {
			t.Errorf("%s: %s", name, r)
		}
		if leftover(tag) {
			t.Errorf("%s: the app still runs", name)
		}
	}
	tag := "ship-test-app-cancel-" + filepath.Base(t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	if _, err := Run(ctx, t.TempDir(), server(tag), good(), node(t, "sleep 60"), ""); err == nil {
		t.Error("a cancelled run has a result")
	}
	if leftover(tag) {
		t.Error("cancel: the app still runs")
	}
}

func TestRunAppThatDoesNotStart(t *testing.T) {
	t.Parallel()
	r := mustRun(t, context.Background(), t.TempDir(), App{Start: "for i in $(seq 30); do echo line $i; done; exit 3", URL: port}, good(), node(t, allDone))
	s := r.String()
	if r.Outcome != Failed || !strings.Contains(s, "exit code 3") || !strings.Contains(s, "line 30") || !strings.Contains(s, "line 11\n") || strings.Contains(s, "line 10\n") {
		t.Fatalf("%s", s)
	}
}

func TestRunAppThatNeverAnswers(t *testing.T) {
	old := startWait
	startWait = 500 * time.Millisecond
	defer func() { startWait = old }()
	r := mustRun(t, context.Background(), t.TempDir(), App{Start: "echo hello; sleep 60", URL: port}, good(), node(t, allDone))
	if s := r.String(); r.Outcome != Failed || !strings.Contains(s, "didn't answer") || !strings.Contains(s, "PORT") || !strings.Contains(s, "hello") {
		t.Fatalf("%s", s)
	}
}

// Another program on the app's fixed port would be tested in its place.
func TestRunBusyPort(t *testing.T) {
	t.Parallel()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	r := mustRun(t, context.Background(), t.TempDir(), App{Start: "sleep 60", URL: "http://" + l.Addr().String()}, good(), node(t, allDone))
	if s := r.String(); r.Outcome != Failed || !strings.Contains(s, "already in use") {
		t.Fatalf("%s", s)
	}
}

func TestRunStaticFolder(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, folder := range []string{"none", "out"} {
		if folder == "out" {
			if err := os.Symlink(t.TempDir(), filepath.Join(root, folder)); err != nil {
				t.Fatal(err)
			}
		}
		if r := mustRun(t, context.Background(), root, App{Static: folder}, good(), node(t, allDone)); r.Outcome != Failed {
			t.Errorf("%s: %s", folder, r)
		}
	}
}

// A browser that breaks down says nothing about the app.
func TestRunBrokenBrowserIsUnavailable(t *testing.T) {
	t.Parallel()

	for want, script := range map[string]string{
		"libnss3":           `echo '{"kind":"unavailable","text":"libnss3 is missing"}'`,
		"Cannot find":       `echo 'Error: Cannot find package'; exit 1`,
		"the browser stopp": `echo '{"kind":"fail","width":360,"text":"half"}'; exit 7`,
	} {
		r := mustRun(t, context.Background(), ".", App{Static: "testdata"}, good(), node(t, script))
		if s := r.String(); r.Outcome != Unavailable || !strings.HasPrefix(s, "NOT CHECKED J1") || !strings.Contains(s, want) || len(r.Fails) > 0 {
			t.Errorf("%s: %s", want, s)
		}
	}
}

func TestResultWords(t *testing.T) {
	r := Result{Journey: good(), Duration: 1500 * time.Millisecond}
	r.take([]Finding{{Kind: "note", Width: 360, Text: "n"}, {Kind: "fail", Width: 360, Step: 3, Text: "not there"}, {Kind: "fail", Width: 1280, Step: 3, Text: "not there"}, {Kind: "fail", Width: 1280, Text: "script error: x"}, {Kind: "done"}})
	want := "FAIL J1 Fill a basket\n- step 3, see \"1 item\": not there (at 360 and 1280 px)\n- script error: x (at 1280 px)\nnote: n (at 360 px)\n"
	if r.String() != want {
		t.Errorf("got\n%swant\n%s", r, want)
	}
	r = Result{Journey: good(), Duration: 1500 * time.Millisecond}
	if r.take([]Finding{{Kind: "done"}}); r.String() != "PASS J1 Fill a basket (3 steps at 360 and 1280 px, 1.5 s)\n" {
		t.Errorf("%s", r)
	}
}
