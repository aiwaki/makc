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
reject() {
  local script="$1" tag="$2" expected="$3" result
  if result="$(bash "$script" "$tag" "$stage" 2>&1)" || [[ "$result" != "$expected"* ]]; then
    printf 'Expected "%s" for %s, got: %s\n' "$expected" "$tag" "$result" >&2
    exit 1
  fi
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

# Exercise both release channels without editing the checkout or creating a tag.
fixture="$stage/demo"
mkdir -p "$fixture/mcp/cmd/makc-desktop-mcp"
cp "$demo/prepare-desktop-mcp-release.sh" "$fixture/"
script="$fixture/prepare-desktop-mcp-release.sh"
source_file="$fixture/mcp/cmd/makc-desktop-mcp/main.go"
printf '## v1.2.3\nStable notes\n## v1.2.3-preview.2\nPreview notes\n' > "$fixture/mcp/DESKTOP_RELEASE_NOTES.md"
printf 'desktopVersion = "1.2.3-preview.2"\n' > "$source_file"
[[ "$(bash "$script" makc-desktop-mcp-v1.2.3-preview.2 "$stage")" == 'Preview notes' ]]
reject "$script" makc-desktop-mcp-v1.2.3 'Tag 1.2.3 does not match'
printf 'desktopVersion = "1.2.3"\n' > "$source_file"
[[ "$(bash "$script" makc-desktop-mcp-v1.2.3 "$stage")" == 'Stable notes' ]]
reject "$script" makc-desktop-mcp-v1.2.3-preview.2 'Tag 1.2.3-preview.2 does not match'
for invalid in 1.2 01.2.3 1.2.3-preview.0 1.2.3-preview.01 1.2.3-rc.1 1.2.3+build; do
  reject "$script" "makc-desktop-mcp-v$invalid" 'Expected makc-desktop-mcp-v'
done
printf 'desktopVersion = "1.2.4"\n' > "$source_file"
reject "$script" makc-desktop-mcp-v1.2.4 'Missing Desktop MCP release notes'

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
