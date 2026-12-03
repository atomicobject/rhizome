import { useLayoutEffect, useRef, useSyncExternalStore } from "react";

import { ApiError } from "../../api/client";
import { createAgentSession } from "../../api/internalAgentClient";
import { isCallable } from "../../api/parse";
import type { AgentMessage, AgentViewContext } from "../../api/types";
import type { CitationCandidate } from "./citation";
import {
  type ChatDraft,
  type ChatSubmission,
  EMPTY_DRAFT,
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

// The pane's current chat session, and every chat's unsent draft. Every
// section's pane shows the same conversation, and the session survives a
// reload. Drafts live in this window's memory only.
const SESSION_KEY = "rhizome:chat:session:v1";

// `sending` holds from a submit until its send returns. It lives here, not in
// the pane, because the pane can unmount and mount again in the meantime.
// `submit` is a draft a view asked to send, waiting for the pane to send it,
// and the page it was asked from, whose context it goes with. Any change to
// the draft makes it the person's. `subagentID` is the subagent open in place
// of the conversation (SPEC-0142). `drafts` holds each destination's draft by
// `chatDraftKey`: the pane and the Agent page share them.
type Submit = { draft: ChatDraft; page: string };

type ChatPaneState = {
  sessionID: string;
  sending: boolean;
  submit: Submit | null;
  subagentID: string;
  drafts: ReadonlyMap<string, ChatDraft>;
};

let state: ChatPaneState | null = null;

const listeners = new Set<() => void>();

function current(): ChatPaneState {
  if (state) return state;

  let sessionID = "";

  try {
    sessionID = window.localStorage.getItem(SESSION_KEY) ?? "";
  } catch {
    // Browser storage is optional; a reload starts a new chat.
  }

  state = {
    sessionID,
    sending: false,
    submit: null,
    subagentID: "",
    drafts: new Map(),
  };

  return state;
}

function update(change: Partial<ChatPaneState>) {
  const previous = current();
  state = { ...previous, ...change };

  if (state.sessionID !== previous.sessionID) {
    try {
      if (state.sessionID) window.localStorage.setItem(SESSION_KEY, state.sessionID);
      else window.localStorage.removeItem(SESSION_KEY);
    } catch {
      // Browser storage is optional.
    }
  }

  for (const listener of listeners) listener();
}

function subscribe(listener: () => void) {
  listeners.add(listener);

  return () => listeners.delete(listener);
}

export const useChatPane = () => useSyncExternalStore(subscribe, current, current);

export const setChatSession = (sessionID: string) =>
  update(sessionID === current().sessionID ? { sessionID } : { sessionID, subagentID: "" });

/** Opens a subagent in place of the conversation; "" returns to it. */
export const openChatSubagent = (subagentID: string) => update({ subagentID });

/**
 * A chat's draft by destination: an existing session, a subagent's session,
 * or the first message of a chat not yet created.
 */
export const chatDraftKey = (sessionID: string) => (sessionID ? `session:${sessionID}` : "new");

/** The draft the pane's own conversation writes to. */
export const chatPaneDraftKey = () => chatDraftKey(current().sessionID);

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

export const removeChatCitation = (key: string, id: string) =>
  changeDraft(key, (draft) => withoutCitation(draft, id));

export const setChatCitationNote = (key: string, id: string, note: string) =>
  changeDraft(key, (draft) => withNote(draft, id, note));

/** Links the `[n]` just inserted at `start` to its citation. */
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

  if (moveChatDraft(key, chatDraftKey("")) === key) moveChatDraft(key, `recovered:${mintID()}`);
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

  next.delete(from);
  next.set(to, moving);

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
  update({ subagentID: "" });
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
  cancelChatSend();
  update({ sessionID: "", submit: null, subagentID: "" });
}

/** Forget the cached state; tests call this after changing storage. */
export function resetChatPaneForTests() {
  state = null;
}
