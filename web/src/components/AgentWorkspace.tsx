import { AgentComposer } from "./agent/AgentComposer";
import { ExamplePrompts } from "./agent/ExamplePrompts";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, MessageSquare } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  createAgentSession,
  deleteAgentSession,
  getAgentSession,
  listAgentSessions,
} from "../api/internalAgentClient";
import { queryKeys } from "../api/queryKeys";
import type { AgentSession, AgentSessionsResponse, AgentSubagentNode } from "../api/types";
import { useAttention } from "./agent/attentionStore";
import { AttentionDock } from "./agent/AttentionDock";
import { useChatAgent } from "./agent/ChatAgentControls";
import { AgentSessionRail } from "./agent/AgentSessionRail";
import { AgentSessions, isWaiting, isWorking, SESSIONS_PATH } from "./agent/AgentSessions";
import { HeaderTool } from "./ConfiguredViewHeader";
import { sectionStatus } from "./ledger";
import { AgentStatusHeader } from "./agent/AgentStatusHeader";
import { AgentTimeline } from "./agent/AgentTimeline";
import { SubagentBar, SubagentRail } from "./agent/SubagentPanel";
import { nodesByTurn, openRequests, ownFlow } from "./agent/subagentTree";
import { SubagentView } from "./agent/SubagentView";
import { AgentsRail } from "./agent/AgentsRail";
import { upsertListedSession, useAgentThread } from "./agent/useAgentThread";
import { useSubagentTree } from "./agent/useSubagentTree";
import { isDraftBlank } from "./chat/chatDraft";
import type { DraftFieldHandle } from "./chat/draftEditor";
import {
  openSidebarTab,
  removeSessionFromSidebarTabs,
  useChatReturnTo,
  useSidebarSessionIDs,
  setChatReturnTo,
  promoteSidebarTab,
  beginChatSend,
  cancelChatSend,
  chatDraftKey,
  chatPaneDraftKey,
  chatSendLive,
  createChatForSubmission,
  endChatSend,
  moveChatDraft,
  moveDraftFromDeletedChat,
  postChatSend,
  readChatDraft,
  retargetChatSubmission,
  setChatDraftError,
  setChatDraftText,
  setChatSession,
  settleChatSubmission,
  useChatDestination,
  useChatDraft,
  useChatPane,
} from "./chat/chatSession";
import { notifyLocationChange, useLocationSnapshot } from "./locationStore";
import { toggleChat, useMediaQuery } from "./shellPanes";
import { WorkbenchSidebar } from "./WorkbenchSidebar";

/** The session a link asked for, as `/agent?session=<id>`. */
function linkedSession() {
  return new URLSearchParams(window.location.search).get("session") || "";
}

/** A subagent opens at `/agent?session=<root>&subagent=<task>`, so Back returns to the root. */
function subagentURL(rootID: string, subagentID?: string) {
  const params = new URLSearchParams({ session: rootID });

  if (subagentID) params.set("subagent", subagentID);

  return `/agent?${params.toString()}`;
}

const describeAgentPage = () => ({
  title: "Agent",
  route: `${window.location.pathname}${window.location.search}`,
});

export function AgentWorkspace({
  sidebarTitle,
  sidebarHint,
}: {
  sidebarTitle?: string | null;
  sidebarHint?: string | null;
}) {
  const queryClient = useQueryClient();
  const [selectedID, setSelectedID] = useState(linkedSession);
  const { tabs, sessionID: paneSessionID, sending: paneSending } = useChatPane();
  const [error, setError] = useState("");
  const [deleteConfirmID, setDeleteConfirmID] = useState("");
  const threadRef = useRef<HTMLDivElement | null>(null);
  const composerRef = useRef<DraftFieldHandle | null>(null);
  // The submit in flight, by id, held from the first keypress until its send
  // returns, so a second submit cannot create another session or send twice.
  const submitting = useRef(0);
  // Whether that submit still waits for its choice to save or its chat to
  // open; Stop then cancels it, since there is no turn to interrupt.
  const [waiting, setWaiting] = useState(false);

  const { pathname, search } = useLocationSnapshot();
  const listing = pathname === SESSIONS_PATH;

  const sessionsQuery = useQuery({
    queryKey: queryKeys.agent.sessions(),
    queryFn: ({ signal }) => listAgentSessions({ signal }),
    // Only the open chat streams its changes, so the list asks after the others at work.
    refetchInterval: ({ state }) =>
      listing && state.data?.sessions?.some((item) => isWaiting(item) || isWorking(item))
        ? 5000
        : false,
  });

  const params = new URLSearchParams(search);
  const urlSession = params.get("session") || "";
  const newChatLink = params.has("session") && !urlSession;
  const expandingChat = newChatLink && window.history.state?.expandingChat === true;
  // A subagent shows only under the root the URL names.
  const subagentID = urlSession === selectedID ? params.get("subagent") || "" : "";

  const sessions = useMemo(
    () => (sessionsQuery.data?.sessions ?? []).filter((session) => !session.scheduledTaskId),
    [sessionsQuery.data],
  );

  const savedReturn = useChatReturnTo();
  const returnTo = window.history.state?.returnTo || savedReturn;
  const sidebarIDs = useSidebarSessionIDs();
  const expandedKey = newChatLink ? window.history.state?.draftKey : undefined;

  const expandedSession = expandingChat
    ? expandedKey
      ? tabs.find((tab) => chatDraftKey("", tab.id) === expandedKey)?.sessionID
      : paneSessionID
    : undefined;

  const listed = sessions.find((session) => session.id === selectedID);

  const tree = useSubagentTree(selectedID, Boolean(subagentID));

  const {
    sessionQuery,
    messages,
    events: rootEvents,
    isSending,
    sendingID,
    send,
  } = useAgentThread(selectedID, describeAgentPage, tree.applyEvent);

  // The root's own transcript; its CLI's subagents show as cards.
  const events = useMemo(() => ownFlow(rootEvents), [rootEvents]);

  const selectedSession =
    sessionQuery.data?.session.id === selectedID ? sessionQuery.data.session : listed || null;

  const { closed } = useAttention();
  const requests = openRequests(selectedID, rootEvents, tree.pending, closed);

  const subagentNode = subagentID
    ? (tree.nodes.find((node) => node.id === subagentID) ??
      tree.nodes.find((node) => node.origin === "delegated" && node.sessionId === subagentID))
    : undefined;

  const wide = useMediaQuery("(min-width: 1280px)");
  const [railOpen, setRailOpen] = useState(true);

  // Back and Forward move between a root and its subagents, and a link can
  // name another chat.
  useEffect(() => {
    if (urlSession) setSelectedID(urlSession);
    else if (newChatLink) setSelectedID(expandingChat ? expandedSession || "" : "");
  }, [urlSession, newChatLink, expandingChat, expandedSession]);

  // Choosing another chat leaves a subagent's URL behind, so Back returns to it.
  useEffect(() => {
    const current = new URLSearchParams(window.location.search);

    if (!selectedID || !window.location.pathname.startsWith("/agent")) return;

    if (current.has("session") && current.get("session") !== selectedID) {
      window.history.replaceState(window.history.state, "", subagentURL(selectedID));
      notifyLocationChange();
    }
  }, [selectedID]);

  const openSubagent = (node: AgentSubagentNode) => {
    if (node.id === subagentID) return;
    const url = subagentURL(selectedID, node.id);

    if (subagentID) window.history.replaceState({ subagent: true }, "", url);
    else {
      // Name the root in the entry Back returns to, so it survives a reload.
      if (urlSession !== selectedID)
        window.history.replaceState(window.history.state, "", subagentURL(selectedID));

      window.history.pushState({ subagent: true }, "", url);
    }

    notifyLocationChange();
  };

  const closeSubagent = () => {
    if (window.history.state?.subagent) {
      window.history.back();

      return;
    }

    window.history.replaceState(null, "", subagentURL(selectedID));
    notifyLocationChange();
  };

  // The chat's draft, shared with the pane; a subagent's reply has its own.
  const rootKey = !selectedID && expandedKey ? expandedKey : chatDraftKey(selectedID);
  const { sendError } = useChatDraft(rootKey);
  const newDraft = useChatDraft(chatDraftKey(""));
  const replyKey = subagentNode && subagentNode.origin !== "native" ? subagentNode.sessionId : "";

  // A citation joins the composer on screen; a read-only subagent has none,
  // so it joins the chat's, which shows.
  useChatDestination(replyKey ? chatDraftKey(replyKey) : rootKey, () => {
    if (subagentID && !replyKey) closeSubagent();
  });

  const setSessions = useCallback(
    (updater: (current: AgentSession[]) => AgentSession[]) => {
      return queryClient.setQueryData<AgentSessionsResponse>(
        queryKeys.agent.sessions(),
        (current) => ({
          ...current,
          sessions: updater(current?.sessions ?? []),
        }),
      );
    },
    [queryClient],
  );

  const agent = useChatAgent(selectedSession);

  // Open recent history by default only when there is no new conversation to show.
  useEffect(() => {
    const first = sessions[0]?.id;

    if (selectedID || newChatLink || !first || !isDraftBlank(readChatDraft(chatDraftKey(""))))
      return;
    setSelectedID(first);
  }, [sessions, selectedID, newChatLink]);

  useEffect(() => {
    if (threadRef.current) threadRef.current.scrollTop = threadRef.current.scrollHeight;
  }, [events, messages]);

  useEffect(() => {
    if (!deleteConfirmID) return;

    const reset = (event: PointerEvent) => {
      const target = event.target instanceof Element ? event.target : null;

      if (!target?.closest(".agent-session__delete")) setDeleteConfirmID("");
    };

    document.addEventListener("pointerdown", reset);

    return () => document.removeEventListener("pointerdown", reset);
  }, [deleteConfirmID]);

  // Stop, or opening another conversation, drops a message still waiting
  // for its choice to save, and keeps its draft.
  const cancelWaiting = () => {
    if (submitting.current) cancelChatSend();
    submitting.current = 0;
    setWaiting(false);
  };

  const openUnsentDraft = () => {
    cancelWaiting();
    window.history.pushState(null, "", subagentURL(""));
    notifyLocationChange();
    setSelectedID("");
  };

  const showSessions = (open?: string, replace = false) => {
    const url = open ? `${SESSIONS_PATH}?${new URLSearchParams({ open })}` : SESSIONS_PATH;

    window.history[replace ? "replaceState" : "pushState"]({}, "", url);
    notifyLocationChange();
  };

  // Counts the chats opened. On `/agent` the address does not say which one is on screen.
  const opened = useRef(0);

  const openSession = (id: string, { beside = false } = {}) => {
    if (beside) {
      window.open(subagentURL(id), "_blank", "noopener,noreferrer");

      return;
    }

    if (id !== selectedID) cancelWaiting();
    opened.current += 1;
    setDeleteConfirmID("");
    setSelectedID(id);

    // Among the chats, the chat on screen changes in place; the list is a page of its own.
    if (listing) {
      window.history.pushState({ from: "sessions" }, "", subagentURL(id));
      notifyLocationChange();
    }
  };

  const startSession = async () => {
    const { href: from } = window.location;
    const at = opened.current;

    cancelWaiting();

    try {
      const response = await createAgentSession("Rhizome agent chat");
      upsertListedSession(queryClient, response.session);

      // The reader can have gone elsewhere while the chat was made; it stays listed.
      if (window.location.href === from && opened.current === at) openSession(response.session.id);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause));
    }
  };

  const deleteSession = async (sessionID: string) => {
    if (sessionID === selectedID) cancelWaiting();

    try {
      await deleteAgentSession(sessionID);
      moveDraftFromDeletedChat(sessionID);
      removeSessionFromSidebarTabs(sessionID);
      const next = setSessions((current) => current.filter((session) => session.id !== sessionID));
      setSelectedID((current) =>
        current === sessionID
          ? next?.sessions?.find((session) => !session.scheduledTaskId)?.id || ""
          : current,
      );
      setDeleteConfirmID((current) => (current === sessionID ? "" : current));
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause));
    }
  };

  const submitDraft = async () => {
    if (
      blocked ||
      isSending ||
      submitting.current ||
      selectedSession?.turnRunning ||
      selectedSession?.readOnly
    )
      return;
    const attempt = beginChatSend(rootKey);

    if (!attempt) return;
    const { id } = attempt;
    let { submission } = attempt;
    const live = () => submitting.current === id && chatSendLive(id);
    let key = rootKey;
    let delivered = false;
    let failure: unknown;

    submitting.current = id;
    setWaiting(true);
    setError("");

    try {
      // The open chat's agent decides whether it can take the message, so a
      // chat still loading is read first.
      const open =
        submission.unconfirmedSessionID === undefined && selectedID
          ? await queryClient
              .ensureQueryData({
                queryKey: queryKeys.agent.session(selectedID),
                queryFn: ({ signal }) => getAgentSession(selectedID, { signal }),
              })
              .catch(() => undefined)
          : undefined;

      // Then the latest choice, including one made while the chat was read.
      if (!(await agent.saved()) || !live()) return;

      // A choice of another agent starts a new chat with it, and so does an
      // open chat that could not be read, since its agent is unknown.
      let sessionID =
        submission.unconfirmedSessionID ??
        (!open || agent.startsNewChat(open.session.harness) ? "" : selectedID);

      // An agent chosen while the chat opened gets a chat of its own.
      while (!sessionID) {
        const created = await createChatForSubmission(submission);

        upsertListedSession(queryClient, created.session);

        if (!(await agent.saved()) || !live()) return;

        if (!agent.startsNewChat(created.session.harness)) sessionID = created.session.id;
        else submission = retargetChatSubmission(rootKey, submission);
      }

      setSelectedID(sessionID);
      // The message's draft goes with it, so a failure returns it there.
      key = moveChatDraft(rootKey, chatDraftKey(sessionID));

      if (!selectedID && rootKey.startsWith("new:")) promoteSidebarTab(rootKey.slice(4), sessionID);
      else if (!selectedID && chatPaneDraftKey() === rootKey) setChatSession(sessionID);

      // A permission mode or model chosen while the chat opened is saved
      // before the message runs on it.
      if (!(await agent.saved()) || !live() || !postChatSend(id)) return;

      setWaiting(false);
      const startupError = await send(sessionID, submission);

      delivered = true;

      if (startupError) setChatDraftError(chatDraftKey(sessionID), startupError.message);
    } catch (cause) {
      failure = cause;

      if (chatSendLive(id))
        setChatDraftError(key, cause instanceof Error ? cause.message : String(cause));
    } finally {
      settleChatSubmission(submission, delivered, failure);

      if (live()) {
        submitting.current = 0;
        setWaiting(false);
      }

      endChatSend(id);
    }
  };

  const harness = selectedSession?.harness || agent.choice?.harness;

  const status = agent.response.harnesses.find((item) => item.kind === harness)?.status;

  const busy =
    isSending || Boolean(selectedSession?.turnRunning) || (paneSending && !submitting.current);

  const blocked = !selectedSession?.readOnly && Boolean(agent.blocker);

  const readError = [sessionsQuery.error, agent.readError, sessionQuery.error].find(Boolean);

  const visibleError =
    error ||
    sendError ||
    (readError instanceof Error ? readError.message : readError ? String(readError) : "");

  const empty = messages.length === 0 && events.length === 0;

  const showExamples = empty && !blocked && !selectedSession?.readOnly && !subagentID;

  const dock = (
    <AttentionDock
      rootID={selectedID}
      requests={requests}
      nodes={tree.nodes}
      openID={subagentNode?.id}
      onInspect={openSubagent}
    />
  );

  const listProps = {
    nodes: tree.nodes,
    rootID: selectedID,
    openID: subagentNode?.id,
    onOpen: openSubagent,
  };

  return (
    <main className="workspace workbench agent-workspace">
      <WorkbenchSidebar title={sidebarTitle} titleHint={sidebarHint}>
        <AgentsRail active="chats" />
        <AgentSessionRail
          sessions={sessions}
          selectedID={listing ? "" : selectedID}
          listing={listing}
          loading={sessionsQuery.isPending}
          error={sessionsQuery.isError}
          deleteConfirmID={deleteConfirmID}
          onSelect={openSession}
          onShowAll={() => showSessions()}
          onNew={startSession}
          onOpenDraft={selectedID && !isDraftBlank(newDraft) ? openUnsentDraft : undefined}
          onDelete={(id) =>
            deleteConfirmID === id ? void deleteSession(id) : setDeleteConfirmID(id)
          }
          onRetry={() => sessionsQuery.refetch()}
        />
      </WorkbenchSidebar>
      {listing ? (
        <section className="workbench__panel" aria-label="Chats">
          <AgentSessions
            sessions={sessions}
            open={params.get("open") ?? undefined}
            status={sessionsQuery.data ? undefined : sectionStatus(sessionsQuery)}
            partial={
              error || (sessionsQuery.data && sessionsQuery.error && "The list could not refresh.")
            }
            onRetry={() => {
              setError("");
              void sessionsQuery.refetch();
            }}
            onSelect={(id, { replace }) => showSessions(id, replace)}
            onOpen={openSession}
            onNew={startSession}
            onDelete={(id) => void deleteSession(id)}
          />
        </section>
      ) : (
        <section
          className={`workbench__panel agent-thread${showExamples ? " agent-thread--empty" : ""}`}
          aria-label="Agent chat"
        >
          <AgentStatusHeader
            session={selectedSession}
            harness={harness}
            status={status}
            messageCount={messages.length}
            lead={
              window.history.state?.from === "sessions" && (
                <>
                  <button
                    type="button"
                    className="view-header__back"
                    onClick={() => showSessions(selectedID)}
                  >
                    Chats
                  </button>
                  <span className="view-header__crumb" aria-hidden="true">
                    /
                  </span>
                </>
              )
            }
            action={
              returnTo || selectedID ? (
                <HeaderTool
                  icon={
                    returnTo ? (
                      <ArrowLeft size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />
                    ) : (
                      <MessageSquare size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />
                    )
                  }
                  label={
                    returnTo
                      ? "Back to note"
                      : sidebarIDs.has(selectedID)
                        ? "In sidebar"
                        : "Open in sidebar"
                  }
                  onClick={() => {
                    if (selectedID)
                      openSidebarTab({ sessionID: selectedID, title: selectedSession?.title });
                    toggleChat(false);

                    if (returnTo) {
                      setChatReturnTo("");
                      window.history.pushState({}, "", returnTo);
                      notifyLocationChange();
                    }
                  }}
                />
              ) : null
            }
          />
          {selectedSession?.readOnly ? (
            <p className="agent-error" role="status">
              Read-only history from before harness sessions were introduced.
            </p>
          ) : null}
          <SubagentBar
            {...listProps}
            onError={setError}
            wide={wide}
            railOpen={railOpen}
            onToggleRail={() => setRailOpen((open) => !open)}
          />
          <div className="agent-thread__columns">
            <div className="agent-thread__main">
              {subagentNode ? (
                <SubagentView
                  key={subagentNode.id}
                  rootID={selectedID}
                  rootTitle={selectedSession?.title || "Rhizome agent"}
                  node={subagentNode}
                  nodes={tree.nodes}
                  rootEvents={rootEvents}
                  compact={false}
                  describePage={describeAgentPage}
                  footer={
                    <>
                      {visibleError ? (
                        <p className="agent-error" role="alert">
                          {visibleError}
                        </p>
                      ) : null}
                      {dock}
                    </>
                  }
                  onBack={closeSubagent}
                  onOpen={openSubagent}
                  onError={setError}
                />
              ) : subagentID ? (
                <div className="agent-thread__body">
                  <nav className="subagent-crumbs" aria-label="Breadcrumb">
                    <button type="button" className="subagent-crumbs__back" onClick={closeSubagent}>
                      ← {selectedSession?.title || "Rhizome agent"}
                    </button>
                  </nav>
                  {tree.error ? (
                    <p className="subagent-view__error" role="alert">
                      Couldn't open this subagent:{" "}
                      {tree.error instanceof Error ? tree.error.message : String(tree.error)}{" "}
                      <button type="button" className="button" onClick={tree.retry}>
                        Retry
                      </button>
                    </p>
                  ) : (
                    <p className="agent-muted" role="status">
                      Opening subagent…
                    </p>
                  )}
                </div>
              ) : (
                <>
                  <div className="agent-thread__body" ref={threadRef}>
                    {showExamples ? (
                      <ExamplePrompts
                        onPick={(text) => {
                          setChatDraftText(rootKey, text);
                          composerRef.current?.focus();
                        }}
                      />
                    ) : null}
                    <AgentTimeline
                      messages={messages}
                      events={events}
                      subagents={{
                        byTurn: nodesByTurn(tree.nodes, selectedID),
                        nodes: tree.nodes,
                        onOpen: openSubagent,
                      }}
                    />
                  </div>
                  {visibleError ? (
                    <p className="agent-error" role="alert">
                      {visibleError}
                    </p>
                  ) : null}
                  {dock}
                  <AgentComposer
                    // Until its send reply, the server may not have begun the turn, and
                    // would refuse an interrupt.
                    runningID={
                      selectedSession?.turnRunning && sendingID !== selectedSession.id
                        ? selectedSession.id
                        : ""
                    }
                    onError={setError}
                    draftKey={rootKey}
                    onSubmit={submitDraft}
                    composerRef={composerRef}
                    busy={busy}
                    blocked={blocked}
                    readOnly={Boolean(selectedSession?.readOnly)}
                    agent={agent}
                    onStop={waiting ? cancelWaiting : undefined}
                  />
                </>
              )}
            </div>
            {wide && railOpen ? <SubagentRail {...listProps} /> : null}
          </div>
        </section>
      )}
    </main>
  );
}
