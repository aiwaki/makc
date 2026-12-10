#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 1 || ! -f "$1" ]]; then
  printf 'Usage: bash examples/playground/native-preview.sh /path/to/makc-scenario.json\n' >&2
  exit 1
fi
if [[ "$(uname -s)" != Darwin ]]; then
  printf 'The native preview requires macOS and swiftc. The browser Playground is still available.\n' >&2
  exit 1
fi

demo="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$demo/../.." && pwd)"
scenario="$1"
if [[ "$scenario" != /* ]]; then
  scenario="$PWD/$scenario"
fi
events="$(
  cd "$root"
  go run -mod=readonly ./examples/playground/cmd/preview < "$scenario"
)"

bundle="$root/dist/playground-native/makc Native Preview.app/Contents"
binary="$bundle/MacOS/makc-native-preview"
mkdir -p "$bundle/MacOS"
cp "$demo/native/Info.plist" "$bundle/Info.plist"
swiftc -target "$(uname -m)-apple-macosx14.0" -parse-as-library "$demo/native/Preview.swift" -o "$binary"
printf '%s\n' "$events" | "$binary"
