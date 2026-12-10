#!/usr/bin/env bash
set -euo pipefail

demo="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
archive="${1:?Usage: verify-desktop-mcp.sh <desktop-mcp.zip>}"
archive="$(cd "$(dirname "$archive")" && pwd)/$(basename "$archive")"
stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT

case "$(go env GOHOSTOS | tr -d '\r')" in
  windows)
    (
      cd "$(dirname "$archive")"
      sha256sum -c "$(basename "$archive").sha256"
    )
    MAKC_ARCHIVE="$(cygpath -aw "$archive")" MAKC_PACKAGE="$(cygpath -aw "$stage")" \
      powershell.exe -NoProfile -NonInteractive -Command \
      '$ErrorActionPreference = "Stop"; Expand-Archive -LiteralPath $env:MAKC_ARCHIVE -DestinationPath $env:MAKC_PACKAGE'
    test -s "$stage/makc-desktop-mcp.exe"
    test -s "$stage/makc-observe-windows.exe"
    export MAKC_DESKTOP_PACKAGE_DIR="$(cygpath -aw "$stage")"
    ;;
  darwin)
    (
      cd "$(dirname "$archive")"
      shasum -a 256 -c "$(basename "$archive").sha256"
    )
    unzip -q "$archive" -d "$stage"
    test -x "$stage/makc-desktop-mcp"
    test -x "$stage/makc-observe"
    export MAKC_DESKTOP_PACKAGE_DIR="$stage"
    ;;
  *) printf 'The preview must be verified on Windows or macOS.\n' >&2; exit 1 ;;
esac
test -s "$stage/LICENSE"
test -s "$stage/licenses/Go-LICENSE"
test -s "$stage/README.md"
test -s "$stage/DESKTOP_RELEASE_NOTES.md"

cd "$demo/mcp"
unset MAKC_DESKTOP_LIVE_BIN MAKC_TEXTEDIT_TEST_DIR MAKC_WINDOWS_OBSERVER_TEST_DIR
go test -buildvcs=false -mod=readonly -count=1 -v ./cmd/makc-desktop-mcp
