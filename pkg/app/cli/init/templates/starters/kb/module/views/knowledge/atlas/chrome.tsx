// The Atlas's plates: a cartouche with the trail you followed, an inset with a minimap and an
// altitude scale, and the legend drawn with the map's own symbols.
import { Fragment, type PointerEvent, type ReactNode } from "react";
import { TINTS, UNMAPPED, type Atlas } from "./layout.ts";
import { LEVELS } from "./lens.ts";
import { CityMark, HazardMark, LinkMarkGlyph, QuarterGlyph, tuft } from "./symbols.tsx";
import { ZMAX, type Selection, type Xf } from "./view.ts";

export type Crumb = { label: string; sel: Selection };

export function Cartouche({
  trail,
  onSelect,
}: {
  trail: Crumb[];
  onSelect: (sel: Selection) => void;
}) {
  return (
    <nav className="atlas-plate atlas-cartouche" aria-label="Where you are on the atlas">
      {trail.map((c, i) => (
        <Fragment key={`${i}:${c.label}`}>
          {i > 0 && (
            <span className="atlas-sep" aria-hidden="true">
              ›
            </span>
          )}
          {i === trail.length - 1 ? (
            <b aria-current="location">{c.label}</b>
          ) : (
            <button type="button" onClick={() => onSelect(c.sel)}>
              {c.label}
            </button>
          )}
        </Fragment>
      ))}
    </nav>
  );
}

const MW = 150,
  MH = 94;

/** Rail position for a zoom, 1 at World and 0 at Street: the levels sit evenly spaced so their
 * names never crowd, with log-scale travel between them. */
function altTop(z: number) {
  const n = LEVELS.length - 1;
  let i = 0;

  while (i < n - 1 && z >= LEVELS[i + 1].z) i++;

  const a = LEVELS[i].z,
    b = LEVELS[i + 1].z;

  return 1 - (i + Math.min(1, Math.max(0, Math.log(z / a) / Math.log(b / a)))) / n;
}

export function Inset({
  atlas,
  t,
  k0,
  w,
  h,
  onPan,
  onAltitude,
}: {
  atlas: Atlas;
  t: Xf;
  k0: number;
  w: number;
  h: number;
  onPan: (x: number, y: number) => void;
  onAltitude: (z: number) => void;
}) {
  const b = atlas.bounds,
    bw = b.x1 - b.x0,
    bh = b.y1 - b.y0;

  const s = Math.min((MW - 8) / bw, (MH - 8) / bh),
    ox = (MW - bw * s) / 2 - b.x0 * s,
    oy = (MH - bh * s) / 2 - b.y0 * s;

  const z = t.k / k0;

  const vx = -t.x / t.k,
    vy = -t.y / t.k;

  const pan = (e: PointerEvent<SVGSVGElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    onPan((e.clientX - r.left - ox) / s, (e.clientY - r.top - oy) / s);
  };

  let on = 0;
  LEVELS.forEach((l, i) => {
    if (z >= l.z * 0.8) on = i;
  });

  return (
    <div className="atlas-plate atlas-inset">
      <svg
        width={MW}
        height={MH}
        className="atlas-mini"
        aria-label="Minimap: click to move there"
        role="img"
        onPointerDown={(e) => {
          e.currentTarget.setPointerCapture(e.pointerId);
          pan(e);
        }}
        onPointerMove={(e) => {
          if (e.buttons & 1) pan(e);
        }}
      >
        <rect width={MW} height={MH} fill="var(--atlas-sea)" />
        <g transform={`translate(${ox} ${oy}) scale(${s})`}>
          {atlas.territories.map((tr) =>
            tr.coast ? (
              <path
                key={tr.id}
                d={tr.coast.path}
                fill={
                  tr.tint < 0
                    ? "var(--atlas-land)"
                    : `rgb(${TINTS[tr.tint].map((v) => Math.round(v * 0.45 + 241 * 0.55)).join(",")})`
                }
                stroke="var(--atlas-ink)"
                strokeWidth={0.6 / s}
                strokeDasharray={tr.id === UNMAPPED ? `${3 / s} ${2 / s}` : undefined}
              />
            ) : null,
          )}
          <rect
            x={vx}
            y={vy}
            width={w / t.k}
            height={h / t.k}
            fill="none"
            stroke="var(--atlas-red)"
            strokeWidth={1.6 / s}
          />
        </g>
      </svg>
      <div className="atlas-alt" role="group" aria-label="Altitude">
        <button
          type="button"
          className="atlas-zoom"
          aria-label="Zoom in"
          onClick={() => onAltitude(Math.min(ZMAX, z * 1.8))}
        >
          +
        </button>
        <div className="atlas-rail">
          {LEVELS.map((l, i) => (
            <button
              key={l.name}
              type="button"
              className="atlas-level"
              aria-pressed={i === on}
              style={{ top: `${altTop(l.z) * 100}%` }}
              onClick={() => onAltitude(l.z)}
            >
              {l.name}
            </button>
          ))}
          <span
            className="atlas-altmark"
            style={{ top: `${Math.max(0, Math.min(1, altTop(z))) * 100}%` }}
            aria-hidden="true"
          />
        </div>
        <button
          type="button"
          className="atlas-zoom"
          aria-label="Zoom out"
          onClick={() => onAltitude(Math.max(0.8, z / 1.8))}
        >
          −
        </button>
      </div>
    </div>
  );
}

function Swatch({ children }: { children: ReactNode }) {
  return (
    <svg width={26} height={18} aria-hidden="true">
      {children}
    </svg>
  );
}

/** The key, drawn with the map's own symbols. */
export function Legend() {
  const items: [string, string, ReactNode][] = [
    [
      "Solid",
      "validated",
      <rect
        key="s"
        x={2}
        y={2}
        width={22}
        height={14}
        fill="var(--atlas-land)"
        stroke="var(--atlas-ink)"
      />,
    ],
    [
      "Marsh",
      "hypotheses, guesses",
      <g key="m">
        <rect x={2} y={2} width={22} height={14} fill="var(--atlas-marsh)" opacity={0.5} />
        <path d={tuft(7, 13, 3) + tuft(19, 8, 3)} className="atlas-tufts" />
      </g>,
    ],
    [
      "Fog",
      "open questions",
      <g key="f">
        <rect x={2} y={2} width={22} height={14} fill="var(--atlas-marsh)" opacity={0.25} />
        <circle cx={13} cy={9} r={8} fill="url(#atlas-fog)" />
      </g>,
    ],
    ["Capital", "most claims", <CityMark key="c1" x={13} y={9} s={5} cls={1} />],
    ["City", "concept", <CityMark key="c2" x={13} y={9} s={5} cls={2} />],
    ["Town", "fewer claims", <CityMark key="c3" x={13} y={9} s={4} cls={3} />],
    ["Also here", "homed elsewhere", <LinkMarkGlyph key="l" x={13} y={9} />],
    ["Hazard", "open risks, counted", <HazardMark key="h" x={13} y={10} count={1} label={false} />],
    ["Known", "facts, rules", <QuarterGlyph key="k" x={13} y={9} s={4.5} id="known" />],
    ["Decided", "decisions", <QuarterGlyph key="d" x={13} y={11} s={4} id="decided" />],
    ["Wanted", "needs, goals", <QuarterGlyph key="w" x={13} y={9} s={5} id="wanted" />],
    ["Open", "questions", <QuarterGlyph key="o" x={13} y={9} s={6} id="open" />],
  ];

  return (
    <div className="atlas-plate atlas-legend" aria-label="Legend">
      {items.map(([name, note, glyph]) => (
        <span key={name} className="atlas-key">
          <Swatch>{glyph}</Swatch>
          {name} <em>{note}</em>
        </span>
      ))}
    </div>
  );
}
