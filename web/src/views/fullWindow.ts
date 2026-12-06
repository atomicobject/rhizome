// Full window (SPEC-0145 US11): a custom view takes the whole browser window,
// without Rhizome's sidebar, top bar, or pane chrome. The state is `full=1` on
// the Notes URL, so a reload or a shared link reopens it. The Notes route keeps
// any key it does not own with the tab's view params, so the view's tab keeps
// it, and opening another tab returns to the normal window until Back.
import { FULL_WINDOW_MESSAGE, type HostMessage } from "../lib/customViewMessages";
import { notifyLocationChange, useLocationSnapshot } from "../components/locationStore";
import { NOTES_ROOT_PATH } from "../components/notesRoute";

/** The Notes URL query key; view params may not use it. */
export const FULL_WINDOW_PARAM = "full";

/** Every frame a custom view runs in: single views, experience frames, and sidebar panels. */
const VIEW_FRAMES = "iframe.custom-view-frame, iframe.experience-frame, iframe.panel-frame";

const isNotesPath = (pathname: string) =>
  pathname === NOTES_ROOT_PATH || pathname.startsWith(`${NOTES_ROOT_PATH}/`);

export function isFullWindow(pathname: string, search: string) {
  return isNotesPath(pathname) && new URLSearchParams(search).get(FULL_WINDOW_PARAM) === "1";
}

/** Whether a custom view has the whole window. */
export function useFullWindow() {
  const { pathname, search } = useLocationSnapshot();

  return isFullWindow(pathname, search);
}

/** Give the view on screen the whole window, or return, as a history entry Back undoes. */
export function setFullWindow(full: boolean) {
  const url = new URL(window.location.href);

  if (!isNotesPath(url.pathname) || isFullWindow(url.pathname, url.search) === full) return;

  if (full) url.searchParams.set(FULL_WINDOW_PARAM, "1");
  else url.searchParams.delete(FULL_WINDOW_PARAM);
  window.history.pushState({}, "", `${url.pathname}${url.search}${url.hash}`);
  notifyLocationChange();
}

/** Tell every view frame the window's state; a frame that has not started reads it from the URL. */
export function postFullWindow(full: boolean) {
  const message: HostMessage = { type: FULL_WINDOW_MESSAGE, full };

  for (const frame of document.querySelectorAll<HTMLIFrameElement>(VIEW_FRAMES))
    frame.contentWindow?.postMessage(message, window.location.origin);
}
