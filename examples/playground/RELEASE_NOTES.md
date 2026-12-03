# makc Playground release notes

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
