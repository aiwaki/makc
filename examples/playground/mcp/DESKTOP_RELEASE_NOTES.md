# makc Desktop MCP release notes

## v0.1.0-preview.9

**A lock can invalidate a reference before its 45 seconds are up.**
In preview.8 on macOS, a client that made no calls while the screen was
locked could still press a button after unlock. The same window was back
in front, its controls looked identical, and the old reference had not
expired. We confirmed the press in a disposable test window.

**What changed.** The server now listens for session transitions between
calls. A reported transition revokes old press, text and scroll references
and macOS tree pages. If the session changes during capture, the server
discards the result. If the watcher stops responding, the pending action
does not run. After unlocking, call `makc_observe` with `{}`, inspect the
window again and use only fresh references. Never retry an uncertain
action automatically.

**Upgrade both executables.** The macOS observer now speaks protocol 4
and the Windows observer protocol 9. Run `makc-desktop-mcp --check-install`
after extraction. It checks compatibility, not notification delivery.

This is a prerelease. The macOS regression was exercised using synthetic
notifications, not a real lock cycle on this build. Live Windows lock
recovery remains unverified. Windows can still lose focus and miss fast
pointer positions. macOS builds are not notarized. Linux Desktop MCP is
out of scope. **Live Wayland has not been verified.**

[Setup and checks](https://github.com/aiwaki/makc/blob/makc-desktop-mcp-v0.1.0-preview.9/examples/playground/mcp/DESKTOP.md)
| [Windows x64 smoke kit](https://github.com/aiwaki/makc/blob/makc-desktop-mcp-v0.1.0-preview.9/examples/playground/mcp/WINDOWS_SMOKE.md)

## v0.1.0-preview.8

**Windows: brief focus changes.** If another window comes to the front
just before an action-enabled `makc_observe`, the helper now waits up to
400 ms for the selected, enabled window to return before scanning it.
It checks the window identity again and withholds action references if
focus is lost at the final check. The wait does not apply to a followed
modal dialog or to action dispatch.

**Windows can still lose focus.** A visible window may stay in the
background. If you see `not_focused`, bring the intended window to the
front, call `makc_observe` again and use a new reference. The helper
never activates a window or replays an action. If an action's outcome
is uncertain, check the result before deciding what to do next.

**Windows x64 smoke test.** After a `not_focused` result, the test
client allows three seconds for a fresh observation. If focus does not
return, the report marks the failed stage with `: not_focused`.
On a physical Windows 11 x64 PC, the local candidate passed eight
scenarios under load. All four Save/Cancel runs left the draft intact
and the destination empty. These were fixture tests, not live tests of
the final release archives.

Replace both Windows executables together. The helper protocol remains
at 8. Run `makc-desktop-mcp --check-install` after extraction.

This is a prerelease. macOS builds are not notarized. Windows can miss
fast intermediate pointer positions. Linux Desktop MCP is out of scope.
**Live Wayland has not been verified.**

[Setup and checks](https://github.com/aiwaki/makc/blob/makc-desktop-mcp-v0.1.0-preview.8/examples/playground/mcp/DESKTOP.md)
| [Windows x64 smoke kit](https://github.com/aiwaki/makc/blob/makc-desktop-mcp-v0.1.0-preview.8/examples/playground/mcp/WINDOWS_SMOKE.md)

## v0.1.0-preview.7

**Windows: replace both executables together.** The server requires
helper protocol 8. Run `makc-desktop-mcp --check-install` after extraction.

**Did the write start?** In preview.6, losing focus between observation
and `makc_set_text` could look like a lost reply. Windows now reports
`text was not sent` when the helper rejects the target before invoking
SetValue. The reference is spent. Call `makc_observe` and check the
window and field again. The error never includes the requested text.

Timeouts and lost replies remain ambiguous. A provider exception still
returns `unknown`, and an accepted write without exact readback returns
`unverified`. Nothing retries a write or takes focus back.

**Regression checks.** The Windows tests cover focus moving to another
window or the search box in Save As. The x64 smoke test now uses the
file-name reference immediately and checks the owner after readback.

**Known limitation: Windows can still lose focus.** Under load on a
physical Windows 11 x64 PC, the local candidate verified all 31 text
writes attempted across 16 interactive scenarios. Only 15 scenarios
completed: one Save As dialog lost focus before the file-name write.
With a separate console-free test launcher, only 1 of 8 scenarios
completed. The other seven reported `not_focused` before the first
write. Keep the target in the foreground. If focus changes, check the
window again with `makc_observe` before choosing a new reference.

This is a prerelease. macOS builds are not notarized. Windows can miss
fast intermediate pointer positions. Linux Desktop MCP is out of scope.
**Live Wayland has not been verified.**

[Setup and checks](https://github.com/aiwaki/makc/blob/makc-desktop-mcp-v0.1.0-preview.7/examples/playground/mcp/DESKTOP.md)
| [Windows x64 smoke kit](https://github.com/aiwaki/makc/blob/makc-desktop-mcp-v0.1.0-preview.7/examples/playground/mcp/WINDOWS_SMOKE.md)

## v0.1.0-preview.6

**Windows: replace both executables together.** The server now requires
Windows helper protocol 7. Run `makc-desktop-mcp --check-install` after
extracting the archive to catch a mismatched pair.

**One press, one dialog.** In preview.5, a single `makc_press` on a
classic Win32 button could time out with Save As already open, then show
another dialog after Cancel. For standard push buttons the helper now
checks the native control against the selected window and calls its
Microsoft Active Accessibility (MSAA) default action once. Other buttons
still use UI Automation Invoke. There is no retry or longer timeout.
Call `makc_observe` after a press, especially if the result is uncertain.

**Focus.** A foreground child control in the same process now counts as
focus on its top-level window. An owned dialog remains a separate target.
The offline Windows x64 smoke test counts click notifications and checks
that a press returns while the dialog is still open.

**Verification and limits.** We tested the fix on a physical Windows 11
x64 PC in an interactive RDP session. In the Windows Remote Desktop
profile editor, Save As opened once, Cancel returned to the original
draft, and no output file was created. This is a prerelease. macOS
builds are not notarized. Windows can miss fast intermediate pointer
positions. Linux Desktop MCP is out of scope. **Live Wayland has not
been verified.**

[Setup and checks](https://github.com/aiwaki/makc/blob/makc-desktop-mcp-v0.1.0-preview.6/examples/playground/mcp/DESKTOP.md)
| [Windows x64 smoke kit](https://github.com/aiwaki/makc/blob/makc-desktop-mcp-v0.1.0-preview.6/examples/playground/mcp/WINDOWS_SMOKE.md)

## v0.1.0-preview.5

**Windows users: update both executables together.** Preview.4 could read
the selected window behind the lock screen even though input was blocked
by the focus check. The new helper requires an active, explicitly unlocked
session. The server rejects older Windows helpers (protocol 6 required).
Run `makc-desktop-mcp --check-install` after extraction.

**Slow desktops.** The Intel build on Apple Silicon now allows 15 seconds
for the Rosetta startup probe. Native macOS still uses 3 seconds and
Windows uses 10. Prefer the native `darwin-arm64` ZIP on Apple Silicon.
On both platforms a capture now has up to 15 seconds for the accessibility
tree and image. Windows allows 3 seconds per tree scan. Incomplete trees
still cannot authorize actions.

**An uncertain press is not a failed press.** In a live Rosetta test,
the system Save sheet appeared even though the press returned `unknown`.
The tests now check the resulting window without repeating the press.
Agents should call `makc_observe` and check the effect before acting again.
Action deadlines remain 10 seconds, references expire within 45 seconds,
and shorter client deadlines still apply. No new tools or permissions.

This is a prerelease. Slow or changing windows may still require a fresh
observation. Parallels on Windows ARM64 is not a physical Windows x64
qualification; that check is still pending. macOS builds are not notarized.
Windows can miss fast intermediate pointer positions. Linux Desktop MCP
is out of scope and live Wayland has not been verified.

[Setup and checks](https://github.com/aiwaki/makc/blob/makc-desktop-mcp-v0.1.0-preview.5/examples/playground/mcp/DESKTOP.md)
| [Windows x64 smoke kit](https://github.com/aiwaki/makc/blob/makc-desktop-mcp-v0.1.0-preview.5/examples/playground/mcp/WINDOWS_SMOKE.md)

## v0.1.0-preview.4

Before selecting a window, run `makc-desktop-mcp --check-install` next
to the bundled observer. A successful check prints JSON with the server
version, OS, binary architecture and observer protocol. It does not open
a window, capture the screen, request permissions or test live actions.
Verify the archive's SHA-256 before extraction.

Action receipts now include `next_tool: "makc_observe"`. Every action
consumes its snapshot. A dialog can open even when a macOS press returns
`unknown`. Observe again and check the new window state. Do not retry
automatically. No new actions or permissions are enabled.

The separate Windows x64 smoke kit now contains this release's Windows
x64 ZIP. On an unlocked Windows 11 x64 desktop with English dialogs,
extract the kit and run `makc-smoke.exe` without Go or RDP.
Only `PASS_NATIVE_X64` counts as a live fixture pass. Preflight checks,
emulation and a fixture pass do not establish compatibility with a
normal application. See the [test guide](https://github.com/aiwaki/makc/blob/makc-desktop-mcp-v0.1.0-preview.4/examples/playground/mcp/WINDOWS_SMOKE.md).

This is a preview, not a live desktop qualification. Native Windows x64
testing is pending, and macOS archives are not notarized. Windows can
miss intermediate pointer positions. Linux desktop observation is not
included and live Wayland has not been verified.
[Setup and qualification checklist](https://github.com/aiwaki/makc/blob/makc-desktop-mcp-v0.1.0-preview.4/examples/playground/mcp/DESKTOP.md).

## v0.1.0-preview.3

This preview fixes four cases where an action could change the wrong
value, expose text in a diagnostic, or report a misleading result.

- `makc_set_text` rejects malformed Unicode before the JSON decoder can
  replace it with U+FFFD. An intentional U+FFFD, valid surrogate pairs,
  combining marks and an empty string still work.
- Invalid text arguments now produce a short error without echoing the
  supplied value. The helper is not called and the reference is not
  consumed by argument validation.
- `makc_scroll` checks the measured position even when the helper reports
  `verified`. A missing measurement or a difference of more than one
  percentage point requires a new observation. The scroll may already
  have happened, so do not retry automatically.
- On macOS, the helper finishes checking the scrollbar's window or sheet
  before rechecking focus, process identity and snapshot expiry. If any
  check fails, the helper stops before writing.

**Upgrade both executables together.** The macOS server now requires
observer protocol 3 and rejects the previous helper at startup. The
Windows helper protocol and all action opt-ins are unchanged.

See the [setup guide](https://github.com/aiwaki/makc/blob/makc-desktop-mcp-v0.1.0-preview.3/examples/playground/mcp/DESKTOP.md).
macOS archives are not notarized. Native Windows x64 desktop testing is
pending. Linux desktop observation is not included, and live Wayland has
not been qualified.

## v0.1.0-preview.2

On macOS, Desktop MCP can now act on eligible controls in an attached
system Save sheet. The first preview could see the sheet and its Cancel
button but returned `no_targets`. The observer now checks each control's
accessibility ancestry against the active sheet. Controls in the covered
window stay unavailable until the sheet closes.

The live macOS regression test fills a field, opens the system Save
sheet, presses Cancel, and verifies that the same window returns without
creating a file. Upgrade the desktop server and native helper together.
There are no new action opt-ins or changes to Windows action behavior.

See the [setup guide](https://github.com/aiwaki/makc/blob/makc-desktop-mcp-v0.1.0-preview.2/examples/playground/mcp/DESKTOP.md)
for installation and verification. macOS archives are not notarized.
Linux desktop observation is not included, and live Wayland has not
been qualified.

## v0.1.0-preview.1

This is the first preview of `makc-desktop-mcp`. It runs locally over
MCP stdio and gives a client a view of one window you select. It is
separate from the headless scenario tools in `makc-mcp`.

- Observe a bounded accessibility tree and a window image. On Windows,
  add `--with-screenshot` to include the image.
- Independently opt into button presses, text replacement, and vertical
  scrolling through the native accessibility APIs. Actions use a recent,
  single-use reference from the observed window and are still subject to
  the client's own approval rules. There is no global keyboard or
  pointer input.
- On Windows, optionally follow a foreground modal dialog directly
  owned by the selected window in the same process. Take a new
  observation before acting in the dialog or after returning to its owner.

The archive contains the server and its matching native helper. Keep
them together and verify the SHA-256 file before extracting. Builds are
available for macOS 14+ and Windows 11, on ARM64 and x64. macOS archives
are not notarized; the guide includes instructions for building locally.

See the [setup guide](https://github.com/aiwaki/makc/blob/makc-desktop-mcp-v0.1.0-preview.1/examples/playground/mcp/DESKTOP.md)
for permissions, client configuration, and test commands. CI checks the
packaged executables and MCP protocol without opening a desktop. Separate
live checks covered two dialog workflows:

- macOS: from Codex, open the fixture's attached confirmation sheet,
  observe it in the window image, press Cancel, and verify that the sheet
  closed and the fixture reported cancellation.
- Windows 11 ARM64: follow a standard Save dialog, replace the file name,
  cancel, and verify that nothing was saved.

The preview does not include a desktop observer for Linux. Live Wayland
has not been qualified.
