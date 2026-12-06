// The zoomable circle pack: SVG circles for the marks around the focus, curved rim titles on large
// containers, centred labels on smaller ones, and an animated zoom between foci like the comp's.
import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { easeCubicInOut, interpolateZoom, type View } from "./pack.ts";
import { ancestors, frame, marks, type StructNode } from "./tree.ts";

const ARC_LABEL = 84;

const PILL_LABEL = 26;

function useSize<T extends HTMLElement>() {
  const ref = useRef<T>(null);
  const [size, setSize] = useState({ width: 640, height: 640 });
  useLayoutEffect(() => {
    const el = ref.current;

    if (!el) return;

    const observer = new ResizeObserver(([entry]) => {
      const { width, height } = entry.contentRect;

      if (width && height) setSize({ width, height });
    });

    observer.observe(el);

    return () => observer.disconnect();
  }, []);

  return [ref, size] as const;
}

/**
 * The view, animated toward the focus's frame whenever the focus changes, and the focus it left,
 * whose marks stay drawn while the zoom runs so circles leave rather than vanish.
 */
function useZoom(focus: StructNode) {
  const [view, setView] = useState<View>(() => frame(focus));
  const viewRef = useRef(view);
  const last = useRef(focus);
  const [from, setFrom] = useState<StructNode | null>(null);
  useEffect(() => {
    const old = last.current;
    last.current = focus;
    const start = viewRef.current;
    const end = frame(focus);

    if (start.every((v, i) => v === end[i])) return;
    const reduce = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

    const step = (v: View) => {
      viewRef.current = v;
      setView(v);
    };

    if (reduce) {
      step(end);

      return;
    }

    if (old !== focus) setFrom(old);
    const zoom = interpolateZoom(start, end);
    const duration = Math.max(460, Math.min(920, zoom.duration * 0.62));
    const t0 = performance.now();
    let raf = 0;

    const tick = (now: number) => {
      const t = Math.min(1, (now - t0) / duration);
      step(t < 1 ? zoom(easeCubicInOut(t)) : end);

      if (t < 1) raf = requestAnimationFrame(tick);
      else setFrom(null);
    };

    raf = requestAnimationFrame(tick);

    return () => cancelAnimationFrame(raf);
  }, [focus]);

  return { view, from };
}

function shorten(title: string, max: number) {
  if (title.length <= max) return title;

  return `${title.slice(0, Math.max(6, max - 1)).replace(/\s+\S*$/, "")}…`;
}

const countLabel = (n: StructNode) => (n.kind === "more" ? "" : ` · ${n.count.toLocaleString()}`);

export function Stage({
  focus,
  onFocus,
}: {
  focus: StructNode;
  onFocus: (node: StructNode) => void;
}) {
  const [ref, { width, height }] = useSize<HTMLDivElement>();
  const { view, from } = useZoom(focus);
  const arcId = useId();
  const [hover, setHover] = useState<StructNode | null>(null);

  const fit = Math.max(240, Math.min(width - 24, height - 24));
  const k = fit / view[2];
  const sx = (n: StructNode) => width / 2 + (n.x - view[0]) * k;
  const sy = (n: StructNode) => height / 2 + (n.y - view[1]) * k;
  const path = new Set(ancestors(focus));

  const drawn = [...new Set([...(from ? marks(from) : []), ...marks(focus)])]
    .sort((a, b) => a.depth - b.depth || b.r - a.r)
    .filter((n) => {
      const r = n.r * k;

      const x = sx(n),
        y = sy(n);

      return r >= 1 && x + r >= -40 && x - r <= width + 40 && y + r >= -40 && y - r <= height + 40;
    });

  const arcs = drawn.filter((n) => n.children.length && !path.has(n) && n.r * k >= ARC_LABEL);

  const click = (n: StructNode) =>
    n === focus ? focus.parent && onFocus(focus.parent) : onFocus(n);

  return (
    <div
      ref={ref}
      className="ks-stage"
      onClick={(e) => {
        if (e.target === e.currentTarget || e.target instanceof SVGSVGElement)
          if (focus.parent) onFocus(focus.parent);
      }}
    >
      <svg
        width={width}
        height={height}
        role="group"
        aria-label="Areas, concepts and kinds as nested circles"
      >
        <defs>
          {arcs.map((n, i) => {
            const r = Math.max(22, n.r * k - 10.5);

            return (
              <path
                key={n.id}
                id={`${arcId}-${i}`}
                d={`M ${(sx(n) - r).toFixed(1)},${sy(n).toFixed(1)} A ${r.toFixed(1)},${r.toFixed(1)} 0 0,1 ${(sx(n) + r).toFixed(1)},${sy(n).toFixed(1)}`}
              />
            );
          })}
        </defs>
        {drawn.map((n) => (
          <circle
            key={n.id}
            className="ks-circle"
            data-kind={n.kind}
            data-group={n.group}
            data-depth={Math.min(n.depth, 4)}
            data-focus={n === focus || undefined}
            data-hover={n === hover || undefined}
            cx={sx(n).toFixed(2)}
            cy={sy(n).toFixed(2)}
            r={(n.r * k).toFixed(2)}
            onClick={(e) => {
              e.stopPropagation();
              click(n);
            }}
            onMouseEnter={() => setHover(n)}
            onMouseLeave={() => setHover((h) => (h === n ? null : h))}
          >
            <title>{`${n.title}${countLabel(n)}`}</title>
          </circle>
        ))}
        {drawn
          .filter((n) => !path.has(n) && n.depth <= focus.depth + 2)
          .map((n) => {
            const r = n.r * k;
            const arc = arcs.indexOf(n);

            if (arc >= 0) {
              const rim = Math.max(22, r - 10.5);
              const size = Math.max(11, Math.min(13, r * 0.072));
              const max = Math.max(12, Math.floor((Math.PI * rim * 0.78) / (size * 0.62)) - 6);

              return (
                <text key={n.id} className="ks-arc" fontSize={size} aria-hidden="true">
                  <textPath href={`#${arcId}-${arc}`} startOffset="50%" textAnchor="middle">
                    {shorten(n.title, max)}
                    <tspan className="ks-arc-count">{countLabel(n)}</tspan>
                  </textPath>
                </text>
              );
            }

            if (r < PILL_LABEL || (n.children.length && n.depth > focus.depth + 1)) return null;

            return (
              <text
                key={n.id}
                className="ks-label"
                x={sx(n)}
                y={sy(n)}
                textAnchor="middle"
                dominantBaseline="central"
                aria-hidden="true"
              >
                {shorten(n.title, Math.max(6, Math.floor(r / 4)))}
              </text>
            );
          })}
      </svg>
      {hover && hover !== focus && (
        <div className="ks-tip" role="status">
          <b>{hover.title}</b>
          {hover.kind !== "more" && (
            <span>{hover.count.toLocaleString()} claims · click to zoom</span>
          )}
        </div>
      )}
    </div>
  );
}
