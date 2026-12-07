// One frame of the Atlas, drawn from the camera and the places (SPEC-0145 US6), ported from the
// cartography comp: shallows and coasts, political washes, provinces, marsh and fog, highways,
// city plans, the street's marks (every claim, or a sample of them past the cap), then names in
// screen pixels, measured and kept clear of each other and of the plates. What is named follows
// what is large enough on screen to be read, never a fixed zoom: a region's provinces once the
// region fills the frame, the largest cities in view, a plan's quarters once it opens, a claim
// once its ring is wide enough. No state.
import { useMemo } from "react";
import { areaCite, claimCite, claimsCite, conceptCite, type CiteProps } from "../lib/cite.ts";
import type { ClaimDotVM } from "../vault/model.ts";
import { boxOf, clamp, hash, inside, polyPath, spaceHits, type Pt } from "./geometry.ts";
import { LEVELS, PLAN, TINTS, UNMAPPED, type Atlas, type City, type Territory } from "./layout.ts";
import {
  arc,
  arcs,
  holds,
  isOpen,
  planScale,
  type ClaimMark,
  type Highway,
  type Part,
  type Patch,
  type Street,
} from "./claims.ts";
import {
  CLAIM_NAMES_PX,
  CLAIM_READ_PX,
  around,
  levelDepth,
  placeLabels,
  priority,
  quarterOf,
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
import { RETIRED, UNASSIGNED, splitOf, type CityNb } from "./neighborhoods.ts";
import { isSample } from "./sample.ts";
import {
  CityMark,
  GlyphLayers,
  LinkMarkGlyph,
  RED,
  addGlyph,
  noLayers,
  symbolPx,
  tuft,
  type Layers,
} from "./symbols.tsx";
import type { Selection, Xf } from "./view.ts";

export type Terrain = Map<
  string,
  { g: Ground; tufts: Pt[]; fog: { x: number; y: number; r: number }[] }
>;

type Style = { cls: string; alpha: number; color?: string; sel?: string; cite?: CiteProps };

type Name = (l: LabelIn, s: Style) => void;

const CLAIM_CITE_CACHE = new WeakMap<ClaimDotVM, CiteProps>();

/** Memoized descriptor for a claim mark so pan/zoom frames never re-serialize JSON. */
function cachedClaimCite(d: ClaimDotVM): CiteProps {
  let c = CLAIM_CITE_CACHE.get(d);

  if (!c) {
    c = claimCite(d);
    CLAIM_CITE_CACHE.set(d, c);
  }

  return c;
}

/** A region's ink: its tint darkened on the day chart, lightened on the night one. */
const tintInk = (t: number) =>
  t < 0
    ? "var(--atlas-ink)"
    : `light-dark(rgb(${TINTS[t].map((v) => Math.round(v * 0.5)).join(",")}), rgb(${TINTS[t].map((v) => Math.round(v * 0.7 + 255 * 0.3)).join(",")}))`;

const tintWash = (t: number, a: number) => `rgba(${TINTS[Math.max(0, t)].join(",")},${a})`;

const n0 = (v: number) => v.toLocaleString("en-US");

/** A city plan in world units: paper, ring streets, the avenues between its quarters, the
 * wall. An uncharted city (no claims yet) is a dashed wall round empty ground. `parts` are its
 * quarters, `u` the scale its marks stand at, and `pick` the quarter selected, washed in red. */
function Plan({
  c,
  alpha,
  k,
  u,
  parts,
  pick,
}: {
  c: City;
  alpha: number;
  k: number;
  u: number;
  parts: Part[];
  pick?: string;
}) {
  const qs = arcs(c, parts);
  const picked = qs.find((q) => q.id === pick);
  const rings = Math.ceil((c.R / u - 7 - PLAN.r0) / PLAN.dr) + 1;
  const empty = c.concept.members <= 0;

  const at = (r: number, a: number) =>
    `${c.x + c.R * r * Math.cos(a)},${c.y + c.R * r * Math.sin(a)}`;

  const streets = smooth(40, 90, c.R * k);
  const r0 = (PLAN.r0 * u) / c.R / 1.6;

  return (
    <g opacity={alpha} pointerEvents="none" aria-hidden="true">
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
              r={(PLAN.r0 + (j + 0.5) * PLAN.dr) * u}
              vectorEffect="non-scaling-stroke"
            />
          ))}
          {qs.length > 1 &&
            qs.map((q) => (
              <path
                key={q.id}
                d={`M${at(r0, q.a0)}L${at(1, q.a0)}`}
                vectorEffect="non-scaling-stroke"
              />
            ))}
        </g>
      )}
      {picked && (
        <path
          className="atlas-quarter-sel"
          d={`M${at(r0, picked.a0)}L${at(1, picked.a0)}A${c.R},${c.R} 0 ${picked.end - picked.a0 > Math.PI ? 1 : 0},1 ${at(1, picked.end)}L${at(r0, picked.end)}A${c.R * r0},${c.R * r0} 0 ${picked.end - picked.a0 > Math.PI ? 1 : 0},0 ${at(r0, picked.a0)}Z`}
          vectorEffect="non-scaling-stroke"
        />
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
 * the street is known, else from the concept's counts. A neighborhood's name selects it. */
function streetNames(
  c: City,
  k: number,
  S: (x: number, y: number) => Pt,
  alpha: number,
  name: Name,
  compact: boolean,
  parts: Part[],
  citeQuarter: (q: Part) => CiteProps | undefined,
  risksOpen?: number,
) {
  const Rpx = c.R * k;

  if (Rpx < 80) return;

  for (const q of arcs(c, parts)) {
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

    const style: Style = {
      cls: "atlas-name atlas-name-street",
      alpha: alpha * smooth(80, 130, Rpx),
      cite: citeQuarter(q),
    };

    // A neighborhood's name selects it.
    if (q.pick) style.sel = `quarter:${c.id}|${q.id}`;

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
      style,
    );
  }
}

/** The ground, in world units: soft ground and marsh as soft-edged patches under the claims
 * that stand on them (each group composited once, so overlaps merge rather than darken), fog
 * over open questions. */
function Ground({
  patches,
  seen,
  fog,
}: {
  patches: Patch[];
  seen: (x: number, y: number, r?: number) => boolean;
  fog: number;
}) {
  const near = patches.filter((p) => seen(p.x, p.y, p.r));

  return (
    <g pointerEvents="none" aria-hidden="true" clipPath="url(#atlas-land)">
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
  );
}

function Graticule({ w, h, t }: { w: number; h: number; t: Xf }) {
  const step = 200 * t.k;

  if (step < 24) return null;
  let d = "";

  for (let sx = ((t.x % step) + step) % step; sx < w; sx += step) d += `M${sx},0V${h}`;

  for (let sy = ((t.y % step) + step) % step; sy < h; sy += step) d += `M0,${sy}H${w}`;

  return <path d={d} className="atlas-graticule" pointerEvents="none" aria-hidden="true" />;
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
            {...st.cite}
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

/** Half-size in px of a claim's mark at `ku`, the camera's zoom times the mark's own scale: it
 * grows with the plan, so a city's claims read as stipple from afar and as glyphs up close. */
const claimPx = (ku: number) => clamp(0.34 * PLAN.ds * ku, 1.4, 7);

/** A mark's half-size on screen; out in the countryside it never shrinks below a dot, and one
 * standing for many claims never grows to the size of a claim you can read. */
export const markPx = (mk: ClaimMark, k: number) => {
  const sz = mk.cityId ? claimPx(k * mk.u) : Math.max(claimPx(k * mk.u), 2.2);

  return mk.n > 1 ? Math.min(sz, 4.5) : sz;
};

const monthOf = (iso: string | null) => (iso && /^\d{4}-\d{2}/.test(iso) ? iso.slice(0, 7) : null);

const f1 = (v: number) => Math.round(v * 10) / 10;

/** A filled dot as path data, so thousands share one path. */
const dotAt = (x: number, y: number, r: number) =>
  `M${f1(x - r)},${f1(y)}a${r},${r} 0 1,0 ${f1(2 * r)},0a${r},${r} 0 1,0 ${f1(-2 * r)},0`;

/** Marks that share paint, line width and opacity, drawn as one set of paths. */
type Batch = { L: Layers; w: number; opacity: number };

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
  product = "",
  unfiled = 0,
  nbCity = null,
  quarter,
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
  /** Current product scope ("" = all products), carried in select-for-chat descriptors. */
  product?: string;
  /** Count of claims in no area, carried on the uncharted island's descriptor. */
  unfiled?: number;
  /** The focused city's neighborhoods when drawn split, for street-name descriptors. */
  nbCity?: CityNb | null;
  /** The neighborhood selected in a city, if any. */
  quarter?: { cityId: string; id: string } | null;
}) {
  // Memoized descriptor caches so 60fps pan/zoom frames do zero JSON serialization.
  const territoryCites = useMemo(
    () => new Map<string, CiteProps>(),
    [atlas, street, product, unfiled],
  );
  const cityCites = useMemo(() => new Map<string, CiteProps>(), [atlas, street, product]);
  const quarterCites = useMemo(
    () => new Map<string, CiteProps>(),
    [atlas, street, product, nbCity],
  );
  const nbSplit = useMemo(() => splitOf(nbCity), [nbCity]);

  const citeTerritory = (tr: Territory): CiteProps => {
    let c = territoryCites.get(tr.id);

    if (!c) {
      if (tr.area) {
        c = areaCite(tr.area, { product });
      } else {
        const claims = street
          ? street.marks
              .filter((mk) => mk.areaId === UNMAPPED && !isSample(mk.dot))
              .slice(0, 41)
              .map((mk) => mk.dot.path)
          : [];
        c = claimsCite("Not in any area", {
          claims,
          total: unfiled || claims.length,
          values: { grouping: "unfiled", product },
        });
      }

      territoryCites.set(tr.id, c);
    }

    return c;
  };

  const citeCity = (c: City): CiteProps => {
    let cite = cityCites.get(c.id);

    if (!cite) {
      const real = street && holds(street, c.id);
      const drawnMarks = real
        ? (street.byCity.get(c.id) ?? []).filter((mk) => !isSample(mk.dot))
        : [];
      cite = conceptCite(c.concept, {
        claims: drawnMarks.slice(0, 41).map((mk) => mk.dot.path),
        product,
        context: real ? { drawnHere: drawnMarks.length } : {},
      });
      cityCites.set(c.id, cite);
    }

    return cite;
  };

  const citeQuarter = (c: City, q: Part, risksOpen?: number): CiteProps => {
    const key = `${c.id}|${q.id}|${q.count}|${risksOpen ?? ""}`;
    let cite = quarterCites.get(key);

    if (!cite) {
      if (nbCity && nbCity.concept === c.id) {
        if (q.id === UNASSIGNED) {
          cite = claimsCite(`${c.concept.title} — Unassigned`, {
            claims: nbCity.unassigned.slice(0, 41).map((r) => r.path),
            total: nbCity.unassignedCount,
            owner: c.id,
            values: { grouping: "unassigned neighborhood", drawnHere: q.count, product },
          });
        } else if (q.id === RETIRED) {
          const claims =
            street && holds(street, c.id) && nbSplit
              ? (street.byCity.get(c.id) ?? [])
                  .filter((mk) => !isSample(mk.dot) && nbSplit.of(mk.dot) === RETIRED)
                  .slice(0, 41)
                  .map((mk) => mk.dot.path)
              : [];
          cite = claimsCite(`${c.concept.title} — Withdrawn or superseded`, {
            claims,
            total: q.count,
            owner: c.id,
            values: { grouping: "retired", drawnHere: q.count, product },
          });
        } else {
          const n = nbCity.neighborhoods.find((x) => x.id === q.id);
          cite = n
            ? claimsCite(n.title, {
                claims: n.memberPaths.slice(0, 41),
                total: n.memberCount,
                owner: c.id,
                values: {
                  grouping: "neighborhood",
                  neighborhoodPath: n.path,
                  drawnHere: q.count,
                  claimsByKind: n.kinds,
                  tooBig: n.tooBig || undefined,
                  fresh: n.fresh,
                  product,
                },
              })
            : claimsCite(`${c.concept.title} — ${q.label}`, {
                claims: [],
                total: q.count,
                owner: c.id,
                values: { grouping: "neighborhood", product },
              });
        }
      } else {
        const claims =
          street && holds(street, c.id)
            ? (street.byCity.get(c.id) ?? [])
                .filter((mk) => !isSample(mk.dot) && quarterOf(mk.dot.kind) === q.id)
                .slice(0, 41)
                .map((mk) => mk.dot.path)
            : [];
        cite = claimsCite(`${c.concept.title} — ${q.label}`, {
          claims,
          total: q.count,
          owner: c.id,
          values: {
            grouping: "quarter",
            kinds: q.kinds,
            openRisks: q.id === "risks" ? risksOpen : undefined,
            product,
          },
        });
      }

      quarterCites.set(key, cite);
    }

    return cite;
  };
  const k = t.k,
    z = k / k0,
    depth = levelDepth(z, atlas.levels);
  const [, REGION, CITY, STREET] = atlas.levels.map((l) => l.z);

  const S = (x: number, y: number): Pt => [x * k + t.x, y * k + t.y];
  const fade = (id: string) => fades.get(id) ?? 1;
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

  // Every city in view is drawn: as a plan once its wall is wide enough to see into, else as
  // its class's symbol.
  const visible = atlas.cities.filter((c) => seen(c.x, c.y, c.R));
  const plans = visible.filter((c) => c.R * k >= 7);
  const symbols = visible.filter((c) => c.R * k < 7);
  const drawn = [...plans, ...symbols];
  const isPlan = new Set(plans);

  // A city's quarters: those its drawn claims stand in, else (sampled) its kinds by count.
  const parts = (c: City): Part[] =>
    street && holds(street, c.id) ? (street.quarters.get(c.id) ?? []) : quarters(c.concept.byKind);
  // The scale its marks stand at; an empty plan is ruled for what it would hold.
  const scaleOf = (c: City) => street?.byCity.get(c.id)?.[0]?.u ?? planScale(c, c.concept.members);

  const labels: LabelIn[] = [];
  const styles = new Map<string, Style>();

  const name: Name = (l, s) => {
    labels.push(l);
    styles.set(l.key, s);
  };

  // A place is named by how large it is on screen, whatever the zoom: `span` is a territory's
  // longer side in pixels, and it has `opened` once that fills most of the frame's shorter side.
  const frame = Math.min(w, h);
  const span = new Map(
    atlas.territories.map((tr) => {
      const b = boxOf([tr.coast?.pts ?? tr.cell]);

      return [tr.id, Math.max(b.x1 - b.x0, b.y1 - b.y0) * k];
    }),
  );
  const opened = (id: string | null) => smooth(0.5 * frame, 0.65 * frame, span.get(id ?? "") ?? 0);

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

  // Names in priority order: regions, provinces, cities by class, then street names, claims.
  for (const tr of atlas.territories) {
    const title = tr.area?.title ?? "Not in any area";
    const size = span.get(tr.id) ?? 0;

    if (tr.depth === 0 && tr.coast) {
      // A region is named until it has outgrown the frame; a selected one a while longer.
      const regA = 1 - smooth(1.15 * frame, 2.1 * frame, size);
      const a = tr === selArea ? Math.max(regA, 1 - smooth(2.1 * frame, 3.6 * frame, size)) : regA;

      if (a <= 0.02) continue;

      // Tracked capitals in the sea beside the island, wrapped to about its width: above the
      // coast, else below it, nudged sideways if need be, else across the middle.
      const uncharted = tr.id === UNMAPPED;
      const px = uncharted
          ? 14
          : compact
            ? clamp(11 * Math.sqrt(z), 11, 18)
            : clamp(15 * Math.sqrt(z), 14, 26),
        spacing = uncharted ? 0 : px * (compact ? 0.16 : 0.26);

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
        const lw = Math.max(...lines.map((l) => measure(l, px, spacing, font))),
          lh = px * 1.18 * lines.length;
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
          size: px,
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
          cite: citeTerritory(tr),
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
          { cls: "atlas-name atlas-name-uncharted", alpha: a * 0.85, cite: citeTerritory(tr) },
        );

      continue;
    }

    // A province is named once the place it divides fills the frame, until the camera is
    // deep inside it.
    const a = opened(tr.parentId) * (1 - smooth(4.5 * frame, 7 * frame, size));

    if (a <= 0.02 && tr !== selArea) continue;
    const [x, y] = S(tr.label[0], tr.label[1]);
    name(
      {
        key: `a:${tr.id}`,
        lines: wrap(tr.unwritten ? `${title} (not written yet)` : title, 24, 2),
        x,
        y,
        size: compact ? 12 : tr.depth === 1 ? 14 : 13,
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
        cite: citeTerritory(tr),
      },
    );
  }

  const onView = (x: number, y: number, m = 0) =>
    x >= m &&
    y >= m &&
    x <= w - m &&
    y <= h - m &&
    !blocked.some((b) => x >= b.x0 - m && x <= b.x1 + m && y >= b.y0 - m && y <= b.y1 + m);

  // Cities are named from as far up as they lead, as many as the frame has room for: a
  // region's largest from anywhere, an area's largest once its region fills the frame, the
  // rest once their own area does or their wall is wide enough to carry a name. With few
  // enough in view every one is named. Beside the wall, else just inside its top. A phone at
  // the whole-atlas view names only regions and each one's largest city; the rest come in at
  // Region.
  const room = clamp(Math.round((w * h) / 32000), 8, 48);
  const inView = drawn
    .filter((c) => onView(...S(c.x, c.y)))
    .sort((a, b) => a.lead - b.lead || priority(a, b));
  const few = inView.length <= room;
  const largest = new Set(inView.slice(0, room));
  const known = (c: City) =>
    few || c.lead <= 1 || c.R * k >= 18 || opened(c.lead === 2 ? c.regionId : c.homeId) > 0.5;
  const narrowWorld = compact && z < REGION * 0.85;
  const inSelArea = (c: City) => {
    for (let id: string | null = c.homeId; id; id = atlas.byId.get(id)?.parentId ?? null)
      if (id === selArea?.id) return true;

    return false;
  };
  // A town too small to see into is drawn no larger than it is.
  const symbolR = (c: City) => Math.min(symbolPx(c.cls, z), Math.max(1.3, c.R * k * 0.85));

  for (const c of drawn) {
    const plan = isPlan.has(c);
    const Rpx = c.R * k;
    const big = plan && Rpx > 60;

    if (narrowWorld && c.lead > 0 && c !== selCity && !inSelArea(c)) continue;
    if (c !== selCity && !big && !(largest.has(c) && known(c))) continue;
    const [x, y] = S(c.x, c.y);

    // A city off the edge or under a plate is named once it comes into view.
    if (c !== selCity && !onView(x, y)) continue;
    const r = plan ? Rpx : symbolR(c);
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
        alpha: fade(`c:${c.id}`),
        color: c === selCity ? RED : undefined,
        sel: `city:${c.id}`,
        cite: citeCity(c),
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

    streetNames(
      c,
      k,
      S,
      fade(`c:${c.id}`),
      name,
      compact,
      parts(c),
      (q) => citeQuarter(c, q, risksOpen),
      risksOpen,
    );
  }

  // Claims: every visible mark is drawn; up close a claim carries its headline.
  const inWin = (iso: string | null) => {
    if (!lens.from && !lens.to) return true;
    const mo = monthOf(iso);

    return !mo || ((!lens.from || mo >= lens.from) && (!lens.to || mo <= lens.to));
  };

  // Marks batch by paint: faint ones outside the time window, quiet countryside, then the
  // rest. Outlines thicken with the glyph, so each batch splits by size; and each scale of
  // countryside leaves its stipple for glyphs at its own zoom.
  const batches = new Map<string, Batch>();
  const batch = (key: string, wide: boolean, opacity: number) => {
    const id = `${key}:${wide ? 1 : 0}`;

    return (
      batches.get(id) ?? batches.set(id, { L: noLayers(), w: wide ? 1.1 : 0.8, opacity }).get(id)!
    ).L;
  };
  const stipples = new Map<number, { d: string; opacity: number }>();
  let claimTufts = "";
  const claimRects: Rect[] = [];
  const claimHits: { mk: ClaimMark; x: number; y: number; r: number }[] = [];

  if (street)
    for (const mk of street.marks) {
      if (!seen(mk.x, mk.y, 4)) continue;

      // A city's claims show once it opens as a plan.
      if (mk.cityId && !isPlan.has(atlas.cityById.get(mk.cityId)!)) continue;
      const [x, y] = S(mk.x, mk.y);
      const d = mk.dot;
      const sz = markPx(mk, k);
      // A sampled mark has no date of its own: it fades with its place.
      const inside = isSample(d)
        ? fade(mk.cityId ? `c:${mk.cityId}` : mk.areaId) >= 0.6
        : inWin(mk.when);
      const quiet = !mk.cityId && mk.glyph !== "hazard" && inside;
      // Below Region the countryside's claims are quiet stipple, risks excepted; their glyphs
      // come in as the land opens up, later where the ground is scaled down.
      const zu = z * mk.u;
      const stippled = quiet ? 1 - smooth(LEVELS[1].z * 0.7, LEVELS[1].z, zu) : 0;

      if (stippled > 0.02) {
        const st =
          stipples.get(mk.u) ?? stipples.set(mk.u, { d: "", opacity: stippled }).get(mk.u)!;
        st.d += dotAt(x, y, 1.1);
      }

      if (stippled < 0.98)
        addGlyph(
          batch(!inside ? "0" : quiet ? `1:${mk.u}` : "2", sz > 3, !inside ? 0.3 : 1 - stippled),
          mk.glyph,
          x,
          y,
          sz,
          d.confidence,
          isOpen(d),
        );

      if (!mk.cityId && d.confidence === "guess" && zu < 6 && hash(d.path) % 3 === 0)
        claimTufts += tuft(x + 3, y + sz + 3, 2.6);

      // The pixels between neighbours on its plan decide whether there is room for a name.
      const ring = PLAN.ds * mk.u * k;

      // Hit circles stay within half the spacing, so neighbours never overlap and a pick
      // lands on the same claim a click selects.
      if (!isSample(d) && (sz >= 2.5 || mk === selClaim)) {
        claimHits.push({
          mk,
          x,
          y,
          r: Math.min(Math.max(sz * 1.4, 4), Math.max(7, sz + 3), ring / 2),
        });
      }

      if (ring >= CLAIM_NAMES_PX && !isSample(d)) {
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
                : smooth(CLAIM_NAMES_PX, CLAIM_READ_PX, ring) * (inside ? 1 : 0.4),
            color: d.path === sel?.id ? RED : undefined,
            sel: `claim:${d.path}`,
            cite: cachedClaimCite(d),
          },
        );
      }
    }

  // Marks from different plans can sit closer than their spacing.
  spaceHits(claimHits);

  // Names keep off the plates, the claims up close, and the open city plans (three bands that
  // hug each ring, so street names can still sit just outside it).
  const taken = new Set<string>();
  const first = placeLabels(
    labels,
    [
      ...blocked,
      ...claimRects,
      ...(claimRects.length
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

  // Second pass, off the plans' bands: a street name may sit just inside its own wall, and
  // with few enough cities in view that each can have a name, one still unnamed is named over
  // a neighbour's plan, and as a last resort anyway.
  const done = new Set(first.map((p) => p.key));
  const placed = [
    ...first,
    ...placeLabels(
      labels
        .filter(
          (l) =>
            !done.has(l.key) &&
            ((few && l.key.startsWith("c:") && onView(l.x, l.y, 16)) || l.key.startsWith("q:")),
        )
        .map((l) => (l.key.startsWith("c:") ? { ...l, force: true } : l)),
      [
        ...blocked,
        ...claimRects,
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

  // Marsh tufts round a city wide enough on screen to wear them.
  const tufts = drawn
    .filter((c) => c.R * k >= 9)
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
          ? atlas.cities.filter(inSelArea).map((c) => c.id)
          : [],
  );

  const roads =
    street && near.size
      ? street.roads.filter((r) => near.has(r.a) || near.has(r.b)).slice(0, 40)
      : [];
  const topRoad = Math.max(1, ...roads.map((r) => r.w));
  const topWay = Math.max(1, ...ways.map((r) => r.w));
  const links = z < REGION ? [] : atlas.links.filter((l) => seen(l.x, l.y)).slice(0, 100);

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
      <rect width={w} height={h} fill="var(--atlas-sea)" aria-hidden="true" />
      <Graticule w={w} h={h} t={t} />
      <g transform={`translate(${t.x} ${t.y}) scale(${k})`}>
        <g pointerEvents="none" aria-hidden="true">
          {[58, 38, 20].map((sw, i) =>
            atlas.territories.map((tr) =>
              tr.coast && !tr.unwritten ? (
                <path
                  key={`${sw}:${tr.id}`}
                  d={tr.coast.path}
                  fill="none"
                  stroke={`var(--atlas-shallow-${i + 1})`}
                  strokeWidth={sw}
                />
              ) : null,
            ),
          )}
        </g>
        {atlas.territories.map((tr, i) => {
          if (!tr.coast) return null;
          const uncharted = tr.unwritten;

          return (
            <g key={tr.id} opacity={fade(tr.id)}>
              <path
                d={tr.coast.path}
                className={uncharted ? "atlas-land atlas-land-uncharted" : "atlas-land"}
                data-sel={tr.area && depth === 0 ? `area:${tr.id}` : undefined}
                {...citeTerritory(tr)}
              />
              {tr.tint >= 0 && (
                <g clipPath={`url(#atlas-coast-${i})`} pointerEvents="none" aria-hidden="true">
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
                aria-hidden="true"
              />
            </g>
          );
        })}
        {atlas.territories.map((tr) => {
          if (tr.depth === 0) return null;
          const visible = tr.depth === 1 ? 1 : smooth(1.8, REGION, z);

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
                aria-hidden={clickable ? undefined : true}
                {...(clickable ? citeTerritory(tr) : {})}
              />
              {windowed && (
                <path
                  d={d}
                  fill="var(--atlas-sea)"
                  opacity={(1 - fade(tr.id)) * 0.6 * visible}
                  pointerEvents="none"
                  aria-hidden="true"
                />
              )}
            </g>
          );
        })}
        <Ground
          patches={street?.patches ?? []}
          seen={seen}
          fog={0.6 * (1 - 0.7 * smooth(CITY, STREET, z))}
        />
        {drawn.map((c) => {
          const g = terrain.get(c.id)?.g;

          return g && g.marsh > 0.02 ? (
            <circle
              key={c.id}
              cx={c.x}
              cy={c.y}
              r={c.R * 1.3 + 24 * atlas.s}
              fill="url(#atlas-marsh)"
              opacity={g.marsh * fade(`c:${c.id}`)}
              pointerEvents="none"
              aria-hidden="true"
            />
          ) : null;
        })}
        <g pointerEvents="none" aria-hidden="true" fill="none">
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
            u={scaleOf(c)}
            alpha={fade(`c:${c.id}`)}
            parts={parts(c)}
            pick={quarter?.cityId === c.id ? quarter.id : undefined}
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
              aria-hidden="true"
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
            aria-hidden="true"
          />
        )}
      </g>
      <path
        d={tufts + claimTufts}
        className="atlas-tufts"
        pointerEvents="none"
        aria-hidden="true"
      />
      {links.map((l) => {
        const [x, y] = S(l.x, l.y);
        const city = atlas.cityById.get(l.conceptId);

        return (
          <g
            key={`${l.conceptId}@${l.areaId}`}
            data-sel={`city:${l.conceptId}`}
            {...(city ? citeCity(city) : {})}
          >
            <circle cx={x} cy={y} r={8} fill="transparent" />
            <LinkMarkGlyph x={x} y={y} />
          </g>
        );
      })}
      {drawn.map((c) => {
        const [x, y] = S(c.x, c.y);
        const plan = isPlan.has(c);
        const sz = symbolR(c);

        return (
          <g key={c.id} data-sel={`city:${c.id}`} className="atlas-city" {...citeCity(c)}>
            <circle cx={x} cy={y} r={plan ? c.R * k : Math.max(sz + 6, 10)} fill="transparent" />
            {!plan && <CityMark x={x} y={y} s={sz} cls={c.cls} opacity={fade(`c:${c.id}`)} />}
            {c === selCity && (
              <circle
                cx={x}
                cy={y}
                r={plan ? c.R * k + 4 : sz + 5}
                fill="none"
                stroke={RED}
                strokeWidth={2}
                pointerEvents="none"
                aria-hidden="true"
              />
            )}
          </g>
        );
      })}
      {[...stipples].map(([u, st]) => (
        <path
          key={u}
          d={st.d}
          className="atlas-stipple"
          opacity={st.opacity}
          pointerEvents="none"
          aria-hidden="true"
        />
      ))}
      {[...batches]
        .sort(([a], [b]) => (a < b ? -1 : 1))
        .map(([id, b]) => (
          <GlyphLayers key={id} L={b.L} w={b.w} opacity={b.opacity} />
        ))}
      {claimHits.length > 0 && (
        <g>
          {claimHits.map(({ mk, x, y, r }) => (
            <circle
              key={mk.dot.path}
              cx={f1(x)}
              cy={f1(y)}
              r={f1(r)}
              fill="transparent"
              data-sel={`claim:${mk.dot.path}`}
              {...cachedClaimCite(mk.dot)}
            />
          ))}
        </g>
      )}
      {selClaim &&
        (() => {
          const [x, y] = S(selClaim.x, selClaim.y);

          return (
            <circle
              cx={x}
              cy={y}
              r={Math.max(7, markPx(selClaim, k) * 2)}
              fill="none"
              stroke={RED}
              strokeWidth={2}
              pointerEvents="none"
              aria-hidden="true"
            />
          );
        })()}
      <Names placed={placed} styles={styles} />
    </>
  );
}

/** The claim nearest a screen point within reach, for clicks at street level: a real claim
 * whose mark is large enough to aim at. `slop` gives the reach for a mark's half-size. */
export function claimAt(
  street: Street,
  t: Xf,
  px: number,
  py: number,
  slop: (sz: number) => number,
) {
  let best: string | null = null,
    bd = Infinity;

  for (const mk of street.marks) {
    const sz = markPx(mk, t.k);

    if (sz < 2.5 || isSample(mk.dot)) continue;
    const d = Math.hypot(mk.x * t.k + t.x - px, mk.y * t.k + t.y - py);

    if (d < slop(sz) && d < bd) {
      bd = d;
      best = mk.dot.path;
    }
  }

  return best;
}
