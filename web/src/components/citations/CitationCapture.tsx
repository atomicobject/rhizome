// The workbench's capture layer (docs/design/chat-citations.md): it watches
// the window's document and its same-origin view frames, and draws the
// Cite action, pick outlines, and the pick tray. A
// sandboxed HTML note proposes through its viewer instead (HTMLNoteViewer).
import "../../citations.css";

import { type CSSProperties, useEffect, useRef } from "react";
import { createPortal } from "react-dom";

import type { AgentViewContext } from "../../api/types";
import { useViewContext } from "../chat/viewContext";
import { typingIn } from "../KeyboardShortcuts";
import {
  attachPicks,
  type CaptureOwner,
  citeProposal,
  clearProposal,
  getCaptureState,
  hoverTarget,
  type Hover,
  type CaptureState,
  pickFocusedAndAttach,
  propose,
  relayout,
  removePick,
  setPicking,
  setPickNote,
  togglePick,
  togglePicking,
  useCaptureState,
  type ViewportRect,
  withdraw,
} from "./citeCapture";
import {
  type CiteSource,
  elementContent,
  excludedWithin,
  MESSAGE_ROOT,
  quoteContent,
  exceedsQuoteLimit,
  selectionRect,
  shown,
  targetFor,
} from "./citeTargets";
import type { FrameCitation } from "./frameCitation";

/** How long a selection rests before it is offered: dragging fires many changes. */
const SELECTION_DELAY_MS = 80;

/** Where capture reads from, and whose page it is. */
type Root = {
  element: Element;
  source: () => CiteSource;
  /** How the host obtained a declared target's references. */
  provenance: string;
  /** Chat messages are quoted, never picked. */
  quoteOnly: boolean;
  /** False once the page that offered a capture left the screen. */
  valid: () => boolean;
  stamp?: string;
};

/** The source without its empty optional fields. */
function compact(source: CiteSource): CiteSource {
  const entries = Object.entries(source).filter(([, value]) => value);

  // SAFETY: dropping empty optional fields keeps every required one of the same type.
  return Object.fromEntries(entries) as CiteSource;
}

export function pageSource(context: AgentViewContext): CiteSource {
  return compact({
    kind: context.kind,
    title: context.title,
    route: context.route,
    path: context.path,
    viewId: context.viewId,
  });
}

const isElement = (target: EventTarget | null): target is Element =>
  target !== null && "nodeType" in target && target.nodeType === 1;

const isCiteUi = (target: EventTarget | null) =>
  isElement(target) && target.closest("[data-cite-ui]") !== null;

const citeActionFocused = () =>
  isCiteUi(document.activeElement) && document.activeElement?.matches("[data-cite-action]");

function messageRoot(message: HTMLElement): Root {
  const data = message.dataset;

  return {
    element: message,
    quoteOnly: true,
    provenance: "chat",
    source: () =>
      compact({
        kind: "chat",
        title: data.citeTitle || "Chat message",
        sessionId: data.citeSessionId,
        messageId: data.citeMessageId,
        role: data.citeRole,
      }),
    valid: () => message.isConnected && shown(message),
  };
}

/** The workbench's own document: a chat message, or the main reading area. */
function hostRoot(node: Node, page: () => CiteSource): Root | null {
  const element = isElement(node) ? node : node.parentElement;

  if (!element) return null;
  const message = element.closest<HTMLElement>(MESSAGE_ROOT);

  if (message) return messageRoot(message);
  const shell = element.ownerDocument.querySelector(".app-shell");

  const main = shell
    ? element.closest("[data-cite-reading-panel], .app-shell__main")
    : element.ownerDocument.body;

  if (!main) return null;

  const pane = element.closest<HTMLElement>("[data-cite-note-path]");
  const view = element.closest<HTMLElement>("[data-cite-view-id]");

  return {
    element: view ?? pane ?? main,
    quoteOnly: false,
    provenance: "native",
    source: () => {
      const ambient = page();
      const path = pane?.dataset.citeNotePath;

      const issue = element.closest<HTMLElement>(
        "[data-issue-key], [data-cite-issue-key]",
      )?.dataset;

      const issueKey = issue?.issueKey ?? issue?.citeIssueKey;

      if (issueKey) {
        const url = new URL(ambient.route ?? "/notes/issues", window.location.origin);
        url.searchParams.set("issue", issueKey);
        url.searchParams.delete("note");

        return {
          ...ambient,
          kind: "problems",
          title: "Problems",
          path: undefined,
          route: url.pathname + url.search,
        };
      }

      const base = path
        ? {
            kind: "note",
            title: ambient.path === path ? ambient.title : (path.split("/").pop() ?? path),
            path,
            route:
              pane?.closest<HTMLElement>("[data-cite-note-route]")?.dataset.citeNoteRoute ??
              `/notes?${new URLSearchParams({ note: path })}`,
          }
        : ambient;

      return view
        ? compact({
            ...base,
            kind: "view",
            title: view.dataset.citeViewTitle || base.title,
            path: view.dataset.citeRecordPath || base.path,
            viewId: view.dataset.citeViewId,
            state: view.dataset.citeViewState,
          })
        : base;
    },
    valid: () => element.isConnected && shown(element),
  };
}

function frameRoot(frame: HTMLIFrameElement, doc: Document): Root | null {
  const body = doc.body;
  const binding = frame.dataset.citeFrame;

  if (!body || !binding || !frame.isConnected || !shown(frame)) return null;
  // The host writes this attribute from the invocation it is showing.
  const { source }: FrameCitation = JSON.parse(binding);

  return {
    element: body,
    quoteOnly: false,
    provenance: "view-declared",
    source: () => source,
    stamp: binding,
    valid: () =>
      frame.isConnected &&
      frame.contentDocument === doc &&
      frame.dataset.citeFrame === binding &&
      shown(frame),
  };
}

function watchCaptureVisibility(doc: Document, invalidateSelections: () => void) {
  const observer = new MutationObserver((records) => {
    if (records.every((record) => isCiteUi(record.target))) return;

    invalidateSelections();
    const { proposal, hover, picks } = getCaptureState();

    if (proposal && !proposal.valid()) clearProposal(proposal.owner);

    if (hover && !hover.valid()) hoverTarget(null, hover.owner);

    if (picks.length > 0) relayout();
  });

  observer.observe(doc, {
    subtree: true,
    childList: true,
    attributes: true,
    attributeFilter: ["data-cite-frame", "aria-hidden", "hidden", "inert", "style", "class"],
  });

  return () => observer.disconnect();
}

type DocumentWatch = { stop: () => void; invalidateSelection: () => void };

function toViewport(rect: DOMRect | ViewportRect, frame: HTMLIFrameElement | null): ViewportRect {
  const { left, top, width, height } = rect;

  if (!frame) return { left, top, width, height };
  const box = frame.getBoundingClientRect();

  return {
    left: left + box.left + frame.clientLeft,
    top: top + box.top + frame.clientTop,
    width,
    height,
  };
}

function watchDocument(
  doc: Document,
  frame: HTMLIFrameElement | null,
  rootFor: (node: Node) => Root | null,
): DocumentWatch | null {
  const view = doc.defaultView;

  if (!view) return null;

  const owner: CaptureOwner = { name: frame ? `frame ${frame.title}` : "document" };
  const identities = new WeakMap<Element, { stamp: string; identity: object }>();
  let timer: number | undefined;
  let selectionRoot: Root | null = null;

  const readSelection = (root: Root | null) => {
    timer = undefined;
    const selection = doc.getSelection();
    const content = root?.valid() && selection ? quoteContent(selection, root.element) : null;
    const rect = content && selection ? selectionRect(selection) : null;
    const start = selection?.anchorNode;
    const end = selection?.focusNode;

    if (!root || !content || !rect || !start || !end) {
      if (!citeActionFocused()) clearProposal(owner);

      return;
    }

    propose({
      owner,
      rect: toViewport(rect, frame),
      valid: () =>
        root.valid() &&
        start.isConnected &&
        end.isConnected &&
        !excludedWithin(start, root.element) &&
        !excludedWithin(end, root.element),
      tooLong: selection ? exceedsQuoteLimit(selection.toString()) : false,
      candidate: { ...content, source: root.source() },
      done: () => doc.getSelection()?.collapseToEnd(),
    });
  };

  const schedule = () => {
    view.clearTimeout(timer);
    const anchor = doc.getSelection()?.anchorNode;
    const root = anchor ? rootFor(anchor) : null;
    selectionRoot = root;
    timer = view.setTimeout(() => readSelection(root), SELECTION_DELAY_MS);
  };

  const invalidateSelection = () => {
    if (!frame || !selectionRoot || selectionRoot.valid()) return;
    selectionRoot = null;
    view.clearTimeout(timer);
    doc.getSelection()?.removeAllRanges();
  };

  const targetAt = (target: EventTarget | null): Hover | null => {
    if (!target || !("nodeType" in target)) return null;
    // SAFETY: an event target with a nodeType is a DOM node.
    const node = target as Node;
    const root = rootFor(node);
    const found = root && !root.quoteOnly ? targetFor(node, root.element) : null;

    if (!root?.valid() || !found) return null;
    const { element } = found;

    const measure = () => {
      const rect = element.getBoundingClientRect();
      const clip = element.closest(".configured-view__table-wrap")?.getBoundingClientRect();

      if (!clip) return toViewport(rect, frame);
      const left = Math.max(clip.left, rect.left);
      const top = Math.max(clip.top, rect.top);

      return toViewport(
        {
          left,
          top,
          width: Math.max(0, Math.min(clip.right, rect.right) - left),
          height: Math.max(0, Math.min(clip.bottom, rect.bottom) - top),
        },
        frame,
      );
    };

    let identity: object = element;

    if (root.stamp !== undefined) {
      const previous = identities.get(element);

      const current =
        previous?.stamp === root.stamp ? previous : { stamp: root.stamp, identity: {} };

      identities.set(element, current);
      identity = current.identity;
    }

    return {
      owner,
      identity,
      rect: measure(),
      measure,
      valid: () => root.valid() && element.isConnected && shown(element),
      candidate: {
        ...elementContent(found, root.element, root.provenance),
        source: root.source(),
      },
    };
  };

  const hoverAt = (event: Event) => {
    const { picking } = getCaptureState();

    if (!picking || isCiteUi(event.target)) return;
    hoverTarget(targetAt(event.target), owner);
  };

  // A click moves focus to the nearest focusable container, such as the
  // workspace itself; only keyboard focus points at an item.
  const focusAt = (event: FocusEvent) => {
    if (isElement(event.target) && event.target.matches(":focus-visible")) hoverAt(event);
  };

  const onClick = (event: MouseEvent) => {
    if (!getCaptureState().picking || event.button !== 0 || isCiteUi(event.target)) return;
    const selection = doc.getSelection();

    // A text selection inside a row quotes just that text.
    if (selection && !selection.isCollapsed && selection.toString().trim()) return;
    const target = targetAt(event.target);

    if (!target) return;
    event.preventDefault();
    event.stopImmediatePropagation();
    togglePick(target);
  };

  const onKeyDown = (event: KeyboardEvent) => {
    const capture = getCaptureState();

    if (capture.picking) {
      if (event.key === "Escape") {
        event.preventDefault();
        event.stopImmediatePropagation();
        setPicking(false);
      } else if (
        event.key === "Enter" &&
        !event.isComposing &&
        !typingIn(event.target, view) &&
        !isCiteUi(event.target) &&
        (capture.hover || capture.picks.length > 0)
      ) {
        event.preventDefault();
        event.stopImmediatePropagation();
        pickFocusedAndAttach();
      }

      return;
    }

    // Tab from a selection reaches Cite, which the host draws outside the page.
    if (
      event.key === "Tab" &&
      !event.shiftKey &&
      !event.altKey &&
      !event.metaKey &&
      !event.ctrlKey &&
      capture.proposal?.owner === owner &&
      !typingIn(event.target, view)
    ) {
      event.preventDefault();
      document.querySelector<HTMLElement>("[data-cite-action]")?.focus();
    }
  };

  const onScroll = () => {
    const { proposal } = getCaptureState();

    if (proposal?.owner === owner && proposal.valid()) schedule();
    relayout();
  };

  doc.addEventListener("selectionchange", schedule);
  doc.addEventListener("mouseover", hoverAt);
  doc.addEventListener("focusin", focusAt);
  doc.addEventListener("scroll", onScroll, true);
  view.addEventListener("click", onClick, true);
  view.addEventListener("keydown", onKeyDown, true);
  view.addEventListener("resize", relayout);

  const stop = () => {
    view.clearTimeout(timer);
    doc.removeEventListener("selectionchange", schedule);
    doc.removeEventListener("mouseover", hoverAt);
    doc.removeEventListener("focusin", focusAt);
    doc.removeEventListener("scroll", onScroll, true);
    view.removeEventListener("click", onClick, true);
    view.removeEventListener("keydown", onKeyDown, true);
    view.removeEventListener("resize", relayout);
    withdraw(owner);
  };

  return { stop, invalidateSelection };
}

/**
 * Watches this window's document and each same-origin frame document as it
 * loads. A sandboxed frame has no readable document and is skipped.
 */
export function watchWindow(page: () => CiteSource): () => void {
  const watched = new Map<Document, DocumentWatch>();

  const watch = (
    doc: Document,
    frame: HTMLIFrameElement | null,
    rootFor: (node: Node) => Root | null,
  ) => {
    const entry = watchDocument(doc, frame, rootFor);

    if (!entry) return;

    const stopWatchingVisibility = watchCaptureVisibility(
      doc,
      frame
        ? entry.invalidateSelection
        : () => {
            for (const each of watched.values()) each.invalidateSelection();
          },
    );

    watched.set(doc, {
      invalidateSelection: entry.invalidateSelection,
      stop: () => {
        stopWatchingVisibility();
        entry.stop();
      },
    });
  };

  const unwatch = (doc: Document) => {
    watched.get(doc)?.stop();
    watched.delete(doc);
  };

  watch(document, null, (node) => hostRoot(node, page));

  const watchFrame = (frame: HTMLIFrameElement) => {
    let doc: Document | null = null;

    try {
      doc = frame.contentDocument;
    } catch {
      return;
    }

    if (!doc || watched.has(doc)) return;
    const frameDoc = doc;
    watch(frameDoc, frame, () => frameRoot(frame, frameDoc));
    frameDoc.defaultView?.addEventListener("pagehide", () => unwatch(frameDoc), { once: true });
  };

  const onLoad = (event: Event) => {
    if (event.target instanceof HTMLIFrameElement) watchFrame(event.target);
  };

  document.addEventListener("load", onLoad, true);

  for (const frame of document.querySelectorAll("iframe")) watchFrame(frame);

  return () => {
    document.removeEventListener("load", onLoad, true);

    for (const doc of watched.keys()) unwatch(doc);
  };
}

const VIEWPORT_GAP = 8;

function actionStyle(rect: ViewportRect): CSSProperties {
  const below = rect.top + rect.height + 6;
  const top = below + 32 > window.innerHeight ? Math.max(VIEWPORT_GAP, rect.top - 34) : below;

  const left = Math.min(
    Math.max(VIEWPORT_GAP, rect.left + rect.width - 32),
    window.innerWidth - 80,
  );

  return { top, left };
}

const boxStyle = ({ left, top, width, height }: ViewportRect): CSSProperties => ({
  left,
  top,
  width,
  height,
});

const named = (hover: Hover) =>
  hover.candidate.heading
    ? `${hover.candidate.heading} · ${hover.candidate.label}`
    : hover.candidate.label;

function QuoteIcon() {
  return (
    <svg viewBox="0 0 16 16" aria-hidden="true" fill="currentColor">
      <path d="M3 9.5C3 7 4.3 5 6.5 4l.5 1c-1.2.7-1.8 1.6-1.9 2.6H7v3.9H3zm6 0C9 7 10.3 5 12.5 4l.5 1c-1.2.7-1.8 1.6-1.9 2.6H13v3.9H9z" />
    </svg>
  );
}

function PointerIcon() {
  return (
    <svg
      viewBox="0 0 16 16"
      aria-hidden="true"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinejoin="round"
    >
      <path d="M4 2.5 12.5 9l-3.8.6 2.1 3.9-1.6.8-2.1-3.9L4 12.8z" />
    </svg>
  );
}

function Outline({ hover, picked }: { hover: Hover; picked?: number }) {
  const rect = hover.measure?.() ?? hover.rect;

  return (
    <div
      data-cite-ui
      className={`cite-outline${picked ? " is-picked" : ""}`}
      style={{ ...boxStyle(rect), visibility: rect.width && rect.height ? undefined : "hidden" }}
      aria-hidden="true"
    >
      <span className="cite-outline__label">
        {picked ? `${picked} · ` : ""}
        {named(hover)}
      </span>
    </div>
  );
}

function PickTray({ capture }: { capture: CaptureState }) {
  const { picks, hover } = capture;

  return (
    <section data-cite-ui className="cite-tray" aria-label="Select for chat">
      <div className="cite-tray__head">
        <strong>Select for chat</strong>
        <span>
          {picks.length
            ? `${picks.length} selected`
            : "Click an item to select it, or select text to quote part of it."}
        </span>
      </div>
      {picks.length ? (
        <ol className="cite-tray__picks">
          {picks.map((pick, index) => (
            <li key={pick.key} className="cite-tray__pick">
              <div className="cite-tray__title">
                <span className="cite-tray__number">{index + 1}</span>
                <span className="cite-tray__label">{pick.candidate.label}</span>
                {pick.candidate.heading ? (
                  <span className="cite-tray__heading">{pick.candidate.heading}</span>
                ) : null}
                <button
                  type="button"
                  className="cite-tray__remove"
                  aria-label={`Remove ${pick.candidate.label}`}
                  onClick={() => removePick(pick.key)}
                >
                  ×
                </button>
              </div>
              <p className="cite-tray__preview">{pick.candidate.text}</p>
              <input
                className="cite-tray__note"
                aria-label={`Note for ${pick.candidate.label}`}
                placeholder="Add a note (optional)"
                value={pick.note}
                onChange={(event) => setPickNote(pick.key, event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === "Enter" && !event.nativeEvent.isComposing) {
                    event.preventDefault();
                    attachPicks();
                  }
                }}
              />
            </li>
          ))}
        </ol>
      ) : null}
      <div className="cite-tray__actions">
        <button type="button" onClick={() => setPicking(false)}>
          Cancel
        </button>
        <button
          type="button"
          className="is-primary"
          data-cite-attach
          disabled={picks.length === 0}
          onClick={attachPicks}
        >
          {picks.length > 1 ? `Attach ${picks.length}` : "Attach"}
        </button>
      </div>
      <p className="sr-only" aria-live="polite">
        {hover ? named(hover) : ""}
      </p>
    </section>
  );
}

/** Draws the host's capture controls over the page, from the capture state. */
export function CaptureOverlay() {
  const capture = useCaptureState();
  const { proposal, picking, hover, picks } = capture;

  return createPortal(
    <>
      {proposal?.valid() ? (
        <button
          type="button"
          data-cite-ui
          data-cite-action
          className="cite-action"
          style={actionStyle(proposal.rect)}
          disabled={proposal.tooLong}
          aria-label={proposal.tooLong ? "Shorten selection" : "Cite selection in chat"}
          title={
            proposal.tooLong
              ? "Select a shorter passage to quote"
              : "Add this quote to the chat draft"
          }
          // Keeps the page's selection while the pointer presses Cite.
          onMouseDown={(event) => event.preventDefault()}
          onClick={() => citeProposal()}
          onKeyDown={(event) => {
            if (event.key === "Escape") clearProposal(proposal.owner);
          }}
        >
          <QuoteIcon />
          {proposal.tooLong ? "Shorten selection" : "Cite"}
        </button>
      ) : null}
      {picking
        ? picks.map((pick, index) =>
            pick.measure && pick.valid() ? (
              <Outline key={pick.key} hover={pick} picked={index + 1} />
            ) : null,
          )
        : null}
      {picking &&
      hover?.valid() &&
      !picks.some((pick) => pick.owner === hover.owner && pick.identity === hover.identity) ? (
        <Outline hover={hover} />
      ) : null}
      {picking ? <PickTray capture={capture} /> : null}
    </>,
    document.body,
  );
}

/** The capture layer for the workbench: watches the window and draws its controls. */
export function CitationCapture() {
  const context = useViewContext();
  const page = useRef(pageSource(context));
  page.current = {
    ...pageSource(context),
    route: window.location.pathname + window.location.search + window.location.hash,
  };

  useEffect(() => watchWindow(() => page.current), []);

  return <CaptureOverlay />;
}

/** The page toolbar's switch into pick mode. Off while the page is being edited. */
export function CitePickToggle({ disabled = false }: { disabled?: boolean }) {
  const { picking } = useCaptureState();

  useEffect(() => {
    if (disabled) setPicking(false);
  }, [disabled]);

  return (
    <button
      type="button"
      data-cite-ui
      className="cite-pick-toggle"
      aria-pressed={picking}
      disabled={disabled}
      title={
        disabled
          ? "Finish editing to select items for chat"
          : picking
            ? "Stop selecting (Esc)"
            : "Select items on this page to attach to chat"
      }
      onClick={togglePicking}
    >
      <PointerIcon />
      Select for chat
    </button>
  );
}
