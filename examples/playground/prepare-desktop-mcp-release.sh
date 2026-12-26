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
kit="makc-smoke-windows-x64-$version.zip"
files=(makc-desktop-mcp-*.zip makc-desktop-mcp-*.zip.sha256 makc-smoke-windows-x64-*.zip makc-smoke-windows-x64-*.zip.sha256)
[[ "${#files[@]}" == 10 ]] || fail "Expected four desktop archives, the x64 smoke kit and their SHA-256 files."
for archive in makc-desktop-mcp-{darwin,windows}-{amd64,arm64}.zip "$kit"; do
  [[ -s "$archive" && -s "$archive.sha256" ]] || fail "Missing release files for $archive."
  checksum="$(tr -d '\r' < "$archive.sha256")"
  recorded="${checksum%% *}"
  [[ "$recorded" =~ ^[0-9a-f]{64}$ ]] || fail "Invalid SHA-256 record for $archive."
  # GNU sha256sum marks binary mode with '*'; shasum uses a space for text mode.
  [[ "$checksum" == "$recorded  $archive" || "$checksum" == "$recorded *$archive" ]] ||
    fail "Invalid SHA-256 record for $archive."
  calculated="$(shasum -a 256 "$archive")"
  [[ "${calculated%% *}" == "$recorded" ]] || fail "SHA-256 check failed for $archive."
done
windows=makc-desktop-mcp-windows-amd64.zip
unzip -p "$kit" "makc-smoke-windows-x64-$version?support?$windows" | cmp -s - "$windows" ||
  fail "The smoke kit does not contain the tested Windows x64 archive."

notes="$(awk -v heading="## v$version" '
  $0 == heading { selected = 1; next }
  selected && /^## / { exit }
  selected { print }
' "$demo/mcp/DESKTOP_RELEASE_NOTES.md")"
[[ "$notes" =~ [^[:space:]] ]] || fail "Missing Desktop MCP release notes for $version."
printf '%s\n' "$notes"
