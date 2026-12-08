// Follow-ups (`KbClaim(kind: follow-up)`): who owes what, by when, from which meeting. One read
// shapes the records; everything about time (overdue, due today, this week) is computed here from
// today's local date and never stored. Pure: no React, no kit.

export type Ref = { notePath?: string; kind?: string; fragment?: string | null; nodeId?: string | null; typeName?: string | null };
type Org = { kbId?: string | null; name?: string | null; tags?: string[] | null };
type RawOwner = Org & { subkind?: string | null; ref?: Ref | null; organization?: Org | null };
type RawEndpoint = {
  kbId?: string | null;
  __typename?: string;
  headline?: string | null;
  name?: string | null;
  kind?: string | null;
  subkind?: string | null;
  status?: string | null;
  ref?: Ref | null;
  provenanceSource?: string | null;
  provenanceLocator?: string | null;
  passageLocator?: string | null;
  provenanceSpeaker?: string | null;
};
export type RawFollowUp = {
  ref?: Ref | null;
  kbId?: string | null;
  headline?: string | null;
  statement?: string | null;
  status?: string | null;
  due?: string | null;
  when?: string | null;
  closedOn?: string | null;
  ticket?: string | null;
  legacyIds?: string[] | null;
  validFrom?: string | null;
  products?: string[] | null;
  provenanceSource?: string | null;
  passageLocator?: string | null;
  provenanceSpeaker?: string | null;
  provenanceSpeakerRole?: string | null;
  evidenceIds?: string[] | null;
  owner?: RawOwner[] | null;
  subjects?: RawEndpoint[] | null;
};
/** `sourcePaths` are the raw transcripts under `sources/_raw/` the note files, which a claim can cite directly. */
export type RawSource = { kbId?: string | null; title?: string | null; recordedDate?: string | null; path: string; sourcePaths?: string[] | null; ref?: Ref | null };
export type FollowUpsRead = {
  followUps: RawFollowUp[];
  closings: { kbId?: string | null; headline?: string | null; objectIds?: string[] | null; subjects?: RawEndpoint[] | null }[];
  source: RawSource[];
};

/** `home` marks an owner whose organization is the vault's own (its org item is tagged `home`). */
export type Owner = { id: string; name: string; ref?: Ref; orgId: string; orgName: string; home: boolean };
export type Linked = { id: string; title: string; kind: string; ref?: Ref };
/** A passage that shows the follow-up done: the record citing it and where. */
export type Closing = Linked & { source?: string; locator?: string; speaker?: string; meeting?: Meeting };
export type Meeting = { id: string; title: string; date?: string; path: string; ref?: Ref };
export type Bucket = "overdue" | "today" | "week" | "later" | "undated";

export type FollowUp = {
  id: string;
  ref?: Ref;
  headline: string;
  statement?: string;
  status: "open" | "done" | "dropped";
  due?: string;
  when?: string;
  closedOn?: string;
  ticket?: string;
  legacyIds: string[];
  promisedOn?: string;
  products: string[];
  locator?: string;
  speaker?: string;
  speakerRole?: string;
  provenanceSource?: string;
  meeting?: Meeting;
  owners: Owner[];
  advances: Linked[];
  closings: Closing[];
};

const NO_ORG = { id: "", name: "No organization" };
const str = (v: unknown) => (typeof v === "string" && v.trim() ? v.trim() : undefined);
/** A record under `products/<slug>/model/` belongs to that product whatever its `products` say. */
const pathProduct = (path?: string) => (path ? /^products\/([^/]+)\/model\//.exec(path)?.[1] : undefined);
const stem = (path: string) => path.split("/").pop()!.replace(/\.md$/i, "");

/** Today's date where the reader is, as YYYY-MM-DD. */
export function localToday(now = new Date()): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${now.getFullYear()}-${p(now.getMonth() + 1)}-${p(now.getDate())}`;
}

const parse = (iso: string) => {
  const [y, m, d] = iso.split("-").map(Number);
  return new Date(y, m - 1, d);
};
const addDays = (iso: string, n: number) => {
  const d = parse(iso);
  d.setDate(d.getDate() + n);
  return localToday(d);
};
/** Whole days from `a` to `b`. */
const daysBetween = (a: string, b: string) => Math.round((parse(b).getTime() - parse(a).getTime()) / 86_400_000);
/** The Friday of `iso`'s work week, or the next one when `iso` falls on a weekend. */
const workWeekEnd = (iso: string) => {
  const day = parse(iso).getDay();
  return addDays(iso, day === 6 ? 6 : day === 0 ? 5 : 5 - day);
};

/** The date a follow-up is owed by: its due date, or one its `when` implies from the day it was
 * promised ("today" that day, "this week" that Friday). `inferred` marks the second kind. */
export function owedBy(f: Pick<FollowUp, "due" | "when" | "promisedOn">): { date?: string; inferred: boolean } {
  if (f.due) return { date: f.due, inferred: false };
  if (f.promisedOn && f.when === "today") return { date: f.promisedOn, inferred: true };
  if (f.promisedOn && f.when === "this-week") return { date: workWeekEnd(f.promisedOn), inferred: true };
  return { inferred: false };
}

/** Where an open follow-up falls today. "This week" ends on the work week's Friday, the same day
 * a "this week" promise is owed by. A timeframe with no date (next meeting, this iteration) counts
 * as later; "unspecified" or nothing is undated. */
export function bucketOf(f: FollowUp, today: string): Bucket {
  const { date } = owedBy(f);
  if (!date) return f.when === "next-meeting" || f.when === "this-iteration" ? "later" : "undated";
  if (date < today) return "overdue";
  if (date === today) return "today";
  return date <= workWeekEnd(today) ? "week" : "later";
}

/** In the order they show. Undated promises come before Later: nobody is tracking them, so they
 * are the ones to chase, while a later one has a date or meeting that will bring it up. */
export const BUCKETS: { id: Bucket; label: string; caption: string }[] = [
  { id: "overdue", label: "Overdue", caption: "Past the date promised and not closed by any source." },
  { id: "today", label: "Due today", caption: "" },
  { id: "week", label: "This week", caption: "Owed by Friday." },
  { id: "undated", label: "No date", caption: "Promised without a date or timeframe, oldest first." },
  { id: "later", label: "Later", caption: "Owed after Friday, by the next meeting, or this iteration." },
];

export const isOpen = (f: FollowUp) => f.status === "open";

const MONTH_DAY: Intl.DateTimeFormatOptions = { month: "short", day: "numeric" };
export const shortDay = (iso?: string) => (iso ? parse(iso).toLocaleDateString("en-US", MONTH_DAY) : "");
const weekday = (iso: string) => parse(iso).toLocaleDateString("en-US", { weekday: "short" });

const WHEN_WORDS: Record<string, string> = {
  today: "Today",
  "this-week": "This week",
  "next-meeting": "By the next meeting",
  "this-iteration": "This iteration",
};

const ago = (days: number) => (days <= 0 ? "today" : days === 1 ? "yesterday" : `${days} days ago`);

/** When a follow-up is owed, in words for today: "Due Dec 7 · 1 day late", "Due Wed, Dec 9". A
 * date inferred from "today" or "this week" reads "Promised for", so a guess is not shown as a
 * deadline. An undated one says how long ago it was promised. */
export function owedLabel(f: FollowUp, today: string): { text: string; risk: boolean } {
  if (f.status === "done") return { text: `Done ${shortDay(f.closedOn)}`.trim(), risk: false };
  if (f.status === "dropped") return { text: `Dropped ${shortDay(f.closedOn)}`.trim(), risk: false };
  const { date, inferred } = owedBy(f);
  if (!date) {
    if (f.when && WHEN_WORDS[f.when]) return { text: WHEN_WORDS[f.when], risk: false };
    return { text: f.promisedOn ? `Promised ${ago(daysBetween(f.promisedOn, today))}, no date` : "No date", risk: false };
  }
  const due = inferred ? "Promised for" : "Due";
  if (date < today) {
    const late = daysBetween(date, today);
    return { text: `${due} ${shortDay(date)} · ${late} day${late === 1 ? "" : "s"} late`, risk: true };
  }
  if (date === today) return { text: `${due} today`, risk: false };
  return { text: `${due} ${weekday(date)}, ${shortDay(date)}`, risk: false };
}

/** An organization's short name: the abbreviation its name ends with in parentheses, else the name. */
export const orgShort = (name: string) => /\(([^)]+)\)\s*$/.exec(name)?.[1] ?? name;

/** The tag that marks the vault's own organization item. What others owe the home organization
 * sorts ahead of what it owes. */
export const HOME_TAG = "home";
/** True when someone outside the home organization owes it. */
export const owedToUs = (f: Pick<FollowUp, "owners">) => f.owners.some((o) => !o.home);

/** A meeting note's title without the date its file name repeats: "Weekly Check-in". */
export const meetingName = (m: Meeting) => m.title.replace(/\s+\d{4}-\d{2}-\d{2}$/, "");

const KIND_LABELS: Record<string, string> = { question: "Question", tension: "Risk", decision: "Decision" };
const endpointKind = (e: RawEndpoint) => {
  const kind = (e.kind ?? "").toLowerCase();
  if (kind === "tension" && e.subkind && e.subkind !== "risk") return e.subkind[0].toUpperCase() + e.subkind.slice(1);
  return KIND_LABELS[kind] ?? (kind ? kind[0].toUpperCase() + kind.slice(1) : "Record");
};
const linked = (e: RawEndpoint): Linked => ({
  id: str(e.kbId) ?? e.ref?.notePath ?? "",
  title: str(e.headline) ?? str(e.name) ?? str(e.kbId) ?? "Untitled",
  kind: endpointKind(e),
  ref: e.ref ?? undefined,
});

/** The read as follow-ups: owners with their organization, the meeting each came from, the
 * records it advances, and the passages that close it. */
export function shapeFollowUps(read: FollowUpsRead): FollowUp[] {
  const sources = new Map<string, RawSource>();
  for (const s of read.source) {
    for (const key of [str(s.kbId), s.path, stem(s.path), ...(s.sourcePaths ?? [])]) if (key && !sources.has(key)) sources.set(key, s);
  }
  const meeting = (raw?: string | null): Meeting | undefined => {
    const s = raw ? (sources.get(raw.trim()) ?? sources.get(stem(raw.trim()))) : undefined;
    return s && { id: str(s.kbId) ?? s.path, title: str(s.title) ?? stem(s.path), date: /^\d{4}-\d{2}-\d{2}/.exec(s.recordedDate ?? "")?.[0], path: s.path, ref: s.ref ?? undefined };
  };
  const closings = new Map<string, Closing[]>();
  for (const rel of read.closings) {
    for (const target of rel.objectIds ?? []) {
      const found = (rel.subjects ?? []).map((e) => ({
        ...linked(e),
        source: str(e.provenanceSource),
        locator: str(e.provenanceLocator) ?? str(e.passageLocator),
        speaker: str(e.provenanceSpeaker),
        meeting: meeting(e.provenanceSource),
      }));
      closings.set(target, [...(closings.get(target) ?? []), ...found]);
    }
  }
  return read.followUps.map((r) => {
    const id = str(r.kbId) ?? "";
    const status = r.status === "done" || r.status === "dropped" ? r.status : "open";
    return {
      id,
      ref: r.ref ?? undefined,
      headline: str(r.headline) ?? id,
      statement: str(r.statement),
      status,
      due: str(r.due),
      when: str(r.when),
      closedOn: str(r.closedOn),
      ticket: str(r.ticket),
      legacyIds: (r.legacyIds ?? []).filter(Boolean),
      promisedOn: str(r.validFrom),
      products: pathProduct(r.ref?.notePath) ? [pathProduct(r.ref?.notePath)!] : (r.products ?? []),
      locator: str(r.passageLocator),
      speaker: str(r.provenanceSpeaker),
      speakerRole: str(r.provenanceSpeakerRole),
      provenanceSource: str(r.provenanceSource),
      meeting: meeting(r.provenanceSource),
      owners: (r.owner ?? []).map((o) => {
        // An organization that owns a follow-up itself is its own organization.
        const org = o.organization ?? (o.subkind === "org" ? o : undefined);
        return {
          id: str(o.kbId) ?? "",
          name: str(o.name) ?? str(o.kbId) ?? "Unnamed",
          ref: o.ref ?? undefined,
          orgId: str(org?.kbId) ?? NO_ORG.id,
          orgName: str(org?.name) ?? NO_ORG.name,
          home: (org?.tags ?? []).includes(HOME_TAG),
        };
      }),
      advances: (r.subjects ?? []).map(linked),
      closings: closings.get(id) ?? [],
    } satisfies FollowUp;
  });
}

/** Open first by when they are owed (overdue first), then closed, newest closing first. Within a
 * group of open ones, what others owe the home organization comes before what it owes. */
export function byOwed(today: string) {
  const rank = (f: FollowUp) => (isOpen(f) ? BUCKETS.findIndex((b) => b.id === bucketOf(f, today)) : 9);
  return (a: FollowUp, b: FollowUp) =>
    rank(a) - rank(b) ||
    (isOpen(a) ? Number(owedToUs(b)) - Number(owedToUs(a)) : 0) ||
    (isOpen(a)
      ? (owedBy(a).date ?? "9").localeCompare(owedBy(b).date ?? "9")
      : (b.closedOn ?? "").localeCompare(a.closedOn ?? "")) ||
    (a.promisedOn ?? "").localeCompare(b.promisedOn ?? "") ||
    a.headline.localeCompare(b.headline);
}

export type Side = { id: string; name: string; home: boolean; owners: { owner: Owner; open: number }[]; open: number; overdue: number; week: number };

/** Owners grouped by organization, each with its open follow-ups counted; other organizations
 * first (what to chase), then by most open, the home organization last. A follow-up shared across organizations
 * counts on each side. */
export function sidesOf(list: FollowUp[], today: string): Side[] {
  const sides = new Map<string, Side>();
  for (const f of list) {
    const open = isOpen(f);
    const b = open ? bucketOf(f, today) : undefined;
    const seen = new Set<string>();
    for (const o of f.owners) {
      const side = sides.get(o.orgId) ?? { id: o.orgId, name: o.orgName, home: o.home, owners: [], open: 0, overdue: 0, week: 0 };
      sides.set(o.orgId, side);
      let row = side.owners.find((x) => x.owner.id === o.id);
      if (!row) side.owners.push((row = { owner: o, open: 0 }));
      if (open) row.open++;
      if (!open || seen.has(o.orgId)) continue;
      seen.add(o.orgId);
      side.open++;
      if (b === "overdue") side.overdue++;
      if (b === "today" || b === "week") side.week++;
    }
  }
  for (const s of sides.values()) s.owners.sort((a, b) => b.open - a.open || a.owner.name.localeCompare(b.owner.name));
  return [...sides.values()].sort((a, b) => Number(a.home) - Number(b.home) || b.open - a.open || a.name.localeCompare(b.name));
}
