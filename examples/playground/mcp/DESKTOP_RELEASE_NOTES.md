# makc Desktop MCP release notes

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
