// One interaction model for every Delivery chart, ported from the AO KB site charts: the chart
// is one tab stop with a roving tabindex, arrow keys move through its marks in reading order,
// Home and End jump to the ends, Enter activates, and the tooltip shows on hover and on focus.
import { useCallback, useEffect, useRef, useState } from "react";
import type { KeyboardEvent, ReactNode } from "react";
import "../charts.css";

type Tip = { text: string; x: number; y: number } | null;

export function useChart(count: number) {
  const [active, setActive] = useState(0);
  const [tip, setTip] = useState<Tip>(null);
  const [hot, setHot] = useState<number | null>(null);
  const box = useRef<HTMLDivElement>(null);
  const items = useRef<(Element | null)[]>([]);
  const at = Math.min(active, Math.max(0, count - 1));
  const [width, setWidth] = useState(0);
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const observer = new ResizeObserver(([entry]) => setWidth(Math.round(entry.contentRect.width)));
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  const show = useCallback((text: string, el: Element | null) => {
    const outer = box.current?.getBoundingClientRect();
    const r = el?.getBoundingClientRect();
    if (!outer || !r) return;
    setTip({ text, x: r.left + r.width / 2 - outer.left, y: r.top - outer.top });
  }, []);
  const move = useCallback((i: number) => {
    setActive(i);
    (items.current[i] as HTMLElement | SVGElement | null)?.focus();
  }, []);
  const clear = () => {
    setHot(null);
    setTip(null);
  };

  /** Props for the mark at position `i` of the arrow order. */
  const item = (i: number, text: string, activate?: () => void) => ({
    ref: (el: Element | null) => {
      items.current[i] = el;
    },
    tabIndex: i === at ? 0 : -1,
    role: "button",
    "aria-label": text.replace(/\n/g, ", "),
    onFocus: (e: { currentTarget: Element }) => {
      setActive(i);
      setHot(i);
      show(text, e.currentTarget);
    },
    onBlur: clear,
    onMouseEnter: (e: { currentTarget: Element }) => {
      setHot(i);
      show(text, e.currentTarget);
    },
    onMouseLeave: clear,
    onClick: (e: { preventDefault: () => void; defaultPrevented: boolean }) => {
      if (!activate || e.defaultPrevented) return;
      e.preventDefault();
      activate();
    },
    onKeyDown: (e: KeyboardEvent) => {
      if (activate && (e.key === "Enter" || e.key === " ")) {
        e.preventDefault();
        activate();
      }
    },
  });

  const onKeyDown = (e: KeyboardEvent) => {
    const step = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[e.key];
    if (step) move(Math.max(0, Math.min(count - 1, at + step)));
    else if (e.key === "Home") move(0);
    else if (e.key === "End") move(count - 1);
    else return;
    e.preventDefault();
  };

  return { box, item, onKeyDown, hot, active: at, move, tip, width };
}

/** The chart's frame: a group with a caption that states the encoding; the tooltip floats inside. */
export function ChartBox({
  chart,
  label,
  className,
  children,
}: {
  chart: ReturnType<typeof useChart>;
  label: string;
  className?: string;
  children: ReactNode;
}) {
  return (
    <div
      ref={chart.box}
      className={`aed-chart ${className ?? ""}`}
      role="group"
      aria-label={label}
      onKeyDown={chart.onKeyDown}
    >
      {children}
      {chart.tip && (
        <div className="aed-tip" role="tooltip" style={{ left: chart.tip.x, top: chart.tip.y }}>
          {chart.tip.text}
        </div>
      )}
    </div>
  );
}
