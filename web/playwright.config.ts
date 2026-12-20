import { createHash } from "node:crypto";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { defineConfig } from "@playwright/test";

const dirname = path.dirname(fileURLToPath(import.meta.url));

const repoRoot = path.resolve(dirname, "..");

// Local runs reuse a server already listening on the port, so a shared default
// would test whichever worktree started first. Each checkout gets its own port.
// ponytail: 1-in-10,000 collision per pair of checkouts; set RHIZOME_E2E_PORT if two collide.
const checkoutPort = () =>
  20000 + (createHash("sha256").update(repoRoot).digest().readUInt32BE(0) % 10000);

const port = Number(process.env.RHIZOME_E2E_PORT || (process.env.CI ? 4173 : checkoutPort()));

// Specs that change nothing on the server: no vault file, edit commit, saved view,
// agent session or setting, and no view preference (the isolatedPreferences
// fixture resets those per server, so a writer would race a parallel test).
// Recorded by logging every request the server answered while the suite ran;
// a new spec stays serial until it is shown to belong here.
const READ_ONLY = [
  "atlas",
  "experience-frames",
  "explorer",
  "full-window",
  "graphql-disclosure",
  "index-ready",
  "kit-assets",
  "narrative-edit",
  "phone-shell",
  "rails",
  "search",
  "sidebar",
  "sidebar-hierarchy",
  "starter-readiness",
  "tab-memory",
  "tasks-local-drafts",
  "view-params",
];

const specs = (names: string[]) => new RegExp(`/(${names.join("|")})\\.spec\\.ts$`);

// Rhizome Desktop renders in WKWebView. JavaScriptCore differs from V8 in ways
// the frames' protocol depends on (proper tail calls change a message's
// event.source). Atlas also relies on browser layout and measurement. A pull
// request runs the smoke set; the full set adds the remaining layout checks.
const webkitSmoke = process.env.RHIZOME_E2E_WEBKIT_MODE === "smoke";

const WEBKIT_SMOKE = ["experience-frames", "experience-panel", "atlas", "phone-shell"];

const WEBKIT = webkitSmoke
  ? WEBKIT_SMOKE
  : [
      ...WEBKIT_SMOKE,
      "compact-content",
      "desktop-theme",
      "phone-journeys",
      "type-board",
      "type-cards",
      "citations",
      "starter-readiness",
      "full-window",
    ];

export default defineConfig({
  testDir: path.resolve(dirname, "tests/e2e"),
  // Every project shares one server and its vault, so one worker is the safe
  // default. CI runs workspace-ro alone with more workers.
  workers: Number(process.env.RHIZOME_E2E_WORKERS) || 1,
  projects: [
    { name: "workspace-ro", testMatch: specs(READ_ONLY), fullyParallel: true },
    {
      name: "workspace-mutating",
      testIgnore: [specs(READ_ONLY), /html-notes\.spec\.ts/],
      workers: 1,
    },
    {
      name: "html-notes",
      testMatch: /html-notes\.spec\.ts/,
      // It saves a report other specs read, so it runs after them.
      dependencies: ["workspace-mutating"],
    },
    {
      name: "webkit",
      testMatch: specs(WEBKIT),
      // experience-panel saves the panel state experience-frames renders, and the
      // full set adds more writers, so WebKit files run one at a time.
      workers: 1,
      // The host-resolver flag is Chromium-only.
      use: { browserName: "webkit", launchOptions: { args: [] } },
    },
  ],
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    trace: process.env.CI ? "retain-on-failure" : "off",
    // WHY: index.html loads a render-blocking Google Fonts stylesheet, and
    // page.goto waits for "load". A slow or stalled internet request then
    // times out navigation. Failing every non-local DNS lookup keeps the suite
    // hermetic; fonts fall back and no test depends on them. HTML note frames
    // load from <token>.localhost, so that loopback name stays resolvable.
    launchOptions: {
      args: [
        "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1, EXCLUDE localhost, EXCLUDE *.localhost",
      ],
    },
  },
  webServer: {
    command: "node ./scripts/run-e2e-server.mjs",
    cwd: dirname,
    port,
    reuseExistingServer: !process.env.CI,
    timeout: 180000,
    env: {
      RHIZOME_REPO_ROOT: repoRoot,
      RHIZOME_E2E_PORT: String(port),
    },
  },
});
