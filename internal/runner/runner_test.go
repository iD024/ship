package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/fsx"
)

func run(t *testing.T, cmd string, mod func(*Spec)) (Result, string) {
	t.Helper()
	dir := t.TempDir()
	out := filepath.Join(dir, "out.log")
	s := Spec{Command: cmd, Dir: dir, OutputPath: out, Timeout: 20 * time.Second, Idle: 10 * time.Second, MaxOutput: 1 << 20, Grace: 500 * time.Millisecond}
	if mod != nil {
		mod(&s)
	}
	r := Run(context.Background(), s)
	b, _ := os.ReadFile(out)
	return r, string(b)
}

func TestSimpleCommand(t *testing.T) {
	r, out := run(t, "echo hello; exit 3", nil)
	if r.Outcome != Exited || r.Exit != 3 || !strings.Contains(out, "hello") {
		t.Fatalf("got %+v out=%q", r, out)
	}
}

func TestBackgroundChildDoesNotHang(t *testing.T) {
	start := time.Now()
	r, out := run(t, "echo ok; sleep 600 &", nil)
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %v, want <= 3s", d)
	}
	if r.Outcome != Exited || r.Exit != 0 || !strings.Contains(out, "ok") {
		t.Fatalf("got %+v out=%q", r, out)
	}
	if r.Survivors != 1 {
		t.Fatalf("want 1 survivor killed, got %d", r.Survivors)
	}
	if m := fsx.GroupMembers(r.PGID); len(m) != 0 {
		t.Fatalf("group still has members %v", m)
	}
}

func TestChildHoldingStdoutDoesNotHang(t *testing.T) {
	start := time.Now()
	r, _ := run(t, "(sleep 600; echo late) & echo main-done", nil)
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %v", d)
	}
	if r.Exit != 0 {
		t.Fatalf("got %+v", r)
	}
}

func TestDeadline(t *testing.T) {
	start := time.Now()
	r, _ := run(t, "sleep 600", func(s *Spec) { s.Timeout = time.Second })
	if d := time.Since(start); d > 4*time.Second {
		t.Fatalf("took %v", d)
	}
	if r.Outcome != TimedOut {
		t.Fatalf("got %+v", r)
	}
	if m := fsx.GroupMembers(r.PGID); len(m) != 0 {
		t.Fatalf("group still has members %v", m)
	}
}

func TestIdleLimit(t *testing.T) {
	r, out := run(t, "echo start; sleep 600", func(s *Spec) { s.Idle = time.Second })
	if r.Outcome != IdleTimeout || !strings.Contains(out, "start") {
		t.Fatalf("got %+v out=%q", r, out)
	}
}

func TestStdinIsClosed(t *testing.T) {
	start := time.Now()
	r, out := run(t, "read x; echo \"got[$x]\"", nil)
	if time.Since(start) > 2*time.Second || !strings.Contains(out, "got[]") {
		t.Fatalf("got %+v out=%q", r, out)
	}
}

func TestOutputLimit(t *testing.T) {
	r, _ := run(t, "yes", func(s *Spec) { s.MaxOutput = 256 << 10 })
	if r.Outcome != OutputLimit {
		t.Fatalf("got %+v", r)
	}
}

func TestTermIgnoredEscalatesToKill(t *testing.T) {
	start := time.Now()
	r, _ := run(t, "trap '' TERM; sleep 600", func(s *Spec) { s.Timeout = time.Second })
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
	if r.Outcome != TimedOut {
		t.Fatalf("got %+v", r)
	}
	if m := fsx.GroupMembers(r.PGID); len(m) != 0 {
		t.Fatalf("group still has members %v", m)
	}
}

func TestCancel(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(300 * time.Millisecond); cancel() }()
	start := time.Now()
	r := Run(ctx, Spec{Command: "sleep 600", Dir: dir, OutputPath: filepath.Join(dir, "o"), Timeout: time.Minute, Grace: 200 * time.Millisecond})
	if time.Since(start) > 3*time.Second || r.Outcome != Canceled {
		t.Fatalf("got %+v", r)
	}
}

func TestShellProfileNotLoaded(t *testing.T) {
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, ".bashrc"), []byte("echo PROFILE_LOADED\n"), 0o644)
	os.WriteFile(filepath.Join(home, ".bash_profile"), []byte("echo PROFILE_LOADED\n"), 0o644)
	_, out := run(t, "echo body; git var GIT_EDITOR; echo pager=$PAGER", func(s *Spec) { s.Env = append(os.Environ(), "HOME="+home) })
	if strings.Contains(out, "PROFILE_LOADED") {
		t.Fatalf("profile loaded: %q", out)
	}
	if !strings.Contains(out, "pager=cat") || !strings.Contains(out, "true") {
		t.Fatalf("non-interactive env missing: %q", out)
	}
}

func TestStartError(t *testing.T) {
	r, _ := run(t, "x", func(s *Spec) { s.Dir = "/nonexistent/dir" })
	if r.Outcome != StartError {
		t.Fatalf("got %+v", r)
	}
}

func TestFastOutputLimit(t *testing.T) {
	r, out := run(t, "printf 'too much'", func(s *Spec) { s.MaxOutput = 3 })
	if r.Outcome != OutputLimit || out != "too" {
		t.Fatalf("%+v %q", r, out)
	}
}
