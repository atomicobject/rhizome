// Boards (SPEC-0145 US7), the pure part: where the reader is, what the board there holds, and
// the lens maths. A board path is a list of steps; resolving it against the outline gives the
// board, its breadcrumb, and cards that fit one screen. Kit-free so `node --test` imports it.
import type {
  AreaStats,
  AreaVM,
  ConceptVM,
  Counts,
  FindingVM,
  VaultOutline,
} from "../vault/model.ts";
import { KIND_GROUPS, NO_KIND, cmp, groupOf, type GroupId } from "../lib/kinds.ts";

/** Cards one screen holds. Past it a list folds into group cards that open as sub-boards. */
export const MAX_CARDS = 24;

/** Claims a concept board lists before it folds them into one group card per kind. */
export const CLAIM_SCREEN = 24;

// ---------- path

type List = "areas" | "concepts";

/** Steps are `a:<area id>`, `c:<concept id>`, `g:<list>:<group key>`, `k:<claim kind>`, and `b:<ledger|sources>`. */
export const step = {
  area: (id: string) => `a:${id}`,
  concept: (id: string) => `c:${id}`,
  group: (list: List, key: string) => `g:${list}:${key}`,
  kind: (kind: string) => `k:${kind}`,
  ledger: () => "b:ledger",
  sources: () => "b:sources",
};

// ponytail: ">" separates steps, so an id holding ">" cannot be deep-linked; ids are note paths.
const SEP = ">";

export const splitPath = (path: string) => (path ? path.split(SEP) : []);

export const joinPath = (steps: string[]) => steps.join(SEP);

// ---------- boards

export type CardsView = {
  kind: "cards";
  /** The area this board belongs to: its own board, or the area a group was folded from. */
  area: AreaVM | null;
  /** Set on a group's sub-board. */
  group: string | null;
  areas: AreaVM[];
  concepts: ConceptVM[];
};

export type BoardView =
  | CardsView
  | { kind: "concept"; concept: ConceptVM }
  | { kind: "claims"; concept: ConceptVM; claimKind: string; count: number }
  | { kind: "ledger" }
  | { kind: "sources" };

export type Crumb = { label: string; path: string };

export type Board = { path: string; crumbs: Crumb[]; view: BoardView };

const byId = <T extends { id: string }>(a: T, b: T) => cmp(a.id, b.id);

/** Top-level areas: hand-pinned ones first, top to bottom then left to right, then by id. */
export function topAreas(outline: VaultOutline): AreaVM[] {
  const ids = new Set(outline.areas.map((a) => a.id));
  const pinned = (a: AreaVM) => (a.pin ? 0 : 1);

  return outline.areas
    .filter((a) => !a.parentId || !ids.has(a.parentId))
    .sort(
      (a, b) =>
        pinned(a) - pinned(b) ||
        (a.pin && b.pin ? a.pin.y - b.pin.y || a.pin.x - b.pin.x : 0) ||
        byId(a, b),
    );
}

/** The board a path leads to. Steps that do not resolve, and every step after them, are dropped. */
export function resolveBoard(outline: VaultOutline, path: string): Board {
  const areas = new Map(outline.areas.map((a) => [a.id, a]));
  const concepts = new Map(outline.concepts.map((c) => [c.id, c]));

  const pick = <T>(ids: string[], map: Map<string, T & { id: string }>) =>
    ids.flatMap((id) => map.get(id) ?? []).sort(byId);

  const areaBoard = (area: AreaVM): CardsView => ({
    kind: "cards",
    area,
    group: null,
    areas: pick(area.childIds, areas),
    concepts: pick(area.conceptIds, concepts),
  });

  let view: BoardView = {
    kind: "cards",
    area: null,
    group: null,
    areas: topAreas(outline),
    concepts: [],
  };

  const steps: string[] = [];
  const crumbs: Crumb[] = [{ label: "Areas", path: "" }];

  for (const s of splitPath(path)) {
    const next = enter(view, s);

    if (!next) break;
    view = next.view;
    steps.push(s);
    crumbs.push({ label: next.label, path: joinPath(steps) });
  }

  return { path: joinPath(steps), crumbs, view };

  function enter(from: BoardView, s: string): { view: BoardView; label: string } | null {
    const colon = s.indexOf(":");

    const t = s.slice(0, colon),
      rest = s.slice(colon + 1);

    if (t === "a") {
      const area = areas.get(rest);

      return area ? { view: areaBoard(area), label: area.title } : null;
    }

    if (t === "c") {
      const concept = concepts.get(rest);

      return concept ? { view: { kind: "concept", concept }, label: concept.title } : null;
    }

    if (t === "g" && from.kind === "cards") {
      const list = rest.slice(0, rest.indexOf(":"));
      const key = rest.slice(list.length + 1);
      const layout = cardLayout(from);

      if (list === "areas") {
        const g = layout.areas.groups.find((x) => x.key === key);

        return g
          ? { view: { ...from, group: g.label, areas: g.items, concepts: [] }, label: g.label }
          : null;
      }

      if (list === "concepts") {
        const g = layout.concepts.groups.find((x) => x.key === key);

        return g
          ? { view: { ...from, group: g.label, areas: [], concepts: g.items }, label: g.label }
          : null;
      }

      if (t === "b" && from.kind === "cards" && !from.area && !from.group) {
        if (rest === "ledger")
          return { view: { kind: "ledger" }, label: "What\u2019s decided, what\u2019s still open" };

        if (rest === "sources") return { view: { kind: "sources" }, label: "Where it came from" };

        return null;
      }

      return null;
    }

    if (t === "k" && from.kind === "concept") {
      const count = from.concept.byKind[rest] ?? 0;

      return count
        ? {
            view: { kind: "claims", concept: from.concept, claimKind: rest, count },
            label: kindLabel(rest),
          }
        : null;
    }

    if (t === "b" && from.kind === "cards" && !from.area && !from.group) {
      if (rest === "ledger")
        return { view: { kind: "ledger" }, label: "What\u2019s decided, what\u2019s still open" };

      if (rest === "sources") return { view: { kind: "sources" }, label: "Where it came from" };

      return null;
    }

    return null;
  }
}

// ---------- folding

export type Group<T> = { key: string; label: string; items: T[] };

/** A list as cards, or as group cards when it does not fit; exactly one is non-empty. */
export type Folded<T> = { items: T[]; groups: Group<T>[] };

type Keyer<T> = { name: string; of: (item: T) => { value: string; label: string } };

type Titled = { id: string; title: string };

/**
 * Items fit `max` cards, or fold into groups by the first keyer giving 2 to `max` groups.
 * Alphabetical ranges of at most one screen each are the last resort. A group's sub-board
 * folds again the same way, so any list stays within a screen at every level.
 */
export function fold<T extends Titled>(items: T[], keyers: Keyer<T>[], max: number): Folded<T> {
  if (items.length <= max) return { items, groups: [] };

  for (const k of keyers) {
    const groups = new Map<string, Group<T>>();

    for (const item of items) {
      const { value, label } = k.of(item);
      const key = `${k.name}:${value}`;
      const g = groups.get(key) ?? { key, label, items: [] };
      g.items.push(item);
      groups.set(key, g);
    }

    if (groups.size > 1 && groups.size <= max)
      return { items: [], groups: [...groups.values()].sort((a, b) => cmp(a.label, b.label)) };
  }

  const sorted = [...items].sort(
    (a, b) => cmp(a.title.toLowerCase(), b.title.toLowerCase()) || cmp(a.id, b.id),
  );

  const count = Math.min(max, Math.max(2, Math.ceil(sorted.length / MAX_CARDS)));
  const size = Math.ceil(sorted.length / count);
  const groups: Group<T>[] = [];

  for (let i = 0; i * size < sorted.length; i++) {
    const chunk = sorted.slice(i * size, (i + 1) * size);
    groups.push({
      key: `range:${i}`,
      label: `${chunk[0].title} to ${chunk[chunk.length - 1].title}`,
      items: chunk,
    });
  }

  return { items: [], groups };
}

/** The kind group most of a concept's claims fall in; ties go to the earlier group. */
export function dominantGroup(byKind: Counts): GroupId {
  const totals = new Map<GroupId, number>();

  for (const [kind, n] of Object.entries(byKind))
    totals.set(groupOf(kind), (totals.get(groupOf(kind)) ?? 0) + n);
  let best: GroupId = "other";

  for (const g of KIND_GROUPS) if ((totals.get(g.id) ?? 0) > (totals.get(best) ?? 0)) best = g.id;

  return best;
}

/** A board's cards within one screen: child areas first, the concepts in the room left. */
export function cardLayout(view: CardsView, max = MAX_CARDS) {
  const { areas, concepts, area } = view;

  if (areas.length + concepts.length <= max)
    return { areas: { items: areas, groups: [] }, concepts: { items: concepts, groups: [] } };
  const a = fold(areas, [], concepts.length ? Math.floor(max / 2) : max);
  const room = max - a.items.length - a.groups.length;
  const children = area ? areas : [];

  const conceptKeyers: Keyer<ConceptVM>[] = [
    {
      // Concepts a child area also links sit with that child; the rest are this area's own.
      name: "child",
      of: (c) => {
        const child = children.find((x) => c.areaIds.includes(x.id));

        return child
          ? { value: child.id, label: `With ${child.title}` }
          : { value: "", label: `Only in ${area?.title ?? "this board"}` };
      },
    },
    {
      name: "kind",
      of: (c) => {
        const g = dominantGroup(c.byKind);

        return {
          value: g,
          label: `Mostly ${KIND_GROUPS.find((x) => x.id === g)?.label.toLowerCase()}`,
        };
      },
    },
  ];

  return { areas: a, concepts: fold(concepts, conceptKeyers, room) };
}

/** A concept's claims as one group per kind once they pass a screen, largest first. */
export function claimKinds(
  concept: ConceptVM,
  screen = CLAIM_SCREEN,
): { kind: string; count: number }[] | null {
  const kinds = Object.entries(concept.byKind)
    .filter(([, count]) => count > 0)
    .map(([kind, count]) => ({ kind, count }))
    .sort((a, b) => b.count - a.count || cmp(a.kind, b.kind));

  return concept.members > screen && kinds.length > 1 ? kinds : null;
}

// ---------- lenses

const cap = (s: string) => (s ? s[0].toUpperCase() + s.slice(1) : s);

export const kindLabel = (kind: string | null) => (kind ? cap(kind) : NO_KIND);

export const confidenceLabel = (confidence: string | null) =>
  confidence ? cap(confidence) : "Not recorded";

export const plural = (n: number, word: string) =>
  `${n.toLocaleString("en-US")} ${n === 1 ? word : `${word}s`}`;

const RISK_GROUP = KIND_GROUPS.find((g) => g.id === "risks");

const RISK_KINDS = RISK_GROUP ? [...RISK_GROUP.kinds, ...RISK_GROUP.legacy] : [];

const CONFIDENCE_ORDER = ["guess", "hypothesis", "validated"];

export type RiskMatrix = {
  rows: { kind: string; total: number }[];
  cols: string[];
  /** rows × cols; null when the outline carries no joint counts, so the cell loads on demand. */
  cells: (number | null)[][];
  max: number;
};

/** Risks, hypotheses and questions by stored confidence, weakest first; null when the area has none. */
export function riskMatrix(stats: AreaStats): RiskMatrix | null {
  const rows = RISK_KINDS.filter((k) => (stats.byKind[k] ?? 0) > 0).map((kind) => ({
    kind,
    total: stats.byKind[kind],
  }));

  if (!rows.length) return null;
  const seen = Object.keys(stats.byConfidence).filter((c) => stats.byConfidence[c] > 0);

  const cols = [
    ...CONFIDENCE_ORDER.filter((c) => seen.includes(c)),
    ...seen.filter((c) => c && !CONFIDENCE_ORDER.includes(c)).sort(cmp),
    ...(seen.includes("") ? [""] : []),
  ];

  const joint = stats.byKindConfidence;
  const cells = rows.map((r) => cols.map((c) => (joint ? (joint[r.kind]?.[c] ?? 0) : null)));

  return { rows, cols, cells, max: Math.max(0, ...cells.flat().map((n) => n ?? 0)) };
}

export type Bin = {
  key: string;
  label: string;
  count: number;
  tick: boolean;
  month: string | null;
};

export type Timeline = {
  unit: "week" | "month";
  series: "decisions" | "claims";
  bins: Bin[];
  max: number;
};

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/** Weekly bins while the decisions span this many weeks or fewer; monthly past it. */
export const WEEKLY_SPAN = 16;

function monthsBetween(first: string, last: string): string[] {
  const out: string[] = [];
  let [y, m] = first.split("-").map(Number);

  for (let key = first; key <= last && out.length < 1200;) {
    out.push(key);
    m += 1;

    if (m > 12) {
      m = 1;
      y += 1;
    }

    key = `${y}-${String(m).padStart(2, "0")}`;
  }

  return out;
}

const WEEK = 7 * 864e5;

function weeksBetween(first: string, last: string): string[] {
  const out: string[] = [];

  for (let t = Date.parse(first), end = Date.parse(last); t <= end && out.length < 1200; t += WEEK)
    out.push(new Date(t).toISOString().slice(0, 10));

  return out;
}

/**
 * Decisions binned over the data's own range: by week when they span few weeks and the outline
 * has weekly counts, else by month over the area's months. Without decision counts it falls
 * back to all member claims per month, and says so in `series`.
 */
export function decisionTimeline(stats: AreaStats): Timeline | null {
  const weekly = (stats.decisionsPerWeek ?? [])
    .filter((w) => w.count > 0)
    .map((w) => w.week)
    .sort();

  if (weekly.length) {
    const weeks = weeksBetween(weekly[0], weekly[weekly.length - 1]);

    if (weeks.length <= WEEKLY_SPAN) {
      const counts = new Map((stats.decisionsPerWeek ?? []).map((w) => [w.week, w.count]));

      return finish(
        "week",
        "decisions",
        weeks.map((week, i) => ({
          key: week,
          label: `${MONTHS[Number(week.slice(5, 7)) - 1]} ${Number(week.slice(8, 10))}`,
          count: counts.get(week) ?? 0,
          tick: weeks.length <= 8 || i % 2 === 0,
          month: null,
        })),
      );
    }
  }

  const decisions = stats.decisionsPerMonth;
  const series = decisions ? "decisions" : "claims";
  const source = decisions ?? stats.perMonth;

  const known = [...stats.perMonth, ...(decisions ?? [])]
    .flatMap((m) => (m.count > 0 ? [m.month] : []))
    .sort();

  if (!known.length) return null;
  const months = monthsBetween(known[0], known[known.length - 1]);
  const counts = new Map(source.map((m) => [m.month, m.count]));

  return finish(
    "month",
    series,
    months.map((month, i) => {
      const mm = Number(month.slice(5, 7));

      return {
        key: month,
        label: i === 0 || mm === 1 ? `${MONTHS[mm - 1]} ${month.slice(0, 4)}` : MONTHS[mm - 1],
        count: counts.get(month) ?? 0,
        tick: months.length <= 12 || i === 0 || (mm - 1) % 3 === 0,
        month,
      };
    }),
  );

  function finish(unit: Timeline["unit"], s: Timeline["series"], bins: Bin[]): Timeline {
    return { unit, series: s, bins, max: Math.max(0, ...bins.map((b) => b.count)) };
  }
}

export type KindRow = {
  group: GroupId;
  label: string;
  total: number;
  kinds: { kind: string; count: number }[];
};

/** Member counts by kind, in kind groups (lib/kinds.ts), largest kind first inside each group. */
export function kindBreakdown(byKind: Counts): KindRow[] {
  return KIND_GROUPS.map((g) => {
    const kinds = Object.entries(byKind)
      .filter(([kind, count]) => count > 0 && (kind ? groupOf(kind) : "other") === g.id)
      .map(([kind, count]) => ({ kind, count }))
      .sort((a, b) => b.count - a.count || cmp(a.kind, b.kind));

    return { group: g.id, label: g.label, total: kinds.reduce((n, k) => n + k.count, 0), kinds };
  }).filter((g) => g.total > 0);
}

// ---------- summaries

/** "Mar 4", with the year when it is not `now`'s year. */
export function shortDate(iso: string, now: Date): string {
  const t = Date.parse(iso);

  if (!Number.isFinite(t)) return iso;
  const d = new Date(t);
  const day = `${MONTHS[d.getUTCMonth()]} ${d.getUTCDate()}`;

  return d.getUTCFullYear() === now.getUTCFullYear() ? day : `${day}, ${d.getUTCFullYear()}`;
}

/** "Summarized Dec 6, 214 newer claims", or "Not summarized yet". */
export function summaryBadge(area: AreaVM, now = new Date()): string {
  if (!area.summary || !area.summarizedAt) return "Not summarized yet";
  const when = `Summarized ${shortDate(area.summarizedAt, now)}`;
  const n = area.stats.newSince;

  return n ? `${when}, ${n.toLocaleString("en-US")} newer ${n === 1 ? "claim" : "claims"}` : when;
}

const PROBLEMS: Record<NonNullable<FindingVM["citations"][number]["problem"]>, string> = {
  missing: "cites a claim that no longer resolves",
  "not-member": "cites a claim outside this area",
  superseded: "cites a superseded claim",
  withdrawn: "cites a withdrawn claim",
  edited: "cites an edited claim",
  restricted: "cites a restricted claim",
};

/** What is wrong with a finding's citations, in words; empty when every citation holds. */
export function findingProblems(finding: FindingVM): string[] {
  return [
    ...new Set([
      ...(finding.problem === "uncited" ? ["has no citations"] : []),
      ...finding.citations.flatMap((c) => (c.problem ? [PROBLEMS[c.problem]] : [])),
    ]),
  ];
}
