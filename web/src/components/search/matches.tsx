import type { ReactNode } from "react";

import { publicWorkspaceRef } from "../../api/client";
import type { WorkspaceSearchMatch } from "../../api/types";
import { humanizeName } from "../../lib/labels";
import { typeAccentColor } from "../../lib/typeAccent";
import { publicTypeName } from "../../lib/typeNames";
import { Mark } from "../ledger";
import { notifyLocationChange } from "../locationStore";
import { noteExcerptParts, type ExcerptPart } from "../searchExcerpt";
import { normalizeSearchQuery } from "../searchState";

/** Finds each word of the query as it is written, or null for an empty query. */
function wordMatcher(query: string) {
  const words = normalizeSearchQuery(query)
    .split(" ")
    .flatMap((word) => (word ? [word.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")] : []));

  return words.length ? new RegExp(`(${words.join("|")})`, "gi") : null;
}

/** Text with the words of the query marked. */
export function Highlighted({ text, query }: { text: string; query: string }): ReactNode {
  const matcher = wordMatcher(query);

  if (!matcher) return text;

  // Odd pieces are what the matcher's group captured.
  return text
    .split(matcher)
    .map((part, index) => (index % 2 === 1 ? <mark key={index}>{part}</mark> : part));
}

/** A note's excerpt as one paragraph, its inline code kept as code. */
export function Excerpt({ parts, query }: { parts: ExcerptPart[]; query: string }) {
  return parts.map((part, index) =>
    part.code ? (
      // oxlint-disable-next-line react/no-array-index-key -- parts have no identity beyond order
      <code key={index}>
        <Highlighted text={part.text} query={query} />
      </code>
    ) : (
      <Highlighted key={index} text={part.text} query={query} />
    ),
  );
}

export const plainText = (parts: ExcerptPart[]) => parts.map((part) => part.text).join("");

/** Room before a match in a line that is cut to start near it. */
const LEAD = 32;

/** One line of an excerpt has space for about this much before the reader stops seeing it. */
const IN_SIGHT = 64;

/** A long excerpt from just before its first match, so one line of it shows the evidence. */
export function fromMatch(text: string, query: string) {
  const at = text.search(wordMatcher(query) ?? /(?!)/);

  if (at < IN_SIGHT) return text;
  const space = text.indexOf(" ", at - LEAD);

  return `…${text.slice(space >= 0 && space < at ? space + 1 : at)}`;
}

/** The match's own text, or null when the index has none for it. */
export function excerptParts(match: WorkspaceSearchMatch): ExcerptPart[] | null {
  const snippet = match.snippetStatus === "available" ? match.snippet?.trim() : "";

  if (!snippet) return null;

  // Code reads as one line here. The line number it starts with has its own place.
  if (match.type === "code")
    return [{ code: true, text: snippet.replace(/^L\d+ /, "").replace(/\s+/g, " ") }];

  return noteExcerptParts(snippet);
}

export const resultLabel = (match: WorkspaceSearchMatch) =>
  match.title || match.symbol || match.fqn || match.path || "Untitled result";

export const isNoteMatch = (match: WorkspaceSearchMatch) =>
  match.type === "note" || match.path?.toLowerCase().endsWith(".md") === true;

export function noteTarget(match: WorkspaceSearchMatch) {
  const ref = match.linkTarget?.ref || match.nodeRef;

  return ref ? publicWorkspaceRef(ref) : match.path || "";
}

/** A note's type as a dot in its colour, as the Finder draws it. */
export const typeMark = (type: string | null | undefined, label: string) => (
  <Mark
    kind="type"
    color={publicTypeName(type) ? typeAccentColor(publicTypeName(type)) : "var(--type-8)"}
    label={label}
  />
);

/** What the match is: a note's type, a section of a note, or a kind of symbol. */
export function kindLabel(match: WorkspaceSearchMatch) {
  if (!isNoteMatch(match)) return humanizeName(match.kind) || "Code";
  const type = humanizeName(publicTypeName(match.noteType));
  const section = match.nodeKind?.toUpperCase() === "SECTION";

  return section ? (type ? `Section of ${type}` : "Section") : type || "Note";
}

/** How much of a path's end stays when it is cut: a file name, but not all of a long one. */
export const pathTail = (path: string) => Math.min(path.length - path.lastIndexOf("/") - 1, 24);

export const matchLine = (match: WorkspaceSearchMatch) =>
  match.startLine && match.startLine > 0 ? match.startLine : undefined;

export function openCodeSource(path: string, line?: number) {
  if (!path) return;
  const params = new URLSearchParams({ file: path });

  if (line) params.set("line", String(line));
  window.history.pushState({}, "", `/explorer?${params.toString()}`);
  notifyLocationChange();
}
