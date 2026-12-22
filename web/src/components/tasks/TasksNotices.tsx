import type { ReactNode } from "react";

import type { TaskItem, TasksReport } from "../../api/tasks";
import { Answer } from "../ledger";
import { StatusIcon, type StatusTone } from "../StatusMark";
import { formatDateTime, formatRelative, nextRunLabel, sentenceCase } from "./taskFormat";

/** One condition above the list: its mark, a bold verdict, the fact behind it, and what to do. */
export function TaskNotice({
  tone,
  verdict,
  alert = false,
  children,
  after,
}: {
  tone: StatusTone;
  verdict: string;
  alert?: boolean;
  children?: ReactNode;
  after?: ReactNode;
}) {
  return (
    <div role={alert ? "alert" : "status"}>
      <Answer verdict={verdict} mark={<StatusIcon tone={tone} />} after={after}>
        {children}
      </Answer>
    </div>
  );
}

/** A failed action or launch, in the same column. */
export function TaskProblem({ children }: { children: ReactNode }) {
  return (
    <p className="rz-failure task-problem" role="alert">
      {children}
    </p>
  );
}

function TextButton({ onClick, children }: { onClick?: () => void; children: ReactNode }) {
  return (
    <button type="button" className="rz-text-button" onClick={onClick}>
      {children}
    </button>
  );
}

/** Conditions of the whole repository that stop or limit runs, each said once. */
export function TasksNotices({
  report,
  brief = false,
  onRefresh,
  onResume,
}: {
  report: TasksReport;
  /** Only the conditions that stop runs, as on a task's page. */
  brief?: boolean;
  onRefresh?: () => void;
  /** Given where the header has no Resume all of its own. */
  onResume?: () => void;
}) {
  return (
    <>
      {report.untrusted && (
        // The reason already says what to run; it starts lowercase.
        <TaskNotice tone="risk" verdict="Not trusted." alert>
          {sentenceCase(report.untrusted)}
        </TaskNotice>
      )}
      {report.refError && (
        <TaskNotice tone="risk" verdict="Primary ref unavailable." alert>
          No task runs until the primary ref resolves. {report.refError}
        </TaskNotice>
      )}
      {report.runHere && report.tasks.some((task) => task.blockedBy === "no-host") && (
        <TaskNotice tone="warning" verdict="Desktop isn't running tasks here.">
          Scheduled runs pause while Desktop is disconnected.{" "}
          <TextButton onClick={onRefresh}>Check connection</TextButton>
        </TaskNotice>
      )}
      {report.paused && (
        <TaskNotice
          tone="muted"
          verdict={
            report.pausedUntil
              ? `Background work is paused until ${formatDateTime(report.pausedUntil)}.`
              : "Background work is paused."
          }
        >
          {!report.pausedUntil && "Due tasks wait until you resume."}{" "}
          {onResume && <TextButton onClick={onResume}>Resume all</TextButton>}
        </TaskNotice>
      )}
      {report.lastPassError && !brief && (
        <TaskNotice tone="warning" verdict="The last pass failed.">
          {sentenceCase(report.lastPassError.message)}, {formatRelative(report.lastPassError.at)}.
        </TaskNotice>
      )}
      {report.mergeWarning && !brief && (
        <TaskNotice tone="info" verdict="Merge setting.">
          {report.mergeWarning}
        </TaskNotice>
      )}
    </>
  );
}

/** When work next happens, unless a notice already says why it does not. */
function scheduleSentence(report: TasksReport): string {
  if (report.untrusted || report.refError || report.paused) return "";

  if (report.runHere === false) return "Scheduled tasks do not run on this machine.";
  const eligible = report.tasks.filter((task) => task.scheduled && !task.blockedBy);

  if (eligible.some((task) => task.due)) return "A task is due now.";

  const next = eligible
    .flatMap((task) => task.nextAt || task.nextDue || [])
    .sort((a, b) => new Date(a).getTime() - new Date(b).getTime())[0];

  return next ? `Next run ${formatRelative(next)}.` : "";
}

/** The page's answer: how many tasks need the reader, what failed, and when work next runs. */
export function TasksAnswer({ report, needs }: { report: TasksReport; needs: number }) {
  if (!report.tasks.length) return null;
  const failed = report.tasks.filter((task) => task.lastRun?.outcome === "failed").length;

  return (
    <Answer
      verdict={
        needs ? `${needs} ${needs === 1 ? "task needs" : "tasks need"} you.` : "Nothing needs you."
      }
    >
      {[failed && `${failed} failed ${failed === 1 ? "run" : "runs"}.`, scheduleSentence(report)]
        .filter(Boolean)
        .join(" ")}
    </Answer>
  );
}

// The runner writes 'New task "Name" runs every 7d in notify mode. <purpose>',
// or 'runs weekdays at 05:00 in ...' for a schedule.
const ANNOUNCEMENT_PREFIX = /^New task ".*?" runs .+? in \S+ mode\.\s*/;

export const itemText = (item: TaskItem) => item.summary || item.reason || item.message || "";

export const announcedPurpose = (item: TaskItem) => itemText(item).replace(ANNOUNCEMENT_PREFIX, "");

/** A new task's notice belongs on its row when the row exists and the notice has the runner's shape. */
export const announcementFor = (task: string, items: TaskItem[]) =>
  items.find(
    (item) =>
      item.kind === "announcement" &&
      item.task === task &&
      ANNOUNCEMENT_PREFIX.test(itemText(item)),
  );

/** Notices with no row to sit on: a new task that is not listed, and work a removed task left. */
export function LooseItems({
  items,
  error,
  onDismiss,
  onDiscard,
}: {
  items: TaskItem[];
  error: { scope: string; text: string } | null;
  onDismiss: (item: TaskItem) => void;
  onDiscard: (item: TaskItem) => void;
}) {
  return items.map((item) => {
    const announced = item.kind === "announcement";

    return (
      <TaskNotice
        key={item.id}
        tone={announced ? "info" : "warning"}
        verdict={announced ? "New task." : `Removed task ${item.task}.`}
        after={error?.scope === item.id && <TaskProblem>{error.text}</TaskProblem>}
      >
        {announced ? itemText(item).replace(/^New task /, "") : itemText(item)}{" "}
        {!announced && item.worktree && (
          <>
            <TextButton onClick={() => onDiscard(item)}>Discard</TextButton>{" "}
          </>
        )}
        <TextButton onClick={() => onDismiss(item)}>
          {announced ? "Dismiss" : "Dismiss notice"}
        </TextButton>
      </TaskNotice>
    );
  });
}

/** What holds every scheduled task back, when one thing holds them all. */
export function sharedBlocker(report: TasksReport): string {
  const [first, ...others] = report.tasks.filter((task) => task.scheduled);

  return first?.blockedBy &&
    ["no-host", "not-run-here"].includes(first.blockedBy) &&
    others.every((task) => task.blockedBy === first.blockedBy)
    ? nextRunLabel(first)
    : "";
}
