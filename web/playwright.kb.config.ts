import { createHash } from "node:crypto";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { defineConfig } from "@playwright/test";

// The standalone KB specs run against their own disposable vault initialized
// with `--addons kb`, so they never conflict with the main suite or ao-kb.
const dirname = path.dirname(fileURLToPath(import.meta.url));

const repoRoot = path.resolve(dirname, "..");

const checkoutPort = () =>
  30000 + (createHash("sha256").update(repoRoot).digest().readUInt32BE(0) % 10000);

const port = Number(process.env.RHIZOME_E2E_PORT || (process.env.CI ? 4178 : checkoutPort()));

const use = {
  trace: process.env.CI ? ("retain-on-failure" as const) : ("off" as const),
  launchOptions: {
    args: [
      "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1, EXCLUDE localhost, EXCLUDE *.localhost",
    ],
  },
};

export default defineConfig({
  testDir: path.resolve(dirname, "tests/e2e-kb"),
  outputDir: "test-results/kb",
  workers: 1,
  projects: [
    {
      name: "native",
      use: { ...use, baseURL: `http://127.0.0.1:${port}` },
    },
  ],
  webServer: {
    command: "node ./scripts/run-kb-e2e-server.mjs",
    cwd: dirname,
    port,
    reuseExistingServer: !process.env.CI,
    timeout: 240000,
    env: {
      RHIZOME_REPO_ROOT: repoRoot,
      RHIZOME_E2E_PORT: String(port),
      RHIZOME_E2E_SKIP_WEB_BUILD: process.env.RHIZOME_E2E_SKIP_WEB_BUILD ?? "",
    },
  },
});
