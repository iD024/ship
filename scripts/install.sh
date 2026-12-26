#!/bin/sh
# Install or update SHIP from a GitHub release, then wire it into Antigravity or Claude Code.
#   curl -fsSL https://raw.githubusercontent.com/iD024/ship/main/scripts/install.sh | sh
#   SHIP_VERSION=v0.2.5 sh install.sh      # a specific release
#   SHIP_HOST=claude sh install.sh         # for Claude Code; a later update finds both hosts itself
#   sh install.sh --dry-run                # show what connect would change
set -eu

repo="iD024/ship"
version="${SHIP_VERSION:-latest}"

case "$(uname -s)" in
  Linux) ;;
  *) echo "SHIP supports Linux and WSL2 only." >&2; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) echo "Unsupported CPU: $(uname -m)" >&2; exit 1 ;;
esac

if [ "$version" = latest ]; then
  version="$(curl -fsSL "https://api.github.com/repos/$repo/releases/latest" |
    sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n 1)"
  [ -n "$version" ] || { echo "Could not find the latest SHIP release." >&2; exit 1; }
fi

name="ship_${version}_linux_${arch}"
# SHIP_BASE_URL is for the release workflow's smoke test, which serves dist/ locally.
base="${SHIP_BASE_URL:-https://github.com/$repo/releases/download/$version}"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

echo "Downloading SHIP $version ($arch)"
curl -fsSL -o "$tmp/$name.tar.gz" "$base/$name.tar.gz"
curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt"
(cd "$tmp" && grep " $name.tar.gz\$" checksums.txt | sha256sum -c - >/dev/null) ||
  { echo "Checksum mismatch: not installing." >&2; exit 1; }
tar -xzf "$tmp/$name.tar.gz" -C "$tmp"

# connect copies the binary to ~/.local/share/ship/bin, links ~/.local/bin/ship to it,
# and installs the MCP server and /ship skill. It keeps a backup for --undo.
store="${SHIP_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/ship}"
hosts="${SHIP_HOST:-antigravity}"
[ "$hosts" = claude ] && [ -f "$store/connect-manifest.json" ] && hosts="antigravity claude"
[ "$hosts" = antigravity ] && [ -f "$store/connect-claude.json" ] && hosts="antigravity claude"
for host in $hosts; do
  "$tmp/$name/ship" connect "$host" "$@"
done

case ":$PATH:" in
  *":$HOME/.local/bin:"*) ;;
  *) echo "Add ~/.local/bin to your PATH to use the ship command." ;;
esac
echo "Start a new conversation to load SHIP $version."
