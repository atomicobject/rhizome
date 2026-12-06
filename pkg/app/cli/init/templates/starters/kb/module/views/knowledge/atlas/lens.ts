// What the Atlas draws at a given altitude (SPEC-0145 US6 and SCALE.md): past the claim cap, at
// most about 100 marks, same-kind claims collapsed into one sized symbol with a count; labels
// placed like a cartographer nudges names and never repeated, ground from the confidence mix,
// and a time lens that fades what falls outside the window. Pure and kit-free so `node --test`
// can import it.
import type { AreaVM, Counts } from "../vault/model.ts";
import { clamp } from "./geometry.ts";
import type { Atlas, City, LinkMark, Territory } from "./layout.ts";

/** Altitudes as zoom over the whole-atlas fit. */
export const LEVELS = [
  { name: "World", z: 1 },
  { name: "Region", z: 2.4 },
  { name: "City", z: 7 },
  { name: "Street", z: 20 },
] as const;

export const MAX_MARKS = 100;

/** A city opens into its plan once its wall is this many pixels across. */
export const PLAN_PX = 36;

/** Claims carry their headlines once a plan's rings are this many pixels apart, fully by half
 * again as much; a camera that comes to read claims comes at least that close. */
export const CLAIM_NAMES_PX = 40;
export const CLAIM_READ_PX = CLAIM_NAMES_PX * 1.5;

export const smooth = (a: number, b: number, v: number) => {
  const t = clamp((v - a) / (b - a), 0, 1);

  return t * t * (3 - 2 * t);
};

/** The territory depth whose names and hazards show at zoom `z`. */
export const levelDepth = (z: number) => (z < LEVELS[1].z ? 0 : z < LEVELS[2].z ? 1 : 2);

// ---- quarters: claim kinds as the districts of a city

const QUARTER_OF = new Map<string, string>([
  ["fact", "known"],
  ["observation", "known"],
  ["rule", "known"],
  ["principle", "known"],
  ["constraint", "known"],
  ["tribal-knowledge", "known"],
  ["decision", "decided"],
  ["trade-off", "decided"],
  ["need", "wanted"],
  ["preference", "wanted"],
  ["goal", "wanted"],
  ["customer-voice", "wanted"],
  ["hypothesis", "believed"],
  ["assumption", "believed"],
  ["risk", "risks"],
  ["question", "open"],
]);

export const QUARTERS = [
  { id: "known", label: "What we know" },
  { id: "decided", label: "Decisions made" },
  { id: "wanted", label: "What people want" },
  { id: "believed", label: "What we believe" },
  { id: "risks", label: "Risks raised" },
  { id: "open", label: "Open questions" },
  { id: "other", label: "Other claims" },
] as const;

export type Quarter = { id: string; label: string; count: number; kinds: string[] };

/** The quarter a claim kind stands in. */
export const quarterOf = (kind: string | null) => QUARTER_OF.get(kind ?? "") ?? "other";

/** Claim kinds grouped into a city's quarters, in a fixed order, empty quarters left out. */
export function quarters(byKind: Counts): Quarter[] {
  const out: Quarter[] = QUARTERS.map((q) => ({ id: q.id, label: q.label, count: 0, kinds: [] }));

  for (const [kind, n] of Object.entries(byKind)) {
    if (!n) continue;
    const q = out.find((x) => x.id === (QUARTER_OF.get(kind) ?? "other"))!;
    q.count += n;
    q.kinds.push(kind);
  }

  return out.filter((q) => q.count > 0);
}

// ---- ground: the confidence mix

export type Ground = {
  n: number;
  validated: number;
  hypothesis: number;
  guess: number;
  other: number;
  marsh: number;
};

/** Solid ground is validated, soft ground hypotheses, marsh guesses. `marsh` (0..0.8) is how
 * much soft ground to draw around a place. */
export function ground(byConfidence: Counts): Ground {
  const n = Object.values(byConfidence).reduce((s, v) => s + v, 0);

  const validated = byConfidence.validated ?? 0,
    hypothesis = byConfidence.hypothesis ?? 0,
    guess = byConfidence.guess ?? 0;

  const marsh = n >= 4 ? clamp(((guess + 0.35 * hypothesis) / n - 0.2) * 1.9, 0, 0.8) : 0;

  return { n, validated, hypothesis, guess, other: n - validated - hypothesis - guess, marsh };
}

// ---- time lens

export type TimeWindow = { from: string | null; to: string | null };

type PerMonth = { month: string; count: number }[];

export const isText = (v: unknown): v is string => typeof v === "string";

export const isMonth = (v: unknown): v is string =>
  typeof v === "string" && /^\d{4}-\d{2}$/.test(v);

export const allTime = (w: TimeWindow) => !w.from && !w.to;

/** Share of an item's dated claims that fall in the window; null when all time or undated. */
export function windowShare(perMonth: PerMonth | undefined, w: TimeWindow): number | null {
  if (allTime(w) || !perMonth?.length) return null;

  let all = 0,
    hit = 0;

  for (const { month, count } of perMonth) {
    all += count;

    if ((!w.from || month >= w.from) && (!w.to || month <= w.to)) hit += count;
  }

  return all ? hit / all : null;
}

/** Opacity under the time lens: full when unwindowed, faint when nothing falls inside. */
export const fadeOf = (share: number | null) =>
  share === null ? 1 : share <= 0 ? 0.2 : 0.45 + 0.55 * Math.sqrt(share);

// ---- dates and the summary badge

const MON = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/** "Dec 6", with the year when it is not `now`'s. Read from the ISO text, never shifted by zone. */
export function shortDay(iso: string | null, now: Date) {
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(iso ?? "");

  if (!m) return null;
  const day = `${MON[+m[2] - 1]} ${+m[3]}`;

  return +m[1] === now.getFullYear() ? day : `${day}, ${m[1]}`;
}

export const monthLabel = (ym: string) => {
  const m = /^(\d{4})-(\d{2})$/.exec(ym);

  return m ? `${MON[+m[2] - 1]} ${m[1]}` : ym;
};

export const plural = (n: number, one: string, many = `${one}s`) =>
  `${n.toLocaleString("en-US")} ${n === 1 ? one : many}`;

/** "Summarized Dec 6, 214 newer claims", or "Not summarized yet" when there is no summary. */
export function badge(area: AreaVM, now: Date) {
  const day = area.summary ? shortDay(area.summarizedAt, now) : null;

  if (!day) return { text: "Not summarized yet", stale: true };
  const n = area.stats.newSince;

  return {
    text: `Summarized ${day}, ${n ? plural(n, "newer claim") : "no newer claims"}`,
    stale: n > 0,
  };
}

// ---- marks: what draws at this altitude

export type View = { k: number; x: number; y: number; w: number; h: number; k0: number };

export type Hazard = { id: string; x: number; y: number; count: number };

export type Marks = { cities: City[]; plans: City[]; hazards: Hazard[]; links: LinkMark[] };

/** The world rectangle on screen, with a margin so marks at the edge do not pop. */
export function viewport(v: View, margin = 40) {
  return {
    x0: (-v.x - margin) / v.k,
    y0: (-v.y - margin) / v.k,
    x1: (v.w - v.x + margin) / v.k,
    y1: (v.h - v.y + margin) / v.k,
  };
}

/** Does this territory's name and hazard show at this depth? Its own level, or above it when it
 * has nothing finer to show. */
export const showsAt = (t: Territory, depth: number) =>
  t.depth === depth || (t.depth < depth && !t.childIds.length);

const priority = (a: City, b: City) =>
  a.cls - b.cls || b.concept.members - a.concept.members || (a.id < b.id ? -1 : 1);

/** Pick at most `budget` marks: collapsed hazards first, then open city plans, then city
 * symbols by size, then link marks. Nothing here is one mark per claim. */
export function marks(atlas: Atlas, v: View, budget = MAX_MARKS): Marks {
  const z = v.k / v.k0,
    depth = levelDepth(z),
    vp = viewport(v);

  const seen = (x: number, y: number, r = 0) =>
    x + r > vp.x0 && x - r < vp.x1 && y + r > vp.y0 && y - r < vp.y1;

  let left = budget;

  const take = <T>(xs: T[], cap: number) => {
    const out = xs.slice(0, Math.max(0, Math.min(cap, left)));
    left -= out.length;

    return out;
  };

  const hazards = take(
    atlas.territories
      .filter(
        (t) =>
          t.area &&
          t.area.stats.openRisks > 0 &&
          showsAt(t, depth) &&
          seen(t.hazard[0], t.hazard[1]),
      )
      .map((t) => ({ id: t.id, x: t.hazard[0], y: t.hazard[1], count: t.area!.stats.openRisks }))
      .sort((a, b) => b.count - a.count || (a.id < b.id ? -1 : 1)),
    Math.ceil(budget / 4),
  );

  const visible = atlas.cities.filter((c) => seen(c.x, c.y, c.R)).sort(priority);

  const plans = take(
    visible.filter((c) => c.R * 2 * v.k >= PLAN_PX),
    8,
  );

  const open = new Set(plans);

  const cities = take(
    visible.filter((c) => !open.has(c)),
    budget,
  );

  const links =
    z < LEVELS[1].z
      ? []
      : take(
          atlas.links.filter((l) => seen(l.x, l.y)),
          budget,
        );

  return { cities, plans, hazards, links };
}

// ---- labels

export type Anchor = { dx: number; dy: number; h: "l" | "c" | "r"; v: "t" | "m" | "b" };

export type LabelIn = {
  key: string;
  lines: string[];
  x: number;
  y: number;
  size: number;
  /** Lower places first. */
  rank: number;
  anchors: Anchor[];
  /** Extra tracking per character, in px. */
  spacing?: number;
  /** Always place: at the first free anchor, else the first anchor kept inside the view. */
  force?: boolean;
  /** The CSS font style and weight it is drawn in ("600", "italic 600"), for measuring. */
  font?: string;
};

/** Width of one line of a label in px. */
export type Measure = (text: string, size: number, spacing?: number, font?: string) => number;

export type Placed = LabelIn & {
  x0: number;
  y0: number;
  w: number;
  h: number;
  lh: number;
  align: "l" | "c" | "r";
};

export type Rect = { x0: number; y0: number; x1: number; y1: number };

/** A serif glyph is about half an em wide on average; capitals nearer two thirds. */
export const textWidth = (text: string, size: number, spacing = 0) =>
  text.length * (size * (/[a-z]/.test(text) ? 0.52 : 0.64) + spacing);

/** Word-wrap to `n` characters a line, at most `max` lines, the last one ellipsed. */
export function wrap(text: string, n: number, max = 2) {
  const lines: string[] = [];
  let cur = "";

  for (const w of text.split(/\s+/).filter(Boolean)) {
    if (cur && `${cur} ${w}`.length > n) {
      lines.push(cur);
      cur = w;
    } else cur = cur ? `${cur} ${w}` : w;
  }

  if (cur) lines.push(cur);

  if (lines.length > max) {
    lines.length = max;
    lines[max - 1] = `${lines[max - 1].replace(/[\s,;:]+$/, "")}…`;
  }

  return lines;
}

const norm = (lines: string[]) => lines.join(" ").replace(/…$/, "").trim().toLowerCase();

/** Place labels in rank order, trying each anchor until one fits inside `view` (when given)
 * and clear of `blocked` and earlier labels. A name already placed is not placed again, so the
 * largest instance of a repeated name wins; pass one `names` set to several passes so a later
 * pass never repeats an earlier one. */
export function placeLabels(
  items: LabelIn[],
  blocked: Rect[] = [],
  view?: { w: number; h: number },
  measure: Measure = textWidth,
  names = new Set<string>(),
): Placed[] {
  const rects: Rect[] = [...blocked];
  const out: Placed[] = [];

  const free = (r: Rect) =>
    (!view || (r.x0 >= 0 && r.y0 >= 0 && r.x1 <= view.w && r.y1 <= view.h)) &&
    rects.every((o) => r.x0 >= o.x1 || r.x1 <= o.x0 || r.y0 >= o.y1 || r.y1 <= o.y0);

  for (const it of [...items].sort((a, b) => a.rank - b.rank || (a.key < b.key ? -1 : 1))) {
    const name = norm(it.lines);

    if (names.has(name)) continue;

    const lh = it.size * 1.18,
      w = Math.max(...it.lines.map((l) => measure(l, it.size, it.spacing, it.font))),
      h = lh * it.lines.length;

    const at = (a: Anchor) => {
      const ax = it.x + a.dx,
        ay = it.y + a.dy;

      return {
        x0: a.h === "l" ? ax : a.h === "r" ? ax - w : ax - w / 2,
        y0: a.v === "t" ? ay : a.v === "b" ? ay - h : ay - h / 2,
        align: a.h,
      };
    };

    const box = (p: { x0: number; y0: number }) => ({
      x0: p.x0 - 3,
      y0: p.y0 - 1,
      x1: p.x0 + w + 3,
      y1: p.y0 + h + 1,
    });

    let pos = it.anchors.map(at).find((p) => free(box(p)));

    // A forced name takes the spot that covers the least of what is already there.
    if (!pos && it.force && it.anchors.length) {
      const onView = (p: { x0: number; y0: number; align: Anchor["h"] }) =>
        view
          ? {
              ...p,
              x0: clamp(p.x0, 4, Math.max(4, view.w - w - 4)),
              y0: clamp(p.y0, 2, Math.max(2, view.h - h - 2)),
            }
          : p;

      const cost = (r: Rect) =>
        rects.reduce(
          (s, o) =>
            s +
            Math.max(0, Math.min(r.x1, o.x1) - Math.max(r.x0, o.x0)) *
              Math.max(0, Math.min(r.y1, o.y1) - Math.max(r.y0, o.y0)),
          0,
        );

      pos = it.anchors
        .map((a) => onView(at(a)))
        .reduce((best, p) => (cost(box(p)) < cost(box(best)) ? p : best));
    }

    if (!pos) continue;
    rects.push(box(pos));
    names.add(name);
    out.push({ ...it, ...pos, w, h, lh });
  }

  return out;
}

/** Name anchors around a point mark of radius `r`: right, left, below, above. */
export const around = (r: number): Anchor[] => [
  { dx: r + 4, dy: 0, h: "l", v: "m" },
  { dx: -r - 4, dy: 0, h: "r", v: "m" },
  { dx: 0, dy: r + 3, h: "c", v: "t" },
  { dx: 0, dy: -r - 3, h: "c", v: "b" },
];
