// The river: the bearings strip, stacked area bands labelled inside, risk lines and decision cuts
// from individual claims, the hovered or selected pin's slice of each band, source pins with labels
// and leader lines, the decisions lane and the time axis. ../strata.tsx owns data and navigation.
import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { PointerEvent, ReactNode } from "react";
import {
  areaPath,
  bandIndex,
  curveAt,
  format,
  labelSpot,
  linePath,
  slices,
  stackWindow,
  yScale,
  type Band,
  type DatedSource,
  type RiverEvent,
  type Span,
} from "./layout.ts";
import {
  binEnd,
  binStart,
  dodge,
  fit,
  glyph,
  periodName,
  pinSet,
  placePins,
  sourceItem,
  sourceKind,
  ticks,
  type Measure,
  type PinItem,
  type PlacedPin,
} from "./pins.ts";
import { PinCard, byBand, pinLabel, plural } from "./card.tsx";
import { Chips, Minimap } from "./minimap.tsx";

const LEFT = 30,
  PAD_RIGHT = 8,
  MINI_TOP = 2,
  MINI_H = 30,
  CHIP_Y = 50,
  LABEL_TOP = 86,
  LABEL_BASE = 228,
  TOP = 246,
  FOOT = 80,
  MIN_W = 720,
  MIN_H = 560,
  /** Risk lines and decision cuts drawn at most, so a busy window stays readable. */
  MAX_RISKS = 60,
  MAX_CUTS = 160;

const nf = (n: number) => Math.round(n).toLocaleString("en-US");

/** Text widths from a canvas, in the fonts style.css gives pin labels. */
function canvasMeasure(): Measure {
  const ctx = document.createElement("canvas").getContext("2d"),
    css = getComputedStyle(document.documentElement);

  const sans = css.getPropertyValue("--font-sans").trim() || "system-ui, sans-serif",
    mono = css.getPropertyValue("--font-mono").trim() || "ui-monospace, monospace";

  const fonts = {
    main: `500 11.5px ${sans}`,
    sub: `400 10.5px ${sans}`,
    num: `500 10px ${mono}`,
    chip: `600 12px ${sans}`,
    band: `600 12px ${sans}`,
  };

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

/** The scroller's size: the river fills it, and scrolls sideways when narrower than MIN_W. */
function useSize() {
  const ref = useRef<HTMLDivElement>(null),
    [size, setSize] = useState({ width: 960, height: MIN_H });

  useEffect(() => {
    const el = ref.current;

    if (!el) return;

    const observer = new ResizeObserver(([entry]) =>
      setSize({
        width: Math.round(entry.contentRect.width),
        height: Math.round(entry.contentRect.height),
      }),
    );

    observer.observe(el);

    return () => observer.disconnect();
  }, []);

  return [ref, size] as const;
}

/** A tooltip at a pointer position in viewport coordinates; it is fixed, so no scroller clips it. */
type Tip = { x: number; y: number; body: ReactNode; wide: boolean };

const pointer = (event: { clientX: number; clientY: number }) => ({
  x: event.clientX,
  y: event.clientY,
});

const centre = (el: Element) => {
  const box = el.getBoundingClientRect();

  return { x: box.left + box.width / 2, y: box.top + box.height / 2 };
};

type Lane = {
  x: number;
  events: RiverEvent[];
  count: number;
  bin: Span | null;
  pin: PinItem | null;
};

export function River({
  bands,
  span,
  win,
  sources,
  compressed,
  focus,
  onFocus,
  onFollow,
  followed,
  onZoom,
  selected,
  onSelect,
  events,
  renderClaims,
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
  /** Follow a band (or stop following it) on click or tap, which touch needs in place of hover. */
  onFollow: (key: string) => void;
  followed: string | null;
  onZoom: (win: Span) => void;
  /** The source whose claims the side panel shows. */
  selected: DatedSource | null;
  onSelect: (id: string) => void;
  /** Risks and decisions from individual claims; null past the claim cap (grouped counts only). */
  events: RiverEvent[] | null;
  /** The hover card's claim rows for a pin. */
  renderClaims: (item: PinItem) => ReactNode;
}) {
  const [scroller, size] = useSize(),
    canvas = useRef<HTMLDivElement>(null),
    tipEl = useRef<HTMLDivElement>(null),
    measure = useMemo(canvasMeasure, []),
    id = useId().replace(/[^a-zA-Z0-9]/g, "");

  const width = Math.max(MIN_W, size.width),
    height = Math.max(MIN_H, size.height),
    bottom = height - FOOT,
    lane = bottom + 42;

  const [traced, setTraced] = useState<PinItem | null>(null),
    [tip, setTip] = useState<Tip | null>(null),
    [hot, setHot] = useState<Set<string> | null>(null);

  const stack = useMemo(() => stackWindow(bands, span, win), [bands, span, win]),
    bandOf = useMemo(() => bandIndex(bands), [bands]),
    byKey = useMemo(() => new Map(bands.map((b) => [b.key, b])), [bands]);

  // Geometry depends on the data, window and size only, so hovering never recomputes it.
  const geo = useMemo(() => {
    const right = width - PAD_RIGHT,
      x = (day: number) => LEFT + ((day - win.start) / (win.end - win.start)) * (right - LEFT);

    const y = yScale(stack.max, compressed, TOP, bottom),
      xs = stack.days.map((i) => x(span.start + i + 0.5));

    const px = stack.layers.map((l) => {
      const upper = l.y1.map(y),
        lower = l.y0.map(y);

      return { band: l.band, upper, lower, top: curveAt(xs, upper), bottom: curveAt(xs, lower) };
    });

    const skyline = px.at(-1)?.top ?? (() => bottom);

    const set = pinSet(sources, win, (right - LEFT) * 0.85),
      pins = placePins(
        set,
        { left: LEFT, right, labelTop: LABEL_TOP, labelBase: LABEL_BASE },
        x,
        skyline,
        measure,
      );

    const order = new Map(bands.map((b, i) => [b.key, i]));

    // Each source pin is a cross-section of what it added: its glyph filled with the bands' share,
    // stacked in the river's order.
    const cores = pins.map((p) => {
      if (p.item.gran) return [];
      const rows = byBand(p.item, bandOf).sort((a, b) => order.get(a[0])! - order.get(b[0])!),
        total = rows.reduce((n, r) => n + r[1], 0),
        h = 2 * p.r + 2;

      let at = p.y + p.r + 1;

      return rows.map(([key, n]) => {
        const seg = { key, y: at - (total ? (n / total) * h : 0), h: total ? (n / total) * h : 0 };

        at = seg.y;

        return seg;
      });
    });

    const labels = px.map((l) => {
      const title = l.band.title,
        spot = (text: string) =>
          labelSpot(l.top, l.bottom, measure(text, "band") + 8, LEFT + 4, right - 4, 16);

      const full = spot(title);

      if (full) return { text: title, ...full };
      const short = fit(title, 110, "band", measure),
        at = short && short !== title ? spot(short) : null;

      return at ? { text: short, ...at } : null;
    });

    // Lines and cuts only once pins are single sources, as the comp does; grouped views show
    // where each risk opened and leave decisions to the lane.
    const inWin = (e: RiverEvent) => e.day >= win.start && e.day < win.end,
      close = !set.gran,
      risks = (events ?? []).filter((e) => e.kind === "risk" && inWin(e)).slice(-MAX_RISKS),
      decided = (events ?? []).filter((e) => e.kind === "decision" && inWin(e));

    const pxOf = new Map(px.map((l) => [l.band.key, l]));

    const perBand = new Map<string, RiverEvent[]>();

    for (const r of risks) perBand.set(r.bands[0], [...(perBand.get(r.bands[0]) ?? []), r]);

    const riskLines = risks.flatMap((r) => {
      const l = pxOf.get(r.bands[0]);

      if (!l) return [];
      const group = perBand.get(r.bands[0])!,
        off = close ? (group.indexOf(r) - (group.length - 1) / 2) * 3 : 0,
        x0 = x(r.day + 0.5),
        mid = (at: number) => (l.top(at) + l.bottom(at)) / 2 + off;

      const pts = [x0, ...xs.filter((v) => v > x0 + 1)];

      return [{ event: r, x: x0, y: mid(x0), d: close ? linePath(pts, pts.map(mid)) : "" }];
    });

    const cuts =
      close && decided.length <= MAX_CUTS
        ? decided.flatMap((e) =>
            e.bands.flatMap((key) => {
              const l = pxOf.get(key),
                at = x(e.day + 0.5);

              if (!l) return [];
              const y1 = l.top(at),
                y2 = l.bottom(at);

              return y2 - y1 >= 2 ? [{ event: e, key, x: at, y1, y2 }] : [];
            }),
          )
        : [];

    // The decisions lane: by day when pins are single sources, else by the pins' period.
    let lanes: Lane[];

    if (events) {
      const groups = new Map<number, RiverEvent[]>();

      for (const e of decided) {
        const key = set.gran ? binStart(e.day, set.gran) : e.day;

        groups.set(key, [...(groups.get(key) ?? []), e]);
      }

      lanes = [...groups].map(([key, list]) => {
        const bin = set.gran ? { start: key, end: binEnd(key, set.gran) } : null,
          mid = bin ? (Math.max(bin.start, win.start) + Math.min(bin.end, win.end)) / 2 : key + 0.5;

        return { x: x(mid), events: list, count: list.length, bin, pin: null };
      });
    } else
      lanes = pins
        .filter((p) => p.item.decisions)
        .map((p) => ({
          x: p.x,
          events: [],
          count: p.item.decisions,
          bin: p.item.gran ? { start: p.item.start, end: p.item.end } : null,
          pin: p.item,
        }));

    lanes.sort((a, b) => a.x - b.x);
    const laneX = dodge(
      lanes.map((l) => ({ x: l.x, w: l.count > 4 ? 34 : 12 })),
      LEFT,
      right,
    );

    lanes.forEach((l, i) => (l.x = laneX[i]));

    return {
      right,
      x,
      y,
      xs,
      pins,
      cores,
      labels,
      riskLines,
      cuts,
      lanes,
      paths: px.map((l) => areaPath(xs, l.upper, l.lower)),
      ticks: ticks(win, right - LEFT),
    };
  }, [stack, compressed, width, bottom, win, span, sources, measure, bands, bandOf, events]);

  const { right, x, y, xs, pins } = geo;

  const selectedItem = useMemo(
    () => (selected ? sourceItem(selected, win) : null),
    [selected, win],
  );

  const active = traced ?? selectedItem,
    lit = active ? slices(stack, active.sources, span.start, bandOf) : null;

  useEffect(() => setTraced(null), [win]);

  // Narrower than the drawing (a phone), open on the latest part of the river.
  const opened = useRef(false);

  useEffect(() => {
    const el = scroller.current;

    if (!el || opened.current || el.scrollWidth <= el.clientWidth) return;
    opened.current = true;
    el.scrollLeft = el.scrollWidth;
  }, [width, scroller]);

  // Below and right of the pointer when it fits the window, else above or left; measured after
  // render since a card's height depends on what it lists.
  useLayoutEffect(() => {
    const el = tipEl.current;

    if (!el || !tip) return;
    const w = el.offsetWidth,
      h = el.offsetHeight,
      W = window.innerWidth,
      H = window.innerHeight;

    const left = tip.x + 14 + w <= W - 8 ? tip.x + 14 : Math.max(8, tip.x - 14 - w),
      top = tip.y + 14 + h <= H - 8 ? tip.y + 14 : Math.max(8, Math.min(H - 8 - h, tip.y - 12 - h));

    el.style.left = `${left}px`;
    el.style.top = `${top}px`;
  });

  const show = (point: { x: number; y: number }, body: ReactNode, wide = false) =>
    setTip({ ...point, body, wide });

  const move = (point: { x: number; y: number }) => setTip((t) => t && { ...t, ...point });

  /** The day under the pointer, in the river's own frame. */
  const dayAt = (event: PointerEvent<Element>) =>
    win.start +
    ((event.clientX - canvas.current!.getBoundingClientRect().left - LEFT) / (right - LEFT)) *
      (win.end - win.start);

  const hide = () => {
    setTip(null);
    setTraced(null);
    setHot(null);
  };

  const activate = (item: PinItem) => {
    hide();

    if (item.gran) onZoom({ start: item.start, end: item.end });
    else onSelect(item.sources[0].id);
  };

  const enterPin = (pin: PlacedPin, point: { x: number; y: number }) => {
    setTraced(pin.item);
    show(
      point,
      <PinCard item={pin.item} bandOf={bandOf} bands={byKey} claims={renderClaims(pin.item)} />,
      true,
    );
  };

  const bandTip = (band: Band, event: PointerEvent<Element>) => {
    const i = Math.max(0, Math.min(band.cum.length - 1, Math.floor(dayAt(event)) - span.start));

    show(
      pointer(event),
      <>
        <b>{band.title}</b>
        <span className="st-tip-sub">
          {plural(band.cum[i], "claim")} by{" "}
          {format(span.start + i, { month: "short", day: "numeric", year: "numeric" })}
          {band.daily[i] >= 0.5 ? ` · ${nf(band.daily[i])} added that day` : ""}
        </span>
        <span className="st-tip-go">
          {followed === band.key ? "Click to show every area" : "Click to follow this area"}
        </span>
      </>,
    );
  };

  const decisionsIn = (start: number, end: number) =>
    events
      ? events.filter((e) => e.kind === "decision" && e.day >= start && e.day < end).length
      : sources.reduce((n, s) => n + (s.day >= start && s.day < end ? s.decisions : 0), 0);

  const selectSourceOf = (e: RiverEvent) => {
    if (e.sourceId) onSelect(e.sourceId);
  };

  const caption =
    stack.base < 0
      ? "Claims held"
      : `Claims added since ${format(span.start + stack.base + 1, { month: "short", day: "numeric" })}`;

  const isOn = (item: PinItem) =>
    traced ? traced.key === item.key : !!selected && item.sources.some((s) => s.id === selected.id);

  return (
    <div ref={scroller} className="st-river" onPointerLeave={hide}>
      <div ref={canvas} className="st-canvas" style={{ width, height }}>
        <svg
          width={width}
          height={height}
          role="img"
          aria-label={`River of ${plural(bands.length, "band")} with ${plural(pins.length, "pin")}`}
          className={active ? "is-tracing" : focus ? "is-focused" : undefined}
        >
          <defs>
            <clipPath id={`${id}-clip`}>
              <rect x={LEFT} y={0} width={right - LEFT} height={height} />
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
          <Minimap
            bands={bands}
            span={span}
            win={win}
            left={LEFT}
            right={right}
            top={MINI_TOP}
            height={MINI_H}
            mark={selected?.day ?? null}
            onZoom={onZoom}
          />
          <Chips
            bands={bands}
            span={span}
            win={win}
            x={x}
            left={LEFT}
            right={right}
            top={CHIP_Y}
            decisionsIn={decisionsIn}
            measure={measure}
            onZoom={onZoom}
          />
          <g clipPath={`url(#${id}-clip)`}>
            {geo.ticks.map((t) => (
              <line
                key={t.day}
                className="st-grid"
                x1={x(t.day)}
                x2={x(t.day)}
                y1={TOP - 6}
                y2={bottom}
              />
            ))}
            {stack.layers.map((layer, i) => {
              const d = geo.paths[i],
                key = layer.band.key,
                label = geo.labels[i];

              return (
                <g
                  key={key}
                  className={`st-band${focus && focus !== key ? " is-dim" : ""}`}
                  onPointerEnter={() => onFocus(key)}
                  onClick={() => onFollow(key)}
                  onPointerMove={(e) => bandTip(layer.band, e)}
                  onPointerLeave={() => {
                    onFocus(null);
                    setTip(null);
                  }}
                >
                  <path d={d} fill={layer.band.color} />
                  <path d={d} fill={`url(#${id}-tx${i % 3})`} className="st-texture" />
                  {label && (
                    <text className="st-band-label" x={label.x} y={label.y} dy=".35em">
                      {label.text}
                    </text>
                  )}
                </g>
              );
            })}
            {geo.cuts.map((c) => (
              <line
                key={`${c.event.path}:${c.key}`}
                className={`st-cut${hot && !hot.has(c.event.path) ? " is-cold" : ""}`}
                x1={c.x}
                x2={c.x}
                y1={c.y1}
                y2={c.y2}
              />
            ))}
            {geo.riskLines.map((r) => (
              <g
                key={r.event.path}
                className="st-risk"
                onPointerMove={(e) =>
                  show(
                    pointer(e),
                    <>
                      <span className="st-tip-k">
                        Risk · opened {format(r.event.day, { month: "short", day: "numeric" })}
                      </span>
                      <b>{r.event.title}</b>
                      <span className="st-tip-sub">
                        {byKey.get(r.event.bands[0])?.title}
                        {r.event.sourceId ? " · click to see where it surfaced" : ""}
                      </span>
                    </>,
                  )
                }
                onPointerLeave={() => setTip(null)}
                onClick={() => selectSourceOf(r.event)}
              >
                {r.d && <path className="st-risk-line" d={r.d} />}
                <path className="st-risk-crack" d={`M${r.x - 1},${r.y - 8}l3,4l-4,3l4,3l-3,4`} />
                <path className="st-hit" d={r.d || `M${r.x},${r.y - 8}v16`} />
              </g>
            ))}
            {lit &&
              stack.layers.map(({ band, y1 }) => {
                const more = lit.get(band.key);
                const from = more ? Math.max(0, more.findIndex((v) => v > 0) - 1) : -1;

                if (!more || from < 0) return null;
                const upper = y1.slice(from);

                return (
                  <path
                    key={band.key}
                    className="st-slice"
                    fill={band.color}
                    d={areaPath(
                      xs.slice(from),
                      upper.map(y),
                      upper.map((v, j) => y(v - more[from + j])),
                    )}
                  />
                );
              })}
          </g>
          <text
            className="st-ycap"
            transform={`translate(${LEFT - 14},${(TOP + bottom) / 2}) rotate(-90)`}
          >
            {caption}
            {compressed ? " (compressed)" : ""} ↑
          </text>
          <line className="st-axis" x1={LEFT} x2={right} y1={bottom} y2={bottom} />
          {geo.ticks.map((t) =>
            x(t.day) < LEFT + 20 || x(t.day) > right - 20 ? null : (
              <g key={t.day} className="st-tick" transform={`translate(${x(t.day)},${bottom})`}>
                <line y2={4} />
                <text y={16}>{t.label}</text>
              </g>
            ),
          )}
          {pins.map((pin, index) => {
            const kind = pin.item.gran
                ? "bin"
                : sourceKind(pin.item.sources[0].kind, pin.item.sources[0].id),
              at = `translate(${pin.lx},${pin.ly})${pin.rotated ? " rotate(-45)" : ""}`,
              line = pin.rotated && pin.sub ? -2 : 0,
              shape = glyph(kind, Math.PI * pin.r * pin.r);

            return (
              <g
                key={pin.item.key}
                className={`st-pin${pin.item.gran ? " is-bin" : ""}${isOn(pin.item) ? " is-on" : ""}`}
                role="button"
                tabIndex={0}
                aria-label={pinLabel(pin.item)}
                onPointerEnter={(e) => enterPin(pin, pointer(e))}
                onPointerMove={(e) => move(pointer(e))}
                onPointerLeave={hide}
                onFocus={(e) => enterPin(pin, centre(e.currentTarget))}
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
                <text className="st-l1" transform={at} x={8} y={line} dy=".35em">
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
                {geo.cores[index].length > 0 && (
                  <>
                    <clipPath id={`${id}-core${index}`}>
                      <path d={shape} transform={`translate(${pin.x},${pin.y})`} />
                    </clipPath>
                    <g clipPath={`url(#${id}-core${index})`}>
                      {geo.cores[index].map((seg) => (
                        <rect
                          key={seg.key}
                          x={pin.x - pin.r - 2}
                          y={seg.y}
                          width={2 * pin.r + 4}
                          height={seg.h + 0.4}
                          fill={byKey.get(seg.key)?.color}
                        />
                      ))}
                    </g>
                  </>
                )}
                <path
                  className={`st-glyph${geo.cores[index].length ? " is-core" : ""}`}
                  d={shape}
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
          {geo.lanes.map((l) => {
            const where = l.bin
              ? periodName(binGran(l.bin), l.bin.start)
              : l.events[0]
                ? format(l.events[0].day, { weekday: "short", month: "short", day: "numeric" })
                : "";

            const enter = (e: PointerEvent<Element>) => {
              setHot(l.events.length ? new Set(l.events.map((v) => v.path)) : null);
              show(
                pointer(e),
                <>
                  <span className="st-tip-k">
                    {plural(l.count, "decision")}
                    {where ? ` · ${where}` : ""}
                  </span>
                  {l.events.slice(0, 6).map((v) => (
                    <span key={v.path} className="st-tip-sub">
                      ◆ {v.title}
                    </span>
                  ))}
                  {l.events.length > 6 && (
                    <span className="st-tip-dim">+{nf(l.events.length - 6)} more</span>
                  )}
                  <span className="st-tip-go">
                    {l.bin ? "Click to zoom in →" : "Click to see where they were made →"}
                  </span>
                </>,
              );
            };

            const click = () => {
              hide();

              if (l.bin)
                onZoom({
                  start: Math.max(span.start, l.bin.start),
                  end: Math.min(span.end, l.bin.end),
                });
              else if (l.pin) activate(l.pin);
              else if (l.events[0]) selectSourceOf(l.events[0]);
            };

            const leave = () => {
              setTip(null);
              setHot(null);
            };

            return l.count > 4 ? (
              <g
                key={l.x}
                className="st-decision"
                transform={`translate(${l.x - 6},${lane})`}
                onPointerEnter={enter}
                onPointerLeave={leave}
                onClick={click}
              >
                <path d="M0,-7L7,0L0,7L-7,0Z" />
                <text x={10} y={4}>
                  {nf(l.count)}
                </text>
              </g>
            ) : (
              <g
                key={l.x}
                className="st-decision"
                transform={`translate(${l.x},${lane - 12})`}
                onPointerEnter={enter}
                onPointerLeave={leave}
                onClick={click}
              >
                {Array.from({ length: l.count }, (_, k) => (
                  <path
                    key={k}
                    transform={`translate(0,${k * 10})`}
                    d="M0,-4.5L4.5,0L0,4.5L-4.5,0Z"
                  />
                ))}
              </g>
            );
          })}
        </svg>
        {tip && (
          <div ref={tipEl} className={`st-tip${tip.wide ? " is-card" : ""}`} role="tooltip">
            {tip.body}
          </div>
        )}
      </div>
    </div>
  );
}

/** A lane bin's period, from its length. */
function binGran(bin: Span) {
  const days = bin.end - bin.start;

  return days <= 7 ? "week" : days <= 31 ? "month" : "quarter";
}
