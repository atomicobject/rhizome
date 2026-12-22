import { type QueryClient, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";

import { openReconnectingEventSource, settleStreams } from "../../api/eventStream";
import {
  type AgentMessageParts,
  getAgentEventsUrl,
  getAgentSession,
  sendAgentMessage,
} from "../../api/internalAgentClient";
import {
  decodeJson,
  isFiniteNumber,
  isJsonObject,
  isOptionalString,
  isString,
} from "../../api/parse";
import { queryKeys } from "../../api/queryKeys";
import type {
  AgentEvent,
  AgentMessage,
  AgentSession,
  AgentSessionResponse,
  AgentSessionsResponse,
} from "../../api/types";
import type { ChatSubmission } from "../chat/chatDraft";
import { DeletedChatSend, isChatRejection, UnconfirmedChatSend } from "../chat/chatSession";
import { joinDeltas } from "./AgentTimeline";
import { answerPageRequest, type PageIdentity } from "./pageText";
import { isTreeEvent } from "./subagentTree";

export function upsertListedSession(queryClient: QueryClient, session: AgentSession) {
  if (session.archived || session.role === "subagent" || session.scheduledTaskId) return;
  queryClient.setQueryData<AgentSessionsResponse>(queryKeys.agent.sessions(), (current) => {
    if (!current) return;
    const rows = current.sessions ?? [];

    const sessions = rows.some((row) => row.id === session.id)
      ? rows.map((row) => (row.id === session.id ? { ...row, ...session } : row))
      : [session, ...rows];

    return { ...current, sessions };
  });
}

function mergeEvents(current: AgentEvent[], incoming: AgentEvent[]) {
  const byID = new Map<number, AgentEvent>();

  for (const event of current) byID.set(event.id, event);

  for (const event of incoming) byID.set(event.id, event);

  return [...byID.values()].sort(
    (left, right) =>
      new Date(left.createdAt).getTime() - new Date(right.createdAt).getTime() ||
      left.id - right.id,
  );
}

// A stored message replaces the optimistic one for the same send.
const messageKey = (message: AgentMessage) =>
  message.clientSubmissionId
    ? `send:${message.clientSubmissionId}`
    : `${message.role}:${message.content}`;

function mergeMessages(current: AgentMessage[], incoming: AgentMessage[]) {
  const persisted = new Set(
    incoming.flatMap((message) => (message.id > 0 ? [messageKey(message)] : [])),
  );

  for (const message of current)
    if (message.id > 0 && message.clientSubmissionId) persisted.add(messageKey(message));

  const byID = new Map<number, AgentMessage>();

  for (const message of [...current, ...incoming]) {
    if (message.id < 0 && persisted.has(messageKey(message))) continue;
    byID.set(message.id, message);
  }

  return [...byID.values()].sort(
    (left, right) =>
      new Date(left.createdAt).getTime() - new Date(right.createdAt).getTime() ||
      left.id - right.id,
  );
}

function isAgentEvent(value: unknown): value is AgentEvent {
  if (!isJsonObject(value)) return false;

  return (
    isFiniteNumber(value.id) &&
    isString(value.sessionId) &&
    isString(value.type) &&
    isString(value.createdAt) &&
    isOptionalString(value.role) &&
    isOptionalString(value.content) &&
    isOptionalString(value.toolName) &&
    isOptionalString(value.error)
  );
}

function completedAssistant(events: AgentEvent[], completed: AgentEvent): AgentMessage | undefined {
  // A CLI's own subagent's turn end is not the session's (SPEC-0142 US7).
  if (completed.type !== "turn-completed" || completed.result?.parentItemId) return undefined;
  const turnID = completed.result?.turnId;

  // A CLI's own subagent's text never joins the reply (SPEC-0142 US7).
  const content = joinDeltas(
    events.filter(
      (event) => !event.result?.parentItemId && (!turnID || event.result?.turnId === turnID),
    ),
  );

  if (!content.trim()) return undefined;

  return {
    id: -Math.max(1, completed.id),
    sessionId: completed.sessionId,
    role: "assistant",
    content,
    createdAt: completed.createdAt,
  };
}

type Thread = { sessionID: string; messages: AgentMessage[]; events: AgentEvent[] };

/**
 * One agent chat session's live thread: its stored messages and events, the
 * SSE stream that extends them, and sending. The Agent page and the right
 * pane's Chat tab share it. While subscribed, it answers the agent's page_text
 * requests with the page `describePage` names (SPEC-0140). A root's stream
 * also carries its subagent tree's updates; they go to `onTreeEvent`, not
 * the thread (SPEC-0142).
 */
export function useAgentThread(
  sessionID: string,
  describePage: () => PageIdentity,
  onTreeEvent?: (event: AgentEvent) => void,
) {
  const queryClient = useQueryClient();
  const [thread, setThread] = useState<Thread>({ sessionID: "", messages: [], events: [] });
  const [isSending, setIsSending] = useState(false);
  // The session whose send reply is pending; the server may not know its turn yet.
  const [sendingID, setSendingID] = useState("");
  // The session whose turn this window started and has not seen end.
  const [startedID, setStartedID] = useState("");
  const latestEventIDRef = useRef(0);
  // Counts terminal turn events per session, so a slow send reply cannot revive a finished turn.
  const terminalEventsRef = useRef(new Map<string, number>());
  const describePageRef = useRef(describePage);
  const onTreeEventRef = useRef(onTreeEvent);
  const mounted = useRef(true);
  const needsStreamRef = useRef(true);
  // The session whose stream has reported a subagent, which its session read may not count yet.
  const delegatedIDRef = useRef("");

  useEffect(() => {
    mounted.current = true;

    return () => {
      mounted.current = false;
    };
  }, []);

  describePageRef.current = describePage;
  onTreeEventRef.current = onTreeEvent;

  const sessionQuery = useQuery({
    queryKey: queryKeys.agent.session(sessionID),
    queryFn: ({ signal }) => getAgentSession(sessionID, { signal }),
    enabled: Boolean(sessionID),
  });

  const updateListed = useCallback(
    (id: string, update: Partial<AgentSession>) =>
      queryClient.setQueryData<AgentSessionsResponse>(queryKeys.agent.sessions(), (current) =>
        current
          ? {
              ...current,
              sessions: (current.sessions ?? []).map((session) =>
                session.id === id ? { ...session, ...update } : session,
              ),
            }
          : current,
      ),
    [queryClient],
  );

  const updateSession = useCallback(
    (id: string, update: Partial<AgentSession>) => {
      updateListed(id, update);
      queryClient.setQueryData<AgentSessionResponse>(queryKeys.agent.session(id), (current) =>
        current ? { ...current, session: { ...current.session, ...update } } : current,
      );
    },
    [queryClient, updateListed],
  );

  useEffect(() => {
    if (!sessionID) {
      setThread({ sessionID: "", messages: [], events: [] });
      latestEventIDRef.current = 0;

      return;
    }

    if (!sessionQuery.data) return;
    const incoming = sessionQuery.data;
    const incomingEvents = (incoming.events ?? []).filter((event) => !isTreeEvent(event));

    for (const event of incoming.events ?? [])
      if (isTreeEvent(event)) onTreeEventRef.current?.(event);
    setThread((current) => ({
      sessionID,
      messages: mergeMessages(
        current.sessionID === sessionID ? current.messages : [],
        incoming.messages ?? [],
      ),
      events: mergeEvents(current.sessionID === sessionID ? current.events : [], incomingEvents),
    }));
    upsertListedSession(queryClient, incoming.session);
    latestEventIDRef.current = Math.max(
      latestEventIDRef.current,
      ...incomingEvents.map((event) => event.id),
      0,
    );
  }, [sessionID, sessionQuery.data, queryClient]);

  useEffect(() => {
    if (!sessionID) return;

    const handleEvent = (message: Event) => {
      if (!(message instanceof MessageEvent)) return;
      const event = decodeJson(String(message.data), isAgentEvent);

      if (!event || event.sessionId !== sessionID) return;

      // A transient request from the agent's page_text tool, not thread history.
      if (event.type === "page-request") {
        const requestID = event.result?.requestId;

        if (requestID) void answerPageRequest(sessionID, requestID, describePageRef.current());

        return;
      }

      if (event.id > 0) {
        latestEventIDRef.current = Math.max(latestEventIDRef.current, event.id);
      }

      if (isTreeEvent(event)) {
        delegatedIDRef.current = sessionID;
        onTreeEventRef.current?.(event);

        return;
      }

      setThread((current) => {
        const currentEvents = current.sessionID === sessionID ? current.events : [];
        const nextEvents = mergeEvents(currentEvents, [event]);
        const assistant = completedAssistant(nextEvents, event);

        return {
          sessionID,
          events: nextEvents,
          messages: assistant
            ? mergeMessages(current.sessionID === sessionID ? current.messages : [], [assistant])
            : current.sessionID === sessionID
              ? current.messages
              : [],
        };
      });

      // A CLI's own subagent's turn events leave the session's state alone.
      if (event.result?.parentItemId) return;

      if (event.type === "turn-started") updateSession(sessionID, { turnRunning: true });

      if (
        event.type === "turn-completed" ||
        (event.type === "error" && event.result?.status !== "retrying")
      ) {
        terminalEventsRef.current.set(
          sessionID,
          (terminalEventsRef.current.get(sessionID) ?? 0) + 1,
        );
        setStartedID((current) => (current === sessionID ? "" : current));
        updateSession(sessionID, { turnRunning: false });
        queryClient.invalidateQueries({ queryKey: queryKeys.agent.session(sessionID) });
      }
    };

    let removeListener = () => {};

    const stop = openReconnectingEventSource(
      () => getAgentEventsUrl(sessionID, latestEventIDRef.current),
      (source, reconnected) => {
        removeListener();
        source.addEventListener("agent_event", handleEvent);
        removeListener = () => source.removeEventListener("agent_event", handleEvent);

        // Tree updates sent while the stream was down may not replay; the
        // snapshot catches them up.
        if (reconnected)
          queryClient.invalidateQueries({ queryKey: queryKeys.agent.tree(sessionID) });
      },
      // A turn may ask for the page's text, hidden or not.
      () => needsStreamRef.current || delegatedIDRef.current === sessionID,
    );

    return () => {
      removeListener();
      stop();
    };
  }, [queryClient, sessionID, updateSession]);

  /**
   * Sends to `targetID`, which may be a session created for this message.
   * Returns a server error if the message was saved but the turn failed to start.
   * Throws when delivery cannot be confirmed.
   */
  const send = async (
    targetID: string,
    submission: ChatSubmission,
    taskRunRef?: AgentMessageParts["taskRunRef"],
  ) => {
    const { context, citations, clientSubmissionId } = submission;
    const content = submission.text.trim();

    const parts: AgentMessageParts = {
      context,
      citations,
      clientSubmissionId,
      ...(taskRunRef && { taskRunRef }),
    };

    const optimistic: AgentMessage = {
      id: -Date.now(),
      sessionId: targetID,
      role: "user",
      content,
      ...parts,
      createdAt: new Date().toISOString(),
    };

    setThread((current) => ({
      sessionID: targetID,
      messages: mergeMessages(current.sessionID === targetID ? current.messages : [], [optimistic]),
      events: current.sessionID === targetID ? current.events : [],
    }));
    setIsSending(true);
    setStartedID(targetID);
    updateSession(targetID, { turnRunning: true });
    setSendingID(targetID);
    const terminalsBefore = terminalEventsRef.current.get(targetID) ?? 0;

    try {
      const response = await sendAgentMessage(targetID, content, parts);
      const { turnRunning: _stale, ...settled } = response.session;
      const turnEnded = (terminalEventsRef.current.get(targetID) ?? 0) !== terminalsBefore;
      // A thread that unmounted while the reply was on its way stopped hearing
      // the stream, so it cannot know the turn is still running.
      updateSession(targetID, turnEnded || !mounted.current ? settled : response.session);

      if (!mounted.current)
        void queryClient.invalidateQueries({ queryKey: queryKeys.agent.session(targetID) });

      if (turnEnded || !response.session.turnRunning) setStartedID("");
    } catch (cause) {
      const snapshot = await getAgentSession(targetID).catch(() => undefined);

      if (snapshot) {
        queryClient.setQueryData(queryKeys.agent.session(targetID), snapshot);
        updateListed(targetID, snapshot.session);
      } else {
        updateSession(targetID, { turnRunning: false });
      }

      setStartedID("");
      setThread((current) => ({
        ...current,
        messages: current.messages.filter((message) => message !== optimistic),
      }));

      const persisted = snapshot?.messages?.some(
        (message) =>
          message.id > 0 &&
          message.role === "user" &&
          message.clientSubmissionId === clientSubmissionId,
      );

      if (persisted) {
        // A concrete rejection can come after persistence, when worker startup fails.
        return isChatRejection(cause) ? cause : undefined;
      }

      if (snapshot?.session.archived) throw new DeletedChatSend();

      if (snapshot && isChatRejection(cause)) throw cause;
      throw new UnconfirmedChatSend(targetID, cause);
    } finally {
      setIsSending(false);
      setSendingID("");
    }
  };

  const current = thread.sessionID === sessionID;

  /** A turn runs: one this window started, or one the server reports. */
  const turnRunning =
    (Boolean(sessionID) && startedID === sessionID) ||
    Boolean(sessionQuery.data?.session.turnRunning);

  // The server starts turns by itself only to deliver subagents' results to
  // their parent and a parent's messages to a subagent.
  const session = sessionQuery.data?.session;

  const mayRunTurn =
    !session || turnRunning || session.role === "subagent" || Boolean(session.subagents?.total);

  needsStreamRef.current = mayRunTurn;

  useEffect(settleStreams, [mayRunTurn]);

  return {
    sessionQuery,
    messages: current ? thread.messages : [],
    events: current ? thread.events : [],
    isSending,
    sendingID,
    turnRunning,
    send,
  };
}
