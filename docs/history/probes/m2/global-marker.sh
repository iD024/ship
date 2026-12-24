#!/usr/bin/env bash
# Adds or removes the probe's GLOBAL marker line in ~/.gemini/config/GEMINI.md.
# add: backs the file up first (once) and appends one marked line.
# remove: deletes exactly that line and checks the result matches the backup.
# Usage: global-marker.sh add|remove <probe-workspace>
set -euo pipefail
act="${1:?add|remove}"; ws="${2:?probe workspace}"
g="${GEMINI_MD:-$HOME/.gemini/config/GEMINI.md}"
bk="$ws/.probe/GEMINI.md.backup"
mk="$(jq -r .GLOBAL "$ws/.probe/markers.json")"
line="SHIP M2 probe marker (temporary, will be removed): $mk"
case "$act" in
add)
  [ -f "$bk" ] || cp -p "$g" "$bk"
  grep -qF "$mk" "$g" || printf '\n%s\n' "$line" >>"$g"
  echo "added $mk to $g (backup $bk)" ;;
remove)
  tmp="$(mktemp)"; grep -vF "$mk" "$g" >"$tmp" || true
  # drop the blank line we added before the marker
  if cmp -s <(cat "$bk"; printf '\n') "$tmp"; then head -c "$(stat -c %s "$bk")" "$tmp" >"$tmp.2"; mv "$tmp.2" "$tmp"; fi
  if cmp -s "$bk" "$tmp"; then cat "$tmp" >"$g"; rm -f "$tmp"; echo "removed; $g matches the backup"
  else echo "NOT restored automatically: $g differs from $bk beyond the marker line. Compare them by hand." >&2; rm -f "$tmp"; exit 1; fi ;;
*) echo "add|remove" >&2; exit 2 ;;
esac
