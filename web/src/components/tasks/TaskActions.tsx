import { AlarmClock, Check, FolderGit2, SkipForward, Terminal, Trash2 } from "lucide-react";
import { useState } from "react";

import type { TaskItem, TaskItemAction, TaskModeChoice, TaskStatus } from "../../api/tasks";
import { inDesktop, requestDesktop } from "../desktopHost";
import { LeafAction } from "../ledger";
import { StatusIcon } from "../StatusMark";
import { PlayIcon } from "./TaskIcons";
import { MODE_LABELS, type StatusPresentation } from "./taskFormat";

const MODE_CHOICES: TaskModeChoice[] = ["default", "auto", "notify", "off"];

const SNOOZES = [
  ["1 hour", 60 * 60_000],
  ["1 day", 24 * 60 * 60_000],
  ["1 week", 7 * 24 * 60 * 60_000],
] as const;

export type ItemCommand = { kind: "run" } | { kind: TaskItemAction; until?: string };

/** What the page's launches and failures need beside the control that caused them. */
export type ActionState = {
  /** Which action is on its way: an item's, a mode change, a launch. */
  pending: "" | "item" | "mode" | "pause" | "run" | "test" | "machine";
  /** The last failure and what it names: an item ID, "pause", or "run:<task>", "test:", or "mode:". */
  error: { scope: string; text: string } | null;
  /** An item, or a task's first run or test, that has been asked for and not yet seen. */
  launching: { task: string; item?: string; test?: boolean } | null;
};

/** A status in the mark column: the drawing, with its name for a pointer or a screen reader. */
export function TaskMark({ tone, label }: StatusPresentation) {
  return (
    <span className="rz-mark" title={label}>
      <StatusIcon tone={tone} />
      <span className="sr-only">{label}</span>
    </span>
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

export function ModeSelector({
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
          {mode === "default" ? "Default" : mode === "notify" ? "Notify" : MODE_LABELS[mode]}
        </button>
      ))}
    </div>
  );
}

/**
 * What the state of an open item allows. `brief` leaves the rarer actions,
 * such as throwing its worktree away, to the task's page.
 */
export function ItemActions({
  item,
  checkOnly,
  busy,
  brief = false,
  onCommand,
}: {
  item: TaskItem;
  checkOnly?: boolean;
  busy: boolean;
  brief?: boolean;
  onCommand: (command: ItemCommand) => void;
}) {
  const [snoozing, setSnoozing] = useState(false);
  // Run and Start need the task's prompt.
  const task = item.kind === "task" && !checkOnly;
  const canRun = task && (item.state === "due" || item.state === "needs-attention");
  const active = item.state !== "done" && item.state !== "dismissed";
  // Rhizome Desktop only; a browser shows the worktree path to copy instead.
  const desktop = inDesktop() && !brief;
  const finished = item.state === "ready" || item.state === "needs-attention";
  const worktree = desktop && finished ? item.worktree : undefined;

  if (snoozing) {
    return (
      <span role="group" aria-label="Snooze for" className="leaf-choice">
        <span>Snooze for</span>
        {SNOOZES.map(([label, ms]) => (
          <LeafAction
            key={label}
            disabled={busy}
            onClick={() => {
              setSnoozing(false);
              onCommand({ kind: "snooze", until: new Date(Date.now() + ms).toISOString() });
            }}
          >
            {label}
          </LeafAction>
        ))}
        <LeafAction onClick={() => setSnoozing(false)}>Cancel</LeafAction>
      </span>
    );
  }

  return (
    <>
      {canRun && (
        <LeafAction
          icon={<PlayIcon />}
          shortcut="R"
          disabled={busy}
          onClick={() => onCommand({ kind: "run" })}
        >
          Run
        </LeafAction>
      )}
      {desktop && canRun && (
        <LeafAction
          icon={<Terminal />}
          disabled={busy}
          title="Open Terminal running rzm tasks start, which hands you to your agent harness"
          onClick={() => requestDesktop({ action: "startTask", item: item.id })}
        >
          Start
        </LeafAction>
      )}
      {worktree && (
        <LeafAction
          icon={<FolderGit2 />}
          disabled={busy}
          title="Open the worktree in a new Rhizome Desktop window"
          onClick={() => requestDesktop({ action: "openTaskWorktree", path: worktree })}
        >
          Open worktree
        </LeafAction>
      )}
      {active && (
        <LeafAction icon={<AlarmClock />} disabled={busy} onClick={() => setSnoozing(true)}>
          Snooze…
        </LeafAction>
      )}
      {item.state === "due" && !brief && (
        <LeafAction
          icon={<SkipForward />}
          disabled={busy}
          onClick={() => onCommand({ kind: "skip" })}
        >
          Skip
        </LeafAction>
      )}
      {finished && !brief && (
        <LeafAction
          icon={<Trash2 />}
          disabled={busy}
          title="Remove the worktree and local branch, then dismiss the item"
          onClick={() => onCommand({ kind: "discard" })}
        >
          Discard
        </LeafAction>
      )}
      {active && !(brief && item.state === "due") && (
        <LeafAction icon={<Check />} disabled={busy} onClick={() => onCommand({ kind: "done" })}>
          Dismiss notice
        </LeafAction>
      )}
    </>
  );
}
