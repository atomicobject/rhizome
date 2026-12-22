import { useEffect, useLayoutEffect, useMemo, useRef, useSyncExternalStore } from "react";

import { ApiError } from "../../api/client";
import { createAgentSession, uploadAgentAttachment } from "../../api/internalAgentClient";
import { isCallable, isString, isJsonObject } from "../../api/parse";
import type { AgentMessage, AgentViewContext } from "../../api/types";
import type { CitationCandidate } from "./citation";
import {
  beginUpload,
  type ChatDraft,
  type ChatSubmission,
  EMPTY_DRAFT,
  finishUpload,
  hasUnconfirmedSend,
  isDraftBlank,
  isDraftEmpty,
  prepareSubmission,
  type SendOutcome,
  settleDraft,
  takeSubmission,
  withCitations,
  withMention,
  withNote,
  withoutCitation,
  withText,
} from "./chatDraft";

const SESSION_KEY = "rhizome:chat:session:v1";

const TABS_KEY = "rhizome:chat:tabs:v1";

export type ChatTab = { id: string; sessionID: string; title?: string; subagentID: string };

type Sidebar = { tabs: ChatTab[]; activeTabID: string };

type Submit = { draft: ChatDraft; page: string };

type ChatPaneState = Sidebar & {
  sessionID: string;
  subagentID: string;
  activeDraftKey: string;
  sending: boolean;
  submit: Submit | null;
  drafts: ReadonlyMap<string, ChatDraft>;
  returnTo: string;
};

let state: ChatPaneState | null = null;

const listeners = new Set<() => void>();

// The original composer shares "new" with the Agent page.
export const chatDraftKey = (sessionID: string, tabID?: string) =>
  sessionID ? `session:${sessionID}` : tabID && tabID !== "default" ? `new:${tabID}` : "new";

export const chatPaneDraftKey = () => current().activeDraftKey;

function loadSidebar(): Sidebar {
  let sessionID = "";

  try {
    sessionID = window.localStorage.getItem(SESSION_KEY) ?? "";
    const saved: unknown = JSON.parse(window.localStorage.getItem(TABS_KEY) ?? "null");
    const ids = new Set<string>();
    const sessions = new Set<string>();

    if (
      isJsonObject(saved) &&
      isString(saved.activeTabID) &&
      Array.isArray(saved.tabs) &&
      saved.tabs.length
    ) {
      const tabs: ChatTab[] = [];

      for (const tab of saved.tabs) {
        if (
          !isJsonObject(tab) ||
          !isString(tab.id) ||
          !tab.id ||
          ids.has(tab.id) ||
          !isString(tab.sessionID) ||
          (tab.sessionID && sessions.has(tab.sessionID))
        )
          break;
        ids.add(tab.id);
        sessions.add(tab.sessionID);
        tabs.push({
          id: tab.id,
          sessionID: tab.sessionID,
          title: isString(tab.title) ? tab.title : undefined,
          subagentID: isString(tab.subagentID) ? tab.subagentID : "",
        });
      }

      if (tabs.length === saved.tabs.length && ids.has(saved.activeTabID))
        return { tabs, activeTabID: saved.activeTabID };
    }
  } catch {
    // Storage may be unavailable or contain an incomplete write.
  }

  const initial = { tabs: [{ id: "default", sessionID, subagentID: "" }], activeTabID: "default" };

  if (sessionID) saveSidebar(initial, sessionID);

  return initial;
}

function saveSidebar({ tabs, activeTabID }: Sidebar, sessionID: string) {
  try {
    window.localStorage.setItem(TABS_KEY, JSON.stringify({ tabs, activeTabID }));

    if (sessionID) window.localStorage.setItem(SESSION_KEY, sessionID);
    else window.localStorage.removeItem(SESSION_KEY);
  } catch {
    // Drafts and tabs still work in memory.
  }
}

function activeSidebar({ tabs, activeTabID }: Sidebar) {
  const tab = tabs.find((item) => item.id === activeTabID)!;
  const { sessionID, subagentID } = tab;

  return {
    tabs,
    activeTabID,
    sessionID,
    subagentID,
    activeDraftKey: chatDraftKey(sessionID, tab.id),
  };
}

function current(): ChatPaneState {
  return (state ??= {
    ...activeSidebar(loadSidebar()),
    sending: false,
    submit: null,
    drafts: new Map(),
    returnTo: "",
  });
}

function update(change: Partial<ChatPaneState>) {
  state = { ...current(), ...change };

  for (const listener of listeners) listener();
}

function subscribe(listener: () => void) {
  listeners.add(listener);

  return () => listeners.delete(listener);
}

export const useChatPane = () => useSyncExternalStore(subscribe, current, current);

export const setChatReturnTo = (returnTo: string) => update({ returnTo });

export const useChatReturnTo = () => useChatPane().returnTo;

export function useSidebarSessionIDs(): ReadonlySet<string> {
  const tabs = useSyncExternalStore(
    subscribe,
    () => current().tabs,
    () => current().tabs,
  );

  return useMemo(() => new Set(tabs.map((tab) => tab.sessionID).filter(Boolean)), [tabs]);
}

export const isSessionInSidebar = (id: string) =>
  Boolean(id) && current().tabs.some((tab) => tab.sessionID === id);

function setTabs(tabs: ChatTab[], activeTabID = current().activeTabID) {
  const sidebar = activeSidebar({ tabs, activeTabID });
  saveSidebar(sidebar, sidebar.sessionID);
  update({
    ...sidebar,
    submit: activeTabID === current().activeTabID ? current().submit : null,
  });
}

export function selectSidebarTab(id: string) {
  const { tabs, activeTabID } = current();

  if (id !== activeTabID && tabs.some((tab) => tab.id === id)) setTabs(tabs, id);
}

export function openSidebarTab({
  sessionID = "",
  title,
}: { sessionID?: string; title?: string } = {}) {
  const { tabs } = current();
  const existing = sessionID && tabs.find((tab) => tab.sessionID === sessionID);

  if (existing) {
    if (title !== undefined) updateSidebarTabTitle(sessionID, title);
    selectSidebarTab(existing.id);

    return existing.id;
  }

  const { activeTabID, activeDraftKey, sessionID: activeSessionID } = current();

  // A chat opens in place of a new one nothing was typed in.
  if (sessionID && !activeSessionID && isDraftBlank(readChatDraft(activeDraftKey))) {
    promoteSidebarTab(activeTabID, sessionID, title);

    return activeTabID;
  }

  const id = mintID();
  setTabs([...tabs, { id, sessionID, title, subagentID: "" }], id);

  return id;
}

export function closeSidebarTab(id: string) {
  const { tabs, activeTabID } = current();
  const index = tabs.findIndex((tab) => tab.id === id);

  if (index < 0) return;
  const remaining = tabs.filter((tab) => tab.id !== id);

  if (!remaining.length) remaining.push({ id: mintID(), sessionID: "", subagentID: "" });
  const next = remaining[Math.min(index, remaining.length - 1)]!;
  setTabs(remaining, activeTabID === id ? next.id : activeTabID);
}

export function promoteSidebarTab(id: string, sessionID: string, title?: string) {
  const { tabs, activeTabID } = current();
  const source = tabs.find((tab) => tab.id === id);

  if (!source || !sessionID) return;
  const existing = tabs.find((tab) => tab.sessionID === sessionID);

  if (existing && existing.id !== id) {
    setTabs(
      tabs.filter((tab) => tab.id !== id),
      activeTabID === id ? existing.id : activeTabID,
    );

    if (title !== undefined) updateSidebarTabTitle(sessionID, title);

    return;
  }

  setTabs(tabs.map((tab) => (tab.id === id ? { id, sessionID, title, subagentID: "" } : tab)));
}

export function updateSidebarTabTitle(sessionID: string, title: string) {
  const { tabs } = current();

  if (!sessionID || !tabs.some((tab) => tab.sessionID === sessionID && tab.title !== title)) return;
  setTabs(tabs.map((tab) => (tab.sessionID === sessionID ? { ...tab, title } : tab)));
}

export function removeSessionFromSidebarTabs(sessionID: string) {
  if (!sessionID) return;
  const { tabs } = current();
  const tab = tabs.find((tab) => tab.sessionID === sessionID);

  if (!tab) return;

  if (readChatDraft(chatDraftKey("", tab.id)) !== EMPTY_DRAFT || tabs.length === 1)
    setTabs(
      tabs.map((item) => (item === tab ? { id: tab.id, sessionID: "", subagentID: "" } : item)),
    );
  else closeSidebarTab(tab.id);
}

export function setChatSession(sessionID: string) {
  if (sessionID === current().sessionID) return;

  if (sessionID) promoteSidebarTab(current().activeTabID, sessionID);
  else removeSessionFromSidebarTabs(current().sessionID);
}

export function openChatSubagent(subagentID: string) {
  const { tabs, activeTabID } = current();
  setTabs(tabs.map((tab) => (tab.id === activeTabID ? { ...tab, subagentID } : tab)));
}

export const readChatDraft = (key: string) => current().drafts.get(key) ?? EMPTY_DRAFT;

export function useChatDraft(key: string): ChatDraft {
  const read = () => readChatDraft(key);

  return useSyncExternalStore(subscribe, read, read);
}

function changeDraft(key: string, change: (draft: ChatDraft) => ChatDraft, extra = {}) {
  const drafts = new Map(current().drafts);
  const next = change(readChatDraft(key));

  if (isDraftBlank(next)) drafts.delete(key);
  else drafts.set(key, next);
  update({ drafts, ...extra });
}

const mintID = () =>
  isCallable(globalThis.crypto?.randomUUID)
    ? globalThis.crypto.randomUUID()
    : `c-${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;

/** The person's typing; `caret` is where the edit left it. */
export const setChatDraftText = (key: string, text: string, caret?: number) =>
  changeDraft(key, (draft) => withText(draft, text, caret));

export const setChatDraftError = (key: string, sendError?: string) =>
  changeDraft(key, (draft) => ({ ...draft, sendError }));

export const addChatCitations = (key: string, candidates: CitationCandidate[], notice?: string) =>
  changeDraft(key, (draft) =>
    withCitations(draft, candidates, mintID, new Date().toISOString(), notice),
  );

export async function uploadChatFile(key: string, file: File, at: number) {
  const id = mintID();

  changeDraft(key, (draft) => beginUpload(draft, id, at));

  const result = await uploadAgentAttachment(file).catch((cause) => ({
    error: cause instanceof Error ? cause.message : String(cause),
  }));

  // Creating or deleting a chat can move the draft while its file uploads.
  for (const [target, draft] of current().drafts) {
    if (!draft.uploads.some((upload) => upload.id === id)) continue;
    changeDraft(target, () => finishUpload(draft, id, result, new Date().toISOString()));

    return;
  }
}

/** Stops waiting on the draft's uploads; a result that arrives later finds no upload and is dropped. */
export const cancelChatUploads = (key: string) =>
  changeDraft(key, (draft) => ({ ...draft, uploads: [] }));

export const removeChatCitation = (key: string, id: string) =>
  changeDraft(key, (draft) => withoutCitation(draft, id));

export const setChatCitationNote = (key: string, id: string, note: string) =>
  changeDraft(key, (draft) => withNote(draft, id, note));

/** Links the reference just inserted at `start` to its citation. */
export const linkChatMention = (key: string, id: string, start: number) =>
  changeDraft(key, (draft) => withMention(draft, id, start));

/** Takes the submitted snapshot before waiting for settings or chat creation. */
export function takeChatSubmission(key: string): ChatSubmission | null {
  const submission = prepareSubmission(readChatDraft(key), mintID);

  if (submission) changeDraft(key, (draft) => takeSubmission(draft, submission));

  return submission;
}

/** A failed harness match at creation needs a different chat and submission id. */
export function retargetChatSubmission(key: string, submission: ChatSubmission): ChatSubmission {
  const next = { ...submission, clientSubmissionId: mintID(), unconfirmedSessionID: undefined };

  if (activeSubmission === submission) activeSubmission = next;
  changeDraft(key, (draft) => ({ ...draft, delivery: { status: "sending", submission: next } }));

  return next;
}

export const isChatRejection = (cause: unknown): cause is ApiError =>
  cause instanceof ApiError && cause.status >= 400 && cause.status < 500 && cause.status !== 408;

const missingArchivedSend =
  "The deleted chat has no saved copy of the previous send. Your next draft is ready.";

export class DeletedChatSend extends Error {
  constructor() {
    super(missingArchivedSend);
  }
}

export class UnconfirmedChatSend extends Error {
  constructor(
    readonly sessionID: string,
    cause: unknown,
  ) {
    super(cause instanceof Error ? cause.message : String(cause), { cause });
  }
}

export async function createChatForSubmission(submission: ChatSubmission) {
  const title = (submission.text.trim() || submission.citations[0]?.label || "").slice(0, 48);

  try {
    return await createAgentSession(title, submission.clientSubmissionId);
  } catch (cause) {
    if (isChatRejection(cause)) throw cause;
    throw new UnconfirmedChatSend("", cause);
  }
}

/** Settles the attempt wherever its draft moved, even if its composer unmounted. */
export function settleChatSubmission(
  submission: ChatSubmission,
  delivered: boolean,
  cause?: unknown,
) {
  let outcome: SendOutcome = "failed";
  const previousTarget = submission.unconfirmedSessionID;

  if (delivered) outcome = "delivered";
  else if (cause instanceof DeletedChatSend) outcome = "retired";
  else if (cause instanceof UnconfirmedChatSend)
    outcome = { unconfirmedSessionID: cause.sessionID };
  else if (
    (previousTarget && !isChatRejection(cause)) ||
    (previousTarget === "" && cause === undefined)
  )
    // The message sender only forwards a rejection after checking the stored history.
    outcome = { unconfirmedSessionID: previousTarget };

  for (const [key, draft] of current().drafts)
    if (draft.delivery?.submission === submission)
      changeDraft(key, () => settleDraft(draft, submission, outcome));
}

/** A deleted conversation owns its pending send; only the next draft moves to a new chat. */
export function moveDraftFromDeletedChat(sessionID: string, messages?: AgentMessage[]) {
  const key = chatDraftKey(sessionID);
  const submission = readChatDraft(key).delivery?.submission;

  if (submission?.unconfirmedSessionID === sessionID) {
    const saved = messages?.some(
      (message) =>
        message.role === "user" &&
        message.id > 0 &&
        message.clientSubmissionId === submission.clientSubmissionId,
    );

    changeDraft(key, (draft) => ({
      ...draft,
      delivery: undefined,
      sendError: saved
        ? undefined
        : messages
          ? missingArchivedSend
          : "The previous send belonged to a deleted chat. Your next draft is ready.",
    }));
  }

  const tab = current().tabs.find((item) => item.sessionID === sessionID);

  if (moveChatDraft(key, chatDraftKey("", tab?.id)) === key)
    moveChatDraft(key, `recovered:${mintID()}`);
}

export const isRecoveredDraft = (key: string) => key.startsWith("recovered:");

/** Switch between intact drafts without merging their text or renumbering citations. */
export function openRecoveredDraft(key: string) {
  const { drafts, sending } = current();
  const recovered = drafts.get(key);

  if (sending || !isRecoveredDraft(key) || !recovered) return;
  const newKey = chatDraftKey("");
  const active = drafts.get(newKey);
  const next = new Map(drafts);

  next.set(newKey, recovered);

  if (active) next.set(key, active);
  else next.delete(key);
  update({ drafts: next, submit: null });
}

/**
 * Moves a draft to the chat its message went to, such as one created for
 * it. A destination that already holds a draft keeps it, and this one stays.
 */
export function moveChatDraft(from: string, to: string): string {
  const { drafts } = current();
  const moving = drafts.get(from);

  if (from === to || !moving) return to;

  if (drafts.has(to)) return from;
  const next = new Map(drafts);
  // The field's undo history stays behind, so nothing can restore a deleted mention.
  const moved = moving.removedMentions.length ? { ...moving, removedMentions: [] } : moving;

  next.delete(from);

  if (!isDraftBlank(moved)) next.set(to, moved);

  // Starting the conversation frees the composer for the other unsent message.
  if (from === chatDraftKey("")) {
    const other = [...next].find(([key]) => isRecoveredDraft(key));

    if (other) {
      next.set(from, other[1]);
      next.delete(other[0]);
    }
  }

  update({ drafts: next });

  return to;
}

/** The person's typing in the pane's own conversation. */
export const setChatDraft = (text: string) => setChatDraftText(chatPaneDraftKey(), text);

/**
 * Puts text in the composer for the person to edit and send. An unsent draft
 * stays ahead of it, and text the draft already holds is not added again.
 */
export function offerChatDraft(text: string) {
  const draft = readChatDraft(chatPaneDraftKey());

  if (draft.text.includes(text)) return;
  setChatDraft(draft.text.length ? `${draft.text}\n\n${text}` : text);
}

/**
 * Submits text for a view (`@rhizome/kit`'s `sendToChat`): it fills the empty
 * composer and the pane sends it. An unsent draft, attachments included, is
 * never replaced or sent unseen, so the text goes after it, as
 * `offerChatDraft` does, for the person to send.
 */
export function requestChatSend(text: string) {
  const key = chatPaneDraftKey();
  const currentDraft = readChatDraft(key);

  if (!isDraftEmpty(currentDraft) || hasUnconfirmedSend(currentDraft)) {
    offerChatDraft(text);

    return;
  }

  const draft = withText(currentDraft, text);

  changeDraft(key, () => draft, { submit: { draft, page: window.location.href } });
}

/**
 * Takes the text a view asked to send, still in the pane's draft. Null when
 * there is none, or when the person changed the draft or moved to another
 * page meanwhile, which leaves it in the composer for them to send.
 */
export function takeChatSubmit(): string | null {
  const { submit } = current();

  if (submit === null) return null;
  update({ submit: null });

  return submit.draft === readChatDraft(chatPaneDraftKey()) && submit.page === window.location.href
    ? submit.draft.text
    : null;
}

let available = false;

/** Whether this page shows chat; the app shell says so, and a view's request needs it. */
export const chatAvailable = () => available;

export function setChatAvailable(value: boolean) {
  available = value;
}

// The composers on screen, newest last; a citation joins the newest one's draft.
type Destination = { key: string; reveal: { current?: () => void } };

const destinations: Destination[] = [];

/**
 * Makes `key` the draft a citation joins while this component shows its
 * composer. `reveal` brings that composer into view, such as from a
 * read-only subagent.
 */
export function useChatDestination(key: string, reveal?: () => void) {
  const revealRef = useRef(reveal);

  revealRef.current = reveal;

  // Registers during the commit that shows the composer, so a citation that
  // arrives right after a conversation appears joins that conversation's draft.
  useLayoutEffect(() => {
    const entry: Destination = { key, reveal: revealRef };

    destinations.push(entry);

    return () => {
      destinations.splice(destinations.indexOf(entry), 1);
    };
  }, [key]);
}

/**
 * Adds captured items to the draft of the composer on screen, or, when none
 * shows, to the pane's own conversation, which the caller then shows. Never
 * sends. `unavailable` when this page has no chat.
 */
export function attachChatCitations(candidates: CitationCandidate[], notice?: string) {
  const target = destinations.at(-1);

  if (target) {
    addChatCitations(target.key, candidates, notice);
    target.reveal.current?.();

    return "shown";
  }

  if (!available) return "unavailable";
  openChatSubagent("");
  addChatCitations(chatPaneDraftKey(), candidates, notice);

  return "pane";
}

// The send in flight, and whether it has reached the server, after which
// Stop interrupts its turn instead of cancelling it.
let claim = 0;

let posted = false;

let activeSubmission: ChatSubmission | undefined;

/** Claims the root send and takes its snapshot together. */
export function beginChatSend(key: string, context?: AgentViewContext) {
  if (current().sending) return;
  const submission = prepareSubmission(readChatDraft(key), mintID, context);

  if (!submission) return;
  const id = ++claim;

  posted = false;
  activeSubmission = submission;
  changeDraft(key, (draft) => takeSubmission(draft, submission), { sending: true });

  return { id, submission };
}

/** False once Stop cancelled the send. */
export const chatSendLive = (id: number) => id === claim;

/** Marks the send as going to the server; false when Stop cancelled it first. */
export function postChatSend(id: number): boolean {
  if (!chatSendLive(id)) return false;
  posted = true;

  return true;
}

/** Cancels a send that has not reached the server; false when there is none. */
export function cancelChatSend(): boolean {
  if (!current().sending || posted) return false;
  claim++;

  if (activeSubmission) settleChatSubmission(activeSubmission, false);
  activeSubmission = undefined;
  update({ sending: false });

  return true;
}

/**
 * Sends for Enter. While another message is still on its way, which takes as
 * long as the agent takes to start, it waits and then sends this draft, unless
 * the person has changed the draft, gone to another draft, or the earlier
 * message came back.
 */
export function useEnterToSend(draftKey: string, inFlight: boolean, send: () => void) {
  const draft = useChatDraft(draftKey);
  const held = useRef<Pick<ChatDraft, "text" | "citations"> & { key: string }>(undefined);

  useEffect(() => {
    if (held.current === undefined || inFlight) return;
    const { key, text, citations } = held.current;

    // A new chat's draft moves to the chat's own key; one left behind stays.
    const old = readChatDraft(key);
    const left = key !== draftKey && old.text === text && old.citations === citations;

    held.current = undefined;

    if (!left && draft.text === text && draft.citations === citations && !draft.delivery) send();
  });

  return () => {
    if (!inFlight) send();
    else if (!isDraftEmpty(draft))
      held.current = { key: draftKey, text: draft.text, citations: draft.citations };
  };
}

export function endChatSend(id: number) {
  if (!chatSendLive(id)) return;
  activeSubmission = undefined;
  update({ sending: false });
}

/**
 * Starts over: the next message opens a new session, and one still waiting to
 * send is dropped. The old session stays on the Agent page with its draft.
 */
export function startNewChat() {
  if (readChatDraft(chatPaneDraftKey()).delivery?.status === "sending") cancelChatSend();
  const defaultDraft = chatDraftKey("");

  const restore =
    current().drafts.has(defaultDraft) &&
    !current().tabs.some((tab) => !tab.sessionID && tab.id === "default");

  openSidebarTab();

  if (restore) moveChatDraft(defaultDraft, chatPaneDraftKey());
}

/** Forget the cached state; tests call this after changing storage. */
export function resetChatPaneForTests() {
  state = null;
}
