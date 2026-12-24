#!/usr/bin/env bash
# Summarizes a probe workspace's hook log: events seen, payload keys per event,
# tool names, conversation ids, and which probe strings reached PreToolUse.
set -uo pipefail
ws="${1:?probe workspace}"; log="$ws/.probe/events.jsonl"
[ -s "$log" ] || { echo "no hook events logged in $log (hooks did not fire, or the workspace hooks file was not loaded)"; exit 0; }
echo "== events by type"; jq -r .ev "$log" | sort | uniq -c
echo "== unparsed inputs"; jq -r 'select(.in==null) | "\(.ev) raw_len=\(.raw_len)"' "$log" | sort | uniq -c
echo "== input keys per event"; jq -r 'select(.in!=null) | "\(.ev): \(.in|keys|join(","))"' "$log" | sort -u
echo "== conversations (conversationId → events)"; jq -r 'select(.in!=null) | .in.conversationId // "-"' "$log" | sort | uniq -c
echo "== tool names (PreToolUse)"; jq -r 'select(.ev=="PreToolUse") | .in.toolCall.name // "?"' "$log" | sort | uniq -c
echo "== probe strings seen in PreToolUse"; for s in PROBE_PLAIN PROBE_DENY PROBE_ASK PROBE_CRASH PROBE_SLOW PROBE_SUB_CMD; do printf '%-14s %s\n' "$s" "$(grep -c "\"PreToolUse\".*$s" "$log")"; done
echo "== PostToolUse errors"; jq -r 'select(.ev=="PostToolUse" and (.in.error//"")!="") | "\(.in.toolCall.name): \(.in.error[0:160])"' "$log"
echo "== Stop events"; jq -r 'select(.ev=="Stop") | "reason=\(.in.terminationReason) continuationActive=\(.in.continuationActive) fullyIdle=\(.in.fullyIdle) exec=\(.in.executionNum)"' "$log"
echo "== subagent calls"; jq -r 'select(.ev=="PreToolUse" and ((.in.toolCall.name//"")|test("subagent"))) | "\(.in.conversationId) \(.in.toolCall.name) \(.in.toolCall.args|tostring|.[0:200])"' "$log"
echo "== markers"; cat "$ws/.probe/markers.json"
