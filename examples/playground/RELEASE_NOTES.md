# makc Playground release notes

## v1.1.0: Record a pointer gesture and inspect the step timeline

Open the [Playground](https://aiwaki.github.io/makc/) and choose **Record
pointer**. Click or drag inside the canvas, then select **Replay on canvas**
to review the path. **Replace scenario** puts the gesture in the editor.
**Cancel** keeps your original scenario.

The recorder captures one gesture on the canvas, not keystrokes or activity
elsewhere on the desktop. Leaving the canvas or switching windows during a
drag discards it. Coordinates are local to the canvas. Playback draws the
path without moving the system cursor.

### Find the point of failure

Run the built-in example with **Partial send** selected. The timeline marks
step 4 as interrupted and the next two steps as skipped. The trace shows
that the press succeeded, the release failed, and recovery released the
button. Select a timeline step to jump to its editor.

### Reuse JSON v1

The browser and the offline inspector now share the same scenario decoder.
Existing JSON v1 files still work. Exporting a pause-only scenario no
longer retains a fault target for a deleted step. For larger files, the
[offline inspector](https://github.com/aiwaki/makc/blob/playground-v1.1.0/examples/playground/README.md#inspect-an-exported-scenario)
can analyze up to 1,024 steps and 1 MiB without waiting for pauses.
The browser limits remain 64 steps, 64 KiB and 15 seconds of pauses.

### Run the ZIP without Go

Download both files from this release, then run:

```sh
shasum -a 256 -c makc-playground.zip.sha256
unzip makc-playground.zip -d playground
python3 -m http.server 4173 --bind 127.0.0.1 --directory playground
```

Open [the local Playground](http://127.0.0.1:4173/). The hosted site uses
the same archive tested in Chromium and WebKit. This release does not
change the Go module or the native tools.

## v1.0.1: Build information and native runner link

The header now shows the version of the WASM build it loaded and links
to that release and the GitHub project. The workbench links to the
separate native `makc-run` tool for real system input. Browser runs only
simulate the scenario: the pointer preview does not move the OS cursor.

Open the [online Playground](https://aiwaki.github.io/makc/), or download
the ZIP and its checksum to run it locally without Go:

```sh
shasum -a 256 -c makc-playground.zip.sha256
unzip makc-playground.zip -d playground
python3 -m http.server 4173 --bind 127.0.0.1 --directory playground
```

In the local browser, open [makc Playground](http://127.0.0.1:4173/).
The Go library release is unchanged.

## v1.0.0: Stable WebAssembly workbench

The browser workbench and the headless `inspect` command are the stable
Playground surface. The browser does not open a desktop input backend or need
permission to move the system cursor. Native replay and gesture recognition
are separate tools, not part of this stability promise.

### Run the ZIP without Go

Download `makc-playground.zip` and `makc-playground.zip.sha256` into the
same directory. Check the archive and serve the extracted files:

```sh
shasum -a 256 -c makc-playground.zip.sha256
unzip makc-playground.zip -d playground
python3 -m http.server 4173 --bind 127.0.0.1 --directory playground
```

Open [makc Playground](http://127.0.0.1:4173/). No Go installation is needed
for the ZIP. To inspect an exported file in a terminal, use the matching
`playground-v1.0.0` source tag and run:

```sh
go run ./examples/playground/cmd/inspect /path/to/makc-scenario.json
```

### What's checked before publishing

The browser and `inspect` share the version 1 document decoder. A malformed
file, an unknown version, or an unknown field is reported instead of
silently converting the file to a different scenario. The simulation fault
settings round-trip in the browser and do not affect the native dry run.

The release workflow builds the ZIP from the Playground tag and tests the
extracted archive in Chromium and WebKit. It checks dry-run output, recovery
after a partial send, cancellation, and a JSON download/import round trip
using the same file with `inspect`. The checked ZIP and its checksum are
published together. The Go library release is unchanged.

## v0.1.1: Tune fixed route assertions

`makc-play -observe -expect route` now accepts `-route-radius`,
`-route-early`, and `-route-late`. They change what the observer accepts,
not the cursor movement or pauses sent by the replay. Defaults remain
3 pixels, 50 ms early, and 250 ms late. The browser demo is unchanged.

On Windows 11 ARM64, the exact route matched in all three control runs.
A final waypoint 5 pixels away matched only with the radius widened to
6 pixels. Shifting the whole route by 30 pixels along each axis was
rejected even with the wider radius. An early and a late final waypoint
each went from 0/3 to 3/3 when its corresponding time allowance widened.

We also repeated the same route with different programmed pauses at the
corner, using five trials per setting:

| Pause | Default time window | Wider time window |
|---|---:|---:|
| 0 ms | 1/5 | 1/5 |
| 8 ms | 5/5 | 5/5 |
| 16 ms | 5/5 | 5/5 |
| 32 ms | 5/5 | 5/5 |
| 80 ms | 5/5 | 5/5 |

The wider window allowed 150 ms early and 500 ms late. It did not improve
the unpaused route in this run: a time tolerance cannot recover a cursor
position that was never sampled. These counts describe one VM, not a
universal minimum pause. The benchmark records counts and notification
latencies, not cursor history.

## v0.1.0: Scenario workbench preview

The browser demo lets you build a scenario, inspect its dry run, and simulate
partial sends or cancellation without real input. Export a scenario as JSON
to use it with the optional native tools. The browser does not open a
desktop backend or transmit the scenario.

### What changed

- On Windows, `makc-play -observe -expect route` checks that the cursor reached
  the scenario's screen waypoints in order and close to their scheduled
  times. Plain `-observe` still recognizes the shape without requiring the same
  screen position or scale.
- Desktop replay still requires interactive confirmation. The observer
  starts from a fresh position after the countdown. It only reads the
  cursor; it neither changes the replay nor proves what produced the motion.
- The opt-in Windows benchmark reports misses, false matches, and
  notification latency. It does not keep a record of live cursor coordinates.

### What we measured

On Windows 11 ARM64, a confirmed replay with programmed pauses passed the
route check. An unpaused replay reached its endpoint but returned exit code
3 because the observer did not see the complete route. Use explicit pauses
when a test needs the observer to see intermediate positions.

In the opt-in shape benchmark, the target matched in all five paced trials
and in none of the five fast trials. The similar and incomplete controls
produced no matches across ten trials. This is a regression fixture, not an
estimate of false positives during ordinary desktop use.

On held-out participants from the $1 gesture dataset, the turning-feature
model recognized 576 of 600 target strokes and falsely accepted 10 of 4,200
other strokes. Requiring agreement with geometry lowered false accepts
to 7 but reduced correct matches to 541. The hybrid is included in the
training benchmark, not as a runtime mode.
