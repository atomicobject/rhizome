import { ArrowUpRight, FlaskConical, MessageSquare } from "lucide-react";
import type { ReactNode } from "react";

import type {
  TaskItem,
  TaskModeChoice,
  TasksLiveState,
  TasksReport,
  TaskStatus,
} from "../../api/tasks";
import { HeaderTool, ViewHeader } from "../ConfiguredViewHeader";
import {
  Band,
  Empty,
  Flag,
  Leaf,
  LeafAction,
  LeafItem,
  Ledger,
  Mark,
  Row,
  Section,
  sectionStatus,
  useLedgerSelection,
} from "../ledger";
import { StatusIcon } from "../StatusMark";
import { type ActionState, ItemActions, type ItemCommand, TaskMark } from "./TaskActions";
import { taskFacts } from "./TaskFacts";
import { PauseIcon, PlayIcon } from "./TaskIcons";
import {
  announcedPurpose,
  announcementFor,
  LooseItems,
  sharedBlocker,
  TaskProblem,
  TasksAnswer,
  TasksNotices,
} from "./TasksNotices";
import { navigateTasks, openTasks, tasksHref } from "./tasksRoute";
import { TasksTabs } from "./TasksTabs";
import {
  formatAgo,
  formatCadence,
  formatDateTime,
  formatRunAge,
  localStatePresentation,
  MODE_LABELS,
  nextRunLabel,
  runHeadline,
  runPresentation,
  sentenceCase,
  shortCommit,
  taskNeedsAttention,
  taskState,
} from "./taskFormat";
import { useTaskRuns } from "./useTasksData";

/** Where tasks are read from, in the title's info tip: diagnostics, not the page's message. */
function SourceDetails({ report }: { report: TasksReport }) {
  if (!report.ref && !report.fetchedAt) return null;

  return (
    <dl>
      {report.ref && (
        <>
          <dt>Primary ref</dt>
          <dd>
            <code>{report.ref}</code>
          </dd>
        </>
      )}
      {report.tokenCap && (
        <>
          <dt>Daily tokens</dt>
          <dd>
            {report.tokenCap.used.toLocaleString()} of {report.tokenCap.cap.toLocaleString()}
          </dd>
        </>
      )}
      {report.commit && (
        <>
          <dt>Commit</dt>
          <dd>
            <code title={report.commit}>{shortCommit(report.commit)}</code>
          </dd>
        </>
      )}
      {report.fetchedAt && (
        <>
          <dt>Fetched</dt>
          <dd>{formatAgo(report.fetchedAt)}</dd>
        </>
      )}
    </dl>
  );
}

const BANDS = ["Needs you", "Running", "Scheduled", "Off", "Only in this checkout"] as const;

function bandOf(task: TaskStatus, running?: string): (typeof BANDS)[number] {
  if (running === task.id || task.item?.state === "running") return "Running";

  if (taskNeedsAttention(task)) return "Needs you";

  if (!task.scheduled) return "Only in this checkout";

  return task.mode === "off" ? "Off" : "Scheduled";
}

const dueAt = (task: TaskStatus) =>
  task.due ? 0 : new Date(task.nextAt || task.nextDue || 8.64e15).getTime();

/** Tasks in the order a person reads them: what waits for them, what runs, then what is next. */
export function groupTasks(tasks: TaskStatus[], running?: string) {
  return BANDS.flatMap((title) => {
    const band = tasks
      .filter((task) => bandOf(task, running) === title)
      .sort((a, b) =>
        title === "Scheduled"
          ? dueAt(a) - dueAt(b)
          : (taskState(b).at ?? "").localeCompare(taskState(a).at ?? ""),
      );

    return band.length ? [{ title, tasks: band }] : [];
  });
}

export const TASK_COLUMNS = [
  { label: "Task" },
  { label: "Status", width: "minmax(176px, 0.55fr)" },
  { label: "Frequency", width: "minmax(110px, 0.45fr)", narrow: "hide" as const },
  { label: "Next", width: "92px", align: "end" as const },
];

/** When a task runs next, unless its status, its band, or the notice above says why it does not. */
function nextCell(task: TaskStatus): string {
  if (!task.scheduled) return "Not scheduled";

  return task.mode === "off" || task.blockedBy || task.item?.state === "due"
    ? ""
    : nextRunLabel(task);
}

/** One task: its name, its state, when it runs, and, where it needs someone, why. */
export function TaskRow({
  task,
  needsYou,
  isNew,
}: {
  task: TaskStatus;
  needsYou: boolean;
  isNew: boolean;
}) {
  const state = taskState(task);

  // The band says a task is only here, and the status says one does not load.
  const local = task.local?.state === "differs" && localStatePresentation("differs").label;

  const age = state.at ? formatRunAge(state.at) : "";

  return (
    <Row
      id={task.id}
      href={tasksHref({ task: task.id })}
      onOpen={(options) => openTasks({ task: task.id }, options)}
      mark={
        needsYou && state.tone !== "risk" && state.tone !== "warning" ? (
          <Mark fill="solid" label={state.label} />
        ) : (
          <TaskMark {...state} />
        )
      }
      title={
        <>
          {task.name || task.id}
          {isNew && <span className="task-tag">New</span>}
          {local && <span className="task-tag">{local}</span>}
        </>
      }
      detail={needsYou ? task.item?.summary || task.item?.message || task.item?.reason : undefined}
    >
      <>
        {state.tone === "risk" ? (
          <Flag tone="risk" label={state.label}>
            {state.label}
          </Flag>
        ) : (
          state.label
        )}
        {age && <span className="task-age">{age}</span>}
      </>
      <span title={task.schedule}>{sentenceCase(formatCadence(task))}</span>
      {nextCell(task)}
    </Row>
  );
}

function RecentRuns({ task }: { task: TaskStatus }) {
  const query = useTaskRuns(task.id);
  const runs = query.data ?? [];

  return (
    <Section
      title="Recent runs"
      count={runs.length || undefined}
      status={sectionStatus(query)}
      what="runs"
      empty={runs.length === 0 && (task.scheduled ? "No runs yet." : "No tests yet.")}
    >
      <ul>
        {runs.slice(0, 5).map((run, index) => (
          <LeafItem
            key={run.id ?? index}
            mark={<StatusIcon tone={runPresentation(run).tone} />}
            note={formatDateTime(run.startedAt || run.at)}
          >
            {run.id ? (
              <a
                href={tasksHref({ task: task.id, run: run.id })}
                onClick={(event) => {
                  if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
                  event.preventDefault();
                  navigateTasks({ task: task.id, run: run.id });
                }}
              >
                {sentenceCase(runHeadline(run))}
              </a>
            ) : (
              sentenceCase(runHeadline(run))
            )}
          </LeafItem>
        ))}
      </ul>
    </Section>
  );
}

export type TaskActionsProps = {
  state: ActionState;
  onMode: (task: string, mode: TaskModeChoice) => void;
  onItem: (item: TaskItem, command: ItemCommand) => void;
  onRun: (task: string) => void;
  onTest: (task: string) => void;
  /** Why a run or a test cannot start now, such as another run in progress. */
  busy?: string;
};

/** Lines under a task's title that answer its last action: on its way, refused, or failed. */
export function TaskProgress({ task, actions }: { task: TaskStatus; actions: TaskActionsProps }) {
  const { error, launching } = actions.state;
  const mine = launching?.task === task.id;

  return (
    <>
      {mine && (
        <p className="rz-quiet" role="status">
          {launching.test ? "Starting the test…" : "Starting the run…"}
        </p>
      )}
      {task.item?.launchError && (
        <TaskProblem>The run could not start: {task.item.launchError}</TaskProblem>
      )}
      {error?.scope === `mode:${task.id}` && (
        <TaskProblem>Could not change the mode: {error.text}</TaskProblem>
      )}
      {error?.scope === `run:${task.id}` && (
        <TaskProblem>Could not run the task: {error.text}</TaskProblem>
      )}
      {error?.scope === `test:${task.id}` && (
        <TaskProblem>The test could not start: {error.text}</TaskProblem>
      )}
      {error && error.scope === task.item?.id && <TaskProblem>{error.text}</TaskProblem>}
    </>
  );
}

export function testBlocked(task: TaskStatus, busy?: string) {
  if (task.local?.state === "invalid") return "Fix the definition before testing it";

  return busy;
}

export const TEST_HINT =
  "Run this checkout's version once, including uncommitted changes but not ignored untracked files. Scheduled runs are unaffected.";

function TaskLeaf({
  task,
  announcement,
  actions,
}: {
  task: TaskStatus;
  announcement?: TaskItem;
  actions: TaskActionsProps;
}) {
  const state = taskState(task);
  const item = task.item;
  const open = item && item.state !== "done" && item.state !== "dismissed" ? item : undefined;
  const snoozed = open?.snoozedUntil && new Date(open.snoozedUntil).getTime() > Date.now();
  const purpose = announcement ? announcedPurpose(announcement) : "";
  const launching = actions.state.launching?.task === task.id;
  const target = { task: task.id };

  const lead =
    open?.summary ||
    open?.message ||
    (announcement &&
      `Runs ${formatCadence(task)} in ${(MODE_LABELS[task.mode] ?? task.mode).toLowerCase()} mode. ${purpose}`);

  return (
    <Leaf
      kind={
        <>
          <StatusIcon tone={state.tone} /> {state.label} <code>{task.id}</code>
        </>
      }
      aside={snoozed ? `Snoozed until ${formatDateTime(open.snoozedUntil)}` : undefined}
      title={task.name || task.id}
      lead={
        <>
          {lead && <p>{lead}</p>}
          {open?.reason && <p className="task-reason">{sentenceCase(open.reason)}.</p>}
          <TaskProgress task={task} actions={actions} />
          {announcement && actions.state.error?.scope === announcement.id && (
            <TaskProblem>{actions.state.error.text}</TaskProblem>
          )}
        </>
      }
      facts={taskFacts(task, {
        modePending: actions.state.pending === "mode",
        onMode: (mode) => actions.onMode(task.id, mode),
      })}
      actions={
        <>
          <LeafAction
            icon={<ArrowUpRight />}
            shortcut="Enter"
            href={tasksHref(target)}
            onOpen={(options) => openTasks(target, options)}
          >
            Open
          </LeafAction>
          {open && task.scheduled ? (
            <ItemActions
              key={open.id}
              brief
              item={open}
              checkOnly={task.checkOnly}
              busy={actions.state.pending === "item" || launching}
              onCommand={(command) => actions.onItem(open, command)}
            />
          ) : (
            task.scheduled &&
            !task.checkOnly && (
              <LeafAction
                icon={<PlayIcon />}
                shortcut="R"
                disabled={Boolean(actions.busy) || launching}
                title={
                  actions.busy ?? "Run the task's check now, then its work if the check finds any"
                }
                onClick={() => actions.onRun(task.id)}
              >
                Run now
              </LeafAction>
            )
          )}
          {task.local && task.local.state !== "same" && (
            <LeafAction
              icon={<FlaskConical />}
              shortcut="T"
              disabled={Boolean(testBlocked(task, actions.busy)) || launching}
              title={testBlocked(task, actions.busy) ?? TEST_HINT}
              onClick={() => actions.onTest(task.id)}
            >
              Test once
            </LeafAction>
          )}
          {announcement && (
            <LeafAction onClick={() => actions.onItem(announcement, { kind: "done" })}>
              Dismiss
            </LeafAction>
          )}
          <LeafAction
            end
            icon={<MessageSquare />}
            shortcut="A"
            title="Ask about this task in its private conversation"
            href={tasksHref({ ...target, view: "conversation" })}
            onOpen={(options) => openTasks({ ...target, view: "conversation" }, options)}
          >
            Ask
          </LeafAction>
        </>
      }
    >
      <RecentRuns task={task} />
    </Leaf>
  );
}

/** The rows of `bands`, as the overview and the page of an unknown task show them. `note` says what holds every scheduled task back. */
export function taskBands(
  bands: ReturnType<typeof groupTasks>,
  { items = [], note = "" }: { items?: TaskItem[]; note?: string } = {},
) {
  return bands.map(({ title, tasks }) => [
    <Band
      key={title}
      title={title}
      count={tasks.length}
      note={title === "Scheduled" ? note : undefined}
    />,
    ...tasks.map((task) => (
      <TaskRow
        key={task.id}
        task={task}
        needsYou={title === "Needs you"}
        isNew={Boolean(announcementFor(task.id, items))}
      />
    )),
  ]);
}

export function TasksOverview({
  report,
  live,
  open,
  actions,
  looseItems,
  newTask,
  onRefresh,
  onTogglePause,
  onRunHere,
}: {
  report: TasksReport;
  live?: TasksLiveState;
  open?: string;
  actions: TaskActionsProps;
  /** Notices of tasks that are not listed, or no longer registered. */
  looseItems: TaskItem[];
  newTask: ReactNode;
  onRefresh: () => void;
  onTogglePause: () => void;
  onRunHere: (runHere: boolean) => void;
}) {
  const { error, pending } = actions.state;
  const items = live?.items ?? [];
  const bands = groupTasks(report.tasks, live?.stale ? undefined : live?.running?.task);

  const selection = useLedgerSelection({
    ids: bands.flatMap((band) => band.tasks.map((task) => task.id)),
    value: open ?? null,
    onChange: (id, options) => navigateTasks({ open: id ?? undefined }, options),
  });

  const task = report.tasks.find((candidate) => candidate.id === selection.selected);

  return (
    <>
      <ViewHeader
        title="Tasks"
        count={report.tasks.length || undefined}
        about={<SourceDetails report={report} />}
        tabs={<TasksTabs active="tasks" />}
        tools={
          <>
            {report.runHere !== undefined && (
              <label
                className="view-header__tool task-run-here"
                title="Scheduled tasks run on a machine only while Rhizome Desktop runs there with this on"
              >
                <input
                  type="checkbox"
                  aria-label="Run tasks on this machine"
                  checked={report.runHere}
                  disabled={pending === "machine"}
                  onChange={(event) => onRunHere(event.target.checked)}
                />
                <span className="task-run-here__long">Run tasks on this machine</span>
                <span className="task-run-here__short">Run here</span>
              </label>
            )}
            <HeaderTool
              icon={report.paused ? <PlayIcon /> : <PauseIcon />}
              label={report.paused ? "Resume all" : "Pause all"}
              disabled={pending === "pause"}
              aria-pressed={report.paused}
              title={
                report.paused
                  ? "Resume background work for every task"
                  : "Pause background work for every task"
              }
              onClick={onTogglePause}
            />
            {newTask}
          </>
        }
      />
      <Ledger
        label="Tasks"
        columns={report.tasks.length ? TASK_COLUMNS : [{ label: "" }]}
        selection={selection}
        answer={
          <>
            {(error?.scope === "pause" || error?.scope === "machine") && (
              <TaskProblem>
                {error.scope === "pause"
                  ? "Could not change pausing: "
                  : "Could not change where tasks run: "}
                {error.text}
              </TaskProblem>
            )}
            <TasksNotices report={report} onRefresh={onRefresh} />
            <LooseItems
              items={looseItems}
              error={error}
              onDismiss={(item) => actions.onItem(item, { kind: "done" })}
              onDiscard={(item) => actions.onItem(item, { kind: "discard" })}
            />
            <TasksAnswer
              report={report}
              needs={bands.find((band) => band.title === "Needs you")?.tasks.length ?? 0}
            />
          </>
        }
        partial={
          report.problems?.length ? (
            <>
              {report.problems.length === 1
                ? "1 task file did not load: "
                : `${report.problems.length} task files did not load: `}
              {report.problems.map(({ path, message }) => `${path}, ${message}`).join("; ")}
            </>
          ) : undefined
        }
        leaf={
          task && (
            <TaskLeaf
              task={task}
              announcement={announcementFor(task.id, items)}
              actions={actions}
            />
          )
        }
      >
        {report.tasks.length === 0 ? (
          <Empty title="No tasks are registered">
            A task is a YAML file in <code>.rhizome/tasks/</code>. Rhizome schedules it once the
            file reaches the primary ref
            {report.ref && (
              <>
                {" "}
                (<code>{report.ref}</code>)
              </>
            )}
            . A task added in this checkout appears here to test before it is merged. Choose New
            task to draft one with your agent.
          </Empty>
        ) : (
          taskBands(bands, { items, note: sharedBlocker(report) })
        )}
      </Ledger>
    </>
  );
}
