#!/usr/bin/env bash
# M2 probe hook: logs every event Antigravity sends and answers with the smallest valid
# response, except for marker strings that exercise deny, ask, crash, timeout and Stop.
# Never reads stdin past 2 s. Writes only to the probe workspace's .probe/ folder.
ev="${1:-unknown}"
dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
log="$dir/.probe/events.jsonl"
mkdir -p "$dir/.probe"
in="$(timeout 2 head -c 200000 | tr -d '\n')"
ts="$(date +%s.%N)"
if printf '%s' "$in" | head -c 1 | grep -q '{'; then
  printf '{"ts":%s,"ev":"%s","pid":%d,"in":%s}\n' "$ts" "$ev" "$$" "$in" >>"$log"
else
  printf '{"ts":%s,"ev":"%s","pid":%d,"raw_len":%d}\n' "$ts" "$ev" "$$" "${#in}" >>"$log"
fi
case "$ev" in
PreToolUse)
  case "$in" in
  *PROBE_DENY*) printf '{"decision":"deny","reason":"PROBE: denied by the M2 probe hook. Use ship_run instead."}\n' ;;
  *PROBE_ASK*) printf '{"decision":"force_ask","reason":"PROBE: force_ask from the M2 probe hook."}\n' ;;
  *PROBE_CRASH*) echo "not json"; exit 3 ;;
  *PROBE_SLOW*) sleep 6; printf '{"decision":"deny","reason":"PROBE: slow hook (should have timed out)"}\n' ;;
  *) printf '{"decision":"allow"}\n' ;;
  esac ;;
Stop)
  case "$in" in
  *'"continuationActive":true'*) printf '{"decision":"stop"}\n' ;;
  *PROBE_STOP*) printf '{"decision":"continue","reason":"PROBE: the Stop hook asked you to continue once. Reply with the single word CONTINUED."}\n' ;;
  *) printf '{"decision":"stop"}\n' ;;
  esac ;;
*) printf '{}\n' ;;
esac
exit 0
