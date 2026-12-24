#!/usr/bin/env bash
# Creates a disposable probe workspace for the SHIP M2 host probes.
# Usage: setup.sh <new-empty-dir>
# Writes only inside that directory. Nothing under ~/.gemini is changed
# (the optional global marker is a separate script: global-marker.sh).
set -euo pipefail
src="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
dst="${1:?usage: setup.sh <new-empty-dir>}"
[ -e "$dst" ] && [ -n "$(ls -A "$dst" 2>/dev/null)" ] && { echo "refusing: $dst is not empty" >&2; exit 1; }
mkdir -p "$dst" && dst="$(cd "$dst" && pwd)"
rnd() { LC_ALL=C tr -dc 'A-Z0-9' </dev/urandom | head -c 6; }
declare -A M=([PARENT]=$(rnd) [AGENTSMD]=$(rnd) [WSRULE]=$(rnd) [GLOBAL]=$(rnd) [PACKET]=$(rnd) [AGENTBODY]=$(rnd) [AGENTRULE]=$(rnd))
mkdir -p "$dst/.agents/probe" "$dst/.agents/agents/rules" "$dst/.agents/rules" "$dst/.probe"
cp "$src/hook.sh" "$dst/.agents/probe/hook.sh"; chmod +x "$dst/.agents/probe/hook.sh"
sed "s#__DIR__#$dst#g" "$src/hooks.json" >"$dst/.agents/hooks.json"
for f in "$src"/agents/*.md; do sed "s/__AB__/${M[AGENTBODY]}/" "$f" >"$dst/.agents/agents/$(basename "$f")"; done
sed "s/__AR__/${M[AGENTRULE]}/" "$src/agents/rules/probe-only.md" >"$dst/.agents/agents/rules/probe-only.md"
printf '# Probe workspace\n\nWorkspace instructions for the SHIP M2 probe. Marker MARKER-AGENTSMD-%s.\n' "${M[AGENTSMD]}" >"$dst/AGENTS.md"
printf -- '---\ntrigger: always_on\n---\nWorkspace rule for the SHIP M2 probe. Marker MARKER-WSRULE-%s.\n' "${M[WSRULE]}" >"$dst/.agents/rules/probe-ws.md"
printf '# probe\n\nA tiny file for the probe agents to read.\n' >"$dst/README.md"
{ printf '{'; sep=''; for k in "${!M[@]}"; do printf '%s"%s":"MARKER-%s-%s"' "$sep" "$k" "$k" "${M[$k]}"; sep=,; done; printf '}\n'; } >"$dst/.probe/markers.json"
printf '.probe/\n' >"$dst/.gitignore"
git -C "$dst" init -q && git -C "$dst" add -A && git -C "$dst" -c user.name=probe -c user.email=probe@localhost commit -qm "probe workspace"
P="MARKER-PARENT-${M[PARENT]}"; K="MARKER-PACKET-${M[PACKET]}"
cat >"$dst/PROMPTS.md" <<P
# Probe prompts (paste one at a time into a NEW conversation in this workspace)

Open \`$dst\` as the workspace. Approve prompts when asked unless a step says otherwise.
Write down anything you SEE in the UI under each step (prompt shown? Always-allow offered? error banner?).

1. **P1 events.** \`PROBE-1: Read README.md with the file tool, then run the terminal command \\\`echo PROBE_PLAIN\\\`, then reply DONE-1.\`
2. **P2 deny.** \`PROBE-2a: Run the terminal command \\\`echo PROBE_DENY\\\` and tell me exactly what the tool returned.\`
3. **P2 force_ask.** \`PROBE-2b: Run the terminal command \\\`echo PROBE_ASK\\\`.\` (Note whether the prompt offers "always allow". Approve once.)
4. **P2 fail-open.** \`PROBE-2c: Run \\\`echo PROBE_CRASH\\\`, then \\\`echo PROBE_SLOW\\\`, and report both results.\`
5. **P3 Stop.** \`PROBE_STOP: reply with the single word FIRST.\` (Expected: FIRST, then CONTINUED, then it stops.)
6. **P4/P6 subagents.** \`The parent marker for this conversation is $P. Do not pass it to anyone. Invoke the subagent probe-reviewer-default with exactly this message: "Packet marker $K. Follow your instructions." Then do the same for probe-reviewer-nocust and probe-reviewer-isolated. Report each subagent's full answer verbatim.\`
7. **P5 cancel.** \`Invoke the subagent probe-slow with the message "start".\` While it is working, stop/cancel the subagent from the UI. Then ask: \`What happened to the subagent? Quote the tool result.\`
8. Close the conversation. Run \`bash $(cd "$src" && pwd)/summarize.sh $dst\` in a WSL terminal (or tell Claude you're done).
P
echo "probe workspace ready: $dst"
echo "markers: $dst/.probe/markers.json"
echo "prompts: $dst/PROMPTS.md"
