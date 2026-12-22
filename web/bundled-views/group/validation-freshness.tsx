import { useValidationSummaries } from "@rhizome/kit";
import { useQuery } from "@tanstack/react-query";
import { isJsonObject, isNumber, isString, type JsonValue } from "./api.ts";
import { plural } from "./briefing-parts.tsx";
import { getJSON } from "./load.ts";
import { fmt } from "./overview-parts.tsx";

/** Published validation time, matching Problems' snapshot-first selection. */
function checkedTime(value: JsonValue): Date | null {
  if (!isJsonObject(value)) return null;

  const finished = isJsonObject(value.snapshot) ? value.snapshot.finishedAt : null;

  const date = isNumber(finished)
    ? new Date(finished < 1e12 ? finished * 1000 : finished)
    : isString(value.computedAt)
      ? new Date(value.computedAt)
      : null;

  return date && !Number.isNaN(date.getTime()) ? date : null;
}

const NO_SCOPES: Parameters<typeof useValidationSummaries>[0] = [];

/** "6 minutes ago", for a sentence; the date and time past two days. */
export function checkedPhrase(date: Date, now = Date.now()): string {
  const seconds = Math.max(0, Math.round((now - date.getTime()) / 1000));

  if (seconds < 60) return "just now";
  const minutes = Math.round(seconds / 60);

  if (minutes < 60) return `${minutes} ${minutes === 1 ? "minute" : "minutes"} ago`;
  const hours = Math.round(minutes / 60);

  if (hours < 48) return `${hours} ${hours === 1 ? "hour" : "hours"} ago`;

  return `on ${date.toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
  })}`;
}

/** When the published validation run finished; null until it is known. */
export function useCheckedTime() {
  // The kit's envelope follows validation events; its published generation
  // keys this read so a new run refreshes the time.
  const { generation } = useValidationSummaries(NO_SCOPES);

  const { data } = useQuery({
    queryKey: ["group-views", "validation-freshness", generation],
    queryFn: ({ signal }) => getJSON("/api/v2/validate", signal),
  });

  return data === undefined ? null : checkedTime(data);
}

/** Whether the published validation run can vouch for the records. */
export function useValidationRun() {
  const { health, isLoading, error, refreshGeneration } = useValidationSummaries(NO_SCOPES);

  return {
    state: isLoading
      ? ("reading" as const)
      : error
        ? ("unread" as const)
        : health === "current_clean" || health === "current_issues"
          ? ("current" as const)
          : ("stale" as const),
    retry: () => void refreshGeneration(),
  };
}

/** What follows a count of notes: "and none has a problem.", how many there are, or that nobody knows. */
export function Problems({
  count,
  failed = false,
  open,
}: {
  count: number | undefined;
  failed?: boolean;
  open: () => void;
}) {
  const { state } = useValidationRun();

  if (failed || state === "unread") return <>and their problems could not be read.</>;

  if (count === undefined) return null;

  if (count === 0)
    return state === "current" ? (
      <>and none has a problem.</>
    ) : state === "reading" ? (
      <>and their problems are being read.</>
    ) : (
      <>with no current check for problems.</>
    );

  return (
    <>
      with{" "}
      <button type="button" className="rz-text-button" onClick={open}>
        {fmt(count)} {plural(count, "problem", "problems")}
      </button>
      {state === "stale" && " at the last check"}.
    </>
  );
}
