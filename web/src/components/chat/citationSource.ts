// Open source (docs/design/chat-citations.md): go back to where a citation was
// captured and point at it there. A chat quote opens its stored message; a
// page citation opens its route and marks the passage or item when exactly
// one current match exists. The capture never changes. When the source is
// gone, changed, or shows the text more than once, a status says so and the
// page stays usable.
import type { QueryClient } from "@tanstack/react-query";
import { useSyncExternalStore } from "react";

import { publicWorkspaceRef } from "../../api/client";
import { getAgentSession } from "../../api/internalAgentClient";
import { decodeJson, isJsonObject, isString, type JsonValue } from "../../api/parse";
import { queryKeys } from "../../api/queryKeys";
import type { NodeRef } from "../../api/types";
import { elementContent, elementLabel, parseNodeRef } from "../citations/citeTargets";
import type { FrameCitation } from "../citations/frameCitation";
import { SELECT_RECORD_FOR_CITATION } from "../recordRail";
import { openRecordPane } from "../shellPanes";
import { notifyLocationChange } from "../locationStore";
import { type ChatCitation, citationRoute } from "./citation";

type QuoteMatch =
  | { found: "one"; start: number; end: number }
  | { found: "none" }
  | { found: "many"; count: number };

// How much captured surrounding text tells repeats apart.
const CONTEXT = 32;

const bare = (text: string) => text.replace(/\s+/g, "");

/**
 * Where `quote` is in `text`. Whitespace is ignored, since a selection and
 * the text it came from break lines differently. The surrounding text
 * captured with a quote tells repeats apart. Offsets are into `text`.
 */
export function matchQuote(text: string, quote: string, prefix = "", suffix = ""): QuoteMatch {
  const needle = bare(quote);

  if (!needle) return { found: "none" };
  // Each character of `hay` and where it sits in `text`.
  const at: number[] = [];
  let hay = "";

  for (let index = 0; index < text.length; index++) {
    const char = text[index] ?? "";

    if (/\s/.test(char)) continue;
    at.push(index);
    hay += char;
  }

  const hits: number[] = [];

  for (let start = hay.indexOf(needle); start >= 0; start = hay.indexOf(needle, start + 1))
    hits.push(start);

  const before = bare(prefix).slice(-CONTEXT);
  const after = bare(suffix).slice(0, CONTEXT);

  const fitting =
    hits.length > 1
      ? hits.filter(
          (start) =>
            hay.slice(Math.max(0, start - before.length), start) === before &&
            hay.startsWith(after, start + needle.length),
        )
      : hits;

  const [only] = fitting;

  if (fitting.length === 1 && only !== undefined)
    return { found: "one", start: at[only] ?? 0, end: (at[only + needle.length - 1] ?? 0) + 1 };

  return hits.length ? { found: "many", count: hits.length } : { found: "none" };
}

/** What Open source found on the page it opened. */
type Found =
  | { kind: "here"; element: HTMLElement; range?: Range; changed?: boolean }
  | { kind: "many"; count: number }
  | { kind: "gone"; framed?: boolean };

// Never a match: what is hidden, edit screens, composers, and citations
// themselves. A page search also leaves out the chat beside it.
const UNREADABLE = [
  "[hidden]",
  "[inert]",
  "[aria-hidden='true']",
  "[data-cite-editor]",
  "textarea",
  "input",
  "[contenteditable='true']",
  "script",
  "style",
  ".draft-field",
  ".citation-tray",
  ".citation-list",
  ".citation-source-status",
].join(",");

const NOT_PAGE = `${UNREADABLE},[data-right-pane]:not(:has([data-cite-reading-panel])),[data-cite-message-id],[data-cite-record-path]`;

function readable(element: Element, skip = UNREADABLE) {
  if (element.closest(skip)) return false;

  // jsdom has no layout, and so no checkVisibility.
  return !("checkVisibility" in element) || element.checkVisibility({ visibilityProperty: true });
}

/** The readable text under `root`, and the text nodes it came from. */
function readableText(root: Element, skip: string) {
  const nodes: Text[] = [];
  const starts: number[] = [];
  let text = "";

  const walker = root.ownerDocument.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode: (node) =>
      node.parentElement && readable(node.parentElement, skip)
        ? NodeFilter.FILTER_ACCEPT
        : NodeFilter.FILTER_REJECT,
  });

  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    if (!root.ownerDocument.defaultView || !(node instanceof root.ownerDocument.defaultView.Text))
      continue;
    nodes.push(node);
    starts.push(text.length);
    text += node.data;
  }

  /** A text offset as a point in its node. */
  const point = (offset: number, end: boolean): [Node, number] => {
    let index = nodes.length - 1;

    // An end offset belongs to the node it closes, not the next one.
    while (index > 0 && (starts[index] ?? 0) > offset - (end ? 1 : 0)) index--;

    return [nodes[index] ?? root, offset - (starts[index] ?? 0)];
  };

  return { text, point };
}

const BLOCK = "[data-rhizome-cite], p, li, tr, dd, dt, h1, h2, h3, h4, h5, h6, blockquote, pre";

/** `quote` in `root`, marked by its range and the block around it. */
function findText(root: Element, citation: ChatCitation, skip = UNREADABLE): Found {
  const { text, point } = readableText(root, skip);
  const match = matchQuote(text, citation.text, citation.prefix, citation.suffix);

  if (match.found === "many") return { kind: "many", count: match.count };

  if (match.found === "none") return { kind: "gone" };
  const range = root.ownerDocument.createRange();

  range.setStart(...point(match.start, false));
  range.setEnd(...point(match.end, true));
  const parent = range.startContainer.parentElement ?? root;
  const block = parent.closest(BLOCK);
  const element = block && root.contains(block) ? block : parent;

  const view = element.ownerDocument.defaultView;

  return view && element instanceof view.HTMLElement
    ? { kind: "here", element, range }
    : { kind: "gone" };
}

/** JSON with sorted keys, so values stored and read back compare equal. */
function canonical(value: JsonValue | undefined): string {
  if (Array.isArray(value)) return `[${value.map(canonical).join(",")}]`;

  if (isJsonObject(value))
    return `{${Object.keys(value)
      .sort()
      .map((key) => `${JSON.stringify(key)}:${canonical(value[key])}`)
      .join(",")}}`;

  return JSON.stringify(value ?? null);
}

const sameRef = (left: NodeRef, right: NodeRef) =>
  left.kind === right.kind &&
  left.notePath === right.notePath &&
  (left.fragment ?? "") === (right.fragment ?? "") &&
  (left.nodeId ?? "") === (right.nodeId ?? "") &&
  publicWorkspaceRef(left) === publicWorkspaceRef(right);

/** The items on the page that declare the same record and field as `citation`. */
function declaredItems(root: Element, citation: ChatCitation, skip: string) {
  const primary = citation.inspection?.primary;
  const issueKey = citation.inspection?.values?.issueKey;
  const values = citation.inspection?.values;

  // Older native property captures stored the JSON pointer only with the value.
  const propertyAddress =
    citation.inspection?.provenance === "native" &&
    isString(values?.address) &&
    values.address.startsWith("/") &&
    (!citation.inspection.field || citation.inspection.field === values.address) &&
    (isJsonObject(values.value) || citation.inspection.omitted?.includes("value"))
      ? values.address
      : undefined;

  if (!primary && !isString(issueKey)) return [];

  const items = [...root.querySelectorAll<HTMLElement>("[data-rhizome-cite]")];

  if (root instanceof HTMLElement && root.hasAttribute("data-rhizome-cite")) items.unshift(root);

  return items.flatMap((element) => {
    let descriptor: unknown;

    try {
      descriptor = JSON.parse(element.dataset.rhizomeCite ?? "");
    } catch {
      return [];
    }

    if (!isJsonObject(descriptor) || !isJsonObject(descriptor.inspection)) return [];
    const { inspection, label } = descriptor;
    const pageRef = parseNodeRef(inspection.primary);

    const labelMatches =
      label === citation.label || (isString(label) && elementLabel(label) === citation.label);

    const matches = isString(issueKey)
      ? isJsonObject(inspection.values) && inspection.values.issueKey === issueKey
      : primary && pageRef && sameRef(pageRef, primary);

    return matches &&
      (inspection.field ?? undefined) === (propertyAddress ?? citation.inspection?.field) &&
      (!propertyAddress || labelMatches) &&
      readable(element, skip)
      ? [{ element, labelMatches, values: inspection.values }]
      : [];
  });
}

function findOnPage(citation: ChatCitation, panel?: Element): Found {
  let root = panel ?? document.querySelector(".app-shell__main") ?? document.body;

  if (citation.source.state?.startsWith("/views/")) {
    const frames = [
      ...document.querySelectorAll<HTMLIFrameElement>("iframe[data-cite-frame]"),
    ].filter((frame) => {
      if (!readable(frame) || !frame.dataset.citeFrame) return false;
      const { source }: FrameCitation = JSON.parse(frame.dataset.citeFrame);

      return source.viewId === citation.source.viewId && source.state === citation.source.state;
    });

    if (frames.length > 1) return { kind: "many", count: frames.length };
    const body = frames[0]?.contentDocument?.body;

    if (!body) return { kind: "gone", framed: true };
    root = body;
  }

  const skip = panel ? UNREADABLE : NOT_PAGE;
  const declared = declaredItems(root, citation, skip);
  const labeled = declared.filter((item) => item.labelMatches);
  const items = labeled.length ? labeled : declared;
  const [item] = items;

  if (items.length > 1) return { kind: "many", count: items.length };

  if (item) {
    const captured = citation.inspection?.values;

    return {
      kind: "here",
      element: item.element,
      changed: captured !== undefined && canonical(captured) !== canonical(item.values),
    };
  }

  // A row can disappear while a different one with the same visible title remains.
  const identified =
    citation.inspection?.primary || isString(citation.inspection?.values?.issueKey);

  if (citation.kind === "element" && !identified) {
    const rows = [...root.querySelectorAll<HTMLElement>("tr, [role=row]")].filter(
      (row) =>
        readable(row, skip) &&
        elementContent({ element: row, descriptor: null }, root, "native").text === citation.text,
    );

    if (rows.length > 1) return { kind: "many", count: rows.length };

    if (rows[0]) return { kind: "here", element: rows[0] };
  }

  const found: Found = identified ? { kind: "gone" } : findText(root, citation, skip);

  // Text inside an embedded page is out of reach from here.
  return found.kind === "gone" &&
    [...root.querySelectorAll("iframe")].some((frame) => readable(frame, skip))
    ? { kind: "gone", framed: true }
    : found;
}

/** A chat message on screen, by its session and stored id, with the quote marked in it. */
function findMessage(citation: ChatCitation): Found {
  const { sessionId = "", messageId = "" } = citation.source;

  const message = [...document.querySelectorAll<HTMLElement>("[data-cite-message-id]")].find(
    (element) =>
      element.dataset.citeSessionId === sessionId &&
      element.dataset.citeMessageId === messageId &&
      readable(element),
  );

  if (!message) return { kind: "gone" };
  const quote = findText(message, citation);

  // The message is the source; the quote in it is a best effort.
  return quote.kind === "here" ? quote : { kind: "here", element: message };
}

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

// A page is ready to search once nothing has changed on it for this long and
// nothing is loading, or after the limit.
const QUIET_MS = 250;

const LIMIT_MS = 6000;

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

      const expired = now - started >= LIMIT_MS;

      if (expired || (now - changed >= QUIET_MS && !queryClient.isFetching())) {
        const found = find();

        if (found || expired) {
          observer.disconnect();
          resolve(found ?? { kind: "gone" });

          return;
        }
      }

      window.setTimeout(check, 100);
    };

    window.setTimeout(check, QUIET_MS);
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
