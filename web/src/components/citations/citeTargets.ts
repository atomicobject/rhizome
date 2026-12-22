// What a person can cite on a page, read from the DOM that displays it
// (docs/design/chat-citations.md). The same rules run on the workbench's own
// document and inside same-origin view frames, so nothing here assumes the
// host's window: every check goes through the node's own document.
import { isString } from "../../api/parse";
import type { CitationSource as CiteSource } from "../../api/types";
import type { CitationCandidate } from "../chat/citation";

import { CITE_DESCRIPTOR_ATTRIBUTE, LIMITS, parseCiteDescriptor } from "./citeDescriptor";

export type { CiteSource, CitationCandidate };

export { ATTACH_CITATIONS_EVENT } from "../chat/citation";

/** What the page shows for one citation, before the host adds its source. */
export type CaptureContent = Omit<CitationCandidate, "source" | "note">;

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
  '[role="toolbar"]',
  '[role="menu"]',
  '[role="menubar"]',
  '[role="tablist"]',
  '[role="tree"]',
  '[role="dialog"]',
  ".app-shell__nav",
  ".workbench-sidebar",
  "[data-right-pane]",
  // The Agent page quotes its messages through their own roots.
  ".agent-workspace",
  "[data-cite-exclude]",
  "[data-cite-ui]",
].join(", ");

// A control the pointer may be over inside a row; alone it is never a target.
const CONTROL = 'button, [role="button"], [role="tab"], [role="menuitem"], [role="option"], label';

const CARD_BUTTON = 'button:not([role]), button[role="button"], [role="button"]';

const CARD_BLOCK = "h1, h2, h3, h4, h5, h6, p, dl, ul, ol, article, [data-record-key]";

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

export const elementLabel = (text: string) => clip(squash(text) || "Selected item", LIMITS.label);

/** The text an element shows; DOMs without layout, such as jsdom, give its raw text. */
function shownText(element: Element): string {
  const view = element.ownerDocument.defaultView;

  return view && element instanceof view.HTMLElement && isString(element.innerText)
    ? element.innerText
    : (element.textContent ?? "");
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

function isBlockBox(element: Element, view: Window): boolean {
  const display = view.getComputedStyle(element).display;

  return !display.startsWith("inline") && display !== "contents" && display !== "none";
}

function stackedVertically(children: Element[]): boolean {
  let firstBottom: number | null = null;

  for (const child of children) {
    const rect = child.getBoundingClientRect();

    if (rect.width === 0 && rect.height === 0) continue;

    if (firstBottom === null) firstBottom = rect.bottom;
    else if (rect.top >= firstBottom - 1) return true;
  }

  return false;
}

function isVisibleContent(element: Element, view: Window): boolean {
  return shown(element) && view.getComputedStyle(element).display !== "none";
}

/**
 * True for a button that holds a structured item or card (such as a master-detail
 * list item built from stacked spans, since HTML forbids block elements inside
 * `<button>`), as opposed to an action button like Refresh or Edit.
 */
function isCardControl(control: Element): boolean {
  if (!control.matches(CARD_BUTTON)) return false;
  const view = control.ownerDocument.defaultView;

  if (!view) return false;

  if (
    [...control.querySelectorAll(CARD_BLOCK)].some(
      (child) =>
        isVisibleContent(child, view) &&
        (readable(child).length > 0 || child.hasAttribute("data-record-key")),
    )
  )
    return true;

  const children = [...control.children].filter(
    (child) => isVisibleContent(child, view) && readable(child).length > 0,
  );

  if (children.length < 2) return false;
  const style = view.getComputedStyle(control);

  if (style.display === "flex" || style.display === "inline-flex")
    return style.flexDirection.startsWith("column");

  if (style.display === "grid" || style.display === "inline-grid")
    return stackedVertically(children);

  return children.filter((child) => isBlockBox(child, view)).length >= 2;
}

/**
 * Navigation landmarks are chrome when they hold plain links or buttons, but
 * master-detail views also place declared targets and card lists inside `<nav>`.
 */
function excludedByNav(element: Element): boolean {
  const nav = element.closest("nav");

  if (!nav) return false;

  const declared = element.closest(`[${CITE_DESCRIPTOR_ATTRIBUTE}]`);

  if (declared && nav.contains(declared)) return false;

  const control = element.closest(CONTROL);

  if (control && nav.contains(control) && isCardControl(control)) return false;

  return true;
}

/** True where page capture never applies: fields, editors, app chrome, and hidden panes. */
export function excluded(node: Node): boolean {
  const element = elementOf(node);

  if (!element) return true;

  const readonlyLine = element.closest(".markdown-editor--readonly .cm-line");

  if (readonlyLine && !element.closest("[data-cite-editor]")) return !shown(element);

  return (
    Boolean(element.closest(EDITABLE) || element.closest(CHROME) || excludedByNav(element)) ||
    !shown(element)
  );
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
  // A collection's row names the column of each value it has, and leaves blanks out.
  const named = [...row.querySelectorAll<HTMLElement>("[data-column]")].flatMap((cell) => {
    const value = cellText(cell);

    return value ? [{ column: cell.dataset.column, value }] : [];
  });

  if (named.length > 0)
    return {
      label: named[0].value,
      text: named.map(({ column, value }) => `${column}: ${value}`).join("\n"),
    };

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
  const control = element.closest(CONTROL);

  if (
    control &&
    root.contains(control) &&
    isCardControl(control) &&
    (!block || control.contains(block))
  )
    return { element: control, descriptor: null };

  if (block && root.contains(block) && readable(block) + accessibleName(block))
    return { element: block, descriptor: null };

  if (control) return null;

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

  const label = elementLabel(declared?.label || shownLabel);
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
export function excludedWithin(node: Node, root: Element): boolean {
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
