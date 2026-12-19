// Package assets embeds the /ship skill and the subagent role files installed by
// `ship connect antigravity`.
package assets

import _ "embed"

//go:embed skill/SKILL.md
var Skill []byte

// Reviewer is the ship-reviewer subagent, written to a project's .agents/agents by
// `ship connect antigravity --project DIR`. Its isolation settings were verified by the
// M2 probe (docs/m2-probes.md).
//
//go:embed agents/ship-reviewer.md
var Reviewer []byte

// Builder is the ship-builder subagent, written beside the Reviewer by
// `ship connect antigravity --project DIR`. Builders write only through the ship_build
// server's own tools (docs/m3-probes.md).
//
//go:embed agents/ship-builder.md
var Builder []byte

// BuilderLite is the ship-builder-lite subagent: the same Builder on the fast model, for
// small tasks (0.3.6).
//
//go:embed agents/ship-builder-lite.md
var BuilderLite []byte

// Brief is the builder brief: how to build small, tested changes. The engine puts it in a
// Builder's task packet and, once, in the Lead's plan result for a solo Build or Debug
// item (charter "brief": "on"). It is never part of the skill or the briefing, so only an
// agent that is about to build pays for it. Credits (MIT): Ponytail (the options ladder,
// the never-cut list, the shortcut comment), Matt Pocock's skills (the test
// anti-patterns) and the Karpathy guidelines (surgical changes).
//
//go:embed brief/builder-brief.md
var Brief []byte

// UIBrief is the condensed UI rulebook, added to a Builder's packet only when the task
// writes UI files (0.3.5).
//
//go:embed brief/ui-brief.md
var UIBrief []byte

// Presets are the stack presets of the spec health check (0.3.6): detection, proposed
// done checks and the floor of criteria every spec for that stack gets.
//
//go:embed presets/presets.json
var Presets []byte

// Workflow is the experimental Antigravity workflow template written by `ship workflow`
// (0.3.6 section 5.2); {{PROJECT}}, {{SPEC}} and {{RUN}} are filled in.
//
//go:embed workflow/conduct.py
var Workflow []byte
