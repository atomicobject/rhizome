// The Atlas's plates: a cartouche for the map title, an inset with a minimap and key toggle,
// and the legend drawn with the map's own symbols. Shared Crumbs, ZoomControl, and CanvasHint
// come from ../lib/canvas-chrome.tsx.
import { X } from "lucide-react";
import type { PointerEvent, ReactNode } from "react";
import { TINTS, UNMAPPED, type Atlas } from "./layout.ts";
import { plural, type Rect } from "./lens.ts";
import { ClaimGlyph, CityMark, LinkMarkGlyph, tuft } from "./symbols.tsx";
import { clamp } from "./geometry.ts";
import type { Crumb, Xf } from "./camera.ts";

export type { Crumb };

export function Cartouche({ title, sub }: { title: string; sub: string }) {
  return (
    <div className="atlas-plate atlas-cartouche" data-camera-ignore="pointer">
      <h2>{title}</h2>
      <p className="atlas-cartouche-sub">{sub}</p>
    </div>
  );
}

const MW = 160,
  MH = 100;

export function Inset({
  atlas,
  t,
  view,
  compact,
  keyOpen,
  onKey,
  onPan,
}: {
  atlas: Atlas;
  t: Xf;
  /** The part of the frame the map shows, clear of the field guide. */
  view: Rect;
  /** Phone width: key toggle only; shared ZoomControl sits bottom-right. */
  compact: boolean;
  keyOpen: boolean;
  onKey: () => void;
  onPan: (x: number, y: number) => void;
}) {
  const b = atlas.bounds,
    bw = b.x1 - b.x0,
    bh = b.y1 - b.y0;

  const s = Math.min((MW - 8) / bw, (MH - 8) / bh),
    ox = (MW - bw * s) / 2 - b.x0 * s,
    oy = (MH - bh * s) / 2 - b.y0 * s;

  // The view as a rectangle on the minimap, clipped to it; at World it frames nearly the whole
  // sheet, so it is left out until zoomed in.
  const mx = (sx: number) => clamp(ox + ((sx - t.x) / t.k) * s, 1, MW - 1),
    my = (sy: number) => clamp(oy + ((sy - t.y) / t.k) * s, 1, MH - 1);

  const vr = { x0: mx(view.x0), y0: my(view.y0), x1: mx(view.x1), y1: my(view.y1) };
  const vw = vr.x1 - vr.x0;
  const vh = vr.y1 - vr.y0;
  const showView = vw > 2 && vh > 2 && (vw < MW - 6 || vh < MH - 6);

  const pan = (e: PointerEvent<SVGSVGElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    onPan((e.clientX - r.left - ox) / s, (e.clientY - r.top - oy) / s);
  };

  const keyButton = (
    <button type="button" className="atlas-keybtn" aria-pressed={keyOpen} onClick={onKey}>
      Key
    </button>
  );

  if (compact)
    return (
      <div className="atlas-plate atlas-inset atlas-inset-compact" data-camera-ignore="pointer">
        {keyButton}
      </div>
    );

  return (
    <div className="atlas-plate atlas-inset" data-camera-ignore="pointer">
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
                    : `color-mix(in srgb, rgb(${TINTS[tr.tint].join(",")}) 45%, var(--atlas-land))`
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
            width={vw}
            height={vh}
            fill="none"
            stroke="var(--link)"
            strokeWidth={1.6}
          />
        )}
      </svg>
      <div className="atlas-inset-bar">
        <span className="atlas-inset-cap">Overview</span>
        {keyButton}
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

type Key = [string, string, ReactNode];

/** The key, drawn with the map's own symbols. `per` is how many claims a mark stands for:
 * past 1 the marks are a sample, and the key says so. */
export function Legend({
  per,
  onClose,
  onOpen,
}: {
  per: number;
  /** Without it the key is drawn in place (the field guide), not as a plate on the map. */
  onClose?: () => void;
  /** Given instead, the key is a compact button opening the full key. */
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

  const claims: Key[] = [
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
  ];

  // A sampled map says what a mark is worth.
  const claimRow: Key[] =
    per > 1
      ? [
          ...claims,
          [
            "Sampled",
            `one mark for about ${plural(per, "claim")}`,
            <path key="s" d="M6,9h0M13,9h0M20,9h0" className="atlas-stipple-key" />,
          ],
        ]
      : claims;

  const roads: Key[] = [
    [
      "Highway",
      "areas sharing claims",
      <g key="hw" fill="none">
        <path d="M2,9H24" className="atlas-highway-case" strokeWidth={3.4} />
        <path d="M2,9H24" className="atlas-highway" strokeWidth={1.7} />
      </g>,
    ],
    [
      "Road",
      "shared claims, on selection",
      <path key="r" d="M2,9H24" className="atlas-road" strokeWidth={1.4} fill="none" />,
    ],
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
        data-camera-ignore="pointer"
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
        {row("Claims", claimRow)}
        {row("Roads", roads)}
      </div>
    );

  return (
    <div
      className="atlas-plate atlas-legend"
      role="group"
      aria-label="Legend"
      data-camera-ignore=""
    >
      <button type="button" className="atlas-close" aria-label="Hide the key" onClick={onClose}>
        <X size={16} aria-hidden="true" />
      </button>
      <div className="atlas-keygrid">
        {row("Ground", ground)}
        {row("Places", places)}
        {row("Claims", claimRow)}
        {row("Roads", roads)}
      </div>
    </div>
  );
}
