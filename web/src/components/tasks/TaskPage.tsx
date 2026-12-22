import { FlaskConical, MessageSquare } from "lucide-react";
import { type ReactNode, useEffect, useState } from "react";

import type {
  TaskItem,
  TaskRunView,
  TasksLiveState,
  TasksReport,
  TaskStatus,
} from "../../api/tasks";
import { HeaderTool, ViewHeader } from "../ConfiguredViewHeader";
import { HeaderTabs } from "../HeaderTabs";
import {
  Answer,
  Band,
  Empty,
  Leaf,
  LeafAction,
  Ledger,
  type LedgerSelection,
  Row,
  sectionStatus,
  useLedgerSelection,
} from "../ledger";
import { StatusIcon } from "../StatusMark";
import { ItemActions, TaskMark } from "./TaskActions";
import { TaskConversation, useTaskChat } from "./TaskConversation";
import { localSummary, taskFacts } from "./TaskFacts";
import { PlayIcon } from "./TaskIcons";
import { TaskRunLeaf } from "./TaskRunView";
import { byPeriod, runKey, RunResult, RunTitle } from "./TasksAllRuns";
import { TaskNotice, TaskProblem, TasksNotices } from "./TasksNotices";
import {
  groupTasks,
  TASK_COLUMNS,
  type TaskActionsProps,
  taskBands,
  TaskProgress,
  TEST_HINT,
  testBlocked,
} from "./TasksOverview";
import { navigateTasks, openTasks, tasksHref, type TasksLocation } from "./tasksRoute";
import {
  formatCadence,
  formatDateTime,
  formatDuration,
  formatRunAge,
  itemStatePresentation,
  localStatePresentation,
  nextRunLabel,
  runPresentation,
  sentenceCase,
  taskState,
} from "./taskFormat";
import { useTaskRuns } from "./useTasksData";

function openItems(task: TaskStatus, state?: TasksLiveState): TaskItem[] {
  return (state?.items ?? []).filter(
    (item) =>
      item.task === task.id &&
      item.kind === "task" &&
      item.state !== "done" &&
      item.state !== "dismissed",
  );
}

/** The task's open item, preferring live state, which carries launch errors. */
export function currentItem(task: TaskStatus, state?: TasksLiveState): TaskItem | undefined {
  if (!state) return task.item;

  const open = openItems(task, state);

  return open.find((item) => item.state !== "needs-attention") ?? open[0];
}

function withRunning(runs: TaskRunView[], task: string, state?: TasksLiveState): TaskRunView[] {
  const running = state?.running;

  if (!running?.id || running.task !== task) return runs;
  const outcome = state?.stale ? "interrupted" : "running";

  // The runs endpoint lists the run in progress too, with no outcome yet.
  if (runs.some((run) => run.id === running.id))
    return runs.map((run) => (run.id === running.id && !run.outcome ? { ...run, outcome } : run));

  return [
    { ...running, outcome, hasTranscript: running.stage === "agent", hasCheckLog: true },
    ...runs,
  ];
}

/** The run a task's page opens with: the latest that did work, before a test or an idle check. */
function firstRun(runs: TaskRunView[], scheduled: boolean): TaskRunView | undefined {
  const latest = (list: TaskRunView[]) =>
    list.find((run) => run.id && run.outcome !== "not-needed") ?? list.find((run) => run.id);

  return latest(scheduled ? runs.filter((run) => !run.test) : runs) ?? latest(runs);
}

/** The way back to the list a task or a run was opened from. */
function BackTo({ runs }: { runs: boolean }) {
  return (
    <>
      <button
        type="button"
        className="view-header__back"
        onClick={() => navigateTasks({ allRuns: runs })}
      >
        {runs ? "All runs" : "Tasks"}
      </button>
      <span className="view-header__crumb" aria-hidden="true">
        /
      </span>
    </>
  );
}

const COLUMNS = [
  { label: "What it did" },
  { label: "Result", width: "minmax(98px, 0.4fr)", narrow: "hide" as const },
  { label: "Took", width: "64px", align: "end" as const, narrow: "hide" as const },
  { label: "Started", width: "116px", align: "end" as const },
];

/** The open run, on the URL once chosen. It stays open while newer runs arrive. */
function useRunSelection({
  task,
  runs,
  location,
  first,
  fromRuns,
}: {
  task: string;
  runs: TaskRunView[];
  location: TasksLocation;
  first?: string;
  fromRuns: boolean;
}) {
  const keys = runs.map(runKey);

  return useLedgerSelection({
    // A run named by the URL opens even where the list does not have it.
    ids: location.run && !keys.includes(location.run) ? [location.run, ...keys] : keys,
    first,
    value: location.run ?? null,
    onChange: (key, options) => {
      const run = key === null ? undefined : runs.find((candidate) => runKey(candidate) === key);

      // An old record without an ID has no address, so only this page holds the choice.
      if (key === null || run?.id)
        navigateTasks(
          { task, run: run?.id, view: location.view },
          { ...options, from: fromRuns ? "runs" : undefined },
        );
    },
  });
}

/** A task's runs by period, with the open one on the leaf. */
function Runs({
  task,
  runs,
  query,
  selection,
  live,
  answer,
  empty,
  fromRuns,
}: {
  task: string;
  runs: TaskRunView[];
  query: ReturnType<typeof useTaskRuns>;
  selection: LedgerSelection;
  live?: TasksLiveState;
  answer?: ReactNode;
  empty: { title: string; text: string };
  fromRuns: boolean;
}) {
  const from = fromRuns ? ("runs" as const) : undefined;
  const record = runs.find((run) => runKey(run) === selection.selected);
  const runID = record ? record.id : selection.selected;
  const running = runID !== undefined && live?.running?.id === runID;
  const ask: TasksLocation = { task, run: runID, view: "conversation" };

  return (
    <Ledger
      label="Run history"
      what="runs"
      columns={COLUMNS}
      status={sectionStatus(query)}
      selection={selection}
      answer={answer}
      leaf={
        selection.selected && (
          <TaskRunLeaf
            key={selection.selected}
            runID={runID}
            record={record}
            live={running && !live?.stale}
            interrupted={running && Boolean(live?.stale)}
            actions={
              <LeafAction
                end
                icon={<MessageSquare />}
                shortcut="A"
                title="Ask about this run in the task's private conversation"
                href={tasksHref(ask)}
                onOpen={(options) => openTasks(ask, options, { from })}
              >
                Ask
              </LeafAction>
            }
          />
        )
      }
    >
      {runs.length === 0 && <Empty title={empty.title}>{empty.text}</Empty>}
      {byPeriod(runs).map((band) => [
        <Band key={band.period} title={band.period} count={band.runs.length} />,
        ...band.runs.map(({ run, time }) => (
          <Row
            key={runKey(run)}
            id={runKey(run)}
            mark={<TaskMark {...runPresentation(run)} />}
            title={<RunTitle run={run} />}
            href={tasksHref({ task, run: run.id })}
          >
            <RunResult run={run} />
            {run.outcome && run.outcome !== "running" ? formatDuration(run.startedAt, run.at) : ""}
            <time dateTime={run.startedAt || run.at}>{time}</time>
          </Row>
        )),
      ])}
    </Ledger>
  );
}

/** The task's open work: what it waits for, and everything that can be done about it. */
function OpenItem({
  task,
  item,
  actions,
}: {
  task: TaskStatus;
  item: TaskItem;
  actions: TaskActionsProps;
}) {
  const { label, tone } = itemStatePresentation(item.state);
  const snoozed = item.snoozedUntil && new Date(item.snoozedUntil).getTime() > Date.now();
  const { pending, launching } = actions.state;

  return (
    <section aria-label="Inbox item">
      <Answer
        verdict={`${label}.`}
        mark={<StatusIcon tone={tone} />}
        after={
          <>
            {snoozed && (
              <p className="rz-quiet">Snoozed until {formatDateTime(item.snoozedUntil)}.</p>
            )}
            {item.reason && <p className="task-reason">{sentenceCase(item.reason)}</p>}
            <TaskProgress task={{ ...task, item }} actions={actions} />
            <div className="task-item-actions">
              <ItemActions
                key={item.id}
                item={item}
                checkOnly={task.checkOnly}
                busy={pending === "item" || launching?.item === item.id}
                onCommand={(command) => actions.onItem(item, command)}
              />
            </div>
          </>
        }
      >
        {item.summary || item.message}
      </Answer>
    </section>
  );
}

/** This checkout's own copy of the task, where it is not the one scheduled runs use. */
function LocalVersion({
  task,
  local,
  children,
}: {
  task: TaskStatus;
  local: NonNullable<TaskStatus["local"]>;
  children: ReactNode;
}) {
  const state = localStatePresentation(local.state);

  return (
    <section aria-label="Local version">
      <TaskNotice
        tone={state.tone}
        verdict={`${state.label}.`}
        after={
          <>
            {local.state === "invalid" && local.error && <TaskProblem>{local.error}</TaskProblem>}
            {children}
          </>
        }
      >
        {localSummary(task)} <code>{local.path}</code>
      </TaskNotice>
    </section>
  );
}

/** With nothing open: how the last run ended and when the next one is. */
function TaskAnswer({ task, actions }: { task: TaskStatus; actions: TaskActionsProps }) {
  const { label, at } = taskState(task);
  const cadence = sentenceCase(formatCadence(task));

  return (
    <Answer
      verdict={`${label}${at ? `, ${formatRunAge(at)}` : ""}.`}
      after={<TaskProgress task={task} actions={actions} />}
    >
      {cadence}.{" "}
      {task.blockedBy ? nextRunLabel(task) : `Next run ${nextRunLabel(task).toLowerCase()}`}.
    </Answer>
  );
}

export function TaskPage({
  task,
  report,
  live,
  location,
  fromRuns,
  actions,
  onRefresh,
  onResume,
}: {
  task: TaskStatus;
  report: TasksReport;
  live?: TasksLiveState;
  location: TasksLocation;
  fromRuns: boolean;
  actions: TaskActionsProps;
  onRefresh: () => void;
  onResume: () => void;
}) {
  const query = useTaskRuns(task.id);
  const chat = useTaskChat(task.id);
  const runs = withRunning(query.data ?? [], task.id, live);

  const selection = useRunSelection({
    task: task.id,
    runs,
    location,
    first: firstRun(runs, task.scheduled)?.id,
    fromRuns,
  });

  const run = runs.find((candidate) => runKey(candidate) === selection.selected);
  const runID = run ? run.id : selection.selected;
  // What the conversation is about: the open run, until the reader turns to later runs.
  const [future, setFuture] = useState(false);
  const [talk, setTalk] = useState("");

  useEffect(() => setFuture(false), [location.run]);

  useEffect(() => {
    // Without a run there is only the future, and a first run must not change what a draft is about.
    if (query.isSuccess && !runID) setFuture(true);
  }, [query.isSuccess, runID]);

  const { launching, pending } = actions.state;
  const from = fromRuns ? ("runs" as const) : undefined;
  const mine = launching?.task === task.id ? launching : undefined;

  // A retry gives the new attempt its own item; the open run's item, while
  // open, keeps its actions reachable.
  const item = task.scheduled
    ? (openItems(task, live).find((open) => open.id === run?.item) ?? currentItem(task, live))
    : undefined;

  const runsPart = (
    <Runs
      task={task.id}
      runs={runs}
      query={query}
      selection={selection}
      live={live}
      fromRuns={fromRuns}
      empty={
        task.scheduled
          ? {
              title: "No runs yet",
              text: task.blockedBy
                ? `${nextRunLabel(task)}.`
                : `It runs when next due (${nextRunLabel(task).toLowerCase()})${task.checkOnly ? "" : ", or choose Run now"}.`,
            }
          : {
              title: "No tests yet",
              text: "Test once runs this checkout's version and records it here.",
            }
      }
      answer={
        <>
          <TasksNotices report={report} brief onRefresh={onRefresh} onResume={onResume} />
          {item ? (
            <OpenItem task={task} item={item} actions={actions} />
          ) : (
            task.scheduled && <TaskAnswer task={{ ...task, item: undefined }} actions={actions} />
          )}
          {task.local && task.local.state !== "same" && (
            <LocalVersion task={task} local={task.local}>
              {!task.scheduled && <TaskProgress task={task} actions={actions} />}
            </LocalVersion>
          )}
        </>
      }
    />
  );

  return (
    <>
      <ViewHeader
        lead={<BackTo runs={fromRuns} />}
        title={task.name || task.id}
        titleHint={task.name || task.id}
        tabs={
          <HeaderTabs
            label="Task views"
            tabs={[
              { id: "runs", label: "Runs" },
              {
                id: "conversation",
                label: <>Conversation {talk && <span className="task-talk">{talk}</span>}</>,
              },
              { id: "settings", label: "Settings" },
            ]}
            active={location.view ?? "runs"}
            onSelect={(view) =>
              navigateTasks(
                { task: task.id, run: location.run, view: view === "runs" ? undefined : view },
                { replace: true, from },
              )
            }
          />
        }
        tools={
          <>
            {task.scheduled && !task.checkOnly && !item && (
              <HeaderTool
                icon={<PlayIcon />}
                label="Run now"
                disabled={Boolean(mine ?? actions.busy)}
                title={
                  actions.busy ?? "Run the task's check now, then its work if the check finds any"
                }
                onClick={() => actions.onRun(task.id)}
              />
            )}
            {task.local && (
              <HeaderTool
                icon={<FlaskConical size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
                label="Test once"
                disabled={Boolean(mine ?? testBlocked(task, actions.busy))}
                title={testBlocked(task, actions.busy) ?? TEST_HINT}
                onClick={() => actions.onTest(task.id)}
              />
            )}
            {chat.button}
          </>
        }
      />
      {!location.view && runsPart}
      {location.view === "settings" && (
        <div className="rz-leaf-page">
          <Leaf
            kind={
              <>
                Task <code>{task.id}</code>
              </>
            }
            title={task.name || task.id}
            lead={<TaskProgress task={task} actions={actions} />}
            facts={taskFacts(task, {
              modePending: pending === "mode",
              onMode: (mode) => actions.onMode(task.id, mode),
            })}
          />
        </div>
      )}
      {/* Mounted behind the other tabs, so a turn, its requests, and a draft carry on. */}
      <TaskConversation
        hidden={location.view !== "conversation"}
        taskId={task.id}
        runID={runID}
        run={run}
        primary={report.ref || "main"}
        chat={chat}
        future={future || !runID}
        onChangeTarget={setFuture}
        onStatus={setTalk}
      />
    </>
  );
}

/** A task the report does not know: the runs it left, or the tasks there are. */
export function UnknownTask({
  location,
  report,
  live,
  fromRuns,
}: {
  location: TasksLocation & { task: string };
  report: TasksReport;
  live?: TasksLiveState;
  fromRuns: boolean;
}) {
  const query = useTaskRuns(location.task);
  const runs = query.data ?? [];

  const selection = useRunSelection({
    task: location.task,
    runs,
    location,
    first: firstRun(runs, true)?.id,
    fromRuns,
  });

  const gone = "It is not on the primary ref or in this checkout.";

  if (location.run || runs.length)
    return (
      <>
        <ViewHeader lead={<BackTo runs={fromRuns} />} title={location.task} />
        <Runs
          task={location.task}
          runs={runs}
          query={query}
          selection={selection}
          live={live}
          fromRuns={fromRuns}
          empty={{ title: "No runs recorded", text: gone }}
          answer={
            <Answer verdict="This task is gone.">
              {gone} It may have been renamed or removed. Its runs stay here.
            </Answer>
          }
        />
      </>
    );

  return (
    <>
      <ViewHeader lead={<BackTo runs={fromRuns} />} title={location.task} />
      <Ledger
        label="Tasks"
        columns={TASK_COLUMNS.map((column) => ({ ...column, label: "" }))}
        what="its runs"
        status={sectionStatus(query)}
      >
        <Empty title={`No task named “${location.task}”`}>
          {gone} It may have been renamed or removed.{" "}
          {report.tasks.length > 0 && "The tasks that exist are below."}
        </Empty>
        {taskBands(groupTasks(report.tasks, live?.running?.task))}
      </Ledger>
    </>
  );
}
