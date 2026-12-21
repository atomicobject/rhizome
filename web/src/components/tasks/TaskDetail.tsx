import { useState } from "react";

import {
  type TaskItem,
  type TaskItemAction,
  type TaskModeChoice,
  type TaskRunView,
  type TaskStatus,
} from "../../api/tasks";
import { inDesktop, requestDesktop } from "../desktopHost";
import { HeaderTool, ViewHeader } from "../ConfiguredViewHeader";
import { StatusMark } from "../StatusMark";
import { PlayIcon } from "./TaskIcons";
import {
  formatDateTime,
  nextRunLabel,
  deliveryPresentation,
  formatEvery,
  formatDuration,
  formatTokens,
  itemStatePresentation,
  localStatePresentation,
  MODE_LABELS,
  outcomePresentation,
} from "./taskFormat";

const MODE_CHOICES: TaskModeChoice[] = ["default", "auto", "notify", "off"];

const SNOOZES = [
  ["1 hour", 60 * 60_000],
  ["1 day", 24 * 60 * 60_000],
  ["1 week", 7 * 24 * 60 * 60_000],
] as const;

export type ItemCommand = { kind: "run" } | { kind: TaskItemAction; until?: string };

function ModeSelector({
  task,
  pending,
  onChange,
}: {
  task: TaskStatus;
  pending: boolean;
  onChange: (mode: TaskModeChoice) => void;
}) {
  const chosen: TaskModeChoice = task.modeSource === "override" ? task.mode : "default";

  return (
    <div className="segmented" role="group" aria-label="Mode">
      {MODE_CHOICES.map((mode) => (
        <button
          key={mode}
          type="button"
          aria-pressed={chosen === mode}
          disabled={pending}
          title={
            mode === "default"
              ? "Use the repository's mode for this task"
              : `Override this task's mode with ${MODE_LABELS[mode]}`
          }
          onClick={() => chosen !== mode && onChange(mode)}
        >
          {mode === "default"
            ? `Default${chosen === "default" ? ` · ${MODE_LABELS[task.mode]}` : ""}`
            : MODE_LABELS[mode]}
        </button>
      ))}
    </div>
  );
}

function ItemActions({
  item,
  checkOnly,
  busy,
  onCommand,
}: {
  item: TaskItem;
  checkOnly?: boolean;
  busy: boolean;
  onCommand: (command: ItemCommand) => void;
}) {
  const [snoozing, setSnoozing] = useState(false);
  // Run and Start need the task's prompt.
  const task = item.kind === "task" && !checkOnly;
  const canRun = task && (item.state === "due" || item.state === "needs-attention");
  const active = item.state !== "done" && item.state !== "dismissed";

  // Rhizome Desktop only; a browser shows the worktree path to copy instead.
  const desktop = inDesktop();
  const canStart = desktop && canRun;

  const worktree =
    desktop && (item.state === "ready" || item.state === "needs-attention")
      ? item.worktree
      : undefined;

  if (snoozing) {
    return (
      <div className="task-actions" role="group" aria-label="Snooze for">
        {SNOOZES.map(([label, ms]) => (
          <button
            key={label}
            type="button"
            className="task-button"
            disabled={busy}
            onClick={() => {
              setSnoozing(false);
              onCommand({ kind: "snooze", until: new Date(Date.now() + ms).toISOString() });
            }}
          >
            {label}
          </button>
        ))}
        <button type="button" className="task-ghost-button" onClick={() => setSnoozing(false)}>
          Cancel
        </button>
      </div>
    );
  }

  return (
    <div className="task-actions">
      {canRun ? (
        <button
          type="button"
          className="task-button task-button--primary"
          disabled={busy}
          onClick={() => onCommand({ kind: "run" })}
        >
          Run
        </button>
      ) : null}
      {canStart ? (
        <button
          type="button"
          className="task-button"
          disabled={busy}
          title="Open Terminal running rzm tasks start, which hands you to your agent harness"
          onClick={() => requestDesktop({ action: "startTask", item: item.id })}
        >
          Start
        </button>
      ) : null}
      {worktree ? (
        <button
          type="button"
          className="task-button"
          disabled={busy}
          title="Open the worktree in a new Rhizome Desktop window"
          onClick={() => requestDesktop({ action: "openTaskWorktree", path: worktree })}
        >
          Open worktree
        </button>
      ) : null}
      {active ? (
        <button
          type="button"
          className="task-button"
          disabled={busy}
          onClick={() => setSnoozing(true)}
        >
          Snooze…
        </button>
      ) : null}
      {item.state === "due" ? (
        <button
          type="button"
          className="task-button"
          disabled={busy}
          onClick={() => onCommand({ kind: "skip" })}
        >
          Skip
        </button>
      ) : null}
      {item.state === "ready" || item.state === "needs-attention" ? (
        <button
          type="button"
          className="task-button"
          disabled={busy}
          title="Remove the worktree and local branch, then dismiss the item"
          onClick={() => onCommand({ kind: "discard" })}
        >
          Discard
        </button>
      ) : null}
      {active ? (
        <button
          type="button"
          className="task-button"
          disabled={busy}
          onClick={() => onCommand({ kind: "done" })}
        >
          Dismiss notice
        </button>
      ) : null}
    </div>
  );
}

export function TaskItemStrip({
  item,
  checkOnly,
  busy,
  actionError,
  launching,
  onCommand,
}: {
  item: TaskItem;
  checkOnly?: boolean;
  busy: boolean;
  actionError?: string;
  launching: boolean;
  onCommand: (command: ItemCommand) => void;
}) {
  const { label, tone } = itemStatePresentation(item.state);
  const snoozed = item.snoozedUntil && new Date(item.snoozedUntil).getTime() > Date.now();

  return (
    <section className="task-item" aria-label="Inbox item">
      <div className="task-item__line">
        <StatusMark tone={tone} label={label} />
        {snoozed ? (
          <span className="task-item__aside">
            Snoozed until {formatDateTime(item.snoozedUntil)}
          </span>
        ) : null}
        <span className="task-item__summary">{item.summary || item.message || ""}</span>
        <ItemActions
          item={item}
          checkOnly={checkOnly}
          busy={busy || launching}
          onCommand={onCommand}
        />
      </div>
      {launching ? (
        <p className="task-item__note" role="status">
          Starting the run…
        </p>
      ) : null}
      {item.launchError ? (
        <p className="task-inline-error" role="alert">
          The run could not start: {item.launchError}
        </p>
      ) : null}
      {actionError ? (
        <p className="task-inline-error" role="alert">
          {actionError}
        </p>
      ) : null}
      {item.reason ? <p className="task-item__note">{item.reason}</p> : null}
    </section>
  );
}

/** Marks a Test once run, which never counts toward the task's schedule. */
export function TestChip() {
  return (
    <span className="task-test-chip" title="Test once of this checkout's version">
      Test
    </span>
  );
}

const LOCAL_SUMMARIES = {
  new: "Only in this checkout, so it runs only when you test it.",
  differs: "This checkout's definition differs from the primary ref, which scheduled runs use.",
  same: "Matches the primary ref. Test once still uses this checkout's files, including uncommitted changes but not ignored untracked files.",
  invalid: "This checkout's definition does not load.",
} as const;

/**
 * The selected checkout's version of a task and its Test once action. A test
 * captures this checkout's files, uncommitted changes included and ignored
 * untracked files left out, and records its run apart from scheduled history.
 */
export function TaskLocalStrip({
  task,
  blocked,
  launching,
  actionError,
  onTest,
}: {
  task: TaskStatus;
  /** Why Test once is unavailable right now, such as a run in progress. */
  blocked?: string;
  launching: boolean;
  actionError?: string;
  onTest: () => void;
}) {
  const local = task.local;

  if (!local) return null;
  const { label, tone } = localStatePresentation(local.state);
  const invalid = local.state === "invalid";
  const unavailable = invalid ? "Fix the definition before testing it" : blocked;

  return (
    <section className="task-item task-local" aria-label="Local version">
      <div className="task-item__line">
        <StatusMark tone={tone} label={label} />
        <span className="task-item__summary task-local__summary">
          {LOCAL_SUMMARIES[local.state] ?? ""}
          {invalid && task.scheduled ? " Scheduled runs still use the primary ref." : ""}
        </span>
        <code className="task-local__path" title={local.path}>
          {local.path}
        </code>
        <div className="task-actions">
          <button
            type="button"
            className="task-button"
            disabled={Boolean(unavailable) || launching}
            title={
              unavailable ??
              "Run this checkout's version once, including uncommitted changes but not ignored untracked files. Scheduled runs are unaffected."
            }
            onClick={onTest}
          >
            Test once
          </button>
        </div>
      </div>
      {invalid && local.error ? <p className="task-inline-error">{local.error}</p> : null}
      {launching ? (
        <p className="task-item__note" role="status">
          Starting the test…
        </p>
      ) : null}
      {actionError ? (
        <p className="task-inline-error" role="alert">
          The test could not start: {actionError}
        </p>
      ) : null}
    </section>
  );
}

function HistoryRow({
  run,
  selected,
  onSelect,
}: {
  run: TaskRunView;
  selected: boolean;
  onSelect: () => void;
}) {
  const { label, tone } = outcomePresentation(run.outcome);
  const delivery = deliveryPresentation(run);
  const quiet = run.outcome === "not-needed";
  const duration = run.outcome === "running" ? "" : formatDuration(run.startedAt, run.at);

  return (
    <li>
      <button
        type="button"
        className={`task-history__row${quiet ? " is-quiet" : ""}${selected ? " is-selected" : ""}`}
        aria-current={selected ? "true" : undefined}
        onClick={onSelect}
      >
        <span className="task-history__mark">
          <StatusMark tone={tone} label={label} />
          {run.test ? <TestChip /> : null}
        </span>
        <time className="task-history__time" dateTime={run.startedAt || run.at}>
          {formatDateTime(run.startedAt || run.at)}
        </time>
        {!quiet ? (
          <span className="task-history__facts">
            {!run.test && delivery.label && <span>{delivery.label}</span>}
            {duration ? <span>{duration}</span> : null}
            {run.tokens ? <span>{formatTokens(run.tokens)} tok</span> : null}
            {run.changed?.length ? (
              <span>
                {run.changed.length} {run.changed.length === 1 ? "file" : "files"}
              </span>
            ) : null}
          </span>
        ) : null}
      </button>
    </li>
  );
}

export function TaskHeader({
  task,
  modePending,
  onMode,
  onBack,
  onRun,
  runBlocked,
  children,
  fromRuns,
}: {
  task: TaskStatus;
  modePending: boolean;
  onMode: (mode: TaskModeChoice) => void;
  onBack: () => void;
  /** Runs the task now; absent when it has an inbox item, whose Run applies instead. */
  onRun?: () => void;
  /** Why Run now is unavailable right now. */
  runBlocked?: string;
  children?: React.ReactNode;
  fromRuns?: boolean;
}) {
  return (
    <>
      <ViewHeader
        lead={
          <>
            <button type="button" className="view-header__back" onClick={onBack}>
              {fromRuns ? "All runs" : "Tasks"}
            </button>
            <span className="view-header__crumb" aria-hidden="true">
              /
            </span>
          </>
        }
        title={task.name || task.id}
        titleHint={task.name || task.id}
        tools={
          <>
            {onRun ? (
              <HeaderTool
                icon={<PlayIcon />}
                label="Run now"
                disabled={Boolean(runBlocked)}
                title={
                  runBlocked ?? "Run the task's check now, then its work if the check finds any"
                }
                onClick={onRun}
              />
            ) : null}
            {children}
          </>
        }
      />
      <div className="task-head">
        <p>
          <code>{task.id}</code>
          {task.land && <span>{task.land === "pr" ? "Pull request" : "In place"}</span>}
          {task.schedule ? <span>{task.schedule}</span> : null}
          {!task.schedule && task.every ? <span>Every {formatEvery(task.every)}</span> : null}
          {task.scheduled ? (
            <>
              <span>{task.scope === "team" ? "Team clock" : "Personal clock"}</span>
              <span>{nextRunLabel(task)}</span>
            </>
          ) : (
            <span>Not scheduled</span>
          )}
        </p>
        {task.scheduled ? (
          <ModeSelector task={task} pending={modePending} onChange={onMode} />
        ) : null}
      </div>
    </>
  );
}

export function TaskHistory({
  runs,
  loading,
  error,
  selectedID,
  onSelect,
  onRetry,
  task,
}: {
  runs: TaskRunView[];
  loading: boolean;
  error: unknown;
  selectedID?: string;
  onSelect: (id: string) => void;
  onRetry: () => void;
  task: TaskStatus;
}) {
  return (
    <section className="task-history" aria-label="Run history">
      <h3 className="task-history__head">
        History <span>{runs.length || ""}</span>
      </h3>
      {loading ? (
        <div className="task-skeleton" role="status" aria-label="Loading runs">
          <span />
          <span />
          <span />
        </div>
      ) : error ? (
        <p className="task-inline-error" role="alert">
          Could not load runs. {error instanceof Error ? error.message : String(error)}{" "}
          <button type="button" className="task-ghost-button" onClick={onRetry}>
            Retry
          </button>
        </p>
      ) : runs.length === 0 ? (
        <p className="task-empty">
          {task.scheduled
            ? task.blockedBy
              ? `No runs yet. ${nextRunLabel(task)}.`
              : `No runs yet. It runs when next due (${nextRunLabel(task).toLowerCase()})${task.checkOnly ? "" : ", or choose Run now"}.`
            : "No tests yet. Test once runs this checkout's version and records it here."}
        </p>
      ) : (
        <ol className="task-history__list">
          {runs.map((run, index) => (
            <HistoryRow
              key={run.id || `${run.at}-${index}`}
              run={run}
              selected={Boolean(run.id) && run.id === selectedID}
              onSelect={() => run.id && onSelect(run.id)}
            />
          ))}
        </ol>
      )}
    </section>
  );
}
