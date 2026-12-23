import { useEffect } from "react";

import type { StatusResponse } from "../api/types";
import { recordIndexProgress, useIndexProgress } from "../query/indexProgress";
import { useReportBackgroundActivity } from "./backgroundActivity";
import { INDEXING_DELAY_MS, useLasting } from "./IndexingCover";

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
  // A startup index that failed (one this build cannot read, say) never
  // becomes ready, so it reads as a failure, not as endless preparation.
  const failure = initializing ? status.indexError : undefined;

  const progress = useIndexProgress();
  // Most indexes follow one saved note and finish at once; only a long one shows.
  const running = useLasting(progress?.state === "running", INDEXING_DELAY_MS);
  const active = (initializing || rebuilding || running) && !failure;

  useEffect(() => recordIndexProgress(status?.indexProgress), [status?.indexProgress]);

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
      <span className="index-ready-banner__hint">{failure}</span>
    </div>
  );
}
