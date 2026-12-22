import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { queryKeys } from "../../api/queryKeys";
import {
  actOnTaskItem,
  runTask,
  runTaskItem,
  setRunTasksHere,
  setTaskMode,
  setTasksPaused,
  testTask,
  type TaskItem,
  type TaskModeChoice,
} from "../../api/tasks";
import { AgentsRail, TasksRail } from "../agent/AgentsRail";
import { ViewHeader } from "../ConfiguredViewHeader";
import { Ledger, sectionStatus } from "../ledger";
import { useLocationSnapshot } from "../locationStore";
import { WorkbenchSidebar } from "../WorkbenchSidebar";
import { NewTask } from "./NewTask";
import type { ActionState, ItemCommand } from "./TaskActions";
import { currentItem, TaskPage, UnknownTask } from "./TaskPage";
import { TasksAllRuns } from "./TasksAllRuns";
import { announcementFor } from "./TasksNotices";
import { type TaskActionsProps, TasksOverview } from "./TasksOverview";
import { navigateTasks, parseTasksLocation } from "./tasksRoute";
import { useTasksLiveState, useTasksReport } from "./useTasksData";

export function TasksWorkspace({
  sidebarTitle,
  sidebarHint,
}: {
  sidebarTitle?: string | null;
  sidebarHint?: string | null;
}) {
  const snapshot = useLocationSnapshot();
  const location = parseTasksLocation(snapshot.pathname, snapshot.search);
  const queryClient = useQueryClient();
  const reportQuery = useTasksReport();
  const live = useTasksLiveState();
  const fromRuns = window.history.state?.from === "runs";
  const [pending, setPending] = useState<ActionState["pending"]>("");
  const [asked, setAsked] = useState<ActionState["launching"]>(null);
  const [actionError, setActionError] = useState<ActionState["error"]>(null);

  const report = reportQuery.data;
  const state = live.state;
  const paused = state?.paused ?? report?.paused ?? false;

  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: queryKeys.tasks.report() });
    void queryClient.invalidateQueries({ queryKey: queryKeys.tasks.state() });
    // Skip and Done can add records that carry no run id, which the live
    // state's change check cannot see.
    void queryClient.invalidateQueries({ queryKey: [...queryKeys.tasks.all(), "runs"] });
  };

  const perform = async (
    kind: ActionState["pending"],
    scope: string,
    action: () => Promise<void>,
    launch: ActionState["launching"] = null,
  ) => {
    setPending(kind);
    setAsked(launch);
    setActionError(null);

    try {
      await action();
    } catch (error) {
      setActionError({ scope, text: error instanceof Error ? error.message : String(error) });
    } finally {
      setPending("");
      setAsked(null);
      refresh();
    }
  };

  const pauseAll = (next: boolean) =>
    void perform("pause", "pause", async () => {
      await setTasksPaused(next);
    });

  const setRunHere = (runHere: boolean) =>
    void perform("machine", "machine", async () => {
      await setRunTasksHere(runHere);
    });

  const changeMode = (id: string, mode: TaskModeChoice) =>
    void perform("mode", `mode:${id}`, async () => {
      await setTaskMode(id, mode);
    });

  const runCommand = (item: TaskItem, command: ItemCommand) =>
    void perform(
      "item",
      item.id,
      async () => {
        if (command.kind === "run") {
          const { launchedAt } = await runTaskItem(item.id);
          live.awaitLaunch({ task: item.task, item: item.id, launchedAt });
        } else {
          await actOnTaskItem(item.id, command.kind, command.until);
        }
      },
      command.kind === "run" ? { task: item.task, item: item.id } : null,
    );

  const runNow = (id: string) =>
    void perform(
      "run",
      `run:${id}`,
      async () => {
        const { launchedAt, item } = await runTask(id);
        live.awaitLaunch({ task: id, item, launchedAt });
      },
      { task: id },
    );

  const runTest = (id: string) =>
    void perform(
      "test",
      `test:${id}`,
      async () => {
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
      },
      { task: id, test: true },
    );

  const actions: TaskActionsProps = {
    state: { pending, error: actionError, launching: asked ?? live.watch },
    busy:
      state?.running && !state.stale
        ? "A task run is in progress. Start this one when it finishes."
        : undefined,
    onMode: changeMode,
    onItem: runCommand,
    onRun: runNow,
    onTest: runTest,
  };

  const rail = (
    <WorkbenchSidebar title={sidebarTitle} titleHint={sidebarHint}>
      <AgentsRail active="tasks" />
      <TasksRail allRuns={location.allRuns} tasks={report?.tasks ?? []} selected={location.task} />
    </WorkbenchSidebar>
  );

  let body;

  if (reportQuery.isError || !report) {
    body = (
      <>
        <ViewHeader title="Tasks" />
        <Ledger
          label="Tasks"
          what="tasks"
          columns={[{ label: "" }]}
          status={sectionStatus(reportQuery)}
        />
      </>
    );
  } else {
    // Live state is newer than the report and carries launch errors. Work a removed
    // task left is not the work of a new local task with its name.
    const current = {
      ...report,
      paused,
      tasks: report.tasks.map((task) => ({
        ...task,
        item: task.scheduled ? currentItem(task, state) : undefined,
      })),
    };

    const task = current.tasks.find((candidate) => candidate.id === location.task);

    if (location.allRuns) {
      body = <TasksAllRuns report={current} live={state} open={location.open} />;
    } else if (!location.task) {
      body = (
        <TasksOverview
          report={current}
          live={state}
          open={location.open}
          actions={actions}
          newTask={<NewTask report={current} />}
          onRefresh={refresh}
          onTogglePause={() => pauseAll(!paused)}
          onRunHere={setRunHere}
          looseItems={(state?.items ?? []).filter(
            (item) =>
              (item.kind === "announcement" &&
                item.state === "due" &&
                !(
                  current.tasks.some((registered) => registered.id === item.task) &&
                  announcementFor(item.task, [item])
                )) ||
              // Open work of a task no longer on the primary ref stays reachable.
              (item.kind === "task" &&
                item.state !== "done" &&
                item.state !== "dismissed" &&
                !current.tasks.some(
                  (registered) => registered.id === item.task && registered.scheduled,
                )),
          )}
        />
      );
    } else if (task) {
      body = (
        <TaskPage
          key={task.id}
          task={task}
          report={current}
          live={state}
          location={location}
          fromRuns={fromRuns}
          actions={actions}
          onRefresh={refresh}
          onResume={() => pauseAll(false)}
        />
      );
    } else {
      body = (
        <UnknownTask
          key={location.task}
          location={{ ...location, task: location.task }}
          report={current}
          live={state}
          fromRuns={fromRuns}
        />
      );
    }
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
