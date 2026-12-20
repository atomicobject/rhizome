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
// Validation generation tracks background validation runs separately on its own
// coalesce channel so validation bursts never postpone visible committed content.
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
  let activationToken = 0;
  let contentRefetching = 0;
  let wakeValidationOnContentFlush = false;
  const clients = new Set<QueryClient>();
  // Queries currently observed as active, so only inactive -> active transitions trigger catch-up.
  const activeQueries = new WeakSet<Query>();
  // Fetch signals initiated to catch up behind content, kept across sequential composite reads.
  const contentPrioritySignals = new WeakSet<AbortSignal>();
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

  const runContentRefetch = (refetch: () => void) => {
    contentRefetching += 1;

    try {
      refetch();
    } finally {
      contentRefetching -= 1;
    }
  };

  const refetchContent = () => {
    if (wakeValidationOnContentFlush) {
      wakeValidationOnContentFlush = false;
      validationChannel.wakeWaiters();
    }

    runContentRefetch(() => {
      for (const client of clients) {
        // A query with a fetch in flight has its response judged on arrival.
        void client.refetchQueries(
          {
            type: "active",
            predicate: (query) => {
              if (
                query.state.fetchStatus !== "idle" ||
                isValidationSnapshotQuery(query) ||
                !behindContent(query)
              )
                return false;

              // Refetched now, after the move, so it is no longer racing.
              racing.delete(query);

              return true;
            },
          },
          { cancelRefetch: false },
        );
      }
    });
  };

  const refetchQuery = (client: QueryClient, query: Query, contentPriority: boolean) => {
    const trigger = () => {
      void client.refetchQueries(
        {
          type: "active",
          predicate: (candidate) => candidate === query && candidate.state.fetchStatus === "idle",
        },
        { cancelRefetch: false },
      );
    };

    if (contentPriority) {
      racing.delete(query);
      runContentRefetch(trigger);
    } else {
      trigger();
    }
  };

  const refetchValidation = () => {
    for (const client of clients) {
      for (const query of client.getQueryCache().getAll()) {
        if (
          !query.isActive() ||
          query.state.fetchStatus !== "idle" ||
          isValidationSnapshotQuery(query) ||
          !behindValidation(query)
        )
          continue;

        refetchQuery(client, query, behindContent(query));
      }
    }
  };

  const createChannel = (onFlush: () => void, leading: boolean) => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    let microtaskToken = 0;
    let microtaskPending = false;
    let burstStart: number | undefined;
    let lastFlushAt = -Infinity;
    let waiters: Array<() => void> = [];

    const wakeWaiters = () => {
      const ready = waiters;
      waiters = [];

      for (const resolve of ready) resolve();
    };

    const flush = () => {
      clearTimeout(timer);
      timer = undefined;
      microtaskToken += 1;
      microtaskPending = false;
      burstStart = undefined;
      lastFlushAt = Date.now();
      wakeWaiters();
      onFlush();
    };

    const schedule = () => {
      const now = Date.now();

      if (
        leading &&
        timer === undefined &&
        !microtaskPending &&
        now - lastFlushAt >= EVENT_COALESCE_MS
      ) {
        microtaskPending = true;
        const token = ++microtaskToken;
        queueMicrotask(() => {
          if (token === microtaskToken && microtaskPending) flush();
        });

        return;
      }

      if (microtaskPending) return;

      burstStart ??= now;
      clearTimeout(timer);
      const untilMaxWait = burstStart + EVENT_MAX_WAIT_MS - now;
      timer = setTimeout(flush, Math.max(0, Math.min(EVENT_COALESCE_MS, untilMaxWait)));
    };

    const wait = (signal?: AbortSignal) =>
      new Promise<void>((resolve, reject) => {
        if (signal?.aborted) return reject(abortError(signal));

        const onAbort = () => {
          const index = waiters.indexOf(waiter);

          if (index !== -1) waiters.splice(index, 1);

          if (signal) reject(abortError(signal));
        };

        const waiter = () => {
          signal?.removeEventListener("abort", onAbort);
          resolve();
        };

        signal?.addEventListener("abort", onAbort, { once: true });
        waiters.push(waiter);

        if (timer === undefined && !microtaskPending) schedule();
      });

    const stop = () => {
      clearTimeout(timer);
      timer = undefined;
      microtaskToken += 1;
      microtaskPending = false;
      burstStart = undefined;
      lastFlushAt = -Infinity;
    };

    return {
      schedule,
      wait,
      wakeWaiters,
      stop,
      hasPending: () => timer !== undefined || microtaskPending,
    };
  };

  // Committed content flushes on the leading edge from idle so a single edit
  // shows immediately, then coalesces rapid bursts over EVENT_COALESCE_MS up to
  // EVENT_MAX_WAIT_MS. Validation stays trailing-coalesced on its own channel.
  const contentChannel = createChannel(refetchContent, true);
  const validationChannel = createChannel(refetchValidation, false);

  // A racing query without a generation is judged once it settles; stamped
  // queries that settled successfully behind or with conflicting content or
  // validation generations schedule a check to converge. A failed pre-move
  // racing request gets one catch-up check after clearing its racing marker;
  // other failed settlements retain the previous stamped data and do not loop.
  const settled = (query: Query, succeeded: boolean) => {
    if (isValidationSnapshotQuery(query)) return;

    const contentState = inspectResponseGeneration(query.state.data);
    const wasRacing = racing.has(query);

    if (wasRacing) {
      if (contentState.value === undefined) {
        contentChannel.schedule();

        return;
      }

      racing.delete(query);
    }

    const contentBehind =
      contentState.conflict ||
      (current !== undefined && contentState.value !== undefined && contentState.value !== current);

    if (!succeeded) {
      if (wasRacing && contentBehind) contentChannel.schedule();

      return;
    }

    if (contentBehind) contentChannel.schedule();

    if (behindValidation(query)) validationChannel.schedule();
  };

  // Check behind cached queries when an observer becomes active (shown tab,
  // resumed frame, async page module, lazy Suspense child, or enabled toggle).
  const syncActive = (queryClient: QueryClient, query: Query) => {
    if (!query.isActive()) {
      activeQueries.delete(query);

      return;
    }

    if (activeQueries.has(query)) return;
    activeQueries.add(query);

    if (isValidationSnapshotQuery(query)) return;

    const token = activationToken;
    queueMicrotask(() => {
      if (token !== activationToken || !clients.has(queryClient)) return;

      if (!query.isActive() || query.state.fetchStatus !== "idle") return;

      const needsContent = behindContent(query);
      const needsValidation = !validationChannel.hasPending() && behindValidation(query);

      if (!needsContent && !needsValidation) return;

      refetchQuery(queryClient, query, needsContent);
    });
  };

  const adopt = (generation: string | undefined, fromRead: boolean) => {
    if (generation === undefined || generation === current) return;
    const initial = current === undefined;
    current = generation;

    // Learning the frame's first generation from a read is not a write
    // transition, so in-flight queries on mount did not race a move.
    if (fromRead && initial) {
      contentChannel.schedule();

      return;
    }

    movedAt = Date.now();
    racing = new WeakSet();
    wakeValidationOnContentFlush = true;

    for (const client of clients)
      for (const query of client.getQueryCache().getAll())
        if (query.state.fetchStatus === "fetching" && !isValidationSnapshotQuery(query))
          racing.add(query);

    contentChannel.schedule();
  };

  const set = (generation: string | undefined) => {
    adopt(generation, false);
  };

  const adoptValidation = (generation: string | undefined, fromRead: boolean) => {
    if (generation === undefined || generation === currentValidation) return;
    const initial = currentValidation === undefined;
    currentValidation = generation;

    if (!fromRead || !initial) validationEpoch += 1;
    validationChannel.schedule();
  };

  const setValidation = (generation: string | undefined) => {
    adoptValidation(generation, false);
  };

  const read = async <T>(fetch: () => Promise<GenerationRead<T>>, signal?: AbortSignal) => {
    const sent = current;
    const sentValidation = currentValidation;

    const contentPriority =
      contentRefetching > 0 || (signal !== undefined && contentPrioritySignals.has(signal));

    if (contentPriority && signal !== undefined) contentPrioritySignals.add(signal);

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
    // Give content priority when content moved or this fetch is refreshing behind
    // content, so validation bursts cannot leave stale content on screen.
    const preferContent = contentStale || contentPriority || current !== sent;
    await (preferContent ? contentChannel.wait(signal) : validationChannel.wait(signal));
    const next = await fetch();

    if (next.generation !== undefined && current === undefined) adopt(next.generation, true);

    if (next.validationGeneration !== undefined && currentValidation === undefined)
      adoptValidation(next.validationGeneration, true);

    // Applied after a drop, it leaves any already-known generation alone and
    // its query checks again in the next batch.
    const nextContentDiffers = next.generation !== undefined && next.generation !== current;

    const nextValidationDiffers =
      next.validationGeneration !== undefined && next.validationGeneration !== currentValidation;

    if (nextContentDiffers) contentChannel.schedule();

    if (nextValidationDiffers) validationChannel.schedule();

    return next.data;
  };

  return {
    current: () => current,
    currentValidation: () => currentValidation,
    set,
    setValidation,
    read,
    attach: (queryClient) => {
      clients.add(queryClient);

      for (const query of queryClient.getQueryCache().getAll())
        if (query.isActive()) activeQueries.add(query);

      const unsubscribe = queryClient.getQueryCache().subscribe((event) => {
        if (
          event.type === "observerAdded" ||
          event.type === "observerRemoved" ||
          event.type === "observerOptionsUpdated"
        )
          syncActive(queryClient, event.query);
        else if (event.type === "removed") activeQueries.delete(event.query);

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
      activationToken += 1;
      wakeValidationOnContentFlush = false;
      contentChannel.stop();
      validationChannel.stop();
    },
  };
}

/** The generation of this frame; every kit read and freshness listener shares it. */
export const frameGeneration = createFrameGeneration();
