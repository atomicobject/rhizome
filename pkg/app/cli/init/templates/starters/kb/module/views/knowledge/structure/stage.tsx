// The zoomable circle pack: SVG circles for the containers around the focus, curved rim titles on
// containers that hold one, centred pills on smaller circles, every claim as a dot when the scope
// is small enough, and screen-size disclosure that turns dots into labels, headlines and cards as
// they grow. Click or tap zooms; pinch (or a trackpad pinch) zooms toward the nearest circle.
import { useQuery } from "@tanstack/react-query";
import { claimBody, plain } from "../lib/decisions.ts";
import { readVaultText } from "../lib/passage.ts";
import {
  memo,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type PointerEvent,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import { easeCubicInOut, interpolateZoom, type View } from "./pack.ts";
import {
  HEALTH,
  MAX_MARKS,
  MAX_MARKS_DOTS,
  TIERS,
  ancestors,
  arcRadius,
  countLabel,
  dotRadius,
  frame,
  kindTitle,
  label,
  marks,
  pinchTarget,
  placePills,
  tierOf,
  type Health,
  type StructNode,
  type Tier,
} from "./tree.ts";

/** An arc label's path: three quarters of the rim, centred on the top, longer than any label uses. */
function arcPath(x: number, y: number, rim: number) {
  const at = (t: number) =>
    `${(x + rim * Math.cos(t)).toFixed(1)},${(y + rim * Math.sin(t)).toFixed(1)}`;

  return `M ${at(-Math.PI * 1.25)} A ${rim.toFixed(1)},${rim.toFixed(1)} 0 1,1 ${at(Math.PI * 0.25)}`;
}

/** What the disclosure meter shows: claims drawn at each tier, and the zoom against the whole pack. */
export type Meter = { tiers: Record<Tier, number>; zoom: number };

/** A one-value store the stage writes each frame and only the meter reads, so the page around it doesn't re-render while zooming. */
export function meterStore() {
  let value: Meter | null = null;
  const subs = new Set<() => void>();

  return {
    get: () => value,
    set(next: Meter) {
      if (JSON.stringify(next) === JSON.stringify(value)) return;
      value = next;

      for (const f of subs) f();
    },
    subscribe(f: () => void) {
      subs.add(f);

      return () => subs.delete(f);
    },
  };
}
export type MeterStore = ReturnType<typeof meterStore>;
export const useMeter = (store: MeterStore) => useSyncExternalStore(store.subscribe, store.get);

/**
 * The view, animated toward the focus's frame whenever the focus changes (or a gesture lets go),
 * and the focus it left, whose marks stay drawn while the zoom runs so circles leave rather than
 * vanish. `live` sets the view directly while a gesture runs.
 */
function useZoom(focus: StructNode) {
  const [view, setView] = useState<View>(() => frame(focus));
  const viewRef = useRef(view);
  const last = useRef(focus);
  const raf = useRef(0);
  const [settle, setSettle] = useState(0);
  const [from, setFrom] = useState<StructNode | null>(null);

  const step = (v: View) => {
    viewRef.current = v;
    setView(v);
  };

  useEffect(() => {
    const old = last.current;
    last.current = focus;
    const start = viewRef.current;
    const end = frame(focus);

    if (start.every((v, i) => v === end[i])) return;
    const reduce = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

    if (reduce) {
      step(end);

      return;
    }

    if (old !== focus) setFrom(old);
    const zoom = interpolateZoom(start, end);
    const duration = Math.max(380, Math.min(920, zoom.duration * 0.62));
    const t0 = performance.now();

    const tick = (now: number) => {
      const t = Math.min(1, (now - t0) / duration);
      step(t < 1 ? zoom(easeCubicInOut(t)) : end);

      if (t < 1) raf.current = requestAnimationFrame(tick);
      else setFrom(null);
    };

    raf.current = requestAnimationFrame(tick);

    return () => cancelAnimationFrame(raf.current);
  }, [focus, settle]);

  return {
    view,
    from,
    current: () => viewRef.current,
    live(v: View) {
      cancelAnimationFrame(raf.current);
      step(v);
    },
    release: () => setSettle((s) => s + 1),
  };
}

/** Every claim as a circle in pack units; the stage scales the group, so zooming never re-renders them. */
const Dots = memo(function Dots({ nodes, spot }: { nodes: StructNode[]; spot: Health | null }) {
  return (
    <>
      {nodes.map((n, i) => (
        <circle
          key={n.id}
          data-i={i}
          className="ks-dot"
          data-health={n.health}
          data-dim={(spot && n.health !== spot) || undefined}
          cx={n.x}
          cy={n.y}
          r={dotRadius(n, 1)}
        />
      ))}
    </>
  );
});

const HEALTH_LABEL = new Map(HEALTH.map((h) => [h.id, h.label]));

const day = (iso: string | null) => (iso ? iso.slice(0, 10) : "");

/** A claim's authored text, shared with the panel's read of it. */
export const useClaimText = (path: string | undefined) =>
  useQuery({
    queryKey: ["kb-structure-claim", path],
    enabled: !!path,
    queryFn: async () => plain(claimBody((await readVaultText(path!)) ?? "").text),
    staleTime: 60_000,
  });

/** A claim's text at its disclosure tier, centred on its dot. */
function ClaimText({
  n,
  tier,
  sr,
  source,
}: {
  n: StructNode;
  tier: Tier;
  sr: number;
  source?: (id: string) => string | undefined;
}) {
  const c = n.claim!;
  const health = HEALTH_LABEL.get(n.health!);
  const body = useClaimText(tier === "full" ? c.path : undefined).data;

  if (tier === "label") return <span className="ks-cl-text">{c.title}</span>;

  const meta = [c.kind && kindTitle(c.kind), c.confidence, day(c.createdAt)].filter(Boolean);

  if (tier === "headline")
    return (
      <>
        <span className="ks-cl-eyebrow">{health}</span>
        <span className="ks-cl-text">{c.title}</span>
      </>
    );

  return (
    <>
      <span className="ks-cl-eyebrow">
        {health}
        {c.kind ? ` · ${kindTitle(c.kind)}` : ""}
      </span>
      <span className="ks-cl-text">{c.title}</span>
      {tier === "full" && body && body !== c.title && <span className="ks-cl-body">{body}</span>}
      <span className="ks-cl-meta">
        {tier === "full" || sr > 120 ? meta.join(" · ") : day(c.createdAt)}
      </span>
      {tier === "full" && c.sourceId && source?.(c.sourceId) && (
        <span className="ks-cl-meta">From {source(c.sourceId)}</span>
      )}
    </>
  );
}

const WIDTH: Record<Tier, number> = { dot: 0, label: 1.86, headline: 1.7, card: 1.56, full: 1.5 };

/** Overlay elements drawn at once; the rest of the visible dots stay dots. */
const MAX_TEXTS = 160;

export function Stage({
  focus,
  onFocus,
  spot,
  height,
  narrow,
  meter,
  ribbon,
  source,
}: {
  focus: StructNode;
  onFocus: (node: StructNode) => void;
  spot: Health | null;
  height: number;
  narrow: boolean;
  meter: MeterStore;
  ribbon?: ReactNode;
  source?: (id: string) => string | undefined;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(640);
  const zoom = useZoom(focus);
  const { view, from } = zoom;
  const arcId = useId();
  const [hover, setHover] = useState<StructNode | null>(null);

  useEffect(() => {
    const el = ref.current;

    if (!el) return;
    const observer = new ResizeObserver(
      ([e]) => e.contentRect.width && setWidth(e.contentRect.width),
    );
    observer.observe(el);

    return () => observer.disconnect();
  }, []);

  const fit = Math.max(240, Math.min(width, height) - (narrow ? 6 : 24));
  const k = fit / view[2];
  const sx = (n: StructNode) => width / 2 + (n.x - view[0]) * k;
  const sy = (n: StructNode) => height / 2 + (n.y - view[1]) * k;
  const path = new Set(ancestors(focus));
  const root = path.values().next().value!;
  const dotted = [...path].some((n) => n.tally);

  // Containers around the focus (and the focus a zoom is leaving), and the dots inside them.
  const around = useMemo(() => {
    const limit = dotted ? MAX_MARKS_DOTS : MAX_MARKS;
    const list = [...new Set([...(from ? marks(from, limit) : []), ...marks(focus, limit)])];

    return {
      circles: list.sort((a, b) => a.depth - b.depth || b.r - a.r),
      dots: list.flatMap((n) => n.children.filter((c) => c.kind === "claim")),
    };
  }, [focus, from, dotted]);

  const onScreen = (x: number, y: number, r: number, pad = 40) =>
    x + r >= -pad && x - r <= width + pad && y + r >= -pad && y - r <= height + pad;

  const drawn = around.circles.filter((n) => {
    const r = n.r * k;

    return r >= 1 && onScreen(sx(n), sy(n), r);
  });

  const labels = drawn.flatMap((n) => {
    const l = path.has(n) ? null : label(n, n.r * k, focus);

    return l ? [{ n, l }] : [];
  });

  // Areas sharing claims with the hovered or focused area, marked where they are drawn.
  const relOf = (hover?.area ?? focus.area)?.related ?? [];
  const related = new Map(relOf.map((r) => [r.id, r.shared]));
  const relChips = drawn.filter((n) => related.has(n.id) && n.r * k >= 18);

  const pillFont = narrow ? 11 : 12;
  const pills = placePills(
    labels.flatMap(({ n, l }) =>
      l.arc ? [] : [{ n, x: sx(n), y: sy(n), r: n.r * k, title: n.title, rank: n.depth }],
    ),
    pillFont,
  );

  // Screen-size disclosure: each visible dot's tier, and text for the largest few.
  const tiers: Record<Tier, number> = { dot: 0, label: 0, headline: 0, card: 0, full: 0 };
  const texts: { n: StructNode; tier: Tier; x: number; y: number; sr: number; d: number }[] = [];

  for (const n of around.dots) {
    const sr = dotRadius(n, k);
    const x = sx(n),
      y = sy(n);

    if (sr < 0.4 || !onScreen(x, y, sr, 0)) continue;
    const tier = tierOf(sr, n === focus);
    tiers[tier] += 1;

    if (tier !== "dot")
      texts.push({ n, tier, x, y, sr, d: Math.hypot(x - width / 2, y - height / 2) });
  }

  texts.sort((a, b) => b.sr - a.sr || a.d - b.d);
  texts.length = Math.min(texts.length, MAX_TEXTS);
  const kRoot = fit / frame(root)[2];

  useEffect(() => meter.set({ tiers, zoom: k / kRoot }));

  const click = (n: StructNode) =>
    n === focus ? focus.parent && onFocus(focus.parent) : onFocus(n);

  // Pinch on touch, and a trackpad pinch (a ctrl wheel), zoom the view live and settle on a circle.
  const gesture = useRef<{
    pts: Map<number, { x: number; y: number }>;
    pinch: { d0: number; v0: View; mx: number; my: number } | null;
    wheel: number;
  }>({ pts: new Map(), pinch: null, wheel: 0 });

  const zoomAbout = (v0: View, scale: number, mx: number, my: number): View => {
    const k0 = fit / v0[2];
    const wx = v0[0] + (mx - width / 2) / k0,
      wy = v0[1] + (my - height / 2) / k0;
    const w = Math.min(frame(root)[2] * 1.2, v0[2] / scale);
    const k1 = fit / w;

    return [wx - (mx - width / 2) / k1, wy - (my - height / 2) / k1, w];
  };

  const settle = () => {
    const target = pinchTarget(focus, zoom.current());

    if (target === focus) zoom.release();
    else onFocus(target);
  };

  const local = (e: { clientX: number; clientY: number }) => {
    const r = ref.current!.getBoundingClientRect();

    return { x: e.clientX - r.left, y: e.clientY - r.top };
  };

  const pointer = {
    onPointerDown(e: PointerEvent) {
      if (e.pointerType !== "touch") return;
      const g = gesture.current;
      g.pts.set(e.pointerId, local(e));

      if (g.pts.size === 2) {
        const [a, b] = [...g.pts.values()];
        g.pinch = {
          d0: Math.hypot(a.x - b.x, a.y - b.y) || 1,
          v0: zoom.current(),
          mx: (a.x + b.x) / 2,
          my: (a.y + b.y) / 2,
        };
      }
    },
    onPointerMove(e: PointerEvent) {
      const g = gesture.current;

      if (!g.pts.has(e.pointerId)) return;
      g.pts.set(e.pointerId, local(e));

      if (!g.pinch || g.pts.size < 2) return;
      const [a, b] = [...g.pts.values()];
      const { d0, v0, mx, my } = g.pinch;
      zoom.live(zoomAbout(v0, Math.hypot(a.x - b.x, a.y - b.y) / d0, mx, my));
    },
    onPointerUp(e: PointerEvent) {
      const g = gesture.current;
      g.pts.delete(e.pointerId);

      if (g.pinch && g.pts.size < 2) {
        g.pinch = null;
        settle();
      }
    },
  };

  const settleRef = useRef(settle);
  settleRef.current = settle;
  const aboutRef = useRef(zoomAbout);
  aboutRef.current = zoomAbout;
  useEffect(() => {
    const el = ref.current;

    if (!el) return;

    const wheel = (e: WheelEvent) => {
      if (!e.ctrlKey) return;
      e.preventDefault();
      const r = el.getBoundingClientRect();
      zoom.live(
        aboutRef.current(
          zoom.current(),
          Math.exp(-e.deltaY * 0.01),
          e.clientX - r.left,
          e.clientY - r.top,
        ),
      );
      window.clearTimeout(gesture.current.wheel);
      gesture.current.wheel = window.setTimeout(() => settleRef.current(), 180);
    };

    el.addEventListener("wheel", wheel, { passive: false });

    return () => el.removeEventListener("wheel", wheel);
    // zoom's methods only touch refs and setters, so the listener binds once.
  }, []);

  const dotAt = (e: SyntheticEvent) => {
    const i = (e.target as Element).getAttribute?.("data-i");

    return i == null ? null : around.dots[Number(i)];
  };

  const tx = width / 2 - view[0] * k,
    ty = height / 2 - view[1] * k;

  return (
    <div
      ref={ref}
      className="ks-stage"
      style={{ height }}
      onClick={(e) => {
        if (e.target === e.currentTarget || e.target instanceof SVGSVGElement)
          if (focus.parent) onFocus(focus.parent);
      }}
      {...pointer}
      onPointerCancel={pointer.onPointerUp}
    >
      <svg
        width={width}
        height={height}
        role="group"
        aria-label="Areas, concepts and claims as nested circles"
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
            data-health={n.tally ? n.health : undefined}
            data-empty={(n.tally && n.kind === "concept" && !n.children.length) || undefined}
            data-dim={(spot && n.tally && !n.tally[spot]) || undefined}
            data-depth={Math.min(n.depth, 4)}
            data-focus={n === focus || undefined}
            data-related={related.has(n.id) || undefined}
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
        {around.dots.length > 0 && (
          <g
            className="ks-dots"
            data-big={dotRadius(around.dots[0], k) >= TIERS[2].from || undefined}
            transform={`translate(${tx.toFixed(2)} ${ty.toFixed(2)}) scale(${k.toFixed(5)})`}
            onClick={(e) => {
              const n = dotAt(e);

              if (!n) return;
              e.stopPropagation();
              click(n);
            }}
            onMouseOver={(e) => setHover(dotAt(e))}
            onMouseOut={() => setHover(null)}
          >
            <Dots nodes={around.dots} spot={spot} />
          </g>
        )}
        {labels.map(
          ({ n, l }, i) =>
            l.arc && (
              <text key={n.id} className="ks-arc" fontSize={l.size} aria-hidden="true">
                <textPath href={`#${arcId}-${i}`} startOffset="50%" textAnchor="middle">
                  {l.title}
                  <tspan className="ks-arc-count">{l.count}</tspan>
                </textPath>
              </text>
            ),
        )}
      </svg>
      <div className="ks-lod" aria-hidden="true">
        {pills.map(({ n, x, y, width }) => (
          <span
            key={n.id}
            className="ks-pill"
            data-kind={n.kind}
            style={{
              transform: `translate(${x.toFixed(1)}px, ${y.toFixed(1)}px) translate(-50%, -50%)`,
              width,
              fontSize: pillFont,
            }}
          >
            {n.title}
          </span>
        ))}
        {relChips.map((n) => (
          <span
            key={n.id}
            className="ks-rel"
            style={{
              transform: `translate(${sx(n).toFixed(1)}px, ${(sy(n) + n.r * k).toFixed(1)}px) translate(-50%, -50%)`,
            }}
          >
            {related.get(n.id)!.toLocaleString()} shared
          </span>
        ))}
        {texts.map(({ n, tier, x, y, sr }) => (
          <div
            key={n.id}
            className="ks-cl"
            data-tier={tier}
            data-health={n.health}
            data-dim={(spot && n.health !== spot) || undefined}
            style={{
              transform: `translate(${x.toFixed(1)}px, ${y.toFixed(1)}px) translate(-50%, -50%)`,
              width: Math.min(tier === "full" ? 640 : 420, sr * WIDTH[tier]),
              maxHeight: sr * (tier === "full" ? 1.6 : 1.7),
              fontSize: tier === "full" ? Math.min(16, 12 + sr / 60) : undefined,
            }}
          >
            <ClaimText n={n} tier={tier} sr={sr} source={source} />
          </div>
        ))}
      </div>
      {ribbon && <div className="ks-ribbon">{ribbon}</div>}
      {hover && hover !== focus && (
        <div className="ks-tip" role="status">
          <b>{hover.title}</b>
          {hover.kind === "claim" ? (
            <span>
              {[
                HEALTH_LABEL.get(hover.health!),
                hover.claim!.kind && kindTitle(hover.claim!.kind),
                day(hover.claim!.createdAt),
              ]
                .filter(Boolean)
                .join(" · ")}
            </span>
          ) : (
            hover.kind !== "more" && (
              <span>{hover.count.toLocaleString()} claims · click to zoom</span>
            )
          )}
        </div>
      )}
    </div>
  );
}

/** The screen-size disclosure meter: how many visible claims draw at each tier, and the zoom. */
export function DisclosureMeter({ store }: { store: MeterStore }) {
  const m = useMeter(store);

  return (
    <div className="ks-meter" aria-label="Screen-size disclosure">
      <div className="ks-key-head">
        <h3>Screen-size disclosure</h3>
        <span className="ks-zoom">{m ? `${m.zoom.toFixed(1)}×` : ""}</span>
      </div>
      <ol>
        {TIERS.map((t) => (
          <li key={t.id} data-tier={t.id} data-on={(m?.tiers[t.id] ?? 0) > 0 || undefined}>
            <span className="ks-meter-glyph" aria-hidden="true" />
            <span>{t.label}</span>
            <b>{(m?.tiers[t.id] ?? 0).toLocaleString()}</b>
          </li>
        ))}
      </ol>
    </div>
  );
}
