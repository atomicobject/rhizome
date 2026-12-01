import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useState } from "react";

import { ApiError } from "../../api/client";
import { getAgentSession, getAgentSessionTree } from "../../api/internalAgentClient";
import { queryKeys } from "../../api/queryKeys";
import type { AgentEvent, AgentSessionsResponse } from "../../api/types";
import { dropDrafts, pruneDrafts } from "./attentionStore";
import { applyTreeEvents, recordTreeEvent, requestKey } from "./subagentTree";

type StreamLog = { rootID: string; log: Map<string, AgentEvent> };

/**
 * A root conversation's subagents and open descendant requests: the tree
 * snapshot, then the updates the root's own stream carries after its cursor.
 * Pass `applyEvent` to that root's `useAgentThread`, so the conversation
 * keeps one stream for the root. The snapshot is read only once the root has
 * subagents (its session's rollup), the stream reports one, or a subagent is
 * `opening`, so a chat without subagents makes no extra request.
 */
export function useSubagentTree(rootID: string, opening: boolean) {
  const [stream, setStream] = useState<StreamLog>({ rootID: "", log: new Map() });
  const log = stream.rootID === rootID ? stream.log : undefined;

  // The same read the root's thread makes, shared through the cache.
  const rootQuery = useQuery({
    queryKey: queryKeys.agent.session(rootID),
    queryFn: ({ signal }) => getAgentSession(rootID, { signal }),
    enabled: Boolean(rootID),
  });

  const hinted = opening || Boolean(rootQuery.data?.session.subagents?.total);

  const query = useQuery({
    queryKey: queryKeys.agent.tree(rootID),
    queryFn: ({ signal }) => getAgentSessionTree(rootID, { signal }),
    enabled: Boolean(rootID) && (hinted || Boolean(log?.size)),
    // A server without subagents answers 404; the chat works without a tree.
    retry: (count, error) => !(error instanceof ApiError && error.status === 404) && count < 2,
  });

  const applyEvent = useCallback(
    (event: AgentEvent) => {
      // A resolved request's draft goes even while no dock shows it.
      if (event.type === "descendant-request-resolved" && event.request?.id)
        dropDrafts([requestKey(event.request)]);
      setStream((current) => ({
        rootID,
        log: recordTreeEvent(current.rootID === rootID ? current.log : new Map(), event),
      }));
    },
    [rootID],
  );

  const snapshot = query.data;
  const fresh = query.isFetchedAfterMount;

  const tree = useMemo(
    () =>
      applyTreeEvents(
        {
          nodes: snapshot?.nodes ?? [],
          pending: snapshot?.pending ?? [],
          cursor: snapshot?.cursor ?? 0,
        },
        // Before the snapshot arrives, updates still show what started.
        log?.values() ?? [],
      ),
    [snapshot, log],
  );

  // A subagent's request is open while the snapshot, as the stream has
  // updated it since, lists it; a draft for another of this root's subagent
  // requests is stale. The root's own requests reach the dock from its own
  // events, so their drafts stay. A cached snapshot from before this mount may
  // predate a drafted request, so only a read since mount prunes.
  useEffect(() => {
    if (!snapshot?.pending || !fresh) return;

    const open = new Set(tree.pending.map(requestKey));

    pruneDrafts(rootID, (key) => open.has(key) || key.startsWith(`${rootID}:`));
  }, [rootID, snapshot, fresh, tree.pending]);

  // The session list's counts follow live updates, by the server's rules:
  // queued and running are active, waiting is separate.
  const queryClient = useQueryClient();
  const loaded = Boolean(snapshot);
  const total = tree.nodes.length;

  const active = tree.nodes.filter(
    (node) => node.status === "running" || node.status === "queued",
  ).length;

  const waiting = tree.nodes.filter((node) => node.status === "waiting").length;

  useEffect(() => {
    if (!loaded) return;
    queryClient.setQueryData<AgentSessionsResponse>(queryKeys.agent.sessions(), (current) =>
      current
        ? {
            ...current,
            sessions: (current.sessions ?? []).map((session) =>
              session.id === rootID
                ? { ...session, subagents: { total, active, waiting } }
                : session,
            ),
          }
        : current,
    );
  }, [queryClient, rootID, loaded, total, active, waiting]);

  // A read that failed with nothing cached leaves a direct link nothing to open.
  const error = snapshot ? null : query.error;
  const retry = useCallback(() => void query.refetch(), [query]);

  return { nodes: tree.nodes, pending: tree.pending, applyEvent, error, retry };
}
