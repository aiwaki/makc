#!/usr/bin/env bash
set -euo pipefail

demo="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
out="$demo/../../dist"
version="$(awk '$1 == "desktopVersion" && $2 == "=" { gsub(/"/, "", $3); print $3 }' \
  "$demo/mcp/cmd/makc-desktop-mcp/main.go")"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-preview\.[0-9]+)?$ ]] || exit 1
asset=makc-desktop-mcp-windows-amd64.zip
kit=makc-smoke-windows-x64-$version
if [[ $# != 3 || ! -f "$1" || ! -f "$2" || ! "$3" =~ ^[0-9a-f]{64}$ ]]; then
  echo "Usage: package-windows-smoke.sh path/to/makc-observe-test.exe path/to/$asset expected-sha256" >&2
  exit 2
fi
sha="$3"
stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT
mkdir -p "$stage/$kit/support" "$out"
fixture="$stage/$kit/support/makc-observe-test.exe"
archive="$stage/$kit/support/$asset"
cp "$1" "$fixture"
cp "$2" "$archive"
digest() {
  if command -v sha256sum >/dev/null; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}
if [[ "$(digest "$archive")" != "$sha" ]]; then
  echo "SHA-256 mismatch for $asset ($version)" >&2
  exit 1
fi

export GOOS=windows GOARCH=amd64 CGO_ENABLED=0 GOWORK=off
pkg="$(go -C "$demo/mcp" list -buildvcs=false -mod=readonly ./cmd/makc-desktop-mcp | tr -d '\r')"
go -C "$demo/mcp" test -c -buildvcs=false -mod=readonly -trimpath -tags=makc_smoke \
  -ldflags "-s -w -X $pkg.releaseSHA=$sha -X $pkg.fixtureSHA=$(digest "$fixture")" \
  -o "$stage/$kit/makc-smoke.exe" ./cmd/makc-desktop-mcp
cp "$demo/mcp/WINDOWS_SMOKE.md" "$stage/$kit/README.md"
cp "$demo/../../LICENSE" "$stage/$kit/LICENSE"
(
  cd "$stage"
  case "$(uname -s)" in
    MINGW*|MSYS*|CYGWIN*)
      # PowerShell expands its own environment variable.
      # shellcheck disable=SC2016
      MAKC_KIT="$kit" powershell.exe -NoProfile -NonInteractive -Command \
        'Compress-Archive -ErrorAction Stop -LiteralPath $env:MAKC_KIT -DestinationPath ($env:MAKC_KIT + ".zip")' ;;
    *) zip -qrX "$kit.zip" "$kit" ;;
  esac
)
mv "$stage/$kit.zip" "$out/$kit.zip"
printf '%s  %s\n' "$(digest "$out/$kit.zip")" "$kit.zip" > "$out/$kit.zip.sha256"
printf 'Windows x64 smoke kit: %s/%s.zip\n' "$out" "$kit"
