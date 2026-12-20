import { createHash } from "node:crypto";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { defineConfig } from "@playwright/test";

// The AO KB specs run against their own disposable vaults with the ao-kb starter
// installed, so they never change the shared suite's vault: the booking fixture
// (one product) for the journey specs, the legacy fixture (AO schema 5) for the
// Knowledge site and its panel on the next port, and the product fixture (an
// account with product alpha selected) on the one after. The Knowledge Base
// area specs run on both the booking and the product fixtures.
const dirname = path.dirname(fileURLToPath(import.meta.url));

const repoRoot = path.resolve(dirname, "..");

const checkoutPort = () =>
  20000 + ((createHash("sha256").update(repoRoot).digest().readUInt32BE(0) + 1) % 10000);

const port = Number(process.env.RHIZOME_E2E_PORT || (process.env.CI ? 4174 : checkoutPort()));

const sitePort = port + 1;

const productPort = port + 2;

const use = {
  trace: process.env.CI ? ("retain-on-failure" as const) : ("off" as const),
  launchOptions: {
    args: [
      "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1, EXCLUDE localhost, EXCLUDE *.localhost",
    ],
  },
};

// Playwright starts web servers in order, so the second reuses the first's web build.
function server(listen: number, fixture: string, skipWebBuild = false) {
  const env = {
    RHIZOME_REPO_ROOT: repoRoot,
    RHIZOME_E2E_PORT: String(listen),
    RHIZOME_E2E_SKIP_WEB_BUILD: skipWebBuild ? "1" : (process.env.RHIZOME_E2E_SKIP_WEB_BUILD ?? ""),
  };

  return {
    command: `node ./scripts/run-ao-kb-e2e-server.mjs ${fixture}`,
    cwd: dirname,
    port: listen,
    reuseExistingServer: !process.env.CI,
    timeout: 240000,
    env,
  };
}

// The three servers are independent, so CI runs one worker per server. Each
// project stays serial on its own server, because site.spec.ts and
// shell-polish.spec.ts edit vault files that the other files on that server read.
// Tests that need one fixture's records carry its tag instead of skipping.
const webkitSmoke = process.env.RHIZOME_E2E_WEBKIT_MODE === "smoke";

export default defineConfig({
  testDir: path.resolve(dirname, "tests/e2e-ao-kb"),
  workers: Number(process.env.RHIZOME_E2E_WORKERS) || (process.env.CI ? 3 : 1),
  projects: [
    {
      name: "booking",
      workers: 1,
      testIgnore: /(site|panel)\.spec\.ts/,
      grepInvert: /@product-fixture/,
      use: { ...use, baseURL: `http://127.0.0.1:${port}` },
    },
    {
      name: "product",
      workers: 1,
      testMatch: /areas(?:-regressions)?\.spec\.ts/,
      grepInvert: /@booking-fixture/,
      use: { ...use, baseURL: `http://127.0.0.1:${productPort}` },
    },
    {
      name: "legacy",
      workers: 1,
      testMatch: /(site|panel)\.spec\.ts/,
      use: { ...use, baseURL: `http://127.0.0.1:${sitePort}` },
    },
    // The desktop's engine (see playwright.config.ts). A pull request's smoke
    // run covers the panel; the full run repeats the Knowledge site too.
    // Ordered after legacy so an unfiltered multi-worker run never edits the
    // shared legacy vault from both engines concurrently.
    {
      name: "legacy-webkit",
      dependencies: ["legacy"],
      workers: 1,
      testMatch: webkitSmoke ? /panel\.spec\.ts/ : /(site|panel)\.spec\.ts/,
      use: {
        ...use,
        baseURL: `http://127.0.0.1:${sitePort}`,
        browserName: "webkit" as const,
        launchOptions: { args: [] },
      },
    },
  ],
  webServer: [
    server(port, "testdata/ao-kb/booking"),
    server(sitePort, "testdata/ao-kb-legacy", true),
    server(productPort, "testdata/ao-kb-product/account", true),
  ],
});
