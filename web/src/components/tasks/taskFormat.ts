import type { StatusTone } from "../StatusMark";
import type { TaskItemState, TaskLocalState, TaskRunRecord, TaskStatus } from "../../api/tasks";

const dateTime = new Intl.DateTimeFormat(undefined, {
  month: "short",
  day: "numeric",
  hour: "numeric",
  minute: "2-digit",
});

const fullDateTime = new Intl.DateTimeFormat(undefined, {
  dateStyle: "medium",
  timeStyle: "short",
});

export function formatDateTime(value?: string): string {
  return value ? dateTime.format(new Date(value)) : "";
}

export function formatFullDateTime(value?: string): string {
  return value ? fullDateTime.format(new Date(value)) : "";
}

function span(ms: number): string {
  const minutes = Math.round(Math.abs(ms) / 60_000);

  if (minutes < 1) return "<1m";

  if (minutes < 60) return `${minutes}m`;
  const hours = Math.round(minutes / 60);

  if (hours < 48) return `${hours}h`;

  return `${Math.round(hours / 24)}d`;
}

/** A past event: "2m ago", or "just now" within a minute or when the clock runs ahead. */
export function formatAgo(value: string | undefined, now = Date.now()): string {
  if (!value) return "";
  const delta = now - new Date(value).getTime();

  return delta < 60_000 ? "just now" : `${span(delta)} ago`;
}

export function formatRunAge(value: string, now = Date.now()): string {
  const days = (now - new Date(value).getTime()) / 86_400_000;

  return days >= 1 ? `${Math.round(days)}d ago` : formatAgo(value, now);
}

/** "3h ago" or "in 3 hours". */
export function formatRelative(value: string | undefined, now = Date.now()): string {
  if (!value) return "";
  const delta = new Date(value).getTime() - now;

  if (Math.abs(delta) < 60_000) return "now";

  return delta > 0 ? `in ${formatEvery(span(delta))}` : `${span(delta)} ago`;
}

/** A due time: "In 3 hours", or "Due now" once it has passed. */
export function formatDue(nextDue: string | undefined, due: boolean, now = Date.now()): string {
  if (due) return "Due now";

  if (!nextDue) return "Not scheduled";

  return new Date(nextDue).getTime() <= now
    ? "Due now"
    : formatRelative(nextDue, now).replace(/^in /, "In ");
}

const EVERY_UNITS = { m: "minute", h: "hour", d: "day", w: "week" } as const;

/** A task interval in words: "7d" is "7 days", "1h" is "1 hour". */
export function formatEvery(every: string): string {
  const match = /^(\d+)([mhdw])$/.exec(every);

  if (!match) return every;
  const [, count, unit] = match;
  // SAFETY: the pattern admits only the four keys of EVERY_UNITS.
  const word = EVERY_UNITS[unit as keyof typeof EVERY_UNITS];

  return `${count} ${word}${count === "1" ? "" : "s"}`;
}

/** "every day", "every 7 days", or a task's wall-clock schedule. */
export function formatCadence(task: { every: string; schedule?: string }): string {
  return task.schedule || `every ${formatEvery(task.every).replace(/^1 /, "")}`;
}

export const sentenceCase = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);

export function formatDuration(from?: string, to?: string): string {
  if (!from || !to) return "";
  const ms = new Date(to).getTime() - new Date(from).getTime();

  if (!Number.isFinite(ms) || ms < 0) return "";

  if (ms < 1000) return `${ms}ms`;
  const seconds = ms / 1000;

  if (seconds < 60) return `${seconds.toFixed(seconds < 10 ? 1 : 0)}s`;
  const whole = Math.round(seconds);

  return `${Math.floor(whole / 60)}m ${String(whole % 60).padStart(2, "0")}s`;
}

const integer = new Intl.NumberFormat();

export function formatTokens(tokens?: number): string {
  return tokens ? integer.format(tokens) : "";
}

export function shortCommit(commit?: string): string {
  return commit ? commit.slice(0, 8) : "";
}

export type StatusPresentation = { label: string; tone: StatusTone };

const OUTCOMES = {
  ready: ["Ready", "success"],
  landed: ["Landed", "success"],
  "no-changes": ["No changes", "neutral"],
  "not-needed": ["No work needed", "muted"],
  notified: ["Notified", "info"],
  started: ["Started", "progress"],
  skipped: ["Skipped", "muted"],
  failed: ["Failed", "risk"],
  interrupted: ["Interrupted", "warning"],
  running: ["Running", "progress"],
} satisfies Record<string, [string, StatusTone]>;

export function outcomePresentation(outcome: string): StatusPresentation {
  // SAFETY: `in` just confirmed the key belongs to OUTCOMES.
  const [label, tone]: [string, StatusTone] =
    outcome in OUTCOMES ? OUTCOMES[outcome as keyof typeof OUTCOMES] : [outcome, "neutral"];

  return { label, tone };
}

const ITEM_STATES = {
  due: ["Due", "info"],
  running: ["Running", "progress"],
  ready: ["Ready for review", "success"],
  started: ["Started", "progress"],
  "needs-attention": ["Needs attention", "risk"],
  done: ["Done", "muted"],
  dismissed: ["Dismissed", "muted"],
} satisfies Record<TaskItemState, [string, StatusTone]>;

export function itemStatePresentation(state: TaskItemState): StatusPresentation {
  const [label, tone]: [string, StatusTone] = ITEM_STATES[state] ?? [state, "neutral"];

  return { label, tone };
}

export const MODE_LABELS = { auto: "Auto", notify: "Notify before running", off: "Off" } as const;

const LOCAL_STATES = {
  new: ["Local only", "info"],
  differs: ["Local changes", "warning"],
  same: ["Unchanged locally", "neutral"],
  invalid: ["Invalid locally", "risk"],
} satisfies Record<TaskLocalState, [string, StatusTone]>;

/** The selected checkout's version of a task, against the primary ref's. */
export function localStatePresentation(state: TaskLocalState): StatusPresentation {
  const [label, tone]: [string, StatusTone] = LOCAL_STATES[state] ?? [state, "neutral"];

  return { label, tone };
}

const BLOCKERS = new Map(
  Object.entries({
    "no-host": "Desktop disconnected",
    "not-run-here": "Not running here",
    untrusted: "Not trusted",
    paused: "Paused",
    off: "Off",
    "open-item": "Waiting on open item",
    requires: "Missing requirements",
    "token-cap": "Daily token cap reached",
    "wrong-branch": "Wrong branch",
  }),
);

/** What stops every task in the repository. The page says it once, so no single task needs you for it. */
const REPOSITORY_BLOCKERS = new Set(["no-host", "not-run-here", "untrusted", "paused"]);

export const blockedForAll = (task: TaskStatus) =>
  task.blockedBy !== undefined && REPOSITORY_BLOCKERS.has(task.blockedBy);

export function nextRunLabel(task: TaskStatus) {
  if (task.blockedBy) return BLOCKERS.get(task.blockedBy) ?? task.blockedBy;

  return formatDue(task.nextAt || task.nextDue, task.due);
}

export function runNeedsAttention(run: TaskRunRecord) {
  return Boolean(
    run.left?.length ||
    run.result?.status === "attention" ||
    run.notifyError ||
    run.missing?.length ||
    ["failed", "interrupted"].includes(run.outcome) ||
    (run.outcome === "ready" && !run.pr) ||
    (run.outcome === "landed" && !run.pushed),
  );
}

function lastRunClosed(task: TaskStatus) {
  const item = task.lastRun?.item;

  if (!item) return false;

  return task.item?.id !== item || ["running", "done", "dismissed"].includes(task.item.state);
}

export function taskNeedsAttention(task: TaskStatus) {
  return Boolean(
    (task.item && !["running", "done", "dismissed"].includes(task.item.state)) ||
    (task.blockedBy && !blockedForAll(task) && !["off", "open-item"].includes(task.blockedBy)) ||
    task.local?.state === "invalid" ||
    (task.lastRun && !lastRunClosed(task) && runNeedsAttention(task.lastRun)),
  );
}

export function deliveryPresentation(run: TaskRunRecord) {
  const failed = run.outcome === "failed" || run.outcome === "interrupted";
  const review = !failed && Boolean(run.left?.length || run.result?.status === "attention");
  let label = "";
  let detail = shortCommit(run.landed);

  if (run.test) {
    label = "Test";
    detail = run.sourceCheckout ?? "";
  } else if (run.outcome === "landed") {
    label = run.pushed ? `On ${run.destination || "main"}` : "Committed locally";
    detail = [detail, run.pushed ? formatDateTime(run.pushedAt) : "Not yet shared"]
      .filter(Boolean)
      .join(" · ");
  } else if (run.outcome === "ready") {
    label = run.pr ? "PR open" : "Branch ready";
    detail = [run.branch, detail].filter(Boolean).join(" · ");
  } else if (run.outcome === "not-needed") {
    label = "No work needed";
    detail = "";
  }

  return {
    label: review ? "Needs review" : label,
    detail: [review && label, detail].filter(Boolean).join(" · "),
  };
}

/** What a run needed and did not find, such as a command that is not installed. */
const missingLabel = (run?: TaskRunRecord) =>
  run?.missing?.length ? `Missing ${run.missing.join(", ")}` : "";

const plural = (count: number, one: string, many: string) => `${count} ${count === 1 ? one : many}`;

/** What a run did, in one line: its own summary, its failure, or what became of its work. */
export function runHeadline(run: TaskRunRecord): string {
  if (run.outcome === "running" || !run.outcome)
    return run.stage === "check" ? "Running its check" : "Agent working";

  // These end in a sentence of the runner's; any other message is the agent's own, often long.
  const noted = ["failed", "interrupted", "notified", "not-needed", "skipped"].includes(
    run.outcome,
  );

  return (
    run.result?.summary ||
    run.result?.error ||
    (noted && run.message?.trim().split("\n", 1)[0]) ||
    missingLabel(run) ||
    (run.changed?.length && `Changed ${plural(run.changed.length, "file", "files")}`) ||
    (!run.test && deliveryPresentation(run).label) ||
    outcomePresentation(run.outcome).label
  );
}

/** Where a run's work ended up, unless its headline already says so. */
export function runResult(run: TaskRunRecord): string {
  const { label } = outcomePresentation(run.outcome || "running");
  const result = (!run.test && deliveryPresentation(run).label) || label;

  return result === runHeadline(run) ? "" : result;
}

/** The mark a run wears: a run left for someone to look at is gold, though it finished. */
export function runPresentation(run: TaskRunRecord): StatusPresentation {
  const outcome = outcomePresentation(run.outcome || "running");

  return !run.test && deliveryPresentation(run).label === "Needs review"
    ? { label: "Needs review", tone: "warning" }
    : outcome;
}

export type TaskState = StatusPresentation & { at?: string };

/** The one thing to know about a task now: its open item, what stops it, or its last run. */
export function taskState(task: TaskStatus): TaskState {
  const { item, lastRun: run } = task;

  if (item && item.state !== "done" && item.state !== "dismissed") {
    // The item says a person is needed; a failed run says why.
    if (item.state === "needs-attention" && run && ["failed", "interrupted"].includes(run.outcome))
      return { ...outcomePresentation(run.outcome), at: run.at };

    return { ...itemStatePresentation(item.state), at: item.updated };
  }

  if (task.local?.state === "invalid") return localStatePresentation("invalid");

  if (task.blockedBy && !blockedForAll(task) && !["off", "open-item"].includes(task.blockedBy))
    return { label: missingLabel(run) || nextRunLabel(task), tone: "warning", at: run?.at };

  if (!run) return { label: "Never run", tone: "neutral" };

  if (run.missing?.length) return { label: missingLabel(run), tone: "warning", at: run.at };

  if (run.notifyError) return { label: "Notification failed", tone: "risk", at: run.at };

  const { label, tone } = runPresentation(run);

  return { label: deliveryPresentation(run).label || label, tone, at: run.at };
}

const timeFormat = new Intl.DateTimeFormat(undefined, { hour: "numeric", minute: "2-digit" });

const monthFormat = new Intl.DateTimeFormat(undefined, { month: "long", year: "numeric" });

/**
 * Where a run sits in a history: "Today", "Yesterday", "Last 7 days", then its
 * month. `time` is when it started, as far as the period leaves it open.
 */
export function runPeriod(value: string, now = Date.now()) {
  const started = new Date(value);
  const day = (time: Date) => new Date(time.getFullYear(), time.getMonth(), time.getDate());
  const days = Math.round((day(new Date(now)).getTime() - day(started).getTime()) / 86_400_000);

  if (days <= 1)
    return { period: days === 1 ? "Yesterday" : "Today", time: timeFormat.format(started) };

  return {
    period: days <= 7 ? "Last 7 days" : monthFormat.format(started),
    time: formatDateTime(value),
  };
}
