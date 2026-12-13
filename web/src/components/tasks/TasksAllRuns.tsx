import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { queryKeys } from "../../api/queryKeys";
import { setTasksDefaultLand, type TasksReport } from "../../api/tasks";
import { StatusMark } from "../StatusMark";
import {
  deliveryPresentation,
  formatFullDateTime,
  outcomePresentation,
  runNeedsAttention,
} from "./taskFormat";
import { navigateTasks } from "./tasksRoute";
import { useTaskRuns } from "./useTasksData";

export function DeliveryDefault({ report }: { report: TasksReport }) {
  const client = useQueryClient();

  const save = useMutation({
    mutationFn: setTasksDefaultLand,
    onSuccess: () => client.invalidateQueries({ queryKey: queryKeys.tasks.report() }),
  });

  return (
    <div className="task-default">
      <label>
        Delivery default for new tasks
        <select
          disabled={save.isPending}
          value={report.defaultLand || ""}
          onChange={(event) => {
            const value = event.target.value;

            if (value === "pr" || value === "in-place" || value === "") save.mutate(value);
          }}
        >
          <option value="">No vault default</option>
          <option value="pr">Review by pull request</option>
          <option value="in-place">Commit on {report.ref || "main"}</option>
        </select>
      </label>
      <p>Applies to new tasks only. Existing task files and push settings stay unchanged.</p>
      {save.error && <p role="alert">{save.error.message}</p>}
    </div>
  );
}

const filters = ["All", "Needs attention", "Tests"] as const;

export function TasksAllRuns({ report }: { report: TasksReport }) {
  const query = useTaskRuns();
  const [filter, setFilter] = useState<(typeof filters)[number]>("All");

  const runs = (query.data ?? []).filter((run) =>
    filter === "Tests" ? run.test : filter === "All" || runNeedsAttention(run),
  );

  const names = new Map(report.tasks.map((task) => [task.id, task.name]));

  return (
    <div className="tasks-overview">
      <header className="view-header">
        <div className="view-header__title-row">
          <h2>All runs</h2>
        </div>
      </header>
      <div className="tasks-overview__body">
        <div className="segmented" role="group" aria-label="Filter runs">
          {filters.map((option) => (
            <button
              key={option}
              type="button"
              aria-pressed={filter === option}
              onClick={() => setFilter(option)}
            >
              {option}
            </button>
          ))}
        </div>
        {query.isPending ? (
          <p role="status">Loading runs…</p>
        ) : query.error ? (
          <p role="alert">
            {query.error.message}{" "}
            <button type="button" className="task-button" onClick={() => void query.refetch()}>
              Retry
            </button>
          </p>
        ) : !runs.length ? (
          <p className="task-empty">No matching runs.</p>
        ) : (
          runs.map((run, index) => {
            const outcome = outcomePresentation(run.outcome || "running");
            const delivery = deliveryPresentation(run);

            return (
              <button
                type="button"
                className="task-run-card"
                key={run.id || index}
                onClick={() => navigateTasks({ task: run.task, run: run.id }, { from: "runs" })}
              >
                <strong>{names.get(run.task) || run.task}</strong>
                <time>{formatFullDateTime(run.startedAt || run.at)}</time>
                <StatusMark {...outcome} />
                <span>
                  {delivery.label} {delivery.detail}
                </span>
                <small>{run.result?.summary || run.message || run.result?.error}</small>
              </button>
            );
          })
        )}
      </div>
    </div>
  );
}
