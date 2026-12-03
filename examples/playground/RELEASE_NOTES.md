# makc Playground: scenario workbench preview

The browser demo lets you build a scenario, inspect its dry run, and simulate
partial sends or cancellation without real input. Export a scenario as JSON
to use it with the optional native tools. The browser does not open a
desktop backend or transmit the scenario.

## What changed

- On Windows, `makc-play -observe -expect route` checks that the cursor reached
  the scenario's screen waypoints in order and close to their scheduled
  times. Plain `-observe` still recognizes the shape without requiring the same
  screen position or scale.
- Desktop replay still requires interactive confirmation. The observer
  starts from a fresh position after the countdown. It only reads the
  cursor; it neither changes the replay nor proves what produced the motion.
- The opt-in Windows benchmark reports misses, false matches, and
  notification latency. It does not keep a record of live cursor coordinates.

## What we measured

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
