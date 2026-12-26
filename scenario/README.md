# Scenario JSON v1

The [schema](v1.schema.json) describes the editor format. The [Playground example](testdata/playground.json) works in Go, the CLI and the Playground. The schema covers shape; the Go decoder and compiler enforce the full contract.

| Profile | File | Steps | Pause | Total pauses |
| --- | ---: | ---: | ---: | ---: |
| Analysis | 1 MiB | 1,024 | 0-5,000 ms | No additional cap |
| Replay and simulation | 64 KiB | 64 | 0-5,000 ms | 15 s |

Use UTF-8, exactly one object, a numeric `version: 1` and an array of `steps`. Names are case-sensitive. Duplicate names, fields from another step type, nulls, invalid Unicode and non-integer numeric syntax are rejected. The byte limit includes whitespace. Do not put credentials in a scenario: the document itself contains the text.

| Kind | Fields |
| --- | --- |
| move | `x` and `y` in [-10000, 10000]; optional `relative`, default false |
| mouse | `button` accepted by ParseMouseButton; `action`: click, down, up |
| key | `key` accepted by ParseKey; `action`: tap, down, up |
| pause | `delayMs` |
| scroll | `axis`: horizontal or vertical; nonzero `delta` in [-12000, 12000] |
| text | `text`: 1-256 Unicode code points |

An optional `fault` describes a simulation only. Use `{"mode":"partial","step":3,"accepted":1}` to stop after the first event of the fourth step. Modes are `none`, `partial` and `cancel`. The zero-based step must send input. The accepted prefix defaults to zero. A partial write must omit at least one event; cancellation can follow a complete batch. The simulator checks these bounds before starting. Faults never change the compiled input.

```go
doc, err := scenario.ReadDocument(reader)
if err != nil {
    return err
}
trace, err := scenario.SimulateVirtual(ctx, doc.Steps, doc.SimulationFault())
if err != nil {
    return err
}
fmt.Println(trace.Outcome, trace.Report.ConfirmedEvents, trace.Report.RecoveryReleases)
```

For offline analysis, use `ReadAnalysisScenario`, then `InspectAnalysis` or `PreflightAnalysis`. For the smaller profile, use `ReadDocument` followed by `Inspect`, `Compile`, `Simulate` or `SimulateVirtual`. The readers apply file and structure limits; call the corresponding compiler or inspector to check values and pause totals. In-memory step slices have no serialized byte size. Use the readers at every file or transport boundary.

`Simulate` observes programmed pauses; `SimulateVirtual` advances the test clock immediately. Both are headless. A simulated fault returns a trace, not a Go error. A trace describes acknowledgments on a test backend, never system event delivery. Pointer previews assume a starting position of (0, 0). JSON indices are zero-based, CLI text uses one-based positions.

## Pointer takes

```go
doc, err := scenario.RecordPointer([]scenario.PointerSample{
    {AtMS: 0, X: 30, Y: 40, Button: "left", Action: "down"},
    {AtMS: 90, X: 80, Y: 65},
    {AtMS: 180, X: 115, Y: 90, Button: "left", Action: "up"},
})
if err != nil {
    return err
}
trace, err := scenario.SimulateVirtual(ctx, doc.Steps, scenario.Fault{})
```

Supply at most 64 ordered observations over at most 15 seconds. The
expanded sequence, including pauses and button edges, must fit in 64
steps. Missing releases, invalid positions or excess events reject the
whole take. The function doesn't open a listener, record keyboard input,
save files or send events. Coordinates are absolute within the source
surface. Browser playback draws on that surface only.
