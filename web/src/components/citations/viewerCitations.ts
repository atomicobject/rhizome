// Capture from a sandboxed HTML note (docs/design/chat-citations.md). The
// injected bootstrap (pkg/app/web/html_viewer_bridge.go) proposes what the
// person selected or pointed at; HTMLNoteViewer checks the envelope and hands
// the rest here. The host owns the note's identity and the controls, and
// everything the frame supplies is untrusted display data.
import { isString } from "../../api/parse";
import {
  type CaptureOwner,
  clearProposal,
  getCaptureState,
  hoverTarget,
  propose,
  relayout,
  setPicking,
  togglePick,
  type ViewportRect,
} from "./citeCapture";
import { hasControlCharacters, LIMITS, parseCiteDescriptor } from "./citeDescriptor";
import { type CaptureContent, type CiteSource, clip, squash } from "./citeTargets";

/** How far the host trusts what a sandboxed note declares about its own elements. */
export const NOTE_DECLARED = "page-declared, unverified";

/** The command that turns pick mode on or off inside the frame. */
export const CITE_PICK_COMMAND = "cite-pick";

type FrameRect = [number, number, number, number];

export type ViewerCitation =
  | { type: "cite-selection"; quote: CaptureContent | null; tooLong?: boolean; rect: FrameRect }
  | {
      type: "cite-target";
      phase: "hover" | "pick";
      key: string;
      content: CaptureContent;
      rect: FrameRect;
    }
  | { type: "cite-leave" }
  | { type: "cite-layout"; key: string; rect: FrameRect | null }
  | { type: "cite-key"; key: "Escape" | "Enter" | "Tab" };

// The fields each capture message may carry beyond the bridge envelope.
const CITE_FIELDS = new Map<string, readonly string[]>([
  ["cite-selection", ["text", "prefix", "suffix", "heading", "rect", "tooLong"]],
  ["cite-target", ["phase", "key", "label", "text", "heading", "descriptor", "rect"]],
  ["cite-layout", ["key", "rect"]],
  ["cite-key", ["key"]],
]);

/** The fields a capture message of `type` may carry, or undefined for any other message. */
export const citeMessageFields = (type: string) => CITE_FIELDS.get(type);

/* oxlint-disable anti-slop/no-runtime-typeof, anti-slop/no-unsafe-dictionary-type, anti-slop/no-unknown-parameters -- Frame messages are parsed at this trust boundary. */
type Fields = Record<string, unknown>;

/** A single-line string, possibly empty, within `max`. */
const line = (value: unknown, max: number): value is string =>
  isString(value) && value.length <= max && !hasControlCharacters(value);

/** Page text: tabs and line breaks allowed. */
const pageText = (value: unknown, max: number): value is string =>
  isString(value) && value.length <= max && !hasControlCharacters(value, true);

function frameRect(value: unknown): FrameRect | null {
  if (!Array.isArray(value) || value.length !== 4) return null;
  const [left, top, width, height] = value;

  const coordinate = (each: unknown): each is number =>
    typeof each === "number" && Number.isFinite(each) && Math.abs(each) < 1e7;

  return coordinate(left) && coordinate(top) && coordinate(width) && coordinate(height)
    ? [left, top, width, height]
    : null;
}

function quoteFrom(fields: Fields): CaptureContent | null {
  if (
    !pageText(fields.text, LIMITS.text) ||
    !squash(fields.text) ||
    !line(fields.prefix, LIMITS.context) ||
    !line(fields.suffix, LIMITS.context) ||
    !line(fields.heading, LIMITS.heading)
  )
    return null;

  const quote: CaptureContent = {
    kind: "quote",
    label: clip(squash(fields.text), 60),
    text: fields.text,
  };

  if (fields.heading) quote.heading = fields.heading;

  if (fields.prefix) quote.prefix = fields.prefix;

  if (fields.suffix) quote.suffix = fields.suffix;

  return quote;
}

function elementFrom(fields: Fields): CaptureContent | null {
  if (
    !line(fields.label, LIMITS.label) ||
    !pageText(fields.text, LIMITS.text) ||
    !line(fields.heading, LIMITS.heading) ||
    ("descriptor" in fields && !pageText(fields.descriptor, LIMITS.descriptor))
  )
    return null;

  const declared = isString(fields.descriptor)
    ? parseCiteDescriptor(fields.descriptor, NOTE_DECLARED)
    : null;

  const label = clip(squash(declared?.label || fields.label) || "Selected item", LIMITS.label);
  const content: CaptureContent = { kind: "element", label, text: fields.text || label };

  if (fields.heading) content.heading = fields.heading;

  if (declared?.inspection) content.inspection = declared.inspection;

  return content;
}

/**
 * Reads a capture message whose envelope and field names the viewer already
 * checked, or null when any field is out of bounds.
 */
export function parseViewerCitation(type: string, fields: Fields): ViewerCitation | null {
  if (type === "cite-selection") {
    if (fields.text === "") return { type, quote: null, rect: [0, 0, 0, 0] };
    const quote = quoteFrom(fields);
    const rect = frameRect(fields.rect);

    if (fields.tooLong !== undefined && fields.tooLong !== true) return null;

    return quote && rect ? { type, quote, rect, tooLong: fields.tooLong === true } : null;
  }

  if (type === "cite-target") {
    if (fields.phase === "leave")
      return Object.keys(fields).length === 1 ? { type: "cite-leave" } : null;

    if (
      (fields.phase !== "hover" && fields.phase !== "pick") ||
      !line(fields.key, 32) ||
      !fields.key
    )
      return null;

    const content = elementFrom(fields);
    const rect = frameRect(fields.rect);

    return content && rect ? { type, phase: fields.phase, key: fields.key, content, rect } : null;
  }

  if (type === "cite-layout" && line(fields.key, 32) && fields.key) {
    const rect = frameRect(fields.rect);

    return rect || fields.rect === null ? { type, key: fields.key, rect } : null;
  }

  if (
    type === "cite-key" &&
    (fields.key === "Escape" || fields.key === "Enter" || fields.key === "Tab")
  )
    return { type, key: fields.key };

  return null;
}
/* oxlint-enable anti-slop/no-runtime-typeof, anti-slop/no-unsafe-dictionary-type, anti-slop/no-unknown-parameters */

/** The viewer a capture came from: its owner, frame, note, and whether it is still the one shown. */
export type CitingViewer = {
  owner: CaptureOwner;
  frame: HTMLIFrameElement | null;
  source: CiteSource;
  valid: () => boolean;
  targetRects: Map<string, FrameRect | null>;
};

function toViewport(
  [left, top, width, height]: FrameRect,
  frame: HTMLIFrameElement | null,
): ViewportRect {
  const box = frame?.getBoundingClientRect();

  return {
    left: left + (box?.left ?? 0) + (frame?.clientLeft ?? 0),
    top: top + (box?.top ?? 0) + (frame?.clientTop ?? 0),
    width,
    height,
  };
}

/** Applies one capture message from a visible viewer to the window's capture state. */
export function receiveViewerCitation(citation: ViewerCitation, viewer: CitingViewer) {
  const { owner, frame, source, valid, targetRects } = viewer;

  switch (citation.type) {
    case "cite-selection":
      if (!citation.quote) clearProposal(owner);
      else
        propose({
          owner,
          rect: toViewport(citation.rect, frame),
          valid,
          tooLong: citation.tooLong,
          candidate: { ...citation.quote, source },
        });

      return;
    case "cite-target": {
      if (!getCaptureState().picking) return;
      const { key, rect } = citation;

      if (citation.phase === "pick") targetRects.set(key, rect);

      const target = {
        owner,
        identity: key,
        rect: toViewport(rect, frame),
        measure: () => toViewport(targetRects.get(key) ?? rect, frame),
        valid: () => valid() && targetRects.get(key) !== null,
        candidate: { ...citation.content, source },
      };

      if (citation.phase === "pick") togglePick(target);
      else hoverTarget(target, owner);

      return;
    }

    case "cite-layout":
      if (targetRects.has(citation.key)) {
        targetRects.set(citation.key, citation.rect);
        relayout();
      }

      return;

    case "cite-leave":
      hoverTarget(null, owner);

      return;
    case "cite-key":
      // Keys pressed in the frame never reach this window, so the frame forwards these.
      if (citation.key === "Escape") setPicking(false);
      else if (citation.key === "Enter") {
        const { picking, hover, picks } = getCaptureState();

        if (!picking) return;

        if (
          hover?.owner === owner &&
          !picks.some((pick) => pick.owner === owner && pick.identity === hover.identity)
        )
          togglePick(hover);
        // A frame can request focus, but only our own Attach button commits a pick.
        window.requestAnimationFrame(() =>
          document.querySelector<HTMLElement>("[data-cite-attach]")?.focus(),
        );
      } else if (getCaptureState().proposal?.owner === owner)
        document.querySelector<HTMLElement>("[data-cite-action]")?.focus();
  }
}
