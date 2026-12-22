import { type QueryClient, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { openReconnectingEventSource, settleStreams } from "../../api/eventStream";
import {
  type AgentMessageParts,
  getAgentEventsUrl,
  getAgentSession,
  retryAgentTurn,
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
import { endsTurn, joinDeltas } from "./transcriptRows";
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

type Timed = Pick<AgentEvent, "id" | "createdAt">;

const byTime = (left: Timed, right: Timed) =>
  new Date(left.createdAt).getTime() - new Date(right.createdAt).getTime() || left.id - right.id;

function mergeEvents(current: AgentEvent[], incoming: AgentEvent[]) {
  const [last, next] = [current.at(-1), incoming[0]];

  // A stream's events arrive in order, so a long chat need not sort for each.
  if (last && next && incoming.length === 1 && byTime(last, next) < 0) return [...current, next];

  const byID = new Map<number, AgentEvent>();

  for (const event of current) byID.set(event.id, event);

  for (const event of incoming) byID.set(event.id, event);

  return [...byID.values()].sort(byTime);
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

  return [...byID.values()].sort(byTime);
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
  // The newest event seen of the session shown; the stream resumes after it.
  const cursorRef = useRef({ sessionID: "", eventID: 0 });
  // Counts terminal turn events per session, so a slow send reply cannot revive a finished turn.
  const terminalEventsRef = useRef(new Map<string, number>());
  const describePageRef = useRef(describePage);
  const onTreeEventRef = useRef(onTreeEvent);
  const mounted = useRef(true);
  // Sends and retries the server has not answered yet.
  const requestsRef = useRef(0);
  const startedIDRef = useRef(startedID);
  // The session whose stream has reported a subagent, which its session read may not count yet.
  const delegatedIDRef = useRef("");

  useEffect(() => {
    mounted.current = true;

    return () => {
      mounted.current = false;
    };
  }, []);

  const clearStarted = useCallback(
    (id: string) => setStartedID((current) => (current === id ? "" : current)),
    [],
  );

  const noteTurnEnd = useCallback(
    (id: string) => {
      terminalEventsRef.current.set(id, (terminalEventsRef.current.get(id) ?? 0) + 1);
      clearStarted(id);
    },
    [clearStarted],
  );

  // A window that leaves a session no longer hears its turn end.
  useEffect(() => () => clearStarted(sessionID), [clearStarted, sessionID]);

  startedIDRef.current = startedID;
  describePageRef.current = describePage;
  onTreeEventRef.current = onTreeEvent;

  const sessionQuery = useQuery({
    queryKey: queryKeys.agent.session(sessionID),
    queryFn: ({ signal }) => getAgentSession(sessionID, { signal }),
    enabled: Boolean(sessionID),
  });

  /**
   * Whether the server could run a turn, which may ask for the page's text: it
   * starts turns by itself for a waiting message, for subagents' results and in
   * a subagent. Only a session read newer than all that happened says it can
   * not, so this asks the query itself, which knows of a refetch at once.
   */
  const mayRunTurn = useCallback(() => {
    const read = queryClient.getQueryState<AgentSessionResponse>(
      queryKeys.agent.session(sessionID),
    );

    const session = read?.data?.session;

    return (
      !session ||
      read.fetchStatus !== "idle" ||
      read.isInvalidated ||
      requestsRef.current > 0 ||
      startedIDRef.current === sessionID ||
      Boolean(session.turnRunning) ||
      Boolean(session.turnPending) ||
      session.role === "subagent" ||
      Boolean(session.subagents?.total) ||
      delegatedIDRef.current === sessionID
    );
  }, [queryClient, sessionID]);

  useEffect(settleStreams, [
    sessionQuery.data,
    sessionQuery.dataUpdatedAt,
    sessionQuery.fetchStatus,
    startedID,
  ]);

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
    const seen = cursorRef.current.sessionID === sessionID ? cursorRef.current.eventID : 0;

    // The stream starts after these events, so it will not repeat a turn's end.
    if (
      !incoming.session.turnRunning &&
      incomingEvents.some((event) => event.id > seen && endsTurn(event))
    )
      noteTurnEnd(sessionID);
    cursorRef.current = {
      sessionID,
      eventID: Math.max(seen, ...incomingEvents.map((event) => event.id)),
    };
  }, [sessionID, sessionQuery.data, queryClient, noteTurnEnd]);

  // The stream resumes from the snapshot, so it does not replay the whole chat.
  const isLoaded = sessionQuery.data !== undefined;

  useEffect(() => {
    if (!sessionID || !isLoaded) return;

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

      cursorRef.current.eventID = Math.max(cursorRef.current.eventID, event.id);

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

      // Between turns, a message taken up means one starts, and one put back means one will.
      if (event.type === "message-updated") {
        const queryKey = queryKeys.agent.session(sessionID);
        const read = queryClient.getQueryData<AgentSessionResponse>(queryKey);

        if (!read?.session.turnRunning) queryClient.invalidateQueries({ queryKey });
      }

      if (endsTurn(event)) {
        noteTurnEnd(sessionID);
        updateSession(sessionID, { turnRunning: false });
        queryClient.invalidateQueries({ queryKey: queryKeys.agent.session(sessionID) });
      }
    };

    let removeListener = () => {};

    const stop = openReconnectingEventSource(
      () => getAgentEventsUrl(sessionID, cursorRef.current.eventID),
      (source, reconnected) => {
        removeListener();
        source.addEventListener("agent_event", handleEvent);
        removeListener = () => source.removeEventListener("agent_event", handleEvent);

        // Tree updates sent while the stream was down may not replay; the
        // snapshot catches them up.
        if (reconnected)
          queryClient.invalidateQueries({ queryKey: queryKeys.agent.tree(sessionID) });
      },
      mayRunTurn,
    );

    return () => {
      removeListener();
      stop();
    };
  }, [isLoaded, mayRunTurn, noteTurnEnd, queryClient, sessionID, updateSession]);

  /**
   * Takes a send's or retry's reply, and reports whether its turn runs. The
   * stream may already have said it ended.
   */
  const settle = (session: AgentSession, terminalsBefore: number) => {
    const { turnRunning: _stale, ...settled } = session;
    const turnEnded = (terminalEventsRef.current.get(session.id) ?? 0) !== terminalsBefore;

    // A thread that unmounted while the reply was on its way stopped hearing
    // the stream, so it cannot know the turn is still running.
    updateSession(session.id, turnEnded || !mounted.current ? settled : session);

    return !turnEnded && Boolean(session.turnRunning);
  };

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
    requestsRef.current += 1;
    setStartedID(targetID);
    updateSession(targetID, { turnRunning: true });
    setSendingID(targetID);
    const terminalsBefore = terminalEventsRef.current.get(targetID) ?? 0;

    try {
      const response = await sendAgentMessage(targetID, content, parts);
      const turnRuns = settle(response.session, terminalsBefore);

      // A turn that ended meanwhile hides whether this message's own runs or waits.
      if (!mounted.current || !turnRuns)
        void queryClient.invalidateQueries({ queryKey: queryKeys.agent.session(targetID) });

      if (!turnRuns) clearStarted(targetID);
    } catch (cause) {
      // A read that began before the send would land after this one and hide its turn.
      await queryClient.cancelQueries({ queryKey: queryKeys.agent.session(targetID) });
      const snapshot = await getAgentSession(targetID).catch(() => undefined);

      if (snapshot) {
        queryClient.setQueryData(queryKeys.agent.session(targetID), snapshot);
        updateListed(targetID, snapshot.session);
      } else {
        updateSession(targetID, { turnRunning: false });
        // That is a guess until the server answers a read again.
        void queryClient.invalidateQueries({
          queryKey: queryKeys.agent.session(targetID),
          refetchType: "none",
        });
      }

      clearStarted(targetID);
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
      requestsRef.current -= 1;
      settleStreams();
      setIsSending(false);
      setSendingID("");
    }
  };

  /** Runs a failed turn's message again. */
  const retry = async (turnID?: string) => {
    const terminalsBefore = terminalEventsRef.current.get(sessionID) ?? 0;
    let reread: Promise<void>;
    requestsRef.current += 1;

    try {
      const { session } = await retryAgentTurn(sessionID, turnID);

      settle(session, terminalsBefore);
    } finally {
      // Without an answer the turn may still have started, which this read tells.
      reread = queryClient.invalidateQueries({ queryKey: queryKeys.agent.session(sessionID) });
      requestsRef.current -= 1;
      settleStreams();
    }

    await reread;
  };

  const current = thread.sessionID === sessionID;

  // The stream says when a waiting message is taken up, which a session read
  // that started earlier does not know.
  const messages = useMemo(
    () =>
      mergeMessages(
        thread.messages,
        thread.events.flatMap(({ message }) => (message ? [message] : [])),
      ),
    [thread],
  );

  return {
    sessionQuery,
    messages: current ? messages : [],
    events: current ? thread.events : [],
    isSending,
    sendingID,
    /** A turn runs: one this window started, or one the server reports. */
    turnRunning:
      (Boolean(sessionID) && startedID === sessionID) ||
      Boolean(sessionQuery.data?.session.turnRunning),
    send,
    retry,
  };
}
