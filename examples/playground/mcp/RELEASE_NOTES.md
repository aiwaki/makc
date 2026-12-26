# makc MCP release notes

## v0.2.0

Open the [Playground](https://aiwaki.github.io/makc/), export the example
and pass the JSON object to `makc_dry_run` with `step_offset: 0`. The
click at index 3 has `start_ms: 180`, the same point shown on the step
timeline. Offsets stay relative to the whole scenario across pages.

Run `makc_simulate` with that export. The default partial send interrupts
the click at event index 1. The report now distinguishes `failed_event`,
`completed_steps`, `recovery_attempts` and `delivery_uncertain`. Compare
`programmed_pause_ms` with `elapsed_ms` to see the difference between
planned pauses and actual runtime. A simulated failure is a normal result.

The three tools use the JSON v1 schema and runtime from the published
[makc v1.0.0](https://github.com/aiwaki/makc/releases/tag/v1.0.0).
The server remains offline: no desktop, permissions or system input.
Client cancellation and text redaction are covered by regression tests.

Download your platform's binary and verify it against `SHA256SUMS`.
Use `--version` to check the binary and no arguments for MCP stdio.
See [client setup and limits](https://github.com/aiwaki/makc/blob/makc-mcp-v0.2.0/examples/playground/mcp/README.md).
Desktop MCP is a separate preview. Live Wayland remains unqualified.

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
