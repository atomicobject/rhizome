// What a note's own words already say, so its page prints nothing twice.
import { displayTitle } from "../lib/labels";

/** A text's words alone, so a sentence is found whatever marks surround it. */
function words(text: string): string {
  return displayTitle(text)
    .toLowerCase()
    .replace(/[^\p{L}\p{N}]+/gu, " ")
    .trim();
}

/** A note's prose: its Markdown without front matter and `field:: value` lines. */
export function proseOf(markdown: string): string {
  return markdown
    .replace(/^---\r?\n[\s\S]*?\r?\n---(?:\r?\n|$)/, "")
    .replace(/^[ \t]*(?:[-*+][ \t]+)?[\w-]+::(?:[ \t].*)?$/gm, "");
}

/** Below this a value is a word or a name, which a page may well say again. */
const SENTENCE_WORDS = 6;

/** Finds the texts that `body` already says in full. */
export function repeatedIn(body: string): (text: string) => boolean {
  let said: string | undefined;

  return (text) => {
    const value = words(text);

    if (value.split(" ").length < SENTENCE_WORDS) return false;
    said ??= words(proseOf(body));

    return said.includes(value);
  };
}

/** A sentence's end: what follows starts with a capital, or is code after no abbreviation. */
const SENTENCE =
  /^[\s\S]{12,}?(?:[.?!](?=\s+["“(]?\p{Lu})|(?<!\b(?:e\.g|i\.e|etc|vs|cf))[.?!](?=\s+`))/u;

type Sentence = { first: string; rest: string };

/** The first sentence, and what follows it. "e.g. this" and "v1.2" stay whole. */
export function splitSentence(text: string): Sentence {
  const value = text.trim();
  const end = SENTENCE.exec(value)?.[0].length ?? value.length;

  return { first: value.slice(0, end), rest: value.slice(end).trim() };
}

const fieldKey = (name: string) => name.toLowerCase().replace(/[^\p{L}\p{N}]/gu, "");

/** The record's own fields, matched as its lines write them: `next-step::` is `nextStep`. */
export function fieldNames(names: Iterable<string>): ReadonlySet<string> {
  return new Set(Array.from(names, fieldKey));
}

type ItemText = { headline: string; rest: string };

/**
 * What a list item says, without what its facts show: its `known` fields, and
 * the tags and block id at its end. `headline` is its first paragraph, and
 * `rest` is what its nested lines add. A field the page does not show stays.
 */
export function itemText(markdown: string, known: ReadonlySet<string>): ItemText {
  const isFact = (key: string) => known.has(fieldKey(key));

  const lines = markdown
    .replace(/^\s*(?:[-*+]|\d+[.)])\s+(?:\[[ xX-]\]\s+)?/, "")
    .split(/\r?\n/)
    .filter((line, index) => {
      const key = index > 0 && /^\s*(?:[-*+]\s+)?([\w-]+)::(?:\s|$)/.exec(line)?.[1];

      return !key || !isFact(key);
    });

  const nested = lines.findIndex(
    (line, index) => index > 0 && /^\s*(?:$|[-*+]\s|\d+[.)]\s|```)/.test(line),
  );

  const head = (nested < 0 ? lines : lines.slice(0, nested)).join(" ");
  const rest = nested < 0 ? [] : lines.slice(nested);
  const indent = Math.min(...rest.filter((line) => line.trim()).map((line) => line.search(/\S/)));

  const fact = [...head.matchAll(/(?:^|\s)[([]?([\w-]+)::\s/g)].find((match) => isFact(match[1]));

  return {
    headline: (fact ? head.slice(0, fact.index) : head)
      .replace(/(?:(?:^|\s+)(?:#[A-Za-z][\w/-]*|\^[\w-]+))+\s*$/, "")
      .replace(/\s+/g, " ")
      .trim(),
    rest: rest
      .map((line) => line.slice(indent))
      .join("\n")
      .trim(),
  };
}

type Headline = { title: string; rest: string };

/**
 * An item that opens in bold has a title: `**One store**: every read goes
 * there`. One bold word, as in `**Decision:** use one store`, is a label, and
 * stays in the sentence.
 */
export function splitHeadline(headline: string): Headline {
  const titled = /^\*\*(\S+\s.+?)[.:]?\*\*\s*:?\s*([\s\S]+)$/.exec(headline);

  if (titled) return { title: titled[1].trim(), rest: titled[2].trim() };
  const { first, rest } = splitSentence(headline);

  return { title: first, rest };
}

/**
 * A story's heading often repeats the end of its id: "US5 - Resize panels" of
 * SPEC-0126-US5. Beside that id the prefix says nothing, so it is left out.
 */
export function withoutIdPrefix(title: string, id: string | undefined): string {
  const match = /^([\w-]+)\s*(?:[-–—:])\s+(\S[\s\S]*)$/.exec(title);

  if (!match || !id) return title;
  const tail = id.replace(/^\^/, "").toLowerCase();
  const prefix = match[1].toLowerCase();

  return tail === prefix || tail.endsWith(`-${prefix}`) ? match[2] : title;
}
