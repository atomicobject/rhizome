import { ArrowUpRight, MessageSquare } from "lucide-react";
import { useState } from "react";

import type { TaskRunView, TasksLiveState, TasksReport } from "../../api/tasks";
import { ViewHeader } from "../ConfiguredViewHeader";
import {
  Band,
  Empty,
  Flag,
  LeafAction,
  Ledger,
  Row,
  sectionStatus,
  useLedgerSelection,
} from "../ledger";
import { TaskMark, TestChip } from "./TaskActions";
import { TaskRunLeaf } from "./TaskRunView";
import { navigateTasks, openTasks, tasksHref } from "./tasksRoute";
import { TasksTabs } from "./TasksTabs";
import {
  formatDuration,
  runHeadline,
  runNeedsAttention,
  runPeriod,
  runPresentation,
  runResult,
  sentenceCase,
} from "./taskFormat";
import { useTaskRuns } from "./useTasksData";

/** A run's place in a list: its ID, or its time for an old record that kept none. */
export const runKey = (run: TaskRunView) => run.id ?? `at:${run.task}:${run.at}`;

/** Runs under the period they started in, newest first, as the server lists them. */
export function byPeriod(runs: TaskRunView[]) {
  const bands: { period: string; runs: { run: TaskRunView; time: string }[] }[] = [];

  for (const run of runs) {
    const { period, time } = runPeriod(run.startedAt || run.at);
    const last = bands.at(-1);

    if (last?.period === period) last.runs.push({ run, time });
    else bands.push({ period, runs: [{ run, time }] });
  }

  return bands;
}

/** What a run did, or a quiet line when its check found nothing to do. */
export function RunTitle({ run }: { run: TaskRunView }) {
  const quiet = run.outcome === "not-needed";

  return (
    <span className={quiet ? "task-quiet" : undefined}>
      {sentenceCase(runHeadline(run))}
      {run.test && <TestChip />}
    </span>
  );
}

/** A run's result in the list; only a failure takes colour. */
export function RunResult({ run }: { run: TaskRunView }) {
  const result = runResult(run);
  const { tone, label } = runPresentation(run);

  if (!result) return null;

  return tone === "risk" ? (
    <Flag tone="risk" label={label}>
      {result}
    </Flag>
  ) : (
    result
  );
}

const FILTERS = ["All", "Needs attention", "Tests"] as const;

const EMPTY: Record<(typeof FILTERS)[number], [string, string]> = {
  All: ["No runs yet", "A task's runs appear here as they start, newest first."],
  "Needs attention": [
    "No run needs attention",
    "Failed runs, work that waits for a review, and files a run left behind appear here.",
  ],
  Tests: ["No tests yet", "Test once runs this checkout's version of a task and records it here."],
};

const COLUMNS = [
  { label: "Task" },
  { label: "What it did", width: "minmax(0, 1.25fr)" },
  { label: "Result", width: "minmax(98px, 0.5fr)", narrow: "hide" as const },
  { label: "Took", width: "56px", align: "end" as const, narrow: "hide" as const },
  { label: "Started", width: "116px", align: "end" as const },
];

export function TasksAllRuns({
  report,
  live,
  open,
}: {
  report: TasksReport;
  live?: TasksLiveState;
  open?: string;
}) {
  const query = useTaskRuns();
  const [filter, setFilter] = useState<(typeof FILTERS)[number]>("All");

  const runs = (query.data ?? []).filter((run) =>
    filter === "Tests" ? run.test : filter === "All" || runNeedsAttention(run),
  );

  const names = new Map(report.tasks.map((task) => [task.id, task.name || task.id]));

  const selection = useLedgerSelection({
    ids: runs.map(runKey),
    value: open ?? null,
    onChange: (id, options) => navigateTasks({ allRuns: true, open: id ?? undefined }, options),
  });

  const selected = runs.find((run) => runKey(run) === selection.selected);
  const running = selected?.id !== undefined && live?.running?.id === selected.id;
  const target = { task: selected?.task, run: selected?.id };

  return (
    <>
      <ViewHeader
        title="All runs"
        count={query.data ? runs.length : undefined}
        tabs={<TasksTabs active="runs" />}
        tools={
          <div className="segmented" role="group" aria-label="Filter runs">
            {FILTERS.map((option) => (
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
        }
      />
      <Ledger
        label="All runs"
        what="runs"
        columns={COLUMNS}
        status={sectionStatus(query)}
        selection={selection}
        leaf={
          selected && (
            <TaskRunLeaf
              key={runKey(selected)}
              runID={selected.id}
              record={selected}
              live={running && !live?.stale}
              interrupted={running && Boolean(live?.stale)}
              taskName={names.get(selected.task) ?? selected.task}
              actions={
                <>
                  <LeafAction
                    icon={<ArrowUpRight />}
                    shortcut="Enter"
                    href={tasksHref(target)}
                    onOpen={(options) => openTasks(target, options, { from: "runs" })}
                  >
                    Open task
                  </LeafAction>
                  <LeafAction
                    end
                    icon={<MessageSquare />}
                    shortcut="A"
                    title="Ask about this run in the task's private conversation"
                    href={tasksHref({ ...target, view: "conversation" })}
                    onOpen={(options) =>
                      openTasks({ ...target, view: "conversation" }, options, { from: "runs" })
                    }
                  >
                    Ask
                  </LeafAction>
                </>
              }
            />
          )
        }
      >
        {runs.length === 0 && <Empty title={EMPTY[filter][0]}>{EMPTY[filter][1]}</Empty>}
        {byPeriod(runs).map((band) => [
          <Band key={band.period} title={band.period} count={band.runs.length} />,
          ...band.runs.map(({ run, time }) => (
            <Row
              key={runKey(run)}
              id={runKey(run)}
              mark={<TaskMark {...runPresentation(run)} />}
              title={names.get(run.task) ?? run.task}
              href={tasksHref({ task: run.task, run: run.id })}
              onOpen={(options) =>
                openTasks({ task: run.task, run: run.id }, options, { from: "runs" })
              }
            >
              <RunTitle run={run} />
              <RunResult run={run} />
              {run.outcome ? formatDuration(run.startedAt, run.at) : ""}
              <time dateTime={run.startedAt || run.at}>{time}</time>
            </Row>
          )),
        ])}
      </Ledger>
    </>
  );
}
