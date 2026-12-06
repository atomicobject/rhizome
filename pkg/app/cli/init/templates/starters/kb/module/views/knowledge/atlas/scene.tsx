// One frame of the Atlas, drawn from the camera and the places (SPEC-0145 US6), ported from the
// cartography comp: shallows and coasts, political washes, provinces, marsh and fog, highways,
// city plans, every claim as a mark when the street is known (grouped counts otherwise), then
// names in screen pixels, measured and kept clear of each other and of the plates. No state.
import type { ReactNode } from "react";
import type { Counts } from "../vault/model.ts";
import { TAU, boxOf, clamp, hash, inside, polyPath, type Pt } from "./geometry.ts";
import { PLAN, TINTS, UNMAPPED, type Atlas, type City } from "./layout.ts";
import { arc, holds, isOpen, type Highway, type Patch, type Street } from "./claims.ts";
import {
  CLAIM_NAMES_PX,
  CLAIM_READ_PX,
  LEVELS,
  around,
  ground,
  levelDepth,
  marks,
  placeLabels,
  quarters,
  showsAt,
  smooth,
  wrap,
  type Anchor,
  type Ground,
  type LabelIn,
  type Measure,
  type Placed,
  type Rect,
  type TimeWindow,
} from "./lens.ts";
import {
  CityMark,
  GlyphLayers,
  HazardMark,
  LinkMarkGlyph,
  QuarterGlyph,
  RED,
  addGlyph,
  noLayers,
  symbolPx,
  tuft,
} from "./symbols.tsx";
import type { Selection, Xf } from "./view.ts";

export type Terrain = Map<
  string,
  { g: Ground; tufts: Pt[]; fog: { x: number; y: number; r: number }[] }
>;

type Style = { cls: string; alpha: number; color?: string; sel?: string };

type Name = (l: LabelIn, s: Style) => void;

/** A region's ink: its tint darkened on the day chart, lightened on the night one. */
const tintInk = (t: number) =>
  t < 0
    ? "var(--atlas-ink)"
    : `light-dark(rgb(${TINTS[t].map((v) => Math.round(v * 0.5)).join(",")}), rgb(${TINTS[t].map((v) => Math.round(v * 0.7 + 255 * 0.3)).join(",")}))`;

const tintWash = (t: number, a: number) => `rgba(${TINTS[Math.max(0, t)].join(",")},${a})`;

const n0 = (v: number) => v.toLocaleString("en-US");

/** A plan's quarters as arcs: each kind's share of the circle, starting at a seeded angle. */
function sectors(c: City, byKind = c.concept.byKind) {
  const qs = quarters(byKind);
  const n = qs.reduce((s, q) => s + q.count, 0) || 1;
  const shares = qs.map((q) => Math.max(q.count / n, qs.length > 1 ? 0.07 : 1));
  const tot = shares.reduce((s, v) => s + v, 0) || 1;
  let a = (hash(c.id) % 628) / 100;

  return qs.map((q, i) => {
    const a0 = a;
    a += (shares[i] / tot) * TAU;

    return { ...q, a0, end: a, mid: (a0 + a) / 2, n };
  });
}

/** A city plan in world units: paper, ring streets, the avenues between its quarters, the
 * wall. An uncharted city (no claims yet) is a dashed wall round empty ground. `byKind` is
 * what stands in it: the claims drawn there when the street is known. */
function Plan({
  c,
  alpha,
  k,
  rings,
  byKind,
}: {
  c: City;
  alpha: number;
  k: number;
  rings: number;
  byKind: Counts;
}) {
  const qs = sectors(c, byKind);
  const empty = c.concept.members <= 0;

  const at = (r: number, a: number) =>
    `${c.x + c.R * r * Math.cos(a)},${c.y + c.R * r * Math.sin(a)}`;

  const streets = smooth(40, 90, c.R * k);

  return (
    <g opacity={alpha} pointerEvents="none">
      <circle
        cx={c.x}
        cy={c.y}
        r={c.R}
        fill="var(--atlas-paper)"
        fillOpacity={empty ? 0.3 : 0.66}
      />
      {streets > 0.02 && (
        <g className="atlas-streets" opacity={streets}>
          {Array.from({ length: Math.max(0, rings - 1) }, (_, j) => (
            <circle
              key={j}
              cx={c.x}
              cy={c.y}
              r={PLAN.r0 + (j + 0.5) * PLAN.dr}
              vectorEffect="non-scaling-stroke"
            />
          ))}
          {qs.length > 1 &&
            qs.map((q) => (
              <path
                key={q.id}
                d={`M${at(PLAN.r0 / c.R / 1.6, q.a0)}L${at(1, q.a0)}`}
                vectorEffect="non-scaling-stroke"
              />
            ))}
        </g>
      )}
      <circle
        cx={c.x}
        cy={c.y}
        r={c.R}
        className="atlas-wall"
        strokeDasharray={empty ? "4 3" : undefined}
        vectorEffect="non-scaling-stroke"
      />
    </g>
  );
}

/** Street names round an open plan: each quarter's name and count, from the claims drawn when
 * the street is known, else from the concept's counts. */
function streetNames(
  c: City,
  k: number,
  S: (x: number, y: number) => Pt,
  alpha: number,
  name: Name,
  compact: boolean,
  byKind?: Counts,
  risksOpen?: number,
) {
  const Rpx = c.R * k;

  if (Rpx < 80) return;

  for (const q of sectors(c, byKind)) {
    const [lx, ly] = S(c.x + c.R * Math.cos(q.mid), c.y + c.R * Math.sin(q.mid));

    // Beside the wall at the quarter's middle, else further along the rim within the quarter;
    // on a phone, where the rim runs off the screen, also just inside the wall.
    const rim = (d: number, f: number, inset: boolean): Anchor => {
      const a = q.mid + d,
        cx = Math.cos(a),
        cy = Math.sin(a);
      const [px, py] = S(c.x + c.R * f * cx, c.y + c.R * f * cy);
      const sgn = inset ? -1 : 1;

      return {
        dx: px - lx + sgn * cx * 8,
        dy: py - ly + sgn * cy * 10,
        h: cx * sgn > 0.35 ? "l" : cx * sgn < -0.35 ? "r" : "c",
        v: cy * sgn > 0.5 ? "t" : cy * sgn < -0.5 ? "b" : "m",
      };
    };

    const half = (q.end - q.a0) / 2;
    const along = [0, 0.4, -0.4, 0.75, -0.75].map((f) => f * half);
    const anchors = [
      ...along.map((d) => rim(d, 1, false)),
      ...(compact ? along.map((d) => rim(d, 0.97, true)) : []),
    ];
    const label =
      q.id === "risks" && risksOpen !== undefined && risksOpen < q.count
        ? `Risks raised · ${n0(q.count)}, ${n0(risksOpen)} open`
        : `${q.label} · ${n0(q.count)}`;

    name(
      {
        key: `q:${c.id}:${q.id}`,
        lines: [label],
        x: lx,
        y: ly,
        size: 12.5,
        rank: 30,
        font: "italic 600",
        anchors,
      },
      { cls: "atlas-name atlas-name-street", alpha: alpha * smooth(80, 130, Rpx) },
    );
  }
}

/** Each quarter of an open plan collapsed to one glyph with its count: the grouped-count
 * drawing, used when the street is too big to draw claim by claim. */
function planQuarters(
  c: City,
  k: number,
  S: (x: number, y: number) => Pt,
  alpha: number,
): ReactNode {
  const Rpx = c.R * k;

  return (
    <g key={`q:${c.id}`} opacity={alpha} pointerEvents="none">
      {sectors(c).map((q) => {
        const cx = Math.cos(q.mid),
          cy = Math.sin(q.mid);

        const [x, y] = S(c.x + c.R * 0.6 * cx, c.y + c.R * 0.6 * cy);
        const s = clamp(3 + 1.6 * Math.sqrt(q.count), 4, Math.max(4, Rpx * 0.12));

        return (
          <g key={q.id}>
            <QuarterGlyph
              x={x}
              y={y}
              s={s}
              id={q.id}
              angle={q.id === "open" ? 0 : (q.mid * 180) / Math.PI + 90}
            />
            {Rpx > 60 && (
              <text x={x} y={y + s + 11} className="atlas-qcount">
                {n0(q.count)}
              </text>
            )}
          </g>
        );
      })}
    </g>
  );
}

/** The ground, in world units: soft ground and marsh as soft-edged patches under the claims
 * that stand on them (each group composited once, so overlaps merge rather than darken), fog
 * over open questions. Grouped (no street), each region's coast takes a
 * fringe of soft ground and marsh as wide as its share of hypotheses and guesses. */
function Ground({
  atlas,
  fringe,
  patches,
  seen,
  fog,
}: {
  atlas: Atlas;
  fringe: boolean;
  patches: Patch[];
  seen: (x: number, y: number, r?: number) => boolean;
  fog: number;
}) {
  const near = patches.filter((p) => seen(p.x, p.y, p.r));

  return (
    <>
      {fringe && (
        <g pointerEvents="none">
          {atlas.territories.map((tr, i) => {
            const st = tr.area?.stats;

            if (tr.depth !== 0 || !tr.coast || !st) return null;
            const g = ground(st.byConfidence);

            if (!g.n) return null;

            return (
              <g key={tr.id} clipPath={`url(#atlas-coast-${i})`} fill="none">
                <path
                  d={tr.coast.path}
                  stroke="var(--atlas-marsh)"
                  strokeOpacity={0.15}
                  strokeWidth={180 * ((g.guess + g.hypothesis) / g.n)}
                />
                <path
                  d={tr.coast.path}
                  stroke="var(--atlas-marsh)"
                  strokeOpacity={0.34}
                  strokeWidth={180 * (g.guess / g.n)}
                />
              </g>
            );
          })}
        </g>
      )}
      <g pointerEvents="none" clipPath="url(#atlas-land)">
        {(["soft", "marsh"] as const).map((kind) => (
          <g key={kind} opacity={kind === "soft" ? 0.17 : 0.36}>
            {near
              .filter((p) => p.kind === kind)
              .map((p, i) => (
                <circle key={i} cx={p.x} cy={p.y} r={p.r} fill="url(#atlas-patch)" />
              ))}
          </g>
        ))}
        {fog > 0.02 &&
          near
            .filter((p) => p.kind === "fog")
            .map((p, i) => (
              <circle key={i} cx={p.x} cy={p.y} r={p.r} fill="url(#atlas-fog)" opacity={fog} />
            ))}
      </g>
    </>
  );
}

function Graticule({ w, h, t }: { w: number; h: number; t: Xf }) {
  const step = 200 * t.k;

  if (step < 24) return null;
  let d = "";

  for (let sx = ((t.x % step) + step) % step; sx < w; sx += step) d += `M${sx},0V${h}`;

  for (let sy = ((t.y % step) + step) % step; sy < h; sy += step) d += `M0,${sy}H${w}`;

  return <path d={d} className="atlas-graticule" pointerEvents="none" />;
}

function Names({ placed, styles }: { placed: Placed[]; styles: Map<string, Style> }) {
  return (
    <g>
      {placed.map((p) => {
        const st = styles.get(p.key) ?? { cls: "atlas-name", alpha: 1 };

        if (st.alpha <= 0.02) return null;
        const x = p.align === "l" ? p.x0 : p.align === "r" ? p.x0 + p.w : p.x0 + p.w / 2;

        return (
          <text
            key={p.key}
            className={st.cls}
            data-sel={st.sel}
            textAnchor={p.align === "l" ? "start" : p.align === "r" ? "end" : "middle"}
            style={{
              fontSize: p.size,
              letterSpacing: p.spacing ? `${p.spacing}px` : undefined,
              fill: st.color,
              opacity: st.alpha,
            }}
          >
            {p.lines.map((line, i) => (
              <tspan key={i} x={x} y={p.y0 + p.lh * (i + 0.5)} dominantBaseline="central">
                {line}
              </tspan>
            ))}
          </text>
        );
      })}
    </g>
  );
}

const curve = ([s, c, e]: [Pt, Pt, Pt]) =>
  `M${s[0].toFixed(1)},${s[1].toFixed(1)}Q${c[0].toFixed(1)},${c[1].toFixed(1)} ${e[0].toFixed(1)},${e[1].toFixed(1)}`;

/** Half-size in px of a claim's mark: it grows with the plan, so a city's claims read as
 * stipple from afar and as glyphs up close. */
export const claimPx = (k: number) => clamp(0.34 * PLAN.ds * k, 1.4, 7);

const monthOf = (iso: string | null) => (iso && /^\d{4}-\d{2}/.test(iso) ? iso.slice(0, 7) : null);

const f1 = (v: number) => Math.round(v * 10) / 10;

/** A filled dot as path data, so thousands share one path. */
const dotAt = (x: number, y: number, r: number) =>
  `M${f1(x - r)},${f1(y)}a${r},${r} 0 1,0 ${f1(2 * r)},0a${r},${r} 0 1,0 ${f1(-2 * r)},0`;

export function Scene({
  atlas,
  street,
  ways,
  lens,
  sel,
  t,
  w,
  h,
  k0,
  fades,
  terrain,
  blocked,
  measure,
}: {
  atlas: Atlas;
  street: Street | null;
  ways: Highway[];
  lens: TimeWindow;
  sel: Selection;
  t: Xf;
  w: number;
  h: number;
  k0: number;
  fades: Map<string, number>;
  terrain: Terrain;
  /** Screen rectangles the plates cover; names keep off them. */
  blocked: Rect[];
  measure: Measure;
}) {
  const k = t.k,
    z = k / k0,
    depth = levelDepth(z);

  const S = (x: number, y: number): Pt => [x * k + t.x, y * k + t.y];
  const fade = (id: string) => fades.get(id) ?? 1;
  const m = marks(atlas, { ...t, w, h, k0 });
  const coastIndex = new Map(atlas.territories.map((tr, i) => [tr.id, i]));
  const selArea = sel?.kind === "area" ? atlas.byId.get(sel.id) : undefined;
  const selCity = sel?.kind === "city" ? atlas.cityById.get(sel.id) : undefined;
  const selClaim = sel?.kind === "claim" ? street?.byPath.get(sel.id) : undefined;

  const x0 = -t.x / k - 20 / k,
    y0 = -t.y / k - 20 / k,
    x1 = (w - t.x) / k + 20 / k,
    y1 = (h - t.y) / k + 20 / k;

  const seen = (x: number, y: number, r = 0) =>
    x + r > x0 && x - r < x1 && y + r > y0 && y - r < y1;

  // With the whole street known every visible city is drawn as a plan; otherwise the
  // grouped-count marks decide which open, and a place loaded on its own (past the cap) draws
  // its claims inside them.
  const full = !!street && !street.only;
  const plans = full ? atlas.cities.filter((c) => seen(c.x, c.y, c.R) && c.R * k >= 7) : m.plans;

  const symbols = full ? atlas.cities.filter((c) => seen(c.x, c.y, c.R) && c.R * k < 7) : m.cities;

  const drawn = [...plans, ...symbols];
  const isPlan = new Set(plans);

  // What stands in a city: the claims drawn there, else (grouped) the concept's own counts.
  const kinds = (c: City): Counts =>
    street && holds(street, c.id) ? (street.kinds.get(c.id) ?? {}) : c.concept.byKind;

  const labels: LabelIn[] = [];
  const styles = new Map<string, Style>();

  const name: Name = (l, s) => {
    labels.push(l);
    styles.set(l.key, s);
  };

  // Names in priority order: regions, provinces, cities by class, then street names, claims.
  const regA = 1 - smooth(2.6, 5, z);

  // Region names sit in open sea: a spot is offshore when no part of the name covers land.
  const coasts = atlas.territories.flatMap((o) => (o.coast ? [o.coast.pts] : []));

  const offshore = (rx0: number, ry0: number, rw: number, rh: number) => {
    for (const fx of [0, 0.25, 0.5, 0.75, 1])
      for (const fy of [0, 0.5, 1]) {
        const p: Pt = [(rx0 + fx * rw - t.x) / k, (ry0 + fy * rh - t.y) / k];

        if (coasts.some((c) => inside(c, p))) return false;
      }

    return true;
  };

  const compact = w < 520;

  for (const tr of atlas.territories) {
    const title = tr.area?.title ?? "Not in any area";

    if (tr.depth === 0 && tr.coast) {
      const a = tr === selArea ? Math.max(regA, 1 - smooth(5, 9, z)) : regA;

      if (a <= 0.02) continue;

      // Tracked capitals in the sea beside the island, wrapped to about its width: above the
      // coast, else below it, nudged sideways if need be, else across the middle.
      const uncharted = tr.id === UNMAPPED;
      const size = uncharted
          ? 14
          : compact
            ? clamp(11 * Math.sqrt(z), 11, 18)
            : clamp(15 * Math.sqrt(z), 14, 26),
        spacing = uncharted ? 0 : size * (compact ? 0.16 : 0.26);

      const b = boxOf([tr.coast.pts]);
      const [x, top] = S(tr.label[0], b.y0);
      const [, bottom] = S(tr.label[0], b.y1);
      const [, mid] = S(tr.label[0], tr.label[1]);
      const text = uncharted ? title : title.toUpperCase();
      const room = Math.max(140, (b.x1 - b.x0) * k * 1.25);
      const font = uncharted ? "italic 600" : "600";

      // The fewest lines that find open sea, within half again the island's width; else the
      // fewest that fit its width, across the middle.
      const seaFor = (lines: string[]) => {
        const lw = Math.max(...lines.map((l) => measure(l, size, spacing, font))),
          lh = size * 1.18 * lines.length;
        const out: Anchor[] = [];

        if (lw > room * 1.5) return { lw, out };

        // Above its own coast first, so each name reads as the island below it.
        for (const dy of [-4, -16])
          for (const dx of [0, -0.3 * lw, 0.3 * lw])
            if (offshore(x + dx - lw / 2, top + dy - lh, lw, lh))
              out.push({ dx, dy, h: "c", v: "b" });

        for (const dy of [4, 16])
          for (const dx of [0, -0.3 * lw, 0.3 * lw])
            if (offshore(x + dx - lw / 2, bottom + dy, lw, lh))
              out.push({ dx, dy: bottom - top + dy, h: "c", v: "t" });

        return { lw, out };
      };

      const tries = [1, 2, 3].map((n) => {
        const lines = wrap(text, Math.max(6, Math.ceil(text.length / n)), 3);

        return { lines, ...seaFor(lines) };
      });

      const pick =
        tries.find((tr) => tr.out.length) ?? tries.find((tr) => tr.lw <= room) ?? tries[2];
      const lines = pick.lines;
      const anchors: Anchor[] = [
        ...pick.out,
        ...[0, -26, 26, -52, 52].map((dy): Anchor => ({
          dx: 0,
          dy: mid - top + dy,
          h: "c",
          v: "m",
        })),
      ];
      name(
        {
          key: `a:${tr.id}`,
          lines,
          x,
          y: top,
          size,
          rank: tr === selArea ? -2 : 0,
          spacing,
          font,
          // Regions are named first and always at the whole-atlas view, phone included.
          force: z < 1.6,
          anchors,
        },
        {
          cls: uncharted ? "atlas-name atlas-name-uncharted" : "atlas-name atlas-name-region",
          alpha: a * fade(tr.id),
          color: tintInk(tr.tint),
          sel: tr.area ? `area:${tr.id}` : undefined,
        },
      );

      if (tr.unwritten && !uncharted)
        name(
          {
            key: `u:${tr.id}`,
            lines: ["Not written yet"],
            x,
            y: mid,
            size: 13,
            rank: 1,
            font: "italic",
            anchors: [0, 22, -22, 44].map((dy): Anchor => ({ dx: 0, dy, h: "c", v: "m" })),
          },
          { cls: "atlas-name atlas-name-uncharted", alpha: a * 0.85 },
        );

      continue;
    }

    const a =
      tr.depth === 1
        ? smooth(1.3, 1.8, z) * (1 - smooth(14, 22, z))
        : smooth(LEVELS[1].z, 3.2, z) * (1 - smooth(20, 30, z));

    if (a <= 0.02 && tr !== selArea) continue;
    const [x, y] = S(tr.label[0], tr.label[1]);
    name(
      {
        key: `a:${tr.id}`,
        lines: wrap(tr.unwritten ? `${title} (not written yet)` : title, 24, 2),
        x,
        y,
        size: tr.depth === 1 ? 14 : 13,
        rank: tr === selArea ? -1 : 2 + tr.depth,
        font: "italic 600",
        force: tr === selArea,
        anchors: [0, 24, -24, 48, -48, 72, -72].flatMap((dy) =>
          [0, -70, 70].map((dx): Anchor => ({ dx, dy, h: "c", v: "m" })),
        ),
      },
      {
        cls: "atlas-name atlas-name-province",
        alpha: (tr === selArea ? 1 : a) * fade(tr.id),
        color: tintInk(tr.tint),
        sel: `area:${tr.id}`,
      },
    );
  }

  const onView = (x: number, y: number, m = 0) =>
    x >= m &&
    y >= m &&
    x <= w - m &&
    y <= h - m &&
    !blocked.some((b) => x >= b.x0 - m && x <= b.x1 + m && y >= b.y0 - m && y <= b.y1 + m);

  // Every city that fits is named: beside its wall, else just inside its top. A phone at the
  // whole-atlas view names only regions and capitals; the rest come in at Region. Grouped, the
  // whole-atlas view names each region's two largest cities, and collisions prune the rest.
  const zs = [0, 0, 1.4, 2.2, 3.6];
  const narrowWorld = compact && z < LEVELS[1].z * 0.85;
  const inSelArea = (c: City) => {
    for (let id: string | null = c.homeId; id; id = atlas.byId.get(id)?.parentId ?? null)
      if (id === selArea?.id) return true;

    return false;
  };
  const leading = new Set<City>();

  if (!street)
    for (const tr of atlas.territories)
      if (tr.depth === 0)
        atlas.cities
          .filter((c) => c.regionId === tr.id && c.concept.members > 0)
          .sort((x, y) => y.concept.members - x.concept.members || (x.id < y.id ? -1 : 1))
          .slice(0, 2)
          .forEach((c) => leading.add(c));

  for (const c of drawn) {
    const plan = isPlan.has(c);

    if (narrowWorld && c.cls > 1 && c !== selCity && !inSelArea(c)) continue;
    const a =
      full || c === selCity || plan || leading.has(c)
        ? 1
        : smooth(zs[c.cls] * 0.92, zs[c.cls] * 1.12 + 0.01, z);

    if (a <= 0.02) continue;
    const [x, y] = S(c.x, c.y);

    // A city off the edge or under a plate is named once it comes into view.
    if (c !== selCity && !onView(x, y)) continue;
    const Rpx = c.R * k;
    const big = plan && Rpx > 60;
    const r = plan ? Rpx : symbolPx(c.cls, z);
    const empty = c.concept.members <= 0;
    name(
      {
        key: `c:${c.id}`,
        lines: big ? [c.concept.title] : wrap(c.concept.title, c.cls <= 2 ? 20 : 22),
        x,
        y,
        size: big ? 17 : (compact ? [0, 13.5, 13, 12.5, 12] : [0, 15.5, 14.5, 13.5, 13])[c.cls],
        rank: c === selCity ? -1 : 10 + c.cls,
        font: empty ? "italic" : c.cls <= 3 || big ? "600" : "400",
        force: c === selCity,
        anchors: plan
          ? [
              { dx: 0, dy: -Rpx - 5, h: "c", v: "b" },
              ...around(Rpx),
              { dx: 0, dy: -Rpx + 4, h: "c", v: "t" },
              { dx: 0, dy: 0, h: "c", v: "m" },
            ]
          : around(r),
      },
      {
        cls: `atlas-name atlas-name-city${c.cls <= 3 || big ? " atlas-name-major" : ""}${empty ? " atlas-name-uncharted" : ""}`,
        alpha: a * fade(`c:${c.id}`),
        color: c === selCity ? RED : undefined,
        sel: `city:${c.id}`,
      },
    );
  }

  // Street names round open plans.
  for (const c of plans) {
    const risksOpen =
      street && holds(street, c.id)
        ? (street.byCity.get(c.id) ?? []).filter((mk) => mk.glyph === "hazard" && isOpen(mk.dot))
            .length
        : undefined;

    streetNames(c, k, S, fade(`c:${c.id}`), name, compact, kinds(c), risksOpen);
  }

  // Claims: every visible claim is a mark; up close each carries its headline.
  const s = claimPx(k);
  const inWin = (iso: string | null) => {
    if (!lens.from && !lens.to) return true;
    const mo = monthOf(iso);

    return !mo || ((!lens.from || mo >= lens.from) && (!lens.to || mo <= lens.to));
  };

  const L = noLayers(),
    Lland = noLayers(),
    Lfaint = noLayers();

  // Below Region the countryside's claims are quiet stipple, risks excepted; their glyphs come
  // in as the land opens up.
  const stippled = 1 - smooth(LEVELS[1].z * 0.7, LEVELS[1].z, z);
  let stipple = "";
  let claimTufts = "";
  const claimNames = PLAN.ds * k >= CLAIM_NAMES_PX;
  const claimRects: Rect[] = [];

  if (street)
    for (const mk of street.marks) {
      if (!seen(mk.x, mk.y, 4)) continue;

      // Loaded on its own, a city's claims show once it opens as a plan.
      if (!full && mk.cityId && !isPlan.has(atlas.cityById.get(mk.cityId)!)) continue;
      const [x, y] = S(mk.x, mk.y);
      const d = mk.dot;
      const sz = mk.cityId ? s : Math.max(s, 2.2);
      const inside = inWin(mk.when);
      const quiet = !mk.cityId && mk.glyph !== "hazard" && inside;

      if (quiet && stippled > 0.02) stipple += dotAt(x, y, 1.1);

      if (!quiet || stippled < 0.98)
        addGlyph(!inside ? Lfaint : quiet ? Lland : L, mk.glyph, x, y, sz, d.confidence, isOpen(d));

      if (!mk.cityId && d.confidence === "guess" && z < 6 && hash(d.path) % 3 === 0)
        claimTufts += tuft(x + 3, y + sz + 3, 2.6);

      if (claimNames) {
        claimRects.push({ x0: x - sz * 1.3, y0: y - sz * 1.3, x1: x + sz * 1.3, y1: y + sz * 1.3 });
        name(
          {
            key: `k:${d.path}`,
            lines: wrap(d.title, 22, 2),
            x,
            y,
            size: 12,
            rank:
              40 +
              (mk.glyph === "flag"
                ? 0
                : mk.glyph === "hazard"
                  ? 1
                  : mk.glyph === "crossroads"
                    ? 2
                    : 3),
            font: mk.glyph === "crossroads" ? "italic" : "400",
            force: d.path === sel?.id,
            anchors: [
              { dx: 0, dy: sz * 1.3 + 2, h: "c", v: "t" },
              { dx: 0, dy: -sz * 1.3 - 3, h: "c", v: "b" },
              ...around(sz * 1.3),
            ],
          },
          {
            cls: `atlas-name atlas-name-claim${mk.glyph === "hazard" ? " atlas-name-risk" : ""}`,
            alpha:
              d.path === sel?.id
                ? 1
                : smooth(CLAIM_NAMES_PX, CLAIM_READ_PX, PLAN.ds * k) * (inside ? 1 : 0.4),
            color: d.path === sel?.id ? RED : undefined,
            sel: `claim:${d.path}`,
          },
        );
      }
    }

  // Names keep off the plates, the claims up close, and the open city plans (three bands that
  // hug each ring, so street names can still sit just outside it). A city well inside the open
  // map with no room left beside its own wall is then named over a neighbour's plan, and as a
  // last resort anyway.
  // Without the street, each area's hazard and its count keep names off them too.
  const hazards = full ? [] : m.hazards.filter((hz) => !street?.only?.areas.has(hz.id));
  const hazardRects = hazards.map((hz) => {
    const [x, y] = S(hz.x, hz.y),
      r = 5 + 2.2 * Math.log2(1 + hz.count);

    return {
      x0: x - r - 2,
      y0: y - r - 2,
      x1: x + r + 6 + 8 * String(hz.count).length,
      y1: y + r + 2,
    };
  });

  const taken = new Set<string>();
  const first = placeLabels(
    labels,
    [
      ...blocked,
      ...claimRects,
      ...hazardRects,
      ...(street && claimNames
        ? []
        : plans.flatMap((c) => {
            const [x, y] = S(c.x, c.y),
              r = c.R * k;

            return [
              [0.9, 0.42],
              [0.42, 0.9],
              [0.7, 0.7],
            ].map(([a, b]) => ({ x0: x - a * r, y0: y - b * r, x1: x + a * r, y1: y + b * r }));
          })),
    ],
    { w, h },
    measure,
    taken,
  );

  // Second pass, off the plans' bands: a city still unnamed is named anyway, and a street name
  // may sit just inside its own wall.
  const done = new Set(first.map((p) => p.key));
  const placed = [
    ...first,
    ...placeLabels(
      labels
        .filter(
          (l) =>
            !done.has(l.key) &&
            ((l.key.startsWith("c:") && onView(l.x, l.y, 16)) || l.key.startsWith("q:")),
        )
        .map((l) => (l.key.startsWith("c:") ? { ...l, force: true } : l)),
      [
        ...blocked,
        ...claimRects,
        ...hazardRects,
        ...first.map((p) => ({
          x0: p.x0 - 3,
          y0: p.y0 - 1,
          x1: p.x0 + p.w + 3,
          y1: p.y0 + p.h + 1,
        })),
      ],
      { w, h },
      measure,
      taken,
    ),
  ];

  const tufts = drawn
    .flatMap((c) => (terrain.get(c.id)?.tufts ?? []).filter((_, i) => z >= 1.6 || i % 2 === 0))
    .map(([x, y]) => tuft(...S(x, y), 4))
    .join("");

  const windowed = !!(lens.from || lens.to);

  // Roads: a selection shows the claims that tie its cities to others.
  const near = new Set<string>(
    selCity
      ? [selCity.id]
      : selClaim
        ? selClaim.dot.conceptIds
        : selArea
          ? atlas.cities
              .filter((c) => {
                for (
                  let id: string | null = c.homeId;
                  id;
                  id = atlas.byId.get(id)?.parentId ?? null
                )
                  if (id === selArea.id) return true;

                return false;
              })
              .map((c) => c.id)
          : [],
  );

  const roads =
    street && near.size
      ? street.roads.filter((r) => near.has(r.a) || near.has(r.b)).slice(0, 40)
      : [];
  const topRoad = Math.max(1, ...roads.map((r) => r.w));
  const topWay = Math.max(1, ...ways.map((r) => r.w));

  return (
    <>
      <defs>
        <radialGradient id="atlas-marsh">
          <stop offset="0" style={{ stopColor: "var(--atlas-marsh)", stopOpacity: 0.72 }} />
          <stop offset="0.7" style={{ stopColor: "var(--atlas-marsh)", stopOpacity: 0.5 }} />
          <stop offset="1" style={{ stopColor: "var(--atlas-marsh)", stopOpacity: 0 }} />
        </radialGradient>
        <radialGradient id="atlas-patch">
          <stop offset="0" style={{ stopColor: "var(--atlas-marsh)", stopOpacity: 1 }} />
          <stop offset="0.6" style={{ stopColor: "var(--atlas-marsh)", stopOpacity: 0.85 }} />
          <stop offset="1" style={{ stopColor: "var(--atlas-marsh)", stopOpacity: 0 }} />
        </radialGradient>
        <radialGradient id="atlas-fog">
          <stop offset="0" style={{ stopColor: "var(--atlas-fog)", stopOpacity: 0.82 }} />
          <stop offset="0.55" style={{ stopColor: "var(--atlas-fog)", stopOpacity: 0.45 }} />
          <stop offset="1" style={{ stopColor: "var(--atlas-fog)", stopOpacity: 0 }} />
        </radialGradient>
        {atlas.territories.map((tr, i) =>
          tr.coast ? (
            <clipPath key={tr.id} id={`atlas-coast-${i}`}>
              <path d={tr.coast.path} />
            </clipPath>
          ) : null,
        )}
        <clipPath id="atlas-land">
          {atlas.territories.map((tr) =>
            tr.coast ? <path key={tr.id} d={tr.coast.path} /> : null,
          )}
        </clipPath>
      </defs>
      <rect width={w} height={h} fill="var(--atlas-sea)" />
      <Graticule w={w} h={h} t={t} />
      <g transform={`translate(${t.x} ${t.y}) scale(${k})`}>
        {[58, 38, 20].map((sw, i) =>
          atlas.territories.map((tr) =>
            tr.coast && !tr.unwritten ? (
              <path
                key={`${sw}:${tr.id}`}
                d={tr.coast.path}
                fill="none"
                stroke={`var(--atlas-shallow-${i + 1})`}
                strokeWidth={sw}
                pointerEvents="none"
              />
            ) : null,
          ),
        )}
        {atlas.territories.map((tr, i) => {
          if (!tr.coast) return null;
          const uncharted = tr.unwritten;

          return (
            <g key={tr.id} opacity={fade(tr.id)}>
              <path
                d={tr.coast.path}
                className={uncharted ? "atlas-land atlas-land-uncharted" : "atlas-land"}
                data-sel={tr.area && depth === 0 ? `area:${tr.id}` : undefined}
              />
              {tr.tint >= 0 && (
                <g clipPath={`url(#atlas-coast-${i})`} pointerEvents="none">
                  <path
                    d={tr.coast.path}
                    fill="none"
                    stroke={tintWash(tr.tint, uncharted ? 0.1 : 0.2)}
                    strokeWidth={84}
                  />
                  <path
                    d={tr.coast.path}
                    fill="none"
                    stroke={tintWash(tr.tint, uncharted ? 0.15 : 0.3)}
                    strokeWidth={26}
                  />
                </g>
              )}
              <path
                d={tr.coast.path}
                className="atlas-coast"
                strokeDasharray={uncharted ? "5 4" : undefined}
                vectorEffect="non-scaling-stroke"
                pointerEvents="none"
              />
            </g>
          );
        })}
        {atlas.territories.map((tr) => {
          if (tr.depth === 0) return null;
          const visible = tr.depth === 1 ? 1 : smooth(1.8, LEVELS[1].z, z);

          if (visible <= 0.02) return null;
          const clickable = showsAt(tr, depth);
          const d = polyPath(tr.cell);

          return (
            <g key={tr.id} clipPath={`url(#atlas-coast-${coastIndex.get(tr.regionId)})`}>
              <path
                d={d}
                fill={clickable ? "transparent" : "none"}
                data-sel={clickable ? `area:${tr.id}` : undefined}
                className="atlas-border"
                strokeOpacity={visible * (tr.depth === 1 ? 0.7 : 0.45)}
                strokeDasharray={tr.unwritten ? "3 4" : tr.depth === 1 ? "6 3 1.5 3" : "2 3"}
                vectorEffect="non-scaling-stroke"
                pointerEvents={clickable ? undefined : "none"}
              />
              {windowed && (
                <path
                  d={d}
                  fill="var(--atlas-sea)"
                  opacity={(1 - fade(tr.id)) * 0.6 * visible}
                  pointerEvents="none"
                />
              )}
            </g>
          );
        })}
        <Ground
          atlas={atlas}
          fringe={!full}
          patches={street?.patches ?? []}
          seen={seen}
          fog={0.6 * (1 - 0.7 * smooth(LEVELS[2].z, LEVELS[3].z, z))}
        />
        {drawn.map((c) => {
          const g = terrain.get(c.id)?.g;

          return g && g.marsh > 0.02 ? (
            <circle
              key={c.id}
              cx={c.x}
              cy={c.y}
              r={c.R * 1.3 + 24}
              fill="url(#atlas-marsh)"
              opacity={g.marsh * fade(`c:${c.id}`)}
              pointerEvents="none"
            />
          ) : null;
        })}
        <g pointerEvents="none" fill="none">
          {ways.map((e) => {
            const d = curve(arc(e.from, e.to, 0, 0, `${e.a}|${e.b}`));
            const wt = (compact ? 0.55 : 0.7) + (compact ? 0.5 : 0.9) * Math.sqrt(e.w / topWay);

            return (
              <g key={`${e.a}|${e.b}`}>
                <path
                  d={d}
                  className="atlas-highway-case"
                  strokeWidth={3.4 * wt}
                  vectorEffect="non-scaling-stroke"
                />
                <path
                  d={d}
                  className="atlas-highway"
                  strokeWidth={1.7 * wt}
                  vectorEffect="non-scaling-stroke"
                />
              </g>
            );
          })}
          {roads.map((r) => {
            const a = atlas.cityById.get(r.a)!,
              b = atlas.cityById.get(r.b)!;

            return (
              <path
                key={`${r.a}|${r.b}`}
                d={curve(arc([a.x, a.y], [b.x, b.y], a.R, b.R, `${r.a}|${r.b}`))}
                className="atlas-road"
                strokeWidth={1 + Math.sqrt(r.w / topRoad) * 1.4}
                vectorEffect="non-scaling-stroke"
              />
            );
          })}
          {selClaim &&
            selClaim.dot.conceptIds.map((id) => {
              const c = atlas.cityById.get(id);

              return c && c.id !== selClaim.cityId ? (
                <path
                  key={id}
                  d={curve(
                    arc(
                      [selClaim.x, selClaim.y],
                      [c.x, c.y],
                      4 / k,
                      c.R,
                      `${selClaim.dot.path}|${id}`,
                    ),
                  )}
                  className="atlas-road"
                  strokeWidth={1.4}
                  vectorEffect="non-scaling-stroke"
                />
              ) : null;
            })}
        </g>
        {plans.map((c) => (
          <Plan
            key={c.id}
            c={c}
            k={k}
            rings={holds(street, c.id) ? Math.ceil((c.R - 7 - PLAN.r0) / PLAN.dr) + 1 : 3}
            alpha={fade(`c:${c.id}`)}
            byKind={kinds(c)}
          />
        ))}
        {drawn.flatMap((c) => {
          const a = 0.82 * (1 - 0.8 * smooth(70, 300, c.R * k));

          return (terrain.get(c.id)?.fog ?? []).map((f, i) => (
            <circle
              key={`${c.id}:${i}`}
              cx={f.x}
              cy={f.y}
              r={f.r}
              fill="url(#atlas-fog)"
              opacity={a}
              pointerEvents="none"
            />
          ));
        })}
        {selArea && (
          <path
            d={selArea.coast?.path ?? polyPath(selArea.cell)}
            clipPath={
              selArea.coast ? undefined : `url(#atlas-coast-${coastIndex.get(selArea.regionId)})`
            }
            className="atlas-selected"
            vectorEffect="non-scaling-stroke"
            pointerEvents="none"
          />
        )}
      </g>
      <path d={tufts + claimTufts} className="atlas-tufts" pointerEvents="none" />
      {m.links.map((l) => {
        const [x, y] = S(l.x, l.y);

        return (
          <g key={`${l.conceptId}@${l.areaId}`} data-sel={`city:${l.conceptId}`}>
            <circle cx={x} cy={y} r={8} fill="transparent" />
            <LinkMarkGlyph x={x} y={y} />
          </g>
        );
      })}
      {drawn.map((c) => {
        const [x, y] = S(c.x, c.y);
        const plan = isPlan.has(c);
        const sz = plan ? Math.min(symbolPx(2, z), c.R * k * 0.1) : symbolPx(c.cls, z);

        return (
          <g key={c.id} data-sel={`city:${c.id}`} className="atlas-city">
            <circle cx={x} cy={y} r={plan ? c.R * k : Math.max(sz + 6, 10)} fill="transparent" />
            {(full ? !plan : !(plan && holds(street, c.id))) && (
              <CityMark x={x} y={y} s={sz} cls={plan ? 2 : c.cls} opacity={fade(`c:${c.id}`)} />
            )}
            {c === selCity && (
              <circle
                cx={x}
                cy={y}
                r={plan ? c.R * k + 4 : sz + 5}
                fill="none"
                stroke={RED}
                strokeWidth={2}
              />
            )}
          </g>
        );
      })}
      {!full &&
        m.plans
          .filter((c) => !holds(street, c.id))
          .map((c) => planQuarters(c, k, S, fade(`c:${c.id}`)))}
      {street && <GlyphLayers L={Lfaint} w={s > 3 ? 1.1 : 0.8} opacity={0.3} />}
      {stipple && (
        <path d={stipple} className="atlas-stipple" opacity={stippled} pointerEvents="none" />
      )}
      {street && <GlyphLayers L={Lland} w={s > 3 ? 1.1 : 0.8} opacity={1 - stippled} />}
      {street && <GlyphLayers L={L} w={s > 3 ? 1.1 : 0.8} />}
      {selClaim &&
        (() => {
          const [x, y] = S(selClaim.x, selClaim.y);

          return (
            <circle cx={x} cy={y} r={Math.max(7, s * 2)} fill="none" stroke={RED} strokeWidth={2} />
          );
        })()}
      {hazards.map((hz) => {
        const [x, y] = S(hz.x, hz.y);

        return (
          <g key={hz.id} data-sel={`area:${hz.id}`} className="atlas-city">
            <title>{`${n0(hz.count)} open ${hz.count === 1 ? "risk" : "risks"}`}</title>
            <HazardMark x={x} y={y} count={hz.count} />
          </g>
        );
      })}
      <Names placed={placed} styles={styles} />
    </>
  );
}

/** The claim nearest a screen point within `slop` px, for clicks at street level. */
export function claimAt(street: Street, t: Xf, px: number, py: number, slop: number) {
  let best: string | null = null,
    bd = slop;

  for (const mk of street.marks) {
    const d = Math.hypot(mk.x * t.k + t.x - px, mk.y * t.k + t.y - py);

    if (d < bd) {
      bd = d;
      best = mk.dot.path;
    }
  }

  return best;
}
