// Source pins for Strata (SPEC-0145 US8): one pin per source wherever they fit, crowded weeks
// grouped, else one per month or quarter; a 1-D dodge so pins never overlap; labels in rows or at
// 45° in a zone sized to them, with leader lines; glyphs; and axis ticks. Pure, so it is unit tested
// on fixtures.
import { addMonths, format, type DatedSource, type Span } from "./layout.ts";

export type Gran = "week" | "month" | "quarter";

const GRANS: Gran[] = ["week", "month", "quarter"];

const monthOf = (day: number) => new Date(day * 864e5).getUTCMonth();

export function binStart(day: number, gran: Gran): number {
  const d = Math.floor(day);

  if (gran === "week") return d - ((((d + 3) % 7) + 7) % 7); // 1970-01-01 was a Thursday
  const first = addMonths(d, 0);

  return gran === "month" ? first : addMonths(first, -(monthOf(first) % 3));
}

export function binEnd(start: number, gran: Gran): number {
  return gran === "week" ? start + 7 : addMonths(start, gran === "month" ? 1 : 3);
}

/** A period's short name for the minimap: "Wk Oct 19", "Oct 2026", "Q4 2026". */
export function shortName(gran: Gran, start: number): string {
  return gran === "week"
    ? `Wk ${format(start, { month: "short", day: "numeric" })}`
    : gran === "month"
      ? format(start, { month: "short", year: "numeric" })
      : periodName(gran, start);
}

export function periodName(gran: Gran, start: number): string {
  if (gran === "week")
    return `Week of ${format(start, { month: "short", day: "numeric", year: "numeric" })}`;

  if (gran === "month") return format(start, { month: "long", year: "numeric" });

  return `Q${Math.floor(monthOf(start) / 3) + 1} ${format(start, { year: "numeric" })}`;
}

/** The named period a window is exactly, if any. */
export function periodOf(win: Span): Gran | null {
  return (
    GRANS.find((g) => binStart(win.start, g) === win.start && binEnd(win.start, g) === win.end) ??
    null
  );
}

/** Short semantic label for the visible time window, e.g. "Oct 22 – Dec 4" or "Wk Nov 16". */
export function spanLabel(win: Span): string {
  const start = Math.round(win.start);
  const end = Math.max(start + 1, Math.round(win.end));
  const gran = periodOf({ start, end });

  if (gran) return shortName(gran, start);
  const last = end - 1;

  if (last <= start) return format(start, { month: "short", day: "numeric" });
  const y0 = new Date(start * 864e5).getUTCFullYear();
  const y1 = new Date(last * 864e5).getUTCFullYear();
  const opts: Intl.DateTimeFormatOptions =
    y0 === y1
      ? { month: "short", day: "numeric" }
      : { month: "short", day: "numeric", year: "numeric" };

  return `${format(start, opts)} – ${format(last, opts)}`;
}

export type PinItem = {
  key: string;
  /** null for a single source; the bin's period otherwise. */
  gran: Gran | null;
  start: number;
  end: number;
  /** Where the pin sits: the source's day, or the middle of the bin's part in the window. */
  at: number;
  /** Biggest first. */
  sources: DatedSource[];
  claims: number;
  decisions: number;
  risks: number;
  /** Claims per top-level area, each claim once. */
  byArea: Map<string, number>;
  byKind: Map<string, number>;
};

/** One source as a pin item, for tracing a selected source that may sit inside a bin. */
export const sourceItem = (s: DatedSource, win: Span) => pinItem([s], null, s.day, s.day + 1, win);

function pinItem(
  sources: DatedSource[],
  gran: Gran | null,
  start: number,
  end: number,
  win: Span,
): PinItem {
  const byArea = new Map<string, number>(),
    byKind = new Map<string, number>();

  let claims = 0,
    decisions = 0,
    risks = 0;

  for (const s of sources) {
    claims += s.claims;
    decisions += s.decisions;
    risks += s.risks;
    const kind = sourceKind(s.kind, s.id);
    byKind.set(kind, (byKind.get(kind) ?? 0) + 1);

    for (const [id, n] of Object.entries(s.roots)) byArea.set(id, (byArea.get(id) ?? 0) + n);
  }

  return {
    key: gran ? `${gran}:${start}` : sources[0].id,
    gran,
    start,
    end,
    at: gran ? (Math.max(start, win.start) + Math.min(end, win.end)) / 2 : start + 0.5,
    sources: [...sources].sort((a, b) => b.claims - a.claims),
    claims,
    decisions,
    risks,
    byArea,
    byKind,
  };
}

function binned(sources: DatedSource[], gran: Gran, win: Span): PinItem[] {
  const bins = new Map<number, DatedSource[]>();

  for (const s of sources) {
    const start = binStart(s.day, gran),
      list = bins.get(start);

    if (list) list.push(s);
    else bins.set(start, [s]);
  }

  return [...bins]
    .sort((a, b) => a[0] - b[0])
    .map(([start, list]) =>
      list.length === 1
        ? sourceItem(list[0], win)
        : pinItem(list, gran, start, binEnd(start, gran), win),
    );
}

export type SourceKind = "meeting" | "doc" | "deck" | "other";

/** Glyph families, matched against a source's authored kind, then the folders it is filed in. */
const FAMILIES: [SourceKind, RegExp][] = [
  ["meeting", /meeting|transcript|call|interview|standup|sync|workshop/],
  ["deck", /deck|slide|presentation/],
  ["doc", /brief|doc|memo|report|spec|email|write-?up|notes?\b/],
];

/** A source's glyph family from its authored kind (`raw-transcript`, `structured-doc`, `deck`...),
 * else from its path's folders (`sources/meetings/...`); `other` when neither says. */
export function sourceKind(kind: string | null, id = ""): SourceKind {
  const folders = id.split("/").slice(0, -1).join(" ").toLowerCase();

  for (const text of [kind?.toLowerCase() ?? "", folders])
    for (const [family, pattern] of FAMILIES) if (pattern.test(text)) return family;

  return "other";
}

const FAMILY_NAME = { meeting: "Meeting", doc: "Document", deck: "Deck" } as const;

/** What to call a source's kind: its glyph family, else its authored kind. */
export function kindName(kind: string | null, id = ""): string {
  const family = sourceKind(kind, id);

  if (family !== "other") return FAMILY_NAME[family];
  const text = (kind ?? "source").replace(/[-_]/g, " ");

  return text.charAt(0).toUpperCase() + text.slice(1);
}

/** Pin area grows with the square root of claims, so one huge brief cannot swamp the river. */
export function pinRadius(claims: number, max: number): number {
  return Math.sqrt((22 + Math.sqrt(claims / Math.max(1, max)) * 520) / Math.PI);
}

/** Room each label needs along the axis: one line, or two when binned. */
const LABEL_W = 17,
  BIN_LABEL_W = 30;

/** `gran` is the coarsest period pins are grouped by, null when every pin is one source. */
export type PinSet = { gran: Gran | null; items: PinItem[]; maxClaims: number };

/** Week by week, each source its own pin unless its week is crowded: weeks are grouped, the
 * busiest first, until the labels fit `room` pixels. Null when even every week grouped does not. */
function mixed(visible: DatedSource[], win: Span, room: number, maxClaims: number) {
  const weeks = binned(visible, "week", win).map((b) => ({ b, open: true })),
    perWeek = (7 * room) / (win.end - win.start);

  // Pins must stay in date order for the dodge; a bin lists its sources biggest first.
  const items = () =>
    weeks.flatMap((w) =>
      w.open && w.b.gran
        ? [...w.b.sources]
            .sort((a, b) => a.day - b.day || b.claims - a.claims)
            .map((s) => sourceItem(s, win))
        : [w.b],
    );

  const fits = (list: PinItem[]) =>
    list.length * LABEL_W <= room &&
    list.reduce((w, i) => w + 2 * pinRadius(i.claims, maxClaims) + 3, 0) <= room;

  // A week whose labels would spill far past it is grouped whatever the total.
  for (const w of weeks) if (w.b.sources.length * LABEL_W > 3 * perWeek) w.open = false;
  let list = items();

  while (!fits(list)) {
    const busiest = weeks
      .filter((w) => w.open && w.b.gran)
      .sort((a, b) => b.b.sources.length - a.b.sources.length)[0];

    if (!busiest) return null;
    busiest.open = false;
    list = items();
  }

  return list;
}

/** Individual pins wherever they fit, crowded weeks grouped, else the finer of month or quarter
 * bins that fits (quarters always). Sizes scale to the whole KB, not the window, so a pin keeps
 * its size as you zoom. */
export function pinSet(all: DatedSource[], win: Span, room: number): PinSet {
  // A source that added no claim changed nothing on the river, so it gets no pin.
  const visible = all.filter((s) => s.claims > 0 && s.day >= win.start && s.day < win.end),
    maxClaims = binned(all, "week", win).reduce((m, b) => Math.max(m, b.claims), 1);

  const list = mixed(visible, win, room, maxClaims);

  if (list) return { gran: list.some((i) => i.gran) ? "week" : null, items: list, maxClaims };

  for (const gran of ["month", "quarter"] as const) {
    const items = binned(visible, gran, win);

    if (items.length * BIN_LABEL_W <= room || gran === "quarter")
      return {
        gran,
        items,
        maxClaims: binned(all, gran, win).reduce((m, b) => Math.max(m, b.claims), 1),
      };
  }

  throw new Error("unreachable");
}

/** Packs widths left to right around their wanted centres, then clamps them into [lo, hi].
 * Items must be sorted by `x`. Returns each item's centre. */
export function dodge(items: { x: number; w: number }[], lo: number, hi: number): number[] {
  const clusters: { members: number[]; x0: number; w: number; offsets: number[] }[] = [];
  items.forEach((_, index) => {
    let members = [index];

    for (;;) {
      let w = 0;

      const offsets = members.map((m) => {
        const at = w;
        w += items[m].w;

        return at;
      });

      const x0 =
        members.reduce((s, m, i) => s + items[m].x - offsets[i] - items[m].w / 2, 0) /
        members.length;

      const prev = clusters.at(-1);

      if (!prev || prev.x0 + prev.w <= x0) {
        clusters.push({ members, x0, w, offsets });
        break;
      }

      clusters.pop();
      members = prev.members.concat(members);
    }
  });
  const px = Array.from({ length: items.length }, () => 0);

  for (const c of clusters)
    c.members.forEach((m, i) => (px[m] = c.x0 + c.offsets[i] + items[m].w / 2));
  let edge = lo;
  items.forEach((d, i) => {
    px[i] = Math.max(px[i], edge + d.w / 2);
    edge = px[i] + d.w / 2;
  });
  edge = hi;

  for (let i = items.length - 1; i >= 0; i--) {
    px[i] = Math.min(px[i], edge - items[i].w / 2);
    edge = px[i] - items[i].w / 2;
  }

  return px;
}

export type Font = "main" | "sub" | "num" | "chip" | "band";

export type Measure = (text: string, font: Font) => number;

/** The longest prefix of `text`, with an ellipsis, that fits `px`. */
export function fit(text: string, px: number, font: Font, measure: Measure): string {
  if (measure(text, font) <= px) return text;

  let lo = 0,
    hi = text.length;

  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;

    if (measure(`${text.slice(0, mid)}…`, font) <= px) lo = mid;
    else hi = mid - 1;
  }

  return lo ? `${text.slice(0, lo).trimEnd()}…` : "";
}

export type Frame = {
  left: number;
  right: number;
  /** Top of the label zone, and the most it may grow to fit its labels. */
  labelTop: number;
  maxZone: number;
  /** No labels in the drawing: a list under the chart carries them (phones). */
  bare?: boolean;
};

export type PlacedPin = {
  item: PinItem;
  /** Pin centre and radius. */
  x: number;
  y: number;
  r: number;
  /** Label anchor; rotated labels run up and to the right at 45°. */
  lx: number;
  ly: number;
  rotated: boolean;
  /** Width of a horizontal label's backing, 0 when rotated. */
  lw: number;
  main: string;
  sub: string;
  count: string;
  stem: string;
};

const nf = (n: number) => n.toLocaleString("en-US");

export function pinText(item: PinItem) {
  if (!item.gran) {
    const s = item.sources[0];

    return {
      main: s.headline || s.title,
      sub: `${kindName(s.kind, s.id)} · ${format(s.day, { month: "short", day: "numeric" })}`,
    };
  }

  const n = item.sources.length,
    top = item.sources[0];

  return {
    main: `${shortName(item.gran, item.start)} · ${n} source${n === 1 ? "" : "s"}`,
    sub: `Biggest: ${top.headline || top.title}`,
  };
}

/** Lays the labels out, horizontal in up to four rows when every label fits, else rotated 45° and
 * dodged along one baseline, in a zone as tall as they need; then `place` seats each pin on the
 * skyline under it with a leader line up to its label. */
export function layoutPins(
  set: PinSet,
  frame: Frame,
  xOf: (day: number) => number,
  measure: Measure,
): { labelBase: number; place: (skyline: (x: number) => number) => PlacedPin[] } {
  const { left, right, labelTop, maxZone } = frame;

  const pins = set.items.map((item) => {
    const r = Math.max(item.gran ? 7 : 0, pinRadius(item.claims, set.maxClaims));

    return {
      item,
      r,
      x: xOf(item.at),
      w: 2 * r + 3,
      count: `+${nf(item.claims)}`,
      ...pinText(item),
    };
  });

  const seats = dodge(pins, left + 2, right - 2);

  const seat = (
    skyline: (x: number) => number,
    label: (p: (typeof pins)[number], i: number, x: number, y: number) => Partial<PlacedPin>,
  ) =>
    pins.map((p, i): PlacedPin => {
      const x = seats[i],
        y = skyline(x) - p.r - 1.5;

      return {
        item: p.item,
        x,
        y,
        r: p.r,
        lx: x,
        ly: y,
        rotated: false,
        lw: 0,
        main: "",
        sub: "",
        count: p.count,
        stem: "",
        ...label(p, i, x, y),
      };
    });

  if (frame.bare) return { labelBase: labelTop, place: (skyline) => seat(skyline, () => ({})) };

  const rows = pins.length <= 32 ? horizontal(pins, seats, frame, measure) : null,
    used = rows ? Math.max(0, ...rows.map((r) => r.row)) + 1 : 0;

  if (rows && used * 30 + 2 <= maxZone) {
    const labelBase = labelTop + used * 30 + 2;

    return {
      labelBase,
      place: (skyline) =>
        seat(skyline, (p, i, x, y) => {
          const { lx, row, lw } = rows[i],
            ly = labelBase - 12 - row * 30,
            numW = measure(p.count, "num") + 6;

          return {
            lx,
            ly,
            lw,
            main: fit(p.main, lw - 16 - numW, "main", measure),
            sub: fit(p.sub, lw - 16, "sub", measure),
            stem: `M${lx},${ly + 17}V${labelBase + 8}L${x},${y - p.r - 1}`,
          };
        }),
    };
  }

  const twoLine = pins.length * BIN_LABEL_W <= (right - left) * 0.85,
    anchors = dodge(
      seats.map((x) => ({ x, w: twoLine ? BIN_LABEL_W : LABEL_W })),
      left + 4,
      right - 90,
    );

  // Each label runs up and right at 45°, no further than the zone allows or past the frame.
  const most = (maxZone - (twoLine ? 24 : 14)) / Math.SQRT1_2,
    texts = pins.map((p, i) => {
      const numW = measure(p.count, "num") + 6,
        room = Math.min(most, (right + 16 - anchors[i]) / Math.SQRT1_2) - 8,
        main = fit(p.main, room - numW, "main", measure),
        sub = twoLine ? fit(p.sub, room, "sub", measure) : "";

      return {
        main,
        sub,
        run: 8 + Math.max(measure(main, "main") + numW, sub ? measure(sub, "sub") : 0),
      };
    });

  const labelBase =
    labelTop +
    Math.min(
      maxZone,
      Math.ceil(Math.max(0, ...texts.map((t) => t.run)) * Math.SQRT1_2 + (twoLine ? 24 : 14)),
    );

  return {
    labelBase,
    place: (skyline) =>
      seat(skyline, (p, i, x, y) => ({
        lx: anchors[i],
        ly: labelBase,
        rotated: true,
        main: texts[i].main,
        sub: texts[i].sub,
        stem: `M${anchors[i]},${labelBase + 5}V${labelBase + 12}L${x},${y - p.r - 1}`,
      })),
  };
}

function horizontal(
  pins: { main: string; sub: string; count: string }[],
  seats: number[],
  frame: Pick<Frame, "left" | "right">,
  measure: Measure,
): { lx: number; row: number; lw: number }[] | null {
  const ends = [-Infinity, -Infinity, -Infinity, -Infinity],
    out: { lx: number; row: number; lw: number }[] = [];

  for (const [i, p] of pins.entries()) {
    const text = Math.max(
      measure(p.main, "main") + measure(p.count, "num") + 6,
      measure(p.sub, "sub"),
    );

    const lw = Math.min(214, text + 4) + 16,
      lx = Math.min(Math.max(frame.left + 6, seats[i] - 6), frame.right - lw + 6),
      row = ends.findIndex((end) => end + 8 <= lx);

    if (row < 0) return null;
    ends[row] = lx + lw;
    out.push({ lx, row, lw });
  }

  return out;
}

/** Glyph outline for a source kind, centred on 0,0, with the given area (d3's symbol sizes). */
export function glyph(kind: SourceKind | "bin", area: number): string {
  const f = (v: number) => Math.round(v * 100) / 100;

  if (kind === "doc") {
    const h = Math.sqrt(area) / 2;

    return `M${f(-h)},${f(-h)}H${f(h)}V${f(h)}H${f(-h)}Z`;
  }

  if (kind === "deck") {
    const y = -Math.sqrt(area / (Math.sqrt(3) * 3));

    return `M0,${f(y * 2)}L${f(-Math.sqrt(3) * y)},${f(-y)}L${f(Math.sqrt(3) * y)},${f(-y)}Z`;
  }

  if (kind === "other") {
    const y = Math.sqrt(area / (2 * Math.sqrt(1 / 3))),
      x = y * Math.sqrt(1 / 3);

    return `M0,${f(-y)}L${f(x)},0L0,${f(y)}L${f(-x)},0Z`;
  }

  const r = Math.sqrt(area / Math.PI);

  return `M${f(r)},0A${f(r)},${f(r)},0,1,1,${f(-r)},0A${f(r)},${f(r)},0,1,1,${f(r)},0Z`;
}

export type Tick = { day: number; label: string };

/** Axis ticks for a window: days or Mondays when zoomed close, else months, else quarters. Narrow
 * widths shorten day labels and skip ticks so 10.5px labels never touch. */
export function ticks(win: Span, width: number): Tick[] {
  const span = win.end - win.start,
    perDay = width / span,
    out: Tick[] = [];

  if (span <= 16) {
    const long = perDay >= 76,
      step = long ? 1 : Math.ceil(44 / perDay);

    for (let d = Math.ceil(win.start); d < win.end; d += step)
      out.push({
        day: d,
        label: format(
          d,
          long
            ? { weekday: "short", month: "short", day: "numeric" }
            : { month: "short", day: "numeric" },
        ),
      });

    return out;
  }

  if (span <= 100) {
    const step = 7 * Math.ceil(48 / (perDay * 7));

    for (let d = binEnd(binStart(Math.ceil(win.start) - 1, "week"), "week"); d < win.end; d += step)
      out.push({ day: d, label: format(d, { month: "short", day: "numeric" }) });

    return out;
  }

  const gran: Gran = (width * 30.4) / span >= 48 ? "month" : "quarter";

  for (
    let d = binEnd(binStart(Math.ceil(win.start) - 1, gran), gran);
    d < win.end;
    d = binEnd(d, gran)
  )
    out.push({
      day: d,
      label:
        gran === "quarter"
          ? periodName(gran, d)
          : format(
              d,
              monthOf(d) === 0 || !out.length
                ? { month: "short", year: "numeric" }
                : { month: "short" },
            ),
    });

  return out;
}

export type Period = { gran: Gran; start: number; end: number };

/** The window's periods for its chips: weeks, months or quarters, the finest at least `minW` px
 * wide, clipped to nothing outside the window. */
export function periods(win: Span, width: number, minW = 64): Period[] {
  const perDay = width / (win.end - win.start),
    gran = GRANS.find((g) => (g === "week" ? 7 : g === "month" ? 30.4 : 91.3) * perDay >= minW);

  const g = gran ?? "quarter",
    out: Period[] = [];

  for (let d = binStart(win.start, g); d < win.end; d = binEnd(d, g))
    out.push({ gran: g, start: d, end: binEnd(d, g) });

  return out;
}
