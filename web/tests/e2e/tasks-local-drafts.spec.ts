import type { Route } from "@playwright/test";
import type { TaskRunDetail, TaskRunView, TasksLiveState } from "../../src/api/tasks";
import {
  localDraftsReportFixture,
  reportFixture,
  SOURCE_CHECKOUT,
  stateFixture,
} from "../../src/components/tasks/taskFixtures";
import { expect, test, type Page } from "./fixtures";

// The fixture vault is not a Git repository with tasks, so the Tasks routes
// are served from the synthetic task fixtures, as the runtime would serve a
// feature checkout holding a local-only draft.

const TEST_ID = "20261031T170001Z-7e570001";

async function serveTasks(page: Page) {
  const now = Date.now();
  let launchedAt = "";
  let finished = false;

  const testRun = (): TaskRunView => ({
    id: TEST_ID,
    task: "session-mining",
    test: true,
    sourceCheckout: SOURCE_CHECKOUT,
    startedAt: launchedAt,
    at: finished ? launchedAt : "",
    outcome: finished ? "not-needed" : "",
    stage: finished ? undefined : "check",
    commit: "8c41f0e2b7d9a3c1e5f6",
    hasTranscript: false,
    hasCheckLog: true,
  });

  const state = (): TasksLiveState => {
    const base = stateFixture(now);

    if (!launchedAt) return base;

    // The test finishes on the read after it first shows as running.
    if (!finished) {
      finished = true;

      return { ...base, running: testRun() };
    }

    return { ...base, recent: [testRun(), ...base.recent] };
  };

  await page.route(
    (url) => url.pathname.startsWith("/api/tasks"),
    (route: Route) => {
      const request = route.request();
      const { pathname, searchParams } = new URL(request.url());

      if (request.method() === "POST" && pathname === "/api/tasks/tests/session-mining") {
        launchedAt = new Date().toISOString();

        return route.fulfill({ json: { launchedAt, sourceCheckout: SOURCE_CHECKOUT } });
      }

      if (pathname === "/api/tasks") return route.fulfill({ json: localDraftsReportFixture(now) });

      if (pathname === "/api/tasks/state") return route.fulfill({ json: state() });

      if (pathname === "/api/tasks/runs") {
        const runs = launchedAt && searchParams.get("task") === "session-mining" ? [testRun()] : [];

        return route.fulfill({ json: { runs } });
      }

      if (pathname === `/api/tasks/runs/${TEST_ID}`) {
        const detail: TaskRunDetail = {
          run: testRun(),
          events: [],
          next: 0,
          checkLog: "no sessions to mine",
        };

        return route.fulfill({ json: detail });
      }

      return route.fulfill({ status: 404, json: { error: `no fixture for ${pathname}` } });
    },
  );
}

test("tests a local-only task draft and reads its result", async ({ page }) => {
  await serveTasks(page);
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/tasks");

  // One line per task: what it is, how it stands, how often it runs, and when it is next.
  for (const name of ["Task", "Status", "Frequency", "Next"])
    await expect(page.getByRole("columnheader", { name, exact: true })).toBeVisible();

  const tasks = page.getByRole("table", { name: "Tasks" });
  const local = tasks.getByRole("row", { name: /Session mining/ });

  await expect(local).toContainText("Not scheduled");
  await expect(tasks.getByRole("row", { name: /Docs drift check/ })).toContainText("Local changes");

  // A click reads the task beside the list; its page is one more step.
  await local.getByRole("link", { name: /Session mining/ }).click();
  await expect(page).toHaveURL(/\/tasks\?open=session-mining$/);
  const leaf = page.getByRole("article");
  await expect(leaf.getByRole("heading", { name: "Session mining" })).toBeVisible();
  await expect(leaf.getByText(".rhizome/tasks/session-mining.yaml")).toBeVisible();
  await expect(leaf.getByRole("group", { name: "Mode" })).toHaveCount(0);
  await leaf.getByRole("link", { name: "Open", exact: true }).click();
  await expect(page).toHaveURL(/\/tasks\/session-mining$/);

  const version = page.getByRole("region", { name: "Local version" });
  await expect(version.getByText(".rhizome/tasks/session-mining.yaml")).toBeVisible();
  const test = page.getByRole("button", { name: "Test once" });
  await test.click();

  await expect(page).toHaveURL(new RegExp(`/tasks/session-mining/runs/${TEST_ID}$`));
  await expect(leaf.getByText("No work needed").first()).toBeVisible();
  await expect(leaf.getByText("Test", { exact: true })).toBeVisible();
  await expect(leaf.getByText("Snapshot")).toBeVisible();
  await expect(leaf.getByText(SOURCE_CHECKOUT)).toBeVisible();

  const history = page.getByRole("table", { name: "Run history" });
  await expect(history.getByText("Test", { exact: true })).toBeVisible();
  await expect(test).toBeEnabled();

  // A narrow window shows the run alone, with the way back to the list.
  await page.setViewportSize({ width: 900, height: 900 });
  await expect(history).toBeHidden();
  await page.getByRole("button", { name: "Back to list" }).click();
  await expect(history).toBeVisible();
});

test("keeps a long schedule inside the Frequency column", async ({ page }) => {
  const now = Date.now();
  const report = reportFixture(now);

  const schedule =
    "weekdays every 1h 08:00–17:00 (America/Detroit); weekends at 05:00 (America/Detroit)";

  report.tasks[0] = { ...report.tasks[0], schedule };

  await page.route(
    (url) => url.pathname.startsWith("/api/tasks"),
    (route: Route) => {
      const { pathname } = new URL(route.request().url());

      if (pathname === "/api/tasks") return route.fulfill({ json: report });

      if (pathname === "/api/tasks/state") return route.fulfill({ json: stateFixture(now) });

      return route.fulfill({ json: { runs: [] } });
    },
  );

  const row = page.getByRole("row", { name: /Docs drift check/ });

  // The row keeps its height, and nothing is pushed off the side of the table.
  for (const width of [1100, 1440, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/tasks");
    await expect(row).toBeVisible();
    expect((await row.boundingBox())?.height).toBeLessThanOrEqual(54);
    expect(
      await page
        .getByRole("table", { name: "Tasks" })
        .evaluate((table) => table.scrollWidth <= table.clientWidth),
    ).toBe(true);
  }

  // The open task has the whole schedule.
  await row.getByRole("link").click();
  await expect(page.getByRole("article")).toContainText("weekends at 05:00");
});

test.describe("phone task inspection", () => {
  test.use({ hasTouch: true, viewport: { width: 360, height: 720 } });
  test("opens a local task and reads its check log", async ({ page }) => {
    await serveTasks(page);
    await page.goto("/tasks");
    const sidebar = page.getByRole("button", { name: "Hide sidebar" });

    if (await sidebar.isVisible()) await sidebar.tap();
    await page
      .getByRole("row", { name: /Session mining/ })
      .getByRole("link", { name: /Session mining/ })
      .tap();
    // The leaf is a page of its own here, with the way back at its top.
    const leaf = page.getByRole("article");
    await leaf.getByRole("link", { name: "Open", exact: true }).tap();
    await page.getByRole("button", { name: "Test once" }).tap();
    await leaf.getByText("Check stderr").tap();
    await leaf.getByText("no sessions to mine").scrollIntoViewIfNeeded();
    await expect(leaf.getByText("no sessions to mine")).toBeInViewport();
    await page.getByRole("button", { name: "Back to list" }).tap();
    await expect(page.getByRole("table", { name: "Run history" })).toBeVisible();
  });
});
