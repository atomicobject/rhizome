// The Atlas's plates: a cartouche with the trail you followed, an inset with a minimap and an
// altitude scale, and the legend drawn with the map's own symbols.
import { Fragment, type PointerEvent, type ReactNode } from "react";
import { TINTS, UNMAPPED, type Atlas } from "./layout.ts";
import { LEVELS, type Rect } from "./lens.ts";
import { ClaimGlyph, CityMark, HazardMark, LinkMarkGlyph, QuarterGlyph, tuft } from "./symbols.tsx";
import { clamp } from "./geometry.ts";
import { ZMAX, type Selection, type Xf } from "./view.ts";

export type Crumb = { label: string; sel: Selection };

export function Cartouche({
  title,
  sub,
  trail,
  compact,
  onSelect,
}: {
  title: string;
  sub: string;
  trail: Crumb[];
  compact?: boolean;
  onSelect: (sel: Selection) => void;
}) {
  // A phone keeps the end of the trail: where you are and one step back.
  const shown = compact ? trail.slice(-2) : trail;

  return (
    <div className="atlas-plate atlas-cartouche">
      <h2>{title}</h2>
      <p className="atlas-cartouche-sub">{sub}</p>
      <nav aria-label="Where you are on the atlas">
        {shown.map((c, i) => (
          <Fragment key={`${i}:${c.label}`}>
            {i > 0 && (
              <span className="atlas-sep" aria-hidden="true">
                ›
              </span>
            )}
            {i === shown.length - 1 ? (
              <b aria-current="location">{c.label}</b>
            ) : (
              <button type="button" onClick={() => onSelect(c.sel)}>
                {c.label}
              </button>
            )}
          </Fragment>
        ))}
      </nav>
    </div>
  );
}

const MW = 160,
  MH = 100;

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
  view,
  level,
  compact,
  keyOpen,
  onKey,
  onPan,
  onAltitude,
}: {
  atlas: Atlas;
  t: Xf;
  k0: number;
  /** The part of the frame the map shows, clear of the field guide. */
  view: Rect;
  /** The level to light when the camera rests on a selection: its own, not the zoom's. */
  level?: number;
  /** Phone width: zoom buttons and the key only. */
  compact: boolean;
  keyOpen: boolean;
  onKey: () => void;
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

  // The view as a rectangle on the minimap, clipped to it; at World it would only frame
  // everything, so it is left out.
  const mx = (sx: number) => clamp(ox + ((sx - t.x) / t.k) * s, 1, MW - 1),
    my = (sy: number) => clamp(oy + ((sy - t.y) / t.k) * s, 1, MH - 1);
  const vr = { x0: mx(view.x0), y0: my(view.y0), x1: mx(view.x1), y1: my(view.y1) };

  const pan = (e: PointerEvent<SVGSVGElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    onPan((e.clientX - r.left - ox) / s, (e.clientY - r.top - oy) / s);
  };

  let on = 0;
  LEVELS.forEach((l, i) => {
    if (z >= l.z * 0.8) on = i;
  });

  if (level !== undefined) on = level;
  const showView = on > 0 && vr.x1 - vr.x0 > 2 && vr.y1 - vr.y0 > 2;

  const keyButton = (
    <button type="button" className="atlas-keybtn" aria-pressed={keyOpen} onClick={onKey}>
      Key
    </button>
  );

  if (compact)
    return (
      <div
        className="atlas-plate atlas-inset atlas-inset-compact"
        role="group"
        aria-label="Altitude"
      >
        <button
          type="button"
          className="atlas-zoom"
          aria-label="Zoom in"
          onClick={() => onAltitude(Math.min(ZMAX, z * 1.8))}
        >
          +
        </button>
        <button
          type="button"
          className="atlas-zoom"
          aria-label="Zoom out"
          onClick={() => onAltitude(Math.max(0.8, z / 1.8))}
        >
          −
        </button>
        {keyButton}
      </div>
    );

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
        </g>
        {showView && (
          <rect
            x={vr.x0}
            y={vr.y0}
            width={vr.x1 - vr.x0}
            height={vr.y1 - vr.y0}
            fill="none"
            stroke="var(--atlas-red)"
            strokeWidth={1.6}
          />
        )}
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
        <span className="atlas-alt-cap" aria-hidden="true">
          Altitude
        </span>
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
      {keyButton}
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

type Key = [string, string, ReactNode];

/** The key, drawn with the map's own symbols. `street` says whether claims draw one by one
 * (their glyphs) or grouped (quarter glyphs and counted hazards). */
export function Legend({
  street,
  onClose,
  onOpen,
}: {
  street: boolean;
  /** Without it the key is drawn in place (the field guide), not as a plate on the map. */
  onClose?: () => void;
  /** Given instead, the key is the compact strip docked by the minimap: names only, opening
   * the full key. */
  onOpen?: () => void;
}) {
  const land = (
    <rect x={2} y={2} width={22} height={14} fill="var(--atlas-land)" stroke="var(--atlas-ink)" />
  );

  // The same names, in the same order, as the ground bar in the field guide.
  const ground: Key[] = [
    ["Solid", "validated", <g key="s">{land}</g>],
    [
      "Soft",
      "hypotheses",
      <g key="h">
        {land}
        <rect x={2.5} y={2.5} width={21} height={13} fill="var(--atlas-marsh)" opacity={0.15} />
      </g>,
    ],
    [
      "Marsh",
      "guesses",
      <g key="m">
        {land}
        <rect x={2.5} y={2.5} width={21} height={13} fill="var(--atlas-marsh)" opacity={0.34} />
        <path d={tuft(7, 13, 3) + tuft(19, 8, 3)} className="atlas-tufts" />
      </g>,
    ],
    [
      "Fog",
      "open questions",
      <g key="f">
        {land}
        <circle cx={13} cy={9} r={8} fill="url(#atlas-fog)" />
      </g>,
    ],
    [
      "Uncharted",
      "not written yet",
      <rect
        key="u"
        x={3}
        y={3}
        width={20}
        height={12}
        rx={5}
        fill="var(--atlas-land)"
        fillOpacity={0.5}
        stroke="var(--atlas-ink)"
        strokeDasharray="3 2"
      />,
    ],
  ];

  const places: Key[] = [
    ["Capital", "most claims", <CityMark key="c1" x={13} y={9} s={5} cls={1} />],
    ["City", "concept", <CityMark key="c2" x={13} y={9} s={5} cls={2} />],
    ["Also here", "homed elsewhere", <LinkMarkGlyph key="l" x={13} y={9} />],
  ];

  const claims: Key[] = street
    ? [
        ["Works", "facts", <ClaimGlyph key="w" g="works" x={13} y={9} s={4} />],
        ["Fort", "rules", <ClaimGlyph key="f" g="fort" x={13} y={9} s={4.5} />],
        ["Flag", "decisions", <ClaimGlyph key="d" g="flag" x={12} y={10} s={5} />],
        ["Prospect", "needs, goals", <ClaimGlyph key="p" g="prospect" x={13} y={9} s={5} />],
        [
          "Belief",
          "hypotheses",
          <ClaimGlyph key="b" g="belief" x={13} y={9} s={4.5} conf="hypothesis" />,
        ],
        ["Hazard", "risk", <ClaimGlyph key="h" g="hazard" x={13} y={10} s={4.5} />],
        ["Crossroads", "open question", <ClaimGlyph key="x" g="crossroads" x={13} y={9} s={4.5} />],
      ]
    : [
        ["Known", "facts, rules", <QuarterGlyph key="k" x={13} y={9} s={4.5} id="known" />],
        ["Decided", "decisions", <QuarterGlyph key="d" x={13} y={11} s={4} id="decided" />],
        ["Wanted", "needs, goals", <QuarterGlyph key="w" x={13} y={9} s={5} id="wanted" />],
        ["Believed", "hypotheses", <QuarterGlyph key="b" x={13} y={9} s={4.5} id="believed" />],
        ["Open", "questions", <QuarterGlyph key="o" x={13} y={9} s={6} id="open" />],
        [
          "Hazard",
          "open risks, counted",
          <HazardMark key="h" x={13} y={10} count={1} label={false} />,
        ],
      ];

  const roads: Key[] = [
    [
      "Highway",
      "areas sharing claims",
      <g key="hw" fill="none">
        <path d="M2,9H24" className="atlas-highway-case" strokeWidth={3.4} />
        <path d="M2,9H24" className="atlas-highway" strokeWidth={1.7} />
      </g>,
    ],
    ...(street
      ? ([
          [
            "Road",
            "shared claims, on selection",
            <path key="r" d="M2,9H24" className="atlas-road" strokeWidth={1.4} fill="none" />,
          ],
        ] as Key[])
      : []),
  ];

  const row = (title: string, items: Key[]) => (
    <div key={title} className="atlas-keyrow">
      <span className="atlas-keyhead">{title}</span>
      <div className="atlas-keyitems">
        {items.map(([name, note, glyph]) => (
          <span key={name} className="atlas-key">
            <Swatch>{glyph}</Swatch>
            {name} <em>{note}</em>
          </span>
        ))}
      </div>
    </div>
  );

  if (onOpen)
    return (
      <button
        type="button"
        className="atlas-plate atlas-minikey"
        aria-label="Show the full key"
        onClick={onOpen}
      >
        {[...ground.slice(0, 4), ...claims].map(([name, , glyph]) => (
          <span key={name} className="atlas-key">
            <Swatch>{glyph}</Swatch>
            {name}
          </span>
        ))}
      </button>
    );

  if (!onClose)
    return (
      <div className="atlas-keygrid atlas-keygrid-inline" role="group" aria-label="Legend">
        {row("Ground", ground)}
        {row("Places", places)}
        {row(street ? "Claims" : "Quarters", claims)}
        {row("Roads", roads)}
      </div>
    );

  return (
    <div className="atlas-plate atlas-legend" role="group" aria-label="Legend">
      <button type="button" className="atlas-close" aria-label="Hide the key" onClick={onClose}>
        ×
      </button>
      <div className="atlas-keygrid">
        {row("Ground", ground)}
        {row("Places", places)}
        {row(street ? "Claims" : "Quarters", claims)}
        {row("Roads", roads)}
      </div>
    </div>
  );
}
