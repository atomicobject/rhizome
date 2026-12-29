import type { ValidateEnvelope, ValidationHealth, ValidationSnapshot } from "../../api/types";

export type ValidationPresentation = {
  health: ValidationHealth;
  label: string;
  message: string;
};

export function validationHealth(envelope: ValidateEnvelope | null): ValidationHealth {
  if (!envelope) return "never_checked";

  if (envelope.health) return envelope.health;

  if (envelope.status === "running") return "running";

  if (envelope.status === "error") return "failed";

  return envelope.snapshot?.issueCount ? "current_issues" : "never_checked";
}

export function validationPresentation(envelope: ValidateEnvelope | null): ValidationPresentation {
  const health = validationHealth(envelope);
  const snapshot = envelope?.snapshot;
  const issueCount = snapshot?.issueCount ?? 0;
  const hasPublishedResult = Boolean(snapshot);

  switch (health) {
    case "current_clean":
      return {
        health,
        label: "No issues",
        message: "Validation completed successfully.",
      };
    case "current_issues":
      return {
        health,
        label: `${issueCount} ${issueCount === 1 ? "issue" : "issues"}`,
        message: "",
      };
    case "running":
      return {
        health,
        label: "Checking vault",
        message: hasPublishedResult
          ? "Showing the last published result while checks run."
          : "Results will appear when the first check finishes.",
      };
    case "stale":
      return {
        health,
        label: "Results are out of date",
        message: snapshot?.staleReason || "The vault changed after this result was published.",
      };
    case "incomplete":
      return {
        health,
        label: "Validation incomplete",
        message:
          "Some selected checks did not complete, so this result cannot establish a clean vault.",
      };
    case "failed":
      return {
        health,
        label: hasPublishedResult ? "Refresh failed" : "Validation unavailable",
        message: envelope?.error || "Validation did not complete.",
      };
    default:
      return {
        health,
        label: "Not checked yet",
        message: "Validation has not published a result for this vault.",
      };
  }
}

export function snapshotTime(
  snapshot: ValidationSnapshot | undefined,
  computedAt?: string,
): Date | null {
  if (snapshot?.finishedAt)
    return new Date(snapshot.finishedAt < 1e12 ? snapshot.finishedAt * 1000 : snapshot.finishedAt);

  if (!computedAt) return null;
  const date = new Date(computedAt);

  return Number.isNaN(date.getTime()) ? null : date;
}

export function formatCheckedAt(date: Date | null, now = Date.now()): string {
  if (!date) return "time unavailable";
  const seconds = Math.max(0, Math.round((now - date.getTime()) / 1000));

  if (seconds < 60) return "just now";
  const minutes = Math.round(seconds / 60);

  if (minutes < 60) return `${minutes}m ago`;
  const hours = Math.round(minutes / 60);

  if (hours < 48) return `${hours}h ago`;

  return date.toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
  });
}
