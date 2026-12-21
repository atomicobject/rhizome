import { isJsonObject, isString, type JsonValue } from "../api/parse";
import type {
  OntologyNoteListItem,
  OntologySummaryResponse,
  OntologyTypeSummary,
  ScopeFolderCounts,
  TreeEntry,
} from "../api/types";
import { buildRailGroups, flattenRailNodes, groupLabel, label } from "./noteRailGroups";

export type ExploreMember = {
  name: string;
  label: string;
  count: number;
  issueCount: number;
  description: string | null;
};

/** A display group as Home lists it: its rail label, note count, and every note type it holds, largest first. */
export type ExploreGroup = { name: string; label: string; count: number; members: ExploreMember[] };

/** A top-level folder or the vault root. */
export type FolderEntry = { folder: string; count: number };

/** A recently changed note: its resolved type (if any) and top-level folder ("" at the root). */
export type RecentNote = {
  path: string;
  title: string;
  updatedAt: number | null;
  type: string | null;
  folder: string;
};

export type HomeNote = { path: string; title: string };

/**
 * Personal Home choices, per vault: an introduction note, the reading list
 * (pinned notes), and whether the reader turned off the suggested introduction.
 */
export type HomePins = { intro: HomeNote | null; notes: HomeNote[]; skipIntro?: boolean };

export const NO_PINS: HomePins = { intro: null, notes: [] };

export const MAX_PINS = 12;

// Only count whole notes. Interfaces repeat their implementors and embedded
// records live inside notes that are already counted.
export function exploreGroups(
  summary: OntologySummaryResponse | null,
  labels: ReadonlyMap<string, string>,
): ExploreGroup[] {
  return buildRailGroups(summary)
    .map((group) => {
      const types = flattenRailNodes(group.children).flatMap((node) =>
        node.kind === "type" && node.type.role !== "embedded" && node.type.count > 0
          ? [node.type]
          : [],
      );

      return {
        name: group.name,
        label: groupLabel({ name: group.name, label: labels.get(group.name) }),
        count: types.reduce((sum, type) => sum + type.count, 0),
        members: types
          .sort((a, b) => b.count - a.count)
          .map((type) => ({
            name: type.name,
            label: label(type),
            count: type.count,
            issueCount: type.issueCount ?? 0,
            description: type.description?.trim() || null,
          })),
      };
    })
    .filter((group) => group.count > 0)
    .sort((left, right) =>
      left.name === "Other"
        ? 1
        : right.name === "Other"
          ? -1
          : left.label.localeCompare(right.label),
    );
}

/** Match the folder destination, which includes typed notes and uses / for the root. */
export function folderEntries(rows: readonly ScopeFolderCounts[] | undefined): FolderEntry[] {
  return (rows ?? [])
    .filter((row) => row.total > 0)
    .map((row) => ({ folder: row.folder || "/", count: row.total }))
    .sort((left, right) =>
      left.folder === "/" ? -1 : right.folder === "/" ? 1 : left.folder.localeCompare(right.folder),
    );
}

const INTRO_NAMES = [
  "readme",
  "index",
  "introduction",
  "intro",
  "start here",
  "start-here",
  "home",
];

/** The vault's root introduction note, such as README.md, when it has one. */
export function rootIntroduction(entries: readonly TreeEntry[] | undefined): HomeNote | null {
  const notes = (entries ?? []).filter((entry) => entry.kind === "note");

  for (const name of INTRO_NAMES) {
    const match = notes.find((entry) => entry.name.replace(/\.[^.]+$/, "").toLowerCase() === name);

    if (match) return { path: match.path, title: match.name.replace(/\.[^.]+$/, "") };
  }

  return null;
}

/** The vault folder's name as a slug, without a leading number: "02-Acme Field Guide" is "acme-field-guide". */
export function vaultSlug(name: string | undefined): string {
  const last =
    (name ?? "")
      .replace(/[\\/]+$/, "")
      .split(/[\\/]/)
      .at(-1) ?? "";

  return slug(last).replace(/^\d+-/, "");
}

const slug = (text: string) =>
  text
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "");

/**
 * A note named for the vault, outside hidden and inbox folders: the closest
 * thing to a README in a vault without one, such as
 * concepts/acme-field-guide.md in a vault named Acme Field Guide.
 */
export function vaultNamedNote(
  items: readonly HomeNote[] | undefined,
  vaultName: string | undefined,
): HomeNote | null {
  const name = vaultSlug(vaultName);

  if (!name) return null;

  return (
    (items ?? []).find(
      (item) =>
        !/(^|\/)[_.]/.test(item.path) &&
        slug(
          item.path
            .split("/")
            .at(-1)
            ?.replace(/\.[^.]+$/, "") ?? "",
        ).startsWith(name),
    ) ?? null
  );
}

export function recentNotes(notes: readonly OntologyNoteListItem[] | undefined): RecentNote[] {
  return (notes ?? []).map((note) => {
    const path = note.ref?.notePath || note.path;

    return {
      path,
      title: note.title || path,
      updatedAt: note.updatedAt ? note.updatedAt * 1000 : null,
      type: note.resolvedType || null,
      folder: topFolder(path),
    };
  });
}

/** A path's top-level folder, or "" for a note at the vault root. */
export const topFolder = (path: string) =>
  path.includes("/") ? path.slice(0, path.indexOf("/")) : "";

/** Parses a saved Home preference, which the preference store holds as JSON. */
export function isHomePins(value: JsonValue): value is HomePins {
  return (
    isJsonObject(value) &&
    (value.intro === null || isHomeNote(value.intro)) &&
    (value.skipIntro === undefined || typeof value.skipIntro === "boolean") &&
    Array.isArray(value.notes) &&
    value.notes.every(isHomeNote)
  );
}

function isHomeNote(value: JsonValue): boolean {
  return isJsonObject(value) && isString(value.path) && value.path !== "" && isString(value.title);
}

/** Pins or unpins a note, newest pin first. A full list stays as it is: only the reader removes a pin. */
export function togglePin(pins: HomePins, note: HomeNote): HomePins {
  const pinned = pins.notes.some((item) => item.path === note.path);

  if (!pinned && pins.notes.length >= MAX_PINS) return pins;

  return {
    ...pins,
    notes: pinned ? pins.notes.filter((item) => item.path !== note.path) : [note, ...pins.notes],
  };
}

/** How Home names a note type: "effort note", "effort notes", and "Effort note" to start a line. */
export type TypeNames = ReadonlyMap<string, { singular: string; plural: string; label: string }>;

/** Notes whose files were saved together, or one note on its own. */
export type SavedEvent = { key: string; at: number | null; notes: RecentNote[] };

/** Files saved this close together may have one cause: a commit, a pull, a formatter. */
const TOGETHER_MS = 60_000;

/** Fewer than this read better as rows of their own. */
const TOGETHER_MIN = 4;

/** A checkout of a large vault can take minutes to write. */
const COPY_MS = 10 * 60_000;

/**
 * Newest-first notes as events: more than three saved within a minute are one,
 * so a commit does not fill the list. Only file times say so, never a cause or
 * a person.
 */
export function savedEvents(notes: readonly RecentNote[]): SavedEvent[] {
  const events: SavedEvent[] = [];
  let start = 0;

  while (start < notes.length) {
    const { updatedAt: at } = notes[start];
    let end = start + 1;

    if (at !== null)
      while (end < notes.length && at - (notes[end].updatedAt ?? -Infinity) < TOGETHER_MS) end += 1;

    const saved = notes.slice(start, end);

    if (at !== null && saved.length >= TOGETHER_MIN)
      events.push({ key: `together:${at}`, at, notes: saved });
    else
      for (const note of saved)
        events.push({ key: `changed:${note.path}`, at: note.updatedAt, notes: [note] });
    start = end;
  }

  return events;
}

/**
 * Whether every file carries the same time, as after a clone or a copy. Dates
 * then say nothing about the notes, so Home does not sort by them.
 */
export function isFreshCopy(notes: readonly RecentNote[]): boolean {
  const newest = notes.at(0)?.updatedAt ?? null;
  const oldest = notes.at(-1)?.updatedAt ?? null;

  return (
    notes.length >= TOGETHER_MIN && newest !== null && oldest !== null && newest - oldest < COPY_MS
  );
}

/** A time's local calendar day, `2026-12-21`. */
export function localDay(time: number): string {
  const day = new Date(time);
  const pad = (value: number) => String(value).padStart(2, "0");

  return `${day.getFullYear()}-${pad(day.getMonth() + 1)}-${pad(day.getDate())}`;
}

/** "9:21 AM". */
export const clockTime = (time: number) =>
  new Date(time).toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });

/** "at 5:00 PM" for today, else "on Dec 19". */
export const whenPhrase = (time: number, now: number) =>
  localDay(time) === localDay(now) ? `at ${clockTime(time)}` : `on ${shortDate(time, now)}`;

/** The note that stands for an event: one with a type says more than a loose file. */
export const leadNote = (notes: readonly RecentNote[]) =>
  notes.find((note) => note.type) ?? notes[0];

/** Notes by type, the largest first and notes without a type last. */
export function byType(notes: readonly RecentNote[]): [type: string | null, RecentNote[]][] {
  const groups = new Map<string | null, RecentNote[]>();

  for (const note of notes) groups.set(note.type, [...(groups.get(note.type) ?? []), note]);

  return [...groups].sort(
    ([a, left], [b, right]) =>
      Number(a === null) - Number(b === null) || right.length - left.length,
  );
}

/** "10 reference docs, 2 efforts and 11 without a type"; the titles when no note has one. */
export function composition(notes: readonly RecentNote[], names: TypeNames): string {
  const groups = byType(notes);

  if (groups.every(([type]) => type === null)) return titleList(notes.map((note) => note.title));

  return titleList(
    groups.map(([type, members]) =>
      type === null
        ? `${fmt(members.length)} without a type`
        : typeCount(members.length, type, names),
    ),
  );
}

/** Notes by top-level folder: the vault root first, then by name, each in path order. */
export function byFolder(notes: readonly RecentNote[]): [folder: string, RecentNote[]][] {
  const folders = new Map<string, RecentNote[]>();

  for (const note of [...notes].sort((a, b) => a.path.localeCompare(b.path)))
    folders.set(note.folder, [...(folders.get(note.folder) ?? []), note]);

  return [...folders].sort(([a], [b]) => a.localeCompare(b));
}

/** What moved, in a sentence: since the reader caught up, else today, else when it last did. */
export function changeSentence(
  notes: readonly RecentNote[],
  { marker, total, now }: { marker: number | null; total: number; now: number },
): string {
  const newest = notes.at(0)?.updatedAt ?? null;

  if (newest === null) return "";

  // The list holds only the newest notes, so when all of them are new there may be more.
  const some = (count: number) =>
    `${count === notes.length && total > count ? "At least " : ""}${plural(count, "note")}`;

  if (marker !== null) {
    const { after } = splitAtMarker(notes, marker);
    const since = `since you caught up ${whenPhrase(marker, now)}`;

    return after.length ? `${some(after.length)} changed ${since}.` : `Nothing changed ${since}.`;
  }

  const today = notes.filter(
    (note) => note.updatedAt !== null && localDay(note.updatedAt) === localDay(now),
  );

  if (!today.length) return `The last change was ${whenPhrase(newest, now)}.`;
  const together = Math.max(...savedEvents(today).map((event) => event.notes.length));

  return `${some(today.length)} changed today${
    together < TOGETHER_MIN
      ? ""
      : `, ${together === today.length ? "all" : fmt(together)} of them together`
  }.`;
}

const titleList = (titles: readonly string[]) =>
  titles.length <= 1 ? (titles[0] ?? "") : `${titles.slice(0, -1).join(", ")} and ${titles.at(-1)}`;

/** Lowercase type names for batch labels, from the summary's labels. */
export function typeNames(summary: OntologySummaryResponse | null): TypeNames {
  return new Map(
    (summary?.types ?? []).map((type) => {
      const label = type.label || humanize(type.name);
      const singular = label.toLowerCase();

      return [
        type.name,
        {
          singular,
          plural: (type.pluralLabel || `${singular}s`).toLowerCase(),
          label: label.charAt(0).toUpperCase() + label.slice(1),
        },
      ] as const;
    }),
  );
}

const humanize = (name: string) => name.replace(/([a-z0-9])([A-Z])/g, "$1 $2");

/** Notes changed after the reader's marker, and the rest. Undated notes count as earlier. */
export function splitAtMarker(notes: readonly RecentNote[], marker: number | null) {
  const before: RecentNote[] = [];

  if (marker === null) return { after: [...notes], before };

  return {
    after: notes.filter((note) => note.updatedAt !== null && note.updatedAt > marker),
    before: notes.filter((note) => note.updatedAt === null || note.updatedAt <= marker),
  };
}

/** The newest change a read showed, or the marker when nothing newer was shown: where Mark caught up may move it. */
export function latestChange(notes: readonly RecentNote[], marker: number | null): number | null {
  return notes.reduce<number | null>(
    (latest, note) =>
      note.updatedAt !== null && (latest === null || note.updatedAt > latest)
        ? note.updatedAt
        : latest,
    marker,
  );
}

/** "Dec 7", with the year when it is not this year. */
export function shortDate(time: number, now: number): string {
  const date = new Date(time);
  const format: Intl.DateTimeFormatOptions = { month: "short", day: "numeric" };

  if (date.getFullYear() !== new Date(now).getFullYear()) format.year = "numeric";

  return date.toLocaleDateString(undefined, format);
}

export const fmt = (count: number) => count.toLocaleString();

export const plural = (count: number, one: string, many = `${one}s`) =>
  `${fmt(count)} ${count === 1 ? one : many}`;

const FRONTMATTER = /^---\r?\n[\s\S]*?\r?\n---\r?\n?/;

const HEADING = /^(#{1,6})\s+(.*?)\s*#*\s*$/;

/** Markdown inline text as plain words: links keep their text, emphasis and code marks go. */
export function inlineText(markdown: string): string {
  return markdown
    .replace(/!\[[^\]]*\]\([^)]*\)/g, "")
    .replace(/\[([^\]]+)\]\([^)]*\)/g, "$1")
    .replace(/\[\[([^\]|]+)\|([^\]]+)\]\]/g, "$2")
    .replace(/\[\[([^\]]+)\]\]/g, (_, target: string) => target.split("/").at(-1) ?? target)
    .replace(/<[^>]+>/g, "")
    .replace(/(\*\*|__|\*|_|`)(.+?)\1/g, "$2")
    .replace(/\s+/g, " ")
    .trim();
}

const SENTENCE_MAX = 220;

/** The first sentence of a paragraph, cut at a word when a run-on sentence goes long. */
export function firstSentence(text: string): string {
  const match = /^.+?[.!?](?=\s+[A-Z0-9"“(]|$)/.exec(text);
  const sentence = (match ? match[0] : text).trim();

  return sentence.length <= SENTENCE_MAX
    ? sentence
    : `${sentence.slice(0, SENTENCE_MAX).replace(/\s+\S*$/, "")}…`;
}

type Block =
  | { kind: "heading"; depth: number; text: string }
  | { kind: "prose" | "list" | "other"; text: string };

function blocks(markdown: string): Block[] {
  const out: Block[] = [];
  let fence = false;
  let paragraph: string[] = [];

  const flush = () => {
    if (!paragraph.length) return;
    const text = paragraph.join("\n");
    const head = text.trimStart();

    out.push({
      kind: /^([-*+]|\d+[.)])\s/.test(head)
        ? "list"
        : /^(<|>|\||!\[|\[!|\$\$|:::)/.test(head)
          ? "other"
          : "prose",
      text,
    });
    paragraph = [];
  };

  for (const line of markdown.replace(FRONTMATTER, "").split(/\r?\n/)) {
    if (/^\s*(```|~~~)/.test(line)) {
      flush();
      fence = !fence;
      continue;
    }

    if (fence) continue;
    const heading = HEADING.exec(line);

    if (heading) {
      flush();
      out.push({ kind: "heading", depth: heading[1].length, text: inlineText(heading[2]) });
    } else if (line.trim() === "") flush();
    else paragraph.push(line);
  }

  flush();

  return out;
}

/** A note's own first heading, for a guide whose file is only named README. */
export const noteHeading = (markdown: string): string | null =>
  blocks(markdown).find((block) => block.kind === "heading" && block.depth === 1)?.text ?? null;

/** How much of a note the leaf draws; the note's own page has the rest. */
const TEXT_LIMIT = 9000;

/** An authored field on its own line, such as `- status:: ready`. */
const FIELD_LINE = /^(\s*(?:[-*+]\s+)?)\*{0,2}([A-Za-z][\w -]*?)\*{0,2}::\s*(.*)$/;

/**
 * A note's text for the leaf: without its frontmatter, the title the leaf
 * already shows, block ids and markup only the reader page resolves, and cut
 * between paragraphs when it is long.
 */
export function noteText(markdown: string) {
  const lines: string[] = [];
  let fence = false;
  let titled = false;
  let length = 0;
  let cut = false;

  for (const line of markdown.replace(FRONTMATTER, "").split(/\r?\n/)) {
    if (length > TEXT_LIMIT && !fence && line.trim() === "") {
      cut = true;
      break;
    }

    if (/^\s*(```|~~~)/.test(line)) fence = !fence;
    else if (!fence) {
      if (!titled && /^#\s/.test(line)) {
        titled = true;
        continue;
      }

      const field = FIELD_LINE.exec(line);

      if (field) {
        const [, lead, name, value] = field;

        // An id is for links; the reader page draws it, the leaf's text does not need it.
        if (value && !value.startsWith("^")) lines.push(`${lead}**${fieldLabel(name)}** ${value}`);
        continue;
      }
    }

    const shown = fence ? line : line.replace(/\s+\^[\w-]+\s*$/, "");

    lines.push(shown);
    length += shown.length + 1;
  }

  return { text: lines.join("\n").trim(), cut };
}

const fieldLabel = (name: string) =>
  name.charAt(0).toUpperCase() +
  name
    .slice(1)
    .replace(/([a-z0-9])([A-Z])/g, "$1 $2")
    .replace(/[-_]/g, " ")
    .toLowerCase();

/** A note-role type that names the vault's areas or topics, if one has at least two notes. */
const AREA_NAMES = /^(areas?|topics?|themes?|domains?|subjects?|categor(y|ies)|regions?|spaces?)$/i;

export function areaType(summary: OntologySummaryResponse | null): OntologyTypeSummary | null {
  return (
    (summary?.types ?? [])
      .filter((type) => type.role !== "embedded" && type.count >= 2)
      .find((type) => AREA_NAMES.test(type.name) || AREA_NAMES.test(type.label ?? "")) ?? null
  );
}

/** An area record as the map shows it. */
export type AreaNode = {
  path: string;
  title: string;
  description: string | null;
  parent: string | null;
  children: AreaNode[];
};

export type AreaRecord = { path: string; title: string; frontmatter?: JsonValue; content?: string };

const PARENT_KEYS = ["parent", "broader", "partof", "part_of", "within"];

const DESCRIPTION_KEYS = ["description", "summary", "abstract", "headline"];

/**
 * Builds the area hierarchy from area records: a record's parent is the
 * same-type record its frontmatter parent link names. A record whose parent
 * is missing, or whose parent links lead back to it, is a top-level area, so
 * every record appears once. Top-level areas with subareas come first, then
 * by title.
 */
export function areaTree(records: readonly AreaRecord[]): AreaNode[] {
  const byKey = new Map<string, AreaNode>();

  const nodes = records.map((record) => {
    const front = isJsonObject(record.frontmatter) ? record.frontmatter : {};
    const parent = frontField(front, PARENT_KEYS);
    const parentLink = Array.isArray(parent) ? parent[0] : parent;
    const title = record.title || record.path;

    const node: AreaNode = {
      path: record.path,
      title,
      description: noteDescription(record.frontmatter, record.content, title),
      parent: isString(parentLink) ? linkKey(parentLink) : null,
      children: [],
    };

    byKey.set(linkKey(record.path), node);
    byKey.set(linkKey(record.path.split("/").at(-1) ?? record.path), node);

    return node;
  });

  const parents = new Map<AreaNode, AreaNode>();

  for (const node of nodes) {
    const parent = node.parent ? byKey.get(node.parent) : undefined;

    if (parent && parent !== node) parents.set(node, parent);
  }

  // Break each parent cycle at the first of its records, which becomes top-level.
  for (const node of nodes) {
    const seen = new Set([node]);

    for (let up = parents.get(node); up; up = parents.get(up)) {
      if (seen.has(up)) {
        parents.delete(node);
        break;
      }

      seen.add(up);
    }
  }

  const top: AreaNode[] = [];

  for (const node of nodes) {
    const parent = parents.get(node);

    if (parent) parent.children.push(node);
    else top.push(node);
  }

  const byTitle = (a: AreaNode, b: AreaNode) => a.title.localeCompare(b.title);

  for (const node of nodes) node.children.sort(byTitle);

  return top.sort((a, b) => b.children.length - a.children.length || byTitle(a, b));
}

const frontField = (front: Record<string, JsonValue>, keys: readonly string[]) =>
  Object.entries(front).find(([key]) => keys.includes(key.toLowerCase()))?.[1];

/**
 * What a note says about itself: an authored description field, else the
 * first sentence of its body. A field that only repeats the title says nothing.
 */
export function noteDescription(
  frontmatter: JsonValue | undefined,
  content: string | undefined,
  title: string,
): string | null {
  const front = isJsonObject(frontmatter) ? frontmatter : {};
  const same = (text: string) => text.trim().toLowerCase() === title.trim().toLowerCase();

  for (const key of DESCRIPTION_KEYS) {
    const value = frontField(front, [key]);

    if (isString(value) && value.trim() && !same(value)) return value.trim();
  }

  const lead = content ? leadSentence(content) : null;

  return lead && !same(lead) ? lead : null;
}

/** A wikilink or path as a lookup key: no brackets, alias, heading, or extension. */
function linkKey(link: string) {
  return link
    .replace(/^\[\[|\]\]$/g, "")
    .split("|")[0]
    .split("#")[0]
    .replace(/\.md$/i, "")
    .trim()
    .toLowerCase();
}

function leadSentence(markdown: string) {
  const prose = blocks(markdown).find((block) => block.kind === "prose");

  return prose ? firstSentence(inlineText(prose.text)) : null;
}

/** "57 sources, 1,241 assertions and 50 concepts": a group's largest note types. */
export function typePhrase(members: readonly ExploreMember[], names: TypeNames, limit = 3): string {
  return titleList(
    members
      .slice(0, limit)
      .map((member) => typeCount(member.count, member.name, names, member.label.toLowerCase())),
  );
}

/** "1 plan", "12 plans": a count of one type's notes in its own words. */
export function typeCount(count: number, type: string, names: TypeNames, fallback = type): string {
  const name = names.get(type);

  return `${count.toLocaleString()} ${(count === 1 ? name?.singular : name?.plural) ?? fallback}`;
}

/**
 * Folders by name, or by their newest note among the recent notes Home holds.
 * A folder with no note in that window sorts after the rest, by name: its
 * latest change is older than the window, not unknown to the vault.
 */
export function sortFolders(
  folders: readonly FolderEntry[],
  latest: ReadonlyMap<string, RecentNote>,
  byLatest: boolean,
): FolderEntry[] {
  if (!byLatest) return [...folders];

  const time = (entry: FolderEntry) =>
    latest.get(entry.folder === "/" ? "" : entry.folder)?.updatedAt ?? null;

  return [...folders].sort((a, b) => {
    const left = time(a);
    const right = time(b);

    if (left === null || right === null) return left === right ? 0 : left === null ? 1 : -1;

    return right - left;
  });
}

/** Each folder's newest note among the recent notes Home holds. */
export function latestByFolder(notes: readonly RecentNote[]): Map<string, RecentNote> {
  const latest = new Map<string, RecentNote>();

  for (const note of notes) if (!latest.has(note.folder)) latest.set(note.folder, note);

  return latest;
}
