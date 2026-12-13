import { isJsonObject, isString, type JsonValue } from "../api/parse";
import type {
  OntologyNoteListItem,
  OntologySummaryResponse,
  OntologyTypeSummary,
  ScopeFolderCounts,
  TreeEntry,
  ViewCatalogEntry,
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
      left.folder === "/" ? 1 : right.folder === "/" ? -1 : left.folder.localeCompare(right.folder),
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

/** Recent notes with the readable titles the index resolved, where the list only had a file name. */
export function withTitles(
  notes: readonly RecentNote[],
  titles: ReadonlyMap<string, { title: string }>,
): RecentNote[] {
  return notes.map((note) => {
    const title = titles.get(note.path)?.title;

    return title && title !== note.title ? { ...note, title } : note;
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

/** Recent changes of one kind on one day, as Home's Recently changed lists them. */
export type RecentBatch = {
  key: string;
  /** "6 neighborhoods", or the note's own title for a batch of one. */
  label: string;
  /** "Including A and B", the titles it holds, or the one note's type or folder. */
  detail: string;
  notes: RecentNote[];
  newest: number | null;
};

const localDay = (time: number | null) => {
  if (time === null) return "undated";
  const day = new Date(time);

  return `${day.getFullYear()}-${day.getMonth()}-${day.getDate()}`;
};

const titleList = (titles: readonly string[]) =>
  titles.length <= 1 ? (titles[0] ?? "") : `${titles.slice(0, -1).join(", ")} and ${titles.at(-1)}`;

/**
 * Groups newest-first notes by local day and then by note type (or top-level
 * folder for untyped notes), in order of each group's newest change. Batches
 * never claim a cause: they only say what changed together.
 */
export function recentBatches(notes: readonly RecentNote[], names: TypeNames): RecentBatch[] {
  const batches = new Map<string, RecentNote[]>();

  for (const note of notes) {
    const key = `${localDay(note.updatedAt)}|${note.type ? `type:${note.type}` : `folder:${note.folder}`}`;
    const batch = batches.get(key);

    if (batch) batch.push(note);
    else batches.set(key, [note]);
  }

  return [...batches].map(([key, members]) => {
    const [first] = members;
    const kind = first.type ? names.get(first.type) : null;
    const place = first.folder || "the vault root";

    if (members.length === 1)
      return {
        key,
        label: first.title,
        detail: kind?.singular ?? (first.folder || "Vault root"),
        notes: members,
        newest: first.updatedAt,
      };

    const titles = members.map((note) => note.title);

    return {
      key,
      label: kind ? `${members.length} ${kind.plural}` : `${members.length} notes in ${place}`,
      detail: titles.length <= 3 ? titleList(titles) : `Including ${titleList(titles.slice(0, 2))}`,
      notes: members,
      newest: first.updatedAt,
    };
  });
}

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

/** A short age for a batch: "now", "12m", "5h", "4d", else a date. */
export function shortAge(time: number | null, now: number): string {
  if (time === null) return "";
  const minutes = Math.max(0, Math.floor((now - time) / 60_000));

  if (minutes < 1) return "now";

  if (minutes < 60) return `${minutes}m`;
  const hours = Math.round(minutes / 60);

  if (hours < 24) return `${hours}h`;
  const days = Math.round(hours / 24);

  return days < 7 ? `${days}d` : shortDate(time, now);
}

/** "Dec 7", with the year when it is not this year. */
export function shortDate(time: number, now: number): string {
  const date = new Date(time);
  const format: Intl.DateTimeFormatOptions = { month: "short", day: "numeric" };

  if (date.getFullYear() !== new Date(now).getFullYear()) format.year = "numeric";

  return date.toLocaleDateString(undefined, format);
}

/**
 * A question an introduction note offers, and where it leads: a note path (as
 * written, so a short wiki link still needs resolving) and an optional heading.
 */
export type IntroQuestion = {
  text: string;
  detail: string | null;
  path: string;
  fragment: string | null;
  /** The link target as written in the note, for the server's resolution; null for a heading in the note itself. */
  link: string | null;
  wiki: boolean;
};

/** Where a question opens: its note, at its heading when it names one. */
export const questionTarget = (question: Pick<IntroQuestion, "path" | "fragment">) =>
  question.fragment ? `${question.path}#${question.fragment}` : question.path;

/** A link in a note as the server resolved it: the target as written and the note it reaches, if any. */
export type ResolvedLink = { text?: string; resolvedNotePath?: string };

/**
 * Points each question at the note the server resolved its link to, the same
 * resolution the note's own reader uses, and drops questions whose link
 * reaches no note. A vault without a schema opens whole notes only, so its
 * questions lose their headings rather than open an error.
 */
export function resolveQuestions(
  questions: readonly IntroQuestion[],
  links: readonly ResolvedLink[] | undefined,
  wholeNotesOnly: boolean,
): IntroQuestion[] {
  const resolved = new Map((links ?? []).map((link) => [link.text, link.resolvedNotePath ?? null]));

  return questions.flatMap((question) => {
    const known = question.link === null ? question.path : resolved.get(question.link);
    // A relative Markdown path is already a vault path; a short wiki link needs the server.
    const path = known === undefined ? (question.wiki ? null : question.path) : known;

    return path ? [{ ...question, path, fragment: wholeNotesOnly ? null : question.fragment }] : [];
  });
}

/** What Home shows from an introduction note: its heading, a lead paragraph, and its questions. */
export type IntroContent = {
  heading: string | null;
  summary: string | null;
  questions: IntroQuestion[];
};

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

const LEAD_MIN = 120;

/**
 * Reads an introduction note: its first heading, its first prose paragraph
 * (with the next one when the first is a short tagline), and the questions it
 * offers as headings or as links in a list. Nothing is generated.
 */
export function introContent(markdown: string, path: string): IntroContent {
  const parsed = blocks(markdown);

  const heading =
    parsed.find((block) => block.kind === "heading" && block.depth === 1)?.text ?? null;

  const prose = parsed
    .filter((block) => block.kind === "prose")
    .map((block) => inlineText(block.text));

  const lead = prose[0] ?? null;

  const summary = lead && lead.length < LEAD_MIN && prose[1] ? `${lead} ${prose[1]}` : lead;

  const questions: IntroQuestion[] = [];

  parsed.forEach((block, index) => {
    if (block.kind === "heading" && block.depth > 1 && block.text.endsWith("?")) {
      const next = parsed[index + 1];

      questions.push({
        text: block.text,
        detail: next?.kind === "prose" ? firstSentence(inlineText(next.text)) : null,
        path,
        fragment: block.text,
        link: null,
        wiki: false,
      });
    }

    if (block.kind === "list")
      for (const item of block.text.split(/\n(?=\s*(?:[-*+]|\d+[.)])\s)/)) {
        const link =
          /^\s*(?:[-*+]|\d+[.)])\s+\[([^\]]+\?)\]\(([^)\s]+)\)\s*(?:[-–—:]\s*)?(.*)$/s.exec(item);

        const wiki =
          /^\s*(?:[-*+]|\d+[.)])\s+\[\[([^\]|]+)\|([^\]]+\?)\]\]\s*(?:[-–—:]\s*)?(.*)$/s.exec(item);

        const external = link && /^[a-z][a-z0-9+.-]*:/i.test(link[2]);
        const raw = link ? (external ? null : link[2]) : (wiki?.[1] ?? null);
        const text = link?.[1] ?? wiki?.[2];

        if (raw === null || !text) continue;
        const hash = raw.indexOf("#");
        const file = hash === -1 ? raw : raw.slice(0, hash);
        const fragment = hash === -1 ? null : decodeURIComponentSafe(raw.slice(hash + 1)) || null;
        // A fragment-only link points into the introduction itself.
        const target = file === "" ? path : link ? resolveRelative(path, file) : file.trim();

        if (target)
          questions.push({
            text: inlineText(text),
            detail: inlineText(link?.[3] ?? wiki?.[3] ?? "") || null,
            path: target,
            fragment,
            link: file === "" ? null : raw,
            wiki: !link,
          });
      }
  });

  return { heading, summary, questions };
}

/** A Markdown link target relative to the note that holds it, as a vault path. */
function resolveRelative(from: string, target: string): string {
  const decoded = decodeURIComponentSafe(target);

  if (decoded.startsWith("/")) return decoded.slice(1);
  const parts = from.split("/").slice(0, -1);

  for (const part of decoded.split("/")) {
    if (part === "..") parts.pop();
    else if (part !== ".") parts.push(part);
  }

  return parts.join("/");
}

function decodeURIComponentSafe(value: string) {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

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

/** A sidebar section of standalone views outside every display group, such as custom boards. */
export type ViewSection = { name: string; views: { id: string; name: string }[] };

export function viewSections(
  views: readonly Pick<ViewCatalogEntry, "id" | "name" | "mount">[] | undefined,
  groups: ReadonlySet<string>,
): ViewSection[] {
  const sections = new Map<
    string,
    { order: number; views: { id: string; name: string; order: number }[] }
  >();

  for (const view of views ?? []) {
    const { kind, group, hidden, order = 0 } = view.mount;

    if (kind !== "standalone" || !group || hidden || groups.has(group)) continue;
    const section = sections.get(group) ?? { order, views: [] };

    section.order = Math.min(section.order, order);
    section.views.push({ id: view.id, name: view.name, order });
    sections.set(group, section);
  }

  return [...sections]
    .sort(([, a], [, b]) => a.order - b.order)
    .map(([name, section]) => ({
      name,
      views: section.views
        .sort((a, b) => a.order - b.order)
        .map(({ id, name: label }) => ({ id, name: label })),
    }));
}
