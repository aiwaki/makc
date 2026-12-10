#!/usr/bin/env bash
set -euo pipefail

demo="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT
cd "$stage"

version="$(awk '$1 == "desktopVersion" && $2 == "=" { gsub(/"/, "", $3); print $3 }' \
  "$demo/mcp/cmd/makc-desktop-mcp/main.go")"
verify() {
  bash "$demo/prepare-desktop-mcp-release.sh" "makc-desktop-mcp-v$version" "$stage"
}

for target in darwin-amd64 darwin-arm64 windows-amd64 windows-arm64; do
  archive="makc-desktop-mcp-$target.zip"
  printf 'Fixture for %s\n' "$target" > "$archive"
  calculated="$(shasum -a 256 "$archive")"
  case "$target" in
    darwin-*) printf '%s\n' "$calculated" > "$archive.sha256" ;;
    windows-*) printf '%s *%s\r\n' "${calculated%% *}" "$archive" > "$archive.sha256" ;;
  esac
done
verify >/dev/null

archive=makc-desktop-mcp-windows-amd64.zip
calculated="$(shasum -a 256 "$archive")"
printf '%s *other.zip\n' "${calculated%% *}" > "$archive.sha256"
if result="$(verify 2>&1)" || [[ "$result" != "Invalid SHA-256 record for $archive." ]]; then
  printf 'Expected a filename mismatch to fail, got: %s\n' "$result" >&2
  exit 1
fi

printf '%s *%s\n' "${calculated%% *}" "$archive" > "$archive.sha256"
printf 'Corrupt archive\n' >> "$archive"
if result="$(verify 2>&1)" || [[ "$result" != "SHA-256 check failed for $archive." ]]; then
  printf 'Expected changed archive bytes to fail, got: %s\n' "$result" >&2
  exit 1
fi
