import { ApiError, fetchJSON, type RequestOptions } from "./client";
import type { AgentEvent, AgentSessionResponse } from "./types";

// Scheduled tasks (SPEC-0127 US8). The shapes mirror pkg/app/tasks: the
// `rzm tasks status --json` Report, LiveState, RunView, and RunDetail.

export type TaskMode = "auto" | "notify" | "off";

/** A mode choice; `default` removes the person's override. */
export type TaskModeChoice = TaskMode | "default";

export type TaskItemState =
  | "due"
  | "running"
  | "ready"
  | "started"
  | "needs-attention"
  | "done"
  | "dismissed";

export type TaskItem = {
  id: string;
  task: string;
  kind: "task" | "announcement" | string;
  state: TaskItemState;
  created: string;
  updated: string;
  snoozedUntil?: string;
  summary?: string;
  context?: string;
  commit?: string;
  branch?: string;
  worktree?: string;
  message?: string;
  changed?: string[];
  tokens?: number;
  reason?: string;
  /** The attempt that owns the item's worktree. */
  run?: string;
  /** Why a Run from the page failed before the work started. */
  launchError?: string;
};

export type TaskRunRecord = {
  landing?: string;
  landed?: string;
  pushed?: boolean;
  pushedAt?: string;
  destination?: string;
  pr?: string;
  left?: string[];
  missing?: string[];
  notifyError?: string;
  scheduled?: boolean;
  result?: { status?: string; summary?: string; error?: string };
  id?: string;
  task: string;
  startedAt?: string;
  /** Finish time. */
  at: string;
  outcome: string;
  /** Only on LiveState.running. */
  stage?: "check" | "agent";
  tokens?: number;
  message?: string;
  item?: string;
  branch?: string;
  /** Base commit. */
  commit?: string;
  worktree?: string;
  changed?: string[];
  /** A Test once of a local definition, kept apart from scheduled history. */
  test?: boolean;
  /** For a test: the checkout whose files were captured into `commit`. */
  sourceCheckout?: string;
};

export type TaskTagged = { At: string; Author: string; Commit: string };

/** How the selected checkout's definition compares with the primary ref's. */
export type TaskLocalState = "new" | "differs" | "same" | "invalid";

export type TaskLocalVersion = {
  state: TaskLocalState;
  /** Repository-relative. */
  path: string;
  /** Why an invalid definition did not load. */
  error?: string;
};

export type TaskStatus = {
  land?: string;
  writes?: string[];
  id: string;
  name: string;
  scope: string;
  every: string;
  /** A wall-clock schedule, described; `every` is then empty. */
  schedule?: string;
  mode: TaskMode;
  modeSource: "override" | "repository" | "default" | string;
  lastRun?: TaskRunRecord;
  lastTagged?: TaskTagged;
  nextDue?: string;
  due: boolean;
  /** When the task is or next comes due, and the zone of a scheduled slot. */
  nextAt?: string;
  timezone?: string;
  /** Why the task is not running, as a stable code such as "not-run-here". */
  blockedBy?: string;
  item?: TaskItem;
  tokensLast30Days?: number;
  /** The task has no prompt, so its items cannot be run, started, or copied. */
  checkOnly?: boolean;
  /**
   * Declared on the primary ref. A local-only task takes its fields from the
   * local definition and has no mode, clock, or items.
   */
  scheduled: boolean;
  /** The selected checkout's definition; absent when the checkout has none. */
  local?: TaskLocalVersion;
};

export type TaskProblem = { path: string; message: string };

export type DefaultLand = "" | "pr" | "in-place";

export type TasksReport = {
  defaultLand?: DefaultLand;
  allowPush?: boolean;
  pushEnabled?: boolean;
  tokenCap?: { cap: number; used: number; day: string; reached: boolean };
  ref?: string;
  commit?: string;
  refError?: string;
  fetchedAt?: string;
  paused: boolean;
  pausedUntil?: string;
  /** Scheduled tasks run on this machine for this repository. */
  runHere?: boolean;
  /** The latest fetch of the primary ref's remote. */
  fetch?: { at: string; error?: string };
  untrusted?: string;
  lastPassError?: { at: string; code?: string; message: string };
  mergeWarning?: string;
  stateDir: string;
  tasks: TaskStatus[];
  problems?: TaskProblem[];
};

export type TasksLiveState = {
  paused: boolean;
  running?: TaskRunRecord;
  /** Running is set but the run.lock holder is gone. */
  stale?: boolean;
  items: TaskItem[];
  /** Newest 50 across tasks. */
  recent: TaskRunRecord[];
};

export type TaskRunView = TaskRunRecord & { hasTranscript: boolean; hasCheckLog: boolean };

/** One transcript line: the agent event shape plus `final-message` and `transcript-truncated`. */
export type TaskTranscriptEvent = AgentEvent;

export type TaskRunDetail = {
  run: TaskRunView;
  events: TaskTranscriptEvent[];
  /** Byte offset to resume from. */
  next: number;
  /** Only when `after` was 0. */
  checkLog?: string;
};

export type TaskItemAction = "snooze" | "skip" | "discard" | "done";

type TaskRequestBody =
  | { defaultLand: DefaultLand }
  | { until?: string }
  | { mode: TaskModeChoice }
  | { runHere: boolean };

function post<T>(url: string, body?: TaskRequestBody) {
  return fetchJSON<T>(url, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body ?? {}),
  });
}

const enc = encodeURIComponent;

export function getTasksReport(options: RequestOptions = {}) {
  return fetchJSON<TasksReport>("/api/tasks", { signal: options.signal });
}

export function getTasksState(options: RequestOptions = {}) {
  return fetchJSON<TasksLiveState>("/api/tasks/state", { signal: options.signal });
}

export function getTaskRuns(task?: string, options: RequestOptions = {}) {
  return fetchJSON<{ runs: TaskRunView[] | null }>(
    task ? `/api/tasks/runs?task=${enc(task)}` : "/api/tasks/runs",
    {
      signal: options.signal,
    },
  );
}

export function setTasksDefaultLand(defaultLand: DefaultLand) {
  return post<Record<string, never>>("/api/tasks/default-land", { defaultLand });
}

export async function getTaskChat(
  task: string,
  options: RequestOptions = {},
): Promise<AgentSessionResponse | null> {
  try {
    return await fetchJSON<AgentSessionResponse>(`/api/tasks/chat/${enc(task)}`, {
      signal: options.signal,
    });
  } catch (cause) {
    if (cause instanceof ApiError && cause.status === 404) return null;
    throw cause;
  }
}

export function ensureTaskChat(task: string) {
  return post<AgentSessionResponse>(`/api/tasks/chat/${enc(task)}`);
}

export function getTaskRun(runID: string, after = 0, options: RequestOptions = {}) {
  return fetchJSON<TaskRunDetail>(`/api/tasks/runs/${enc(runID)}?after=${after}`, {
    signal: options.signal,
  });
}

/** Starts the item's work in a separate process; a failed precheck is a 409. */
export function runTaskItem(itemID: string) {
  return post<{ launchedAt: string }>(`/api/tasks/items/${enc(itemID)}/run`);
}

/** Runs a task that has no inbox item yet: the server adds a due item and starts it like runTaskItem. */
export function runTask(task: string) {
  return post<{ launchedAt: string; item: string }>(`/api/tasks/run/${enc(task)}`);
}

/**
 * Tests the selected checkout's definition once; a failed precheck is a 409.
 * `sourceCheckout` is the canonical checkout the test captures.
 */
export function testTask(task: string) {
  return post<{ launchedAt: string; sourceCheckout: string }>(`/api/tasks/tests/${enc(task)}`);
}

/** The open item's prompt to paste into any agent session, without Start's branch step. */
export function getTaskItemPrompt(itemID: string) {
  return fetchJSON<{ prompt: string }>(`/api/tasks/items/${enc(itemID)}/prompt`);
}

export function actOnTaskItem(itemID: string, action: TaskItemAction, until?: string) {
  return post<Record<string, never>>(
    `/api/tasks/items/${enc(itemID)}/${action}`,
    action === "snooze" ? { until } : undefined,
  );
}

export function setTaskMode(task: string, mode: TaskModeChoice) {
  return post<Record<string, never>>(`/api/tasks/modes/${enc(task)}`, { mode });
}

export function setTasksPaused(paused: boolean) {
  return post<Record<string, never>>(paused ? "/api/tasks/pause" : "/api/tasks/resume");
}

/** Turns "Run tasks on this machine" on or off for this repository. */
export function setRunTasksHere(runHere: boolean) {
  return post<Record<string, never>>("/api/tasks/machine", { runHere });
}
