#!/usr/bin/env bash
set -euo pipefail

if [[ "$(uname -s)" != Darwin ]]; then
  printf 'The live desktop fixtures require an unlocked macOS session.\n' >&2
  exit 1
fi

demo="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
archive="${1:-}"
tests="${2:-^TestLive}"
if [[ "$#" -gt 2 ]]; then
  printf 'Usage: native-observer-test.sh [desktop-mcp.zip] [test pattern]\n' >&2
  exit 2
fi
stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT
target="$(uname -m)-apple-macosx14.0"

build_fixture() {
  local title="$1" source="$2" plist="$3" binary="$4"
  local bundle="$stage/$title.app"
  mkdir -p "$bundle/Contents/MacOS"
  cp "$demo/native/$plist" "$bundle/Contents/Info.plist"
  swiftc -target "$target" -parse-as-library "$demo/native/$source" -o "$bundle/Contents/MacOS/$binary"
  codesign --force --sign - "$bundle"
}

build_fixture 'makc Native Preview' Preview.swift Info.plist makc-native-preview
build_fixture 'makc Text Fixture' ObserveTextFixture.swift ObserveTextFixture-Info.plist makc-text-fixture
build_fixture 'makc Scroll Fixture' ObserveScrollFixture.swift ObserveScrollFixture-Info.plist makc-scroll-fixture
build_fixture 'makc Large Tree Fixture' ObserveLargeFixture.swift ObserveLargeFixture-Info.plist makc-large-fixture
if [[ -n "$archive" ]]; then
  archive="$(cd "$(dirname "$archive")" && pwd)/$(basename "$archive")"
  (
    cd "$(dirname "$archive")"
    shasum -a 256 -c "$(basename "$archive").sha256"
  )
  unzip -q "$archive" makc-observe makc-desktop-mcp -d "$stage"
else
  swiftc -target "$target" -parse-as-library "$demo/native/Observe.swift" -o "$stage/makc-observe"
  go -C "$demo/mcp" build -buildvcs=false -mod=readonly -o "$stage/makc-desktop-mcp" ./cmd/makc-desktop-mcp
fi

cd "$demo/mcp"
MAKC_DESKTOP_LIVE_BIN="$stage" go test -buildvcs=false -mod=readonly -race -count=1 -v -run "$tests" ./cmd/makc-desktop-mcp
