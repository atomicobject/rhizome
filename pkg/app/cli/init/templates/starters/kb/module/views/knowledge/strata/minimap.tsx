// Bearings over the river (SPEC-0145 US8): the whole span in miniature with the window boxed, where
// a click zooms to that period and a drag to the range, then the window's period chips with what
// each added. Both draw inside the river's SVG so they share its x frame.
import { useMemo, useState } from "react";
import type { PointerEvent } from "react";
import { added, areaPath, stackWindow, type Band, type Span } from "./layout.ts";
import { fit, periodName, periods, shortName, type Measure, type Period } from "./pins.ts";

const nf = (n: number) => Math.round(n).toLocaleString("en-US");

export function Minimap({
  bands,
  span,
  win,
  left,
  right,
  top,
  height,
  mark,
  onZoom,
}: {
  bands: Band[];
  span: Span;
  win: Span;
  left: number;
  right: number;
  top: number;
  height: number;
  /** A day to mark, such as the selected source's. */
  mark: number | null;
  onZoom: (win: Span) => void;
}) {
  const [drag, setDrag] = useState<{ from: number; to: number } | null>(null);

  const xm = (day: number) =>
    left + ((day - span.start) / (span.end - span.start)) * (right - left);

  const shape = useMemo(() => {
    const full = stackWindow(bands, span, span),
      ym = (v: number) => top + height - (v / Math.max(1, full.max)) * (height - 3),
      xs = full.days.map((i) => left + ((i + 0.5) / (span.end - span.start)) * (right - left));

    return {
      paths: full.layers.map((l) => ({
        key: l.band.key,
        color: l.band.color,
        d: areaPath(xs, l.y1.map(ym), l.y0.map(ym)),
      })),
      labels: periods(span, right - left, 70),
    };
  }, [bands, span, left, right, top, height]);

  const dayAt = (x: number) =>
    span.start +
    ((Math.max(left, Math.min(right, x)) - left) / (right - left)) * (span.end - span.start);

  const local = (event: PointerEvent<SVGRectElement>) =>
    event.clientX - event.currentTarget.ownerSVGElement!.getBoundingClientRect().left;

  const finish = (event: PointerEvent<SVGRectElement>) => {
    if (!drag) return;
    setDrag(null);
    const a = dayAt(Math.min(drag.from, drag.to)),
      b = dayAt(Math.max(drag.from, drag.to));

    if (Math.abs(drag.to - drag.from) >= 6) {
      const start = Math.floor(a),
        end = Math.max(start + 2, Math.ceil(b));

      return onZoom({ start, end: Math.min(span.end, end) });
    }

    const day = dayAt(local(event)),
      hit = shape.labels.find((p) => p.start <= day && day < p.end);

    if (hit) onZoom({ start: Math.max(span.start, hit.start), end: Math.min(span.end, hit.end) });
  };

  const x0 = xm(win.start),
    x1 = xm(win.end),
    whole = win.start <= span.start && win.end >= span.end;

  return (
    <g className="st-mini">
      <rect className="st-mini-bg" x={left} y={top} width={right - left} height={height} rx={2} />
      {shape.paths.map((p) => (
        <path key={p.key} d={p.d} fill={p.color} />
      ))}
      {!whole && (
        <>
          <rect
            className="st-mini-out"
            x={left}
            y={top}
            width={Math.max(0, x0 - left)}
            height={height}
          />
          <rect
            className="st-mini-out"
            x={x1}
            y={top}
            width={Math.max(0, right - x1)}
            height={height}
          />
        </>
      )}
      <rect
        className="st-mini-win"
        x={x0}
        y={top}
        width={Math.max(3, x1 - x0)}
        height={height}
        rx={2}
      />
      {mark !== null && (
        <line
          className="st-mini-mark"
          x1={xm(mark + 0.5)}
          x2={xm(mark + 0.5)}
          y1={top}
          y2={top + height}
        />
      )}
      {shape.labels.map((p) =>
        xm(p.start) < left - 1 || xm(p.start) + 56 > right ? null : (
          <text key={p.start} className="st-mini-label" x={xm(p.start) + 3} y={top + height + 11}>
            {shortName(p.gran, p.start)}
          </text>
        ),
      )}
      {drag && (
        <rect
          className="st-mini-drag"
          x={Math.min(drag.from, drag.to)}
          y={top}
          width={Math.abs(drag.to - drag.from)}
          height={height}
        />
      )}
      <rect
        className="st-mini-hit"
        x={left}
        y={top}
        width={right - left}
        height={height}
        role="button"
        aria-label="Overview of the whole span: click a period or drag a range to zoom"
        onPointerDown={(e) => {
          e.currentTarget.setPointerCapture(e.pointerId);
          const x = local(e);
          setDrag({ from: x, to: x });
        }}
        onPointerMove={(e) => drag && setDrag({ ...drag, to: local(e) })}
        onPointerUp={finish}
        onPointerCancel={() => setDrag(null)}
      />
    </g>
  );
}

/** The window's periods as chips: name, claims added and decisions, click to zoom to one. */
export function Chips({
  bands,
  span,
  win,
  x,
  left,
  right,
  top,
  decisionsIn,
  measure,
  onZoom,
}: {
  bands: Band[];
  span: Span;
  win: Span;
  x: (day: number) => number;
  left: number;
  right: number;
  top: number;
  decisionsIn: (start: number, end: number) => number;
  measure: Measure;
  onZoom: (win: Span) => void;
}) {
  const list = periods(win, right - left);

  return (
    <g className="st-chips">
      {list.map((p: Period) => {
        const x1 = Math.max(left, x(p.start)) + 1,
          x2 = Math.min(right, x(p.end)) - 1,
          w = x2 - x1;

        if (w < 18) return null;
        const claims = added(bands, span, p.start, p.end),
          decisions = decisionsIn(p.start, p.end);

        const name = fit(
            w > 120 ? periodName(p.gran, p.start) : shortName(p.gran, p.start),
            w - 12,
            "chip",
            measure,
          ),
          counts =
            [
              `${nf(claims)} claims · ${nf(decisions)} decision${decisions === 1 ? "" : "s"}`,
              `${nf(claims)} cl · ${nf(decisions)} ◆`,
              nf(claims),
            ].find((t) => measure(t, "num") <= w - 12) ?? "";

        const exact = p.start === win.start && p.end === win.end;

        return (
          <g
            key={p.start}
            className={`st-chip${exact ? " is-current" : ""}`}
            role="button"
            tabIndex={exact ? -1 : 0}
            aria-label={`${periodName(p.gran, p.start)}: ${nf(claims)} claims, ${nf(decisions)} decisions. Zoom in.`}
            onClick={() =>
              !exact &&
              onZoom({ start: Math.max(span.start, p.start), end: Math.min(span.end, p.end) })
            }
            onKeyDown={(e) => {
              if (exact || (e.key !== "Enter" && e.key !== " ")) return;
              e.preventDefault();
              onZoom({ start: Math.max(span.start, p.start), end: Math.min(span.end, p.end) });
            }}
          >
            <rect x={x1} y={top} width={w} height={30} rx={2} />
            <text className="st-chip-a" x={x1 + 6} y={top + 13}>
              {name}
            </text>
            <text className="st-chip-b" x={x1 + 6} y={top + 25}>
              {counts}
            </text>
          </g>
        );
      })}
    </g>
  );
}
