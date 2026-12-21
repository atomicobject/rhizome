import { useQueryClient } from "@tanstack/react-query";
import { PanelRight } from "lucide-react";
import { useEffect, useState } from "react";

import { HeaderTool, ViewHeader } from "../ConfiguredViewHeader";
import { queryKeys } from "../../api/queryKeys";
import {
  actOnTaskItem,
  runTask,
  runTaskItem,
  setTaskMode,
  setRunTasksHere,
  setTasksPaused,
  testTask,
  type TaskItem,
  type TaskModeChoice,
  type TaskRunView,
  type TasksLiveState,
  type TaskStatus,
} from "../../api/tasks";
import { useLocationSnapshot } from "../locationStore";
import { WorkbenchSidebar } from "../WorkbenchSidebar";
import {
  TaskHeader,
  TaskHistory,
  TaskItemStrip,
  TaskLocalStrip,
  type ItemCommand,
} from "./TaskDetail";
import { AgentsRail, TasksRail } from "../agent/AgentsRail";
import { TasksAllRuns, DeliveryDefault } from "./TasksAllRuns";
import { TaskConversation, useTaskChat } from "./TaskConversation";
import { TaskRunView as RunView } from "./TaskRunView";
import { TasksNotices, TasksOverview } from "./TasksOverview";
import { navigateTasks, parseTasksLocation } from "./tasksRoute";
import { useTaskRuns, useTasksLiveState, useTasksReport } from "./useTasksData";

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
function currentItem(task: TaskStatus, state?: TasksLiveState): TaskItem | undefined {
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

type PendingAction = "" | "item" | "mode" | "pause" | "run" | "test" | "machine";

export function TasksWorkspace({
  sidebarTitle,
  sidebarHint,
}: {
  sidebarTitle?: string | null;
  sidebarHint?: string | null;
}) {
  const snapshot = useLocationSnapshot();
  const location = parseTasksLocation(snapshot.pathname);
  const queryClient = useQueryClient();
  const reportQuery = useTasksReport();
  const live = useTasksLiveState();
  const runsQuery = useTaskRuns(location.task ?? null);
  const chat = useTaskChat(location.task);
  const fromRuns = window.history.state?.from === "runs";
  const [instructions, setInstructions] = useState(false);
  const [collapsed, setCollapsed] = useState(false);
  const [pinned, setPinned] = useState<{ task: string; id: string }>();
  useEffect(() => {
    setCollapsed(false);
    setInstructions(false);
    setPinned(undefined);
  }, [location.task, location.run]);
  const initial = runsQuery.data;
  const scheduled = reportQuery.data?.tasks.find((row) => row.id === location.task)?.scheduled;
  useEffect(() => {
    if (!location.task || location.run || !initial || scheduled === undefined) return;
    const task = location.task;
    const candidates = scheduled ? initial.filter((run) => !run.test) : initial;

    const latest = (list: TaskRunView[]) =>
      list.find((run) => run.id && run.outcome !== "not-needed") ?? list.find((run) => run.id);

    const id = (latest(candidates) ?? latest(initial))?.id;

    if (!id) {
      setInstructions(true);
    } else {
      setPinned((previous) => (previous?.task === task && previous.id ? previous : { task, id }));
    }
  }, [initial, scheduled, location.task, location.run]);
  const [pending, setPending] = useState<PendingAction>("");
  // Which action failed: an item ID, "mode", "pause", "run", "machine", or "test:<task>".
  const [actionError, setActionError] = useState<{ scope: string; text: string } | null>(null);

  const report = reportQuery.data;
  const state = live.state;
  const paused = state?.paused ?? report?.paused ?? false;
  const task = report?.tasks.find((candidate) => candidate.id === location.task);

  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: queryKeys.tasks.report() });
    void queryClient.invalidateQueries({ queryKey: queryKeys.tasks.state() });
    // Skip and Done can add records that carry no run id, which the live
    // state's change check cannot see.
    void queryClient.invalidateQueries({ queryKey: [...queryKeys.tasks.all(), "runs"] });
  };

  const perform = async (kind: typeof pending, scope: string, action: () => Promise<void>) => {
    setPending(kind);
    setActionError(null);

    try {
      await action();
    } catch (error) {
      setActionError({ scope, text: error instanceof Error ? error.message : String(error) });
    } finally {
      setPending("");
      refresh();
    }
  };

  const pauseAll = (next: boolean) =>
    void perform("pause", "pause", async () => {
      await setTasksPaused(next);
    });

  const togglePause = () => pauseAll(!paused);
  const resume = () => pauseAll(false);

  const setRunHere = (runHere: boolean) =>
    void perform("machine", "machine", async () => {
      await setRunTasksHere(runHere);
    });

  const changeMode = (mode: TaskModeChoice) =>
    task &&
    void perform("mode", "mode", async () => {
      await setTaskMode(task.id, mode);
    });

  const runCommand = (item: TaskItem, command: ItemCommand) =>
    void perform("item", item.id, async () => {
      if (command.kind === "run") {
        const { launchedAt } = await runTaskItem(item.id);
        live.awaitLaunch({ task: item.task, item: item.id, launchedAt });
      } else {
        await actOnTaskItem(item.id, command.kind, command.until);
      }
    });

  const runNow = (id: string) =>
    void perform("run", "run", async () => {
      const { launchedAt, item } = await runTask(id);
      live.awaitLaunch({ task: id, item, launchedAt });
    });

  const runTest = (id: string) =>
    void perform("test", `test:${id}`, async () => {
      const { launchedAt, sourceCheckout } = await testTask(id);
      live.awaitLaunch({
        task: id,
        test: true,
        sourceCheckout,
        launchedAt,
        // Open the test once it starts, unless the person has moved on.
        onStarted: (run) => {
          if (parseTasksLocation(window.location.pathname).task === id)
            navigateTasks({ task: id, run });
        },
      });
    });

  const pageError =
    actionError?.scope === "mode" ||
    actionError?.scope === "pause" ||
    actionError?.scope === "run" ||
    actionError?.scope === "machine" ? (
      <p className="task-inline-error task-page-error" role="alert">
        {actionError.scope === "mode"
          ? "Could not change the mode: "
          : actionError.scope === "run"
            ? "Could not run the task: "
            : actionError.scope === "machine"
              ? "Could not change where tasks run: "
              : "Could not change pausing: "}
        {actionError.text}
      </p>
    ) : null;

  const rail = (
    <WorkbenchSidebar title={sidebarTitle} titleHint={sidebarHint}>
      <AgentsRail active="tasks" />
      <TasksRail allRuns={location.allRuns} tasks={report?.tasks ?? []} selected={location.task} />
    </WorkbenchSidebar>
  );

  let body;

  if (reportQuery.isPending) {
    body = (
      <div className="task-skeleton task-skeleton--page" role="status" aria-label="Loading tasks">
        <span />
        <span />
        <span />
        <span />
      </div>
    );
  } else if (reportQuery.isError || !report) {
    body = (
      <div className="task-empty task-empty--page" role="alert">
        <h3>Could not load tasks</h3>
        <p>{reportQuery.error?.message}</p>
        <button type="button" className="task-button" onClick={() => void reportQuery.refetch()}>
          Retry
        </button>
      </div>
    );
  } else if (location.allRuns) {
    body = <TasksAllRuns report={report} />;
  } else if (!location.task) {
    body = (
      <TasksOverview
        error={pageError}
        onRefresh={refresh}
        deliveryControl={<DeliveryDefault report={report} />}
        report={{ ...report, paused }}
        onOpen={(id) => navigateTasks({ task: id })}
        pausePending={pending === "pause"}
        onTogglePause={togglePause}
        onResume={resume}
        machinePending={pending === "machine"}
        onRunHere={setRunHere}
        announcements={(state?.items ?? []).filter(
          (item) =>
            (item.kind === "announcement" && item.state === "due") ||
            // Open work of a task no longer on the primary ref stays reachable.
            (item.kind === "task" &&
              item.state !== "done" &&
              item.state !== "dismissed" &&
              !report.tasks.some(
                (registered) => registered.id === item.task && registered.scheduled,
              )),
        )}
        onDismiss={(item) => runCommand(item, { kind: "done" })}
        onDiscard={(item) => runCommand(item, { kind: "discard" })}
        itemError={actionError}
      />
    );
  } else if (!task && location.run) {
    body = (
      <>
        <ViewHeader
          lead={
            <>
              <button
                type="button"
                className="view-header__back"
                onClick={() => navigateTasks({ allRuns: true })}
              >
                All runs
              </button>
              <span className="view-header__crumb" aria-hidden="true">
                /
              </span>
            </>
          }
          title={location.task}
        />
        <RunView
          key={location.run}
          runID={location.run}
          live={false}
          interrupted={false}
          onBack={() => navigateTasks({ allRuns: true })}
        />
      </>
    );
  } else if (!task) {
    body = (
      <div className="task-empty task-empty--page">
        <h3>No task named “{location.task}”</h3>
        <p>
          It is not on the primary ref or in this checkout. It may have been renamed or removed.
        </p>
        <button type="button" className="task-button" onClick={() => navigateTasks({})}>
          All tasks
        </button>
      </div>
    );
  } else {
    const runs = withRunning(runsQuery.data ?? [], task.id, state);
    const selectedID = location.run ?? (pinned?.task === task.id ? pinned.id : undefined);
    const details = Boolean(selectedID) && !collapsed;
    const selectedRun = runs.find((run) => run.id === selectedID);

    // A retry gives the new attempt its own item; the selected run's item,
    // while open, keeps its actions reachable.
    const item =
      openItems(task, state).find((open) => open.id === selectedRun?.item) ??
      currentItem(task, state);

    const running = state?.running?.id === selectedID ? state?.running : undefined;
    const runActive = Boolean(state?.running) && !state?.stale;

    body = (
      <>
        <TaskHeader
          task={task}
          modePending={pending === "mode"}
          onMode={changeMode}
          fromRuns={fromRuns}
          onBack={() => navigateTasks(fromRuns ? { allRuns: true } : {})}
          onRun={task.scheduled && !task.checkOnly && !item ? () => runNow(task.id) : undefined}
          runBlocked={
            pending === "run" || (live.watch?.task === task.id && !live.watch.test)
              ? "Starting the run…"
              : runActive
                ? "A task run is in progress; run when it finishes"
                : undefined
          }
        >
          {chat.button}
          {selectedID && (
            <HeaderTool
              icon={<PanelRight size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
              label={details ? "Hide details" : "Details"}
              aria-expanded={details}
              onClick={() => setCollapsed(!collapsed)}
            />
          )}
        </TaskHeader>
        {pageError}
        <TasksNotices
          report={{ ...report, paused }}
          brief
          onRefresh={refresh}
          pausePending={pending === "pause"}
          onResume={resume}
        />
        <TaskLocalStrip
          task={task}
          blocked={runActive ? "A task run is in progress; test when it finishes" : undefined}
          launching={pending === "test" || Boolean(live.watch?.test && live.watch.task === task.id)}
          actionError={actionError?.scope === `test:${task.id}` ? actionError.text : undefined}
          onTest={() => runTest(task.id)}
        />
        {item && task.scheduled ? (
          <TaskItemStrip
            key={item.id}
            item={item}
            checkOnly={task.checkOnly}
            busy={pending === "item"}
            launching={live.watch?.item === item.id}
            actionError={actionError?.scope === item.id ? actionError.text : undefined}
            onCommand={(command) => runCommand(item, command)}
          />
        ) : null}
        <div
          className="tasks-split"
          data-run-open={details ? "true" : "false"}
          data-run-focused={Boolean(location.run) && details ? "true" : "false"}
        >
          <div className="task-center">
            <TaskHistory
              task={task}
              runs={runs}
              loading={runsQuery.isPending}
              error={runsQuery.error}
              selectedID={selectedID}
              onSelect={(id) => {
                setCollapsed(false);
                setInstructions(false);
                navigateTasks({ task: task.id, run: id }, fromRuns ? { from: "runs" } : {});
              }}
              onRetry={() => void runsQuery.refetch()}
            />
            <TaskConversation
              key={task.id}
              taskId={task.id}
              runID={selectedID}
              run={selectedRun}
              primary={report.ref || "main"}
              chat={chat}
              future={instructions || !selectedID}
              onChangeTarget={setInstructions}
            />
          </div>
          {selectedID && details ? (
            <RunView
              key={selectedID}
              runID={selectedID}
              fallback={selectedRun}
              live={Boolean(running) && !state?.stale}
              interrupted={Boolean(running) && Boolean(state?.stale)}
              onBack={() => setCollapsed(true)}
            />
          ) : null}
        </div>
      </>
    );
  }

  return (
    <main className="workspace workbench tasks-workspace">
      {rail}
      <section className="workbench__panel tasks-panel" aria-label="Tasks">
        {body}
      </section>
    </main>
  );
}
