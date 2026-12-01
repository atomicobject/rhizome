import { useQuery } from "@tanstack/react-query";
import { useCallback, useMemo, useState } from "react";

import { ApiError } from "../../api/client";
import { getAgentSession, getAgentSessionTree } from "../../api/internalAgentClient";
import { queryKeys } from "../../api/queryKeys";
import type { AgentEvent } from "../../api/types";
import { applyTreeEvents, recordTreeEvent } from "./subagentTree";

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
    (event: AgentEvent) =>
      setStream((current) => ({
        rootID,
        log: recordTreeEvent(current.rootID === rootID ? current.log : new Map(), event),
      })),
    [rootID],
  );

  const snapshot = query.data;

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

  return { nodes: tree.nodes, pending: tree.pending, applyEvent };
}
