# Contributing

Thanks for helping improve makc.

## Development

Run the default checks before opening a pull request:

```sh
bash scripts/check.sh
```

The check script runs formatting, tests, cross-platform compile checks, and
`go vet` for the supported targets.

For headless protocol fuzzing and scenario benchmarks:

```sh
go test -run '^$' -fuzz '^FuzzResponse$' -fuzztime=15s ./internal/hidbridge
go test -run '^$' -bench '^BenchmarkSequence' -benchmem .
```

## Compatibility checks

Run the public contract tests without a desktop:

```sh
CGO_ENABLED=0 go test -count=1 -run '^TestV1' .
go test -race -mod=readonly ./...
```

For a release, compare against the previous tag with
`golang.org/x/exp/cmd/apidiff` installed outside this module. From the
previous clean checkout, export the API, then compare in the candidate
checkout using the same Go toolchain:

```sh
apidiff -m -w /path/to/previous.api github.com/aiwaki/makc
# From the candidate checkout:
apidiff -m -incompatible /path/to/previous.api github.com/aiwaki/makc
```

Investigate every incompatible change against the
[compatibility policy](docs/compatibility.md). Test the published module
from an external consumer with no workspace or replace directive. In a
graphical Windows or macOS session, `MAKC_TEST_DISPLAYS=1 go test -count=1
-run '^TestDisplayNative$' -v .` reads display geometry without sending input.

## Pull Requests

- Keep changes focused and describe the user-visible behavior.
- Add or update tests when changing API behavior, backend behavior, parsing, or
  timing helpers.
- Update README or GoDoc when adding exported API.
- Mention any platform that could not be tested locally.

## Platform Notes

Some backends require OS permissions or an interactive desktop session:

- macOS event injection requires Accessibility permission.
- Linux `/dev/uinput` access may require group or udev configuration.
- Linux evdev listening requires readable `/dev/input/event*` devices.
- Windows smoke testing should run in an interactive user session.

### Wayland portal cancellation

From a terminal in a live Wayland session with `wev` and `stdbuf` installed:

```sh
MAKC_TEST_WAYLAND_INPUT=1 go test -run '^TestPortalWaylandReleaseIntegration$' -count=1 -v .
```

Grant pointer and keyboard access in the portal dialog. Then click once
inside the `wev` window and leave it focused without touching the mouse or
keyboard. The test cancels each hold on its first observed press and requires
the Wayland client to receive both releases before closing the portal
session. It does not need `sudo` or access to evdev or uinput.
