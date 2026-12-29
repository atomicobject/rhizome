// River math for Strata (SPEC-0145 US8): the KB's own day range, one band per top-level area
// (the top 8 by members, the rest folded into Other), each band's daily series, the stack for a
// time window, the compressed scale, and monotone curves. Pure, so it is unit tested on fixtures.
import type { AreaVM, ClaimDotVM, SourceVM, VaultOutline } from "../vault/model.ts";

const DAY_MS = 864e5;

/** Day number (UTC days since 1970-01-01) of an ISO date; NaN when unreadable. */
export function dayOf(iso: string | null): number {
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(iso ?? "");

  return m ? Date.UTC(+m[1], +m[2] - 1, +m[3]) / DAY_MS : NaN;
}

export function isoOf(day: number): string {
  return new Date(day * DAY_MS).toISOString().slice(0, 10);
}

/** The first day of the month `n` months after the one holding `day`. */
export function addMonths(day: number, n: number): number {
  const d = new Date(day * DAY_MS);

  return Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + n, 1) / DAY_MS;
}

export function format(day: number, options: Intl.DateTimeFormatOptions): string {
  return new Date(day * DAY_MS).toLocaleDateString("en-US", { ...options, timeZone: "UTC" });
}

/** Days `[start, end)`. */
export type Span = { start: number; end: number };

/** A source with a readable date, and its claims per top-level area. */
export type DatedSource = SourceVM & { day: number; roots: Record<string, number> };

function areaRootLookup(areas: AreaVM[]) {
  const parent = new Map(areas.map((a) => [a.id, a.parentId]));

  return (id: string) => {
    let at = id;

    for (let up = parent.get(at); up; up = parent.get(at)) at = up;

    return at;
  };
}

/** Each area's top-level ancestor, itself at top level. */
export function rootIndex(areas: AreaVM[]): Map<string, string> {
  const rootOf = areaRootLookup(areas),
    out = new Map<string, string>();

  for (const a of areas) {
    const root = rootOf(a.id);

    out.set(a.id, root);
  }

  return out;
}

/** Claims per top-level area: by home area when the outline gives it, so each claim counts once,
 * else the top-level areas' own (overlapping) memberships. */
function perRoot(s: SourceVM, rootOf: Map<string, string>): Record<string, number> {
  const out: Record<string, number> = {};

  for (const [id, n] of Object.entries(s.byHome ?? s.byArea)) {
    const root = rootOf.get(id) ?? id;

    if (s.byHome || root === id) out[root] = (out[root] ?? 0) + n;
  }

  return out;
}

/** Sources with a readable date, oldest first, biggest first within a day. */
export function datedSources(sources: SourceVM[], areas: AreaVM[] = []): DatedSource[] {
  const rootOf = rootIndex(areas);

  return sources
    .flatMap((s) => {
      const day = dayOf(s.date);

      return Number.isFinite(day) ? [{ ...s, day, roots: perRoot(s, rootOf) }] : [];
    })
    .sort((a, b) => a.day - b.day || b.claims - a.claims || (a.id < b.id ? -1 : 1));
}

/** The KB's own range: its claim months, widened to any dated source, and narrowed to a few
 * days around the first and last source when those fall in the end months. */
export function kbSpan(outline: VaultOutline, sources: DatedSource[]): Span | null {
  const days = [
    dayOf(outline.months[0] ? `${outline.months[0]}-01` : null),
    dayOf(outline.months.at(-1) ? `${outline.months.at(-1)}-01` : null),
    sources[0]?.day ?? NaN,
    sources.at(-1)?.day ?? NaN,
  ].filter(Number.isFinite);

  if (!days.length) return null;

  let start = addMonths(Math.min(...days), 0),
    end = addMonths(Math.max(...days), 1);

  const first = sources[0]?.day,
    last = sources.at(-1)?.day;

  // A month with sources puts all its claims on their days (see rootDaily), so the river can
  // start and end a few days around the first and last source instead of at month edges.
  if (first !== undefined && first < addMonths(start, 1)) start = Math.max(start, first - 3);

  if (last !== undefined && last >= addMonths(end, -1)) end = Math.min(end, last + 4);

  return { start, end };
}

/** The zoom window from `from`/`to` view params (ISO dates, `to` exclusive), clamped to the
 * span; the whole span when either is missing or unreadable. */
export function parseWindow(from: string | undefined, to: string | undefined, span: Span): Span {
  const start = Math.max(span.start, dayOf(from ?? null)),
    end = Math.min(span.end, dayOf(to ?? null));

  return end - start >= 1 ? { start, end } : span;
}

/** Shortest time window (days) the river zooms into. */
export const MIN_WINDOW_DAYS = 2;

/** Clamp a time window into `span`, preserving its length (or returning `span` when wider). */
export function clampWindow(win: Span, span: Span): Span {
  const full = span.end - span.start;

  if (full <= 0) return span;
  const min = Math.min(MIN_WINDOW_DAYS, full);
  const len = Math.min(full, Math.max(min, win.end - win.start));
  const start = Math.max(span.start, Math.min(span.end - len, win.start));

  return { start, end: start + len };
}

/** Zoom a time window by `factor` (> 1 zooms in) about fractional x position `ratio` in [0, 1]. */
export function zoomWindowAt(win: Span, span: Span, ratio: number, factor: number): Span {
  const r = Math.max(0, Math.min(1, ratio));
  const cur = win.end - win.start;
  const full = span.end - span.start;

  if (cur <= 0 || full <= 0 || !Number.isFinite(factor) || factor <= 0) return span;
  const min = Math.min(MIN_WINDOW_DAYS, full);
  const nextLen = Math.max(min, Math.min(full, cur / factor));
  const pivot = win.start + r * cur;

  return clampWindow({ start: pivot - r * nextLen, end: pivot + (1 - r) * nextLen }, span);
}

/** Pan a time window by `dx` screen pixels across a plot `plotWidth` px wide. */
export function panWindowBy(win: Span, span: Span, dx: number, plotWidth: number): Span {
  const len = win.end - win.start;

  if (len <= 0 || plotWidth <= 0 || dx === 0) return win;
  const delta = -(dx / plotWidth) * len;

  return clampWindow({ start: win.start + delta, end: win.end + delta }, span);
}

/** Linearly interpolate between two time windows; preserves a shared focal point at every `t`. */
export function lerpWindow(from: Span, to: Span, t: number): Span {
  return {
    start: from.start + (to.start - from.start) * t,
    end: from.end + (to.end - from.end) * t,
  };
}

export const OTHER = "__other";

const SHOWN = 8;

const SHOWN_EXPANDED = 20;

/** Band fills are `var(--st-<n>)` from style.css; Other is `var(--st-other)`. */
export const PALETTE_SIZE = 12;

export type Band = {
  /** The area id, or OTHER. */
  key: string;
  title: string;
  color: string;
  /** The top-level areas drawn in this band: one, or every folded area for Other. */
  areas: AreaVM[];
  /** Claims created per day over the span, and their running total. */
  daily: Float64Array;
  cum: Float64Array;
};

function hash(text: string): number {
  let h = 2166136261;

  for (let i = 0; i < text.length; i++) h = Math.imul(h ^ text.charCodeAt(i), 16777619);

  return h >>> 0;
}

/** A palette slot per area id, from the id alone so colours survive new claims and areas being
 * added elsewhere; slots are probed so the first PALETTE_SIZE areas never share one. */
export function bandColors(ids: string[]): Map<string, number> {
  const used = new Set<number>(),
    slots = new Map<string, number>();

  for (const id of [...ids].sort()) {
    let slot = hash(id) % PALETTE_SIZE;

    while (used.size < PALETTE_SIZE && used.has(slot)) slot = (slot + 1) % PALETTE_SIZE;
    used.add(slot);
    slots.set(id, slot);
  }

  return slots;
}

/** A top-level area's claims per day. A claim sits on its source's recorded date (`dated`, per
 * day), since a KB is often ingested long after the meetings it records; only the rest fall back to
 * their creation week (else month), spread evenly. */
function rootDaily(
  total: number,
  bins: [number, number, number][],
  span: Span,
  dated: Float64Array | undefined,
): Float64Array {
  const n = span.end - span.start,
    out = dated ? Float64Array.from(dated) : new Float64Array(n);

  const placed = out.reduce((a, b) => a + b, 0),
    rest = Math.max(0, total - placed),
    binned = bins.reduce((t, [, , count]) => t + count, 0);

  if (!rest || !binned) return out;

  for (const [start, end, count] of bins) {
    const a = Math.max(0, start - span.start),
      b = Math.min(n, end - span.start);

    if (!(b > a) || !count) continue;

    for (let i = a; i < b; i++) out[i] += (rest * count) / binned / (b - a);
  }

  return out;
}

/** Each top-level area's claims and their creation weeks (else months): every claim once, in its
 * home area's top-level ancestor, when the outline gives home counts; else the area's own
 * memberships, which overlap. */
function rootTotals(areas: AreaVM[]) {
  const rootOf = rootIndex(areas),
    homed = areas.some((a) => a.stats.home !== undefined),
    out = new Map<string, { total: number; bins: Map<number, [number, number, number]> }>();

  for (const a of areas) {
    if (!homed && a.parentId !== null) continue;
    const root = rootOf.get(a.id)!;
    let t = out.get(root);

    if (!t) out.set(root, (t = { total: 0, bins: new Map() }));
    t.total += homed ? (a.stats.home ?? 0) : a.stats.members;

    const weeks = homed ? a.stats.homePerWeek : a.stats.perWeek,
      bins = weeks?.length
        ? weeks.map((w): [number, number, number] => [dayOf(w.week), dayOf(w.week) + 7, w.count])
        : homed
          ? []
          : a.stats.perMonth.map((m): [number, number, number] => {
              const start = dayOf(`${m.month}-01`);

              return [start, addMonths(start, 1), m.count];
            });

    for (const [start, end, count] of bins) {
      const bin = t.bins.get(start);

      if (bin) bin[2] += count;
      else t.bins.set(start, [start, end, count]);
    }
  }

  return out;
}

/** Bands for the river, bottom of the stack first: the area that formed earliest is bedrock. Each
 * claim is drawn once, so the bands add up to the KB's filed claims. */
export function buildBands(
  outline: VaultOutline,
  sources: DatedSource[],
  span: Span,
  expanded: boolean,
): Band[] {
  const totals = rootTotals(outline.areas),
    size = (a: AreaVM) => totals.get(a.id)?.total ?? 0;

  const top = outline.areas
    .filter((a) => a.parentId === null)
    .sort((a, b) => size(b) - size(a) || (a.id < b.id ? -1 : 1));

  const limit = expanded ? SHOWN_EXPANDED : SHOWN;

  let shown = top.slice(0, limit),
    rest = top.slice(limit);

  if (rest.length === 1) [shown, rest] = [top, []];

  const n = span.end - span.start,
    dated = new Map<string, Float64Array>();

  for (const s of sources) {
    const i = s.day - span.start;

    if (i < 0 || i >= n) continue;

    for (const [id, count] of Object.entries(s.roots)) {
      let w = dated.get(id);

      if (!w) dated.set(id, (w = new Float64Array(n)));
      w[i] += count;
    }
  }

  const slots = bandColors(top.map((a) => a.id));

  const groups: [string, string, string, AreaVM[]][] = shown.map((a) => [
    a.id,
    a.title,
    `var(--st-${slots.get(a.id)! + 1})`,
    [a],
  ]);

  if (rest.length) groups.push([OTHER, `Other areas (${rest.length})`, "var(--st-other)", rest]);

  const bands = groups.map(([key, title, color, areas]) => {
    const daily = new Float64Array(n);

    for (const a of areas) {
      const t = totals.get(a.id),
        d = rootDaily(t?.total ?? 0, [...(t?.bins.values() ?? [])], span, dated.get(a.id));

      for (let i = 0; i < n; i++) daily[i] += d[i];
    }

    const cum = new Float64Array(n);
    let sum = 0;

    for (let i = 0; i < n; i++) cum[i] = sum += daily[i];

    return { key, title, color, areas, daily, cum };
  });

  const median = (b: Band) => b.cum.findIndex((v) => v >= b.cum[n - 1] / 2);

  return bands.sort((a, b) => median(a) - median(b) || (a.key < b.key ? -1 : 1));
}

/** The first and last days the bands gain claims, which the span pads around. */
export function dataDays(bands: Band[], span: Span): Span {
  const n = span.end - span.start,
    any = (i: number) => bands.some((b) => b.daily[i] > 1e-9);

  let first = 0,
    last = n - 1;

  while (first < n - 1 && !any(first)) first++;

  while (last > first && !any(last)) last--;

  return { start: span.start + first, end: span.start + last + 1 };
}

export type Layer = { band: Band; y0: number[]; y1: number[] };

export type Stack = {
  /** Day indices (into the span) of the sampled points. */
  days: number[];
  layers: Layer[];
  max: number;
  /** The day index whose running total is subtracted, so a zoomed window shows what was added
   * in it; -1 at full range. */
  base: number;
};

const MAX_POINTS = 360;

/** The stacked river for a window, sampled at most ~MAX_POINTS points per band. */
export function stackWindow(bands: Band[], span: Span, win: Span): Stack {
  const n = span.end - span.start,
    lo = Math.max(0, Math.floor(win.start - span.start)),
    hi = Math.min(n - 1, Math.ceil(win.end - span.start));

  const full = win.start <= span.start && win.end >= span.end,
    base = full || lo === 0 ? -1 : lo - 1;

  // Zoomed, start one day early at zero so the river rises from the window's left edge.
  const first = base < 0 ? lo : base,
    step = Math.max(1, Math.ceil((hi - first) / MAX_POINTS)),
    days: number[] = [];

  for (let i = first; i < hi; i += step) days.push(i);
  days.push(hi);
  const floor = Array.from({ length: days.length }, () => 0);
  let max = 0;

  const layers = bands.map((band) => {
    const y0 = floor.slice(),
      y1 = days.map((i, j) => {
        const v = y0[j] + Math.max(0, band.cum[i] - (base < 0 ? 0 : band.cum[base]));
        floor[j] = v;

        return v;
      });

    return { band, y0, y1 };
  });

  for (const v of floor) max = Math.max(max, v);

  return { days, layers, max, base };
}

/** Claims the bands gained over days `[start, end)`, clipped to the span. */
export function added(bands: Band[], span: Span, start: number, end: number): number {
  const at = (day: number) => Math.min(day, span.end) - span.start - 1;

  return bands.reduce((sum, b) => {
    const hi = at(end),
      lo = at(Math.max(start, span.start));

    return sum + (hi < 0 ? 0 : b.cum[hi]) - (lo < 0 ? 0 : b.cum[lo]);
  }, 0);
}

/** Area id to the key of the band drawing it. */
export function bandIndex(bands: Band[]): Map<string, string> {
  return new Map(bands.flatMap((b) => b.areas.map((a) => [a.id, b.key] as const)));
}

/** What the given sources added to each band at each sampled point, held from their date on and
 * capped at the band's own height, keyed by band. Hovering a pin lights these slices. */
export function slices(
  stack: Stack,
  sources: DatedSource[],
  spanStart: number,
  bandOf: Map<string, string>,
): Map<string, number[]> {
  const out = new Map<string, number[]>();

  for (const s of sources) {
    const at = s.day - spanStart;

    if (at <= stack.base) continue;

    for (const [id, n] of Object.entries(s.roots)) {
      const key = bandOf.get(id);

      if (!key) continue;
      let added = out.get(key);

      if (!added) out.set(key, (added = stack.days.map(() => 0)));

      for (const [j, day] of stack.days.entries()) if (day >= at) added[j] += n;
    }
  }

  for (const { band, y0, y1 } of stack.layers) {
    const added = out.get(band.key);

    if (added) for (const j of added.keys()) added[j] = Math.min(added[j], y1[j] - y0[j]);
  }

  return out;
}

/** Claims to pixels: linear, or symmetric-log when compressed so small sources stay visible. */
export function yScale(max: number, compressed: boolean, top: number, bottom: number) {
  const hi = Math.max(1, max * 1.04),
    c = Math.max(1, hi / 60);

  const t = compressed ? (v: number) => Math.log1p(Math.max(0, v) / c) : (v: number) => v;
  const k = (bottom - top) / t(hi);

  return (v: number) => bottom - t(v) * k;
}

/** Tangents for a monotone cubic through the points, as d3's curveMonotoneX draws it. */
export function tangents(xs: number[], ys: number[]): number[] {
  const n = xs.length,
    t = Array.from({ length: n }, () => 0);

  if (n < 2) return t;

  if (n === 2) return t.fill((ys[1] - ys[0]) / (xs[1] - xs[0] || 1));

  for (let i = 1; i < n - 1; i++) {
    const h0 = xs[i] - xs[i - 1],
      h1 = xs[i + 1] - xs[i],
      s0 = (ys[i] - ys[i - 1]) / (h0 || 1),
      s1 = (ys[i + 1] - ys[i]) / (h1 || 1),
      p = (s0 * h1 + s1 * h0) / (h0 + h1 || 1);

    t[i] =
      (Math.sign(s0 || 1) + Math.sign(s1 || 1)) *
        Math.min(Math.abs(s0), Math.abs(s1), 0.5 * Math.abs(p)) || 0;
  }

  t[0] = ((3 * (ys[1] - ys[0])) / (xs[1] - xs[0] || 1) - t[1]) / 2;
  t[n - 1] = ((3 * (ys[n - 1] - ys[n - 2])) / (xs[n - 1] - xs[n - 2] || 1) - t[n - 2]) / 2;

  return t;
}

const f = (v: number) => Math.round(v * 10) / 10;

/** Cubic segments through the points, forward, or backward for an area's lower edge. */
function curve(xs: number[], ys: number[], backward: boolean): string {
  const t = tangents(xs, ys),
    out: string[] = [];

  const order = xs.map((_, i) => i);

  if (backward) order.reverse();

  for (let k = 1; k < order.length; k++) {
    const a = order[k - 1],
      b = order[k],
      d = (xs[b] - xs[a]) / 3;

    out.push(
      `C${f(xs[a] + d)},${f(ys[a] + d * t[a])},${f(xs[b] - d)},${f(ys[b] - d * t[b])},${f(xs[b])},${f(ys[b])}`,
    );
  }

  return out.join("");
}

/** A filled band between an upper and a lower edge. */
export function areaPath(xs: number[], upper: number[], lower: number[]): string {
  if (!xs.length) return "";
  const last = xs.length - 1;

  return `M${f(xs[0])},${f(upper[0])}${curve(xs, upper, false)}L${f(xs[last])},${f(lower[last])}${curve(xs, lower, true)}Z`;
}

/** The curve's height at any x, for seating pins on the river's skyline. */
export function curveAt(xs: number[], ys: number[]): (x: number) => number {
  const n = xs.length,
    t = tangents(xs, ys);

  return (x) => {
    if (!n) return NaN;

    if (x <= xs[0]) return ys[0];

    if (x >= xs[n - 1]) return ys[n - 1];
    let i = 0,
      hi = n - 1;

    while (hi - i > 1) {
      const mid = (i + hi) >> 1;

      if (xs[mid] < x) i = mid;
      else hi = mid;
    }

    const dx = xs[i + 1] - xs[i],
      u = (x - xs[i]) / dx,
      v = 1 - u;

    const c0 = ys[i] + (dx / 3) * t[i],
      c1 = ys[i + 1] - (dx / 3) * t[i + 1];

    return v * v * v * ys[i] + 3 * v * v * u * c0 + 3 * v * u * u * c1 + u * u * u * ys[i + 1];
  };
}

/** A line through the points, as monotone cubic segments. */
export function linePath(xs: number[], ys: number[]): string {
  return xs.length ? `M${f(xs[0])},${f(ys[0])}${curve(xs, ys, false)}` : "";
}

/** Where a label `width` px wide fits inside a band, given its top and bottom edges as functions of
 * x: the centre whose span has the most vertical clearance, tried every 8 px, latest on ties. Null
 * when no span clears `min` px. */
export function labelSpot(
  top: (x: number) => number,
  bottom: (x: number) => number,
  width: number,
  left: number,
  right: number,
  min: number,
): { x: number; y: number } | null {
  let best: { x: number; y: number; room: number } | null = null;

  for (let cx = left + width / 2; cx <= right - width / 2; cx += 8) {
    let roof = -Infinity,
      floor = Infinity;

    for (let k = 0; k <= 8; k++) {
      const x = cx - width / 2 + (k * width) / 8;
      roof = Math.max(roof, top(x));
      floor = Math.min(floor, bottom(x));
    }

    if (floor - roof >= min && (!best || floor - roof >= best.room))
      best = { x: cx, y: (roof + floor) / 2, room: floor - roof };
  }

  return best && { x: best.x, y: best.y };
}

/** A risk or decision claim placed on the river. */
export type RiverEvent = {
  path: string;
  title: string;
  kind: "risk" | "decision";
  day: number;
  /** Keys of the bands it belongs to, its home area's first. */
  bands: string[];
  sourceId: string | null;
};

/** Risks and decisions among individual claims, on their source's date (else their creation day,
 * as the river places them), in the bands of their areas' top-level ancestors. Oldest first. */
export function claimEvents(
  dots: ClaimDotVM[],
  sources: DatedSource[],
  areas: AreaVM[],
  bandOf: Map<string, string>,
): RiverEvent[] {
  const dayOfSource = new Map(sources.map((s) => [s.id, s.day])),
    rootOf = areaRootLookup(areas);

  return dots
    .flatMap((d): RiverEvent[] => {
      const kind = d.kind;

      if (kind !== "risk" && kind !== "decision") return [];
      const day = (d.sourceId ? dayOfSource.get(d.sourceId) : undefined) ?? dayOf(d.createdAt);

      const bands = [
        ...new Set(
          [d.homeId, ...d.areaIds].flatMap((id) => {
            const key = id && bandOf.get(rootOf(id));

            return key ? [key] : [];
          }),
        ),
      ];

      return Number.isFinite(day) && bands.length
        ? [{ path: d.path, title: d.title, kind, day, bands, sourceId: d.sourceId }]
        : [];
    })
    .sort((a, b) => a.day - b.day || (a.path < b.path ? -1 : 1));
}
