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
