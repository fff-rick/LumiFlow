import { defineConfig } from "@playwright/test"
import { fileURLToPath } from "node:url"
import { config } from "./acceptance/support.mjs"

const settings = config()
const stopOnly = process.env.G01_STOP_ONLY === "1"
const reports = fileURLToPath(
  new URL(
    `../../acceptance/g01-g14/reports/${stopOnly ? "browser-stop" : "browser-main"}/`,
    import.meta.url
  )
)

export default defineConfig({
  testDir: "./acceptance",
  testMatch: "**/*.spec.ts",
  grep: stopOnly ? /A08/ : undefined,
  grepInvert: stopOnly ? undefined : /A08/,
  workers: 1,
  retries: 0,
  timeout: 90000,
  expect: { timeout: 20000 },
  outputDir: `${reports}/browser-artifacts`,
  reporter: [
    ["list"],
    ["json", { outputFile: `${reports}/browser-results.json` }],
    ["html", { outputFolder: `${reports}/browser-html`, open: "never" }],
  ],
  use: {
    baseURL: settings.baseURL,
    browserName: "chromium",
    serviceWorkers: "block",
    // Real login requests carry test passwords and cookies; do not record network traces.
    trace: "off",
    screenshot: "only-on-failure",
  },
  // Deliberately no webServer: the owner starts the real production stack.
})
