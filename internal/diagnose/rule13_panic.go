package diagnose

import "fmt"

// Rule 13 answers "SHIP crashed": a server line with event panic, naming the tool and
// the crash report written next to the trace.
func rule13Panic(in *Input) []Finding {
	var out []Finding
	for _, l := range in.pick(func(l Line) bool { return l.Kind == "server" && l.Event == "panic" }) {
		out = append(out, Finding{
			Title: "SHIP server panic",
			What: fmt.Sprintf("The SHIP server (pid %d) panicked at %s%s. The crash report with the stack is in %s.",
				l.PID, tl(in, l.TS), onTool(l.Tool), orStr(l.File, "(no crash file recorded)")),
			Evidence: in.evidence(l),
			Cause:    "A bug in SHIP: the stack in the crash file names the function that failed. The call that triggered it did not complete.",
			Code:     "internal/trace/crash.go WriteCrash; internal/mcp/server.go (*Server).dispatch (recovers and writes the file)",
			Next:     "Open the crash file and keep it; run `ship debug bundle` to package it with the trace, and report it. Say continue to start a new server.",
		})
	}
	return out
}

func onTool(t string) string {
	if t == "" {
		return ""
	}
	return " while running " + t
}
