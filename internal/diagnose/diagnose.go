package diagnose

import (
	"fmt"
	"strings"
	"time"
)

// Rule is one diagnosis rule: a number the owner can quote, a short name and a check
// that reads an Input and returns zero or more findings. Rules are pure Go over the
// Input: no model, no network, nothing that reaches an agent.
type Rule struct {
	ID    int
	Name  string
	Check func(*Input) []Finding
}

// rules in the order they are reported: what can lose work first, then the rest.
var rules = []Rule{
	{17, "Finished part without a commit", rule17Uncommitted},
	{18, "Git can't read part of the run", rule18Unreadable},
	{19, "Crash gap", rule19Crash},
	{20, "Report that didn't go through", rule20Reports},
	{16, "Go-solo not honoured", rule16SoloNotHonoured},
	{15, "Who builds changed inside a part", rule15WhoBuilds},
	{14, "Owner decisions", rule14Decisions},
	{1, "Builder started without its tools or packet", rule01ServerRace},
	{2, "SHIP server killed by the host", rule02ServerKilled},
	{3, "Process group left running", rule03HungGroup},
	{4, "Fix packet without the failing output", rule04EmptyFix},
	{5, "Repository files changed outside a wave", rule05Takeover},
	{6, "ship_status disagrees with the Conductor", rule06StatusMismatch},
	{7, "The same check keeps failing", rule07RepeatFailure},
	{8, "No done checks gated the run", rule08NoDoneChecks},
	{9, "Git refused", rule09GitRefusal},
	{10, "Slow call or silent gap", rule10SlowOrSilent},
	{11, "Lead turns per Builder task", rule11LeadTurns},
	{12, "Hooks never fired", rule12HooksSilent},
	{13, "SHIP server panic", rule13Panic},
}

// Diagnose applies every rule to in and returns the findings in the rules' order. A rule
// that panics on odd data is skipped: diagnosis never fails the command.
func Diagnose(in *Input) (out []Finding) {
	if in == nil {
		return nil
	}
	for _, r := range rules {
		fs := runRule(r, in)
		for i := range fs {
			fs[i].Rule = r.ID
			if fs[i].Title == "" {
				fs[i].Title = r.Name
			}
			fs[i].Degraded = in.Degraded
		}
		out = append(out, fs...)
	}
	return out
}

func runRule(r Rule, in *Input) (fs []Finding) {
	defer func() {
		if recover() != nil {
			fs = nil
		}
	}()
	return r.Check(in)
}

// RenderFindings is the plain-text report of findings for the owner.
func RenderFindings(fs []Finding, in *Input) string {
	var b strings.Builder
	if in == nil {
		in = &Input{}
	}
	fmt.Fprintf(&b, "SHIP diagnosis: %s\n", orStr(in.Scope, "(no scope)"))
	if !in.From.IsZero() {
		fmt.Fprintf(&b, "Window: %s to %s", windowTime(in, in.From), windowTime(in, in.To))
		if len(in.Items) > 0 {
			fmt.Fprintf(&b, "  (%d item(s), %d trace line(s))", len(in.Items), len(in.Lines))
		}
		b.WriteString("\n")
	}
	if in.Degraded {
		b.WriteString("(degraded: built from records older than the trace)\n")
	}
	for _, n := range in.HostNotes {
		fmt.Fprintf(&b, "Host: %s\n", n)
	}
	for _, a := range acceptances(in) {
		fmt.Fprintf(&b, "Owner: %s\n", a)
	}
	b.WriteString("\n")
	if len(fs) == 0 {
		b.WriteString("No problems found.\nChecked:")
		for _, r := range rules {
			fmt.Fprintf(&b, " #%d %s;", r.ID, strings.ToLower(r.Name[:1])+r.Name[1:])
		}
		b.WriteString("\n")
		return b.String()
	}
	fmt.Fprintf(&b, "%d finding(s).\n", len(fs))
	for _, f := range fs {
		fmt.Fprintf(&b, "\n#%d %s\n", f.Rule, f.Title)
		fmt.Fprintf(&b, "What: %s\n", f.What)
		if len(f.Evidence) > 0 {
			b.WriteString("Evidence:\n")
			for _, e := range f.Evidence {
				fmt.Fprintf(&b, "  %s\n", e)
			}
		}
		fmt.Fprintf(&b, "Likely cause: %s\n", f.Cause)
		fmt.Fprintf(&b, "Where in SHIP: %s\n", f.Code)
		fmt.Fprintf(&b, "Next: %s\n", f.Next)
	}
	return b.String()
}

func orStr(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// multiDay reports whether the window spans more than one local day.
func multiDay(in *Input) bool {
	if in.From.IsZero() || in.To.IsZero() {
		return false
	}
	y1, m1, d1 := in.From.In(time.Local).Date()
	y2, m2, d2 := in.To.In(time.Local).Date()
	return y1 != y2 || m1 != m2 || d1 != d2
}

// windowTime is a local time for the header: always with the date when the window spans days.
func windowTime(in *Input, t time.Time) string {
	if multiDay(in) {
		return t.In(time.Local).Format("Jan 2 15:04:05")
	}
	return t.In(time.Local).Format("15:04:05")
}

// tl is a local time for evidence, with the date when the window spans days.
func tl(in *Input, t time.Time) string { return windowTime(in, t) }
