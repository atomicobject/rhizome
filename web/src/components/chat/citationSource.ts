// Open source (docs/design/chat-citations.md): go back to where a citation was
// captured and point at it there. A chat quote opens its stored message; a
// page citation opens its route and marks the passage or item when exactly
// one current match exists. The capture never changes. When the source is
// gone, changed, or shows the text more than once, a status says so and the
// page stays usable.
import type { QueryClient } from "@tanstack/react-query";
import { useSyncExternalStore } from "react";

import { getAgentSession } from "../../api/internalAgentClient";
import { decodeJson, isJsonObject, isString } from "../../api/parse";
import { queryKeys } from "../../api/queryKeys";
import { SELECT_RECORD_FOR_CITATION } from "../recordRail";
import { openRecordPane } from "../shellPanes";
import { notifyLocationChange } from "../locationStore";
import { type ChatCitation, citationRoute } from "./citation";

import { findMessage, findOnPage, readable, type Found } from "./citationMatches";

type SourceStatus = { href: string; text: string };

let status: SourceStatus | null = null;

const listeners = new Set<() => void>();

function setStatus(next: SourceStatus | null) {
  status = next;

  for (const listener of listeners) listener();
}

const subscribe = (listener: () => void) => {
  listeners.add(listener);

  return () => listeners.delete(listener);
};

/** The last Open source outcome that needs saying, and the page it describes. */
export const useCitationSourceStatus = () =>
  useSyncExternalStore(
    subscribe,
    () => status,
    () => null,
  );

export const dismissCitationSourceStatus = () => setStatus(null);

const here = () => `${window.location.pathname}${window.location.search}${window.location.hash}`;

const HIGHLIGHT = "rhizome-cited-source";

let unmark = () => {};

/** Brings the found item into view, marks it until the page changes, and moves focus to it. */
function mark({ element, range }: { element: HTMLElement; range?: Range }) {
  unmark();
  const doc = element.ownerDocument;
  const highlights = doc.defaultView?.CSS?.highlights;
  const frameStyle = doc !== document ? doc.createElement("style") : undefined;

  if (frameStyle) {
    frameStyle.textContent =
      "[data-cited-source]{outline:2px solid Highlight;outline-offset:2px}::highlight(rhizome-cited-source){background:Highlight;color:HighlightText}";
    doc.head.append(frameStyle);
  }

  const ownTabIndex = !element.hasAttribute("tabindex");

  if (range && highlights) highlights.set(HIGHLIGHT, new Highlight(range));

  if (ownTabIndex) element.tabIndex = -1;
  // An attribute, since React rewrites a class it renders.
  element.toggleAttribute("data-cited-source", true);
  element.scrollIntoView?.({ block: "center" });
  element.focus({ preventScroll: true });

  const clear = () => {
    frameStyle?.remove();
    highlights?.delete(HIGHLIGHT);
    element.removeAttribute("data-cited-source");

    if (ownTabIndex) element.removeAttribute("tabindex");
    window.removeEventListener("popstate", clear);
    unmark = () => {};
  };

  window.addEventListener("popstate", clear);
  unmark = clear;
}

// A page is ready to search once nothing has changed on it for `quietMs` and
// nothing is loading, or after `limitMs`. Tests shorten the waits.
export const settleTiming = { quietMs: 250, pollMs: 100, limitMs: 6000 };

/** An undefined match waits for its requested reading surface to mount. */
function whenSettled(find: () => Found | undefined, queryClient: QueryClient, live: () => boolean) {
  return new Promise<Found | null>((resolve) => {
    const started = performance.now();
    let changed = started;
    const observer = new MutationObserver(() => (changed = performance.now()));

    observer.observe(document.body, { childList: true, subtree: true, characterData: true });

    const check = () => {
      const now = performance.now();

      if (!live()) {
        observer.disconnect();
        resolve(null);

        return;
      }

      const expired = now - started >= settleTiming.limitMs;

      if (expired || (now - changed >= settleTiming.quietMs && !queryClient.isFetching())) {
        const found = find();

        if (found || expired) {
          observer.disconnect();
          resolve(found ?? { kind: "gone" });

          return;
        }
      }

      window.setTimeout(check, settleTiming.pollMs);
    };

    window.setTimeout(check, settleTiming.quietMs);
  });
}

/** Where a citation opens, and how to find it there; `failure` when it can't open. */
type Target = { href?: string; find: () => Found; failure?: string };

const KEEPS = "The citation keeps what you captured.";

async function chatTarget(citation: ChatCitation, queryClient: QueryClient): Promise<Target> {
  const sessionID = citation.source.sessionId ?? "";
  const find = () => findMessage(citation);

  // A message already on screen opens in place.
  if (find().kind === "here") return { find };

  const response = await queryClient
    .fetchQuery({
      queryKey: queryKeys.agent.session(sessionID),
      queryFn: ({ signal }) => getAgentSession(sessionID, { signal }),
    })
    .catch(() => undefined);

  if (!response || response.session.archived)
    return { find, failure: `The chat this came from is no longer available. ${KEEPS}` };

  // A subagent's message opens under its root, where its breadcrumb leads back.
  const root = response.session.rootSessionId || sessionID;
  const params = new URLSearchParams({ session: root });

  if (root !== sessionID) params.set("subagent", sessionID);
  const href = `/agent?${params}`;

  return response.messages?.some((message) => String(message.id) === citation.source.messageId)
    ? { href, find }
    : { href, find, failure: `That message is no longer in its chat. ${KEEPS}` };
}

function pageTarget(citation: ChatCitation): Target {
  const href = citationRoute(citation);
  const find = () => findOnPage(citation);

  return href
    ? { href, find }
    : {
        find,
        failure: `No address was captured with this item, so it can't be reopened. ${KEEPS}`,
      };
}

function describe(citation: ChatCitation, found: Found): string {
  const { source } = citation;
  const where = source.sessionId ? "This chat" : source.title || "This page";
  const what = citation.kind === "quote" ? "the quoted text" : `“${citation.label}”`;

  switch (found.kind) {
    case "many":
      return `${where} shows ${what} ${found.count} times, so none is marked. ${KEEPS}`;
    case "gone":
      return found.framed
        ? `${where} is open, but what you cited is inside an embedded page, so it can't be marked from here.`
        : `${where} no longer shows ${what}. ${KEEPS}`;
    default:
      return found.changed ? `“${citation.label}” has changed since you cited it. ${KEEPS}` : "";
  }
}

let opening = 0;

/**
 * Opens a citation's source: navigates there unless it is already on screen,
 * waits for the page to settle, then marks and focuses what was cited. A
 * missing, changed, or repeated source leaves a status instead.
 */
export async function openCitationSource(citation: ChatCitation, queryClient: QueryClient) {
  let navigation = 0;
  const onNavigate = () => navigation++;
  window.addEventListener("popstate", onNavigate);

  try {
    await revealSource(citation, queryClient, () => navigation);
  } finally {
    window.removeEventListener("popstate", onNavigate);
  }
}

async function revealSource(
  citation: ChatCitation,
  queryClient: QueryClient,
  navigation: () => number,
) {
  const run = ++opening;
  const startingRoute = here();

  unmark();
  setStatus(null);
  const chat = Boolean(citation.source.sessionId && citation.source.messageId);
  const target = chat ? await chatTarget(citation, queryClient) : pageTarget(citation);

  if (run !== opening || navigation() !== 0 || here() !== startingRoute) return;

  if (target.href && target.href !== here()) {
    window.history.pushState({}, "", target.href);
    notifyLocationChange();
  }

  if (target.failure) {
    setStatus({ href: here(), text: target.failure });

    return;
  }

  const openedRoute = here();
  const openedNavigation = navigation();
  const live = () => run === opening && here() === openedRoute && navigation() === openedNavigation;
  let find: () => Found | undefined = target.find;
  const { state, viewId } = citation.source;
  const panelRow = state?.startsWith("{") && decodeJson(state, isJsonObject)?.recordPanelRow;

  if (viewId && isString(panelRow) && panelRow) {
    const view = `[data-cite-view-id="${CSS.escape(viewId)}"]`;
    const row = `tr[data-row-key="${CSS.escape(panelRow)}"]`;
    const panel = `[data-cite-reading-panel="${CSS.escape(panelRow)}"]`;

    const selected = await whenSettled(
      () => {
        const match = [...document.querySelectorAll<HTMLElement>(`${view} ${row}`)].find((el) =>
          readable(el),
        );

        if (match) return { kind: "here", element: match };

        const table = [
          ...document.querySelectorAll<HTMLTableElement>(`${view} table.configured-view__table`),
        ].find((el) => readable(el));

        const select = new CustomEvent(SELECT_RECORD_FOR_CITATION, {
          detail: panelRow,
          cancelable: true,
        });

        return table && !table.dispatchEvent(select)
          ? { kind: "here", element: table }
          : { kind: "gone" };
      },
      queryClient,
      live,
    );

    if (!selected) return;

    if (selected.kind === "here") {
      selected.element.focus({ preventScroll: true });
      openRecordPane();
      find = () => {
        const record = [...document.querySelectorAll(`${view}${panel}`)].find((el) => readable(el));

        return record ? findOnPage(citation, record) : undefined;
      };
    } else {
      find = () => selected;
    }
  }

  const found = await whenSettled(find, queryClient, live);

  if (!found) return;

  if (found.kind === "here") mark(found);
  const text = describe(citation, found);

  if (text) setStatus({ href: here(), text });
}
