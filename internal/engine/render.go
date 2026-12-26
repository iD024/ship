package engine

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/iD024/ship/internal/connect"
	"github.com/iD024/ship/internal/fsx"
)

// RenderRun formats a run result for the agent.
func RenderRun(o *RunOutput) string {
	if o == nil {
		return "no result"
	}
	if o.Refused != "" {
		return o.Refused + "\nNext: " + o.Next
	}
	r := o.Evidence
	var b strings.Builder
	crit := ""
	if r.Criterion != "" {
		crit = " criterion=" + r.Criterion
	}
	fmt.Fprintf(&b, "%s purpose=%s%s → %s (exit %d, %s) in %s on %s\n", r.ID, r.Purpose, crit, strings.ToUpper(r.Verdict), r.Exit, testCount(r.Tests), (time.Duration(r.DurationMs) * time.Millisecond).Round(10*time.Millisecond), r.Snapshot)
	if len(r.Tests.Failing) > 0 {
		fmt.Fprintf(&b, "Failing: %s\n", strings.Join(firstN(r.Tests.Failing, 10), ", "))
	}
	for _, n := range o.Notes {
		b.WriteString("Note: " + n + "\n")
	}
	// The output is re-read on every later turn, so show only what a reader needs.
	// A passing run with parsed test counts needs a few lines; a failure keeps the most
	// useful part of its tail. The whole output stays in the evidence blob.
	tail := o.Tail
	switch {
	case r.Verdict == "pass" && r.Tests.Parsed:
		tail = tailOf(tail, runTailPass)
	case len(tail) > runTailFail:
		tail = tailOf(tail, runTailFail)
	}
	b.WriteString("--- output (tail) ---\n")
	b.WriteString(strings.TrimRight(tail, "\n"))
	b.WriteString("\n--- end ---\n")
	b.WriteString("Next: " + o.Next + "\n")
	return b.String()
}

// Output shown to the Lead after a command (the evidence keeps the whole output).
const (
	runTailPass = 600
	runTailFail = 2500
)

// RenderFinish formats a finish result.
func RenderFinish(r *FinishResult, handoff string) string {
	var b strings.Builder
	switch {
	case len(r.Missing) > 0:
		b.WriteString("NOT DONE. Missing:\n")
		for _, m := range r.Missing {
			b.WriteString("- " + m + "\n")
		}
	case r.Status == StVerified && len(r.Caveats) > 0:
		fmt.Fprintf(&b, "VERIFIED with %d caveat(s). The item is done; tell the user what was proven, and list each caveat below as a known issue to fix in a new item (not this one).\n", len(r.Caveats))
		for _, c := range r.Caveats {
			b.WriteString("- Caveat " + c + "\n")
		}
	case r.Status == StVerified:
		b.WriteString("VERIFIED. The item is done; tell the user what was proven.\n")
	case r.Status == StChecked:
		b.WriteString("CHECKED, NOT REVIEWED. Every check passed on the current files, but nobody independent reviewed the change, so this is not VERIFIED. Say \"checked, not reviewed\" to the user, not \"verified\".\n")
	case r.Status == StAnswered && r.Spec != "" && strings.HasPrefix(r.Spec, "SPEC PLANNED"):
		// An intake that planned its parts (Spec carries the headline and table).
	case r.Status == StAnswered:
		b.WriteString("ANSWERED.\n")
	case r.Status == StReviewed:
		b.WriteString("REVIEWED. Report the verdict and findings for the reviewed snapshot.\n")
	case r.Status == statusDesignApproved:
		b.WriteString("DESIGN APPROVED. Continue this item in Build mode.\n")
	case r.Status == StReadyForReview:
		b.WriteString("READY FOR REVIEW: every check passed; the user must review (risk requires it).\n" + r.Accept)
	default:
		b.WriteString("Status: " + r.Status + "\n")
	}
	if len(r.Proof) > 0 {
		b.WriteString("Proof:\n")
		for _, p := range r.Proof {
			b.WriteString("- " + p + "\n")
		}
	}
	if r.Spec != "" {
		b.WriteString(r.Spec)
		if !strings.HasSuffix(r.Spec, "\n") {
			b.WriteString("\n")
		}
	}
	if handoff != "" {
		b.WriteString("\n" + handoff)
	}
	return b.String()
}

// Doctor reports SHIP's environment.
func Doctor(ctx context.Context, e *Engine) string {
	var b strings.Builder
	ok := func(good bool, s string) {
		mark := "ok  "
		if !good {
			mark = "WARN"
		}
		fmt.Fprintf(&b, "[%s] %s\n", mark, s)
	}
	exe, _ := os.Executable()
	fmt.Fprintf(&b, "ship %s (%s), session %s, actor %s, pid %d\n", Version, exe, e.Session, e.Actor, e.PID)
	err := fsx.MkdirPrivate(e.Home)
	if err == nil {
		f, werr := os.CreateTemp(e.Home, ".probe-*")
		if werr == nil {
			f.Close()
			os.Remove(f.Name())
		}
		err = werr
	}
	ok(err == nil, "store "+e.Home+" writable")
	ok(!strings.HasPrefix(e.Home, "/mnt/"), "store is on the Linux filesystem (not /mnt/*)")
	for _, t := range []string{"git", "bash"} {
		p, err := exec.LookPath(t)
		ok(err == nil, t+": "+p)
	}
	if v, err := exec.CommandContext(ctx, "git", "--version").Output(); err == nil {
		fmt.Fprintf(&b, "       %s", v)
	}
	_, gl := exec.LookPath("gitleaks")
	ok(gl == nil, "gitleaks (optional; built-in secrets scan used when missing)")
	var found []string
	for _, t := range []string{"go", "flutter", "dart", "node", "npm", "python3", "cargo", "rtk", "codebase-memory-mcp"} {
		if _, err := exec.LookPath(t); err == nil {
			found = append(found, t)
		}
	}
	fmt.Fprintf(&b, "Tools on PATH for ship_run: %s\n", strings.Join(found, ", "))
	if wd, err := os.Getwd(); err == nil && strings.HasPrefix(wd, "/mnt/") {
		ok(false, "working dir is under /mnt (slow, unreliable file watching): keep projects in the Linux filesystem")
	}
	m, _ := filepath.Glob(filepath.Join(e.Home, "projects", "*", "items", "it_*"))
	fmt.Fprintf(&b, "Items in store: %d\n", len(m))
	wdRoot := ""
	if wd, err := os.Getwd(); err == nil {
		wdRoot = shipRoot(wd, nil)
	}
	if wdRoot != "" {
		guard := e.GuardStatus(wdRoot)
		if m, _ := connect.LoadClaude(e.Home); m != nil && strings.HasPrefix(guard, "Guard: OFF") {
			guard = "Guard: on in Claude Code, off in Antigravity for this project (`ship connect antigravity --project DIR` turns it on)."
		}
		b.WriteString(guard + "\n")
	} else {
		b.WriteString("Guard: per repository (opt in with `ship connect antigravity --project DIR`).\n")
	}
	e.doctorClaude(&b)
	e.doctor27(&b, wdRoot)
	return b.String()
}
