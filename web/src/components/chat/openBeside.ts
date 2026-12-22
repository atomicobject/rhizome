import type { AgentSession } from "../../api/types";
import { notifyLocationChange } from "../locationStore";
import { NOTES_ROOT_PATH } from "../notesRoute";
import { toggleChat } from "../shellPanes";
import { openSidebarTab, setChatReturnTo } from "./chatSession";

let lastPage = "";

/** Remembers the last page that can show a chat beside it. Agent and Tasks cannot. */
export function rememberPageBesideChat(url: string) {
  lastPage = url;
}

/**
 * Shows a chat in the right pane, beside the page the person came from: the
 * page they opened the chat from, or the last one they had open.
 */
export function openChatBeside(session?: AgentSession | null, returnTo = "") {
  if (session) openSidebarTab({ sessionID: session.id, title: session.title });
  toggleChat(false);

  if (!/^\/(agent|tasks)(\/|$)/.test(window.location.pathname)) return;
  setChatReturnTo("");
  window.history.pushState({}, "", returnTo || lastPage || NOTES_ROOT_PATH);
  notifyLocationChange();
}
