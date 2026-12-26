#!/usr/bin/env bash
set -euo pipefail

demo="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
tag="${1:?Usage: prepare-desktop-mcp-release.sh <desktop tag> <assets directory>}"
assets="${2:?Missing assets directory}"

fail() {
  printf '%s\n' "$1" >&2
  exit 1
}

number='(0|[1-9][0-9]*)'
pattern="^makc-desktop-mcp-v${number}[.]${number}[.]${number}(-preview[.][1-9][0-9]*)?$"
if [[ ! "$tag" =~ $pattern ]]; then
  fail "Expected makc-desktop-mcp-vX.Y.Z or makc-desktop-mcp-vX.Y.Z-preview.N."
fi
version="${tag#makc-desktop-mcp-v}"
built_version="$(awk '$1 == "desktopVersion" && $2 == "=" { gsub(/"/, "", $3); print $3 }' \
  "$demo/mcp/cmd/makc-desktop-mcp/main.go")"
[[ "$version" == "$built_version" ]] || fail "Tag $version does not match Desktop MCP version $built_version."

cd "$assets"
shopt -s nullglob
files=(makc-desktop-mcp-*.zip makc-desktop-mcp-*.zip.sha256)
[[ "${#files[@]}" == 8 ]] || fail "Expected exactly four desktop archives and their SHA-256 files."
for target in darwin-amd64 darwin-arm64 windows-amd64 windows-arm64; do
  archive="makc-desktop-mcp-$target.zip"
  [[ -s "$archive" && -s "$archive.sha256" ]] || fail "Missing release files for $target."
  checksum="$(tr -d '\r' < "$archive.sha256")"
  recorded="${checksum%% *}"
  [[ "$recorded" =~ ^[0-9a-f]{64}$ ]] || fail "Invalid SHA-256 record for $archive."
  # GNU sha256sum marks binary mode with '*'; shasum uses a space for text mode.
  [[ "$checksum" == "$recorded  $archive" || "$checksum" == "$recorded *$archive" ]] ||
    fail "Invalid SHA-256 record for $archive."
  calculated="$(shasum -a 256 "$archive")"
  [[ "${calculated%% *}" == "$recorded" ]] || fail "SHA-256 check failed for $archive."
done

notes="$(awk -v heading="## v$version" '
  $0 == heading { selected = 1; next }
  selected && /^## / { exit }
  selected { print }
' "$demo/mcp/DESKTOP_RELEASE_NOTES.md")"
[[ "$notes" =~ [^[:space:]] ]] || fail "Missing Desktop MCP release notes for $version."
printf '%s\n' "$notes"
