import {
  useQueryClient,
  type Query,
  type QueryFilters,
  type QueryKey,
} from "@tanstack/react-query";
import { useEffect } from "react";

import { getPublicEventsUrl } from "../api/client";
import { openReconnectingEventSource } from "../api/eventStream";
import { isCallable, isString } from "../api/parse";
import { isValidationSnapshotQuery, queryKeys } from "../api/queryKeys";
import { recordReconnect } from "../diagnostics/clientMetrics";
import { trackRefresh } from "../diagnostics/refreshChurn";
import { observeIndexEvent } from "./indexHold";
import {
  initialState,
  step,
  type Command,
  type Event as MachineEvent,
  type Timer,
} from "./vaultInvalidationMachine";
import { advanceVaultIndexRevision } from "./vaultIndexRevision";
import {
  INDEX_EVENTS,
  STREAM_RECONNECTED_EVENT,
  VALIDATION_EVENTS,
  VAULT_EVENTS,
  publishVaultEvent,
  type VaultEvent,
} from "./vaultEvents";

// The global graph response is multi-megabyte and re-laid out on arrival, so a
// burst of index epochs must not refetch it once per epoch.
// ponytail: time-based coalescing because no browser-visible endpoint exposes
// the server's graph_web_revision; compare revisions instead once one does.
const GLOBAL_GRAPH_INVALIDATE_DELAY_MS = 5_000;

// One save publishes several index events a few hundred milliseconds apart:
// the watcher batch, then one per derived domain. The first refetches at once;
// later ones in the window refetch once when it closes.
const INDEX_INVALIDATE_WINDOW_MS = 750;

const TIMER_DELAY_MS: Record<Timer, number> = {
  indexWindow: INDEX_INVALIDATE_WINDOW_MS,
  graphRefresh: GLOBAL_GRAPH_INVALIDATE_DELAY_MS,
};

const announce = (event: VaultEvent) => {
  observeIndexEvent(event);
  publishVaultEvent(event);
};

const isGlobalGraphQuery = (query: { queryKey: QueryKey }) =>
  query.queryKey[1] === "graph" && query.queryKey[2] === "global";

/**
 * Converts the vault-wide SSE stream into cache invalidation. The stream is a
 * freshness signal only; HTTP/query responses remain the source of truth.
 */
export function VaultInvalidationBridge() {
  const queryClient = useQueryClient();

  useEffect(() => {
    if (typeof EventSource === "undefined") return;

    const cache = queryClient.getQueryCache();

    const globalGraphQueries = {
      queryKey: queryKeys.graph.all(),
      predicate: isGlobalGraphQuery,
    };

    const cancelGlobalGraphReads = () =>
      queryClient.cancelQueries({ ...globalGraphQueries, fetchStatus: "fetching" });

    // Initial queries otherwise reuse an in-flight response from before this index event.
    const cancelLinkTargetReads = () =>
      queryClient.cancelQueries({
        queryKey: queryKeys.nodes.linkTargets(),
        fetchStatus: "fetching",
      });

    const cancelRecentReads = () =>
      queryClient.cancelQueries({
        queryKey: queryKeys.ontology.recentAll(),
        fetchStatus: "fetching",
      });

    const indexQueries = {
      queryKey: queryKeys.all,
      predicate: (query: Query) => !isGlobalGraphQuery(query) && !isValidationSnapshotQuery(query),
    };

    const validationQueries = {
      queryKey: queryKeys.validationAll(),
      predicate: (query: Query) => !isValidationSnapshotQuery(query),
    };

    // A first read still in flight has no data, so invalidating joins it
    // instead of starting a new read. Its answer may predate the event, so
    // read it again once it settles.
    const rereadFirstReads = (filters: QueryFilters) => {
      for (const query of cache.findAll({ ...filters, fetchStatus: "fetching" })) {
        if (query.state.data !== undefined) continue;

        const refetch = () =>
          queryClient.invalidateQueries(
            { queryKey: query.queryKey, exact: true },
            // Two events during one read share the replacement read.
            { cancelRefetch: false },
          );

        void query.promise?.then(refetch, refetch);
      }
    };

    const statusQuery = { queryKey: queryKeys.status() };

    const run = (command: Command) => {
      switch (command.type) {
        case "advanceIndexRevision":
          advanceVaultIndexRevision();
          break;
        case "refetchIndex":
          void cancelLinkTargetReads();
          void cancelRecentReads();
          trackRefresh(cache, [indexQueries]);
          rereadFirstReads(indexQueries);
          void queryClient.invalidateQueries(indexQueries);
          break;
        case "refetchValidation":
          trackRefresh(cache, [validationQueries, statusQuery]);
          void queryClient.invalidateQueries(validationQueries);
          void queryClient.invalidateQueries(statusQuery);
          break;
        case "refreshGraph":
          void cancelGlobalGraphReads();
          trackRefresh(cache, [globalGraphQueries]);
          void queryClient.invalidateQueries(globalGraphQueries);
          break;
        case "refreshAll":
          // A restarted runtime may use a rebuilt database with reused generation numbers.
          if (hasFailed) recordReconnect();
          hasFailed = false;
          void cancelGlobalGraphReads();
          void cancelLinkTargetReads();
          void cancelRecentReads();
          trackRefresh(cache, [{ queryKey: queryKeys.all }]);

          rereadFirstReads({ queryKey: queryKeys.all });
          void queryClient.invalidateQueries({ queryKey: queryKeys.all });
          announce({ event: STREAM_RECONNECTED_EVENT });
          break;
        case "startTimer":
          timers.set(
            command.timer,
            setTimeout(() => {
              timers.delete(command.timer);
              dispatch({ type: "timerFired", timer: command.timer });
            }, TIMER_DELAY_MS[command.timer]),
          );
          break;
        case "cancelTimer":
          clearTimeout(timers.get(command.timer));
          timers.delete(command.timer);
          break;
      }
    };

    let state = initialState;
    // A stream was lost, rather than given up while the page was hidden.
    let hasFailed = false;
    const timers = new Map<Timer, ReturnType<typeof setTimeout>>();

    const dispatch = (event: MachineEvent) => {
      const [next, commands] = step(state, event);
      state = next;

      for (const command of commands) run(command);
    };

    const stop = openReconnectingEventSource(getPublicEventsUrl(), (source, reconnected) => {
      // Also after a hidden page gave its stream up, which is no error.
      if (reconnected) dispatch({ type: "streamFailed" });

      if (!isCallable(source.addEventListener)) {
        source.close();

        return;
      }

      source.addEventListener("open", () => dispatch({ type: "streamOpened" }));
      // Every error, including one the browser retries by itself, means events may be lost.
      source.addEventListener("error", () => {
        hasFailed = true;
        dispatch({ type: "streamFailed" });
      });

      for (const event of INDEX_EVENTS) {
        source.addEventListener(event, () => dispatch({ type: "indexEvent" }));
      }

      for (const event of VALIDATION_EVENTS) {
        source.addEventListener(event, () => dispatch({ type: "validationEvent" }));
      }

      // Framed custom views open no stream of their own; their frames forward these.
      for (const event of VAULT_EVENTS) {
        source.addEventListener(event, ({ data }: MessageEvent) =>
          announce(isString(data) && data ? { event, data } : { event }),
        );
      }
    });

    return () => {
      for (const timer of timers.values()) clearTimeout(timer);
      stop();
    };
  }, [queryClient]);

  return null;
}
