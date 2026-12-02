import { selectedRowText } from "./tableRowText";
// What a person can cite on a page, read from the DOM that displays it
// (docs/design/chat-citations.md). The same rules run on the workbench's own
// document and inside same-origin view frames, so nothing here assumes the
// host's window: every check goes through the node's own document.
import { isJsonObject, isString } from "../../api/parse";
import type { NodeRef, CitationSource as CiteSource, ElementInspection } from "../../api/types";
import type { CitationCandidate } from "../chat/citation";

export type { CiteSource, ElementInspection, CitationCandidate };

export { ATTACH_CITATIONS_EVENT } from "../chat/citation";

/** The attribute shared by native rows, kit components and static HTML. */
export const CITE_DESCRIPTOR_ATTRIBUTE = "data-rhizome-cite";

/** What a renderer declares about the element that owns a row or card. */
export type CiteTarget = { label: string; inspection?: Omit<ElementInspection, "provenance"> };

/** The attribute `citeTarget` returns, to spread on an element. */
export type CiteTargetProps = { "data-rhizome-cite": string };

/**
 * Declares an element as one citable target: spread the result on the row or
 * card. The host adds where the page came from and how far to trust it.
 */
export function citeTarget(target: CiteTarget): CiteTargetProps {
  return { "data-rhizome-cite": JSON.stringify({ v: 1, ...target }) };
}

/** What the page shows for one citation, before the host adds its source. */
export type CaptureContent = Omit<CitationCandidate, "source" | "note">;

export const LIMITS = {
  label: 120,
  heading: 200,
  context: 64,
  text: 8000,
  descriptor: 16 * 1024,
  values: 16 * 1024,
} as const;

/** A quote is exact. Ask for a shorter selection before it would be clipped. */
export function exceedsQuoteLimit(text: string) {
  return text.length > LIMITS.text || new TextEncoder().encode(text).byteLength > 16_384;
}

// Fields, editors, and the composer keep their own selection and keys.
const EDITABLE = [
  "[data-cite-editor]",
  "input",
  "textarea",
  "select",
  '[contenteditable]:not([contenteditable="false"])',
  '[role="textbox"]',
  '[role="searchbox"]',
  '[role="combobox"]',
  ".cm-editor",
  ".monaco-editor",
].join(", ");

// App controls and chrome: never page content, even when they hold text.
const CHROME = [
  "nav",
  '[role="toolbar"]',
  '[role="menu"]',
  '[role="menubar"]',
  '[role="tablist"]',
  '[role="tree"]',
  '[role="dialog"]',
  ".app-shell__nav",
  ".workbench-sidebar",
  "[data-right-pane]:not(:has([data-cite-reading-panel]))",
  // The Agent page quotes its messages through their own roots.
  ".agent-workspace",
  "[data-cite-exclude]",
  "[data-cite-ui]",
].join(", ");

// A control the pointer may be over inside a row; alone it is never a target.
const CONTROL = 'button, [role="button"], [role="tab"], [role="menuitem"], [role="option"], label';

// The readable blocks picked on unmarked HTML, nearest first. A cell is not one
// of them, so a click anywhere in a row picks the row.
const BLOCK = [
  "tr",
  '[role="row"]',
  "li",
  '[role="listitem"]',
  "figure",
  '[role="figure"]',
  "blockquote",
  "pre",
  "p",
  "h1",
  "h2",
  "h3",
  "h4",
  "h5",
  "h6",
  "dt",
  "dd",
  "img[alt]",
  "svg[aria-label]",
  "canvas[aria-label]",
  '[role="img"][aria-label]',
  "article",
  '[role="article"]',
].join(", ");

const HEADING = 'h1, h2, h3, h4, h5, h6, [role="heading"]';

/** A chat message's text root; its text is quoted, never picked. */
export const MESSAGE_ROOT = "[data-cite-message-id]";

const isElement = (node: Node | null): node is Element => node?.nodeType === 1;

const elementOf = (node: Node | null): Element | null =>
  isElement(node) ? node : (node?.parentElement ?? null);

export const squash = (value: string) => value.replace(/\s+/g, " ").trim();

/** Cuts at a code point and marks the cut. */
export function clip(value: string, max: number): string {
  const characters = Array.from(value);

  return characters.length > max ? `${characters.slice(0, max - 1).join("")}…` : value;
}

/** The text an element shows; DOMs without layout, such as jsdom, give its raw text. */
function shownText(element: Element): string {
  const view = element.ownerDocument.defaultView;

  return view && element instanceof view.HTMLElement && isString(element.innerText)
    ? element.innerText
    : (element.textContent ?? "");
}

/** True when `value` holds a control character; line breaks and tabs pass when `lines` allows them. */
export function hasControlCharacters(value: string, lines = false): boolean {
  return Array.from(value).some((character) => {
    const code = character.codePointAt(0) ?? 0;

    if (lines && (code === 9 || code === 10 || code === 13)) return false;

    return code < 32 || code === 127;
  });
}

const readable = (element: Element) => squash(shownText(element));

/** False for an element the person cannot see: hidden, inert, or with no box. */
export function shown(element: Element): boolean {
  if (element.closest('[hidden], [inert], [aria-hidden="true"]')) return false;

  const view = element.ownerDocument.defaultView;

  // jsdom has no layout, and so no checkVisibility.
  if (view && !("checkVisibility" in view.Element.prototype))
    return view.getComputedStyle(element).visibility !== "hidden";

  return element.checkVisibility({ visibilityProperty: true });
}

/** True where page capture never applies: fields, editors, app chrome, and hidden panes. */
export function excluded(node: Node): boolean {
  const element = elementOf(node);

  if (!element) return true;

  const readonlyLine = element.closest(".markdown-editor--readonly .cm-line");

  if (readonlyLine && !element.closest("[data-cite-editor]")) return !shown(element);

  return Boolean(element.closest(EDITABLE) || element.closest(CHROME)) || !shown(element);
}

/** The nearest heading before `element` inside `root`, by document order. */
export function headingFor(element: Element, root: Element): string | undefined {
  let budget = 400;

  for (let node: Element | null = element; node && node !== root && budget > 0;) {
    for (
      let sibling = node.previousElementSibling;
      sibling && budget > 0;
      sibling = sibling.previousElementSibling, budget -= 1
    ) {
      const heading = sibling.matches(HEADING)
        ? sibling
        : [...sibling.querySelectorAll(HEADING)].pop();

      const text = heading ? cellText(heading) : "";

      if (text) return clip(text, LIMITS.heading);
    }

    node = node.parentElement;
  }

  const caption = element.closest("table")?.querySelector("caption");

  return caption && readable(caption) ? clip(readable(caption), LIMITS.heading) : undefined;
}

const CELL = 'th, td, [role="cell"], [role="gridcell"], [role="columnheader"], [role="rowheader"]';

const cellsOf = (row: Element) => [...row.children].filter((cell) => cell.matches(CELL));

/** A cell's value without the labels of controls inside it, such as an Edit button. */
function cellText(cell: Element): string {
  if (!cell.querySelector(CONTROL)) return readable(cell);
  const copy = cell.cloneNode(true);

  if (!isElement(copy)) return readable(cell);

  for (const control of copy.querySelectorAll(CONTROL)) control.remove();

  return squash(copy.textContent ?? "") || readable(cell);
}

/** The column names of `row`'s table, when its header row lines up with the row. */
function columnNames(row: Element, width: number): string[] | null {
  const table = row.closest('table, [role="table"], [role="grid"], [role="treegrid"]');

  const header =
    table?.querySelector("thead tr") ??
    [...(table?.querySelectorAll('[role="row"]') ?? [])].find((each) =>
      [...each.children].some((cell) => cell.matches('[role="columnheader"]')),
    ) ??
    null;

  if (!header || header === row) return null;

  const names = cellsOf(header).map(
    (cell) => cell.getAttribute("aria-label")?.trim() || cellText(cell),
  );

  return names.length === width && names.some(Boolean) ? names : null;
}

/** A row's cells, named by column where the table says. */
function rowContent(row: Element): Pick<CaptureContent, "label" | "text"> {
  if (
    row.matches("tr[data-row-key]") &&
    row.ownerDocument.defaultView &&
    row instanceof row.ownerDocument.defaultView.HTMLTableRowElement
  ) {
    const text = selectedRowText(row);

    if (text) return { label: cellsOf(row).map(cellText).find(Boolean) || "", text };
  }

  const values = cellsOf(row).map(cellText);

  if (values.length === 0) return { label: readable(row), text: readable(row) };
  const names = columnNames(row, values.length);

  return {
    label: values.find(Boolean) ?? "",
    text: names
      ? names
          .flatMap((name, index) =>
            name ? [`${name}: ${values[index]}`] : values[index] ? [values[index]] : [],
          )
          .join("\n")
      : values.join(" | "),
  };
}

function accessibleName(element: Element): string {
  return squash(
    element.getAttribute("aria-label") ??
      element.getAttribute("alt") ??
      element.getAttribute("title") ??
      "",
  );
}

function blockContent(block: Element): Pick<CaptureContent, "label" | "text"> {
  if (block.matches('tr, [role="row"]')) return rowContent(block);

  if (block.matches('figure, [role="figure"]')) {
    const caption = block.querySelector("figcaption");

    const pictured = block.querySelector(
      "img[alt], svg[aria-label], canvas[aria-label], [role='img']",
    );

    const label =
      (caption && readable(caption)) || (pictured && accessibleName(pictured)) || readable(block);

    return { label, text: readable(block) || label };
  }

  if (block.matches("img, svg, canvas, [role='img']")) {
    const name = accessibleName(block);

    return { label: name, text: name };
  }

  const text = readable(block);

  return { label: text, text };
}

// An element of the page a pick may land on, and its document's root.
type Target = { element: Element; descriptor: string | null };

/** The nearest element `node` belongs to that the author declared or the reader would call one block. */
export function targetFor(node: Node, root: Element): Target | null {
  const element = elementOf(node);

  if (!element || !root.contains(element) || excluded(element) || element.closest(MESSAGE_ROOT))
    return null;

  const line = element.closest(".markdown-editor--readonly .cm-line");

  if (line && root.contains(line)) return { element: line, descriptor: null };

  const declared = element.closest(`[${CITE_DESCRIPTOR_ATTRIBUTE}]`);

  if (declared && root.contains(declared))
    return { element: declared, descriptor: declared.getAttribute(CITE_DESCRIPTOR_ATTRIBUTE) };

  const block = element.closest(BLOCK);

  if (block && root.contains(block) && readable(block) + accessibleName(block))
    return { element: block, descriptor: null };

  const control = element.closest(CONTROL);

  if (control) {
    if (
      root.contains(control) &&
      control.matches("button, [role=button]") &&
      control.querySelector("h1, h2, h3, h4, p, [data-record-key]")
    )
      return { element: control, descriptor: null };

    return null;
  }

  // Unmarked HTML, such as a card built of divs: the nearest box with a
  // readable amount of text.
  const view = element.ownerDocument.defaultView;

  for (let box: Element | null = element; box && box !== root; box = box.parentElement) {
    const display = view?.getComputedStyle(box).display ?? "block";
    const length = readable(box).length;

    if (display !== "inline" && display !== "contents" && length > 0 && length <= 2000)
      return { element: box, descriptor: null };
  }

  return null;
}

/** What a picked element shows: the declared label, else the block's own words. */
export function elementContent(target: Target, root: Element, provenance: string): CaptureContent {
  const { label: shownLabel, text } = blockContent(target.element);

  const declared =
    target.descriptor === null ? null : parseCiteDescriptor(target.descriptor, provenance);

  const label = clip(squash(declared?.label || shownLabel) || "Selected item", LIMITS.label);
  const heading = headingFor(target.element, root);

  const content: CaptureContent = {
    kind: "element",
    label,
    text: clip(text || label, LIMITS.text),
  };

  if (heading) content.heading = heading;

  if (declared?.inspection) content.inspection = declared.inspection;

  return content;
}

/** The nearest readable block a quote sits in, for its surrounding words. */
function quoteBlock(node: Node, root: Element): Element {
  const element = elementOf(node);

  const block =
    element?.closest('tr, [role="row"], [data-rhizome-cite]') ??
    element?.closest(`${BLOCK}, td, th, section, div`);

  return block && root.contains(block) ? block : root;
}

/**
 * The selected text inside `root`, with a few words on each side and its
 * nearest heading, or null when nothing in `root` is selected. A selection
 * that leaves `root` or touches a field is not one quote.
 */
export function quoteContent(selection: Selection | null, root: Element): CaptureContent | null {
  if (!selection || selection.rangeCount === 0 || selection.isCollapsed) return null;
  const range = selection.getRangeAt(0);

  if (
    !root.contains(range.startContainer) ||
    !root.contains(range.endContainer) ||
    excludedWithin(range.startContainer, root) ||
    excludedWithin(range.endContainer, root)
  )
    return null;

  const text = selection.toString();

  if (!text.trim()) return null;
  const document = root.ownerDocument;
  const block = quoteBlock(range.commonAncestorContainer, root);
  const before = document.createRange();
  before.selectNodeContents(block);
  before.setEnd(range.startContainer, range.startOffset);
  const after = document.createRange();
  after.selectNodeContents(block);
  after.setStart(range.endContainer, range.endOffset);
  const prefix = squash(before.toString()).slice(-LIMITS.context);
  const suffix = squash(after.toString()).slice(0, LIMITS.context);
  const start = elementOf(range.startContainer) ?? root;
  const heading = start.closest(HEADING) ? undefined : headingFor(start, root);

  const content: CaptureContent = {
    kind: "quote",
    label: clip(squash(text), 60),
    text: clip(text, LIMITS.text),
  };

  if (heading) content.heading = heading;

  if (prefix) content.prefix = prefix;

  if (suffix) content.suffix = suffix;

  return content;
}

// Inside a chat message, the message root is the document's only reading root,
// so the pane around it does not exclude it.
function excludedWithin(node: Node, root: Element): boolean {
  const element = elementOf(node);

  if (!element) return true;

  if (root.matches(MESSAGE_ROOT)) return Boolean(element.closest(EDITABLE)) || !shown(element);

  return excluded(element);
}

/** The box of the current selection, in its own document's viewport. */
export function selectionRect(selection: Selection): DOMRect | null {
  if (selection.rangeCount === 0) return null;
  const range = selection.getRangeAt(0);

  const view = range.endContainer.ownerDocument?.defaultView;

  // jsdom has no layout for ranges; the end's element stands in.
  if (!view || !("getClientRects" in view.Range.prototype))
    return elementOf(range.endContainer)?.getBoundingClientRect() ?? null;

  return [...range.getClientRects()].at(-1) ?? range.getBoundingClientRect();
}

// ---- the declared descriptor ---------------------------------------------

/* oxlint-disable anti-slop/no-runtime-typeof, anti-slop/no-unsafe-dictionary-type, anti-slop/require-safety-comment-for-type-assertion, anti-slop/no-unknown-parameters -- The descriptor is page-authored JSON, parsed at this trust boundary. */
type Json = Record<string, unknown>;

const isObject = (value: unknown): value is Json =>
  typeof value === "object" && value !== null && !Array.isArray(value);

const safeString = (value: unknown, max: number): value is string =>
  isString(value) && value.length > 0 && value.length <= max && !hasControlCharacters(value);

const NODE_REF_STRINGS = ["fragment", "nodeId", "typeName", "parentId", "structuralFingerprint"];

/** A canonical node reference, or null; unknown fields are dropped. */
export function parseNodeRef(value: unknown): NodeRef | null {
  if (!isObject(value) || !safeString(value.notePath, 1024) || !safeString(value.kind, 64))
    return null;

  const path = value.notePath;

  if (
    path.startsWith("/") ||
    path.includes("\\") ||
    /^[A-Za-z]:/.test(path) ||
    path.split("/").includes("..") ||
    new TextEncoder().encode(path).byteLength > 1024
  )
    return null;

  const ref: NodeRef = { notePath: value.notePath, kind: value.kind };

  for (const key of NODE_REF_STRINGS) {
    const field = value[key];

    if (safeString(field, 1024)) Object.assign(ref, { [key]: field });
  }

  for (const key of ["startByte", "endByte"] as const) {
    const field = value[key];

    if (typeof field === "number" && Number.isSafeInteger(field) && field >= 0) ref[key] = field;
  }

  return ref;
}

const jsonSize = (value: unknown) => {
  try {
    return JSON.stringify(value).length;
  } catch {
    return Number.POSITIVE_INFINITY;
  }
};

function parseInspection(value: unknown, provenance: string): ElementInspection {
  const inspection: ElementInspection = { provenance };
  const omitted = new Set<string>();

  if (!isObject(value)) return inspection;

  if (value.subject === "diagnostic" || value.subject === "field" || value.subject === "record")
    inspection.subject = value.subject;

  const primary = value.primary === undefined ? null : parseNodeRef(value.primary);

  if (primary) inspection.primary = primary;
  else if (value.primary !== undefined) omitted.add("primary");

  if (safeString(value.field, 200)) inspection.field = value.field;

  if (Array.isArray(value.related)) {
    const related = value.related.slice(0, 50).flatMap((entry) => {
      const ref = isObject(entry) ? parseNodeRef(entry.ref) : null;

      return ref && isObject(entry) && safeString(entry.role, 64)
        ? [{ role: entry.role, ref }]
        : [];
    });

    if (related.length) inspection.related = related;

    if (related.length < value.related.length) omitted.add("related");
  }

  if (isJsonObject(value.values)) {
    if (jsonSize(value.values) <= LIMITS.values) inspection.values = value.values;
    else omitted.add("values");
  } else if (value.values !== undefined) omitted.add("values");

  if (Array.isArray(value.lookups)) {
    const lookups = value.lookups
      .slice(0, 10)
      .flatMap((entry) =>
        isObject(entry) &&
        entry.tool === "ontology_query" &&
        isJsonObject(entry.arguments) &&
        jsonSize(entry.arguments) <= 4096
          ? [{ tool: entry.tool, arguments: entry.arguments }]
          : [],
      );

    if (lookups.length) inspection.lookups = lookups;

    if (lookups.length < value.lookups.length) omitted.add("lookups");
  }

  if (value.coverage === "complete" || value.coverage === "partial" || value.coverage === "unknown")
    inspection.coverage = value.coverage;

  if (Array.isArray(value.omitted))
    for (const entry of value.omitted.slice(0, 32)) if (safeString(entry, 64)) omitted.add(entry);

  if (omitted.size) {
    inspection.omitted = [...omitted];

    if (inspection.coverage === "complete") inspection.coverage = "partial";
  }

  return inspection;
}

/**
 * Reads a `data-rhizome-cite` descriptor: `{v: 1, label, inspection?}`. The
 * host's `provenance` replaces anything the page says about where its
 * references came from. A descriptor that does not parse is ignored.
 */
export function parseCiteDescriptor(
  raw: string,
  provenance: string,
): { label: string; inspection?: ElementInspection } | null {
  if (raw.length > LIMITS.descriptor) return null;
  let value: unknown;

  try {
    value = JSON.parse(raw);
  } catch {
    return null;
  }

  if (!isObject(value) || value.v !== 1 || !safeString(value.label, 500)) return null;

  return value.inspection === undefined
    ? { label: value.label }
    : { label: value.label, inspection: parseInspection(value.inspection, provenance) };
}
/* oxlint-enable anti-slop/no-runtime-typeof, anti-slop/no-unsafe-dictionary-type, anti-slop/require-safety-comment-for-type-assertion, anti-slop/no-unknown-parameters */
