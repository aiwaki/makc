# makc MCP

`makc-mcp` is a local MCP server for inspecting and testing [makc Playground](https://aiwaki.github.io/makc/) scenarios over stdio. It does not open a desktop, request OS permissions, or send real mouse or keyboard events.

## Install

Download a binary for Windows, macOS, or Linux (x64 or ARM64) and the SHA-256 checksums from the [MCP release](https://github.com/aiwaki/makc/releases/tag/makc-mcp-v0.2.0). On macOS and Linux, make the downloaded file executable with `chmod +x`. Run the binary with `--version` to check the installation. Configure your client with its absolute path and no arguments.

To build from a checkout, use Go 1.25 or later. This module pins [MCP Go SDK v1.9.0](https://github.com/modelcontextprotocol/go-sdk/tree/v1.9.0) and the published [makc v1.0.0](https://github.com/aiwaki/makc/releases/tag/v1.0.0). The library module still targets Go 1.23.

```sh
cd examples/playground/mcp
go build -mod=readonly -o makc-mcp .
```

For Windows, use `makc-mcp.exe` as the output name.

## Connect

Clients using an `mcpServers` JSON configuration:

```json
{
  "mcpServers": {
    "makc": {
      "command": "/absolute/path/to/makc-mcp",
      "args": []
    }
  }
}
```

In Codex, add to `config.toml`:

```toml
[mcp_servers.makc]
command = "/absolute/path/to/makc-mcp"
args = []
```

On Windows, use the absolute path to the `.exe`; in JSON spell backslashes as `\\`.

### Smoke test in Codex

1. Check that `codex mcp get makc` points to your installed binary, then open a fresh Codex session.
2. Open the [Playground](https://aiwaki.github.io/makc/), leave the default scenario and partial-send fault unchanged, and export the JSON.
3. Give the JSON to Codex and ask it to call `makc_dry_run` with `step_offset: 0`, then `makc_simulate` with the same scenario.

The default scenario plans 6 steps, 7 logical events, and a 180 ms pause.
The simulated short write stops at index 3 (step 4 in the Playground).
It accepts 3 events before the stop, recovers with 1 button release, and
leaves no controls held. No system input is sent.

## Tools

All tools take the JSON v1 export as a `scenario` **object**, not a path or a JSON-encoded string. To inspect a long scenario, call `makc_dry_run` with no offset first, then request pages:

```json
{
  "scenario": {
    "version": 1,
    "steps": [
      {"kind": "move", "x": 140, "y": 90},
      {"kind": "mouse", "button": "left", "action": "click"}
    ],
    "fault": {"mode": "partial", "step": 1, "accepted": 1}
  },
  "step_offset": 0
}
```

| Tool | Result |
|---|---|
| `makc_validate` | Validates all steps and reports warnings, including unmatched presses and releases. |
| `makc_dry_run` | Reports logical events, pause time in milliseconds, and backend requirements. With `step_offset`, returns up to 50 steps and, when there are more, `next_offset`. |
| `makc_simulate` | Reports the outcome, failed step, per-batch accepted-event counts, recovery releases and controls still held. Only this tool uses the optional `scenario.fault`. |

`step_offset` is only for dry run. All MCP step and event indices are zero-based. Validation and dry run report the full warning count and the first 16 warnings without echoing typed text. Every tool returns a short text summary and structured content: `{"ok":true,"data":{...}}` or `{"ok":false,"error":{"message":"...","step_index":0}}`. `step_index` is omitted when the error does not belong to one step.

Use `partial` for a short write or `cancel` to simulate cancellation at an input-producing step, after accepting `accepted` logical events from its batch. Both return `ok: true`, with a simulation outcome of `failed` or `canceled`. A failed recovery is reported separately as `release_error`. The simulator attempts to release confirmed presses with a matching release in the plan; deliberately unpaired holds can remain in `held`. Client cancellation cancels the request itself.

On each dry-run page, `start_ms` is the sum of programmed pauses before
the step, measured from the beginning of the scenario, not the page.
It is a planned offset, not a measurement of elapsed time.

All tools advertise the [shared JSON v1 schema](https://github.com/aiwaki/makc/blob/v1.0.0/scenario/v1.schema.json).
Simulation includes `completed_steps`, the optional zero-based `failed_event`,
`programmed_pause_ms`, `elapsed_ms`, `recovery_attempts` and
`delivery_uncertain`. The latter describes the test backend only. A
successful dry run or simulation does not establish system delivery.

## Limits

| Operation | Scenario JSON | Steps | Total programmed pauses |
|---|---:|---:|---:|
| MCP validate, MCP dry run, CLI `inspect` | 1 MiB | 1,024 | No total limit |
| MCP simulate, browser Playground, native `makc-run` | 64 KiB | 64 | 15 s |

Any single pause is limited to 5 seconds. Analysis does not wait for pauses. The input frame limit for stdio is 2 MiB.

Dry run and simulation do not confirm native delivery. Real system input is only available through the separate native [`makc-run` command](../README.md#run-on-your-own-desktop). The Windows observer can miss rapidly successive cursor points; live Wayland replay is not qualified. The MCP server does not capture screenshots, observe the desktop, or invoke the native runner.

For development, a separate [desktop preview](DESKTOP.md) can read one
selected macOS or Windows window and optionally press accessible buttons,
replace accessible text, or scroll an accessible area. It is not part of the
headless release.
