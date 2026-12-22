import type { ReactNode } from "react";

import type { ValidateEnvelope } from "../../api/types";
import { Answer, Mark } from "../ledger";
import { StatusIcon } from "../StatusMark";
import { formatDuration } from "./ChecksLedger";
import type { KindRow } from "./issueKinds";
import { formatCheckedAt, snapshotTime, validationPresentation } from "./validationPresentation";

export const issueCount = (count: number) => `${count} ${count === 1 ? "issue" : "issues"}`;

export const inFiles = (issues: number, files: number) =>
  `${issueCount(issues)} in ${files} ${files === 1 ? "file" : "files"}`;

type Props = {
  envelope: ValidateEnvelope | null;
  /** The page shows one type, note or interface, such as "type Meeting". */
  scope?: string;
  /** The scope's own counts, or the vault's; undefined until they are read. */
  issues?: number;
  files?: number;
  kinds: readonly KindRow[];
  /** What the filters leave, and what they are; undefined while nothing is filtered. */
  filtered?: { matches: number; by: string };
  onClearFilters: () => void;
  onShowAll?: () => void;
  onRefresh: () => void;
  refreshing: boolean;
  refreshError?: Error | null;
  /** Actions on the whole result, such as staging every safe fix. */
  children?: ReactNode;
};

/** What validation established, in a sentence, then when, with the actions on the whole result. */
export function ProblemsAnswer({
  envelope,
  scope,
  issues,
  files = 0,
  kinds,
  filtered,
  onClearFilters,
  onShowAll,
  onRefresh,
  refreshing,
  refreshError,
  children,
}: Props) {
  const { health, label, message } = validationPresentation(envelope);
  const snapshot = envelope?.snapshot;
  const checked = `Checked ${formatCheckedAt(snapshotTime(snapshot, envelope?.computedAt))}`;
  // After a failed check, the last result says only what was true then.
  const current = !refreshError && (health === "current_clean" || health === "current_issues");
  const checks = snapshot?.checks.length ?? 0;

  const sentence = () => {
    if (filtered)
      return {
        verdict: `${filtered.matches} of ${issueCount(issues ?? 0)}`,
        rest: (
          <>
            {filtered.matches === 1 ? "matches" : "match"} {filtered.by}.{" "}
            {filtered.matches > 0 && (
              <button type="button" className="rz-text-button" onClick={onClearFilters}>
                Clear filters
              </button>
            )}
          </>
        ),
      };

    if (refreshError)
      return {
        verdict: "Could not check again.",
        rest:
          issues !== undefined &&
          snapshot &&
          `The last result has ${issues > 0 ? inFiles(issues, files) : "no issues"}.`,
      };

    if (!current)
      return {
        verdict: `${label}.`,
        rest: (
          <>
            <span>{message}</span>{" "}
            {issues !== undefined &&
              snapshot &&
              (issues > 0 ? `The last result has ${inFiles(issues, files)}.` : "")}
          </>
        ),
      };

    if (issues === undefined) return { verdict: "Counting issues…", rest: null };

    if (scope)
      return {
        verdict: issues ? issueCount(issues) : "No issues",
        rest: (
          <>
            {issues
              ? `in ${files} ${files === 1 ? "file" : "files"} for ${scope}.`
              : `for ${scope}.`}{" "}
            {onShowAll && snapshot && snapshot.issueCount > issues && (
              <button type="button" className="rz-text-button" onClick={onShowAll}>
                Show all {snapshot.issueCount} in the vault
              </button>
            )}
          </>
        ),
      };

    if (issues === 0)
      return {
        verdict: "No issues",
        rest: checks
          ? `in ${checks} ${checks === 1 ? "check" : "checks"}, which took ${formatDuration(snapshot?.durationMs ?? 0)}.`
          : null,
      };

    return {
      verdict: issueCount(issues),
      rest: `in ${files} ${files === 1 ? "file" : "files"}. ${commonest(kinds)}`,
    };
  };

  const { verdict, rest } = sentence();

  return (
    <Answer
      live
      mark={
        <HealthMark
          health={refreshError ? "stale" : issues === 0 && current ? "current_clean" : health}
        />
      }
      verdict={verdict}
      after={
        <div className="answer-line">
          {snapshot && <span>{checked}</span>}
          <button
            type="button"
            className="rz-text-button"
            onClick={onRefresh}
            disabled={refreshing}
          >
            {refreshing ? "Refreshing validation…" : "Refresh validation"}
          </button>
          {children}
          {refreshError && (
            <span role="alert" className="answer-line__error">
              Could not refresh: {refreshError.message}
            </span>
          )}
        </div>
      }
    >
      {rest} {refreshing && health !== "running" && "Checking…"}
    </Answer>
  );
}

/** The kind with the most issues, which is where fixing pays first. */
function commonest(kinds: readonly KindRow[]) {
  const top = kinds.filter((row) => row.selection && !row.nested).sort((a, b) => b.count - a.count);

  if (!top.length) return "";

  return top.length === 1
    ? `${top[0].kindLabel} is the only kind.`
    : `${top[0].kindLabel} is the most common, with ${top[0].count}.`;
}

function HealthMark({ health }: { health: ReturnType<typeof validationPresentation>["health"] }) {
  switch (health) {
    case "current_clean":
      return <Mark fill="done" color="var(--success)" label="Passed" />;
    case "current_issues":
    case "failed":
      return <StatusIcon tone="risk" />;
    case "stale":
    case "incomplete":
      return <StatusIcon tone="warning" />;
    case "running":
      return <StatusIcon tone="progress" />;
    default:
      return <StatusIcon tone="neutral" />;
  }
}
