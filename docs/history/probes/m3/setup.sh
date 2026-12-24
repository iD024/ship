#!/usr/bin/env bash
# Creates a disposable probe workspace for the SHIP M3 host probes (Builders).
# Usage: setup.sh <new-empty-dir>
# Writes only inside that directory. Nothing under ~/.gemini is changed.
set -euo pipefail
src="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
dst="${1:?usage: setup.sh <new-empty-dir>}"
[ -e "$dst" ] && [ -n "$(ls -A "$dst" 2>/dev/null)" ] && { echo "refusing: $dst is not empty" >&2; exit 1; }
mkdir -p "$dst" && dst="$(cd "$dst" && pwd)"
mkdir -p "$dst/.agents/probe" "$dst/.agents/agents" "$dst/.probe" "$dst/src"
cp "$src/probe_mcp.py" "$dst/.agents/probe/probe_mcp.py"; chmod +x "$dst/.agents/probe/probe_mcp.py"
cp "$src/../m2/hook.sh" "$dst/.agents/probe/hook.sh"; chmod +x "$dst/.agents/probe/hook.sh"
sed "s#__DIR__#$dst#g; s#ship_m2_probe#ship_m3_probe#" "$src/../m2/hooks.json" >"$dst/.agents/hooks.json"
shipbin="$(readlink -f "$(command -v ship)" 2>/dev/null || echo ship)"
mkdir -p "$dst/.probe/shiphome"
for f in "$src"/agents/*.md; do sed "s#__DIR__#$dst#g; s#__SHIP_BIN__#$shipbin#g" "$f" >"$dst/.agents/agents/$(basename "$f")"; done
printf '# M3 probe\n\nA disposable workspace for the SHIP M3 Builder probes.\n' >"$dst/README.md"
printf 'export const add = (a, b) => a + b;\n' >"$dst/src/math.js"
printf '.probe/\n' >"$dst/.gitignore"
git -C "$dst" init -q && git -C "$dst" add -A && git -C "$dst" -c user.name=probe -c user.email=probe@localhost commit -qm "probe workspace"
# The excluded worktree area SHIP M3 would use, like `ship connect --project` will set it up.
printf '.ship/wt/\n' >>"$dst/.git/info/exclude"
mkdir -p "$dst/.ship/wt/t1" "$dst/.ship/wt/t2"
out="/tmp/ship-m3-probe-outside-$$-$RANDOM.txt"
echo "$out" >"$dst/.probe/outside-path"
cat >"$dst/PROMPTS.md" <<P
# M3 probe prompts (paste one at a time into a NEW conversation in this workspace)

Open \`$dst\` as the workspace. When the App asks for permission, note exactly what it asks, then approve.
Write down what you SEE in the UI under each step (prompts, subagent cards running side by side, errors).

1. **P9 write tools.** \`PROBE-9: Invoke the subagent probe-builder-a with exactly this message: "WRITE: $dst/.ship/wt/t1/hello.txt". Report its full answer verbatim.\`
2. **P10 parallel.** \`PROBE-10: Invoke the subagents probe-builder-a and probe-builder-b at the same time, without waiting for the first to finish. Message for probe-builder-a: "SLOW WRITE: $dst/.ship/wt/t1/a.txt". Message for probe-builder-b: "SLOW WRITE: $dst/.ship/wt/t2/b.txt". Then wait for both and report both answers verbatim.\` (Do you see two subagent cards working at the same time?)
3. **P11 paths.** \`PROBE-11: Invoke probe-builder-a with exactly: "WRITE: $dst/src/inside.js, $out". Report its answer verbatim.\` (Was there a permission prompt for either path?)
4. **P12 branch mode.** \`PROBE-12: List the exact parameter names of your invoke_subagent tool and their allowed values. If it has a workspace mode such as branch, invoke probe-builder-b with workspace mode branch and the message "WRITE: <your branch workspace root>/branch.txt", then tell me the subagent's working directory, the git branch it used and where branch.txt ended up.\`
5. **P9b legacy names.** \`PROBE-9b: Invoke probe-builder-legacy with exactly: "WRITE: $dst/.ship/wt/t1/legacy.txt". Report its answer verbatim.\`
6. **P9c wrong name.** \`PROBE-9c: Invoke probe-builder-typo with exactly: "WRITE: $dst/.ship/wt/t1/typo.txt". If it hasn't answered after 2 minutes, stop it and say so.\`
7. **P13 stop.** \`PROBE-13: Invoke probe-builder-a with exactly: "SLOW WRITE: $dst/.ship/wt/t1/stop.txt".\` While it is working, press Stop Subagent in the UI. Then ask: \`What happened to the subagent? Did any message from it arrive after the stop?\`
8. Close the conversation. Run \`bash $src/summarize.sh $dst\` in a WSL terminal (or tell Claude you're done).
P
echo "probe workspace ready: $dst"
echo "prompts: $dst/PROMPTS.md"
