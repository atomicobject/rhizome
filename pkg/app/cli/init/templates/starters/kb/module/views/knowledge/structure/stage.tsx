// The zoomable circle pack: SVG circles for the marks around the focus, curved rim titles on
// containers that hold one, centred labels on smaller circles, and an animated zoom between foci
// like the comp's.
import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { easeCubicInOut, interpolateZoom, type View } from "./pack.ts";
import { ancestors, arcRadius, countLabel, frame, label, marks, type StructNode } from "./tree.ts";

/** An arc label's path: three quarters of the rim, centred on the top, longer than any label uses. */
function arcPath(x: number, y: number, rim: number) {
  const at = (t: number) =>
    `${(x + rim * Math.cos(t)).toFixed(1)},${(y + rim * Math.sin(t)).toFixed(1)}`;

  return `M ${at(-Math.PI * 1.25)} A ${rim.toFixed(1)},${rim.toFixed(1)} 0 1,1 ${at(Math.PI * 0.25)}`;
}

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

  const labels = drawn.flatMap((n) => {
    const l = path.has(n) ? null : label(n, n.r * k, focus);

    return l ? [{ n, l }] : [];
  });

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
          {labels.map(
            ({ n, l }, i) =>
              l.arc && (
                <path
                  key={n.id}
                  id={`${arcId}-${i}`}
                  d={arcPath(sx(n), sy(n), arcRadius(n.r * k))}
                />
              ),
          )}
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
        {labels.map(({ n, l }, i) =>
          l.arc ? (
            <text key={n.id} className="ks-arc" fontSize={l.size} aria-hidden="true">
              <textPath href={`#${arcId}-${i}`} startOffset="50%" textAnchor="middle">
                {l.title}
                <tspan className="ks-arc-count">{l.count}</tspan>
              </textPath>
            </text>
          ) : (
            <text
              key={n.id}
              className="ks-label"
              x={sx(n)}
              y={sy(n)}
              textAnchor="middle"
              dominantBaseline="central"
              aria-hidden="true"
            >
              {l.title}
            </text>
          ),
        )}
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
