import type { TaskModeChoice, TaskStatus } from "../../api/tasks";
import type { LeafFact } from "../ledger";
import { StatusMark } from "../StatusMark";
import { ModeSelector } from "./TaskActions";
import {
  formatCadence,
  formatFullDateTime,
  formatTokens,
  localStatePresentation,
  MODE_LABELS,
  nextRunLabel,
  sentenceCase,
} from "./taskFormat";

const LOCAL_SUMMARIES = {
  new: "Only in this checkout, so it runs only when you test it.",
  differs: "This checkout's definition differs from the primary ref, which scheduled runs use.",
  same: "Matches the primary ref. Test once still uses this checkout's files, including uncommitted changes but not ignored untracked files.",
  invalid: "This checkout's definition does not load.",
} as const;

/** What the checkout's own copy of the task means for its runs. */
export function localSummary(task: TaskStatus): string {
  if (!task.local) return "";
  const summary = LOCAL_SUMMARIES[task.local.state] ?? "";

  return task.local.state === "invalid" && task.scheduled
    ? `${summary} Scheduled runs still use the primary ref.`
    : summary;
}

function modeNote(task: TaskStatus): string {
  const mode = MODE_LABELS[task.mode] ?? task.mode;

  return task.modeSource === "override"
    ? "Set here, over the task file's own mode."
    : `The task file sets it to ${mode.toLowerCase()}.`;
}

/** Everything recorded about how a task runs, as the leaf and the task's settings show it. */
export function taskFacts(
  task: TaskStatus,
  { modePending, onMode }: { modePending: boolean; onMode: (mode: TaskModeChoice) => void },
): LeafFact[] {
  const next = task.nextAt || task.nextDue;

  return [
    {
      label: "Mode",
      value: task.scheduled && (
        <div className="task-mode">
          <ModeSelector task={task} pending={modePending} onChange={onMode} />
          <span className="rz-leaf-item-detail">{modeNote(task)}</span>
        </div>
      ),
    },
    {
      label: "Schedule",
      value: (
        <>
          {(task.schedule || task.every) && sentenceCase(formatCadence(task))}
          <div className="rz-leaf-item-detail">
            {task.scheduled
              ? task.scope === "team"
                ? "Team clock: a teammate's merged run counts too."
                : "Your own clock."
              : "Not scheduled until it reaches the primary ref."}
          </div>
        </>
      ),
    },
    {
      label: "Next run",
      value: task.scheduled && (
        <>
          {nextRunLabel(task)}
          {next && !task.blockedBy && (
            <span className="task-aside">{formatFullDateTime(next)}</span>
          )}
        </>
      ),
    },
    {
      label: "Delivery",
      value: task.land && (
        <>
          {task.land === "pr" ? "Pull request" : "Commits in place"}
          {task.writes && task.writes.length > 0 && (
            <ul className="task-paths">
              {task.writes.map((pattern) => (
                <li key={pattern}>
                  <code>{pattern}</code>
                </li>
              ))}
            </ul>
          )}
        </>
      ),
    },
    {
      label: "This checkout",
      value: task.local && (
        <div role="group" aria-label="Local version">
          <StatusMark {...localStatePresentation(task.local.state)} />
          <div className="rz-leaf-item-detail">{localSummary(task)}</div>
          {task.local.state === "invalid" && task.local.error && (
            <p className="rz-failure">{task.local.error}</p>
          )}
          <code>{task.local.path}</code>
        </div>
      ),
    },
    {
      label: "Tokens",
      value: task.tokensLast30Days ? (
        <>
          {formatTokens(task.tokensLast30Days)}
          <span className="task-aside">in the last 30 days</span>
        </>
      ) : null,
    },
  ];
}
