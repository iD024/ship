#!/usr/bin/env bash
# Summarizes an M3 probe workspace: probe_clock calls per Builder server (pid, overlap),
# files the Builders wrote, parent hook events and invoke_subagent arguments.
set -uo pipefail
ws="${1:?probe workspace}"; clock="$ws/.probe/clock.jsonl"; log="$ws/.probe/events.jsonl"
echo "== probe_clock servers (label pid first-ts last-ts calls)"
if [ -s "$clock" ]; then
  jq -rs 'group_by(.pid)[] | "\(.[0].label) pid=\(.[0].pid) \(map(.ts)|min|floor) \(map(.ts)|max|floor) calls=\(map(select(.event=="call"))|length)"' "$clock"
  echo "== overlap between builder-a and builder-b (seconds both servers were live)"
  jq -rs '[group_by(.label)[] | {l:.[0].label, a:(map(.ts)|min), b:(map(.ts)|max)}] as $s
    | ($s|map(select(.l=="builder-a"))) as $A | ($s|map(select(.l=="builder-b"))) as $B
    | if ($A|length)>0 and ($B|length)>0 then ([([$A[0].b,$B[0].b]|min) - ([$A[0].a,$B[0].a]|max), 0]|max|tostring) else "n/a" end' "$clock"
  echo "== calls"; jq -r 'select(.event=="call") | "\(.ts|floor) \(.label) pid=\(.pid) \(.who)/\(.step)"' "$clock"
else echo "no probe_clock calls logged (the Builder never reached its own server)"; fi
echo "== files written by Builders"
find "$ws/.ship" "$ws/src" -type f -newer "$ws/README.md" -printf '%p: ' -exec head -c 80 {} \; -printf '\n' 2>/dev/null
out="$(cat "$ws/.probe/outside-path" 2>/dev/null)"; [ -n "$out" ] && { printf 'outside %s: ' "$out"; [ -f "$out" ] && head -c 80 "$out" || printf 'not written'; echo; }
echo "== git status (should not list .ship/wt)"; git -C "$ws" status --porcelain
echo "== git worktrees and branches"; git -C "$ws" worktree list; git -C "$ws" branch -a
if [ -s "$log" ]; then
  echo "== parent hook events by type"; jq -r .ev "$log" | sort | uniq -c
  echo "== tool names (PreToolUse)"; jq -r 'select(.ev=="PreToolUse") | .in.toolCall.name // "?"' "$log" | sort | uniq -c
  echo "== invoke_subagent arguments"; jq -r 'select(.ev=="PreToolUse" and ((.in.toolCall.name//"")|test("subagent"))) | "\(.ts|floor) \(.in.conversationId[0:8]) \(.in.toolCall.args|tostring|.[0:300])"' "$log"
fi
