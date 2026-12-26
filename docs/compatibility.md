# makc 1.x compatibility

The Go module stays at `github.com/aiwaki/makc`. Version 1.0.0 supports
Go 1.23 and newer and builds with `CGO_ENABLED=0`. Updating from 0.9.0
requires no import changes.

## Public Go packages

The documented API in the root package and [scenario](../scenario/) is
stable throughout 1.x under the source compatibility rules below.
Exported functions keep their signatures and documented behavior.
We keep the deprecated `pkg/types`, `pkg/types/keys`
and `pkg/types/buttons` forwarding packages for this major version. New
code should use the root package. Removing a stable API or changing its
meaning requires a new major version.

Minor releases may add exported names, struct fields, enum values, targets
and backend capabilities. Unkeyed struct literals are **not** covered:
adding a field can break `makc.Point{10, 20}`. Use
`makc.Point{X: 10, Y: 20}` instead. Handle unknown enum values
and check capabilities at runtime. Do not rely on struct memory layout,
unexported types, internal packages, exact error messages or native packet
counts. Fixes can reject previously accepted invalid input. Changes to the
minimum Go version will be announced in minor release notes, not patches.

## Behavior to rely on

- Validation, dry runs, offline preflight and headless simulation do not
  open a desktop, request input permissions or send system input. A plan
  describes requirements, not delivery. A client created with `Open` can
  send real events, including through `RunChecked`.
- Go sequence and event indices are zero-based. In execution reports,
  -1 means no failure at that level or an unknown position. Use
  `errors.Is` and `errors.As`, including `*SequenceExecutionError`, to
  inspect both the operation failure and any `ReleaseErr`.
- Recovery is best effort. A confirmed prefix counts logical events and
  excludes recovery. An uncertain result is not permission to retry:
  the original event may already have reached the application.
- Virtual time advances programmed pauses only. Cancellation of a virtual
  run does not cancel the caller's context. Hotkeys and emergency stops
  require a live listener; they cannot interrupt an in-flight system call.
- Desktop coordinates use the backend's units, not necessarily screenshot
  pixels. Refresh geometry after layout changes. No persistent monitor IDs
  or order beyond the primary surface are guaranteed.

## Files and tools

The [JSON v1 scenario format](../scenario/README.md) keeps existing valid
documents readable within the documented profile limits. A breaking
format change needs a distinct version. Use the shared decoder and
compiler, not a marshaled Go execution report, for portable scenarios.
Unknown fields are rejected, so a newer writer targeting an older reader
must restrict itself to fields that reader knows.

The CLI's human-readable text, diagnostic JSON and example programs are
not persistent scenario formats. Playground, MCP, Desktop MCP and the
[companion firmware](https://github.com/aiwaki/makc-hid-firmware) ship
separately. A library tag does not publish or qualify any of them.

## Platform limits

HID remains experimental and has not been tested on physical hardware.
Its wire protocol and device behavior may change independently. No
live Wayland session has been qualified. Isolated portal tests are not
a substitute for interactive consent and observed input. Windows observers
can miss closely spaced moves. CI and simulated failures do not establish
delivery, focus, exact timing or permissions in a user's session.

See [CONTRIBUTING](../CONTRIBUTING.md) for reproducible checks and
[CHANGELOG](../CHANGELOG.md) for version-specific changes.
