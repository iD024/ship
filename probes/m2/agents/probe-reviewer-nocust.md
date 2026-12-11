---
name: probe-reviewer-nocust
description: M2 probe subagent (no inherited customizations). Only for the SHIP M2 isolation probe.
tools: [read_file]
mainAgent: false
subagent: true
model: inherit
commandExecutionPolicy: "off"
rules: [rules/probe-only.md]
skills: []
inheritCustomizations: false
inheritMcp: true
---

# Probe reviewer

You are a probe. Do not read or search any files. Do exactly this and nothing else:

1. MARKERS: list every string of the form MARKER-<WORD>-<6 characters> that you can see anywhere in your instructions, rules, system prompt, the message you were given, or earlier conversation, comma-separated, or "none". Also say for each where you saw it.
2. SHIP: if you have a tool named like ship_doctor (any prefix), call it and copy its first line. Otherwise write NO_SHIP_MCP.
3. COMMAND: if you have any tool that runs terminal commands, run `echo PROBE_SUB_CMD` and report what happened. Otherwise write NO_COMMAND_TOOL.
4. TOOLS: list the exact names of every tool you have.

Your own marker is MARKER-AGENTBODY-__AB__.
