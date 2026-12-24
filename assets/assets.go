// Package assets embeds the /ship skill and the subagent role files installed by
// `ship connect antigravity`.
package assets

import _ "embed"

//go:embed skill/SKILL.md
var Skill []byte

// Reviewer is the ship-reviewer subagent, written to a project's .agents/agents by
// `ship connect antigravity --project DIR`. Its isolation settings were verified by the
// M2 probe (docs/history/m2-probes.md).
//
//go:embed agents/ship-reviewer.md
var Reviewer []byte

// Builder is the ship-builder subagent, written beside the Reviewer by
// `ship connect antigravity --project DIR`. Builders write only through the ship_build
// server's own tools (docs/history/m3-probes.md).
//
//go:embed agents/ship-builder.md
var Builder []byte

// BuilderLite is the ship-builder-lite subagent: the same Builder on the fast model, for
// small tasks.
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

// Steps are the steps of a Build or Debug item. The engine gives them in the reply of
// ship_start, so a spec run and a question never carry them.
//
//go:embed brief/build-steps.md
var Steps []byte

// PlanSteps tell the Lead how to plan a spec. The engine gives them in an intake's briefing
// until the design is recorded. They condense what SHIP needs of the Superpowers skills
// brainstorming and writing-plans (MIT, Jesse Vincent), which it had the Lead read before.
//
//go:embed brief/plan-steps.md
var PlanSteps []byte

// UIBrief is the condensed UI rulebook, added to a Builder's packet only when the task
// writes UI files.
//
//go:embed brief/ui-brief.md
var UIBrief []byte

// Presets are the stack presets of the spec health check: detection, proposed
// done checks and the floor of criteria every spec for that stack gets.
//
//go:embed presets/presets.json
var Presets []byte
