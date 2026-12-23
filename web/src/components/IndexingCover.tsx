import { hashKey, QueryClient, QueryClientContext, useQueryClient } from "@tanstack/react-query";
import { createContext, use, useEffect, useId, useMemo, useState, type ReactNode } from "react";

import { retryIndex } from "../api/client";
import { queryKeys } from "../api/queryKeys";
import { NOTE_READ, releaseIndexHolds, useQueriesHeld, useReadHeld } from "../query/indexHold";
import { useFirstIndex, useIndexProgress, type IndexProgress } from "../query/indexProgress";

const SUMMARY_HASH = hashKey(queryKeys.ontology.summary());

/** A wait shorter than this shows nothing. */
export const INDEXING_DELAY_MS = 500;

/** What every surface says first about a failed run. */
export const INDEXING_FAILED = "Your notes could not be indexed";

/** True once `active` has lasted `ms`, and false as soon as it ends. */
export function useLasting(active: boolean, ms: number) {
  const [lasted, setLasted] = useState(false);

  useEffect(() => {
    if (!active) return;
    const timer = setTimeout(() => setLasted(true), ms);

    return () => {
      clearTimeout(timer);
      setLasted(false);
    };
  }, [active, ms]);

  return active && lasted;
}

function formatElapsed(ms: number) {
  const seconds = Math.max(0, Math.floor(ms / 1000));
  const pad = (value: number) => String(value).padStart(2, "0");
  const minutes = Math.floor(seconds / 60);
  const hours = Math.floor(minutes / 60);

  return hours > 0
    ? `${hours}:${pad(minutes % 60)}:${pad(seconds % 60)}`
    : `${minutes}:${pad(seconds % 60)}`;
}

function Elapsed({ since }: { since: number }) {
  const [now, setNow] = useState(Date.now);

  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);

    return () => clearInterval(timer);
  }, []);

  return <span className="indexing-meter__elapsed">{formatElapsed(now - since)} elapsed</span>;
}

/** The bar, the step's counts, and the time so far. `progress` is null when no run is known. */
export function IndexingMeter({ progress }: { progress: IndexProgress | null }) {
  const [shownAt] = useState(Date.now);
  const { done = 0, percent = 0, total, startedAt } = progress ?? {};
  const counts = total ? `${done.toLocaleString()} of ${total.toLocaleString()}` : null;

  return (
    <div className="indexing-meter">
      <div
        className="indexing-meter__bar"
        role="progressbar"
        aria-label="Indexing progress"
        {...(counts
          ? {
              "aria-valuemin": 0,
              "aria-valuemax": 100,
              "aria-valuenow": Math.round(percent),
              "aria-valuetext": counts,
            }
          : {})}
      >
        <span style={counts ? { inlineSize: `${percent}%` } : undefined} />
      </div>
      {/* The progress bar gives assistive technology the counts, without a
          running commentary in the live region around it. */}
      <div className="indexing-meter__facts" aria-hidden="true">
        <span>{counts}</span>
        <Elapsed since={startedAt ? Date.parse(startedAt) : shownAt} />
      </div>
    </div>
  );
}

function IndexingFailure({ progress }: { progress: IndexProgress }) {
  // The record that failed, once Retry was pressed for it.
  const [retried, setRetried] = useState<number>();
  // Why the server would not start a retry.
  const [refusal, setRefusal] = useState<string>();
  const retrying = retried === progress.revision;

  const retry = async () => {
    setRetried(progress.revision);
    setRefusal(undefined);

    try {
      await retryIndex();
      releaseIndexHolds();
    } catch (error) {
      setRetried(undefined);
      setRefusal(error instanceof Error ? error.message : String(error));
    }
  };

  return (
    <>
      <div role="alert">
        <p className="indexing-display__title">{INDEXING_FAILED}</p>
        <p className="indexing-display__step">
          {refusal ? "The retry did not start. Try again in a moment." : "The notes are unchanged."}
        </p>
      </div>
      <details className="indexing-display__details">
        <summary>Details</summary>
        <p>{refusal ?? progress.error}</p>
      </details>
      <button
        type="button"
        className="indexing-display__retry"
        disabled={retrying}
        onClick={() => void retry()}
      >
        {retrying ? "Retrying…" : "Retry"}
      </button>
    </>
  );
}

/** What stands in for content that waits on the index. */
export function IndexingDisplay({ className }: { className?: string }) {
  const progress = useIndexProgress();
  const running = progress?.state === "running" ? progress : null;

  return (
    <div className={className} data-testid="indexing-display">
      <section className="indexing-display" aria-label="Indexing">
        {progress?.state === "failed" ? (
          <IndexingFailure progress={progress} />
        ) : (
          <>
            <div role="status">
              <p className="indexing-display__title">Indexing your notes</p>
              <p className="indexing-display__step">{running?.label ?? "Getting ready"}</p>
            </div>
            <IndexingMeter progress={running} />
          </>
        )}
      </section>
    </div>
  );
}

const ScopeContext = createContext<string | undefined>(undefined);

/** Marks the queries read below it as one page's, for `IndexingContent`. */
export function IndexingScope({ children }: { children: ReactNode }) {
  const parent = useQueryClient();
  const page = useId();

  const client = useMemo(() => {
    const defaults = parent.getDefaultOptions();
    const meta = { ...defaults.queries?.meta, indexingPage: page };

    return new QueryClient({
      queryCache: parent.getQueryCache(),
      mutationCache: parent.getMutationCache(),
      defaultOptions: { ...defaults, queries: { ...defaults.queries, meta } },
    });
  }, [parent, page]);

  return (
    <QueryClientContext value={client}>
      <ScopeContext value={page}>{children}</ScopeContext>
    </QueryClientContext>
  );
}

/**
 * Page content, covered by the indexing display while a query of its scope (in
 * a view's frame, any query) waits on the index with nothing to show. The
 * nearest positioned ancestor bounds the cover. A first index hides the content
 * behind the cover, since all it could say is that it is loading.
 */
export function IndexingContent({
  children,
  coverClass = "indexing-cover",
}: {
  children: ReactNode;
  coverClass?: string;
}) {
  const waiting = useQueriesHeld(useQueryClient().getQueryCache(), use(ScopeContext));
  const covered = useLasting(waiting, INDEXING_DELAY_MS);
  const firstIndex = useFirstIndex();

  return (
    <>
      <div className="indexing-content" inert={covered}>
        {children}
      </div>
      {covered && (
        <IndexingDisplay className={firstIndex ? `${coverClass} indexing-opaque` : coverClass} />
      )}
    </>
  );
}

/** A page whose whole panel is its content. */
export function IndexingPage({ children }: { children: ReactNode }) {
  return (
    <IndexingScope>
      <IndexingContent>{children}</IndexingContent>
    </IndexingScope>
  );
}

/** Part of a page that can wait on the index while the rest stays readable. */
export function IndexingSection({ children }: { children: ReactNode }) {
  return (
    <IndexingScope>
      <IndexingContent coverClass="indexing-inline">{children}</IndexingContent>
    </IndexingScope>
  );
}

/**
 * A note's loading state, `children`, until the note has waited on the index,
 * itself or for the vault's types. Notes the index can read are never covered.
 */
export function IndexingNote({ children }: { children: ReactNode }) {
  const waiting = useReadHeld(NOTE_READ, SUMMARY_HASH);

  return useLasting(waiting, INDEXING_DELAY_MS) ? (
    <IndexingDisplay className="indexing-inline" />
  ) : (
    children
  );
}
