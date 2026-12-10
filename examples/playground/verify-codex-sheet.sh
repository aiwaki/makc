#!/usr/bin/env bash
set -euo pipefail

if [[ "${0##*/}" == "makc-observe-delayed" ]]; then
  helper="$(dirname "$0")/makc-observe"
  if [[ "$#" == 0 || "${!#}" != "--press" ]]; then
    exec "$helper" "$@"
  fi

  request="$(head -c 8193)"
  if [[ -z "$request" || "${#request}" -gt 8192 ]]; then
    printf 'makc-observe: Invalid press request for the interactive test.\n' >&2
    exit 1
  fi
  observed_args=("$@")
  observed_args[$(($# - 1))]="--offer-actions"

  # Selecting the approval in Terminal briefly takes focus. Wait for the
  # exact approved state, then forward the original request once.
  until=$((SECONDS + 7))
  while (( SECONDS < until )); do
    if "$helper" "${observed_args[@]}" 2>/dev/null |
      jq -e --argjson request "$request" '
        .focused == true and .windowID == $request.windowID and
        .processStartUS == $request.processStartUS and
        (.actionFingerprint | type == "string") and
        .actionFingerprint == $request.fingerprint
      ' >/dev/null; then
      exec "$helper" "$@" <<< "$request"
    fi
    sleep 0.2
  done
  printf 'makc-observe: The approved state did not return. Observe again; no press was sent.\n' >&2
  exit 1
fi

check=false
if [[ "${1:-}" == "--check" ]]; then check=true; shift; fi
if [[ "$#" != 1 || "$(uname -s)" != Darwin ]]; then
  printf 'Usage on macOS: bash verify-codex-sheet.sh [--check] <desktop-mcp.zip>\n' >&2
  exit 2
fi
if [[ "$check" == false && ( ! -t 0 || ! -t 1 ) ]]; then
  printf 'Run this in an interactive terminal so you can approve each press.\n' >&2
  exit 2
fi
codex_bin="${CODEX_BIN:-$(command -v codex || true)}"
if [[ -z "$codex_bin" ]]; then
  codex_bin="/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex"
fi
if [[ ! -x "$codex_bin" ]]; then
  printf 'Codex CLI not found. Set CODEX_BIN to its absolute path.\n' >&2
  exit 1
fi

demo="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$demo/../.." && pwd)"
archive="$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"
stage="$(mktemp -d "${TMPDIR:-/tmp}/makc-codex-sheet.XXXXXXXX")"
fixture_pid=""
cleanup() {
  if [[ -n "$fixture_pid" && "$(jobs -pr)" == "$fixture_pid" ]]; then
    kill "$fixture_pid" 2>/dev/null || true
    wait "$fixture_pid" 2>/dev/null || true
  fi
  rm -rf -- "$stage"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

(
  cd "$(dirname "$archive")"
  shasum -a 256 -c "$(basename "$archive").sha256"
)
unzip -q "$archive" makc-observe makc-desktop-mcp -d "$stage"
install -m 700 "$demo/verify-codex-sheet.sh" "$stage/makc-observe-delayed"

bundle="$stage/makc Text Fixture.app"
mkdir -p "$bundle/Contents/MacOS"
cp -X "$demo/native/ObserveTextFixture-Info.plist" "$bundle/Contents/Info.plist"
cp -X "$demo/native/ObserveTextFixture.swift" "$stage/ObserveTextFixture.swift"
swiftc -target "$(uname -m)-apple-macosx14.0" -parse-as-library "$stage/ObserveTextFixture.swift" \
  -o "$bundle/Contents/MacOS/makc-text-fixture"
codesign --force --sign - "$bundle"
"$bundle/Contents/MacOS/makc-text-fixture" </dev/null > "$stage/fixture.log" 2>&1 &
fixture_pid=$!
for attempt in {1..12}; do
  if "$stage/makc-observe" --list-windows --app dev.makc.desktop-text-fixture > "$stage/windows.json" 2> "$stage/observer.log" &&
      jq -ce --argjson pid "$fixture_pid" '
        map(select(.pid == $pid and .title == "makc Text Fixture"))
        | if length == 1 then .[0] | {pid, title, windowID, processStartUS} else empty end
      ' "$stage/windows.json" > "$stage/window.json"; then
    break
  fi
  sleep 0.25
done
if [[ ! -s "$stage/window.json" ]]; then
  printf 'Could not select the disposable text fixture. Check that macOS is unlocked.\n' >&2
  if [[ -s "$stage/observer.log" ]]; then cat "$stage/observer.log" >&2; fi
  exit 1
fi

cmd="$(jq -ncr --arg path "$stage/makc-desktop-mcp" '$path | @json')"
args="$(jq -nc --arg selection "$stage/window.json" --arg helper "$stage/makc-observe-delayed" \
  '["--window-file", $selection, "--helper", $helper, "--allow-press"]')"
settings=(
  -c "mcp_servers.makc_sheet_smoke.command=$cmd"
  -c "mcp_servers.makc_sheet_smoke.args=$args"
  -c 'mcp_servers.makc_sheet_smoke.enabled_tools=["makc_observe","makc_press"]'
  -c 'mcp_servers.makc_sheet_smoke.tools.makc_press.approval_mode="prompt"'
  -c 'mcp_servers.makc_sheet_smoke.required=true'
)
if [[ "$check" == true ]]; then
  "$codex_bin" mcp "${settings[@]}" get makc_sheet_smoke --json
  exit
fi

printf '\nApprove each makc_press once, then return focus to makc Text Fixture immediately.\n\n'
"$codex_bin" --no-daemon -C "$root" -s read-only -a on-request "${settings[@]}" '
Use only the makc_sheet_smoke MCP tools. This is a disposable macOS fixture.
Observe "makc Text Fixture". If it is not focused, ask me to bring it forward.
Ask me to approve only the next makc_press once and to return focus to the fixture immediately after approving.
With the current ref, press "Open fixture sheet". Observe again and verify the sheet itself is visible in the JPEG:
look for the confirmation dialog with the magenta square, not just its Accessibility node.
If it is visible, ask for approval again, then press only "Cancel fixture sheet" with the new ref.
Observe the owner and verify "Fixture sheet canceled". Do not use shell, save files, or press any other button.
If approval is denied or the approved state does not return, stop. Do not retry with the old ref or substitute another tool.
'
