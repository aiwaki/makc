# Desktop MCP preview

`makc-desktop-mcp` is separate from the headless `makc-mcp` release.
By default, its only tool, `makc_observe`, returns an image and a bounded
accessibility tree for a single visible macOS window. It does not move the
cursor, type, activate apps, record audio, or list windows to the MCP client.

The [Windows preview](#windows-preview) uses the same server name, with a
UI Automation tree and opt-in screenshots, button presses, vertical
scrolling, and single-line text replacement.

The desktop preview CI job packages macOS and Windows binaries on
x64 and ARM64, checks the extracted executable pair over stdio, and
uploads artifacts separately from the headless release. It runs without
a desktop. Use the live tests below to check capture and actions in an
interactive session.

Desktop MCP uses `makc-desktop-mcp-vX.Y.Z-preview.N` for previews and
`makc-desktop-mcp-vX.Y.Z` for stable versions. Both paths build four
archives and a separate Windows x64 smoke kit. They only create a **draft**
after checking the version, release notes, SHA-256 files and the copy of the
x64 ZIP in the kit. Only preview drafts are marked as prereleases.
Neither path publishes the draft or changes the latest library release.
See [desktop release notes](DESKTOP_RELEASE_NOTES.md).

Before tagging a stable build, record each live check against the actual
candidate archive (version, digest, OS build, native architecture, result):

- Verify clean extraction and the server/helper pair on each supported
  platform. Keep headless CI, emulation and native desktop results separate.
- Exercise the system Save dialog, Cancel, return to the original window,
  unchanged draft, empty destination, and rejection of expired references.
- Check a normal application separately from fixtures. Record unsupported
  controls or steps that required manual input. Confirm that switching
  focus or replacing the selected window prevents further actions.
- On Windows, also check that a locked session refuses window listing and
  observation before inspecting the requested target.
- In an isolated test session with a reliable way back in, keep a client
  idle through a short lock and unlock. Before its 45 seconds elapse,
  verify the old button ref fails without changing the fixture. Verify a
  fresh observation and action in the same process. Do not lock a remote
  workstation you rely on to run this test.
- Include the limits of the tested platforms in the release notes.
  Windows observation can miss fast intermediate pointer positions. The
  Linux desktop observer is out of scope and live Wayland is unqualified.

## Try it with the native test window

The macOS preview archive contains both executables and can run on macOS
14 or later without Go or Swift installed. The archives are not
notarized; use the local build below if the downloaded binaries are
blocked. Keep the two executables together after extraction.
The server checks its sibling observer's
protocol version before opening its stdio session, without attaching to
a window or requesting permissions. Starting with `0.1.0-preview.9`, the
macOS server requires observer protocol 4. Replace both executables
when upgrading.

Verify the SHA-256 file before extracting a [Desktop preview](https://github.com/aiwaki/makc/releases/tag/makc-desktop-mcp-v0.1.0-preview.9).
Run `./makc-desktop-mcp --check-install` on macOS or
`.\makc-desktop-mcp.exe --check-install` in PowerShell. No other flags
are accepted in this mode. Exit code 0 and a JSON object with `version`,
`os`, `binary_arch` and `observer_protocol` mean the bundled helper
answered the protocol probe. This does not verify permissions, focus,
live actions or the host CPU under emulation.

On Apple Silicon, use the `darwin-arm64` ZIP. The Intel build under
Rosetta may need extra time to start its helper. Starting with preview.5,
the startup protocol check allows up to 15 seconds under Rosetta,
compared with 3 seconds on native macOS and 10 on Windows. A shorter
client deadline still applies. This does not extend an action deadline
or the lifetime of a snapshot. Preview.4 itself uses 3 seconds on all Macs.

On both platforms the native capture for `makc_observe` has 15 seconds
for window checks, tree scans and an optional JPEG. Action calls still
have a 10-second native deadline. Capture time counts against the
45-second lifetime of an action reference. If a capture times out, take
a new observation. Never replay a timed-out action automatically.

To build and smoke-test the preview from a checkout (Swift and Go 1.25+):

```sh
bash examples/playground/package-desktop-mcp.sh dist/makc-desktop-mcp-preview.zip
bash examples/playground/verify-desktop-mcp.sh dist/makc-desktop-mcp-preview.zip
unzip dist/makc-desktop-mcp-preview.zip -d dist/makc-desktop-preview
bash examples/playground/native-preview.sh examples/playground/testdata/corner.json
```

For rapid development, you can build the executables directly instead:

```sh
mkdir -p dist/playground-native
swiftc -target "$(uname -m)-apple-macosx14.0" -parse-as-library examples/playground/native/Observe.swift \
  -o dist/playground-native/makc-observe
go -C examples/playground/mcp build -mod=readonly \
  -o ../../../dist/playground-native/makc-desktop-mcp ./cmd/makc-desktop-mcp
bash examples/playground/native-preview.sh examples/playground/testdata/corner.json
```

With the test window open, run the selector from an interactive terminal
and enter its number. The terminal must already have Screen Recording
permission. The selector does not capture an image, read accessibility
data, or ask for permissions.

```sh
/absolute/path/to/makc-desktop-mcp select-window \
  --app dev.makc.playground-native --output "$HOME/makc-preview-window.json"
```

Omit `--app` to see all listed windows, or pass an exact app name
or bundle identifier to filter the list. Only visible, titled windows
are listed, up to 128. The list is displayed in the terminal only and
is not available as an MCP tool. The saved file holds just the selected
window's title, PID, window ID, and process start time. It is not overwritten
by the selector.

In the MCP client, configure absolute paths to the binary and the file:

```toml
[mcp_servers.makc_desktop]
command = "/absolute/path/to/makc-desktop-mcp"
args = ["--window-file", "/absolute/path/to/makc-preview-window.json"]
```

An explicit `--helper <absolute path>` is only needed when the observer
is in a different directory. The server does not search the shell's
`PATH` for it.

Call `makc_observe` with `{}`. If the launching app lacks Accessibility
or Screen Recording permission, the tool reports the missing permission
without requesting it or changing system settings. The server reads the
selection once at startup and checks it before taking a screenshot.
It rejects a replacement window, even if the title is the same. If the
window closes or the app restarts, select it again using a new output
path, update the arguments, and restart the MCP server.

For development, `--pid` and `--title` are still available instead of
`--window-file`. They require a unique match and pin the window identity
after the first successful observation.

The AX tree includes roles, labels, enabled state, and supported scroll
positions. An observation does not read the contents of text fields.
The JPEG contains only the chosen window and is capped at
960 pixels on the longest side. A missing or undecodable image invalidates
any previous action references. Both labels and pixels can still contain
sensitive data or instructions from the window. Treat them as untrusted
observations and select only a window you intend to share with the client.

`action_status` explains whether references are `ready`, unavailable
in `read_only` mode, blocked because the window is `not_focused`, or
withheld for an `incomplete_tree`, `tree_changed`, or `no_targets`.
When the accessibility tree changes during image capture, observe again.
If the client denies approval for an action, stop; that is separate from
an expired snapshot or transient capture error. The `--allow-*` flags
expose tools and do not grant approval in the MCP client.
Unlabeled document text areas and scroll areas may receive a synthetic
label marked `inferred_label: true`, but only when their role is unique
in the complete tree and the element still has a unique native identifier.
Unlabeled buttons do not get refs.

## After a lock or session switch

Call `makc_observe` with `{}` again, even if the same window is still in
front. Discard old `snapshot_id`, `ref` and macOS `tree_id` values. Check the
new window state before choosing an action. Do not replay a pending action.

Starting with preview.9, the first observation starts a separate instance
of the bundled helper in session-watch mode. It listens for macOS screen,
workspace and sleep notifications or Windows session notifications. It
does not capture windows or read input. It reports whether a transition
occurred since the previous check, including while the client was idle.
This relies on the OS delivering notifications; the native focus, lock
and target checks still apply.

The server checks before and after each observation and before dispatch.
A reported transition invalidates prior references. A capture spanning
the transition is discarded. If the watcher fails, the request fails
without dispatch and the next fresh observation can start a new watcher.
This does not undo an action that has already reached the application.

## Page through the accessibility tree

`makc_observe` returns up to 128 nodes at a time. If the bounded scan
contains more nodes, follow `next_offset` as `node_offset` and pass the
same `tree_id`. Offsets are zero-based. For example:

```json
{"tree_id": "<tree_id from the first observation>", "node_offset": 128}
```

`node_count` covers the whole scan, not just the current page. Page
references expire after two minutes, belong to the same MCP session, and
are invalidated when the tree changes or an action is attempted. Start
again with `{}` in those cases. Only the displayed page can offer action
refs, and opening another page invalidates the previous refs.

The helper scans at most 1,024 nodes, with independent bounds on the
depth, children per node, and time. `tree.truncated` means the scan
itself was incomplete, not merely that the response has another page.
No action refs are issued for an incomplete scan.

## Enable a button press

Append `--allow-press` to the server arguments and restart the MCP server.
Bring the selected window to the foreground. An eligible observation
includes a `snapshot_id`, `expires_at`, and an opaque `ref` on each enabled
button that supports the native accessibility press and has a unique
accessibility identifier. Buttons without a stable identifier and windows
with incomplete accessibility trees do not get refs.

Call `makc_press` with that `snapshot_id` and one button's `ref`. The
reference belongs to the current session and most recent snapshot, lasts
at most 45 seconds, and is consumed before attempting the action. The
helper rechecks the process, window, focus, bounds, and accessibility
tree. It invokes only that button through macOS Accessibility, without
moving the pointer or posting a global mouse event.

Every action receipt includes `next_tool: "makc_observe"` because the
snapshot has been consumed. The server never retries an action itself.
`accepted` means the accessibility API accepted the action, not that the
application completed it. Observe again to verify the result. If the
outcome is unknown or the request times out, observe before doing anything
else: the action may already have happened. Do not retry automatically.
If the client cancels after dispatch, the reference is still consumed
and a fresh observation is required. Canceling a request still queued
behind another call does not by itself consume a reference.

When an AppKit sheet is attached to the selected window and has focus,
its eligible controls can receive references; the covered window's
controls cannot. The selection stays on the original window. Observe
again after opening or dismissing the sheet.

## Replace text in one field

Append `--allow-set-text` to independently enable `makc_set_text`. With
the selected window focused, `makc_observe` labels eligible nodes with
`"action": "set_text"` and a `ref`. Pass `snapshot_id`, `ref`, and `text`
to replace that one field's full value. Pass an empty string to clear it.
`text` must be valid Unicode, is capped at 1,024 UTF-8 bytes and may not
contain NUL; a single-line field also rejects line breaks. The server
rejects unpaired JSON surrogates instead of silently substituting U+FFFD.
Argument errors do not echo the text or consume the reference.

The helper only accepts enabled, editable plain text fields and text
areas with a unique accessibility identifier. Password and other
specialized fields are excluded. As for pressing, the ref is single-use
and bound to the latest observation of the foreground window. Press
references cannot be used for text replacement. The helper doesn't use
the clipboard, type keystrokes, change focus, or submit the field.

`verified` means the helper read back the exact UTF-8 value from that
field. `unverified` means the write was accepted but the resulting value
could not be confirmed, and `unknown` means the write outcome is unknown.
The receipt never returns the field's value, and native stderr from a
text write is not forwarded. A later screenshot can still include visible
text. Never automatically repeat an ambiguous action.

On Windows, a `text was not sent` error means the helper rejected the
target before calling SetValue. The reference is consumed. Call
`makc_observe` and check the window and field again. A timeout or
`no confirmed action result` does **not** prove the field was unchanged;
inspect the result before deciding what to do next.

## Scroll within one area

Append `--allow-scroll` to independently enable `makc_scroll`. On an
identified accessible scroll area with a writable vertical scrollbar,
`makc_observe` returns `scroll_position` and, in the focused window, a
`ref` with `"action": "scroll"`. Pass `snapshot_id`, `ref`, and
`position`: a fraction from `0` (top) through `1` (bottom).

Before scrolling, the helper rechecks the same window and area, including
its observed position. It changes only that area's vertical scrollbar
using macOS Accessibility. It does not move the cursor, post a system
wheel event, or fall back to another window or generic control.
The server checks that a `verified` receipt includes a measured `position`
within one percentage point of the request. If the receipt contradicts
the request, the server returns an error and the reference stays consumed.
As with `unverified` or `unknown`, observe again instead of retrying.

## Checks

```sh
swiftc -parse-as-library -D MAKC_OBSERVE_TEST \
  examples/playground/native/Observe.swift examples/playground/native/ObserveTest.swift \
  -o dist/playground-native/observe-test
dist/playground-native/observe-test
go -C examples/playground/mcp test -race ./cmd/makc-desktop-mcp
```

On macOS, the Go suite also starts the built server over stdio with a
test-only helper. This covers opaque references, the exact text sent to
the helper, rejection of stale refs, and redaction of native errors. It
does not touch the desktop or validate macOS Accessibility behavior.
It also verifies that the window identity is pinned on the first request
and that changing the selection file does not retarget a running server.

To exercise the live actions, run the script below in an unlocked
macOS session with the required permissions already granted. It builds
temporary test apps, presses the preview's `Run in test window` button,
and replaces and clears a separate fixture field. It checks the exact
Unicode value in the fixture, the stale and reused references, and the
rejection of a password-field target. It also checks a workflow in one
MCP session: observe, replace text, reject the old confirmation button
reference, observe again, press the new button reference, and verify
the app's confirmation. A focus-loss case verifies that a ref cannot
press the original button after a different fixture takes focus.
The scroll test moves one of two panes down and back to the top, and
verifies that the second pane stays in place. A larger fixture exercises
a button on page two and verifies the result in a fresh observation.
Keep the fixture windows in the foreground while the tests run.

```sh
bash examples/playground/native-observer-test.sh
```

Pass a trusted preview ZIP to the same script to test its actual
executables instead of rebuilding them:

```sh
bash examples/playground/native-observer-test.sh dist/makc-desktop-mcp-preview.zip
```

Pass an optional second argument such as `'^TestLiveAttachedSheet$'`
to run just the attached-sheet workflow. `'^TestLiveSystemSaveSheet$'`
opens a system Save sheet from the test window, presses Cancel, and
checks that the owner returns and the destination folder stays empty.

The optional `TestLiveTextEditDocument` also verifies scrolling and exact
text replacement in an ordinary TextEdit window. It refuses to attach
unless the file is a synthetic `makc-probe-*.txt` document with the expected
120 test lines. In a separate TextEdit instance, open a fresh test file:

```sh
fixture="$(mktemp -d)"
title="makc-probe-$(basename "$fixture").txt"
awk 'BEGIN { for (i=1; i<=120; i++) printf "Makc test line %03d\n", i }' > "$fixture/$title"
swiftc -target "$(uname -m)-apple-macosx14.0" -parse-as-library examples/playground/native/Observe.swift \
  -o "$fixture/makc-observe"
go -C examples/playground/mcp build -mod=readonly -o "$fixture/makc-desktop-mcp" ./cmd/makc-desktop-mcp
open -n -a TextEdit "$fixture/$title"
```

Select the synthetic document opened by the command above. Leave it
in the foreground during the test. The test verifies the exact native
write receipt and re-observes the same window after the write.

```sh
"$fixture/makc-desktop-mcp" select-window --app com.apple.TextEdit \
  --output "$fixture/textedit-window.json"
MAKC_TEXTEDIT_TEST_DIR="$fixture" go -C examples/playground/mcp test \
  -run '^TestLiveTextEditDocument$' -count=1 -v ./cmd/makc-desktop-mcp
```

The prototype has no global typing, horizontal scrolling, or coordinate fallback.

## Windows preview

The Windows helper reads up to 128 UI Automation nodes from a single
visible window. It starts at the selected HWND, rechecks its PID, title,
and process creation time before and after the scan. Preview.4 checks the
input desktop but can still read a selected window behind the Windows
lock screen. Preview.5 introduced the session check in protocol 6.
Protocol 7 added single dispatch on classic push buttons. Protocol 8
distinguishes a rejected text target from a lost reply. Preview.9
requires protocol 9 for session change notifications.
Replace both executables together. The helper requires an
active session that Windows explicitly reports as unlocked. Each tree
scan has a three-second budget; a partial tree cannot authorize actions.
The helper skips password
controls, offscreen and cross-process subtrees, and does not read
editable values or text-provider content. Visible labels are still
untrusted input and may contain information from the app.

Add `--with-screenshot` to the server arguments to include one JPEG in
`makc_observe`. Windows Graphics Capture targets the saved HWND; it
does not fall back to a desktop screenshot, and the Windows capture
indicator settings are unchanged. The longest side is capped at 960
pixels. A capture failure or a change in window identity or bounds
invalidates the whole observation. Choose only windows whose pixels
you intend to share, even when edit values are omitted from the tree.

To build the preview in 64-bit PowerShell on Windows from the repository
root, with Go 1.25+ and the Windows .NET Framework compiler installed:

```powershell
New-Item -ItemType Directory -Force dist | Out-Null
$framework = Join-Path $env:WINDIR 'Microsoft.NET\Framework64\v4.0.30319'
$uia = Join-Path $framework 'WPF\UIAutomationClient.dll'
$types = Join-Path $framework 'WPF\UIAutomationTypes.dll'
$facades = Join-Path $env:WINDIR 'Microsoft.NET\assembly\GAC_MSIL\System.Runtime'
$runtime = (Get-ChildItem $facades -Filter System.Runtime.dll -Recurse |
  Select-Object -First 1).FullName
$metadata = Join-Path $env:WINDIR 'System32\WinMetadata'
$winrt = @('Foundation', 'Graphics', 'Storage') | ForEach-Object {
  "/reference:$metadata\Windows.$_.winmd"
}
& "$framework\csc.exe" /nologo /target:exe /out:dist\makc-observe-windows.exe `
  "/reference:$uia" "/reference:$types" "/reference:$runtime" `
  "/reference:$framework\WPF\WindowsBase.dll" /reference:System.Web.Extensions.dll /reference:Accessibility.dll `
  /reference:System.Windows.Forms.dll /reference:System.Drawing.dll $winrt `
  examples/playground/native/windows/Observe.cs examples/playground/native/windows/WindowCapture.cs
go -C examples/playground/mcp build -mod=readonly `
  -o ../../../dist/makc-desktop-mcp.exe ./cmd/makc-desktop-mcp
```

Where local PowerShell script execution is enabled, CI's
`examples/playground/build-windows-observer.ps1 -OutputDir dist` can
build both managed executables instead of the compiler commands.

With the compiled observer available on macOS, the packaging script
cross-builds the Go server and bundles both Windows executables. Select
`--windows-arm64` or `--windows-amd64` to match the target architecture:

```sh
bash examples/playground/package-desktop-mcp.sh --windows-arm64 dist/makc-observe-windows.exe
```

In the terminal, select a visible window from the app's PID (from the
Details tab in Task Manager). Keep both executables in the same folder.

```powershell
.\dist\makc-desktop-mcp.exe select-window --pid 1234 --output "$env:USERPROFILE\makc-window.json"
```

The client uses the same `--window-file` argument as macOS. By default
it exposes only `makc_observe` with `{}`. Independently opt into
`--allow-press` to press enabled buttons identified by UI Automation, or
`--allow-scroll` to set the vertical percentage of one scrollable
control. Use `--allow-set-text` to replace the value of an eligible
edit field. All use the same `snapshot_id` and `ref` inputs as macOS.
Windows does not support pagination or global keyboard or mouse input
through this server.

For a standard Win32 push button the helper verifies the native control
belongs to the selected window and uses its Microsoft Active Accessibility
(MSAA) default action. Other buttons use UI Automation's Invoke pattern.
The helper chooses one path before dispatch and never tries a second one
if the first fails. Observe again to verify the result.

With `--follow-owned-modal`, `makc_observe` can follow the foreground
dialog directly owned by the selected window while that owner is
disabled. The dialog must belong to the same process, and observations
of it carry `owned_modal: true`. The client cannot supply a new window ID.
An enabled owner, indirect ownership, or a different process prevents
the switch.
Existing action opt-ins still apply. Observe again when a dialog opens or
closes; each reference is bound to the window observed, and the helper
rechecks the modal relationship and foreground before acting. Without
this flag, the server stays on the selected window.

Windows text replacement uses the control's writable UI Automation
`ValuePattern`. It accepts at most 1,024 UTF-8 bytes with no NUL or line
breaks. Use an empty string to clear the field. Read-only, disabled,
password, and unsupported controls receive no text references. An
unlabeled field receives the inferred label `Text field` only if it is
the only eligible unlabeled field in the scan. If there are several,
only the one with keyboard focus (when unique) is offered as
`Focused text field`. Moving keyboard focus invalidates that target.
Verification reads the
same field after the write and compares it exactly; neither the prior
nor the resulting value is returned. The observation checks the
control's identity and structure, not the contents before the write.
There is no keyboard, clipboard, or submit fallback.

The window must be in the foreground for actions, even with screenshot
capture enabled. When actions are enabled, `makc_observe` allows up to
400 ms for the selected, enabled window to regain the foreground before
scanning it. This wait does not apply to a followed modal dialog or to
action dispatch. The helper never brings a window to the front.
If you get `not_focused`, bring the window forward and observe again.
The previous references are no longer valid.

The native helper checks the pinned window identity,
the complete accessibility tree, the selected control's runtime ID and
bounds, and the foreground window before dispatch. A visible child control
in the same process counts as focus on its top-level window. An owned
dialog is a separate window, not a child control. A scroll action
leaves the horizontal axis alone and checks the new vertical position.
An accepted button press is not proof of an app-level effect; observe
again to confirm it. Do not retry an ambiguous operation automatically.

The native smoke test creates its own Windows Forms window and verifies
UI Automation output, private-field omission, and stale identity
rejection. Pass `--with-image` to additionally verify that two overlapping
test windows produce different images belonging to the respective window,
regardless of which window is in the foreground. It requires the same
unlocked desktop. The stdio action test also checks exact Unicode
replacement and clearing without changing password, read-only, or
disabled controls.

```powershell
& "$framework\csc.exe" /nologo /target:exe /out:dist\makc-observe-test.exe `
  /reference:System.Windows.Forms.dll /reference:System.Drawing.dll `
  /reference:System.Web.Extensions.dll "/reference:$uia" "/reference:$types" `
  "/reference:$framework\WPF\WindowsBase.dll" examples/playground/native/windows/ObserveTest.cs
.\dist\makc-observe-test.exe --with-image
$env:MAKC_WINDOWS_OBSERVER_TEST_DIR = (Resolve-Path dist).Path
$env:MAKC_WINDOWS_OBSERVER_TEST_SCREENSHOT = '1'
go -C examples/playground/mcp test -run '^TestWindows(Stdio|OwnedModal|ClassicModalSinglePress)' -count=1 -v ./cmd/makc-desktop-mcp
```

For the separate lock check, run this from a terminal in an **already
locked** Windows session (for example via Parallels Tools). Set the path
to the extracted package. The test only uses the test process and an
invalid window identity. It neither locks the session nor sends input.

```powershell
$env:MAKC_WINDOWS_LOCKED_TEST_DIR = (Resolve-Path dist).Path
go -C examples/playground/mcp test -run '^TestWindowsLockedSession$' -count=1 -v ./cmd/makc-desktop-mcp
```

In an English Windows desktop session, the optional system dialog tests
cover both a directly selected dialog and one opened from the selected
window. The directly selected dialog test
measures helper startup and the latency of three observations per mode.
It changes the file-name field in a Save dialog for a temporary folder,
checks the exact value without submitting, and tests for a stale
reference after focus moves to the search field. The owned dialog test
checks the exact file name, cancels, verifies that the folder is empty,
and observes the original window again.

```powershell
$env:MAKC_WINDOWS_STOCK_DIALOG = '1'
go -C examples/playground/mcp test -run '^TestWindows(Owned)?StockDialog$' -count=1 -v ./cmd/makc-desktop-mcp
```

### Standalone Windows x64 check

The [offline smoke kit](WINDOWS_SMOKE.md) embeds the Windows x64 server
and helper ZIP from the same release. Its Windows Forms fixture is a test
application, not proof of compatibility with an arbitrary editor. It
needs neither the Go toolchain nor a remote session on the target PC.
The separate smoke-kit workflow checks startup and rejection of a
modified ZIP. It does **not** operate the desktop or publish a release.

Maintainers can build the kit with Go and Bash after compiling the test
fixture from this checkout with `build-windows-observer.ps1`. The packaging
script takes the tested Windows x64 ZIP and its expected SHA-256 digest.
Use a digest from a trusted release or build. Both the archive digest
and the fixture digest are compiled into the standalone test program.

```sh
bash examples/playground/package-windows-smoke.sh dist/native/makc-observe-test.exe \
  dist/makc-desktop-mcp-windows-amd64.zip "$EXPECTED_SHA256"
```

The ZIP and SHA-256 file are in `dist/`. Rerun the live check for each candidate.
A preview report does not qualify a later archive.

### Connect a Mac client to a Parallels guest

With Parallels Tools installed and a signed-in, running Windows guest,
extract the Windows package inside the guest and use its terminal
selector to create a window file. On the Mac, point the MCP client to
`prlctl` with the guest executable and window file as arguments:

```toml
[mcp_servers.makc_windows]
command = "/usr/local/bin/prlctl"
args = ["exec", "Windows 11", "--current-user", 'C:\makc-preview\makc-desktop-mcp.exe', "--window-file", 'C:\makc-preview\window.json', "--with-screenshot"]
startup_timeout_sec = 25
tool_timeout_sec = 30
```

Use the Mac path from `command -v prlctl`, the VM name from
`prlctl list`, and absolute guest paths for the server and selection.
`prlctl` carries the stdio session directly; do not wrap the command
in a shell or open a network port. No MCP client or client sign-in is
required inside the guest.

This example observes only. To enable actions, add the relevant
`--allow-*` argument. If the tool reports `not_focused`, bring the
selected window to the foreground inside Windows, then observe again.
MCP client approval rules still apply.

### Exercise the Parallels connection

For a disposable smoke test, build `makc-observe-test.exe` as shown
above and place it next to the two packaged executables in Windows.
Run this from the Mac:

```sh
node examples/playground/verify-parallels-mcp.mjs \
  "Windows 11" 'C:\makc-preview\makc-observe-test.exe'
```

In an idle, unlocked Windows session, the test launcher opens its own
Save dialog, starts the packaged server without opening a new console,
and relays its stdio. The Mac client checks the scoped JPEG, edits the
file name, and closes the session without saving. The test launcher
independently checks the field and the temporary folder before cleanup.

Append `--owned` to start at a disposable owner window instead. In
this mode the client opens its Save dialog, edits its file name, presses
Cancel, checks that the original window returns, and confirms that the
old dialog reference is rejected. The guest checks that nothing was saved.

Append `--disconnect` instead to test cleanup without opening a dialog.
It stops sending keepalives while leaving stdio open and checks that
the guest closes its test window and removes its temporary files.

To try the same fixture in an MCP client, temporarily use the local
Node launcher below, with absolute paths to Node and the launcher.
Use a fresh token and a startup timeout of 50 seconds for fixture setup.

```text
/absolute/path/to/node /absolute/path/to/parallels-fixture-relay.mjs "Windows 11" C:\makc-preview\makc-observe-test.exe relay-smoke
```

The launcher closes the fixture on a normal disconnect. If Parallels
does not deliver EOF, Windows cleans up after 12 seconds without a
keepalive. This mechanism only applies to the disposable test fixture.

The test window is titled `Makc Save Test relay-smoke`, and the only
test replacement is `makc-probe-relay.txt`. Do not submit the dialog.
For the owned test, append `--owned`. Start in `Makc Owned Relay relay-smoke`,
press **Open fixture dialog**, and after editing use **Cancel**.
If the MCP client denies an action, stop; the test does not grant or
override approvals. This launcher is test code and is not included in
the preview archive.
