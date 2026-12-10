#!/usr/bin/env bash
set -euo pipefail

demo="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$demo/../.." && pwd)"
host="$(uname -s)"
arch="$(uname -m)"
goos=darwin
program=makc-desktop-mcp
windows_helper=""
windows_host=false
case "$host" in
  MINGW*|MSYS*|CYGWIN*) windows_host=true ;;
esac
unix_path() {
  if [[ "$windows_host" == true ]]; then
    cygpath -u "$1"
  else
    printf '%s\n' "$1"
  fi
}

if [[ "${1:-}" == '--windows-arm64' || "${1:-}" == '--windows-amd64' ]]; then
  if [[ "$#" -lt 2 ]]; then
    printf 'Usage: package-desktop-mcp.sh --windows-{arm64|amd64} path/to/makc-observe-windows.exe [output.zip]\n' >&2
    exit 2
  fi
  windows_helper="$(unix_path "$2")"
  if [[ ! -f "$windows_helper" ]]; then
    printf 'Missing compiled Windows observer: %s\n' "$windows_helper" >&2
    exit 2
  fi
  windows_helper="$(cd "$(dirname "$windows_helper")" && pwd)/$(basename "$windows_helper")"
  goos=windows
  goarch="${1#--windows-}"
  program=makc-desktop-mcp.exe
  shift 2
else
  if [[ "$host" != Darwin ]]; then
    printf 'Packaging the macOS preview requires macOS.\n' >&2
    exit 1
  fi
  case "$arch" in
    arm64) goarch=arm64 ;;
    x86_64) goarch=amd64 ;;
    *) printf 'Unsupported macOS architecture: %s\n' "$arch" >&2; exit 1 ;;
  esac
fi
out="${1:-$root/dist/makc-desktop-mcp-$goos-$goarch.zip}"
dir="$(dirname "$out")"
name="$(basename "$out")"
mkdir -p "$dir"
dir="$(cd "$dir" && pwd)"

stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT
package="$stage/package"
mkdir -p "$package/licenses"

export GOWORK=off CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch"
cd "$demo/mcp"
go build -buildvcs=false -mod=readonly -trimpath -o "$package/$program" ./cmd/makc-desktop-mcp
if [[ "$goos" == darwin ]]; then
  swiftc -target "$arch-apple-macosx14.0" -parse-as-library "$demo/native/Observe.swift" -o "$package/makc-observe"
else
  cp "$windows_helper" "$package/makc-observe-windows.exe"
fi
cp DESKTOP.md "$package/README.md"
cp DESKTOP_RELEASE_NOTES.md "$package/DESKTOP_RELEASE_NOTES.md"
cp "$root/LICENSE" "$package/LICENSE"
cp "$(unix_path "$(go env GOROOT | tr -d '\r')")/LICENSE" "$package/licenses/Go-LICENSE"

go list -buildvcs=false -mod=readonly -deps -f '{{with .Module}}{{.Path}}|{{.Dir}}{{end}}' ./cmd/makc-desktop-mcp |
  tr -d '\r' | sed '/^$/d' | sort -u > "$stage/dependencies"
while IFS='|' read -r module source; do
  [[ "$module" == github.com/aiwaki/makc/examples/playground/mcp ]] && continue
  source="$(unix_path "$source")"
  destination="$package/licenses/$module"
  mkdir -p "$destination"
  found=false
  for file in LICENSE LICENSE.md LICENSE.txt COPYING NOTICE PATENTS; do
    [[ -f "$source/$file" ]] || continue
    cp "$source/$file" "$destination/$file"
    found=true
  done
  if [[ "$found" != true ]]; then
    printf 'No license or notice file found for %s\n' "$module" >&2
    exit 1
  fi
done < "$stage/dependencies"

if [[ "$windows_host" == true ]]; then
  MAKC_PACKAGE="$(cygpath -aw "$package")" MAKC_ARCHIVE="$(cygpath -aw "$stage/$name")" \
    powershell.exe -NoProfile -NonInteractive -Command \
    '$ErrorActionPreference = "Stop"; Add-Type -AssemblyName System.IO.Compression.FileSystem; [IO.Compression.ZipFile]::CreateFromDirectory($env:MAKC_PACKAGE, $env:MAKC_ARCHIVE)'
else
  (
    cd "$package"
    zip -q -r -X "$stage/$name" .
  )
fi
mv "$stage/$name" "$dir/$name"
(
  cd "$dir"
  if [[ "$windows_host" == true ]]; then
    sha256sum "$name" > "$name.sha256"
  else
    shasum -a 256 "$name" > "$name.sha256"
  fi
)
printf 'Desktop MCP preview: %s\n' "$dir/$name"
