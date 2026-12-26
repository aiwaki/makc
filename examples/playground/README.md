# makc Playground

A standalone WebAssembly demo for building input sequences, reviewing their
dry-run plan, and simulating partial sends or cancellation. The browser runs
the existing Go planner and `NewTestClient` in a worker. It never opens a
system input backend, requests permissions, or sends real input.

See the [release notes](RELEASE_NOTES.md) for what was verified and where
recognition can still miss.

The browser workbench and the headless `inspect` command are the stable
surface. Native replay and gesture recognition remain separate, optional
tools.

Open the [hosted Playground](https://aiwaki.github.io/makc/) without
installing anything. GitHub Pages serves the same static files as the
latest stable Playground release, not development builds.

The header links to the GitHub project and the loaded build's release
notes. The browser only draws a preview of the pointer; real system
input requires the separate native [makc-run](#run-on-your-own-desktop).

## Run from the ZIP

Download `makc-playground.zip` and `makc-playground.zip.sha256` from the
[Playground release](https://github.com/aiwaki/makc/releases/tag/playground-v1.1.0).
In the download directory:

```sh
shasum -a 256 -c makc-playground.zip.sha256
unzip makc-playground.zip -d playground
python3 -m http.server 4173 --bind 127.0.0.1 --directory playground
```

Open [makc Playground](http://127.0.0.1:4173/). You do not need Go to run
the ZIP.

## Run locally

From the repository root, with a full Go installation (including
`wasm_exec.js`) and Python 3:

```sh
bash examples/playground/build.sh
python3 -m http.server 4173 --bind 127.0.0.1 --directory dist/playground
```

Open `http://127.0.0.1:4173`. The output is a static site: it can also be
served from any static HTTP host. No API server or desktop companion is
needed. Use the same Go installation to build the module and copy its
matching `wasm_exec.js`.

## Inspect an exported scenario

Export a scenario from the Playground and review it locally from the
repository root:

```sh
go run ./examples/playground/cmd/inspect /path/to/makc-scenario.json
```

Use `-` instead of a filename to read from stdin. The command independently
validates the file and prints the dry-run plan, backend requirements, and
warnings with one-based step numbers. It does not print typed text, honor
simulation fault settings, wait for pauses, or open a system input backend.

For offline analysis, `inspect` accepts up to 1 MiB and 1,024 steps, with
no total pause cap. The browser and native runner still limit a scenario
to 64 KiB, 64 steps, and 15 seconds of programmed pauses. A single pause
can be at most 5 seconds in either profile.

Browser import uses the same version 1 decoder. Both tools reject malformed
JSON, unsupported versions, or unknown fields. The browser keeps the
optional `fault` settings so that re-importing an export can reproduce the
same simulation.

Use [makc MCP](mcp/README.md) to validate, page through a dry-run plan, or
simulate a failure from an MCP client. It runs locally over stdio without
accessing the desktop or sending system input.

## Replay in a native test window

On macOS with `swiftc` available, open a local test window from an export:

```sh
bash examples/playground/native-preview.sh /path/to/makc-scenario.json
```

The Go planner validates the file before the window opens. Select **Run in
test window** to start. **Stop**, Escape, or switching away stops the replay.
The window shows a local pointer, click target, and event trace. Mouse button
and key events are delivered to its own AppKit view. Pointer moves and scroll
are visualized locally; keys are shown by name rather than mapped to physical
macOS key codes. No system cursor movement, background or global input,
Accessibility permission, or browser-to-desktop service is used. Simulation
fault settings stay in the browser demo.

## Run on your own desktop

`makc-run` is a separate native command for Windows, macOS, and Linux. It
has no browser integration or background listener. Build it on the target
machine and pass an exported file from an interactive terminal:

```sh
go build -o makc-run ./examples/playground/cmd/makc-run
./makc-run /path/to/makc-scenario.json
```

In PowerShell, build with `-o makc-run.exe` and launch
`.\makc-run.exe C:\path\to\makc-scenario.json`.

The command shows all steps, including quoted text, before accepting
`RUN`. After the backend is ready, you have three seconds to focus the
intended app. Events go to the desktop under normal OS routing, not to a
specific window. Interrupt from the terminal with Ctrl+C. The command
does not open a backend without confirmation, rejects unmatched presses
and releases, and ignores browser simulation faults. On failure it
reports the failed step and any separate cleanup error.

- **Windows:** documented Win32 SendInput, with normal UIPI restrictions.
- **macOS:** CoreGraphics, subject to the OS Accessibility permission.
- **Linux:** requires a desktop with the XDG Remote Desktop Portal and
  approval of pointer and keyboard control. Absolute moves require selecting
  a monitor and use its logical coordinates. Text steps are not supported;
  the command rejects them before opening the portal. There is no fallback
  if a session does not provide the portal.

## Measure tag attribution across processes

In an interactive Windows VM, place the pointer on the primary display
with no mouse buttons held. Run from PowerShell:

```powershell
go build -o input-probe.exe ./examples/playground/cmd/input-probe
.\input-probe.exe --local-test
```

The command starts a separate observer and sends eight one-pixel mouse
movements per test client through Win32 SendInput. It does not click or type,
and does not record coordinates, keys, or unrelated input. No manual samples
are required. The observer leaves real OS events unchanged. The JSON report
counts the original injection flags for each client, then evaluates two
views: attribution with the tag alone, and abstention when the tag is hidden
from the evaluator. This is a delivery check for tagged input, not a model or
an accuracy estimate for arbitrary desktop events. The live Windows run
requires a logged-in desktop; the report logic can also be tested headlessly.

On Windows 11 ARM64 in Parallels, the full-width default tag did not match
what the hook received, although its low 32 bits matched. The probe now
uses distinct, nonzero 31-bit test tags. With those tags the VM test
observed and attributed all 16 movements, and all 16 retained the
injected flag. This observation is specific to the tested path; it does
not change the library's default tags.

## Recognize cursor gestures

`pattern-check` compares a live stream of coordinates with named
templates. Each template is a Playground scenario with an absolute
anchor and at least two subsequent moves. Pauses are allowed but do not
affect the template shape. On Windows, build and run it independently of
the application moving the pointer:

```powershell
go build -o pattern-check.exe ./examples/playground/cmd/pattern-check
.\pattern-check.exe -live corner=examples/playground/testdata/corner.json
```

In this example, move the cursor right and then down. The Windows reader
only polls the local cursor coordinates; it can miss points between
samples. It closes the current stroke after 300 ms at rest. Use Ctrl+C
to stop, or use `-duration 10s` for a bounded run.

On any platform, the same matcher reads one JSON point per line on stdin:

```sh
printf '%s\n' '{"x":40,"y":20}' '{"x":120,"y":20}' '{"x":120,"y":80}' | \
  go run ./examples/playground/cmd/pattern-check corner=examples/playground/testdata/corner.json
```

Matches are emitted immediately as JSON lines with one-based point ranges
and a normalized distance (lower is closer). Translation and uniform
scale do not matter; rotation and drawing order do. The threshold is
adjustable with `-distance`. Ambiguous matches are left unclassified.
There is a bounded in-memory window (`-window`, 48 points by default),
no saved input history, and no modification of the cursor path. A match
describes the shape, not who produced it. Keyboard recognition is not
inferred from pointer coordinates.

### Recognize a scenario as it runs

For a single-command launch on Windows, build the three tools into the same
directory, then opt into observation:

```powershell
go build -o dist/makc-tools/ ./examples/playground/cmd/makc-play ./examples/playground/cmd/makc-run ./examples/playground/cmd/pattern-check
.\dist\makc-tools\makc-play.exe -observe examples/playground/testdata/corner-replay.json
```

`makc-play` starts the observer first. If it cannot load the template or
read the live cursor, replay does not start. Once observation is ready,
`makc-run` still reviews the scenario and requires `RUN` in an interactive
terminal. On exit the launcher stops its observer. Only matches are printed;
the launcher does not send coordinates, trace history, or source labels
between the two programs. Use `-observe -model model.json` before the
scenario path to watch for trained gestures instead of the route template.

For QA, make the observation an assertion:

```powershell
.\dist\makc-tools\makc-play.exe -observe -expect route examples/playground/testdata/corner-replay.json
```

In assertion mode the observer checks that it can read coordinates, then
waits until confirmation and the replay countdown are complete. It starts
from a fresh cursor position before replay is released. Mouse motion during
review and the countdown cannot satisfy the assertion. Exit code 0 means
replay completed and the expected pattern was observed. Exit code 3 means
replay completed but it was not observed. Other failures, including replay
errors, are reported separately.

Without a model, `-expect route` checks the scenario's actual screen
positions in order, not just its shape. It accepts moves within 3 pixels
of each waypoint (less for closely spaced points) and from 50 ms before
to 250 ms after its scheduled offset from arming. Consecutive identical
waypoints count once. Use an absolute starting point, then absolute or
relative moves with any needed pauses. `-observe` without `-expect` still
matches shapes without requiring the same position or scale. Neither mode
proves which process produced the motion or how an app responded.

To change the tolerances for a fixed route assertion:

```powershell
.\dist\makc-tools\makc-play.exe -observe -expect route -route-radius 5 -route-early 80ms -route-late 500ms examples/playground/testdata/corner-replay.json
```

`-route-radius` takes 0 to 50 pixels. `-route-early` and `-route-late` each
take a duration from 0 to 2s. These flags apply only to `-expect route`
without a model. Larger tolerances can accept more unrelated motion and do
not change the replay or its programmed pauses.

`testdata/corner-fast.json` uses the same waypoints without pauses. It
illustrates why successful replay does not guarantee observation: a polling
observer may miss short-lived positions. The launcher never inserts pauses.

In an interactive Windows 11 ARM64 VM, the paused corner passed the route
check (exit 0). The fast corner completed replay but missed the route check
(exit 3). A separate learned gesture test reported `check` and exited 3
when `caret` was expected. These are sample runs, not guarantees about
which waypoints a polling observer will see on other systems.

For a cursor-only scenario, use the same export as the template and as the
input to the runner. You can also run the tools yourself in two separate
PowerShell windows:

```powershell
.\pattern-check.exe -live route=examples/playground/testdata/corner-replay.json
.\makc-run.exe examples/playground/testdata/corner-replay.json
```

Confirm in the runner as usual. The observer only reads cursor coordinates;
it does not insert a gesture or change waypoints, pauses, or the final
position. The file provides the route to recognize, so this mode does not
require a trained class for its shape. Very fast consecutive moves can go
unseen between samples. If the scenario needs visible waypoints, include
the corresponding pauses explicitly in the scenario.

### Benchmark live gesture recognition

On an idle, logged-in Windows test VM, run from the repository root:

```powershell
go build -o dist/live-gesture-pattern-check.exe ./examples/playground/cmd/pattern-check
go test -c -o dist/live-gesture-bench.test.exe ./examples/playground/cmd/makc-run
$env:MAKC_LIVE_GESTURE_BENCH = '1'
$env:MAKC_LIVE_OBSERVER = (Resolve-Path dist/live-gesture-pattern-check.exe).Path
.\dist\live-gesture-bench.test.exe '-test.run=^TestLiveGestureBenchmark$' -test.v
Remove-Item Env:MAKC_LIVE_GESTURE_BENCH,Env:MAKC_LIVE_OBSERVER
```

The benchmark moves the cursor; it never clicks or types. Don't interact with
the VM during the run. It replays five trials each of a right angle among
other movements, a similar angled route, an incomplete route, and the same
right angle with no pause between the last two moves. It uses a fresh
`pattern-check` process and the same geometric template for every trial.

The report counts misses, trials with false matches, and false match events.
Every match in a negative trial is false. In a positive trial, a notification
before the first leg starts or at least 400 ms after the last move returns is
also false. `latency_ms` is the time from the last move returning to receipt
of the first in-window match, including observation and pipe delay. A
negative value means a match arrived before replay finished. The observer
retains only its bounded in-memory recognition window; the report records
no cursor coordinates. Misses and false matches are measurements, not test
failures; a replay or observer error invalidates the run.

In one Windows 11 ARM64 VM run, all five trials among other movements
matched, with notifications arriving about 0 to 8 ms after the final move
returned. Neither negative case matched in five trials, and all five fast
trials reached the endpoint without a match. These results describe that
run, not an accuracy guarantee or a minimum delay for other machines.

For fixed screen waypoints and timing, run the other test in the same
executable:

```powershell
$env:MAKC_LIVE_ROUTE_BENCH = '1'
$env:MAKC_LIVE_OBSERVER = (Resolve-Path dist/live-gesture-pattern-check.exe).Path
.\dist\live-gesture-bench.test.exe '-test.run=^TestLiveRouteToleranceBenchmark$' -test.v
Remove-Item Env:MAKC_LIVE_ROUTE_BENCH,Env:MAKC_LIVE_OBSERVER
```

This checks the radius and both time tolerances against deliberate offsets.
It then compares pauses of 0, 8, 16, 32, and 80 ms at the corner with default
and wider time windows. The test takes about three minutes. The
[release notes](RELEASE_NOTES.md#v011-tune-fixed-route-assertions) include a
sample run.

### Train a gesture model

The optional model mode evaluates completed strokes rather than matching
prefixes. It uses a short idle gap (or EOF on stdin) as the stroke boundary.
It rejects the `other` class, low scores, close calls, and strokes larger
than its window. It does not collect training data or keep a runtime history.

Training is separate from the Go recognizer. Use labeled NDJSON strokes
with `session`, `label`, and `points` (an array of x/y objects). Include
two or more gesture classes and ordinary movements labeled `other`.
Group examples that share a person or collection session under the same
ID so they do not leak across train, calibration, and test splits.

For a reproducible example, download the XML logs from the University of
Washington's [$1 Recognizer](https://depts.washington.edu/acelab/proj/dollar/index.html).
The importer discards timestamps and imports only coordinates, labels, and
participant groups. With `uv` installed:

```sh
python3 examples/playground/training/import_dollar.py /path/to/xml.zip \
  | go run ./examples/playground/cmd/pattern-check -features \
  | uv run --no-project --with scikit-learn==1.8.0 python \
      examples/playground/training/train_gestures.py --out model.json
go run ./examples/playground/cmd/pattern-check -model model.json
```

The native recognizer loads numerical weights only and does not need
Python. On the example's held-out complete strokes, the model recognized
163/180 `check` or `caret` strokes versus 171/180 for geometric templates.
Both falsely accepted 2/1260 `other` strokes. These are dataset results,
not measurements of continuous desktop input. The geometric mode remains
the default.

For a learned representation that also uses local direction and signed
turns, add `--representation turns` to `train_gestures.py` and give its
output to the same `-model` option. This still reads only coordinates at
runtime. It does not encode or alter gestures.

To compare representations, replace the trainer at the end of the feature
pipeline with:

```sh
uv run --no-project --with scikit-learn==1.8.0 python \
  examples/playground/training/benchmark_representations.py
```

In the 10-participant leave-one-group-out comparison, training and
calibration excluded the test participant on every fold. At the same
calibration false-accept budget, coordinates alone recognized 567/600
target strokes, coordinates plus turns recognized 576/600, and geometric
templates recognized 569/600. False accepts among 4200 other strokes were
17, 10, and 110 respectively. The hybrid required geometry and the
turning-feature model to agree. It reduced false accepts to 7, but correct
matches dropped to 541/600, so it remains a benchmark comparison. These
results are from complete strokes, not an unsegmented cursor stream.

## Verification

```sh
go test -race ./examples/playground/...
```

To package and test the release artifact locally, install Node.js 20 or
newer, Python 3, `zip`, and `unzip`, then run:

```sh
npm --prefix examples/playground/e2e ci
npm exec --prefix examples/playground/e2e -- playwright install chromium webkit
bash examples/playground/package.sh
bash examples/playground/verify-browser.sh dist/makc-playground.zip
```

The browser suite serves only the extracted ZIP over loopback. It checks
the dry run, recovery releases, cancellation, and scenario export/import
against the native `inspect` command. The GitHub workflow publishes a
`playground-vX.Y.Z` release only after those checks pass on the tagged
source. It uploads the tested ZIP without rebuilding it.

There is an opt-in Windows VM test for replay with and without a separate
observer. Build the runner's tests with `go test -c -o replay.test.exe
./examples/playground/cmd/makc-run`. Set `MAKC_LIVE_REPLAY_FIXTURE` to an
absolute-move fixture such as `testdata/corner-replay.json` and
`MAKC_LIVE_OBSERVER` to the built `pattern-check.exe`, then run
`.\replay.test.exe '-test.run=TestLiveReplayWithObserver' -test.v`.
Optionally set `MAKC_LIVE_MODEL` to the learned model when testing a
`check` fixture. This test moves the desktop cursor but never clicks or types.

To test focus-loss cancellation in a logged-in macOS desktop session:

```sh
test_dir="$(mktemp -d)"
swiftc -D PLAYGROUND_TEST -parse-as-library \
  examples/playground/native/{Preview,FocusTest}.swift -o "$test_dir/focus-test"
"$test_dir/focus-test"
```

The example scenario's selected fault accepts the first event of a click
(button down) and rejects the second. Its trace shows the separate recovery
release. Fault step numbers in the interface are one-based; Go indices are
zero-based. Simulations honor programmed pauses and can be stopped.

**Record pointer** opens a local canvas for one primary click or drag.
Recording starts on press and stops on release, with a 15-second limit.
Moving outside the canvas or losing focus discards an unfinished take.
The browser samples the gesture at most every 50 ms, keeping up to 30
points including the endpoints. Replay draws those samples on the canvas.
Only **Replace scenario** changes the editor. Coordinates are canvas-local,
not mapped to a desktop. No keyboard events are recorded.

The step timeline shows programmed offsets and pause lengths. Select a step
to focus its editor. Run trace marks interrupted and skipped steps and
reports elapsed time separately from the planned pauses. The browser,
inspector and MCP tools use the [shared JSON v1 contract](../../scenario/).

Scenario export is explicit and includes the scenario text in the local
JSON file. The page doesn't send scenarios to a server. Playground releases
are published separately from the makc Go module.

Icons are from [Lucide](https://lucide.dev/) 0.468.0; see
[`site/icons/LICENSE`](site/icons/LICENSE).
