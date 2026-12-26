import { expect, test } from "@playwright/test";
import { execFileSync, spawnSync } from "node:child_process";
import { readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";

const inspect = process.env.MAKC_PLAYGROUND_INSPECT;
const pageErrors = new WeakMap();

test.beforeEach(async ({ page }) => {
  const errors = [];
  pageErrors.set(page, errors);
  page.on("pageerror", (error) => errors.push(error.message));
  await page.goto("/");
  await expect(page.getByText("WASM ready", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "Run simulation" })).toBeEnabled();
});

test.afterEach(({ page }) => {
  expect(pageErrors.get(page)).toEqual([]);
});

const input = (page) => page.locator("#scenario-file");
const point = (page, x, y) => page.getByRole("img", { name: `Planned pointer path ending at ${x}, ${y}` });

test("build version and project links stay visible on a narrow screen", async ({ page }) => {
  const project = "https://github.com/aiwaki/makc";
  const version = page.locator("#build-version");
  const tag = process.env.GITHUB_REF_TYPE === "tag" ? process.env.GITHUB_REF_NAME : undefined;
  const expected = tag?.replace(/^playground-/, "") ?? process.env.MAKC_PLAYGROUND_VERSION;
  if (expected) await expect(version).toHaveText(expected === "dev" ? "Dev" : expected);
  const label = await version.innerText();
  expect(label).toMatch(/^(Dev|v\d+\.\d+\.\d+)$/);
  const versionRef = label === "Dev" ? "codex/makc-playground" : `playground-${label}`;
  await expect(version).toHaveAttribute("href", label === "Dev" ? `${project}/releases` : `${project}/releases/tag/${versionRef}`);
  const source = page.getByRole("link", { name: "GitHub", exact: true });
  const runner = page.getByRole("link", { name: "native makc-run only" });
  await expect(source).toHaveAttribute("href", project);
  await expect(runner).toHaveAttribute("href", `${project}/blob/${versionRef}/examples/playground/README.md#run-on-your-own-desktop`);

  await page.setViewportSize({ width: 320, height: 780 });
  await expect(version).toBeInViewport();
  await expect(source).toBeInViewport();
  await expect(runner).toBeInViewport();
  await expect(page.getByText("Simulation only", { exact: true })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
});

async function assertPlan(page, x = 480) {
  const metrics = page.locator("#metrics .metric");
  await expect(metrics).toHaveText([/^6\s*Steps$/, /^7\s*Input events$/, /^180 ms\s*Programmed pauses$/]);
  await expect(page.locator("#requirements li")).toHaveText(["Absolute move", "Mouse buttons", "Relative move", "Keyboard keys"]);
  await expect(point(page, x, 253)).toBeVisible();
}

async function assertRecovery(page, outcome) {
  const trace = page.getByRole("tabpanel", { name: "Run trace" });
  await expect(trace.getByText(outcome, { exact: true })).toBeVisible();
  await expect(trace.locator('[data-recovery="false"]').last()).toContainText("1/2 accepted");
  const released = trace.locator('[data-recovery="true"]');
  await expect(released).toHaveCount(1);
  await expect(released).toContainText("left button up");
  await expect(released).toContainText("1/1 accepted");
  await expect(trace.getByText("No held controls")).toBeVisible();
}

test("dry run and recovery after a partial send", async ({ page }) => {
  await assertPlan(page);
  const timeline = page.getByRole("region", { name: "Step timeline" });
  await expect(timeline.getByRole("button")).toHaveCount(6);
  await timeline.getByRole("button", { name: "Step 03: Pause at 0 ms, planned" }).click();
  await expect(page.getByRole("spinbutton", { name: "Milliseconds" })).toBeFocused();
  await page.getByRole("button", { name: "Run simulation" }).click();
  await assertRecovery(page, "Simulated send failed");
  await expect(timeline.getByRole("button", { name: "Step 04: Mouse button at 180 ms, interrupted" })).toBeVisible();
  await expect(timeline.locator('[data-state="skipped"]')).toHaveCount(2);
  await expect(page.locator(".trace-banner")).toContainText("Step 04 · Event 02");
});

test("simulated cancellation after a press releases the button", async ({ page }) => {
  await page.getByRole("button", { name: "Cancel", exact: true }).click();
  await page.getByRole("button", { name: "Run simulation" }).click();
  await assertRecovery(page, "Simulation canceled");
});

test("stop cancels a running simulation", async ({ page }) => {
  await page.getByRole("button", { name: "None", exact: true }).click();
  await page.getByRole("spinbutton", { name: "Milliseconds" }).fill("5000");
  await page.getByRole("button", { name: "Run simulation" }).click();
  await page.getByRole("button", { name: "Stop simulation" }).click();
  const trace = page.getByRole("tabpanel", { name: "Run trace" });
  await expect(trace.getByText("Simulation canceled", { exact: true })).toBeVisible();
  await expect(trace.getByText("No held controls")).toBeVisible();
  await expect(trace.getByText("left button down")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Run simulation" })).toBeEnabled();
});

async function exportScenario(page, file) {
  const download = page.waitForEvent("download");
  await page.getByRole("button", { name: "Export scenario JSON" }).click();
  await (await download).saveAs(file);
  return JSON.parse(await readFile(file, "utf8"));
}

test("pointer take stays local until reviewed, then replays as balanced JSON", async ({ page }, testInfo) => {
  const record = page.getByRole("button", { name: "Record pointer", exact: true });
  const dialog = page.getByRole("dialog", { name: "Record pointer" });
  const pad = dialog.locator("canvas");
  const use = dialog.getByRole("button", { name: "Replace scenario" });
  await record.click();
  await pad.click({ position: { x: 25, y: 30 } });
  await expect(use).toBeEnabled();
  await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
  await assertPlan(page);

  await record.click();
  const rect = await pad.boundingBox();
  async function begin() {
    await page.mouse.move(rect.x + 20, rect.y + 35);
    await page.mouse.down();
    await expect(dialog.getByRole("status")).toContainText("Recording");
  }
  await begin();
  await page.mouse.move(rect.x - 1, rect.y + 45);
  await page.mouse.up();
  await expect(use).toBeDisabled();
  await begin();
  await page.evaluate(() => window.dispatchEvent(new Event("blur")));
  await page.mouse.up();
  await expect(use).toBeDisabled();
  await begin();
  await page.mouse.move(rect.x + 150, rect.y + 70, { steps: 5 });
  await page.mouse.up();
  await expect(use).toBeEnabled();
  const replay = dialog.getByRole("button", { name: "Replay on canvas" });
  await pad.evaluate((canvas) => canvas.getContext("2d").clearRect(0, 0, canvas.width, canvas.height));
  await replay.click();
  await expect(replay).toBeEnabled();
  const pixels = await pad.evaluate((canvas) => {
    const ctx = canvas.getContext("2d");
    const scale = canvas.width / canvas.getBoundingClientRect().width;
    const pixel = (x, y) => Array.from(ctx.getImageData(x * scale, y * scale, 1, 1).data);
    return [pixel(150, 70), pixel(4, 7)];
  });
  expect(pixels[0]).toEqual([20, 116, 97, 255]);
  expect(pixels[1][3]).toBe(0);
  await use.click();
  await expect(dialog).not.toBeVisible();
  const file = testInfo.outputPath("take.json");
  const doc = await exportScenario(page, file);
  expect(doc.fault.mode).toBe("none");
  expect(doc.steps.filter((step) => step.kind === "mouse").map((step) => step.action)).toEqual(["down", "up"]);
  expect(doc.steps.every((step) => ["move", "mouse", "pause"].includes(step.kind))).toBe(true);
  expect(execFileSync(inspect, [file], { encoding: "utf8" })).not.toContain("Warning");
  await page.getByRole("button", { name: "Run simulation" }).click();
  await expect(page.getByText("Simulation completed")).toBeVisible();
  await expect(page.getByText("No held controls")).toBeVisible();
});

test("a worker failure discards a pending take without replacing the scenario", async ({ page }) => {
  await page.addInitScript(() => {
    const post = Worker.prototype.postMessage;
    Worker.prototype.postMessage = function (message, ...args) {
      if (message.type !== "record") return post.call(this, message, ...args);
      queueMicrotask(() => this.dispatchEvent(new MessageEvent("message", {
        data: { type: "engine-error", message: "Failed while checking take." },
      })));
    };
  });
  await page.reload();
  const record = page.getByRole("button", { name: "Record pointer", exact: true });
  await expect(page.getByText("WASM ready", { exact: true })).toBeVisible();
  const values = () => page.locator("#steps input, #steps select").evaluateAll((fields) => fields.map((f) => f.value));
  const before = await values();
  expect(before.length).toBeGreaterThan(0);
  await record.click();
  const dialog = page.getByRole("dialog", { name: "Record pointer" });
  await dialog.locator("canvas").click({ position: { x: 25, y: 30 } });
  await expect(dialog).not.toBeVisible();
  await expect(record).toBeDisabled();
  await expect(page.getByText("Engine unavailable", { exact: true })).toBeVisible();
  expect(await values()).toEqual(before);
});

test("pause-only exports drop stale fault targets", async ({ page }, testInfo) => {
  for (const index of [6, 5, 4, 2, 1]) {
    await page.getByRole("button", { name: `Remove step ${index}`, exact: true }).click();
  }
  await expect(page.locator("#timeline-track button")).toHaveCount(1);
  const file = testInfo.outputPath("pause-only.json");
  const exported = await exportScenario(page, file);
  expect(exported.fault).toEqual({ mode: "none" });
  expect(exported.steps).toEqual([{ kind: "pause", delayMs: 180 }]);
  expect(execFileSync(inspect, [file], { encoding: "utf8" })).toContain("0 input events");
  await input(page).setInputFiles(file);
  await page.getByRole("button", { name: "Run simulation" }).click();
  await expect(page.getByText("Simulation completed")).toBeVisible();
});

test("download, import and inspect the same scenario", async ({ page }, testInfo) => {
  await page.locator("#steps li").nth(4).getByRole("spinbutton", { name: "X" }).fill("200");
  await assertPlan(page, 520);
  const file = testInfo.outputPath("makc-scenario.json");
  const exported = await exportScenario(page, file);
  expect(exported.version).toBe(1);
  expect(exported.steps[4]).toEqual({ kind: "move", x: 200, y: 105, relative: true });

  const plan = execFileSync(inspect, [file], { encoding: "utf8" });
  expect(plan).toContain("Dry run: 6 steps, 7 input events, 180ms programmed pauses");
  expect(plan).toContain("Requirements: absolute-move, mouse-buttons, relative-move, keys");
  expect(plan).toContain("Pointer preview: (0, 0) -> (520, 253)");

  await page.getByRole("button", { name: "Reset to example" }).click();
  await assertPlan(page);
  await input(page).setInputFiles(file);
  await expect(page.getByText("Scenario imported", { exact: true })).toBeVisible();
  await assertPlan(page, 520);
  expect(await exportScenario(page, testInfo.outputPath("roundtrip.json"))).toEqual(exported);
});

test("the MCP compatibility fixture has the same plan in WASM and inspect", async ({ page }) => {
  const file = fileURLToPath(new URL("../testdata/corner-replay.json", import.meta.url));
  await input(page).setInputFiles(file);
  await expect(page.getByText("Scenario imported", { exact: true })).toBeVisible();
  await expect(page.locator("#metrics .metric")).toHaveText([
    /^6\s*Steps$/, /^3\s*Input events$/, /^1\.36 s\s*Programmed pauses$/,
  ]);
  await expect(page.locator("#requirements li")).toHaveText(["Absolute move"]);
  const plan = execFileSync(inspect, [file], { encoding: "utf8" });
  expect(plan).toContain("Dry run: 6 steps, 3 input events, 1.36s programmed pauses");
  expect(plan).toContain("Requirements: absolute-move");
});

test("broken or incompatible files do not change the editor", async ({ page }) => {
  for (const [source, message] of [
    ['{"version":1,"steps":', "invalid scenario"],
    ['{"version":2,"steps":[]}', "expected a version 1 scenario"],
    ['{"version":1,"steps":[],"steps":[]}', 'duplicate field "steps"'],
    ['{"version":1,"steps":[{"kind":"move","x":40,"y":50,"z":0}]}', 'unknown field "z"'],
  ]) {
    const native = spawnSync(inspect, ["-"], { encoding: "utf8", input: source });
    expect(native.status).toBe(1);
    expect(native.stderr).toContain(message);
    await input(page).setInputFiles({ name: "broken.json", mimeType: "application/json", buffer: Buffer.from(source) });
    await expect(page.locator("#file-status")).toContainText(`Import failed:`);
    await expect(page.locator("#file-status")).toContainText(message);
    await assertPlan(page);
    await expect(page.getByRole("button", { name: "Run simulation" })).toBeEnabled();
  }
});
