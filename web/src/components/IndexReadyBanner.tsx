import type { StatusResponse } from "../api/types";
import { useReportBackgroundActivity } from "./backgroundActivity";

type IndexReadyBannerProps = {
  status: StatusResponse | null;
  rebuilding?: boolean;
};

// IndexReadyBanner reports a non-blocking "Preparing index…" activity whenever
// `/api/v1/status` reports `indexState === "initializing"`, or the shared
// ontology summary reports republication. When status also reports
// `indexError`, it shows that failure under the AppShell nav instead.
// Startup readiness stays true during later indexing, so it cannot describe
// whether the current index snapshot is available.
export function IndexReadyBanner({ status, rebuilding = false }: IndexReadyBannerProps) {
  const initializing = status?.indexState === "initializing";
  // A startup index that failed (one this build cannot read, say) never
  // becomes ready, so it reads as a failure, not as endless preparation.
  const failure = initializing ? status.indexError : undefined;
  const active = (initializing || rebuilding) && !failure;

  useReportBackgroundActivity(
    "index",
    active
      ? {
          title: "Indexing",
          detail: initializing
            ? "Preparing index… First-launch reads will retry automatically."
            : "Updating index…",
          source: "index",
        }
      : null,
  );

  if (!failure) return null;

  return (
    <div
      className="index-ready-banner index-ready-banner--failed"
      role="alert"
      data-testid="index-ready-banner"
    >
      <span className="index-ready-banner__label">Index unavailable</span>
      <span className="index-ready-banner__hint">{failure}</span>
    </div>
  );
}
