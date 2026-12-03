#!/usr/bin/env bash
set -euo pipefail

demo="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$demo/../.." && pwd)"
out="${1:-$root/dist/playground}"
mkdir -p "$out"
out="$(cd "$out" && pwd)"
cd "$root"

goroot="$(go env GOROOT)"
runtime="$goroot/lib/wasm/wasm_exec.js"
if [[ ! -f "$runtime" ]]; then
  runtime="$goroot/misc/wasm/wasm_exec.js"
fi
if [[ ! -f "$runtime" ]]; then
  printf 'The Go SDK does not include wasm_exec.js. Use a full Go installation.\n' >&2
  exit 1
fi

GOOS=js GOARCH=wasm CGO_ENABLED=0 go build -mod=readonly -trimpath -o "$out/playground.wasm" ./examples/playground/cmd/wasm
cp -R "$demo/site/." "$out/"
cp "$runtime" "$out/wasm_exec.js"
cp "$root/.github/assets/mascot.png" "$out/mascot.png"

printf 'Playground built in %s\n' "$out"
