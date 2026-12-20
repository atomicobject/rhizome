// @vitest-environment node

import { describe, expect, it } from "vitest";
import type { TaskStatus } from "../../api/tasks";
import { parseTasksLocation, tasksHref } from "./tasksRoute";
import {
  deliveryPresentation,
  formatDue,
  formatEvery,
  formatRelative,
  formatRunAge,
  runNeedsAttention,
  taskNeedsAttention,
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
