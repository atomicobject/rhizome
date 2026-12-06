// The zoomable circle pack: SVG circles for the containers around the focus, curved rim titles on
// containers that hold one, pills on smaller circles, every claim as a dot when the scope is small
// enough (else batches of claims), and screen-size disclosure that turns claim dots into whole
// labels, headlines and cards where they fit as they grow. A focused claim reads in full, with
// its source and the claims it contradicts beside it. Click or tap zooms; pinch (or a trackpad
// pinch) zooms toward the nearest circle; `Camera` hands the same view to controls outside.
import { NoteLink } from "@rhizome/kit";
import { useClaimDetail, useClaimNote } from "../vault/data.ts";
import {
  memo,
  useEffect,
  useId,
  useImperativeHandle,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type PointerEvent,
  type ReactNode,
  type Ref,
  type SyntheticEvent,
} from "react";
import { easeCubicInOut, interpolateZoom, type View } from "./pack.ts";
import {
  HEALTH,
  TIERS,
  ancestors,
  arcBoxes,
  arcRadius,
  claimBox,
  countLabel,
  dotRadius,
  drawnCount,
  extraConfidence,
  frame,
  isDot,
  kindTitle,
  label,
  marks,
  pinchTarget,
  placePills,
  placeTexts,
  tierOf,
  unsure,
  type Box,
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

/** What the disclosure meter shows: what is on screen at each tier (circle titles count as labels), and the zoom against the whole pack. */
export type Meter = { tiers: Record<Tier, number>; zoom: number };

/**
 * The stage's view, for controls outside it. Each call moves the one view that a click-to-focus
 * animates, and leaves the focus alone.
 */
export type Camera = {
  /** Zooms by `factor` about a point, in pixels from the stage's top left. */
  zoomAt(x: number, y: number, factor: number): void;
  /** Slides the view by screen pixels. */
  panBy(dx: number, dy: number): void;
  /** Returns to the focus's frame. */
  fit(): void;
};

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
          data-batch={n.kind === "batch" || undefined}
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

/** A source's title and date, by its note path. */
export type SourceOf = (id: string) => { title: string; date: string | null } | undefined;

/**
 * A claim's dates: when it holds (its authored `validFrom`, else its source's date) and when it
 * was filed into the KB (`createdAt`, the ingest date), each labelled.
 */
export function claimDates(
  c: NonNullable<StructNode["claim"]>,
  sourceOf?: SourceOf,
  validFrom?: string | null,
) {
  const valid = validFrom ?? (c.sourceId ? sourceOf?.(c.sourceId)?.date : null) ?? null;

  return [valid && `Valid from ${valid}`, c.createdAt && `Filed ${day(c.createdAt)}`].filter(
    (x): x is string => !!x,
  );
}

/** A claim's text at its disclosure tier, centred on its dot. */
function ClaimText({ n, tier, sourceOf }: { n: StructNode; tier: Tier; sourceOf?: SourceOf }) {
  const c = n.claim!;
  const health = HEALTH_LABEL.get(n.health!);
  const full = tier === "full";
  const body = useClaimNote(full ? c.path : undefined).data?.text;
  const detail = useClaimDetail(full ? c.path : undefined).data;

  if (tier === "label") return <span className="ks-cl-text">{c.title}</span>;

  const dates = claimDates(c, sourceOf, detail?.validFrom);
  const meta = [extraConfidence(c, n.health!), ...(full ? dates : dates.slice(0, 1))].filter(
    Boolean,
  );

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
      {full && body && body !== c.title && <span className="ks-cl-body">{body}</span>}
      {meta.length > 0 && <span className="ks-cl-meta">{meta.join(" · ")}</span>}
      {full && (
        <NoteLink path={c.path} className="ks-cl-read">
          Read full claim
        </NoteLink>
      )}
    </>
  );
}

/**
 * The focused claim's satellites: its source, and the claims it contradicts or is contradicted
 * by, each a hop (to the claim's circle when it is drawn, else to its note).
 */
function Satellites({
  c,
  nodes,
  sourceOf,
  onFocus,
}: {
  c: NonNullable<StructNode["claim"]>;
  nodes: Map<string, StructNode>;
  sourceOf?: SourceOf;
  onFocus: (n: StructNode) => void;
}) {
  const detail = useClaimDetail(c.path).data;
  const source = c.sourceId ? sourceOf?.(c.sourceId) : undefined;
  const against = detail?.contradicts ?? [];

  if (!source && !against.length) return null;

  return (
    <div className="ks-sats">
      {against.map((p) => {
        const n = nodes.get(p);

        return n ? (
          <button
            key={p}
            type="button"
            className="ks-sat"
            data-health="contested"
            onClick={() => onFocus(n)}
          >
            <small>Contradicts</small>
            {n.title}
          </button>
        ) : (
          <NoteLink key={p} path={p} className="ks-sat" data-health="contested">
            <small>Contradicts</small>
            {p.split("/").pop()!.replace(/\.md$/i, "")}
          </NoteLink>
        );
      })}
      {source && c.sourceId && (
        <NoteLink path={c.sourceId} className="ks-sat">
          <small>Source{source.date ? ` · ${source.date}` : ""}</small>
          {source.title}
        </NoteLink>
      )}
    </div>
  );
}

/** A circle's own claim figure, named: members for areas and concepts. */
const plainCount = (n: StructNode) =>
  n.kind === "area" || n.kind === "concept"
    ? `${n.count.toLocaleString()} member claims`
    : `${n.count.toLocaleString()} claims`;

/** Overlay elements drawn at once; the rest of the visible dots stay dots. */
const MAX_TEXTS = 160;

/** The world outside a stage, as boxes a pill keeps clear of. */
const offStage = (width: number, height: number): Box[] => [
  { l: -1e5, r: 0, t: -1e5, b: 1e5 },
  { l: width, r: 1e5, t: -1e5, b: 1e5 },
  { l: -1e5, r: 1e5, t: -1e5, b: 0 },
  { l: -1e5, r: 1e5, t: height, b: 1e5 },
];

/** Room under the focused claim's card for its source and contradiction satellites. */
const SATELLITES = 90;

export function Stage({
  focus,
  nodes,
  onFocus,
  spot,
  height,
  narrow,
  meter,
  ribbon,
  corners,
  sourceOf,
  camera,
}: {
  focus: StructNode;
  nodes: Map<string, StructNode>;
  onFocus: (node: StructNode) => void;
  spot: Health | null;
  height: number;
  narrow: boolean;
  meter: MeterStore;
  ribbon?: ReactNode;
  /** Cards floated in the stage's lower corners (the key and the meter), on wide screens. */
  corners?: ReactNode;
  sourceOf?: SourceOf;
  camera?: Ref<Camera>;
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

  // Texts and pills keep clear of the ribbon and the corner cards floating over the stage, and
  // the framed circle keeps clear of the corner cards.
  const [float, setFloat] = useState<{ ribbon: Box[]; corners: Box[] }>({
    ribbon: [],
    corners: [],
  });
  useLayoutEffect(() => {
    const el = ref.current;

    if (!el) return;
    const o = el.getBoundingClientRect();
    const boxes = (sel: string) =>
      [...el.querySelectorAll(sel)].map((c) => {
        const b = c.getBoundingClientRect();

        return {
          l: b.left - o.left - 4,
          r: b.right - o.left + 4,
          t: b.top - o.top - 4,
          b: b.bottom - o.top + 4,
        };
      });
    const next = { ribbon: boxes(":scope > .ks-ribbon"), corners: boxes(":scope > .ks-corner") };

    if (JSON.stringify(next) !== JSON.stringify(float)) setFloat(next);
  });
  const blocked = [...float.ribbon, ...float.corners];

  // The ribbon floats over the stage's top edge; the pack centres in the room below it. The whole
  // pack stays clear of the corner cards; a focus deeper in fills the stage under them.
  const top = ribbon ? 40 : 0;
  const cy = top + (height - top) / 2;
  const clear = focus.parent
    ? Infinity
    : Math.min(
        ...float.corners.map((b) =>
          Math.hypot(
            Math.max(b.l - width / 2, 0, width / 2 - b.r),
            Math.max(b.t - cy, 0, cy - b.b),
          ),
        ),
      );
  const fit = Math.max(240, Math.min(width, height - top, clear * 2.04) - (narrow ? 6 : 24));
  const k = fit / view[2];
  const sx = (n: StructNode) => width / 2 + (n.x - view[0]) * k;
  const sy = (n: StructNode) => cy + (n.y - view[1]) * k;
  const path = new Set(ancestors(focus));
  const root = path.values().next().value!;
  // Containers around the focus (and the focus a zoom is leaving, where the tree drawn now holds
  // it: a new focus can redraw the tree), and the dots inside them.
  const leaving = from ? nodes.get(from.id) : undefined;
  const around = useMemo(() => {
    const list = [...new Set([...(leaving ? marks(leaving) : []), ...marks(focus)])];

    return {
      circles: list.sort((a, b) => a.depth - b.depth || b.r - a.r),
      dots: list.flatMap((n) => n.children.filter(isDot)),
    };
  }, [focus, leaving]);

  const onScreen = (x: number, y: number, r: number, pad = 40) =>
    x + r >= -pad && x - r <= width + pad && y + r >= -pad && y - r <= height + pad;

  const drawn = around.circles.filter((n) => {
    const r = n.r * k;

    return r >= 1 && onScreen(sx(n), sy(n), r);
  });

  const labels = drawn.flatMap((n) => {
    const l = path.has(n) ? null : label(n, n.r * k, focus, narrow);

    return l ? [{ n, l }] : [];
  });

  // Areas sharing claims with the hovered or focused area, marked where they are drawn.
  const relOf = (hover?.area ?? focus.area)?.related ?? [];
  const related = new Map(relOf.map((r) => [r.id, r.shared]));
  const relChips = drawn.filter((n) => {
    const y = sy(n) + n.r * k;

    return related.has(n.id) && n.r * k >= 18 && y > 12 && y < height - 12;
  });

  // On the circle's lower rim, slid along it to stay inside the stage.
  const rels = relChips.map((n) => {
    const text = `${related.get(n.id)!.toLocaleString()} shared · ${n.title}`;
    const half = Math.min(220, text.length * 6.2 + 16) / 2 + 6;

    return { n, text, half, x: Math.max(half, Math.min(width - half, sx(n))), y: sy(n) + n.r * k };
  });

  // Pills keep clear of the rim titles and the shared-claims chips around them.
  const arcs: Box[] = labels.flatMap(({ n, l }) =>
    l.arc ? arcBoxes(sx(n), sy(n), n.r * k, l) : [],
  );
  const chips: Box[] = rels.map((c) => ({
    l: c.x - c.half,
    r: c.x + c.half,
    t: c.y - 11,
    b: c.y + 11,
  }));
  const pillFont = narrow ? 11 : 12;
  const pills = placePills(
    labels.flatMap(({ n, l }) =>
      l.arc
        ? []
        : [
            {
              n,
              x: sx(n),
              y: sy(n),
              r: n.r * k,
              title: l.title,
              rank: n.depth,
              // A circle of batches is small beside its name: the pill hangs on its rim.
              rim: n.children[0]?.kind === "batch",
            },
          ],
    ),
    pillFont,
    [...arcs, ...chips, ...blocked, ...offStage(width, height)],
  );

  // Screen-size disclosure: each visible dot's tier; whole texts where they fit (the focused
  // claim first, then the largest and most central), the rest stay dots.
  const candidates = [];
  let visible = 0;

  for (const n of around.dots) {
    const sr = dotRadius(n, k);
    const x = sx(n),
      y = sy(n);

    if (sr < 0.4 || !onScreen(x, y, sr, 0)) continue;
    visible += 1;

    // A batch stands for many claims and has no text of its own.
    if (n.kind === "batch") continue;
    let tier = tierOf(sr, n === focus);

    // Inside a focused concept: fewer, whole headlines rather than many short labels.
    if (tier === "label" && n.parent === focus) tier = "headline";

    if (tier === "dot" || x < 0 || x > width || y < 0 || y > height) continue;
    const box = claimBox(tier, sr, n.title, width - 24);

    // Whole texts only: one that would hang off the stage stays a dot.
    if (
      tier !== "full" &&
      (x - box.width / 2 < 0 ||
        x + box.width / 2 > width ||
        y - box.height / 2 < 0 ||
        y + box.height / 2 > height)
    )
      continue;
    candidates.push({ n, tier, x, y, sr, d: Math.hypot(x - width / 2, y - cy), ...box });
  }

  candidates.sort(
    (a, b) => Number(b.n === focus) - Number(a.n === focus) || b.sr - a.sr || a.d - b.d,
  );
  const lead = candidates[0]?.n === focus ? candidates.slice(0, 1) : [];
  const texts = [
    ...lead,
    ...placeTexts(
      candidates.slice(lead.length),
      [
        ...arcs,
        ...blocked,
        // The focused card, with its satellites under it.
        ...lead.map((c) => ({
          l: c.x - c.width / 2,
          r: c.x + c.width / 2,
          t: c.y - c.height / 2 - SATELLITES / 2,
          b: c.y + c.height / 2 + SATELLITES / 2,
        })),
      ],
      MAX_TEXTS - lead.length,
    ),
  ];
  const tiers: Record<Tier, number> = { dot: 0, label: 0, headline: 0, card: 0, full: 0 };
  tiers.dot = visible - texts.length;
  tiers.label = pills.length + labels.filter(({ l }) => l.arc).length;

  for (const t of texts) tiers[t.tier] += 1;
  const kRoot = fit / frame(root)[2];

  useEffect(() => meter.set({ tiers, zoom: k / kRoot }));

  // The focused claim's contradictions, drawn as ties to their dots.
  const against = useClaimDetail(focus.kind === "claim" ? focus.id : undefined).data?.contradicts;
  const ties = (against ?? []).flatMap((p) => {
    const n = nodes.get(p);

    return n?.kind === "claim" && n.r ? [n] : [];
  });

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
      wy = v0[1] + (my - cy) / k0;
    const w = Math.min(frame(root)[2] * 1.2, v0[2] / scale);
    const k1 = fit / w;

    return [wx - (mx - width / 2) / k1, wy - (my - cy) / k1, w];
  };

  useImperativeHandle(camera, () => ({
    zoomAt: (x, y, factor) => zoom.live(zoomAbout(zoom.current(), factor, x, y)),
    panBy(dx, dy) {
      const [x, y, w] = zoom.current();

      zoom.live([x - (dx * w) / fit, y - (dy * w) / fit, w]);
    },
    fit: zoom.release,
  }));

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

  // Claims pale into discs once they carry text; batches stay solid at any size.
  const claimDot = around.dots.find((n) => n.kind === "claim");

  const tx = width / 2 - view[0] * k,
    ty = cy - view[1] * k;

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
            data-health={n.health}
            data-unsure={unsure(n) || undefined}
            data-empty={(n.kind === "concept" && !n.children.length) || undefined}
            data-dim={(spot && !n.tally?.[spot]) || undefined}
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
            data-big={(claimDot && dotRadius(claimDot, k) >= TIERS[1].from) || undefined}
            transform={`translate(${tx.toFixed(2)} ${ty.toFixed(2)}) scale(${k.toFixed(5)})`}
            onClick={(e) => {
              const n = dotAt(e);

              if (!n) return;
              e.stopPropagation();
              click(n.kind === "batch" ? n.parent! : n);
            }}
            onMouseOver={(e) => setHover(dotAt(e))}
            onMouseOut={() => setHover(null)}
          >
            <Dots nodes={around.dots} spot={spot} />
          </g>
        )}
        {ties.map((n) => (
          <line
            key={n.id}
            className="ks-tie"
            x1={sx(focus).toFixed(1)}
            y1={sy(focus).toFixed(1)}
            x2={sx(n).toFixed(1)}
            y2={sy(n).toFixed(1)}
          />
        ))}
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
      <div className="ks-lod">
        {pills.map(({ n, title, x, y, width }) => (
          <span
            key={n.id}
            aria-hidden="true"
            className="ks-pill"
            data-kind={n.kind}
            style={{
              transform: `translate(${x.toFixed(1)}px, ${y.toFixed(1)}px) translate(-50%, -50%)`,
              width,
              fontSize: pillFont,
            }}
          >
            {title}
          </span>
        ))}
        {rels.map(({ n, text, x, y }) => (
          <span
            key={n.id}
            aria-hidden="true"
            className="ks-rel"
            style={{
              transform: `translate(${x.toFixed(1)}px, ${y.toFixed(1)}px) translate(-50%, -50%)`,
            }}
          >
            {text}
          </span>
        ))}
        {texts.map(({ n, tier, x, y, width: w, height: h }) =>
          tier === "full" ? (
            <div
              key={n.id}
              className="ks-focus"
              style={{
                transform: `translate(${x.toFixed(1)}px, ${y.toFixed(1)}px) translate(-50%, -50%)`,
                width: w,
              }}
            >
              <div
                className="ks-cl"
                data-tier="full"
                data-health={n.health}
                style={{ maxHeight: h }}
              >
                <ClaimText n={n} tier={tier} sourceOf={sourceOf} />
              </div>
              <Satellites c={n.claim!} nodes={nodes} sourceOf={sourceOf} onFocus={onFocus} />
            </div>
          ) : (
            <div
              key={n.id}
              aria-hidden="true"
              className="ks-cl"
              data-tier={tier}
              data-health={n.health}
              data-dim={(spot && n.health !== spot) || undefined}
              style={{
                transform: `translate(${x.toFixed(1)}px, ${y.toFixed(1)}px) translate(-50%, -50%)`,
                width: w,
              }}
            >
              <ClaimText n={n} tier={tier} sourceOf={sourceOf} />
            </div>
          ),
        )}
      </div>
      {corners}
      {ribbon && <div className="ks-ribbon">{ribbon}</div>}
      {hover && hover !== focus && (
        <div className="ks-tip" role="status">
          <b>{hover.title}</b>
          {hover.kind === "claim" ? (
            <span>
              {[
                HEALTH_LABEL.get(hover.health!),
                hover.claim!.kind && kindTitle(hover.claim!.kind),
                extraConfidence(hover.claim!, hover.health!),
                claimDates(hover.claim!, sourceOf)[0],
              ]
                .filter(Boolean)
                .join(" · ")}
            </span>
          ) : hover.kind === "batch" ? (
            <span>
              {hover.count.toLocaleString()} {hover.count === 1 ? "claim" : "claims"} in{" "}
              {hover.parent!.title} · click to zoom
            </span>
          ) : (
            hover.kind !== "more" && (
              <span>
                {drawnCount(hover).toLocaleString()} drawn here · {plainCount(hover)} · click to
                zoom
              </span>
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
