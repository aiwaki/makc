#!/usr/bin/env bash
set -euo pipefail

demo="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$demo/../.." && pwd)"
archive="${1:?Usage: verify-browser.sh <playground.zip> [Playwright options]}"
shift
archive="$(cd "$(dirname "$archive")" && pwd)/$(basename "$archive")"
stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT

unzip -q "$archive" -d "$stage/site"
cd "$root"
CGO_ENABLED=0 go build -mod=readonly -trimpath -o "$stage/inspect" ./examples/playground/cmd/inspect
MAKC_PLAYGROUND_SITE="$stage/site" MAKC_PLAYGROUND_INSPECT="$stage/inspect" \
  npm --prefix "$demo/e2e" test -- "$@"
