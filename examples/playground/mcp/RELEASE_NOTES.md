# makc MCP release notes

## v0.1.0

First release of `makc-mcp`, a local stdio server with three tools:
`makc_validate`, `makc_dry_run`, and `makc_simulate`. It never opens a
desktop, requests OS permissions, or sends system input.

- Use the same JSON v1 scenarios as the Playground. Analysis accepts up to
  1 MiB and 1,024 steps without waiting for pauses. Ask for the dry-run
  summary or page through steps in groups of up to 50.
- Simulate partial sends and cancellation; get accepted-event counts,
  recovery releases, held controls, and a separate release error when
  recovery fails. Simulations retain the Playground limits.
- Tool errors and normal results both include schema-checked structured
  content and a short text summary. Step indices are zero-based and
  typed text is not echoed.
- Download a native binary for Windows, macOS, or Linux (x64 or ARM64).
  See the [MCP README](https://github.com/aiwaki/makc/blob/makc-mcp-v0.1.0/examples/playground/mcp/README.md)
  for client configuration and limits.

Dry run and simulation do not confirm OS delivery. Real input requires
the separate native `makc-run`. The Windows observer can miss closely
spaced cursor points, and live Wayland replay remains unqualified.
The Playground and Go library have separate release versions.
