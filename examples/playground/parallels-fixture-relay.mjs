import { spawn } from "node:child_process";
import { win32 } from "node:path";
import { createInterface } from "node:readline";
import { pathToFileURL } from "node:url";

const keepaliveFrame = "# makc fixture keepalive\n";
const closeFrame = "# makc fixture close\n";

export function startFixtureRelay(vm, fixture, token, owned) {
  if (!vm || !fixture || !/^[a-z]:\\/i.test(fixture) || win32.basename(fixture).toLowerCase() !== "makc-observe-test.exe" ||
      !/^[a-z0-9-]{1,32}$/.test(token || "")) {
    throw new Error("Specify a VM, absolute Windows path to makc-observe-test.exe, and a fixture token.");
  }
  const mode = owned ? "--serve-owned-stock-fixture" : "--serve-stock-fixture";
  const child = spawn(process.env.PRLCTL || "/usr/local/bin/prlctl", [
    "exec", vm, "--current-user", fixture, mode, token, "--leased",
  ]);
  child.stdin.on("error", () => {});
  const sendKeepalive = () => {
    if (child.stdin.writable && !child.stdin.writableNeedDrain) child.stdin.write(keepaliveFrame);
  };
  const heartbeat = setInterval(sendKeepalive, 2_000);
  const stopKeepalive = () => clearInterval(heartbeat);
  child.once("close", stopKeepalive);
  sendKeepalive();
  return {
    child,
    stopKeepalive,
    closeInput() {
      stopKeepalive();
      if (child.stdin.writable) child.stdin.end(closeFrame);
    },
  };
}

async function relayCLI() {
  const [vm, fixture, token, ...flags] = process.argv.slice(2);
  const owned = flags.length === 1 && flags[0] === "--owned";
  if (flags.length && !owned) throw new Error("Use at most one --owned argument.");
  const relay = startFixtureRelay(vm, fixture, token, owned);
  const { child } = relay;
  const input = createInterface({ input: process.stdin, crlfDelay: Infinity });
  child.stdout.pipe(process.stdout, { end: false });
  child.stderr.pipe(process.stderr, { end: false });
  let failed = false;
  child.on("error", error => {
    failed = true;
    console.error(error.message);
  });
  const closed = new Promise(resolve => child.once("close", code => {
    input.close();
    process.stdin.pause();
    resolve(code);
  }));
  const stop = () => {
    input.close();
    process.stdin.pause();
    relay.closeInput();
  };
  process.once("SIGINT", stop);
  process.once("SIGTERM", stop);
  try {
    for await (const line of input) {
      if (Buffer.byteLength(line) >= 64 * 1024 || line === keepaliveFrame.trimEnd() || line === closeFrame.trimEnd()) {
        failed = true;
        console.error("Invalid client frame for the test relay.");
        break;
      }
      if (!child.stdin.writable) break;
      await new Promise(resolve => child.stdin.write(line + "\n", resolve));
    }
  } finally {
    stop();
    const code = await closed;
    process.exitCode = failed ? 1 : code ?? 1;
    process.removeListener("SIGINT", stop);
    process.removeListener("SIGTERM", stop);
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  try {
    await relayCLI();
  } catch (error) {
    console.error(error.message);
    console.error("Usage: node parallels-fixture-relay.mjs <VM name> <absolute fixture path> <token> [--owned]");
    process.exitCode = 2;
  }
}
