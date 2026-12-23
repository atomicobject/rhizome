// A read the index cannot answer yet is held, not failed: it runs again when the
// index publishes, and slowly by itself in case that event was missed. While it
// waits, `useQueriesHeld` and `useReadHeld` let a page say so.
import type { Query, QueryCache, QueryClient, QueryPersister } from "@tanstack/react-query";
import { useCallback, useSyncExternalStore } from "react";

import { ApiError, getStatus } from "../api/client";
import { isCallable, isJsonObject } from "../api/parse";
import {
  getIndexProgress,
  recordIndexProgress,
  recordIndexStatus,
  resetIndexProgress,
  subscribeIndexProgress,
} from "./indexProgress";
import { INDEX_PROGRESS_EVENT, STREAM_RECONNECTED_EVENT, type VaultEvent } from "./vaultEvents";

export const HOLD_POLL_MS = 5_000;

// How many reads each key holds. A query's key is its hash.
const held = new Map<string, number>();

const heldListeners = new Set<() => void>();

const waiting = new Set<() => void>();

let releases = 0;

/** The key a note pane's reads are held under. */
export const NOTE_READ = "note";

/** Run every held read again now. */
export function releaseIndexHolds() {
  releases += 1;

  for (const wake of waiting) wake();
}

// The index publishes partway through a run, so a new step can free a read too.
let step: string | undefined;

subscribeIndexProgress(() => {
  const progress = getIndexProgress();
  const next = progress ? `${progress.state} ${progress.step ?? ""}` : undefined;

  if (next === step) return;
  step = next;
  releaseIndexHolds();
});

let statusRead: Promise<void> | undefined;

function readProgress() {
  statusRead ??= getStatus()
    .then(recordIndexStatus)
    // The held read reports a server that is gone.
    .catch(() => undefined)
    .finally(() => {
      statusRead = undefined;
    });
}

const RELEASING_EVENTS = new Set(["index.changed", "index.invalidated", "schema.invalidated"]);

function progressOf(data: string | undefined) {
  if (!data) return undefined;

  try {
    const payload: unknown = JSON.parse(data);

    // SAFETY: the server's `index.progress` payload is an IndexProgress, the
    // schema `/api/v1/status` declares; the revision is what orders records.
    return isJsonObject(payload) && isJsonObject(payload.data) && "revision" in payload.data
      ? (payload.data as Parameters<typeof recordIndexProgress>[0])
      : undefined;
  } catch {
    return undefined;
  }
}

/** Follow one vault event. True for a progress event, which nothing else should act on. */
export function observeIndexEvent({ event, data }: VaultEvent) {
  if (event === INDEX_PROGRESS_EVENT) {
    recordIndexProgress(progressOf(data));

    return true;
  }

  if (event === STREAM_RECONNECTED_EVENT) {
    resetIndexProgress();

    if (held.size > 0) readProgress();
    releaseIndexHolds();
  } else if (RELEASING_EVENTS.has(event)) {
    releaseIndexHolds();
  }

  return false;
}

function hold(key: string) {
  const change = (by: number) => {
    const count = (held.get(key) ?? 0) + by;

    if (count > 0) held.set(key, count);
    else held.delete(key);
    notifyHeld();
  };

  change(1);

  return () => change(-1);
}

function nextRelease(signal?: AbortSignal) {
  return new Promise<void>((resolve, reject) => {
    const stop = () => {
      clearTimeout(timer);
      waiting.delete(wake);
      signal?.removeEventListener("abort", abort);
    };

    const wake = () => {
      stop();
      resolve();
    };

    const abort = () => {
      stop();
      reject(signal?.reason ?? new DOMException("Aborted", "AbortError"));
    };

    const timer = setTimeout(() => {
      readProgress();
      wake();
    }, HOLD_POLL_MS);

    if (signal?.aborted) return abort();
    waiting.add(wake);
    signal?.addEventListener("abort", abort, { once: true });
  });
}

/**
 * `run`, held under `key` while the index cannot answer it. `signal` is asked
 * for only once the read is held, because reading a query's signal makes
 * React Query cancel that query when its page goes away.
 */
export async function holdIndexRead<T>(
  run: () => T | Promise<T>,
  key: string,
  signal: () => AbortSignal | undefined,
): Promise<T> {
  let release: (() => void) | undefined;

  try {
    for (;;) {
      const releasesSeen = releases;

      try {
        return await run();
      } catch (error) {
        if (!(error instanceof ApiError && error.code === "INDEX_INITIALIZING")) throw error;

        if (!release) {
          release = hold(key);
          readProgress();
        }

        signal()?.throwIfAborted();

        // The index may have published while the refusal was on its way.
        if (releasesSeen === releases) await nextRelease(signal());
        // Its page may have closed since the release.
        signal()?.throwIfAborted();
      }
    }
  } finally {
    release?.();
  }
}

/** A signal that aborts with the first of `signals`. */
function firstAbort(signals: readonly (AbortSignal | undefined)[]) {
  const first = new AbortController();

  for (const signal of signals) {
    if (signal?.aborted) first.abort(signal.reason);
    signal?.addEventListener("abort", () => first.abort(signal.reason), {
      once: true,
      signal: first.signal,
    });
  }

  return first.signal;
}

type Owner = { key: string; signal: (own: AbortSignal | undefined) => AbortSignal };

// The query starting its read now, which owns the direct reads it makes.
let startingQuery: Owner | undefined;

// The page on screen. An experience's frame has several; any other has one.
let directPage = "";

// The pages a direct read has given something to show.
const directAnswered = new Set<string>();

const directKey = (page: string) => `direct ${page}`;

function notifyHeld() {
  for (const listener of heldListeners) listener();
}

/** Say which of a frame's pages is on screen, and which it still keeps. */
export function showDirectReadPage(page: string, kept: readonly string[]) {
  directPage = page;

  for (const answered of directAnswered)
    if (!kept.includes(answered)) directAnswered.delete(answered);
  notifyHeld();
}

/**
 * `run`, a view's own read outside the query hooks, held while the index cannot
 * answer it. A read that a query starts is held as that query's, because the
 * query knows which page waits and when it closes. Any other belongs to the
 * page on screen.
 */
export function holdDirectRead<T>(run: () => Promise<T>, signal?: AbortSignal): Promise<T> {
  const query = startingQuery;

  if (query) {
    let stop: AbortSignal | undefined;
    const read = holdIndexRead(run, query.key, () => (stop ??= query.signal(signal)));

    // The query may end before it awaits this read, which then ends too.
    read.catch(() => undefined);

    return read;
  }

  const page = directPage;

  return holdIndexRead(run, directKey(page), () => signal).then((answer) => {
    directAnswered.add(page);
    notifyHeld();

    return answer;
  });
}

const holdQuery: QueryPersister = (queryFn, context, query) => {
  const shown = query.getObserversCount() > 0;

  const querySignal = () => {
    // React Query lets a read that ignores its signal finish after its page
    // goes away. A held one would run again for nobody.
    if (shown && query.getObserversCount() === 0)
      void query.cancel({ revert: true }).catch(() => undefined);

    return context.signal;
  };

  const start = async () => {
    // Direct reads still held when this attempt ends would run again for nobody.
    const attempt = new AbortController();
    const outer = startingQuery;

    try {
      let answer: unknown;

      try {
        startingQuery = {
          key: query.queryHash,
          signal: (own) => firstAbort([querySignal(), attempt.signal, own]),
        };
        answer = queryFn(context);
      } finally {
        startingQuery = outer;
      }

      return await answer;
    } finally {
      attempt.abort();
    }
  };

  return holdIndexRead(start, query.queryHash, querySignal);
};

/** `meta` for a query beside the page's own content, such as a cell's choices, which never covers it. */
export const BESIDE_PAGE = { indexingPage: null };

/** Hold every query `client` reads that the index cannot answer yet. */
export function holdIndexQueries(client: QueryClient) {
  const defaults = client.getDefaultOptions();
  client.setDefaultOptions({
    ...defaults,
    queries: { ...defaults.queries, persister: holdQuery },
  });

  return client;
}

function subscribeHeld(listener: () => void) {
  heldListeners.add(listener);

  return () => {
    heldListeners.delete(listener);
  };
}

/** Whether a read is held under any of `keys`. */
export function useReadHeld(...keys: string[]) {
  const anyHeld = () => keys.some((key) => held.has(key));

  return useSyncExternalStore(subscribeHeld, anyHeld, anyHeld);
}

/**
 * Whether a component is waiting on a held query with nothing to show for it.
 * A query refreshing content already on screen does not count. `page` limits
 * this to the queries read inside one `IndexingScope`. A frame also waits on a
 * held direct read while no read has given its page anything to show.
 */
export function useQueriesHeld(cache: QueryCache, page?: string) {
  const subscribe = useCallback(
    (listener: () => void) => {
      const stops = [subscribeHeld(listener), cache.subscribe(listener)];

      return () => {
        for (const stop of stops) stop();
      };
    },
    [cache],
  );

  const waits = (query: Query) =>
    query.observers.some((observer) => {
      const { enabled, meta } = observer.options;

      return (
        (page === undefined ? meta?.indexingPage !== null : meta?.indexingPage === page) &&
        (isCallable(enabled) ? enabled(query) : enabled) !== false &&
        observer.getCurrentResult().data === undefined
      );
    });

  const anyWaiting = () => {
    // A query that nothing observes was fetched by view code, like a direct read.
    const directHeld = () =>
      held.has(directKey(directPage)) ||
      [...held.keys()].some((hash) => cache.get(hash)?.getObserversCount() === 0);

    if (
      page === undefined &&
      directHeld() &&
      !directAnswered.has(directPage) &&
      !cache
        .getAll()
        .some((query) => query.getObserversCount() > 0 && query.state.status !== "pending")
    )
      return true;

    for (const hash of held.keys()) {
      const query = cache.get(hash);

      if (query && waits(query)) return true;
    }

    return false;
  };

  return useSyncExternalStore(subscribe, anyWaiting, anyWaiting);
}
