// Find a saved citation in the content currently rendered on screen.
import { publicWorkspaceRef } from "../../api/client";
import { isJsonObject, isString, type JsonValue } from "../../api/parse";
import type { NodeRef } from "../../api/types";
import { parseNodeRef } from "../citations/citeDescriptor";
import { elementContent, elementLabel } from "../citations/citeTargets";
import type { FrameCitation } from "../citations/frameCitation";
import type { ChatCitation } from "./citation";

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
export type Found =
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

const NOT_PAGE = `${UNREADABLE},[data-right-pane],[data-cite-message-id],[data-cite-record-path]`;

export function readable(element: Element, skip = UNREADABLE) {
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
  const ancestor = range.commonAncestorContainer;

  const common =
    ancestor.nodeType === 1 &&
    ancestor instanceof (root.ownerDocument.defaultView?.Element ?? Element)
      ? ancestor
      : (ancestor.parentElement ?? root);

  const element =
    citation.kind === "element" &&
    common !== root &&
    root.contains(common) &&
    (!block || !block.contains(range.endContainer))
      ? common
      : block && root.contains(block)
        ? block
        : parent;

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

export function findOnPage(citation: ChatCitation, panel?: Element): Found {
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
export function findMessage(citation: ChatCitation): Found {
  const { sessionId = "", messageId = "" } = citation.source;

  // A reply shows in parts, with the agent's work between them.
  const parts = [...document.querySelectorAll<HTMLElement>("[data-cite-message-id]")].filter(
    (element) =>
      element.dataset.citeSessionId === sessionId &&
      element.dataset.citeMessageId === messageId &&
      readable(element),
  );

  const message = parts.at(-1);

  if (!message) return { kind: "gone" };

  // The message is the source; the quote in it is a best effort.
  return (
    parts.map((part) => findText(part, citation)).find(({ kind }) => kind === "here") ?? {
      kind: "here",
      element: message,
    }
  );
}
