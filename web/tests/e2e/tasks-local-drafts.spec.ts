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
  await page.goto("/tasks");
  await expect(page.getByRole("columnheader", { name: "Action", exact: true })).toBeVisible();
  await expect(page.getByRole("columnheader", { name: "Frequency", exact: true })).toBeVisible();
  const panel = await page.locator(".tasks-overview").boundingBox();
  const pause = await page.getByRole("button", { name: "Pause all" }).boundingBox();
  const table = await page.locator(".task-table").boundingBox();

  // Pause all is a header tool: its own 9px of padding brings its words to the table's edge.
  expect(panel && pause && panel.x + panel.width - pause.x - pause.width).toBe(14);
  expect(panel && table && panel.x + panel.width - table.x - table.width).toBe(0);

  await expect(page.locator(".task-table thead th").first()).toHaveCSS("padding-left", "22px");
  await expect(page.locator(".task-table thead th").last()).toHaveCSS("padding-right", "22px");
  await expect(page.locator(".task-table tbody tr").first().locator("th")).toHaveCSS(
    "padding-left",
    "22px",
  );
  await expect(page.locator(".task-table tbody tr").first().locator("td").last()).toHaveCSS(
    "padding-right",
    "22px",
  );

  for (const width of [1440, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    const title = await page.getByRole("columnheader", { name: "Task", exact: true }).boundingBox();

    expect(title?.width).toBeGreaterThanOrEqual(320);
    expect(title?.width).toBeLessThanOrEqual(480);
  }

  await page.setViewportSize({ width: 1280, height: 720 });

  const row = page.getByRole("row", { name: /Session mining/ });
  await expect(row.getByText("Local only")).toBeVisible();
  await expect(row.getByText("Not scheduled")).toBeVisible();
  await expect(
    page.getByRole("row", { name: /Docs drift check/ }).getByText("Local changes"),
  ).toBeVisible();

  await row.getByRole("button", { name: /Session mining/ }).click();
  await expect(page).toHaveURL(/\/tasks\/session-mining$/);
  await expect(page.getByRole("group", { name: "Mode" })).toHaveCount(0);

  const strip = page.getByRole("region", { name: "Local version" });
  await expect(strip.getByText(".rhizome/tasks/session-mining.yaml")).toBeVisible();
  await strip.getByRole("button", { name: "Test once" }).click();

  await expect(page).toHaveURL(new RegExp(`/tasks/session-mining/runs/${TEST_ID}$`));
  const run = page.getByRole("article", { name: `Run ${TEST_ID}` });
  await expect(run.getByText("Not needed", { exact: true })).toBeVisible();
  await expect(run.getByText("Test", { exact: true })).toBeVisible();
  await expect(run.getByText("Snapshot")).toBeVisible();
  await expect(run.getByText(SOURCE_CHECKOUT)).toBeVisible();

  const history = page.getByRole("region", { name: "Run history" });
  await expect(history.getByText("Test", { exact: true })).toBeVisible();
  await expect(strip.getByRole("button", { name: "Test once" })).toBeEnabled();

  // A narrow panel shows the run alone; its History button must lead back to the list.
  await page.setViewportSize({ width: 900, height: 900 });
  await expect(history).toBeHidden();
  await run.getByRole("button", { name: "History" }).click();
  await expect(history).toBeVisible();
});

test("wraps a long schedule inside the Frequency column", async ({ page }) => {
  const now = Date.now();
  const report = reportFixture(now);

  report.tasks[0] = {
    ...report.tasks[0],
    schedule:
      "weekdays every 1h 08:00–17:00 (America/Detroit); weekends at 05:00 (America/Detroit)",
  };

  await page.route(
    (url) => url.pathname.startsWith("/api/tasks"),
    (route: Route) => {
      const { pathname } = new URL(route.request().url());

      if (pathname === "/api/tasks") return route.fulfill({ json: report });

      if (pathname === "/api/tasks/state") return route.fulfill({ json: stateFixture(now) });

      return route.fulfill({ json: { runs: [] } });
    },
  );
  await page.setViewportSize({ width: 1100, height: 900 });
  await page.goto("/tasks");

  const cell = page.locator(".task-table tbody .task-table__time").first();
  await expect(cell).toBeVisible();
  await expect(cell).toContainText("weekends at 05:00");
  expect(await cell.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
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
      .getByRole("button", { name: /Session mining/ })
      .tap();
    await page.getByRole("button", { name: "Test once" }).tap();
    await page.getByText("Check stderr").tap();
    await expect(page.getByText("no sessions to mine")).toBeInViewport();
    await page.getByRole("button", { name: "History" }).tap();
    await expect(page.getByRole("region", { name: "Run history" })).toBeVisible();
  });
});
