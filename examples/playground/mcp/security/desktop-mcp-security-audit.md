# Desktop MCP v0.1.0-preview.3: security regression results

Scope: the packaged stdio server, its action opt-ins and the native helper
boundary. These are focused regression results, not a general vulnerability
scan or an interactive Windows qualification.

## Results

The following checks passed on both local macOS packages (Apple Silicon
native, Intel via Rosetta). SHA-256 identifies the local builds tested,
not the separately built GitHub release assets.

| Target | Local package SHA-256 |
| --- | --- |
| darwin-arm64 | `4069216f5962de8af55c6e384d1f22ac3c8b04e3d4702f14ad0e39f70f086756` |
| darwin-amd64 | `a7994595aae69160d7f54102d66c27633b9561049947c5ce2387bbab402ee9c8` |

- `TestPackagedDesktopStartup`: 8/8 permission combinations per package.
  The default catalog contained only `makc_observe`. All 12 direct calls
  to disabled action names per package failed as unknown tools. No window
  observation or desktop permission was needed.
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
