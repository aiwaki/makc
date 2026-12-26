# Scenario MCP: text-redaction regression results

Scope: the offline tools in `examples/playground/mcp` consuming the shared
JSON v1 scenario package. This is a focused security regression test, not
a dependency scan, an audit of the host agent or a Desktop MCP test.

`TestSecurityScenarioTextRedaction` sends a synthetic text marker through
the registered handlers using the SDK client and in-memory transport. It
checks both the text summary and structured result, and inspects the server
log after the sessions close. The marker must not appear in any of them.

| Case | Expected outcome | Result |
| --- | --- | --- |
| Validate and paged dry run | Success without input text | 2 passed |
| Simulate, partial write and cancellation | Completed, failed and canceled traces respectively | 3 passed |
| Oversized text step, one call per tool | Structured tool errors without input text | 3 passed |

Local verification: three runs under the race detector on Apple Silicon.
The full MCP suite, including the subprocess cancellation and session reuse
test, also passed without cgo on macOS ARM64 and on amd64 through Rosetta.

From `examples/playground/mcp`:

```sh
go test -race -mod=readonly -count=3 -run '^TestSecurity' -v .
CGO_ENABLED=0 go test -buildvcs=false -mod=readonly -count=1 -v .
```

The [stdio jobs](../../../../.github/workflows/makc-mcp.yml) run the
package tests against each platform's compiled server. A failing assertion
blocks publication. The original JSON still contains the supplied text;
avoid putting credentials into scenarios.
