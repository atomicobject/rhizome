// A note's own words, for a page that shows a record without opening it. Pure.

const FRONTMATTER = /^---\r?\n[\s\S]*?\r?\n---[ \t]*(?:\r?\n|$)/;

const TITLE = /^\s*# [^\n]*(?:\n|$)/;

const FENCE = /^\s*(?:```|~~~)/;

/** Headings left at the end once the text under them is cut. */
const LAST_HEADINGS = /(?:(?:^|\n)#{1,6} [^\n]*\s*)+$/;

const WIKI_LINK = /!?\[\[([^[\]|]+)(?:\|([^[\]]+))?\]\]/g;

/** Authored text where Markdown is not drawn: a wiki link or inline code as the words it shows. */
export const plainWords = (text: string) =>
  text
    .replace(
      WIKI_LINK,
      (_, target: string, label?: string) =>
        label ?? target.split("/").at(-1)?.replace(/\.md$/, "") ?? target,
    )
    .replace(/`([^`]+)`/g, "$1");

export type NoteOpening = { text: string; more: boolean };

/**
 * A Markdown note's first blocks, about `limit` characters of them, without its
 * frontmatter and title. It stops between blocks, never inside a code fence,
 * except in a first block too long to show whole.
 */
export function noteOpening(content: string, limit = 900): NoteOpening {
  const body = content.replace(FRONTMATTER, "").replace(TITLE, "").trim();

  if (body.length <= limit) return { text: body, more: false };
  let at = 0;
  let end = 0;
  let fenced = false;

  for (const line of body.split("\n")) {
    if (FENCE.test(line)) fenced = !fenced;

    if (!line.trim() && !fenced) {
      if (at > limit && end > 0) break;
      end = at;
    }

    at += line.length + 1;
  }

  // Past twice the limit, the first block alone would fill the leaf.
  const text =
    end > 0 && end <= limit * 2
      ? body.slice(0, end).replace(LAST_HEADINGS, "")
      : `${body.slice(0, limit).replace(/\s+\S*$/, "")}…`;

  return { text: text.trim(), more: true };
}
