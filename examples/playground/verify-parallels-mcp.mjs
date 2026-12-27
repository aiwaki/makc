import { randomBytes } from "node:crypto";
import { win32 } from "node:path";
import { createInterface } from "node:readline";
import { setTimeout as delay } from "node:timers/promises";
import { startFixtureRelay } from "./parallels-fixture-relay.mjs";

const [vm, fixture, ...extra] = process.argv.slice(2);
const disconnect = extra.length === 1 && extra[0] === "--disconnect";
const owned = disconnect || extra.length === 1 && extra[0] === "--owned";
if (!vm || !fixture || (extra.length && !owned) || !/^[a-z]:\\/i.test(fixture) ||
    win32.basename(fixture).toLowerCase() !== "makc-observe-test.exe") {
  console.error("Usage: node verify-parallels-mcp.mjs <VM name> <absolute Windows path to makc-observe-test.exe> [--owned|--disconnect]");
  process.exit(2);
}

const token = randomBytes(8).toString("hex");
const ownerTitle = "Makc Owned Relay " + token;
const title = "Makc Save Test " + (owned ? ownerTitle : token);
const expected = "makc-probe-relay.txt";
const relay = startFixtureRelay(vm, fixture, token, owned);
const { child } = relay;
const pending = new Map();
let sequence = 0;
let diagnostic = "";
let stdoutError;
let processError;
let phase = "launch";

child.stderr.on("data", chunk => {
  diagnostic = (diagnostic + chunk).slice(-4096);
});
child.on("error", error => { processError = error; });
const closed = new Promise(resolve => child.once("close", code => {
  for (const { reject } of pending.values()) {
    reject(processError || new Error("The guest MCP stream closed before responding."));
  }
  pending.clear();
  resolve(code);
}));
createInterface({ input: child.stdout }).on("line", line => {
  let message;
  try {
    message = JSON.parse(line);
  } catch {
    stdoutError = new Error("The guest sent non-JSON output on stdout.");
    for (const { reject } of pending.values()) reject(stdoutError);
    pending.clear();
    return;
  }
  const request = pending.get(message.id);
  if (!request) return;
  pending.delete(message.id);
  if (message.error) request.reject(new Error(message.error.message));
  else request.resolve(message.result);
});

function send(fields) {
  child.stdin.write(JSON.stringify({ jsonrpc: "2.0", ...fields }) + "\n");
}

function call(method, params) {
  if (stdoutError) throw stdoutError;
  phase = method === "tools/call" ? params.name : method;
  const id = ++sequence;
  return new Promise((resolve, reject) => {
    pending.set(id, { resolve, reject });
    send({ id, method, params });
  });
}

function require(condition, message) {
  if (!condition) throw new Error(message);
}

function tool(name, args) {
  return call("tools/call", { name, arguments: args });
}

async function observe(expectedTitle, expectModal = false, previousTitle = null) {
  const deadline = Date.now() + 10_000;
  for (;;) {
    const result = await tool("makc_observe", {});
    const message = result.content?.[0]?.text;
    const snapshot = result.structuredContent;
    // The modal may change between the helper's pre- and post-capture checks.
    // Poll only the read following a transition, never replay the press.
    const transitioning = result.isError
      ? message === "The owned modal dialog changed or is no longer active. Observe the window again."
      : snapshot?.title === previousTitle;
    if (previousTitle && transitioning && Date.now() < deadline) {
      await delay(120);
      continue;
    }
    require(!result.isError, message || "Observation failed.");
    require(snapshot?.title === expectedTitle && Boolean(snapshot.owned_modal) === expectModal,
      "The observation did not match the expected disposable window.");
    const jpeg = Buffer.from(result.content.find(item => item.type === "image" && item.mimeType === "image/jpeg")?.data || "", "base64");
    require(jpeg[0] === 255 && jpeg[1] === 216 && jpeg.at(-2) === 255 && jpeg.at(-1) === 217, "No complete JPEG was returned.");
    return snapshot;
  }
}

async function press(snapshot, label) {
  const buttons = snapshot.tree.nodes.filter(node => node.action === "press" && node.ref && node.label === label);
  require(buttons.length === 1, "The expected test button was not identified exactly once: " + label);
  const ref = { snapshot_id: snapshot.snapshot_id, ref: buttons[0].ref };
  const result = await tool("makc_press", ref);
  require(!result.isError, label + ": " + (result.content?.[0]?.text || "Press failed."));
  const { outcome, next_tool } = result.structuredContent || {};
  require(next_tool === "makc_observe", label + ": missing next observation.");
  if (outcome === "unknown") {
    console.error(label + ": unconfirmed press; verifying the transition without retrying.");
  } else {
    require(outcome === "accepted", label + ": unexpected press outcome.");
  }
  return ref;
}

async function exerciseFixture() {
  let owner;
  if (owned) {
    owner = await observe(ownerTitle);
    await press(owner, "Open fixture dialog");
  }
  let snapshot = await observe(title, owned, owned ? ownerTitle : null);
  if (snapshot.action_status === "tree_changed") snapshot = await observe(title, owned);
  if (owned)
    require(snapshot.pid === owner.pid && snapshot.processStartUS === owner.processStartUS && snapshot.windowID !== owner.windowID,
      "The dialog did not have a distinct window identity in the selected process.");
  require(snapshot.focused && snapshot.action_status === "ready", "The test window is not ready: " + snapshot.action_status);
  const fields = snapshot.tree.nodes.filter(node =>
    node.action === "set_text" && node.ref &&
    ((node.label || "").replaceAll("&", "").trim().replace(/:$/, "").toLowerCase() === "file name" ||
      node.inferred_label && node.label === "Focused text field"));
  require(fields.length === 1, "The file name field was not identified exactly once.");
  const input = { snapshot_id: snapshot.snapshot_id, ref: fields[0].ref, text: expected };
  const write = await tool("makc_set_text", input);
  require(!write.isError && write.structuredContent?.outcome === "verified", "The guest did not verify the write.");
  const after = await observe(title, owned);
  require(after.windowID === snapshot.windowID && after.processStartUS === snapshot.processStartUS, "The window changed.");
  if (owned) {
    const cancel = await press(after, "Cancel");
    const back = await observe(ownerTitle, false, title);
    require(back.windowID === owner.windowID && back.processStartUS === owner.processStartUS &&
      back.tree.nodes.some(node => node.label === "Save canceled"), "The owner did not report cancellation.");
    const stale = await tool("makc_press", cancel);
    require(stale.isError && stale.content?.[0]?.text?.includes("snapshot is not current"),
      "The old dialog ref remained usable.");
  }
  phase = "guest cleanup";
  relay.closeInput();
  const code = await closed;
  const receipt = owned ? "canceled=yes" : "filename=verified";
  require(!stdoutError && code === 0 && diagnostic.includes("makc relay: " + receipt + "; saved_files=0") &&
    diagnostic.includes("makc relay: fixture cleaned"),
    "The guest did not confirm the expected outcome and empty folder.");
  const flow = owned ? "owner -> Save dialog -> owner" : "selected Save dialog";
  console.log("PASS: live Parallels MCP stdio, " + flow + ", scoped JPEG, verified file name, no file saved.");
}

async function exerciseDisconnect() {
  await observe(ownerTitle);
  phase = "guest keepalive expiry";
  // Keep the transport open to reproduce the lost EOF from Parallels.
  relay.stopKeepalive();
  const code = await closed;
  require(!stdoutError && code === 2 && diagnostic.includes("makc relay: keepalive expired") &&
    diagnostic.includes("makc relay: fixture cleaned"), "The fixture did not clean up without EOF.");
  console.log("PASS: live Parallels MCP fixture cleaned up after keepalive loss, without EOF.");
}

let expired = false;
const timeout = setTimeout(() => {
  expired = true;
  child.kill();
}, 120000);
try {
  const hello = await call("initialize", {
    protocolVersion: "2025-11-25",
    capabilities: {},
    clientInfo: { name: "makc-parallels-test", version: "1" },
  });
  require(hello.serverInfo?.name === "makc-desktop-mcp", "Unexpected server.");
  send({ method: "notifications/initialized" });
  const catalog = await call("tools/list", {});
  const expectedTools = owned ? "makc_observe,makc_press,makc_set_text" : "makc_observe,makc_set_text";
  require(catalog.tools.map(tool => tool.name).join(",") === expectedTools, "Unexpected tool list.");
  if (disconnect) await exerciseDisconnect();
  else await exerciseFixture();
} catch (error) {
  console.error(expired ? "The Parallels MCP probe timed out during " + phase + "." : error.message);
  if (diagnostic.trim()) console.error(diagnostic.trim());
  relay.closeInput();
  child.kill();
  await closed;
  process.exitCode = 1;
} finally {
  clearTimeout(timeout);
}
