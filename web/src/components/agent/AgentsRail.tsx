import { StatusMark } from "../StatusMark";
import { useQuery } from "@tanstack/react-query";
import { queryKeys } from "../../api/queryKeys";
import { getTasksReport, type TaskItem, type TaskStatus } from "../../api/tasks";
import { notifyLocationChange } from "../locationStore";
import { taskNeedsAttention, nextRunLabel, itemStatePresentation } from "../tasks/taskFormat";
import { navigateTasks } from "../tasks/tasksRoute";

export function AgentsRail({ active }: { active: "chats" | "tasks" }) {
  const { data } = useQuery({
    queryKey: queryKeys.tasks.report(),
    queryFn: ({ signal }) => getTasksReport({ signal }),
    enabled: false,
  });

  const count = data?.tasks.filter(taskNeedsAttention).length;

  return (
    <nav aria-label="Agents" className="agents-switch">
      <button
        type="button"
        aria-current={active === "chats" ? "page" : undefined}
        onClick={() => {
          if (active === "chats") return;
          window.history.pushState({}, "", "/agent");
          notifyLocationChange();
        }}
      >
        Chats
      </button>
      <button
        type="button"
        aria-current={active === "tasks" ? "page" : undefined}
        onClick={() => navigateTasks({})}
      >
        Tasks{count ? <small aria-label={`${count} need attention`}>{count}</small> : null}
      </button>
    </nav>
  );
}

function RailMark({ item }: { item?: TaskItem }) {
  if (!item) return null;
  const { label, tone } = itemStatePresentation(item.state);

  return (
    <span
      className={`status-mark status-mark--${tone} tasks-rail__mark`}
      role="img"
      aria-label={label}
      title={label}
    >
      <span className="status-mark__shape" />
    </span>
  );
}

export function TasksRail({
  tasks,
  selected,
  allRuns,
}: {
  /** Absent until the first read, which is not the same as none. */
  tasks?: TaskStatus[];
  selected?: string;
  allRuns?: boolean;
}) {
  return (
    <nav className="sidebar-nav" aria-label="Tasks">
      {/* Pause all lives in the overview header only. */}
      <div className="sidebar-nav__head">
        <h1>Tasks</h1>
      </div>
      <ul className="sidebar-nav__list">
        <li>
          <button
            type="button"
            className="sidebar-nav__row"
            aria-current={selected || allRuns ? undefined : "page"}
            onClick={() => navigateTasks({})}
          >
            <span className="sidebar-nav__name">All tasks</span>
            <span className="sidebar-nav__aside">{tasks?.length}</span>
          </button>
        </li>
        <li>
          <button
            type="button"
            className="sidebar-nav__row"
            aria-current={allRuns ? "page" : undefined}
            onClick={() => navigateTasks({ allRuns: true })}
          >
            All runs
          </button>
        </li>
        {tasks?.map((task) => (
          <li key={task.id}>
            <button
              type="button"
              className="sidebar-nav__row"
              aria-current={selected === task.id ? "page" : undefined}
              onClick={() => navigateTasks({ task: task.id })}
            >
              <span className="sidebar-nav__name">{task.name || task.id}</span>
              {/* A failure is named in words, not only by the red mark; the
                  due time it displaces is on the task's row and page. */}
              {task.lastRun?.outcome === "failed" ? (
                <span className="tasks-rail__failed">
                  <StatusMark tone="risk" label="Failed" />
                </span>
              ) : (
                <>
                  <RailMark item={task.item} />
                  <span className="sidebar-nav__aside">
                    {task.scheduled ? nextRunLabel(task) : "Local"}
                  </span>
                </>
              )}
            </button>
          </li>
        ))}
      </ul>
    </nav>
  );
}
