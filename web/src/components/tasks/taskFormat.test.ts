// @vitest-environment node

import { describe, expect, it } from "vitest";
import type { TaskRunRecord, TaskStatus } from "../../api/tasks";
import { parseTasksLocation, tasksHref } from "./tasksRoute";
import {
  deliveryPresentation,
  formatCadence,
  formatDue,
  formatEvery,
  formatRelative,
  formatRunAge,
  runHeadline,
  runNeedsAttention,
  runPeriod,
  runResult,
  taskNeedsAttention,
  taskState,
} from "./taskFormat";

const now = Date.parse("2026-11-04T18:00:00Z");

const day = 86_400_000;

describe("task schedule wording", () => {
  it("uses words and singular units for intervals and future due times", () => {
    expect(formatEvery("7d")).toBe("7 days");
    expect(formatEvery("1d")).toBe("1 day");
    expect(formatEvery("12h")).toBe("12 hours");
    expect(formatEvery("1h")).toBe("1 hour");
    expect(formatRelative(new Date(now + 6 * day).toISOString(), now)).toBe("in 6 days");
    expect(formatDue(new Date(now + 6 * day).toISOString(), false, now)).toBe("In 6 days");
    expect(formatDue(new Date(now + day).toISOString(), false, now)).toBe("In 24 hours");
    expect(formatDue(new Date(now - day).toISOString(), false, now)).toBe("Due now");
  });
});

it("names run ages without reading as a duration", () => {
  expect(formatRunAge(new Date(now - 27 * 3_600_000).toISOString(), now)).toBe("1d ago");
  expect(formatRunAge(new Date(now - 13 * 3_600_000).toISOString(), now)).toBe("13h ago");
  expect(formatRunAge(new Date(now - 3_600_000).toISOString(), now)).toBe("1h ago");
  expect(formatRunAge(new Date(now - 10_000).toISOString(), now)).toBe("just now");
  expect(formatRunAge(new Date(now + day).toISOString(), now)).toBe("just now");
});

it("reserves the aggregate route while keeping a task named runs addressable", () => {
  expect(parseTasksLocation("/tasks/runs")).toEqual({ allRuns: true });
  expect(parseTasksLocation(tasksHref({ task: "runs" }))).toEqual({ task: "runs" });
  expect(parseTasksLocation("/tasks/runs/runs/123")).toEqual({ task: "runs", run: "123" });
});

it("keeps a task's view and an open row on the address", () => {
  const location = { task: "docs", run: "1 2", view: "conversation" as const };

  expect(tasksHref(location)).toBe("/tasks/docs/runs/1%202?view=conversation");
  expect(parseTasksLocation("/tasks/docs/runs/1%202", "?view=conversation")).toEqual(location);
  expect(parseTasksLocation("/tasks/docs", "?view=nonsense")).toEqual({ task: "docs" });
  expect(tasksHref({ open: "docs" })).toBe("/tasks?open=docs");
  expect(parseTasksLocation("/tasks", "?open=docs")).toEqual({ open: "docs" });
  expect(tasksHref({ allRuns: true, open: "7" })).toBe("/tasks/runs?open=7");
});

it("says a cadence as people do", () => {
  expect(formatCadence({ every: "1d" })).toBe("every day");
  expect(formatCadence({ every: "7d" })).toBe("every 7 days");
  expect(formatCadence({ every: "", schedule: "weekdays at 05:00" })).toBe("weekdays at 05:00");
});

it("puts a run in the shortest period that holds it, with the time that leaves open", () => {
  const at = (days: number) => {
    const time = new Date(now);
    time.setHours(9, 5);
    time.setDate(time.getDate() - days);

    return runPeriod(time.toISOString(), now);
  };

  expect(at(0)).toEqual({ period: "Today", time: "9:05 AM" });
  expect(at(1)).toEqual({ period: "Yesterday", time: "9:05 AM" });
  expect(at(4)).toEqual({ period: "Last 7 days", time: "Oct 31, 9:05 AM" });
  expect(at(12)).toEqual({ period: "October 2026", time: "Oct 23, 9:05 AM" });
});

describe("what a run did, in one line", () => {
  const run: TaskRunRecord = { task: "docs", at: "", outcome: "ready" };

  it("prefers the agent's summary, then the error, then what is recorded", () => {
    const result = { status: "done" as const, summary: "Fixed three links" };

    expect(runHeadline({ ...run, result })).toBe("Fixed three links");
    expect(runResult({ ...run, result })).toBe("Branch ready");
    expect(runHeadline({ ...run, outcome: "failed", message: "exit 1\nat main.go" })).toBe(
      "exit 1",
    );
    expect(runHeadline({ ...run, missing: ["gh"] })).toBe("Missing gh");
    expect(runHeadline({ ...run, changed: ["a.md"] })).toBe("Changed 1 file");
    expect(runHeadline({ ...run, outcome: "not-needed" })).toBe("No work needed");
  });

  it("leaves the agent's own long message to the run's page", () => {
    expect(runHeadline({ ...run, message: "# Report\n\nA long one" })).toBe("Branch ready");
  });

  it("does not say one thing twice", () => {
    expect(runResult(run)).toBe("");
  });
});

it("gives a task one state: its open item, then what stops it, then its last run", () => {
  const task: TaskStatus = {
    id: "docs",
    name: "Docs",
    scheduled: true,
    every: "1d",
    scope: "personal",
    mode: "auto",
    modeSource: "default",
    due: false,
  };

  const failed = { task: "docs", at: "2026-11-04T10:00:00Z", outcome: "failed", item: "7" };

  const item = {
    id: "7",
    task: "docs",
    kind: "task" as const,
    state: "needs-attention" as const,
    created: "",
    updated: "2026-11-04T11:00:00Z",
  };

  expect(taskState(task).label).toBe("Never run");
  expect(taskState({ ...task, lastRun: failed, item })).toMatchObject({
    label: "Failed",
    tone: "risk",
  });
  expect(taskState({ ...task, item: { ...item, state: "ready" } }).label).toBe("Ready for review");
  expect(
    taskState({
      ...task,
      blockedBy: "requires",
      lastRun: { task: "docs", at: "", outcome: "skipped", missing: ["gh"] },
    }).label,
  ).toBe("Missing gh");
  // The page says once what holds every task back, so no single task needs someone for it.
  expect(taskNeedsAttention({ ...task, blockedBy: "no-host" })).toBe(false);
  expect(taskNeedsAttention({ ...task, blockedBy: "requires" })).toBe(true);
});

it("only claims remote delivery after a confirmed push", () => {
  const run = {
    task: "docs",
    at: "",
    outcome: "landed",
    landed: "abcdef123456",
    destination: "origin/main",
  };

  expect(deliveryPresentation(run)).toEqual({
    label: "Committed locally",
    detail: "abcdef12 · Not yet shared",
  });
  expect(deliveryPresentation({ ...run, pushed: false }).label).toBe("Committed locally");
  expect(deliveryPresentation({ ...run, pushed: true }).label).toBe("On origin/main");
  expect(deliveryPresentation({ ...run, left: ["file"] }).label).toBe("Needs review");
  expect(deliveryPresentation({ ...run, outcome: "failed", left: ["file"] }).label).toBe("");
  expect(
    deliveryPresentation({
      ...run,
      outcome: "interrupted",
      result: { status: "attention", summary: "stopped" },
    }).label,
  ).toBe("");
  expect(deliveryPresentation({ ...run, test: true }).label).toBe("Test");
  expect(
    deliveryPresentation({ ...run, outcome: "ready", pr: "https://example.org/pr" }).label,
  ).toBe("PR open");
});

it("does not count a quiet ready run with an open PR as needing attention", () => {
  const base = { task: "docs", at: "", outcome: "ready" };

  expect(runNeedsAttention(base)).toBe(true);
  expect(runNeedsAttention({ ...base, pr: "https://example.org/pull/1" })).toBe(false);
  expect(
    runNeedsAttention({
      ...base,
      pr: "https://example.org/pull/1",
      result: { status: "attention", summary: "check this" },
    }),
  ).toBe(true);
  expect(
    runNeedsAttention({
      ...base,
      pr: "https://example.org/pull/1",
      notifyError: "webhook failed",
    }),
  ).toBe(true);
});

it("clears Needs you after the last run's item is dismissed or discarded", () => {
  const baseTask: TaskStatus = {
    id: "docs",
    name: "Docs",
    scheduled: true,
    every: "1d",
    scope: "personal",
    mode: "auto",
    modeSource: "default",
    due: false,
  };

  const failedRun = { task: "docs", at: "", outcome: "failed", item: "7" };

  expect(runNeedsAttention(failedRun)).toBe(true);
  expect(
    taskNeedsAttention({
      ...baseTask,
      lastRun: failedRun,
      item: {
        id: "7",
        task: "docs",
        kind: "task",
        state: "needs-attention",
        created: "",
        updated: "",
      },
    }),
  ).toBe(true);
  expect(taskNeedsAttention({ ...baseTask, lastRun: failedRun })).toBe(false);
  expect(
    taskNeedsAttention({
      ...baseTask,
      lastRun: { task: "docs", at: "", outcome: "ready", item: "8" },
    }),
  ).toBe(false);
  expect(
    taskNeedsAttention({
      ...baseTask,
      lastRun: failedRun,
      item: { id: "7", task: "docs", kind: "task", state: "dismissed", created: "", updated: "" },
    }),
  ).toBe(false);
  expect(
    taskNeedsAttention({ ...baseTask, lastRun: { task: "docs", at: "", outcome: "failed" } }),
  ).toBe(true);
  expect(taskNeedsAttention({ ...baseTask, lastRun: failedRun, blockedBy: "requires" })).toBe(true);
});
