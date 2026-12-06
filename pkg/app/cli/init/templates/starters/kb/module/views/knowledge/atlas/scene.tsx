// One frame of the Atlas, drawn from the camera and the places (SPEC-0145 US6), ported from the
// cartography comp: shallows and coasts, political washes, provinces, marsh and fog, city plans,
// then marks and names in screen pixels so they stay legible at every altitude. No state here.
import type { ReactNode } from "react";
import { TAU, boxOf, clamp, hash, polyPath, type Pt } from "./geometry.ts";
import { TINTS, UNMAPPED, type Atlas, type City } from "./layout.ts";
import {
  LEVELS,
  around,
  levelDepth,
  marks,
  placeLabels,
  quarters,
  showsAt,
  smooth,
  textWidth,
  wrap,
  type Anchor,
  type Ground,
  type LabelIn,
  type Placed,
  type TimeWindow,
} from "./lens.ts";
import {
  CityMark,
  HazardMark,
  LinkMarkGlyph,
  QuarterGlyph,
  RED,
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
function sectors(c: City) {
  const qs = quarters(c.concept.byKind);
  const n = qs.reduce((s, q) => s + q.count, 0) || 1;
  const shares = qs.map((q) => Math.max(q.count / n, qs.length > 1 ? 0.07 : 1));
  const tot = shares.reduce((s, v) => s + v, 0) || 1;
  let a = (hash(c.id) % 628) / 100;

  return qs.map((q, i) => {
    const a0 = a;
    a += (shares[i] / tot) * TAU;

    return { ...q, a0, mid: (a0 + a) / 2, n };
  });
}

/** A city plan in world units: wall, ring streets and the avenues between its quarters. */
function Plan({ c, alpha }: { c: City; alpha: number }) {
  const qs = sectors(c);
  const rings = clamp(Math.round(Math.sqrt(qs[0]?.n ?? 1) / 2.2), 1, 6);

  const at = (r: number, a: number) =>
    `${c.x + c.R * r * Math.cos(a)},${c.y + c.R * r * Math.sin(a)}`;

  return (
    <g opacity={alpha} pointerEvents="none">
      <circle cx={c.x} cy={c.y} r={c.R} fill="var(--atlas-paper)" fillOpacity={0.62} />
      <g className="atlas-streets">
        {Array.from({ length: rings - 1 }, (_, j) => (
          <circle
            key={j}
            cx={c.x}
            cy={c.y}
            r={c.R * (0.3 + (0.7 * (j + 1)) / rings)}
            vectorEffect="non-scaling-stroke"
          />
        ))}
        {qs.length > 1 &&
          qs.map((q) => (
            <path
              key={q.id}
              d={`M${at(0.22, q.a0)}L${at(1, q.a0)}`}
              vectorEffect="non-scaling-stroke"
            />
          ))}
      </g>
      <circle cx={c.x} cy={c.y} r={c.R} className="atlas-wall" vectorEffect="non-scaling-stroke" />
    </g>
  );
}

/** Each quarter of an open plan collapsed to one glyph with its count; its street name joins
 * the labels to place. */
function planQuarters(
  c: City,
  k: number,
  S: (x: number, y: number) => Pt,
  alpha: number,
  name: Name,
): ReactNode {
  const Rpx = c.R * k;

  return (
    <g key={`q:${c.id}`} opacity={alpha} pointerEvents="none">
      {sectors(c).map((q) => {
        const cx = Math.cos(q.mid),
          cy = Math.sin(q.mid);

        const [x, y] = S(c.x + c.R * 0.6 * cx, c.y + c.R * 0.6 * cy);
        const s = clamp(3 + 1.6 * Math.sqrt(q.count), 4, Math.max(4, Rpx * 0.12));

        if (Rpx > 80) {
          const [lx, ly] = S(c.x + c.R * cx, c.y + c.R * cy);
          name(
            {
              key: `q:${c.id}:${q.id}`,
              lines: [`${q.label} · ${n0(q.count)}`],
              x: lx,
              y: ly,
              size: 12.5,
              rank: 30,
              anchors: [
                {
                  dx: cx * 8,
                  dy: cy * 10,
                  h: cx > 0.35 ? "l" : cx < -0.35 ? "r" : "c",
                  v: cy > 0.5 ? "t" : cy < -0.5 ? "b" : "m",
                },
              ],
            },
            { cls: "atlas-name atlas-name-street", alpha: alpha * smooth(80, 130, Rpx) },
          );
        }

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

export function Scene({
  atlas,
  lens,
  sel,
  t,
  w,
  h,
  k0,
  fades,
  terrain,
}: {
  atlas: Atlas;
  lens: TimeWindow;
  sel: Selection;
  t: Xf;
  w: number;
  h: number;
  k0: number;
  fades: Map<string, number>;
  terrain: Terrain;
}) {
  const k = t.k,
    z = k / k0,
    depth = levelDepth(z);

  const S = (x: number, y: number): Pt => [x * k + t.x, y * k + t.y];
  const fade = (id: string) => fades.get(id) ?? 1;
  const m = marks(atlas, { ...t, w, h, k0 });
  const drawn = [...m.plans, ...m.cities];
  const isPlan = new Set(m.plans);
  const coastIndex = new Map(atlas.territories.map((tr, i) => [tr.id, i]));
  const selArea = sel?.kind === "area" ? atlas.byId.get(sel.id) : undefined;
  const selCity = sel?.kind === "city" ? atlas.cityById.get(sel.id) : undefined;

  const labels: LabelIn[] = [];
  const styles = new Map<string, Style>();

  const name: Name = (l, s) => {
    labels.push(l);
    styles.set(l.key, s);
  };

  // Names in priority order: regions, provinces, cities by class, then street names.
  const regA = 1 - smooth(2.6, 5, z);

  const islands = atlas.territories.flatMap((o) => {
    if (o.depth !== 0 || !o.coast) return [];
    const b = boxOf([o.coast.pts]);

    const [x0, y0] = S(b.x0, b.y0),
      [x1, y1] = S(b.x1, b.y1);

    return [{ id: o.id, x0, y0, x1, y1 }];
  });

  for (const tr of atlas.territories) {
    const title = tr.area?.title ?? "Not in any area";

    if (tr.depth === 0 && tr.coast) {
      const a = tr === selArea ? Math.max(regA, 1 - smooth(5, 9, z)) : regA;

      if (a <= 0.02) continue;

      // Tracked capitals over the island, wrapped to about its width; above the coast, else
      // below it, else across the middle.
      const size = clamp(17 * Math.sqrt(z), 15, 26),
        spacing = size * 0.25;

      const b = boxOf([tr.coast.pts]);
      const [x, top] = S(tr.label[0], b.y0);
      const [, bottom] = S(tr.label[0], b.y1);
      const [, mid] = S(tr.label[0], tr.label[1]);
      const fit = Math.floor(((b.x1 - b.x0) * k * 1.15) / (size * 0.64 + spacing));
      const lines = wrap(title.toUpperCase(), Math.max(8, fit), 2);

      const lw = Math.max(...lines.map((l) => textWidth(l, size, spacing))),
        lh = size * 1.18 * lines.length;

      // Off the coast only where that keeps clear of the neighbouring islands.
      const offshore = (y0: number) =>
        islands.every(
          (o) =>
            o.id === tr.id || x + lw / 2 < o.x0 || x - lw / 2 > o.x1 || y0 + lh < o.y0 || y0 > o.y1,
        );

      const anchors: Anchor[] = [];

      if (offshore(top - 6 - lh)) anchors.push({ dx: 0, dy: -6, h: "c", v: "b" });

      if (offshore(bottom + 6)) anchors.push({ dx: 0, dy: bottom - top + 6, h: "c", v: "t" });
      anchors.push({ dx: 0, dy: mid - top, h: "c", v: "m" });
      name(
        {
          key: `a:${tr.id}`,
          lines,
          x,
          y: top,
          size,
          rank: tr === selArea ? -2 : 0,
          spacing,
          force: z < 1.6,
          anchors,
        },
        {
          cls:
            tr.id === UNMAPPED ? "atlas-name atlas-name-uncharted" : "atlas-name atlas-name-region",
          alpha: a * fade(tr.id),
          color: tintInk(tr.tint),
          sel: tr.area ? `area:${tr.id}` : undefined,
        },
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
        lines: wrap(title, 24, 2),
        x,
        y,
        size: tr.depth === 1 ? 14 : 13,
        rank: tr === selArea ? -1 : tr.depth,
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

  const zs = [0, 0, 1.4, 2.2, 3.6];

  for (const c of drawn) {
    const plan = isPlan.has(c);
    const a = c === selCity || plan ? 1 : smooth(zs[c.cls] * 0.92, zs[c.cls] * 1.12 + 0.01, z);

    if (a <= 0.02) continue;
    const [x, y] = S(c.x, c.y);
    const big = plan && c.R * k > 60;
    name(
      {
        key: `c:${c.id}`,
        lines: big ? [c.concept.title] : wrap(c.concept.title, c.cls <= 2 ? 22 : 24),
        x,
        y,
        size: big ? 17 : [0, 14.5, 14, 13, 12.5][c.cls],
        rank: c === selCity ? -1 : 10 + c.cls,
        force: c === selCity,
        anchors: plan
          ? [{ dx: 0, dy: -c.R * k - 6, h: "c", v: "b" }, ...around(c.R * k)]
          : around(symbolPx(c.cls, z)),
      },
      {
        cls: `atlas-name atlas-name-city${c.cls <= 2 || big ? " atlas-name-major" : ""}`,
        alpha: a * fade(`c:${c.id}`),
        color: c === selCity ? RED : undefined,
        sel: `city:${c.id}`,
      },
    );
  }

  const quarterMarks = m.plans.map((c) => planQuarters(c, k, S, fade(`c:${c.id}`), name));

  // Names keep off the cartouche, the inset and the open city plans (three bands that hug
  // each ring, so street names can still sit just outside it).
  const placed = placeLabels(
    labels,
    [
      { x0: 0, y0: 0, x1: Math.min(w * 0.62, 420), y1: 58 },
      { x0: 0, y0: h - 124, x1: 250, y1: h },
      ...m.plans.flatMap((c) => {
        const [x, y] = S(c.x, c.y),
          r = c.R * k;

        return [
          [0.9, 0.42],
          [0.42, 0.9],
          [0.7, 0.7],
        ].map(([a, b]) => ({ x0: x - a * r, y0: y - b * r, x1: x + a * r, y1: y + b * r }));
      }),
    ],
    { w, h },
  );

  const tufts = drawn
    .flatMap((c) => (terrain.get(c.id)?.tufts ?? []).filter((_, i) => z >= 1.6 || i % 2 === 0))
    .map(([x, y]) => tuft(...S(x, y), 4))
    .join("");

  const windowed = !!(lens.from || lens.to);

  return (
    <>
      <defs>
        <radialGradient id="atlas-marsh">
          <stop offset="0" style={{ stopColor: "var(--atlas-marsh)", stopOpacity: 0.72 }} />
          <stop offset="0.7" style={{ stopColor: "var(--atlas-marsh)", stopOpacity: 0.5 }} />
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
      </defs>
      <rect width={w} height={h} fill="var(--atlas-sea)" />
      <Graticule w={w} h={h} t={t} />
      <g transform={`translate(${t.x} ${t.y}) scale(${k})`}>
        {[58, 38, 20].map((sw, i) =>
          atlas.territories.map((tr) =>
            tr.coast && tr.id !== UNMAPPED ? (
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
          const uncharted = tr.id === UNMAPPED;

          return (
            <g key={tr.id} opacity={fade(tr.id)}>
              <path
                d={tr.coast.path}
                className={uncharted ? "atlas-land atlas-land-uncharted" : "atlas-land"}
                data-sel={!uncharted && depth === 0 ? `area:${tr.id}` : undefined}
              />
              {!uncharted && (
                <g clipPath={`url(#atlas-coast-${i})`} pointerEvents="none">
                  <path
                    d={tr.coast.path}
                    fill="none"
                    stroke={tintWash(tr.tint, 0.2)}
                    strokeWidth={84}
                  />
                  <path
                    d={tr.coast.path}
                    fill="none"
                    stroke={tintWash(tr.tint, 0.3)}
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
                strokeDasharray={tr.depth === 1 ? "6 3 1.5 3" : "2 3"}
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
        {m.plans.map((c) => (
          <Plan key={c.id} c={c} alpha={fade(`c:${c.id}`)} />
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
      <path d={tufts} className="atlas-tufts" pointerEvents="none" />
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
        const s = plan ? Math.min(symbolPx(2, z), c.R * k * 0.1) : symbolPx(c.cls, z);

        return (
          <g key={c.id} data-sel={`city:${c.id}`} className="atlas-city">
            <circle cx={x} cy={y} r={plan ? c.R * k : Math.max(s + 6, 10)} fill="transparent" />
            <CityMark x={x} y={y} s={s} cls={plan ? 2 : c.cls} opacity={fade(`c:${c.id}`)} />
            {c === selCity && (
              <circle
                cx={x}
                cy={y}
                r={plan ? c.R * k + 4 : s + 5}
                fill="none"
                stroke={RED}
                strokeWidth={2}
              />
            )}
          </g>
        );
      })}
      {quarterMarks}
      {m.hazards.map((hz) => {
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
