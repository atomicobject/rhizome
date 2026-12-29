/**
 * Display labels for schema identifiers and note titles.
 *
 * The API hands back identifiers (`nextStep`, `IPOpportunity`, `in_progress`)
 * where a schema supplies no label, and section headings that keep their
 * authored Markdown. These helpers turn both into reader-facing text. They are for
 * display only: never feed their output back into an edit.
 */

/**
 * Sentence-case an identifier: `nextStep` → "Next step", `IPOpportunity` →
 * "IP opportunity", `in_progress` → "In progress". Text that already contains
 * a space is an authored label and passes through unchanged.
 */
export function humanizeName(name: string | null | undefined): string {
  const value = (name ?? "").trim().replace(/^(frontmatter|inline)\./, "");

  if (!value || /\s/.test(value)) return value;

  const words = value
    .replace(/([a-z0-9])([A-Z])/g, "$1 $2")
    .replace(/([A-Z]+)([A-Z][a-z])/g, "$1 $2")
    .split(/[\s_\-.]+/)
    .filter(Boolean)
    // Acronyms keep their capitals; ordinary words read in sentence case.
    .map((word) => (/^[A-Z0-9]{2,}$/.test(word) ? word : word.toLowerCase()));

  if (!words.length) return value;
  words[0] = words[0].charAt(0).toUpperCase() + words[0].slice(1);

  return words.join(" ");
}

/**
 * Strip inline Markdown from a heading. Note titles already arrive as plain
 * text from the server; this keeps headings and older payloads readable:
 * `[[Tech Lead Sync]] 2022-05-12` → "Tech Lead Sync 2022-05-12",
 * `**AI in Healthcare**` → "AI in Healthcare".
 */
export function displayTitle(title: string | null | undefined): string {
  return (title ?? "")
    .replace(/!?\[\[([^\]|]+)(?:\|([^\]]+))?\]\]/g, (_match, target: string, label?: string) =>
      (label ?? target.split("#")[0]).trim(),
    )
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/(\*\*|__|~~|==)(.+?)\1/g, "$2")
    .replace(/(^|[\s(])[*_]([^*_\s][^*_]*?)[*_](?=$|[\s).,:;!?])/g, "$1$2")
    .replace(/`([^`]+)`/g, "$1")
    .replace(/^#{1,6}\s+/, "")
    .replace(/\s+/g, " ")
    .trim();
}

const slug = /^\p{Ll}[\p{Ll}\d]*(?:[-_][\p{Ll}\d]+)*$/u;

/**
 * A label for a node that may lack an authored title. An authored title keeps
 * its casing; a slug title (`section-b`, a file stem or record key the server
 * fell back to) or, with no title, the fallback reads in title case:
 * "Section B". Only all-lowercase hyphen or underscore runs count as slugs, so
 * `iPhone` and `COVID-19` pass through unchanged. A single lowercase word may be
 * authored (`nginx`), so it counts only when it is the node's `stem`, such as
 * `requirements` for requirements.md.
 */
export function readableTitle(
  title: string | null | undefined,
  fallback = "",
  stem?: string,
): string {
  const authored = displayTitle(title);

  if (authored && !(slug.test(authored) && (/[-_]/.test(authored) || authored === stem)))
    return authored;

  return humanizeName(authored || fallback).replace(
    /(^|\s)(\p{Ll})/gu,
    (_match, space: string, letter: string) => space + letter.toUpperCase(),
  );
}

/**
 * Label for an enum value. The API echoes the raw value as the label when the
 * schema declares none, so an echoed label is treated as missing.
 */
export function enumLabel(value: string, label?: string | null): string {
  return label && label !== value ? label : humanizeName(value);
}

/** A count of a schema's plural label, such as "Efforts": "3 efforts", "1 effort". */
export function countOf(count: number, label: string): string {
  const many = label.toLowerCase();

  const one = many
    .replace(/ies$/, "y")
    .replace(/(ss|sh|ch|x)es$/, "$1")
    .replace(/([^s])s$/, "$1");

  return `${count} ${count === 1 ? one : many}`;
}

/** A vault registered by path shows its folder name; the full path belongs in a tooltip. */
export function vaultLabel(name: string): string {
  return (
    name
      .replace(/[\\/]+$/, "")
      .split(/[\\/]/)
      .at(-1) || name
  );
}

/** Cuts at a code point and marks the cut. */
export function clip(value: string, max: number): string {
  const characters = Array.from(value);

  return characters.length > max ? `${characters.slice(0, max - 1).join("")}…` : value;
}
