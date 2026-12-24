package diagnose

import "fmt"

// Rule 12 answers "the guard is not guarding": SHIP's workspace hooks are installed in
// the repository, SHIP calls happened in the window, and yet there is no hook line and
// no meter line at all, so the host surface never ran the hooks (hooks.json is ignored
// there, or a different file is loaded).
func rule12HooksSilent(in *Input) []Finding {
	if !in.GuardInstalled {
		return nil
	}
	calls := in.pick(func(l Line) bool { return l.Kind == "call" && l.Method == "tools/call" })
	if len(calls) == 0 {
		return nil
	}
	if len(in.pick(func(l Line) bool { return l.Kind == "hook" || l.Kind == "meter" })) > 0 {
		return nil
	}
	return []Finding{{
		Title: "Hooks never fired",
		What: fmt.Sprintf("SHIP's hooks are installed in %s, and %d SHIP call(s) happened, but there is not one hook or meter line in the window. The guard (protected paths, owner-only commands) was not running on this surface.",
			orStr(in.Root, "the repository"), len(calls)),
		Evidence: append([]string{"workspace hooks: installed (.agents/hooks.json names ship_guard)"}, capEvidence(in.evidence(calls[0], calls[len(calls)-1]), 3)...),
		Cause:    "Antigravity reads the hooks when a message starts a turn. Hooks that SHIP installed during a turn (after the yes to a spec) first run with the next message. If there were later messages, this surface doesn't run workspace hooks, or reads them from another place.",
		Code:     "internal/engine/guard.go (*Engine).Hook (the ship_guard hook entry point) and internal/engine/meter.go (*Engine).meter; installed by `ship install`",
		Next:     "Nothing the guard would deny was checked in that time: review the diff yourself. If there were later messages, check that the hooks are enabled in the host, and run `ship doctor` if it has that check.",
	}}
}
