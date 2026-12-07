// The Atlas's map symbols, drawn in screen pixels around (x, y). The map and its legend share
// them, so the legend always shows exactly what the map draws.

export const INK = "var(--atlas-ink)";

export const PAPER = "var(--atlas-paper)";

export const RED = "var(--atlas-red)";

/** Symbol radius in px for a city class, growing a little as you descend. */
export const symbolPx = (cls: number, z: number) =>
  [0, 7.5, 5.6, 4.3, 3.5][cls] * (1 + 0.3 * Math.min(4, Math.max(0, Math.log2(Math.max(z, 1)))));

/** A city: capitals ringed, cities a paper disc with an ink core, towns and villages a dot. */
export function CityMark({
  x,
  y,
  s,
  cls,
  opacity = 1,
}: {
  x: number;
  y: number;
  s: number;
  cls: number;
  opacity?: number;
}) {
  if (cls >= 3) return <circle cx={x} cy={y} r={s * 0.9} fill={INK} opacity={opacity} />;

  return (
    <g opacity={opacity}>
      {cls === 1 && <circle cx={x} cy={y} r={s * 1.38} fill="none" stroke={INK} strokeWidth={1} />}
      <circle cx={x} cy={y} r={s} fill={PAPER} stroke={INK} strokeWidth={Math.max(1, s * 0.22)} />
      <circle cx={x} cy={y} r={s * (cls === 1 ? 0.5 : 0.38)} fill={INK} />
    </g>
  );
}

/** Where a concept homed elsewhere also belongs: a faint hollow ring with a dot. */
export function LinkMarkGlyph({ x, y }: { x: number; y: number }) {
  return (
    <g opacity={0.55}>
      <circle
        cx={x}
        cy={y}
        r={3.6}
        fill="none"
        stroke={INK}
        strokeWidth={1}
        strokeDasharray="1.6 1.4"
      />
      <circle cx={x} cy={y} r={1.2} fill={INK} />
    </g>
  );
}

/** A marsh tuft at (x, y), size s, as path data so many tufts share one path. */
export const tuft = (x: number, y: number, s: number) =>
  `M${x - s},${y}H${x + s}M${x},${y}V${y - s * 0.9}M${x - s * 0.45},${y}L${x - s * 0.7},${y - s * 0.65}M${x + s * 0.45},${y}L${x + s * 0.7},${y - s * 0.65}`;

// ---- claims: one mark each, batched into a few paths by paint so a street of a thousand
// claims stays a handful of SVG elements.

export type Glyph =
  | "works"
  | "fort"
  | "flag"
  | "prospect"
  | "belief"
  | "hazard"
  | "crossroads"
  | "other";

/** Paints, each one path: ink fill, paper with an ink line, marsh fill, red fill, red line,
 * gold with an ink line, and bare ink lines. */
export const PAINTS = ["ink", "paper", "marsh", "red", "redline", "gold", "line"] as const;

export type Paint = (typeof PAINTS)[number];

export type Layers = Record<Paint, string>;

export const noLayers = (): Layers => ({
  ink: "",
  paper: "",
  marsh: "",
  red: "",
  redline: "",
  gold: "",
  line: "",
});

const f1 = (v: number) => Math.round(v * 10) / 10;

const poly = (pts: [number, number][]) => `M${pts.map(([x, y]) => `${f1(x)},${f1(y)}`).join("L")}Z`;

const ring = (x: number, y: number, r: number) =>
  `M${f1(x - r)},${f1(y)}a${f1(r)},${f1(r)} 0 1,0 ${f1(2 * r)},0a${f1(r)},${f1(r)} 0 1,0 ${f1(-2 * r)},0`;

/** Add one claim's glyph at (x, y), half-size s, to the layers. Ground decides the fill of
 * works: validated is solid ink, a guess is marsh, anything else is open paper. */
export function addGlyph(
  L: Layers,
  g: Glyph,
  x: number,
  y: number,
  s: number,
  conf: string | null,
  open = true,
) {
  const solid = conf === "validated";

  switch (g) {
    case "works":
      L[solid ? "ink" : conf === "guess" ? "marsh" : "paper"] += poly([
        [x - 1.1 * s, y - 0.8 * s],
        [x + 1.1 * s, y - 0.8 * s],
        [x + 1.1 * s, y + 0.8 * s],
        [x - 1.1 * s, y + 0.8 * s],
      ]);
      break;
    case "fort": {
      const w = 1.15 * s,
        h = s;

      L[solid ? "ink" : "paper"] += poly(
        [
          [-w, h],
          [-w, -h],
          [-0.5 * w, -h],
          [-0.5 * w, -0.4 * h],
          [-0.15 * w, -0.4 * h],
          [-0.15 * w, -h],
          [0.15 * w, -h],
          [0.15 * w, -0.4 * h],
          [0.5 * w, -0.4 * h],
          [0.5 * w, -h],
          [w, -h],
          [w, h],
        ].map(([a, b]): [number, number] => [x + a, y + b]),
      );
      break;
    }
    case "flag":
      L.line += `M${f1(x - 0.55 * s)},${f1(y + 1.15 * s)}V${f1(y - 1.15 * s)}`;
      L.red += poly([
        [x - 0.55 * s, y - 1.15 * s],
        [x + 1.15 * s, y - 0.62 * s],
        [x - 0.55 * s, y - 0.1 * s],
      ]);
      break;
    case "prospect": {
      const pts: [number, number][] = [];

      for (let i = 0; i < 10; i++) {
        const r = i % 2 ? 0.55 * s : 1.3 * s,
          t = -Math.PI / 2 + (i * Math.PI) / 5;
        pts.push([x + r * Math.cos(t), y + r * Math.sin(t)]);
      }

      L.gold += poly(pts);
      break;
    }
    case "belief":
      L[conf === "guess" ? "marsh" : "paper"] += poly([
        [x, y - 1.15 * s],
        [x + 1.15 * s, y],
        [x, y + 1.15 * s],
        [x - 1.15 * s, y],
      ]);
      break;
    case "hazard": {
      const r = 1.3 * s;

      L[open ? "red" : "redline"] += poly([
        [x, y - r],
        [x + r, y + 0.8 * r],
        [x - r, y + 0.8 * r],
      ]);
      break;
    }
    case "crossroads":
      L.line += `M${f1(x - s)},${f1(y - s)}L${f1(x + s)},${f1(y + s)}M${f1(x + s)},${f1(y - s)}L${f1(x - s)},${f1(y + s)}`;

      if (open) L.paper += ring(x, y, 0.42 * s);
      break;
    default:
      L.ink += ring(x, y, 0.7 * s);
  }
}

/** Draw the layers; `w` is the line width of outlines. */
export function GlyphLayers({ L, w = 1, opacity }: { L: Layers; w?: number; opacity?: number }) {
  return (
    <g opacity={opacity} strokeLinejoin="round" pointerEvents="none" aria-hidden="true">
      {L.marsh && <path d={L.marsh} className="atlas-g-marsh" />}
      {L.paper && <path d={L.paper} className="atlas-g-paper" strokeWidth={w} />}
      {L.ink && <path d={L.ink} className="atlas-g-ink" />}
      {L.gold && <path d={L.gold} className="atlas-g-gold" strokeWidth={w * 0.8} />}
      {L.redline && <path d={L.redline} className="atlas-g-redline" strokeWidth={w * 1.2} />}
      {L.red && <path d={L.red} className="atlas-g-red" />}
      {L.line && <path d={L.line} className="atlas-g-line" strokeWidth={w * 1.2} />}
    </g>
  );
}

/** One glyph on its own, for the legend and the field guide. */
export function ClaimGlyph({
  g,
  x,
  y,
  s,
  conf = "validated",
  open = true,
}: {
  g: Glyph;
  x: number;
  y: number;
  s: number;
  conf?: string | null;
  open?: boolean;
}) {
  const L = noLayers();
  addGlyph(L, g, x, y, s, conf, open);

  return <GlyphLayers L={L} />;
}
