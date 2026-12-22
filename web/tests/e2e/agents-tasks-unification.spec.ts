import type { Route } from "@playwright/test";

import { isJsonObject } from "../../src/api/parse";
import type { TaskRunDetail, TaskRunView, TasksLiveState, TasksReport } from "../../src/api/tasks";
import { reportFixture, runsFixture, stateFixture } from "../../src/components/tasks/taskFixtures";
import { expect, test } from "./fixtures";
import { draftText } from "../draftField";

const SHOT_DIR = process.env.RZM_VISUAL_SHOT_DIR || "";

test("unifies multi-tab sidebar chats with Agents and preserves continuity", async ({ page }) => {
  await page.setViewportSize({ width: 1360, height: 860 });
  await page.goto("/notes");

  // Open the right pane on Chat.
  await page.getByRole("button", { name: "Show right pane" }).click();
  const pane = page.locator("[data-right-pane]");
  const chatTab = pane.getByRole("tab", { name: "Chat" });

  if (await chatTab.isVisible()) await chatTab.click();

  // Type a draft in the first tab, open a second blank tab, and type a different draft.
  const composer = pane.locator(".chat-composer").getByRole("textbox", { name: "Message" });
  await composer.fill("First tab draft about docs");
  await pane.getByRole("button", { name: "New chat" }).click();
  await expect.poll(() => draftText(composer)).toBe("");
  await composer.fill("Second tab draft about releases");

  if (SHOT_DIR) await page.screenshot({ path: `${SHOT_DIR}/sidebar-tabs.png` });

  // Switching back preserves the first tab's draft untouched.
  const tabs = pane.getByRole("tablist", { name: "Open chats" }).getByRole("tab");
  await expect(tabs).toHaveCount(2);
  await tabs.first().click();
  await expect.poll(() => draftText(composer)).toBe("First tab draft about docs");

  // Send in tab 1 and expand into Agents — the new session must appear in Agents' rail immediately.
  await pane.getByRole("button", { name: "Send" }).click();
  await expect(pane.getByRole("tab", { name: "First tab draft about docs" })).toBeVisible();
  await expect(
    pane.getByRole("log", { name: "Conversation" }).getByText("First tab draft about docs"),
  ).toBeVisible();

  await pane.getByRole("button", { name: "Open in Agent" }).click();
  await expect(page).toHaveURL(/\/agent\?session=/);

  const rail = page.getByRole("complementary", { name: "Agent sessions" });
  await expect(rail.getByText(/First tab draft about docs/)).toBeVisible();
  await expect(rail.getByText("In sidebar")).toBeVisible();

  // Switching to a new blank session leaves the first chat unselected on the dark rail chrome;
  // verify it keeps a transparent background (never light text on a light button surface).
  await rail.getByRole("button", { name: "New chat" }).click();
  const unselected = rail.locator(".agent-session:not(.is-active) .agent-session__open").first();
  await expect(unselected).toBeVisible();
  await expect(unselected).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
  await expect(unselected).toHaveCSS("border-top-width", "0px");
  await expect(unselected).toHaveCSS("cursor", "pointer");

  if (SHOT_DIR) await page.screenshot({ path: `${SHOT_DIR}/agents-unselected-sidebar.png` });

  // Reselect the first chat before returning to Notes.
  await unselected.click();

  if (SHOT_DIR) await page.screenshot({ path: `${SHOT_DIR}/agents-continuity.png` });

  // Return to Notes — tab 2 still holds its unsent blank draft.
  await page.getByRole("button", { name: "Back to note" }).click();
  await expect(page).toHaveURL(/\/notes/);
  await pane.getByRole("tablist", { name: "Open chats" }).getByRole("tab").nth(1).click();
  await expect.poll(() => draftText(composer)).toBe("Second tab draft about releases");
});

test("shows honest task blockers, All runs, delivery defaults, and scoped task chat", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1360, height: 860 });
  const now = Date.now();
  const baseReport = reportFixture(now);

  let defaultLand: "" | "pr" | "in-place" = "pr";

  const report = (): TasksReport => ({
    ...baseReport,
    runHere: true,
    ref: "origin/main",
    defaultLand,
    allowPush: true,
    pushEnabled: false,
    tasks: baseReport.tasks.map((task, idx) =>
      idx === 0
        ? {
            ...task,
            blockedBy: "no-host",
            nextDue: new Date(now + 31 * 60_000).toISOString(),
            land: "in-place",
            lastRun: {
              ...(task.lastRun ?? {
                id: "20261213T100000Z-aaaa1111",
                task: task.id,
                at: new Date(now - 3600_000).toISOString(),
                outcome: "landed",
              }),
              outcome: "landed",
              landing: "in-place",
              landed: "1a2b3c4d5e6f",
              pushed: false,
              destination: "origin/main",
            },
          }
        : task,
    ),
  });

  const liveState: TasksLiveState = stateFixture(now);
  const runsByTask = runsFixture(now);

  const taskRuns: TaskRunView[] = [
    {
      ...runsByTask[0],
      id: "20261213T100000Z-aaaa1111",
      task: "docs-drift",
      outcome: "landed",
      landing: "in-place",
      landed: "1a2b3c4d5e6f",
      pushed: false,
      destination: "origin/main",
      changed: ["docs/guide.md"],
    },
    {
      ...runsByTask[1],
      id: "20261212T100000Z-bbbb2222",
      task: "docs-drift",
      outcome: "landed",
      landing: "in-place",
      landed: "9f8e7d6c5b4a",
      pushed: true,
      pushedAt: new Date(now - 86_400_000).toISOString(),
      destination: "origin/main",
      changed: ["docs/readme.md"],
    },
  ];

  const sentRefs: unknown[] = [];

  await page.route(
    (url) => url.pathname.startsWith("/api/tasks"),
    async (route: Route) => {
      const request = route.request();
      const url = new URL(request.url());
      const { pathname } = url;

      if (pathname === "/api/tasks" && request.method() === "GET") {
        return route.fulfill({ json: report() });
      }

      if (pathname === "/api/tasks/state" && request.method() === "GET") {
        return route.fulfill({ json: liveState });
      }

      if (pathname === "/api/tasks/default-land" && request.method() === "POST") {
        const raw: unknown = request.postDataJSON();
        const next = isJsonObject(raw) ? raw.defaultLand : undefined;

        if (next === "" || next === "pr" || next === "in-place") defaultLand = next;

        return route.fulfill({ json: { defaultLand } });
      }

      if (pathname === "/api/tasks/runs" && request.method() === "GET") {
        return route.fulfill({ json: { runs: taskRuns } });
      }

      if (pathname.startsWith("/api/tasks/runs/") && request.method() === "GET") {
        const id = decodeURIComponent(pathname.slice("/api/tasks/runs/".length));
        const run = taskRuns.find((item) => item.id === id) ?? taskRuns[0];
        const detail: TaskRunDetail = { run, events: [], next: 0 };

        return route.fulfill({ json: detail });
      }

      if (pathname === "/api/tasks/chat/docs-drift" && request.method() === "POST") {
        return route.fulfill({
          json: {
            session: {
              id: "agt-task-docs-drift",
              rootSessionId: "agt-task-docs-drift",
              depth: 0,
              role: "root",
              title: "Docs drift check",
              scheduledTaskId: "docs-drift",
              harness: "claude",
              permissionMode: "auto",
              createdAt: new Date(now).toISOString(),
              updatedAt: new Date(now).toISOString(),
              readOnly: false,
              turnRunning: false,
            },
            messages: [],
            events: [],
          },
        });
      }

      return route.fulfill({ status: 404, json: { error: `unhandled ${pathname}` } });
    },
  );

  await page.route(
    (url) => url.pathname === "/api/agent/sessions/agt-task-docs-drift/messages",
    async (route: Route) => {
      const raw: unknown = route.request().postDataJSON();
      const ref = isJsonObject(raw) ? raw.taskRunRef : undefined;

      sentRefs.push(ref);

      return route.fulfill({
        status: 202,
        json: {
          session: {
            id: "agt-task-docs-drift",
            rootSessionId: "agt-task-docs-drift",
            depth: 0,
            role: "root",
            title: "Docs drift check",
            scheduledTaskId: "docs-drift",
            harness: "claude",
            permissionMode: "auto",
            createdAt: new Date(now).toISOString(),
            updatedAt: new Date(now).toISOString(),
            readOnly: false,
            turnRunning: false,
          },
          events: [],
        },
      });
    },
  );

  await page.goto("/tasks");

  // Top bar shows Notes + Agents (active) + More tools dropdown.
  const nav = page.getByRole("navigation", { name: "Primary" });
  await expect(nav.getByRole("button", { name: "Notes" })).toBeVisible();
  await expect(nav.getByRole("button", { name: /^Agents/ })).toHaveAttribute(
    "aria-current",
    "page",
  );

  // Honest blocker: Desktop disconnected banner, never promising a fake "Next run in 31m".
  await expect(page.getByText("Desktop isn't running tasks here")).toBeVisible();
  await expect(page.getByText(/Next run in 3\d/)).toHaveCount(0);

  // Per-vault delivery default can be changed without altering existing task files.
  await page.getByRole("button", { name: "New task" }).click();
  await page.getByLabel("Delivery default for new tasks").selectOption("in-place");
  await expect.poll(() => defaultLand).toBe("in-place");

  if (SHOT_DIR) await page.screenshot({ path: `${SHOT_DIR}/tasks-overview.png` });

  // All runs view is reachable and opens a dated run.
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "All runs" }).first().click();
  await expect(page).toHaveURL(/\/tasks\/runs$/);
  const allRuns = page.getByRole("table", { name: "All runs" });
  await expect(allRuns.getByText("Committed locally").first()).toBeVisible();
  await expect(allRuns.getByText("On origin/main").first()).toBeVisible();

  await allRuns.getByRole("link").first().click();
  await page.getByRole("article").getByRole("link", { name: "Open task" }).click();
  await expect(page).toHaveURL(/\/tasks\/docs-drift\/runs\/20261213T100000Z-aaaa1111$/);

  // Draft isolation across runs and Future runs.
  const views = page.getByRole("tablist", { name: "Task views" });
  const history = page.getByRole("table", { name: "Run history" });
  await views.getByRole("tab", { name: /Conversation/ }).click();
  const box = page.getByLabel("Message task");
  await box.fill("Draft for run 1");

  await page.getByRole("button", { name: "Future runs" }).click();
  await expect(box).toHaveValue("");
  await box.fill("Draft for future instructions");

  // Select run 2: its draft is blank, neither run 1 nor future draft leaks into it.
  await views.getByRole("tab", { name: "Runs" }).click();
  await history.getByRole("link").nth(1).click();
  await views.getByRole("tab", { name: /Conversation/ }).click();
  await expect(box).toHaveValue("");

  // Switch back to run 1: its draft is intact.
  await views.getByRole("tab", { name: "Runs" }).click();
  await history.getByRole("link").first().click();
  await views.getByRole("tab", { name: /Conversation/ }).click();
  await expect(box).toHaveValue("Draft for run 1");

  if (SHOT_DIR) await page.screenshot({ path: `${SHOT_DIR}/task-conversation.png` });

  // Send attaches the exact run-scoped reference.
  await page.getByRole("button", { name: "Send" }).click();
  await expect.poll(() => sentRefs.length).toBe(1);
  expect(sentRefs[0]).toEqual({
    taskId: "docs-drift",
    scope: "run",
    runId: "20261213T100000Z-aaaa1111",
  });
});
