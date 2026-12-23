// Boards canvas maths (SPEC-0145 US7, US11): where boards sit on the pan-and-zoom canvas, which
// related areas get a connector, what goes on stickies, and how claims split into an area's
// sub-boards. Item heights come from the DOM; everything placed from them is computed here.
// Kit-free so `node --test` imports it.
import type {
  AreaVM,
  ClaimDotVM,
  ConceptVM,
  Counts,
  SourceVM,
  VaultOutline,
} from "../vault/model.ts";
import { KIND_GROUPS, cmp, groupOf } from "../lib/kinds.ts";
import { kindLabel } from "./model.ts";

export type Rect = { x: number; y: number; w: number; h: number };

export type Cam = { k: number; x: number; y: number };

// ---------- the camera

type Size = { w: number; h: number };

/** The most a fit enlarges a small world. */
export const FIT_MAX = 1.25;

/** Room around the board, for the path above it, and for the hints and zoom control below it. */
export const PAD = 12,
  HUD_TOP = 52,
  HUD_BOTTOM = 48;

/** The scale at which a board `W` wide fits a frame `w` wide. */
export const fitK = (W: number, w: number) => Math.min(FIT_MAX, (w - 2 * PAD) / W);

/**
 * Where the reader is, in terms that survive a resize: their zoom relative to the fit, and how
 * far across and down the board the frame's top left corner sits, as fractions of the board.
 * `held` is the frame width a board zoomed wider than its frame was laid out for. `moving` keeps
 * the columns at `held` during an animation, whatever width the board passes through. `scale` is
 * set by a zoom that ends a hold, with the board's width then: if the columns change, the new
 * ones take that scale, so zooming out never enlarges.
 */
export type View = {
  zoom: number;
  x: number;
  y: number;
  held: number | null;
  moving?: boolean;
  scale?: { k: number; W: number };
};

/** The whole width of the board, from its top. */
export const FITTED: View = { zoom: 1, x: 0, y: 0, held: null };

const overflows = (boardW: number, w: number) => boardW > w - 2 * PAD + 1;

/**
 * The view as a frame `w` wide allows it. A board still wider than the frame keeps its columns, so
 * a resize never adds one that is cut off; any other follows the frame and stays whole.
 */
export function settle(v: View, W: number, w: number): View {
  if (v.held !== null && (v.moving || overflows(W * fitK(W, v.held) * v.zoom, w))) return v;
  const zoom = Math.min(v.zoom, (w - 2 * PAD) / W / fitK(W, w));

  return v.held === null && zoom === v.zoom ? v : { ...v, zoom, held: null };
}

/** The camera that shows a view of the `world` in a `frame`. */
export function camOf(view: View, world: Size, frame: Size): Cam {
  const v = settle(view, world.w, frame.w);
  const k = v.zoom * fitK(world.w, v.held ?? frame.w);

  return clampCam({ k, x: PAD - v.x * world.w * k, y: HUD_TOP - v.y * world.h * k }, world, frame);
}

/** The view a camera shows, for a world laid out for a frame `laidW` wide. */
export function viewOf(c: Cam, world: Size, frame: Size, laidW: number, moving = false): View {
  const held = moving || overflows(world.w * c.k, frame.w) ? laidW : null;

  return {
    zoom: c.k / fitK(world.w, held ?? frame.w),
    x: (PAD - c.x) / (world.w * c.k),
    y: (HUD_TOP - c.y) / (world.h * c.k),
    held,
    moving,
    scale: held === null && laidW !== frame.w ? { k: c.k, W: world.w } : undefined,
  };
}

/** Zoom to `k` about the frame point (px, py), which stays put. */
export const zoomAt = (c: Cam, px: number, py: number, k: number): Cam => ({
  k,
  x: px - ((px - c.x) / c.k) * k,
  y: py - ((py - c.y) / c.k) * k,
});

/**
 * Scroll like a browser page: an axis the board fits stays centred, and one it overflows moves
 * between its two edges.
 */
export function clampCam(c: Cam, world: Size, frame: Size): Cam {
  const axis = (value: number, start: number, end: number) =>
    end >= start ? (start + end) / 2 : Math.min(start, Math.max(end, value));

  return {
    k: c.k,
    x: axis(c.x, PAD, frame.w - PAD - world.w * c.k),
    y: axis(c.y, HUD_TOP, frame.h - HUD_BOTTOM - PAD - world.h * c.k),
  };
}

// ---------- packing

export type Spacing = { colW: number; colGap: number; rowGap: number; margin: number };

export type Packed = { rects: Rect[]; cols: number[]; W: number; H: number; count: number };

/** The width of an item spanning `span` columns. */
export const spanWidth = (s: Spacing, span = 1) => span * s.colW + (span - 1) * s.colGap;

/**
 * Masonry: items in order, each into the shortest run of `span` columns (ties to the leftmost),
 * below a head band `top` px tall. Deterministic: the same heights always give the same places.
 */
export function pack(
  heights: number[],
  count: number,
  s: Spacing,
  top = 0,
  spans: number[] = [],
): Packed {
  const ys = Array.from({ length: count }, () => s.margin + top);
  const used = Array.from({ length: count }, () => false);
  const cols: number[] = [];

  const rects = heights.map((h, i) => {
    const span = Math.max(1, Math.min(count, spans[i] ?? 1));
    let c = 0,
      best = Infinity;

    for (let j = 0; j + span <= count; j++) {
      const y = Math.max(...ys.slice(j, j + span));

      if (y < best - 0.5) {
        best = y;
        c = j;
      }
    }

    const r = { x: s.margin + c * (s.colW + s.colGap), y: best, w: spanWidth(s, span), h };

    for (let j = c; j < c + span; j++) {
      ys[j] = best + h + s.rowGap;
      used[j] = true;
    }

    cols.push(c);

    return r;
  });

  const bottom = Math.max(s.margin + top, ...ys.map((y, i) => (used[i] ? y - s.rowGap : 0)));

  return {
    rects,
    cols,
    count,
    W: packWidth(s, count),
    H: bottom + s.margin,
  };
}

/** The width of a packing of `count` columns. */
export const packWidth = (s: Spacing, count: number) =>
  2 * s.margin + count * s.colW + (count - 1) * s.colGap;

/**
 * The most columns, from `min` to `max`, that still show a column at least `px` wide on screen
 * when the packing is fitted to the width of a frame `w` wide. It depends on the frame alone, so
 * content changing height never changes it.
 */
export function readableCols(w: number, s: Spacing, px: number, { min = 1, max = 6 } = {}): number {
  let n = min;

  for (let c = min + 1; c <= max; c++) {
    if (fitK(packWidth(s, c), w) * s.colW < px) break;
    n = c;
  }

  return n;
}

// ---------- connectors

export type Link = { a: string; b: string; shared: number };

export type Connector = Link & { x1: number; y1: number; x2: number; y2: number };

/** Related pairs once each, strongest first, from every area's `related`. */
export function links(areas: Pick<AreaVM, "id" | "related">[]): Link[] {
  const ids = new Set(areas.map((a) => a.id));
  const out = new Map<string, Link>();

  for (const a of areas)
    for (const r of a.related) {
      if (!ids.has(r.id) || r.id === a.id || r.shared <= 0) continue;
      const [x, y] = a.id < r.id ? [a.id, r.id] : [r.id, a.id];
      const key = `${x}\u0000${y}`;
      const seen = out.get(key);

      if (!seen || r.shared > seen.shared) out.set(key, { a: x, b: y, shared: r.shared });
    }

  return [...out.values()].sort((p, q) => q.shared - p.shared || cmp(p.a, q.a) || cmp(p.b, q.b));
}

/**
 * Items reordered so the most strongly related sit side by side, since a connector only joins
 * neighbours: a chain grown from the strongest pair, each step adding the strongest link at
 * either end. Items with no link left follow in their own order.
 */
export function chainOrder<T extends { id: string }>(items: T[], pairs: Link[]): T[] {
  const left = new Map(items.map((x) => [x.id, x]));
  const weight = new Map<string, number>();
  const key = (a: string, b: string) => (a < b ? `${a}\u0000${b}` : `${b}\u0000${a}`);

  for (const p of pairs)
    weight.set(key(p.a, p.b), Math.max(p.shared, weight.get(key(p.a, p.b)) ?? 0));
  const w = (a: string, b: string) => weight.get(key(a, b)) ?? 0;
  const out: T[] = [];

  for (;;) {
    const seed = pairs.find((p) => left.has(p.a) && left.has(p.b) && p.shared > 0);

    if (!seed) break;
    const chain = [seed.a, seed.b];
    left.delete(seed.a);
    left.delete(seed.b);

    for (;;) {
      let pick: string | null = null,
        atEnd = false,
        best = 0;

      for (const id of left.keys()) {
        const head = w(chain[0], id),
          tail = w(chain[chain.length - 1], id);

        if (tail > best) [pick, atEnd, best] = [id, true, tail];

        if (head > best) [pick, atEnd, best] = [id, false, head];
      }

      if (!pick) break;
      left.delete(pick);

      if (atEnd) chain.push(pick);
      else chain.unshift(pick);
    }

    for (const id of chain) out.push(items.find((x) => x.id === id)!);
  }

  return [...out, ...left.values()];
}

/**
 * Connectors between boards in neighbouring columns that face each other, strongest first. Each
 * runs straight across the gap at the middle of the two boards' shared span, nudged so labels in
 * one gap stay `spacing` apart; a pair with no room left gets none. `inset` keeps the ends off
 * the boards' rounded corners.
 */
export function connectors(
  pairs: Link[],
  boxes: Map<string, Rect & { col: number }>,
  { spacing = 64, inset = 36 } = {},
): Connector[] {
  const taken = new Map<number, number[]>();
  const out: Connector[] = [];

  for (const p of pairs) {
    const A = boxes.get(p.a),
      B = boxes.get(p.b);

    if (!A || !B || Math.abs(A.col - B.col) !== 1) continue;
    const [L, R] = A.col < B.col ? [A, B] : [B, A];
    const top = Math.max(L.y, R.y) + inset;
    const bottom = Math.min(L.y + L.h, R.y + R.h) - inset;

    if (bottom < top) continue;
    const ys = taken.get(L.col) ?? [];
    const mid = (top + bottom) / 2;
    let y: number | null = null;

    for (let i = 0; i < 12 && y === null; i++) {
      const at = mid + (i % 2 ? 1 : -1) * Math.ceil(i / 2) * (spacing / 2);

      if (at >= top && at <= bottom && ys.every((o) => Math.abs(o - at) >= spacing)) y = at;
    }

    if (y === null) continue;
    taken.set(L.col, [...ys, y]);
    out.push({ ...p, x1: L.x + L.w, y1: y, x2: R.x, y2: y });
  }

  return out;
}

const KIND_PLURAL: Record<string, string> = { hypothesis: "hypotheses", "": "claims" };

export const kindPlural = (kind: string, n = 2) =>
  n === 1 ? kind || "claim" : (KIND_PLURAL[kind] ?? `${kind}s`);

const fmt = (n: number) => n.toLocaleString("en-US");

/** Notable kinds a connector names, in this order of interest. */
const NOTABLE = ["decision", "risk", "question"];

/**
 * A connector's label, short enough for the gap between boards: how many claims two areas share
 * ("31 shared") and, when their kinds are known, the most notable kind among them
 * ("12 decisions") or else the kind most of them are.
 */
export function relationLabel(shared: number, kinds: Counts | null): [string, string | null] {
  const head = `${fmt(shared)} shared`;

  if (!kinds) return [head, null];

  const notable = NOTABLE.filter((k) => (kinds[k] ?? 0) > 0).sort((a, b) => kinds[b] - kinds[a])[0];

  if (notable) return [head, `${fmt(kinds[notable])} ${kindPlural(notable, kinds[notable])}`];
  const top = Object.entries(kinds)
    .filter(([k, n]) => k && n > 0)
    .sort((a, b) => b[1] - a[1] || cmp(a[0], b[0]))[0];

  return [head, top ? `mostly ${kindPlural(top[0])}` : null];
}

/** Kinds of the claims two areas both hold. */
export function sharedKinds(dots: ClaimDotVM[], a: string, b: string): Counts {
  const out: Counts = {};

  for (const d of dots)
    if (d.areaIds.includes(a) && d.areaIds.includes(b))
      out[d.kind ?? ""] = (out[d.kind ?? ""] ?? 0) + 1;

  return out;
}

// ---------- the editorial layer

/** A finding as prose: aliased links read as their label, and bare `[[claim]]` citations are
 * dropped, since the finding shows its citations as links of their own. */
export const findingProse = (text: string): string =>
  text
    .replace(/\[\[[^\]|\n]+\|([^\]\n]+)\]\]/g, "$1")
    .replace(/\s*\[\[[^[\]\n]+\]\]/g, "")
    .replace(/\s+/g, " ")
    .trim();

/** A finding cut to fit a sticky: its first sentence, or its first `max` characters at a word. */
export function stickyText(text: string, max = 120): string {
  const t = findingProse(text);
  const first = t.match(/^.+?[.!?](?=\s+[A-Z(“"]|$)/)?.[0] ?? t;

  if (first.length <= max) return first;
  const cut = first.slice(0, max + 1);
  const at = cut.lastIndexOf(" ");

  return `${(at > max * 0.6 ? cut.slice(0, at) : first.slice(0, max)).replace(/[,;:\s]+$/, "")}…`;
}

/** The first sentence of a summary, for a board's subtitle. */
export const firstSentence = (text: string | null, max = 150) =>
  text ? stickyText(text, max) : null;

// ---------- an area's sub-boards

export type Slot = {
  key: string;
  /** A concept's own board splits its claims into `group` slots: kinds or neighborhoods. */
  kind: "child" | "concept" | "tag" | "rest" | "group";
  /** The child area or concept the slot shows; null for a tag, the rest and a group. */
  id: string | null;
  title: string;
  /** What the slot is about, in a line or two, under its title. */
  note?: string | null;
  /** The claims drawn here, or null when only counts are known. */
  dots: ClaimDotVM[] | null;
  byKind: Counts;
  total: number;
};

const ORDER = new Map(KIND_GROUPS.map((g, i) => [g.id, i]));

/** Claims grouped by kind group, then kind, newest first: one colour band after another. */
export function byKindThenDate(dots: ClaimDotVM[]): ClaimDotVM[] {
  return [...dots].sort(
    (a, b) =>
      (ORDER.get(groupOf(a.kind)) ?? 9) - (ORDER.get(groupOf(b.kind)) ?? 9) ||
      cmp(a.kind ?? "", b.kind ?? "") ||
      cmp(b.createdAt ?? "", a.createdAt ?? "") ||
      cmp(a.path, b.path),
  );
}

/** Claims counted by kind. */
export const countKinds = (dots: ClaimDotVM[]) => {
  const out: Counts = {};

  for (const d of dots) out[d.kind ?? ""] = (out[d.kind ?? ""] ?? 0) + 1;

  return out;
};

const FIRST = ["risk", "decision", "question"];

/**
 * The claims a board shows as readable cards, at most `limit`: risks, then decisions, then
 * questions, newest first, then the rest in kind order. `rest` is everything else.
 */
export function cardPicks(dots: ClaimDotVM[], limit: number) {
  const rank = (d: ClaimDotVM) => {
    const i = FIRST.indexOf(d.kind ?? "");

    return i < 0 ? FIRST.length : i;
  };
  const sorted = byKindThenDate(dots).sort((a, b) => rank(a) - rank(b));

  return { shown: sorted.slice(0, limit), rest: sorted.slice(limit) };
}

/** Whether a lens says anything: at least two of its cells or bins hold something. */
export const informative = (counts: (number | null)[]) =>
  counts.filter((n) => (n ?? 0) > 0).length >= 2;

/** A domain tag as a slot title: its last segment, as a hashtag. */
export const tagTitle = (tag: string) => `#${tag.replace(/^#/, "").split("/").pop()}`;

/**
 * An area's sub-boards: its child areas, then its concepts, then one per domain tag for the
 * claims it holds through that tag alone, then any left over. With claims, each claim sits once,
 * in the first slot that holds it; without them the slots carry the outline's counts and there
 * are no tag slots. Concepts with no claims yet keep their slot, empty.
 */
export function areaSlots(
  area: AreaVM,
  areas: Map<string, AreaVM>,
  concepts: Map<string, ConceptVM>,
  dots: ClaimDotVM[] | null,
): Slot[] {
  const children = area.childIds.flatMap((id) => areas.get(id) ?? []);
  const own = area.conceptIds.flatMap((id) => concepts.get(id) ?? []);

  if (!dots)
    return [
      ...children.map((c) => ({
        key: `a:${c.id}`,
        kind: "child" as const,
        id: c.id,
        title: c.title,
        note: firstSentence(c.summary),
        dots: null,
        byKind: c.stats.byKind,
        total: c.stats.members,
      })),
      ...own.map((c) => ({
        key: `c:${c.id}`,
        kind: "concept" as const,
        id: c.id,
        title: c.title,
        note: c.headline,
        dots: null,
        byKind: c.byKind,
        total: c.members,
      })),
    ];

  const bins = new Map<string, ClaimDotVM[]>();
  const put = (key: string, d: ClaimDotVM) =>
    (bins.get(key) ?? bins.set(key, []).get(key)!).push(d);

  for (const d of dots) {
    if (!d.areaIds.includes(area.id)) continue;
    const child = children.find((c) => d.areaIds.includes(c.id));
    const concept = child ? null : own.find((c) => d.conceptIds.includes(c.id));
    const tag =
      child || concept
        ? null
        : area.domains.find((t) => d.tags.some((x) => x.replace(/^#/, "") === t));
    put(child ? `a:${child.id}` : concept ? `c:${concept.id}` : tag ? `t:${tag}` : "rest", d);
  }

  const slot = (key: string, kind: Slot["kind"], id: string | null, title: string): Slot => {
    const ds = byKindThenDate(bins.get(key) ?? []);

    return { key, kind, id, title, dots: ds, byKind: countKinds(ds), total: ds.length };
  };

  const tags = area.domains
    .filter((t) => bins.get(`t:${t}`)?.length)
    .map((t) => slot(`t:${t}`, "tag", null, tagTitle(t)));
  const rest = bins.get("rest")?.length
    ? [slot("rest", "rest", null, "Elsewhere in this area")]
    : [];

  return [
    ...children.map((c) => ({
      ...slot(`a:${c.id}`, "child", c.id, c.title),
      note: firstSentence(c.summary),
    })),
    ...own.map((c) => ({ ...slot(`c:${c.id}`, "concept", c.id, c.title), note: c.headline })),
    ...tags,
    ...rest,
  ];
}

/** A concept split into quarters (its neighborhoods): their order, and the one each claim is in. */
export type Quarters = {
  order: { id: string; label: string }[];
  of: (d: ClaimDotVM) => string;
};

/**
 * A concept's sub-boards: one per neighborhood when it is split, else one per kind, biggest
 * first. A kind slot's key is the `k:<kind>` step that opens its claims board. Without claims,
 * one count-only slot per kind.
 */
export function conceptSlots(
  concept: ConceptVM,
  dots: ClaimDotVM[] | null,
  quarters: Quarters | null,
  notes: Map<string, string | null> = new Map(),
): Slot[] {
  const group = (key: string, title: string, ds: ClaimDotVM[] | null, n = 0): Slot => ({
    key,
    kind: "group",
    id: null,
    title,
    note: notes.get(key) ?? null,
    dots: ds && byKindThenDate(ds),
    byKind: ds ? countKinds(ds) : { [key.slice(2)]: n },
    total: ds ? ds.length : n,
  });

  if (!dots)
    return Object.entries(concept.byKind)
      .filter(([, n]) => n > 0)
      .sort((a, b) => b[1] - a[1] || cmp(a[0], b[0]))
      .map(([k, n]) => group(`k:${k}`, kindLabel(k || null), null, n));

  const bins = new Map<string, ClaimDotVM[]>();

  for (const d of dots) {
    const key = quarters ? `n:${quarters.of(d)}` : `k:${d.kind ?? ""}`;
    (bins.get(key) ?? bins.set(key, []).get(key)!).push(d);
  }

  if (quarters)
    return quarters.order.flatMap((q) => {
      const ds = bins.get(`n:${q.id}`);

      return ds ? [group(`n:${q.id}`, q.label, ds)] : [];
    });

  return [...bins]
    .sort((a, b) => b[1].length - a[1].length || cmp(a[0], b[0]))
    .map(([key, ds]) => group(key, kindLabel(key.slice(2) || null), ds));
}

// ---------- the sources and the ledger

export type SourceBin = { key: string; label: string; sources: SourceVM[] };

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

const DAY = 864e5;

const mondayOf = (iso: string) => {
  const t = Date.parse(iso.slice(0, 10));

  return t - ((new Date(t).getUTCDay() + 6) % 7) * DAY;
};

/**
 * Sources in time columns over their own range: by week while that fits `maxCols` columns, else
 * by month, else by quarter. Empty periods keep their column so the axis stays true; sources with
 * no date close the row.
 */
export function sourceBins(sources: SourceVM[], maxCols = 8): SourceBin[] {
  const dated = sources
    .filter((s) => s.date)
    .sort((a, b) => cmp(a.date!, b.date!) || cmp(a.title, b.title));
  const undated = sources.filter((s) => !s.date).sort((a, b) => cmp(a.title, b.title));
  const out: SourceBin[] = [];

  if (dated.length) {
    const first = dated[0].date!,
      last = dated[dated.length - 1].date!;
    const weeks = Math.round((mondayOf(last) - mondayOf(first)) / (7 * DAY)) + 1;
    const [y0, m0] = first.split("-").map(Number);
    const [y1, m1] = last.split("-").map(Number);
    const months = (y1 - y0) * 12 + (m1 - m0) + 1;

    if (weeks <= maxCols) {
      for (let i = 0; i < weeks; i++) {
        const t = mondayOf(first) + i * 7 * DAY;
        const key = new Date(t).toISOString().slice(0, 10);
        const d = new Date(t);
        out.push({ key, label: `${MONTHS[d.getUTCMonth()]} ${d.getUTCDate()}`, sources: [] });
      }

      for (const s of dated)
        out[Math.round((mondayOf(s.date!) - mondayOf(first)) / (7 * DAY))].sources.push(s);
    } else {
      const span = months <= maxCols ? 1 : 3;
      const start = y0 * 12 + m0 - 1 - ((y0 * 12 + m0 - 1) % span);
      const n = Math.floor((y1 * 12 + m1 - 1 - start) / span) + 1;

      for (let i = 0; i < n; i++) {
        const m = start + i * span;
        const y = Math.floor(m / 12);
        const label = span === 1 ? MONTHS[m % 12] : `Q${Math.floor((m % 12) / 3) + 1}`;
        out.push({
          key: `${y}-${String((m % 12) + 1).padStart(2, "0")}`,
          label: i === 0 || m % 12 < span ? `${label} ${y}` : label,
          sources: [],
        });
      }

      for (const s of dated) {
        const [y, m] = s.date!.split("-").map(Number);
        out[Math.floor((y * 12 + m - 1 - start) / span)].sources.push(s);
      }
    }
  }

  if (undated.length) out.push({ key: "undated", label: "No date", sources: undated });

  return out;
}

export type DatedBin = {
  key: string;
  label: string;
  count: number;
  tick: boolean;
  paths: string[];
};

export type ClaimTimeline = {
  unit: "week" | "month";
  bins: DatedBin[];
  max: number;
  /** How many claims were dated by their source, and how many by when they were added. */
  bySource: number;
  byAdded: number;
};

const isoDay = (t: number) => new Date(t).toISOString().slice(0, 10);

/**
 * Claims of the given kinds over time, each dated by its source's date (which falls back to the
 * date in the source's file name), else by when the claim was added: a KB is ingested after its
 * meetings, so the date added is a last resort. Weekly bins while the range spans `maxWeeks` or
 * fewer, monthly after; empty bins keep their place.
 */
export function claimTimeline(
  dots: ClaimDotVM[],
  sources: Pick<SourceVM, "id" | "date">[],
  kinds: string[],
  maxWeeks = 16,
): ClaimTimeline | null {
  const said = new Map(sources.flatMap((s) => (s.date ? [[s.id, s.date.slice(0, 10)]] : [])));
  let bySource = 0,
    byAdded = 0;

  const dated = dots.flatMap((d) => {
    if (!kinds.includes(d.kind ?? "")) return [];
    const at = d.sourceId ? said.get(d.sourceId) : undefined;
    const day = at ?? d.createdAt?.slice(0, 10);

    if (!day || !Number.isFinite(Date.parse(day))) return [];

    if (at) bySource++;
    else byAdded++;

    return [{ path: d.path, day }];
  });

  if (!dated.length) return null;
  dated.sort((a, b) => cmp(a.day, b.day) || cmp(a.path, b.path));
  const first = dated[0].day,
    last = dated[dated.length - 1].day;
  const weeks = Math.round((mondayOf(last) - mondayOf(first)) / (7 * DAY)) + 1;
  let unit: ClaimTimeline["unit"] = "week";
  let bins: DatedBin[];
  let binOf: (day: string) => number;

  if (weeks <= maxWeeks) {
    bins = Array.from({ length: weeks }, (_, i) => {
      const t = mondayOf(first) + i * 7 * DAY;
      const d = new Date(t);

      return {
        key: isoDay(t),
        label: `${MONTHS[d.getUTCMonth()]} ${d.getUTCDate()}`,
        count: 0,
        tick: weeks <= 8 || i % 2 === 0,
        paths: [],
      };
    });
    binOf = (day) => Math.round((mondayOf(day) - mondayOf(first)) / (7 * DAY));
  } else {
    unit = "month";
    const [y0, m0] = first.split("-").map(Number);
    const [y1, m1] = last.split("-").map(Number);
    const n = (y1 - y0) * 12 + (m1 - m0) + 1;
    bins = Array.from({ length: n }, (_, i) => {
      const m = y0 * 12 + m0 - 1 + i;
      const y = Math.floor(m / 12);

      return {
        key: `${y}-${String((m % 12) + 1).padStart(2, "0")}`,
        label: i === 0 || m % 12 === 0 ? `${MONTHS[m % 12]} ${y}` : MONTHS[m % 12],
        count: 0,
        tick: n <= 12 || i === 0 || m % 3 === 0,
        paths: [],
      };
    });
    binOf = (day) => {
      const [y, m] = day.split("-").map(Number);

      return y * 12 + m - 1 - (y0 * 12 + m0 - 1);
    };
  }

  for (const x of dated) {
    const b = bins[binOf(x.day)];
    b.count++;
    b.paths.push(x.path);
  }

  return { unit, bins, max: Math.max(...bins.map((b) => b.count)), bySource, byAdded };
}

export type LedgerGroup = { key: string; title: string; dots: ClaimDotVM[] };

/** The top-level area a claim is drawn in: its home's root, or null when it is in no area. */
export function topOf(areas: Map<string, Pick<AreaVM, "parentId">>, id: string | null) {
  let at = id;

  for (let i = 0; at && i < 64; i++) {
    const p = areas.get(at)?.parentId;

    if (!p || !areas.has(p)) return at;
    at = p;
  }

  return at;
}

/**
 * Claims of the given kinds under each top-level area that holds them, the way the area boards
 * count them: a claim in two areas is in both groups. Largest group first, then "In no area" for
 * the claims no area holds.
 */
export function ledger(
  dots: ClaimDotVM[],
  kinds: string[],
  outline: Pick<VaultOutline, "areas">,
): LedgerGroup[] {
  const areas = new Map(outline.areas.map((a) => [a.id, a]));
  const groups = new Map<string, LedgerGroup>();

  for (const d of dots) {
    if (!kinds.includes(d.kind ?? "")) continue;
    const tops = new Set(
      [d.homeId, ...d.areaIds].flatMap((id) => {
        const t = id && areas.has(id) ? topOf(areas, id) : null;

        return t ? [t] : [];
      }),
    );

    for (const key of tops.size ? tops : [""]) {
      const g = groups.get(key) ?? {
        key,
        title: (key && areas.get(key)?.title) || "In no area",
        dots: [],
      };
      g.dots.push(d);
      groups.set(key, g);
    }
  }

  return [...groups.values()]
    .map((g) => ({ ...g, dots: byKindThenDate(g.dots) }))
    .sort(
      (a, b) =>
        Number(!a.key) - Number(!b.key) || b.dots.length - a.dots.length || cmp(a.title, b.title),
    );
}
