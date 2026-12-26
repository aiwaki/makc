# Desktop MCP v0.1.0-preview.4: security regression results

Scope: the packaged stdio server, its action opt-ins and the native helper
boundary. These are focused regression results, not a general vulnerability
scan or an interactive Windows qualification.

## Results

The following checks passed on both local macOS packages (Apple Silicon
native, Intel via Rosetta). SHA-256 identifies the local builds tested,
not the separately built GitHub release assets.

| Target | Local package SHA-256 |
| --- | --- |
| darwin-arm64 | `04be502efcc4f162afa1c833fdb297a8d8e5e5659455002b52aeb35b331c38ef` |
| darwin-amd64 | `4764ad6cecec06d0a08f0e33f8b05f469439470c4534e171b25a73ead01b7d7d` |

- `TestPackagedDesktopStartup`: 8/8 permission combinations per package.
  The install probe worked outside the installation directory and
  rejected an attempt to combine it with action flags.
  The default catalog contained only `makc_observe`. All 12 direct calls
  to disabled action names per package failed as unknown tools. No window
  observation or desktop permission was needed.
- `TestUnknownPressRequiresObservationWithoutRetry`: the helper fixture
  returned an ambiguous result with an incorrect next action. The server
  prescribed a fresh observation, rejected the consumed ref and dispatched
  exactly once. Both MCP packages also passed three shuffled race runs on
  Apple Silicon.
- The release preflight fixture rejected a Windows x64 archive that
  differed from the copy in the smoke kit even after the standalone
  archive's checksum was recomputed. This is not a live Windows check.
- `TestDesktopStdioWithoutDesktop`: eight malformed text requests left the
  fixture write ledger unchanged and the same reference usable. Unicode
  errors matched the fixed diagnostic. Neither private markers nor native
  write diagnostics were returned.
- `TestScrollReceiptMatchesRequest`: 11/11 cases. A contradictory receipt
  could not verify a scroll or authorize a retry. The inclusive boundary
  accepted 0.70 to 0.71 and rejected 0.70 to 0.71000000000001.

## Reproduce

From the repository root, with the ZIP and its matching SHA-256 file in
the same directory:

```sh
bash examples/playground/verify-desktop-mcp.sh path/to/makc-desktop-mcp-darwin-arm64.zip
```

The Desktop preview jobs run this command against each platform's own
package before uploading it. Any failed assertion exits nonzero and
blocks draft creation. The macOS stdio fixture uses the macOS observer
protocol; Windows uses its own fixture. The opt-in matrix runs against
the actual packaged server and sibling helper on both platforms.
