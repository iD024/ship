// Package runner runs one command so that it cannot hang the caller:
// no stdin, no shell profile, its own process group, a deadline, an idle limit,
// an output cap, and a group kill (TERM then KILL) when the main process exits or a limit hits.
//
// Output goes straight to a file, never through a pipe, so a background child that
// keeps stdout open cannot block completion.
package runner

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/iD024/ship/internal/fsx"
)

// Outcome of the process itself (not of the tests it ran).
type Outcome string

const (
	Exited      Outcome = "exited"
	TimedOut    Outcome = "timeout"
	IdleTimeout Outcome = "idle_timeout"
	OutputLimit Outcome = "output_limit"
	Canceled    Outcome = "canceled"
	StartError  Outcome = "start_error"
)

// Spec describes one run.
type Spec struct {
	Command    string        // run with: bash --noprofile --norc -c Command
	Dir        string        // working directory
	Env        []string      // base environment (default os.Environ()); non-interactive vars are added on top
	OutputPath string        // combined stdout+stderr goes here
	Timeout    time.Duration // total deadline (default 10m)
	Idle       time.Duration // max time without new output (0 = off)
	MaxOutput  int64         // bytes; 0 = 16 MiB
	Grace      time.Duration // TERM -> KILL grace (default 3s)
	OnStart    func(pid, pgid int)
}

// Result of a run.
type Result struct {
	Outcome     Outcome       `json:"outcome"`
	Exit        int           `json:"exit"`
	Duration    time.Duration `json:"duration_ns"`
	OutputBytes int64         `json:"output_bytes"`
	Survivors   int           `json:"survivors"` // processes left in the group after the main process ended (all killed)
	PID         int           `json:"pid"`
	PGID        int           `json:"pgid"`
	Error       string        `json:"error,omitempty"`
}

// NonInteractiveEnv is added to every command's environment.
var NonInteractiveEnv = []string{
	"PAGER=cat", "GIT_PAGER=cat", "MANPAGER=cat", "SYSTEMD_PAGER=",
	"GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "EDITOR=true", "VISUAL=true", "GIT_ASKPASS=",
	"SSH_ASKPASS=", "DEBIAN_FRONTEND=noninteractive", "CI=true", "NO_COLOR=1", "TERM=dumb",
	"SHIP_RUN=1",
}

func buildEnv(base []string) []string {
	if base == nil {
		base = os.Environ()
	}
	drop := map[string]bool{"BASH_ENV": true, "ENV": true, "PROMPT_COMMAND": true}
	for _, kv := range NonInteractiveEnv {
		drop[kv[:strings.IndexByte(kv, '=')]] = true
	}
	out := make([]string, 0, len(base)+len(NonInteractiveEnv))
	for _, kv := range base {
		if i := strings.IndexByte(kv, '='); i > 0 && drop[kv[:i]] {
			continue
		}
		out = append(out, kv)
	}
	return append(out, NonInteractiveEnv...)
}

// Run executes spec and always returns; it never leaves the process group running.
func Run(ctx context.Context, s Spec) Result {
	if s.Timeout <= 0 {
		s.Timeout = 10 * time.Minute
	}
	if s.MaxOutput <= 0 {
		s.MaxOutput = 16 << 20
	}
	if s.Grace <= 0 {
		s.Grace = 3 * time.Second
	}
	start := time.Now()
	res := Result{}
	out, err := os.OpenFile(s.OutputPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		res.Outcome, res.Error, res.Exit = StartError, err.Error(), -1
		return res
	}
	defer out.Close()

	cmd := exec.Command("bash", "--noprofile", "--norc", "-c", s.Command)
	cmd.Dir = s.Dir
	cmd.Env = buildEnv(s.Env)
	cmd.Stdin = nil // /dev/null
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		res.Outcome, res.Error, res.Exit = StartError, err.Error(), -1
		res.Duration = time.Since(start)
		return res
	}
	res.PID = cmd.Process.Pid
	res.PGID = cmd.Process.Pid // Setpgid with Pgid 0 => pgid == pid
	if s.OnStart != nil {
		s.OnStart(res.PID, res.PGID)
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	deadline := time.NewTimer(s.Timeout)
	defer deadline.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	lastSize, lastChange := int64(0), time.Now()
	var waitErr error
	var limit Outcome

loop:
	for {
		select {
		case waitErr = <-done:
			break loop
		case <-ctx.Done():
			limit = Canceled
		case <-deadline.C:
			limit = TimedOut
		case <-tick.C:
			if st, err := out.Stat(); err == nil {
				if st.Size() != lastSize {
					lastSize, lastChange = st.Size(), time.Now()
				}
				if st.Size() > s.MaxOutput {
					limit = OutputLimit
				}
			}
			if s.Idle > 0 && time.Since(lastChange) > s.Idle {
				limit = IdleTimeout
			}
		}
		if limit != "" {
			killGroup(res.PGID, s.Grace)
			waitErr = <-done
			break loop
		}
	}

	// Main process has exited. Anything still in its group is a leftover child: stop it.
	if limit == "" {
		if m := fsx.GroupMembers(res.PGID); len(m) > 0 {
			res.Survivors = len(m)
			killGroup(res.PGID, s.Grace)
		}
		res.Outcome = Exited
	} else {
		res.Outcome = limit
	}
	res.Exit = exitCode(waitErr)
	if st, err := out.Stat(); err == nil {
		res.OutputBytes = st.Size()
	}
	if res.OutputBytes > s.MaxOutput {
		if res.Outcome == Exited {
			res.Outcome = OutputLimit
		}
		if err := out.Truncate(s.MaxOutput); err != nil {
			res.Error = err.Error()
		}
		res.OutputBytes = s.MaxOutput
	}
	res.Duration = time.Since(start)
	return res
}

// killGroup sends TERM to the group, waits up to grace for it to empty, then KILLs it.
func killGroup(pgid int, grace time.Duration) {
	if pgid <= 0 {
		return
	}
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	_ = syscall.Kill(-pgid, syscall.SIGCONT)
	end := time.Now().Add(grace)
	for time.Now().Before(end) {
		if len(fsx.GroupMembers(pgid)) == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	for i := 0; i < 40 && len(fsx.GroupMembers(pgid)) > 0; i++ {
		time.Sleep(25 * time.Millisecond)
	}
}

// KillGroup is exported for recovery of runs whose owner died.
func KillGroup(pgid int, grace time.Duration) { killGroup(pgid, grace) }

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return ee.ExitCode()
	}
	return -1
}
