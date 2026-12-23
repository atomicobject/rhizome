import { useEffect } from "react";

import type { StatusResponse } from "../api/types";
import { recordIndexStatus, useIndexProgress } from "../query/indexProgress";
import { useReportBackgroundActivity } from "./backgroundActivity";
import { INDEXING_DELAY_MS, INDEXING_FAILED, useLasting } from "./IndexingCover";

type IndexReadyBannerProps = {
  status: StatusResponse | null;
  rebuilding?: boolean;
};

// IndexReadyBanner reports a non-blocking "Indexing" activity while an index
// runs, whenever `/api/v1/status` reports `indexState === "initializing"`, or
// while the shared ontology summary reports republication. A page whose queries
// wait on the index covers itself (IndexingCover). When status also reports
// `indexError`, it shows that failure under the AppShell nav instead.
// Startup readiness stays true during later indexing, so it cannot describe
// whether the current index snapshot is available.
export function IndexReadyBanner({ status, rebuilding = false }: IndexReadyBannerProps) {
  const initializing = status?.indexState === "initializing";
  const progress = useIndexProgress();
  // A startup index that failed (one this build cannot read, say) never
  // becomes ready, so it reads as a failure until a retry runs. A page that
  // waits on a failed run has the raw error under Details.
  const failure = initializing && progress?.state !== "running" ? status.indexError : undefined;
  // Most indexes follow one saved note and finish at once; only a long one shows.
  const running = useLasting(progress?.state === "running", INDEXING_DELAY_MS);
  const active = (initializing || rebuilding || running) && !failure;

  useEffect(() => {
    if (status) recordIndexStatus(status);
  }, [status]);

  useReportBackgroundActivity(
    "index",
    active
      ? {
          title: "Indexing",
          detail:
            (running && progress?.label) || (initializing ? "Preparing index…" : "Updating index…"),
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
      <span className="index-ready-banner__hint">
        {progress?.state === "failed" ? INDEXING_FAILED : failure}
      </span>
    </div>
  );
}
