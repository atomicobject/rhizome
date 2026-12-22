import { notifyLocationChange } from "../locationStore";

// /tasks?open=<task>, /tasks/runs?open=<run>, /tasks/<task>, and
// /tasks/<task>/runs/<run id>. A task's page takes ?view=conversation|settings.

export const TASKS_ROOT_PATH = "/tasks";

export type TaskView = "conversation" | "settings";

export type TasksLocation = {
  allRuns?: boolean;
  task?: string;
  run?: string;
  /** The part of a task's page in front; its runs without one. */
  view?: TaskView;
  /** The row open in the overview or in All runs. */
  open?: string;
};

export function isTasksPath(pathname: string): boolean {
  return pathname === TASKS_ROOT_PATH || pathname.startsWith(`${TASKS_ROOT_PATH}/`);
}

export function parseTasksLocation(pathname: string, search = ""): TasksLocation {
  const params = new URLSearchParams(search);
  const open = params.get("open") || undefined;
  const view = params.get("view");

  if (pathname === "/tasks/runs" || pathname === "/tasks/runs/") return { allRuns: true, open };

  const [task, runs, run] = pathname
    .slice(TASKS_ROOT_PATH.length + 1)
    .split("/")
    .map((part) => {
      try {
        return decodeURIComponent(part);
      } catch {
        return part;
      }
    });

  if (!task) return { open };

  return {
    task,
    run: runs === "runs" && run ? run : undefined,
    view: view === "conversation" || view === "settings" ? view : undefined,
  };
}

function tasksPath({ task, run, allRuns }: TasksLocation): string {
  if (allRuns) return "/tasks/runs";

  if (task === "runs" && !run) return "/tasks/%72uns";

  if (!task) return TASKS_ROOT_PATH;
  const base = `${TASKS_ROOT_PATH}/${encodeURIComponent(task)}`;

  return run ? `${base}/runs/${encodeURIComponent(run)}` : base;
}

export function tasksHref(location: TasksLocation): string {
  const query = location.task
    ? location.view && `view=${location.view}`
    : location.open && `open=${encodeURIComponent(location.open)}`;

  return `${tasksPath(location)}${query ? `?${query}` : ""}`;
}

/** Moves within Tasks. `replace` keeps the history entry, as when J moves through a list. */
export function navigateTasks(
  location: TasksLocation,
  { replace = false, ...state }: { from?: "runs"; replace?: boolean } = {},
) {
  window.history[replace ? "replaceState" : "pushState"](state, "", tasksHref(location));
  notifyLocationChange();
}

/** Opens a page of Tasks from a link: in place, or in another tab with Command. */
export function openTasks(
  location: TasksLocation,
  { beside }: { beside: boolean },
  state?: { from?: "runs" },
) {
  if (beside) window.open(tasksHref(location), "_blank", "noopener,noreferrer");
  else navigateTasks(location, state);
}
