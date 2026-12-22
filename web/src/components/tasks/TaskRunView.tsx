import { type ReactNode, useCallback, useMemo, useState } from "react";
import ReactMarkdown from "react-markdown";

import type { TaskRunView as TaskRun } from "../../api/tasks";
import { Leaf, type LeafFact, Section } from "../ledger";
import { StatusIcon } from "../StatusMark";
import { TestChip } from "./TaskActions";
import { CopyIcon } from "./TaskIcons";
import {
  deliveryPresentation,
  formatDuration,
  formatFullDateTime,
  formatTokens,
  outcomePresentation,
  runHeadline,
  sentenceCase,
  shortCommit,
} from "./taskFormat";
import { CheckLogBlock, type Expansion, TimelineEntry } from "./TranscriptBlocks";
import { buildTimeline, finalMessage, lastUsage } from "./transcript";
import { useRunTranscript } from "./useTasksData";

function CopyPath({ path, name = "worktree path" }: { path: string; name?: string }) {
  const [copied, setCopied] = useState(false);

  return (
    <span className="task-copy">
      <code title={path}>{path}</code>
      <button
        type="button"
        className="rz-row-action task-copy__button"
        aria-label={copied ? `Copied ${name}` : `Copy ${name}`}
        title="Copy path"
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(path);
            setCopied(true);
            window.setTimeout(() => setCopied(false), 1500);
          } catch {
            setCopied(false);
          }
        }}
      >
        <CopyIcon />
        <span className="task-copy__done" aria-hidden="true">
          {copied ? "Copied" : ""}
        </span>
      </button>
    </span>
  );
}

function useExpansion(): Expansion & { setAll: (keys: string[], open: boolean) => void } {
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());

  const toggle = useCallback((key: string, next: boolean) => {
    setOpen((current) => {
      const copy = new Set(current);

      if (next) copy.add(key);
      else copy.delete(key);

      return copy;
    });
  }, []);

  const setAll = useCallback((keys: string[], next: boolean) => {
    setOpen(next ? new Set(keys) : new Set());
  }, []);

  return { isOpen: (key) => open.has(key), toggle, setAll };
}

function Paths({ paths }: { paths: string[] }) {
  return (
    <ul className="task-paths">
      {paths.map((path) => (
        <li key={path}>
          <code>{path}</code>
        </li>
      ))}
    </ul>
  );
}

/** One run on the leaf: what it did, what became of it, and everything it recorded on the way. */
export function TaskRunLeaf({
  runID,
  record,
  live,
  interrupted,
  taskName,
  actions,
}: {
  /** Absent for an old record that kept no run ID, and so no transcript. */
  runID?: string;
  /** The list's own record, shown until the detail arrives. */
  record?: TaskRun;
  live: boolean;
  /** The run lock's holder is gone, so the running run is interrupted. */
  interrupted: boolean;
  /** Names the task where the page around the leaf does not. */
  taskName?: string;
  actions?: ReactNode;
}) {
  const { detail, error, refreshError, loading, retry } = useRunTranscript(
    runID,
    live,
    interrupted,
  );

  const expansion = useExpansion();
  const events = useMemo(() => detail?.events ?? [], [detail?.events]);
  const blocks = useMemo(() => buildTimeline(events), [events]);
  const run = detail?.run ?? record;
  const message = finalMessage(events) ?? run?.message;
  const usage = lastUsage(events);
  const checkLog = detail?.checkLog;

  const outcome = live ? "running" : interrupted ? "interrupted" : run?.outcome || "running";
  const { label, tone } = outcomePresentation(outcome);
  const duration = formatDuration(run?.startedAt, live ? undefined : run?.at);
  const collapsible = [...(checkLog ? ["check-log"] : []), ...blocks.map((block) => block.key)];
  const anyOpen = collapsible.some((key) => expansion.isOpen(key));
  const headline = run ? runHeadline({ ...run, outcome }) : (runID ?? "Run");
  // A message of one line that is already the title is not said twice.
  const shownMessage = message?.trim() === headline ? "" : message;

  return (
    <Leaf
      className="task-run"
      sentence
      kind={
        <>
          <StatusIcon tone={tone} />
          <span className="task-run__outcome">{label}</span>
          {run?.test && <TestChip />}
          {taskName && <span className="task-run__task">{taskName}</span>}
        </>
      }
      aside={
        <time dateTime={run?.startedAt || run?.at}>
          {formatFullDateTime(run?.startedAt || run?.at)}
        </time>
      }
      title={sentenceCase(headline)}
      lead={
        shownMessage ? (
          <div className="task-prose">
            <ReactMarkdown>{shownMessage}</ReactMarkdown>
          </div>
        ) : live ? (
          <p className="rz-quiet">The agent's final message appears here when the run finishes.</p>
        ) : null
      }
      facts={run ? runFacts(run, { runID, duration, usage }) : []}
      actions={actions}
    >
      <Section
        title="Timeline"
        className="task-timeline"
        controls={
          collapsible.length > 0 && (
            <button
              type="button"
              className="rz-text-button rz-more"
              onClick={() => expansion.setAll(collapsible, !anyOpen)}
            >
              {anyOpen ? "Collapse all" : "Expand all"}
            </button>
          )
        }
        status={
          loading
            ? { status: "loading" }
            : error
              ? {
                  status: "error",
                  error: error instanceof Error ? error : new Error(String(error)),
                  retry,
                }
              : { status: "ready" }
        }
        what="this run"
      >
        <div className="task-timeline__list">
          {refreshError ? (
            <p className="rz-failure" role="alert">
              Could not refresh this run.{" "}
              {refreshError instanceof Error ? refreshError.message : String(refreshError)}{" "}
              <button type="button" className="rz-text-button" onClick={retry}>
                Retry
              </button>
            </p>
          ) : null}
          {checkLog ? <CheckLogBlock log={checkLog} expansion={expansion} /> : null}
          {blocks.map((block) => (
            <TimelineEntry key={block.key} block={block} expansion={expansion} />
          ))}
          {!checkLog && blocks.length === 0 ? (
            <p className="rz-quiet">
              {live
                ? "Waiting for the first block…"
                : run?.hasTranscript === false
                  ? "No agent work ran, so there is no transcript."
                  : "This run recorded nothing."}
            </p>
          ) : null}
          {live && blocks.length ? (
            <p className="rz-quiet" role="status">
              Blocks appear as they complete.
            </p>
          ) : null}
        </div>
      </Section>
    </Leaf>
  );
}

function runFacts(
  run: TaskRun,
  {
    runID,
    duration,
    usage,
  }: { runID?: string; duration: string; usage: ReturnType<typeof lastUsage> },
): LeafFact[] {
  const delivery = deliveryPresentation(run);
  const tokens = run.tokens || usage?.totalTokens;

  return [
    {
      label: "Delivery",
      value: delivery.label && !run.test && (
        <>
          {delivery.label}
          {run.pr && /^https?:\/\//i.test(run.pr) && (
            <>
              {" "}
              <a href={run.pr} target="_blank" rel="noreferrer">
                View PR
              </a>
            </>
          )}
          {delivery.detail && <div className="rz-leaf-item-detail">{delivery.detail}</div>}
        </>
      ),
    },
    { label: "Result error", value: run.result?.error },
    { label: "Notification failed", value: run.notifyError },
    { label: "Missing", value: run.missing?.join(", ") },
    {
      label: "Left uncommitted",
      count: run.left?.length,
      value: run.left?.length ? <Paths paths={run.left} /> : null,
    },
    {
      label: "Changed",
      count: run.changed?.length,
      value: run.changed?.length ? <Paths paths={run.changed} /> : null,
    },
    {
      label: "Branch",
      value: run.branch && !delivery.detail.includes(run.branch) && <code>{run.branch}</code>,
    },
    { label: "Worktree", value: run.worktree && <CopyPath path={run.worktree} /> },
    {
      label: "Source",
      value: run.sourceCheckout && (
        <CopyPath path={run.sourceCheckout} name="source checkout path" />
      ),
    },
    {
      label: run.test ? "Snapshot" : "Base commit",
      value: run.commit && (
        <>
          <code title={run.commit}>{shortCommit(run.commit)}</code>
          {run.test && (
            <div className="rz-leaf-item-detail">
              The source checkout's files, with uncommitted changes and without ignored untracked
              files
            </div>
          )}
        </>
      ),
    },
    {
      label: "Took",
      value: (duration || tokens) && (
        <>
          {duration}
          {tokens && (
            <div className={duration ? "rz-leaf-item-detail" : undefined}>
              {formatTokens(tokens)} tokens
              {(usage?.inputTokens || usage?.outputTokens) &&
                `, ${formatTokens(usage.inputTokens)} in and ${formatTokens(usage.outputTokens)} out`}
            </div>
          )}
        </>
      ),
    },
    {
      label: "Run",
      value: runID && (
        <>
          <code>{runID}</code>
          {run.item && <div className="rz-leaf-item-detail">Inbox item {run.item}</div>}
        </>
      ),
    },
  ];
}
