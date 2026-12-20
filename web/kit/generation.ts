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

import { isValidationSnapshotQuery } from "../src/api/queryKeys";
import { inspectResponseGeneration, inspectResponseValidationGeneration } from "./coverage";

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
  /** Adopt a validation generation; refetches only queries carrying a validation generation. */
  setValidation: (generation: string | undefined) => void;
  /** Read through the rule: drop a response that raced a newer generation and read once more. */
  read: <T>(fetch: () => Promise<GenerationRead<T>>, signal?: AbortSignal) => Promise<T>;
  /** Check visible queries in the next batch, as when a hidden page is shown. */
  schedule: () => void;
  /** Check newly visible active queries immediately without waiting for the burst window. */
  flushNow: () => void;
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

    return validationState.value !== undefined && validationState.value !== currentValidation;
  };

  const refetchContent = () => {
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
  };

  const refetchValidation = () => {
    for (const client of clients) {
      void client.refetchQueries(
        {
          type: "active",
          predicate: (query) =>
            query.state.fetchStatus === "idle" &&
            !isValidationSnapshotQuery(query) &&
            behindValidation(query),
        },
        { cancelRefetch: false },
      );
    }
  };

  const createChannel = (onFlush: () => void, leading: boolean) => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    let microtaskToken = 0;
    let microtaskPending = false;
    let burstStart: number | undefined;
    let lastFlushAt = -Infinity;
    let waiters: Array<() => void> = [];

    const flush = () => {
      clearTimeout(timer);
      timer = undefined;
      microtaskToken += 1;
      microtaskPending = false;
      burstStart = undefined;
      lastFlushAt = Date.now();
      const ready = waiters;
      waiters = [];

      for (const resolve of ready) resolve();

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
  // validation generations schedule a check to converge. Failed settlements
  // retain the previous stamped data and must not trigger an infinite retry loop.
  const settled = (query: Query, succeeded: boolean) => {
    if (isValidationSnapshotQuery(query)) return;

    const contentState = inspectResponseGeneration(query.state.data);

    if (racing.has(query)) {
      if (contentState.value === undefined) {
        contentChannel.schedule();

        return;
      }

      racing.delete(query);
    }

    if (!succeeded) return;

    if (
      contentState.conflict ||
      (current !== undefined && contentState.value !== undefined && contentState.value !== current)
    ) {
      contentChannel.schedule();
    }

    if (behindValidation(query)) {
      validationChannel.schedule();
    }
  };

  const schedule = () => {
    contentChannel.schedule();
    validationChannel.schedule();
  };

  const flushNow = () => {
    refetchContent();

    if (!validationChannel.hasPending()) refetchValidation();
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

    for (const client of clients)
      for (const query of client.getQueryCache().getAll())
        if (query.state.fetchStatus === "fetching" && !isValidationSnapshotQuery(query))
          racing.add(query);

    contentChannel.schedule();
  };

  const set = (generation: string | undefined) => {
    adopt(generation, false);
  };

  const setValidation = (generation: string | undefined) => {
    if (generation === undefined || generation === currentValidation) return;
    currentValidation = generation;
    validationChannel.schedule();
  };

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
      setValidation(first.validationGeneration);

      return first.data;
    }

    // Stale: a generation moved while this read was out, to another value.
    await (contentStale ? contentChannel.wait(signal) : validationChannel.wait(signal));
    const next = await fetch();

    if (next.generation !== undefined && current === undefined) adopt(next.generation, true);

    if (next.validationGeneration !== undefined && currentValidation === undefined)
      setValidation(next.validationGeneration);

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
    schedule,
    flushNow,
    attach: (queryClient) => {
      clients.add(queryClient);

      const unsubscribe = queryClient.getQueryCache().subscribe((event) => {
        if (event.type === "updated" && ["success", "error"].includes(event.action.type))
          settled(event.query, event.action.type === "success");
      });

      return () => {
        unsubscribe();
        clients.delete(queryClient);
      };
    },
    stop: () => {
      contentChannel.stop();
      validationChannel.stop();
    },
  };
}

/** The generation of this frame; every kit read and freshness listener shares it. */
export const frameGeneration = createFrameGeneration();
