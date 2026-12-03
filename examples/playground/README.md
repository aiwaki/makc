# makc Playground

A standalone WebAssembly demo for building input sequences, reviewing their
dry-run plan, and simulating partial sends or cancellation. The browser runs
the existing Go planner and `NewTestClient` in a worker. It never opens a
system input backend, requests permissions, or sends real input.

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

## Verification

```sh
go test -race ./examples/playground/...
```

The example scenario's selected fault accepts the first event of a click
(button down) and rejects the second. Its trace shows the separate recovery
release. Fault step numbers in the interface are one-based; Go indices are
zero-based. Simulations honor programmed pauses and can be stopped.

Scenario export is explicit and includes the scenario text in the local
JSON file. The page doesn't send scenarios to a server. The demo lives on a
separate branch and is not a requirement for publishing makc v0.4.0.

Icons are from [Lucide](https://lucide.dev/) 0.468.0; see
[`site/icons/LICENSE`](site/icons/LICENSE).
