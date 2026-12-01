import { useSyncExternalStore } from "react";

// The pane's current chat session and unsent draft. Every section's pane
// shows the same conversation, and the session survives a reload.
const SESSION_KEY = "rhizome:chat:session:v1";

// `sending` holds from a submit until its send returns. It lives here, not in
// the pane, because the pane can unmount and mount again in the meantime.
// `submit` is text a view asked to send, waiting for the pane to send it, and
// the page it was asked from, whose context it goes with. `subagentID` is the
// subagent open in place of the conversation, and `childDrafts` each
// subagent's unsent reply, by its session (SPEC-0142).
type Submit = { text: string; page: string };

type ChatPaneState = {
  sessionID: string;
  draft: string;
  sending: boolean;
  submit: Submit | null;
  subagentID: string;
  childDrafts: ReadonlyMap<string, string>;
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
    draft: "",
    sending: false,
    submit: null,
    subagentID: "",
    childDrafts: new Map(),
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

export const setChatChildDraft = (sessionID: string, draft: string) =>
  update({ childDrafts: new Map(current().childDrafts).set(sessionID, draft) });

/** Clears a subagent's reply draft if it still holds the text just sent. */
export function clearSentChildDraft(sessionID: string, sent: string) {
  if (current().childDrafts.get(sessionID)?.trim() === sent) setChatChildDraft(sessionID, "");
}

/** The person's typing, which also makes a view's waiting request theirs to send. */
export const setChatDraft = (draft: string) => update({ draft, submit: null });

/**
 * Puts text in the composer for the person to edit and send. An unsent draft
 * stays ahead of it, and text the draft already holds is not added again.
 */
export function offerChatDraft(text: string) {
  const { draft } = current();

  if (draft.includes(text)) return;
  update({ draft: draft.length ? `${draft}\n\n${text}` : text });
}

/**
 * Submits text for a view (`@rhizome/kit`'s `sendToChat`): it fills the empty
 * composer and the pane sends it. An unsent draft is never replaced or sent
 * unseen, so the text goes after it, as `offerChatDraft` does, for the person
 * to send.
 */
export function requestChatSend(text: string) {
  if (current().draft.trim()) offerChatDraft(text);
  else update({ draft: text, submit: { text, page: window.location.href } });
}

/**
 * Takes the text a view asked to send. Null when there is none, or when the
 * person changed the draft or moved to another page meanwhile, which leaves
 * it in the composer for them to send.
 */
export function takeChatSubmit(): string | null {
  const { submit, draft } = current();

  if (submit === null) return null;
  update({ submit: null });

  return submit.text === draft && submit.page === window.location.href ? submit.text : null;
}

let available = false;

/** Whether this page shows chat; the app shell says so, and a view's request needs it. */
export const chatAvailable = () => available;

export function setChatAvailable(value: boolean) {
  available = value;
}

// The send in flight, and whether it has reached the server, after which
// Stop interrupts its turn instead of cancelling it.
let claim = 0;

let posted = false;

/** Claims the one send in flight; 0 while another holds it. */
export function beginChatSend(): number {
  if (current().sending) return 0;
  posted = false;
  update({ sending: true });

  return ++claim;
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
  update({ sending: false });

  return true;
}

export function endChatSend(id: number) {
  if (chatSendLive(id)) update({ sending: false });
}

/** Clears the draft only if it is still the text that was sent. */
export function clearChatDraftIf(sent: string) {
  if (current().draft === sent) update({ draft: "" });
}

/**
 * Starts over: the next message opens a new session, and one still waiting to
 * send is dropped. The old session stays on the Agent page.
 */
export function startNewChat() {
  cancelChatSend();
  update({ sessionID: "", draft: "", submit: null, subagentID: "" });
}

/** Forget the cached state; tests call this after changing storage. */
export function resetChatPaneForTests() {
  state = null;
}
