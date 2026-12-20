// The index generation a frame last saw, and the rule that keeps every visible
// query at it (SPEC-0136 R4).
//
// The generation moves with every event, resume message, and applied
// response. A response read while it moved, at a different generation, is
// dropped and read once more; that second response is applied whatever it
// says, so a burst of writes delays a query but never starves it. Whenever the
// generation moves, every visible idle query answered at another generation
// refetches once, coalesced into one batch. A query whose responses name no
// generation is behind when it last settled before the move, or when its fetch
// was in flight at the move, since that response may predate it.
//
// Validation generation tracks background validation runs separately: moving it
// refetches active queries carrying a validation generation, plus unstamped
// validation and display-group queries.
import type { Query, QueryClient } from "@tanstack/react-query";

import { isValidationSnapshotQuery, queryKeys } from "../src/api/queryKeys";
import { inspectResponseGeneration, inspectResponseValidationGeneration } from "./coverage";

const DISPLAY_GROUPS_KEY = [...queryKeys.all, "display-groups"] as const;

const VALIDATION_KEY = queryKeys.validationAll();

const startsWith = (query: Query, prefix: readonly string[]) =>
  prefix.every((part, index) => query.queryKey[index] === part);

const isUnstampedValidationQuery = (query: Query) =>
  !isValidationSnapshotQuery(query) &&
  (startsWith(query, VALIDATION_KEY) || startsWith(query, DISPLAY_GROUPS_KEY));

/**
 * A burst refreshes once this long after its last change. A refresh cancels
 * in-flight fetches, so waiting for the gap keeps a steady burst from
 * restarting a slow query forever.
 */
export const EVENT_COALESCE_MS = 150;

/** A burst that never pauses still refreshes this often. */
export const EVENT_MAX_WAIT_MS = 1000;

export type GenerationRead<T> = {
  data: T;
  generation?: string;
  validationGeneration?: string;
};

export type FrameGeneration = {
  /** The generation the frame last saw; undefined until the server names one. */
  current: () => string | undefined;
  /** The validation generation the frame last saw; undefined until the server names one. */
  currentValidation: () => string | undefined;
  /** Adopt a generation from an event, resume or location message, or reconnect. */
  set: (generation: string | undefined) => void;
  /** Adopt a validation generation; refetches active validation-stamped, validation, and display-group queries. */
  setValidation: (generation: string | undefined) => void;
  /** Read through the rule: drop a response that raced a newer generation and read once more. */
  read: <T>(fetch: () => Promise<GenerationRead<T>>, signal?: AbortSignal) => Promise<T>;
  /** Check visible queries in the next batch, as when a hidden page is shown. */
  schedule: () => void;
  /** Keep this client's visible queries at the current generation; returns a detach. */
  attach: (queryClient: QueryClient) => () => void;
  stop: () => void;
};

const abortError = (signal: AbortSignal) =>
  signal.reason instanceof Error ? signal.reason : new DOMException("Aborted", "AbortError");

export function createFrameGeneration(): FrameGeneration {
  let current: string | undefined;
  let currentValidation: string | undefined;
  // When the generation last moved, for queries whose data carries none.
  let movedAt = 0;
  // Monotonic epoch for unstamped validation-class queries (validation envelope and display groups).
  let validationEpoch = 0;
  // Starting epoch of an in-flight unstamped validation fetch; promoted only on success.
  const validationPendingEpoch = new WeakMap<Query, number>();
  // Latest epoch at which an unstamped validation query successfully settled.
  const validationSettledEpoch = new WeakMap<Query, number>();
  let timer: ReturnType<typeof setTimeout> | undefined;
  let burstStart: number | undefined;
  let waiters: Array<() => void> = [];
  const clients = new Set<QueryClient>();
  // Queries with a fetch in flight when the generation last moved.
  let racing = new WeakSet<Query>();

  const behindContent = (query: Query) => {
    const contentState = inspectResponseGeneration(query.state.data);

    if (contentState.conflict) return true;

    if (current === undefined) return false;

    if (contentState.value !== undefined) return contentState.value !== current;

    return (
      racing.has(query) || Math.max(query.state.dataUpdatedAt, query.state.errorUpdatedAt) < movedAt
    );
  };

  const behindValidation = (query: Query) => {
    const validationState = inspectResponseValidationGeneration(query.state.data);

    if (validationState.conflict) return true;

    if (currentValidation === undefined) return false;

    if (validationState.value !== undefined) return validationState.value !== currentValidation;

    return (
      validationEpoch > 0 &&
      isUnstampedValidationQuery(query) &&
      (validationSettledEpoch.get(query) ?? -1) < validationEpoch
    );
  };

  const behind = (query: Query) => {
    if (isValidationSnapshotQuery(query)) return false;

    return behindContent(query) || behindValidation(query);
  };

  // A racing query without a generation is judged once it settles; stamped
  // queries that settled successfully behind or with conflicting content or
  // validation generations schedule a check to converge. Failed settlements
  // retain the previous stamped data and must not trigger an infinite retry loop.
  const settled = (query: Query, succeeded: boolean) => {
    const contentState = inspectResponseGeneration(query.state.data);

    if (racing.has(query)) {
      if (contentState.value === undefined) {
        schedule();

        return;
      }

      racing.delete(query);
    }

    if (!succeeded) return;

    if (
      !isValidationSnapshotQuery(query) &&
      (contentState.conflict ||
        (current !== undefined &&
          contentState.value !== undefined &&
          contentState.value !== current) ||
        behindValidation(query))
    ) {
      schedule();
    }
  };

  const flush = () => {
    timer = undefined;
    burstStart = undefined;
    const ready = waiters;
    waiters = [];

    for (const resolve of ready) resolve();

    for (const client of clients) {
      // A query with a fetch in flight has its response judged on arrival.
      void client.refetchQueries(
        {
          type: "active",
          predicate: (query) => {
            if (query.state.fetchStatus !== "idle" || !behind(query)) return false;

            // Refetched now, after the move, so it is no longer racing.
            racing.delete(query);

            return true;
          },
        },
        { cancelRefetch: false },
      );
    }
  };

  const schedule = () => {
    burstStart ??= Date.now();
    clearTimeout(timer);
    const untilMaxWait = burstStart + EVENT_MAX_WAIT_MS - Date.now();
    timer = setTimeout(flush, Math.max(0, Math.min(EVENT_COALESCE_MS, untilMaxWait)));
  };

  const adopt = (generation: string | undefined, fromRead: boolean) => {
    if (generation === undefined || generation === current) return;
    const initial = current === undefined;
    current = generation;

    // Learning the frame's first generation from a read is not a write
    // transition, so in-flight queries on mount did not race a move.
    if (fromRead && initial) {
      schedule();

      return;
    }

    movedAt = Date.now();
    racing = new WeakSet();

    for (const client of clients)
      for (const query of client.getQueryCache().getAll())
        if (query.state.fetchStatus === "fetching") racing.add(query);

    schedule();
  };

  const set = (generation: string | undefined) => {
    adopt(generation, false);
  };

  const adoptValidation = (generation: string | undefined, fromRead: boolean) => {
    if (generation === undefined || generation === currentValidation) return;
    const initial = currentValidation === undefined;
    currentValidation = generation;

    if (fromRead && initial) {
      schedule();

      return;
    }

    validationEpoch += 1;
    schedule();
  };

  const setValidation = (generation: string | undefined) => {
    adoptValidation(generation, false);
  };

  const nextBatch = (signal?: AbortSignal) =>
    new Promise<void>((resolve, reject) => {
      if (signal?.aborted) return reject(abortError(signal));

      const onAbort = () => {
        if (signal) reject(abortError(signal));
      };

      signal?.addEventListener("abort", onAbort, { once: true });
      waiters.push(() => {
        signal?.removeEventListener("abort", onAbort);
        resolve();
      });
      schedule();
    });

  const read = async <T>(fetch: () => Promise<GenerationRead<T>>, signal?: AbortSignal) => {
    const sent = current;
    const sentValidation = currentValidation;
    const first = await fetch();

    const contentStale =
      first.generation !== undefined && current !== sent && first.generation !== current;

    const validationStale =
      first.validationGeneration !== undefined &&
      currentValidation !== sentValidation &&
      first.validationGeneration !== currentValidation;

    if (!contentStale && !validationStale) {
      adopt(first.generation, true);
      adoptValidation(first.validationGeneration, true);

      return first.data;
    }

    // Stale: a generation moved while this read was out, to another value.
    await nextBatch(signal);
    const next = await fetch();

    if (next.generation !== undefined && current === undefined) adopt(next.generation, true);

    if (next.validationGeneration !== undefined && currentValidation === undefined)
      adoptValidation(next.validationGeneration, true);

    // Applied after a drop, it leaves any already-known generation alone and
    // its query checks again in the next batch.
    const nextContentDiffers = next.generation !== undefined && next.generation !== current;

    const nextValidationDiffers =
      next.validationGeneration !== undefined && next.validationGeneration !== currentValidation;

    if (nextContentDiffers || nextValidationDiffers) schedule();

    return next.data;
  };

  return {
    current: () => current,
    currentValidation: () => currentValidation,
    set,
    setValidation,
    read,
    schedule,
    attach: (queryClient) => {
      clients.add(queryClient);

      const unsubscribe = queryClient.getQueryCache().subscribe((event) => {
        if (event.type !== "updated") return;

        if (event.action.type === "fetch") {
          if (isUnstampedValidationQuery(event.query))
            validationPendingEpoch.set(event.query, validationEpoch);

          return;
        }

        if (event.action.type === "success") {
          if (isUnstampedValidationQuery(event.query)) {
            const started = validationPendingEpoch.get(event.query);
            validationPendingEpoch.delete(event.query);

            if (started !== undefined) validationSettledEpoch.set(event.query, started);
          }

          settled(event.query, true);

          return;
        }

        if (event.action.type === "error") {
          validationPendingEpoch.delete(event.query);
          settled(event.query, false);

          return;
        }

        if (event.query.state.fetchStatus === "idle") validationPendingEpoch.delete(event.query);
      });

      return () => {
        unsubscribe();
        clients.delete(queryClient);
      };
    },
    stop: () => {
      clearTimeout(timer);
      timer = undefined;
      burstStart = undefined;
    },
  };
}

/** The generation of this frame; every kit read and freshness listener shares it. */
export const frameGeneration = createFrameGeneration();
