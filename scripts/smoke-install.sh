#!/bin/sh
# Installer smoke test: serve a dist/ directory (release tarballs and checksums.txt) on
# localhost, run scripts/install.sh into a throwaway HOME, and check what it installed.
#   scripts/smoke-install.sh DIST_DIR VERSION      e.g. scripts/smoke-install.sh dist v0.2.7
# Never touches the real HOME. Used by .github/workflows/release.yml before publishing.
set -eu
dist="$(cd "$1" && pwd)"; version="$2"
here="$(cd "$(dirname "$0")" && pwd)"
tmp="$(mktemp -d)"
port="${SMOKE_PORT:-18765}"
python3 -m http.server "$port" --bind 127.0.0.1 --directory "$dist" >"$tmp/http.log" 2>&1 &
srv=$!
trap 'kill $srv 2>/dev/null; rm -rf "$tmp"' EXIT
for _ in 1 2 3 4 5 6 7 8 9 10; do curl -fsS "http://127.0.0.1:$port/checksums.txt" >/dev/null 2>&1 && break; sleep 0.5; done

fail() { echo "smoke: $*" >&2; exit 1; }
home="$tmp/home"; mkdir -p "$home"
HOME="$home" SHIP_HOME= SHIP_VERSION="$version" SHIP_BASE_URL="http://127.0.0.1:$port" sh "$here/install.sh" >"$tmp/install.log" 2>&1 ||
  { cat "$tmp/install.log"; fail "install.sh failed"; }

want="ship ${version#v}"
got="$("$home/.local/bin/ship" version)" || fail "installed ship does not run"
[ "$got" = "$want" ] || fail "installed '$got', want '$want'"
skill="$home/.gemini/config/skills/ship/SKILL.md"
[ -f "$skill" ] && [ ! -L "$skill" ] || fail "skill not installed as a regular file at $skill"
grep -q '^name: ship$' "$skill" || fail "installed skill has no name: ship frontmatter"
grep -q '"ship"' "$home/.gemini/config/mcp_config.json" || fail "MCP server not added"

repo="$tmp/repo"; mkdir -p "$repo"; git -C "$repo" init -q
HOME="$home" "$home/.local/bin/ship" connect antigravity --project "$repo" >"$tmp/project.log" 2>&1 ||
  { cat "$tmp/project.log"; fail "connect --project failed"; }
role="$repo/.agents/agents/ship-reviewer.md"
pinned="$(grep -m1 'command:' "$role" | sed 's/.*command: *"\{0,1\}\([^"]*\)"\{0,1\}/\1/')"
[ -x "$pinned" ] || fail "reviewer command '$pinned' is not an executable"
case "$pinned" in "$home/.local/share/ship/bin/ship-${version#v}-"*) ;; *) fail "reviewer command '$pinned' is not the pinned $version binary" ;; esac
grep -q -- '--role' "$role" || fail "reviewer role lacks --role reviewer"
[ "$("$pinned" version)" = "$want" ] || fail "pinned reviewer binary reports $("$pinned" version)"
builder="$repo/.agents/agents/ship-builder.md"
[ -f "$builder" ] || fail "no builder role beside the reviewer's"
grep -qF "$pinned" "$builder" || fail "the builder role isn't the pinned version's"
grep -q '^tools: \[read_file, write_file, edit_file\]$' "$builder" || fail "the builder role names other tools"
HOME="$home" "$home/.local/bin/ship" connect antigravity --project "$repo" --undo >/dev/null 2>&1 || fail "connect --project --undo failed"
[ ! -e "$builder" ] || fail "--project --undo left the builder role"

HOME="$home" "$home/.local/bin/ship" connect antigravity --undo >/dev/null 2>&1 || fail "connect --undo failed"
[ ! -e "$skill" ] || fail "--undo left the skill in place"
home="$tmp/home-claude"; mkdir -p "$home"
HOME="$home" SHIP_HOME= SHIP_HOST=claude SHIP_VERSION="$version" SHIP_BASE_URL="http://127.0.0.1:$port" sh "$here/install.sh" >"$tmp/claude.log" 2>&1 ||
  { cat "$tmp/claude.log"; fail "install.sh for Claude Code failed"; }
plugin="$home/.claude/skills/ship"
for f in .claude-plugin/plugin.json .mcp.json hooks/hooks.json skills/ship/SKILL.md agents/ship-builder.md agents/ship-reviewer.md; do
  [ -f "$plugin/$f" ] || fail "Claude Code's folder lacks $f"
done
[ ! -e "$home/.gemini" ] || fail "an install for Claude Code wrote Antigravity's configuration"
HOME="$home" "$home/.local/bin/ship" connect claude --undo >/dev/null 2>&1 || fail "connect claude --undo failed"
[ ! -e "$plugin" ] && [ ! -e "$home/.local/bin/ship" ] || fail "connect claude --undo left something behind"

echo "smoke: install, reviewer and builder pins, and undo OK for $version"
