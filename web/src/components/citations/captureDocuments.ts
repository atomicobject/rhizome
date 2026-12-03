// Capture on the workbench document and its same-origin frames.
import { typingIn } from "../KeyboardShortcuts";
import { frameRoot, hostRoot, isElement, type CaptureRoot } from "./captureRoots";
import {
  type CaptureOwner,
  clearProposal,
  getCaptureState,
  type Hover,
  hoverTarget,
  pickFocusedAndAttach,
  propose,
  relayout,
  setPicking,
  togglePick,
  type ViewportRect,
  withdraw,
} from "./citeCapture";
import {
  type CiteSource,
  elementContent,
  excludedWithin,
  exceedsQuoteLimit,
  quoteContent,
  selectionRect,
  shown,
  targetFor,
} from "./citeTargets";

/** How long a selection rests before it is offered: dragging fires many changes. */
const SELECTION_DELAY_MS = 80;

const isCiteUi = (target: EventTarget | null) =>
  isElement(target) && target.closest("[data-cite-ui]") !== null;

const citeActionFocused = () =>
  isCiteUi(document.activeElement) && document.activeElement?.matches("[data-cite-action]");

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
  rootFor: (node: Node) => CaptureRoot | null,
): DocumentWatch | null {
  const view = doc.defaultView;

  if (!view) return null;

  const owner: CaptureOwner = { name: frame ? `frame ${frame.title}` : "document" };
  const identities = new WeakMap<Element, { stamp: string; identity: object }>();
  let timer: number | undefined;
  let selectionRoot: CaptureRoot | null = null;

  const readSelection = (root: CaptureRoot | null) => {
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
    rootFor: (node: Node) => CaptureRoot | null,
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
