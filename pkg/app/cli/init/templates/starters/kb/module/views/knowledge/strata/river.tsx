// The river: stacked area bands, the hovered pin's slice of each band, source pins with labels
// and leader lines, the decisions row and the time axis. ../strata.tsx owns data and navigation.
import { useEffect, useId, useMemo, useRef, useState } from "react";
import type { PointerEvent, ReactNode } from "react";
import {
  areaPath,
  bandIndex,
  curveAt,
  format,
  slices,
  stackWindow,
  yScale,
  type Band,
  type DatedSource,
  type Span,
} from "./layout.ts";
import {
  dodge,
  glyph,
  periodName,
  pinSet,
  placePins,
  sourceKind,
  ticks,
  type Measure,
  type PinItem,
  type PlacedPin,
} from "./pins.ts";

const HEIGHT = 560,
  LEFT = 30,
  PAD_RIGHT = 6,
  LABEL_TOP = 6,
  LABEL_BASE = 148,
  TOP = 166,
  BOTTOM = HEIGHT - 70,
  DECISIONS = BOTTOM + 46,
  CARD_W = 340;

const GLYPH_CHAR = { meeting: "●", brief: "■", deck: "▲", other: "◆" } as const;

const nf = (n: number) => Math.round(n).toLocaleString("en-US");

const plural = (n: number, word: string) => `${nf(n)} ${word}${n === 1 ? "" : "s"}`;

/** Text widths from a canvas, in the fonts style.css gives pin labels. */
function canvasMeasure(): Measure {
  const ctx = document.createElement("canvas").getContext("2d"),
    css = getComputedStyle(document.documentElement);

  const sans = css.getPropertyValue("--font-sans").trim() || "system-ui, sans-serif",
    mono = css.getPropertyValue("--font-mono").trim() || "ui-monospace, monospace";

  const fonts = { main: `500 11.5px ${sans}`, sub: `400 10.5px ${sans}`, num: `500 10px ${mono}` };
  const cache = new Map<string, number>();

  return (text, font) => {
    const key = `${font}\u0000${text}`;
    let width = cache.get(key);

    if (width === undefined) {
      if (ctx) ctx.font = fonts[font];
      width = ctx ? ctx.measureText(text).width : text.length * 6.5;
      cache.set(key, width);
    }

    return width;
  };
}

function useWidth() {
  const ref = useRef<HTMLDivElement>(null),
    [width, setWidth] = useState(960);

  useEffect(() => {
    const el = ref.current;

    if (!el) return;

    const observer = new ResizeObserver(([entry]) =>
      setWidth(Math.max(480, Math.round(entry.contentRect.width))),
    );

    observer.observe(el);

    return () => observer.disconnect();
  }, []);

  return [ref, width] as const;
}

type Tip = { x: number; y: number; body: ReactNode; wide: boolean };

export function River({
  bands,
  span,
  win,
  sources,
  compressed,
  focus,
  onFocus,
  onZoom,
  onOpen,
}: {
  /** Bottom of the stack first. */
  bands: Band[];
  span: Span;
  win: Span;
  sources: DatedSource[];
  compressed: boolean;
  /** A band to pick out, from the legend. */
  focus: string | null;
  onFocus: (key: string | null) => void;
  onZoom: (win: Span) => void;
  onOpen: (path: string) => void;
}) {
  const [wrap, width] = useWidth(),
    measure = useMemo(canvasMeasure, []),
    id = useId().replace(/[^a-zA-Z0-9]/g, "");

  const [traced, setTraced] = useState<PinItem | null>(null),
    [tip, setTip] = useState<Tip | null>(null);

  const stack = useMemo(() => stackWindow(bands, span, win), [bands, span, win]),
    bandOf = useMemo(() => bandIndex(bands), [bands]),
    byKey = useMemo(() => new Map(bands.map((b) => [b.key, b])), [bands]);

  // Geometry depends on the data, window and width only, so hovering never recomputes it.
  const geo = useMemo(() => {
    const right = width - PAD_RIGHT,
      x = (day: number) => LEFT + ((day - win.start) / (win.end - win.start)) * (right - LEFT);

    const y = yScale(stack.max, compressed, TOP, BOTTOM),
      xs = stack.days.map((i) => x(span.start + i + 0.5));

    const top = stack.layers.at(-1),
      skyline = curveAt(xs, top ? top.y1.map(y) : xs.map(() => BOTTOM));

    const pins = placePins(
      pinSet(sources, win, (right - LEFT) * 0.85),
      { left: LEFT, right, labelTop: LABEL_TOP, labelBase: LABEL_BASE },
      x,
      skyline,
      measure,
    );

    const paths = stack.layers.map((l) => areaPath(xs, l.y1.map(y), l.y0.map(y)));

    const decided = pins.filter((p) => p.item.decisions),
      decisionX = dodge(
        decided.map((p) => ({ x: p.x, w: p.item.decisions > 1 ? 34 : 12 })),
        LEFT,
        right,
      );

    const decisions = decided.map((pin, i) => ({ pin, x: decisionX[i] }));

    return { right, x, y, xs, pins, paths, decisions, ticks: ticks(win, right - LEFT) };
  }, [stack, compressed, width, win, span, sources, measure]);

  const { right, x, y, xs, pins } = geo,
    lit = traced ? slices(stack, traced.sources, span.start, bandOf) : null;

  useEffect(() => setTraced(null), [win]);

  const place = (event: PointerEvent<Element>) => {
    const box = wrap.current!.getBoundingClientRect();

    return { x: event.clientX - box.left, y: event.clientY - box.top };
  };

  const show = (at: { x: number; y: number }, body: ReactNode, wide = false) =>
    setTip({
      x: Math.max(0, Math.min(at.x + 14, width - (wide ? CARD_W : 260))),
      y: at.y + 14,
      body,
      wide,
    });

  const move = (at: { x: number; y: number }) =>
    setTip(
      (t) =>
        t && {
          ...t,
          x: Math.max(0, Math.min(at.x + 14, width - (t.wide ? CARD_W : 260))),
          y: at.y + 14,
        },
    );

  const hide = () => {
    setTip(null);
    setTraced(null);
  };

  const activate = (item: PinItem) => {
    hide();

    if (item.gran) onZoom({ start: item.start, end: item.end });
    else onOpen(item.sources[0].id);
  };

  const enterPin = (pin: PlacedPin, at: { x: number; y: number }) => {
    setTraced(pin.item);
    show(at, <PinCard item={pin.item} bandOf={bandOf} bands={byKey} />, true);
  };

  const bandTip = (band: Band, event: PointerEvent<Element>) => {
    const at = place(event),
      day = Math.floor(win.start + ((at.x - LEFT) / (right - LEFT)) * (win.end - win.start)),
      i = Math.max(0, Math.min(band.cum.length - 1, day - span.start));

    show(
      at,
      <>
        <b>{band.title}</b>
        <span className="st-tip-sub">
          {plural(band.cum[i], "claim")} by{" "}
          {format(span.start + i, { month: "short", day: "numeric", year: "numeric" })}
        </span>
      </>,
    );
  };

  const caption =
    stack.base < 0
      ? "Claims held"
      : `Claims added since ${format(span.start + stack.base + 1, { month: "short", day: "numeric" })}`;

  return (
    <div ref={wrap} className="st-river" onPointerLeave={hide}>
      <svg
        width={width}
        height={HEIGHT}
        role="img"
        aria-label={`River of ${plural(bands.length, "band")} with ${plural(pins.length, "pin")}`}
        className={traced ? "is-tracing" : focus ? "is-focused" : undefined}
      >
        <defs>
          <clipPath id={`${id}-clip`}>
            <rect x={LEFT} y={0} width={right - LEFT} height={HEIGHT} />
          </clipPath>
          <pattern id={`${id}-tx0`} patternUnits="userSpaceOnUse" width={8} height={8}>
            <circle cx={2} cy={2} r={0.7} className="st-tx" />
          </pattern>
          <pattern id={`${id}-tx1`} patternUnits="userSpaceOnUse" width={8} height={8}>
            <path d="M0 4h4" className="st-tx-line" />
          </pattern>
          <pattern id={`${id}-tx2`} patternUnits="userSpaceOnUse" width={8} height={8}>
            <path d="M0 8L8 0" className="st-tx-line" />
          </pattern>
        </defs>
        <g clipPath={`url(#${id}-clip)`}>
          {geo.ticks.map((t) => (
            <line
              key={t.day}
              className="st-grid"
              x1={x(t.day)}
              x2={x(t.day)}
              y1={TOP - 6}
              y2={BOTTOM}
            />
          ))}
          {stack.layers.map((layer, i) => {
            const d = geo.paths[i],
              key = layer.band.key;

            return (
              <g
                key={key}
                className={`st-band${focus && focus !== key ? " is-dim" : ""}`}
                onPointerEnter={() => onFocus(key)}
                onPointerMove={(e) => bandTip(layer.band, e)}
                onPointerLeave={() => {
                  onFocus(null);
                  setTip(null);
                }}
              >
                <path d={d} fill={layer.band.color} />
                <path d={d} fill={`url(#${id}-tx${i % 3})`} className="st-texture" />
              </g>
            );
          })}
          {lit &&
            stack.layers.map(({ band, y1 }) => {
              const added = lit.get(band.key);
              const from = added ? Math.max(0, added.findIndex((v) => v > 0) - 1) : -1;

              if (!added || from < 0) return null;
              const upper = y1.slice(from);

              return (
                <path
                  key={band.key}
                  className="st-slice"
                  fill={band.color}
                  d={areaPath(
                    xs.slice(from),
                    upper.map(y),
                    upper.map((v, j) => y(v - added[from + j])),
                  )}
                />
              );
            })}
        </g>
        <text
          className="st-ycap"
          transform={`translate(${LEFT - 14},${(TOP + BOTTOM) / 2}) rotate(-90)`}
        >
          {caption}
          {compressed ? " (compressed)" : ""} ↑
        </text>
        <line className="st-axis" x1={LEFT} x2={right} y1={BOTTOM} y2={BOTTOM} />
        {geo.ticks.map((t) =>
          x(t.day) < LEFT + 20 || x(t.day) > right - 20 ? null : (
            <g key={t.day} className="st-tick" transform={`translate(${x(t.day)},${BOTTOM})`}>
              <line y2={4} />
              <text y={16}>{t.label}</text>
            </g>
          ),
        )}
        {pins.map((pin) => {
          const kind = pin.item.gran ? "bin" : sourceKind(pin.item.sources[0].kind),
            at = `translate(${pin.lx},${pin.ly})${pin.rotated ? " rotate(-45)" : ""}`,
            on = traced?.key === pin.item.key;

          return (
            <g
              key={pin.item.key}
              className={`st-pin${pin.item.gran ? " is-bin" : ""}${on ? " is-on" : ""}`}
              role="button"
              tabIndex={0}
              aria-label={pinLabel(pin.item)}
              onPointerEnter={(e) => enterPin(pin, place(e))}
              onPointerMove={(e) => move(place(e))}
              onPointerLeave={hide}
              onFocus={() => enterPin(pin, { x: pin.x, y: pin.y })}
              onBlur={hide}
              onClick={() => activate(pin.item)}
              onKeyDown={(e) => {
                if (e.key !== "Enter" && e.key !== " ") return;
                e.preventDefault();
                activate(pin.item);
              }}
            >
              <path className="st-stem" d={pin.stem} />
              <path className="st-hit" d={pin.stem} />
              {pin.lw > 0 && (
                <rect
                  className="st-label-bg"
                  x={pin.lx - 7}
                  y={pin.ly - 9}
                  width={pin.lw}
                  height={28}
                  rx={3}
                />
              )}
              <path
                className="st-tag"
                d={glyph(kind, 20)}
                transform={`translate(${pin.lx},${pin.ly})`}
              />
              <text
                className="st-l1"
                transform={at}
                x={8}
                y={pin.rotated && pin.sub ? -2 : 0}
                dy=".35em"
              >
                {pin.main}
                <tspan className="st-n" dx={5}>
                  {pin.count}
                </tspan>
              </text>
              {pin.sub && (
                <text className="st-l2" transform={at} x={8} y={pin.rotated ? 10 : 12} dy=".35em">
                  {pin.sub}
                </text>
              )}
              <path
                className="st-glyph"
                d={glyph(kind, Math.PI * pin.r * pin.r)}
                transform={`translate(${pin.x},${pin.y})`}
              />
              {pin.item.gran && pin.r >= 7 && (
                <text className="st-cnt" x={pin.x} y={pin.y} dy=".35em">
                  {pin.item.sources.length}
                </text>
              )}
            </g>
          );
        })}
        {geo.decisions.map(({ pin, x: at }) => (
          <g
            key={pin.item.key}
            className="st-decision"
            transform={`translate(${pin.item.decisions > 1 ? at - 6 : at},${DECISIONS})`}
            onPointerEnter={(e) =>
              show(
                place(e),
                <>
                  <b>{plural(pin.item.decisions, "decision")}</b>
                  <span className="st-tip-sub">recorded from {pinTitle(pin.item)}</span>
                </>,
              )
            }
            onPointerLeave={() => setTip(null)}
            onClick={() => activate(pin.item)}
          >
            <path
              d={pin.item.decisions > 1 ? "M0,-7L7,0L0,7L-7,0Z" : "M0,-4.5L4.5,0L0,4.5L-4.5,0Z"}
            />
            {pin.item.decisions > 1 && (
              <text x={10} y={4}>
                {nf(pin.item.decisions)}
              </text>
            )}
          </g>
        ))}
      </svg>
      {tip && (
        <div
          className={`st-tip${tip.wide ? " is-card" : ""}`}
          style={{ left: tip.x, top: Math.min(tip.y, HEIGHT - 40) }}
          role="tooltip"
        >
          {tip.body}
        </div>
      )}
    </div>
  );
}

const capital = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);

function pinTitle(item: PinItem) {
  return item.gran ? periodName(item.gran, item.start) : item.sources[0].title;
}

function pinLabel(item: PinItem) {
  const what = `${pinTitle(item)}: ${plural(item.claims, "claim")}`;

  return item.gran
    ? `${what} from ${plural(item.sources.length, "source")}. Zoom in.`
    : `${what}. Open the source.`;
}

/** The hover card: what a source (or a period's sources) added, by band. */
function PinCard({
  item,
  bandOf,
  bands,
}: {
  item: PinItem;
  bandOf: Map<string, string>;
  bands: Map<string, Band>;
}) {
  const byBand = new Map<string, number>();

  for (const [id, n] of item.byArea) {
    const key = bandOf.get(id);

    if (key) byBand.set(key, (byBand.get(key) ?? 0) + n);
  }

  const rows = [...byBand].sort((a, b) => b[1] - a[1]),
    first = item.sources[0];

  const counts = [
    item.decisions ? plural(item.decisions, "decision") : null,
    item.risks ? plural(item.risks, "risk") : null,
  ].filter(Boolean);

  return (
    <>
      {item.gran ? (
        <span className="st-tip-k">
          {capital(item.gran)} · {plural(item.sources.length, "source")} ·{" "}
          {plural(item.claims, "claim")} added
        </span>
      ) : (
        <span className="st-tip-k">
          {GLYPH_CHAR[sourceKind(first.kind)]} {capital(first.kind ?? "source")} ·{" "}
          {format(first.day, { weekday: "long", month: "long", day: "numeric", year: "numeric" })}
        </span>
      )}
      <b className="st-tip-title">{pinTitle(item)}</b>
      {!item.gran && first.headline && <i className="st-tip-sub">{first.headline}</i>}
      {item.gran && (
        <span className="st-tip-sub">
          {[...item.byKind]
            .sort((a, b) => b[1] - a[1])
            .map(([kind, n]) => plural(n, kind === "other" ? "other source" : kind))
            .join(" · ")}
        </span>
      )}
      {rows.length > 0 && (
        <>
          <span className="st-bar">
            {rows.map(([key, n]) => (
              <i key={key} style={{ flex: n, background: bands.get(key)?.color }} />
            ))}
          </span>
          <span className="st-by-area">
            {rows.slice(0, 8).map(([key, n]) => (
              <span key={key}>
                <i style={{ background: bands.get(key)?.color }} />
                {bands.get(key)?.title} {nf(n)}
              </span>
            ))}
          </span>
        </>
      )}
      {item.gran && (
        <>
          <span className="st-tip-k2">Biggest sources</span>
          <ul>
            {item.sources.slice(0, 5).map((s) => (
              <li key={s.id}>
                {GLYPH_CHAR[sourceKind(s.kind)]} {s.headline || s.title}{" "}
                <span className="st-tip-dim">
                  · {format(s.day, { month: "short", day: "numeric" })} · {nf(s.claims)}
                </span>
              </li>
            ))}
            {item.sources.length > 5 && (
              <li className="st-tip-dim">+{nf(item.sources.length - 5)} more</li>
            )}
          </ul>
        </>
      )}
      {counts.length > 0 && <span className="st-tip-k2">Contributed {counts.join(" and ")}</span>}
      <span className="st-tip-go">
        {item.gran
          ? `Click to zoom into this ${item.gran} →`
          : `Click to open this ${first.kind ?? "source"} →`}
      </span>
    </>
  );
}
