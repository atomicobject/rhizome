// Chat, a tab of the app's one right pane (SPEC-0140). It talks to the same
// agent chat sessions as the Agent page, and each message carries what the
// user is looking at.
import { skipToken, useQuery, useQueryClient } from "@tanstack/react-query";
import { type CSSProperties, type FormEvent, useEffect, useMemo, useRef, useState } from "react";

import { queryKeys } from "../api/queryKeys";
import { getAgentSession, interruptAgentSession } from "../api/internalAgentClient";
import { ApiError } from "../api/client";
import type { AgentSessionsResponse, AgentSubagentNode, AgentViewContext } from "../api/types";
import type { ChatMode } from "../lib/customViewMessages";
import { useAttention } from "./agent/attentionStore";
import { AttentionDock } from "./agent/AttentionDock";
import { ChatAgentControls, useChatAgent } from "./agent/ChatAgentControls";
import { ChatAgentNotice } from "./agent/ChatAgentNotice";
import { useSkillAutocomplete } from "./agent/SkillAutocomplete";
import { SubagentStrip } from "./agent/SubagentPanel";
import { nodesByTurn, openRequests, ownFlow } from "./agent/subagentTree";
import { SubagentView } from "./agent/SubagentView";
import { upsertListedSession, useAgentThread } from "./agent/useAgentThread";
import { useSubagentTree } from "./agent/useSubagentTree";
import { ATTACH_CITATIONS_EVENT, citationsFromEvent } from "./chat/citation";
import { canSubmitDraft, hasUnconfirmedSend, isDraftEmpty } from "./chat/chatDraft";
import {
  attachChatCitations,
  beginChatSend,
  cancelChatSend,
  chatAvailable,
  chatDraftKey,
  chatSendLive,
  createChatForSubmission,
  endChatSend,
  moveChatDraft,
  moveDraftFromDeletedChat,
  offerChatDraft,
  openChatSubagent,
  postChatSend,
  readChatDraft,
  requestChatSend,
  retargetChatSubmission,
  setChatDraft,
  setChatDraftError,
  setChatDraftText,
  closeSidebarTab,
  openSidebarTab,
  promoteSidebarTab,
  removeSessionFromSidebarTabs,
  selectSidebarTab,
  setChatReturnTo,
  updateSidebarTabTitle,
  settleChatSubmission,
  startNewChat,
  takeChatSubmit,
  useChatDestination,
  useChatDraft,
  useChatPane,
} from "./chat/chatSession";
import { ChatTimeline, ContextChip, Icon } from "./chat/ChatTimeline";
import { DraftField } from "./chat/DraftField";
import type { DraftFieldHandle } from "./chat/draftEditor";
import { boundedContext, CONTEXT_KIND_LABELS, useViewContext } from "./chat/viewContext";
import { tabKeyTarget, trapTab, useModalOverlayFocus } from "./focusManagement";
import { readSingleKey, typingIn } from "./KeyboardShortcuts";
import { notifyLocationChange, useLocationSnapshot } from "./locationStore";
import { PanelResizeHandle } from "./PanelResizeHandle";
import {
  isPhone,
  PANE_RANGE,
  toggleChat,
  togglePaneOpen,
  usePhone,
  useShellPanes,
} from "./shellPanes";
import { PanelIcon } from "./WorkbenchSidebar";

const IS_MAC = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform);

export const CHAT_SHORTCUT = IS_MAC ? "⌥⌘B" : "Ctrl+Alt+B";

/** ⌥⌘B (Ctrl+Alt+B elsewhere). `code`, because Option changes the typed key on a Mac. */
export function isChatShortcut(event: KeyboardEvent): boolean {
  if (event.shiftKey || event.isComposing || event.code !== "KeyB" || !event.altKey) return false;

  return IS_MAC ? event.metaKey && !event.ctrlKey : event.ctrlKey && !event.metaKey;
}

const COMPOSER = "[data-right-pane] .chat-composer .cm-content";

/**
 * Runs a pane toggle. Closing the pane from inside it would drop focus to the
 * page, so focus moves to the top bar's pane toggle.
 */
function keepingFocus(toggle: () => void) {
  const fromInside = document.activeElement?.closest("[data-right-pane]");

  toggle();

  if (fromInside)
    requestAnimationFrame(() => {
      if (!document.activeElement?.closest("[data-right-pane]"))
        document.querySelector<HTMLElement>(".chat-toggle")?.focus();
    });
}

export const togglePane = () => keepingFocus(() => togglePaneOpen());

// Only the active section's pane renders a chat panel.
const chatShowing = () => Boolean(document.querySelector("[data-right-pane] .chat-panel"));

/** Shows the pane on Chat and, unless told not to, focuses the composer. */
export function showChatPane(focus = true) {
  if (!chatShowing()) keepingFocus(() => toggleChat(false));

  if (focus) requestAnimationFrame(() => document.querySelector<HTMLElement>(COMPOSER)?.focus());
}

/**
 * Takes captured citations (`attachToChat`) into the draft on screen, opening
 * Chat when none shows. Focus stays where the person was working, and
 * nothing is sent.
 */
export function useChatCitationReceiver() {
  useEffect(() => {
    const receive = (event: Event) => {
      const { candidates, notice } = citationsFromEvent(event);

      if ((candidates.length || notice) && attachChatCitations(candidates, notice) === "pane")
        showChatPane(false);
    };

    window.addEventListener(ATTACH_CITATIONS_EVENT, receive);

    return () => window.removeEventListener(ATTACH_CITATIONS_EVENT, receive);
  }, []);
}

/**
 * Hands a view's text to chat and shows it (`@rhizome/kit`'s `sendToChat`):
 * `draft` leaves it in the composer, `send` submits it unless the person has
 * an unsent draft (see `requestChatSend`). The error to give the view when
 * this page has no chat.
 */
export function chatFromView(text: string, mode: ChatMode): string | undefined {
  if (!chatAvailable()) return "Rhizome chat is not available on this page.";

  if (mode === "draft") offerChatDraft(text);
  else requestChatSend(text);
  showChatPane();
}

/** `chatFromView` for the workspace's own request buttons: rejects where there is no chat. */
export async function sendToChatPane(text: string, mode: ChatMode) {
  const error = chatFromView(text, mode);

  if (error) throw new Error(error);
}

/** Shows the pane on Chat and focuses the composer, or hides Chat when it shows. */
export function toggleChatPane() {
  if (chatShowing()) keepingFocus(() => toggleChat(true));
  else showChatPane();
}

export function isPaneKey(event: KeyboardEvent): boolean {
  return (
    event.key === "]" &&
    !event.metaKey &&
    !event.ctrlKey &&
    !event.altKey &&
    !typingIn(event.target) &&
    readSingleKey()
  );
}

/**
 * The right pane's shortcuts, in every section: ] toggles the pane, and ⌥⌘B
 * shows it on Chat or hides it when Chat is showing.
 */
export function useChatShortcut() {
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      // The Agent page is the full chat and has no right pane.
      if (event.defaultPrevented || window.location.pathname.startsWith("/agent")) return;

      if (isChatShortcut(event)) {
        // Works from the composer too, so it can close the pane.
        event.preventDefault();

        if (!event.repeat) toggleChatPane();
      } else if (isPaneKey(event)) {
        event.preventDefault();

        if (!event.repeat) togglePane();
      }
    };

    window.addEventListener("keydown", onKeyDown);

    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);
}

/** The top bar's right-pane toggle, at its right end: the pane's one toggle. */
export function PaneToggle({ disabled = false }: { disabled?: boolean }) {
  const { paneCollapsed } = useShellPanes();
  const label = paneCollapsed ? "Show right pane" : "Hide right pane";

  return (
    <button
      type="button"
      className="app-shell__sidebar-toggle chat-toggle"
      aria-label={label}
      aria-expanded={disabled ? undefined : !paneCollapsed}
      aria-keyshortcuts={IS_MAC ? "] Alt+Meta+B" : "] Control+Alt+B"}
      title={
        disabled ? "The Agent page is the full chat" : `${label} (]) · Chat (${CHAT_SHORTCUT})`
      }
      disabled={disabled}
      onClick={(event) => {
        if (isPhone()) event.currentTarget.focus();
        togglePaneOpen();
      }}
    >
      <PanelIcon side="right" />
    </button>
  );
}

function startersFor(kind: AgentViewContext["kind"]): string[] {
  switch (kind) {
    case "note":
      return [
        "Summarize this note",
        "What links here, and why?",
        "Find notes that disagree with this",
      ];
    case "view":
      return ["Which rows need attention?", "Summarize what's here"];
    case "type":
    case "group":
      return ["Which records are missing fields?", "Summarize what's here"];
    case "ontology":
      return ["Explain how these types relate", "Which types have no records yet?"];
    default:
      return ["What changed this week?", "What should I look at first?"];
  }
}

function openInAgent(sessionID: string, subagentID: string, draftKey: string) {
  const params = new URLSearchParams({ session: sessionID });

  if (subagentID) params.set("subagent", subagentID);
  const returnTo = window.location.pathname + window.location.search;
  setChatReturnTo(returnTo);
  window.history.pushState(
    { expandingChat: true, draftKey, returnTo },
    "",
    `/agent?${params.toString()}`,
  );
  notifyLocationChange();
}

const errorText = (cause: unknown) => (cause instanceof Error ? cause.message : String(cause));

/** New chat and Open in Agent, in the pane's header while Chat shows. */
export function ChatHeaderActions({ compactHeader = false }: { compactHeader?: boolean }) {
  const { sessionID, subagentID, activeDraftKey, tabs } = useChatPane();

  return (
    <div className="chat-pane-actions">
      {compactHeader && tabs.length === 1 && !sessionID ? (
        <button
          type="button"
          title="New chat tab"
          aria-label="New chat tab"
          onClick={() => openSidebarTab()}
        >
          <Icon d="M8 3.5v9M3.5 8h9" />
        </button>
      ) : null}
      {sessionID ? (
        <button type="button" title="New chat" aria-label="New chat" onClick={startNewChat}>
          <Icon d="M8 3.5v9M3.5 8h9" />
        </button>
      ) : null}
      <button
        type="button"
        title="Open in Agent"
        aria-label="Open in Agent"
        onClick={() => openInAgent(sessionID, subagentID, activeDraftKey)}
      >
        <Icon d="M6.5 3.5H4a.5.5 0 0 0-.5.5v8a.5.5 0 0 0 .5.5h8a.5.5 0 0 0 .5-.5V9.5M9 3.5h3.5V7M12.5 3.5 7.5 8.5" />
      </button>
    </div>
  );
}

function ChatTabs() {
  const { tabs, activeTabID } = useChatPane();
  const list = useRef<HTMLDivElement>(null);

  const { data } = useQuery<AgentSessionsResponse>({
    queryKey: queryKeys.agent.sessions(),
    queryFn: skipToken,
  });

  const titles = new Map(data?.sessions?.map((row) => [row.id, row.title]));
  const focusSelected = useRef(false);

  useEffect(() => {
    const selected = list.current?.querySelector<HTMLButtonElement>('[aria-selected="true"]');
    selected?.scrollIntoView?.({ inline: "nearest", block: "nearest" });

    if (focusSelected.current) selected?.focus();
    focusSelected.current = false;
  }, [activeTabID, tabs]);

  return (
    <div className="chat-tabs">
      <div ref={list} role="tablist" aria-label="Open chats" className="chat-tabs__list">
        {tabs.map((tab, index) => {
          const title = titles.get(tab.sessionID) || tab.title || "New chat";
          const active = tab.id === activeTabID;

          const close = () => {
            focusSelected.current = true;
            closeSidebarTab(tab.id);
          };

          return (
            <div key={tab.id} className="chat-tabs__item" role="presentation">
              <button
                type="button"
                role="tab"
                title={title}
                aria-selected={active}
                tabIndex={active ? 0 : -1}
                onClick={() => selectSidebarTab(tab.id)}
                onKeyDown={(event) => {
                  if (event.key === "Delete") {
                    event.preventDefault();
                    close();

                    return;
                  }

                  const next = tabKeyTarget(event.key, index, tabs.length);

                  if (next === null) return;
                  event.preventDefault();
                  const target = tabs[next]!;

                  if (target.id !== activeTabID) {
                    focusSelected.current = true;
                    selectSidebarTab(target.id);
                  }
                }}
              >
                {title}
              </button>
              <button
                type="button"
                aria-label={tab.subagentID ? "Close parent chat tab" : `Close ${title} tab`}
                title={`Close ${title} tab`}
                className="chat-tabs__close"
                onClick={(event) => {
                  event.stopPropagation();
                  close();
                }}
              >
                ×
              </button>
            </div>
          );
        })}
      </div>
      <button
        type="button"
        aria-label="New chat tab"
        title="New chat tab"
        onClick={() => {
          focusSelected.current = true;
          openSidebarTab();
        }}
      >
        +
      </button>
    </div>
  );
}

export function ChatPanel({ compactHeader = false }: { compactHeader?: boolean }) {
  const { activeTabID, tabs, sessionID } = useChatPane();

  return (
    <>
      {compactHeader && tabs.length === 1 && !sessionID ? null : <ChatTabs />}
      <ChatConversation key={activeTabID} />
    </>
  );
}

function ChatConversation() {
  const log = useRef<HTMLDivElement>(null);
  const composerRef = useRef<DraftFieldHandle>(null);
  const { pathname, search } = useLocationSnapshot();
  const context = useViewContext();

  const {
    sessionID,
    sending,
    submit,
    subagentID,
    activeTabID,
    activeDraftKey: draftKey,
  } = useChatPane();

  const draft = useChatDraft(draftKey);
  const retry = hasUnconfirmedSend(draft);
  const canSend = canSubmitDraft(draft);
  const [error, setError] = useState("");
  const visibleError = error || draft.sendError;
  // The page whose context the user detached; moving on re-attaches.
  const [detachedFrom, setDetachedFrom] = useState<string | null>(null);
  const routeKey = `${pathname}?${search}`;
  const attachContext = detachedFrom !== routeKey;
  const contextRef = useRef(context);

  contextRef.current = context;

  const describePage = () => ({
    title: contextRef.current.title,
    route: contextRef.current.route,
  });

  const tree = useSubagentTree(sessionID, Boolean(subagentID));
  const thread = useAgentThread(sessionID, describePage, tree.applyEvent);
  // The root's own transcript; its CLI's subagents show as cards.
  const events = useMemo(() => ownFlow(thread.events), [thread.events]);
  const { closed } = useAttention();
  const requests = openRequests(sessionID, thread.events, tree.pending, closed);
  const subagent = subagentID ? tree.nodes.find((node) => node.id === subagentID) : undefined;
  const openSubagent = (node: AgentSubagentNode) => openChatSubagent(node.id);
  const replyKey = subagent && subagent.origin !== "native" ? chatDraftKey(subagent.sessionId) : "";

  // A citation joins the composer on screen; a read-only subagent has none,
  // so it joins the conversation's, which shows.
  useChatDestination(replyKey || draftKey, () => {
    if (subagentID && !replyKey) openChatSubagent("");
  });

  const session = thread.sessionQuery.data?.session;
  useEffect(() => {
    if (session?.title) updateSidebarTabTitle(session.id, session.title);
  }, [session]);
  const agent = useChatAgent(session);

  const skills = useSkillAutocomplete({
    draft: draft.text,
    onChange: setChatDraft,
    composerRef,
    agent,
    disabled: false,
  });

  const queryClient = useQueryClient();
  const ownSend = draft.delivery?.status === "sending";
  const blocked = Boolean(agent.blocker) || (sending && !ownSend);

  // The store holds a send from the first keypress until it returns, so a
  // second Enter, even from a pane mounted meanwhile, cannot start a second
  // session or turn.
  const running = ownSend || thread.isSending || thread.turnRunning;
  const empty = thread.messages.length === 0 && events.length === 0;

  // A session deleted on the Agent page, which archives it, starts over,
  // keeping what the composer holds, a view's waiting request included. A
  // failed read for any other reason keeps the conversation and draft.
  const sessionGone =
    sessionID !== "" &&
    ((thread.sessionQuery.error instanceof ApiError && thread.sessionQuery.error.status === 404) ||
      session?.archived === true);

  useEffect(() => {
    if (!sessionGone) return;

    // A send still waiting would otherwise post to the deleted chat.
    if (ownSend) cancelChatSend();
    moveDraftFromDeletedChat(
      sessionID,
      session?.archived ? thread.sessionQuery.data?.messages : undefined,
    );
    removeSessionFromSidebarTabs(sessionID);
  }, [sessionGone]);

  // The log stays on the newest message, also when the pane resizes or the
  // page settles around it, unless the user scrolled up to read.
  const pinned = useRef(true);

  // New messages and events follow the log only while it is pinned to the
  // bottom; sending pins it again.
  useEffect(() => {
    if (log.current && pinned.current) log.current.scrollTop = log.current.scrollHeight;
  }, [thread.messages, events]);

  useEffect(() => {
    const element = log.current;

    if (!element || !("ResizeObserver" in window)) return;

    const observer = new ResizeObserver(() => {
      if (pinned.current) element.scrollTop = element.scrollHeight;
    });

    observer.observe(element);

    return () => observer.disconnect();
    // Opening a subagent unmounts the log; returning mounts a new one.
  }, [Boolean(subagent)]);

  /** A suggested question goes through the same draft and retry path. */
  const send = async (starter?: string) => {
    if (running || blocked) return;

    if (starter) {
      const current = readChatDraft(draftKey);

      if (hasUnconfirmedSend(current) || !isDraftEmpty(current)) return;
      setChatDraftText(draftKey, starter);
    }

    const attempt = beginChatSend(draftKey, attachContext ? boundedContext(context) : undefined);

    if (!attempt) return;
    const { id } = attempt;
    let { submission } = attempt;
    let key = draftKey;
    let delivered = false;
    let failure: unknown;

    pinned.current = true;
    setError("");

    try {
      // The open chat's agent decides whether it can take the message, so a
      // chat still loading is read first.
      const open =
        submission.unconfirmedSessionID === undefined && sessionID
          ? await queryClient
              .ensureQueryData({
                queryKey: queryKeys.agent.session(sessionID),
                queryFn: ({ signal }) => getAgentSession(sessionID, { signal }),
              })
              .catch(() => undefined)
          : undefined;

      // Then the latest choice, including one made while the chat was read.
      if (!(await agent.saved()) || !chatSendLive(id)) return;

      // A choice of another agent starts a new chat with it, and so does an
      // open chat that could not be read, since its agent is unknown.
      let target =
        submission.unconfirmedSessionID ??
        (!open || agent.startsNewChat(open.session.harness) ? "" : sessionID);

      // An agent chosen while the chat opened gets a chat of its own.
      let title: string | undefined;

      while (!target) {
        const created = await createChatForSubmission(submission);
        upsertListedSession(queryClient, created.session);
        title = created.session.title;

        // A send stopped meanwhile must not select its chat over a newer one.
        if (!(await agent.saved()) || !chatSendLive(id)) return;

        if (!agent.startsNewChat(created.session.harness)) target = created.session.id;
        else submission = retargetChatSubmission(draftKey, submission);
      }

      if (target !== sessionID) {
        // The draft goes with its message, so a failure returns it there.
        key = moveChatDraft(draftKey, chatDraftKey(target));
        promoteSidebarTab(activeTabID, target, title);
      }

      // A permission mode or model chosen while the chat opened is saved
      // before the message runs on it.
      if (!(await agent.saved())) return;

      if (!postChatSend(id)) return;
      const startupError = await thread.send(target, submission);

      delivered = true;

      if (startupError) setChatDraftError(chatDraftKey(target), startupError.message);
    } catch (cause) {
      failure = cause;

      if (chatSendLive(id)) setChatDraftError(key, errorText(cause));
    } finally {
      settleChatSubmission(submission, delivered, failure);
      endChatSend(id);
    }
  };

  // A view's text sends once the pane can take it: once settings and the open
  // chat load, after a running turn, and never while the agent is unavailable,
  // when it stays in the composer.
  useEffect(() => {
    const loading =
      !agent.loaded || sessionGone || (sessionID !== "" && thread.sessionQuery.isPending);

    if (submit === null || sending || running || loading) return;

    // The view's text is the draft, so it sends as one.
    if (takeChatSubmit() !== null && !blocked && !retry) void send();
  });

  const stop = async () => {
    // A message still waiting for its choice to save or its chat to open
    // has no turn to interrupt.
    if ((ownSend && cancelChatSend()) || !sessionID) return;

    try {
      await interruptAgentSession(sessionID);
    } catch (cause) {
      setError(errorText(cause));
    }
  };

  const onSubmit = (event: FormEvent) => {
    event.preventDefault();
    void send();
  };

  const dock = (
    <AttentionDock
      rootID={sessionID}
      requests={requests}
      nodes={tree.nodes}
      openID={subagent?.id}
      onInspect={openSubagent}
    />
  );

  const strip = (
    <SubagentStrip
      nodes={tree.nodes}
      rootID={sessionID}
      openID={subagent?.id}
      onOpen={openSubagent}
      onError={setError}
    />
  );

  if (subagent)
    return (
      <div className="chat-panel">
        {strip}
        <SubagentView
          key={subagent.id}
          rootID={sessionID}
          rootTitle={session?.title || "Chat"}
          node={subagent}
          nodes={tree.nodes}
          rootEvents={thread.events}
          compact
          describePage={describePage}
          footer={
            <>
              {visibleError ? (
                <p className="chat-error chat-error--composer" role="alert">
                  {visibleError}
                </p>
              ) : null}
              {dock}
            </>
          }
          onBack={() => openChatSubagent("")}
          onOpen={openSubagent}
          onError={setError}
        />
      </div>
    );

  return (
    <div className="chat-panel">
      {strip}
      <div
        className="chat-drawer__log"
        ref={log}
        role="log"
        aria-live="polite"
        aria-label="Conversation"
        onScroll={(event) => {
          const element = event.currentTarget;

          pinned.current = element.scrollHeight - element.scrollTop - element.clientHeight < 24;
        }}
      >
        {empty &&
        isDraftEmpty(draft) &&
        !retry &&
        !blocked &&
        !(sessionID && thread.sessionQuery.isPending) ? (
          <div className="chat-drawer__empty">
            <p>Ask about what you're looking at.</p>
            <div className="chat-starters">
              {startersFor(context.kind).map((starter) => (
                <button key={starter} type="button" onClick={() => void send(starter)}>
                  {starter}
                </button>
              ))}
            </div>
          </div>
        ) : null}
        <ChatTimeline
          messages={thread.messages}
          events={events}
          running={running}
          autoNote={agent.choice?.permissionMode === "auto" ? "Allowed by auto mode" : undefined}
          subagents={{
            byTurn: nodesByTurn(tree.nodes, sessionID),
            nodes: tree.nodes,
            onOpen: openSubagent,
          }}
        />
      </div>
      {visibleError ? (
        <p className="chat-error chat-error--composer" role="alert">
          {visibleError}
        </p>
      ) : null}
      {dock}
      <form className="agent-composer chat-composer" onSubmit={onSubmit}>
        <ChatAgentNotice agent={agent} />
        <DraftField
          draftKey={draftKey}
          fieldRef={composerRef}
          skills={skills}
          leading={
            attachContext ? (
              <ContextChip context={context} onRemove={() => setDetachedFrom(routeKey)} />
            ) : (
              <button type="button" className="chat-attach" onClick={() => setDetachedFrom(null)}>
                + {CONTEXT_KIND_LABELS[context.kind]} “{context.title}”
              </button>
            )
          }
          placeholder={`Ask about ${context.title}…`}
          onKeyDown={(event) => {
            if (event.key === "Enter" && !event.shiftKey && !event.isComposing) {
              event.preventDefault();
              void send();
            }
          }}
        >
          <ChatAgentControls agent={agent} />
          {running ? (
            <button type="button" className="button" onClick={() => void stop()}>
              Stop
            </button>
          ) : (
            <button
              type="submit"
              className={`button${canSend ? " button--primary" : ""}`}
              disabled={!canSend || blocked}
            >
              {retry ? "Retry send" : "Send"}
            </button>
          )}
        </DraftField>
      </form>
    </div>
  );
}

type DrawerStyle = CSSProperties & { "--pane-width": string };

/**
 * The right pane for sections with nothing of their own to show there, so it
 * holds only Chat. Notes hosts Chat as a tab of its own pane instead.
 */
export function ChatDrawer() {
  const ref = useRef<HTMLElement>(null);
  const panes = useShellPanes();
  const phone = usePhone();
  const modal = phone && panes.paneOverlay;

  useModalOverlayFocus(panes.chatOpen && modal, ref);

  if (!panes.chatOpen) return null;

  const style: DrawerStyle = { "--pane-width": `${panes.paneWidth}px` };

  return (
    <aside
      ref={ref}
      tabIndex={modal ? -1 : undefined}
      aria-modal={modal || undefined}
      className={`chat-drawer${panes.paneOverlay ? " is-overlay" : ""}`}
      style={style}
      aria-label="Chat"
      data-right-pane
      onKeyDown={(event) => {
        // An overlay covers the content, so Escape gives the content back.
        if (panes.paneOverlay && event.key === "Escape" && !event.defaultPrevented) {
          event.preventDefault();
          togglePane();
        } else if (modal && ref.current) {
          trapTab(event, ref.current);
        }
      }}
    >
      {panes.paneOverlay ? null : (
        <PanelResizeHandle
          label="Resize right pane"
          range={PANE_RANGE}
          value={panes.paneWidth}
          edge="start"
          cssVar="--pane-width"
          target={ref}
          onResize={panes.setPaneWidth}
        />
      )}
      {/* Same header as the Notes pane, with Chat its only tab. */}
      <div className="notes-right-rail__header">
        <div className="notes-right-rail__tabs" role="tablist" aria-label="Right pane">
          <button
            type="button"
            role="tab"
            id="chat-drawer-tab"
            className="notes-right-rail__tab"
            aria-selected
            aria-controls="chat-drawer-panel"
          >
            Chat
          </button>
        </div>
        <ChatHeaderActions />
        <button
          type="button"
          className="notes-right-rail__close"
          aria-label="Hide right pane"
          aria-keyshortcuts="]"
          title="Hide right pane (])"
          onClick={togglePane}
        >
          <Icon d="M4 4l8 8M12 4l-8 8" />
        </button>
      </div>
      <div
        className="notes-right-rail__chat"
        id="chat-drawer-panel"
        role="tabpanel"
        aria-labelledby="chat-drawer-tab"
      >
        <ChatPanel />
      </div>
    </aside>
  );
}
