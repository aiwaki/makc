import { defineConfig } from "@playwright/test";

const port = Number(process.env.MAKC_PLAYGROUND_PORT || 4181);
if (!Number.isInteger(port) || port < 1024 || port > 65535) throw new Error("Invalid MAKC_PLAYGROUND_PORT.");
if (!process.env.MAKC_PLAYGROUND_SITE || !process.env.MAKC_PLAYGROUND_INSPECT) {
  throw new Error("Run the suite via examples/playground/verify-browser.sh.");
}
const url = `http://127.0.0.1:${port}`;

export default defineConfig({
  testDir: ".",
  testMatch: "*.spec.mjs",
  outputDir: "../../../dist/playground-test-results",
  workers: 1,
  use: { baseURL: url, trace: "retain-on-failure" },
  projects: [
    { name: "chromium", use: { browserName: "chromium" } },
    { name: "webkit", use: { browserName: "webkit" } },
  ],
  webServer: {
    command: `python3 -m http.server ${port} --bind 127.0.0.1`,
    cwd: process.env.MAKC_PLAYGROUND_SITE,
    url,
    reuseExistingServer: false,
  },
});
