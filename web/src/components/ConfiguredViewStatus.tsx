import { TriangleAlert } from "lucide-react";

import { isJsonValue, isString, type JsonValue } from "../api/parse";
import type { ViewExecuteResponse } from "../api/types";
import { warningsInWords } from "./viewWarnings";

type ErrorInfo = { message: string; status?: number; code?: string; details?: unknown };

/** A failed view request: what failed, a retry, and its status, code, and details behind a disclosure. */
export function ViewErrorStatus({
  error,
  what = "this view",
  onRetry,
}: {
  error: ErrorInfo;
  what?: string;
  onRetry?: () => void;
}) {
  // A server fault is written for whoever fixes it, so it waits under Details.
  const internal = error.code === "INTERNAL" || (error.status ?? 0) >= 500;
  const details = [internal && error.message, viewErrorDetails(error)].filter(Boolean).join("\n\n");

  return (
    <div className="configured-view__message" role="alert">
      <p className="rz-empty-title">Could not load {what}</p>
      <p>{internal ? "Rhizome ran into a problem while reading them." : error.message}</p>
      {onRetry && (
        <button type="button" className="rz-text-button" onClick={onRetry}>
          Retry
        </button>
      )}
      {details && (
        <details>
          <summary>Details</summary>
          <pre>{details}</pre>
        </details>
      )}
    </div>
  );
}

/**
 * The line under a collection, there only when it has something to say: what
 * could not be read, edits waiting to be saved, and rows on their way.
 */
export function ConfiguredViewFoot({
  warnings,
  stagedCount,
  loadingMore,
}: {
  warnings: ViewExecuteResponse["warnings"];
  stagedCount: number;
  loadingMore: boolean;
}) {
  const problems = warningsInWords(warnings);

  if (problems.length === 0 && stagedCount === 0 && !loadingMore) return null;

  return (
    <footer className="configured-view__foot">
      {problems.map(({ text, details }) => (
        <div key={text} className="configured-view__warning" role="status">
          <TriangleAlert size={14} aria-hidden />
          {details.length > 0 ? (
            <details>
              <summary>{text}</summary>
              <pre>{details.join("\n")}</pre>
            </details>
          ) : (
            text
          )}
        </div>
      ))}
      {stagedCount > 0 && (
        <span className="configured-view__staged-count">
          {stagedCount} staged {stagedCount === 1 ? "change" : "changes"}
        </span>
      )}
      {loadingMore && <span role="status">Loading more rows…</span>}
    </footer>
  );
}

function viewErrorDetails(error: ErrorInfo) {
  const parts: string[] = [];

  if (error.status !== undefined) parts.push(`Status: ${error.status}`);

  if (error.code) parts.push(`Code: ${error.code}`);

  if (error.details !== undefined) {
    const details = isJsonValue(error.details) ? error.details : String(error.details);
    parts.push(`Details:\n${formatViewErrorDetails(details)}`);
  }

  return parts.join("\n\n");
}

function formatViewErrorDetails(details: JsonValue) {
  return isString(details) ? details : JSON.stringify(details, null, 2);
}
