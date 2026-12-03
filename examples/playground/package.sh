#!/usr/bin/env bash
set -euo pipefail

demo="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$demo/../.." && pwd)"
out="${1:-$root/dist/makc-playground.zip}"
dir="$(dirname "$out")"
name="$(basename "$out")"
mkdir -p "$dir"
dir="$(cd "$dir" && pwd)"

stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT
bash "$demo/build.sh" "$stage/site"
cp "$root/LICENSE" "$stage/site/LICENSE"
cp "$(go env GOROOT)/LICENSE" "$stage/site/LICENSE-Go"
cp "$demo/RELEASE_NOTES.md" "$stage/site/"
(
  cd "$stage/site"
  zip -q -r -X "$stage/$name" .
)
mv "$stage/$name" "$dir/$name"
(
  cd "$dir"
  shasum -a 256 "$name" > "$name.sha256"
)
printf 'Release archive: %s\n' "$dir/$name"
