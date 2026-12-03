import { expect, test } from "@playwright/test";
import { execFileSync, spawnSync } from "node:child_process";
import { readFile } from "node:fs/promises";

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
  await page.getByRole("button", { name: "Run simulation" }).click();
  await assertRecovery(page, "Simulated send failed");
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

test("broken or incompatible files do not change the editor", async ({ page }) => {
  for (const [source, message] of [
    ['{"version":1,"steps":', "invalid scenario"],
    ['{"version":2,"steps":[]}', "expected a version 1 scenario"],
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
