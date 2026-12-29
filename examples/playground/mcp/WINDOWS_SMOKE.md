# Desktop MCP Windows x64 smoke test

This kit exercises the server and helper ZIP from the same release on
an unlocked Windows 11 x64 desktop with English system dialogs. It uses
disposable Win32 and Windows Forms windows and the real Windows Save dialog. It
does not drive Notepad, attach to existing apps, or require RDP, Go, an
administrator account, a compiler or an internet connection.

1. Verify the kit ZIP against its published SHA-256 file, then extract
   the **whole** kit into a new writable local folder. Leave
   `support` and the ZIP inside it intact. Do not run from inside the ZIP.
2. Double-click `makc-smoke.exe`. Leave the test window in front. Do not
   type, click Save or switch windows. If Windows blocks the unsigned
   test utility, stop and report the message; do not lower security settings.
3. Read the console and keep the new `makc-result-*.json` next to the
   program. Only `PASS_NATIVE_X64` means the complete native test passed.
   On failure, include the console diagnostic with the report after
   checking it for private paths. For a retry, run the program again.

The launcher verifies both SHA-256 digests, extracts only the two release
executables into a fresh temporary directory and checks their version
and protocol. The client talks to the server over local MCP stdio.
It first presses a classic Win32 button, checks that the call returns
while its dialog is still open, and verifies that the window received
exactly one click notification. In a separate window it verifies a draft,
opens Save, checks the owned dialog and JPEG, edits
the Unicode file name, reads it back via UI Automation and presses Cancel.
It checks that the original draft is intact, old references are rejected
and the destination directory is empty **before** cleanup. The disposable
window never writes a document, even on unexpected acceptance; a positive
Cancel result is required independently of the empty directory.

The kit does not lock or unlock Windows. A pass does not qualify recovery
after a session change. If the session is interrupted, inspect the test
window before starting another run; do not reuse old references.

The report contains test metadata, not screenshots, window trees, paths
or typed text. There is no upload. The kit is a separate test artifact,
not an update to the release. The original ZIP in `support` includes the
Go and dependency license notices.

## Diagnostics

If the test window is visible behind another app, Windows may still
report `not_focused`. After the first such observation, the smoke client
allows up to three seconds for a fresh observation with focus. It never
repeats a press or text replacement. If the window stays in the background,
the test fails and the report stage ends in `: not_focused`. Run the kit
from an unlocked desktop where the test window can stay in front.

- `makc-smoke.exe --preflight`: verify files, startup and protocol only
  (no GUI). A successful result is `PREFLIGHT_ONLY`.
- `makc-smoke.exe --emulated`: exercise the x64 build on Windows ARM64.
  A successful result is `EMULATED_ONLY`, never native qualification.

Exit code 0 means the selected mode succeeded, 1 means failure and 2
means invalid arguments. A missing report is not evidence of success.
