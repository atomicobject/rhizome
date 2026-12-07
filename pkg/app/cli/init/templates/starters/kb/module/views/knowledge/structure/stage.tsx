// The zoomable circle pack: SVG circles for the containers around the focus, curved rim titles on
// containers that hold one, pills on smaller circles, every claim as a dot when the scope is small
// enough (else batches of claims), and screen-size disclosure that turns claim dots into whole
// labels, headlines and cards where they fit as they grow. A focused claim reads in full, with
// its source and the claims it contradicts beside it. Shared camera gestures (scroll/pinch zoom at
// pointer, drag-to-pan, keyboard navigation) come from ../lib/camera.ts, and shared chrome
// (Crumbs, CanvasHint, ZoomControl) floats in the stage corners.
import { NoteLink } from "@rhizome/kit";
import { ZOOM_STEP, animateCamera, type CameraSource } from "../lib/camera.ts";
import { CanvasHint, Crumbs, ZoomControl } from "../lib/canvas-chrome.tsx";
import {
  areaCite,
  claimCite,
  claimsCite,
  conceptCite,
  sourceCite,
  type CiteProps,
} from "../lib/cite.ts";
import { useCamera } from "../lib/use-camera.ts";
import { useClaimDetail, useClaimNote } from "../vault/data.ts";
import {
  memo,
  useCallback,
  useEffect,
  useId,
  useImperativeHandle,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactNode,
  type Ref,
  type SyntheticEvent,
} from "react";
import { interpolateZoom, type View } from "./pack.ts";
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
  lerpView,
  marks,
  panViewBy,
  placePills,
  placeTexts,
  tierOf,
  unsure,
  viewBounds,
  viewFocus,
  zoomViewAt,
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

const sameView = (a: View, b: View) =>
  Math.abs(a[0] - b[0]) < 1e-4 && Math.abs(a[1] - b[1]) < 1e-4 && Math.abs(a[2] - b[2]) < 1e-4;

/**
 * The view, animated over the shared camera duration (250 ms ease-out-cubic, instant under
 * prefers-reduced-motion) for focus changes, wheel/key/button zooms, arrow pans and fits, while
 * keeping direct pointer drag and touch pinch 1:1. Tracks the focus it left so circles depart
 * smoothly rather than vanishing.
 */
function useZoom(focus: StructNode) {
  const [view, setView] = useState<View>(() => frame(focus));
  const viewRef = useRef<View>(view);
  const goalRef = useRef<View>(view);
  const cancelRef = useRef<(() => void) | null>(null);

  const lastFocusRef = useRef<{ id: string; frame: View }>({
    id: focus.id,
    frame: frame(focus),
  });

  const lastNodeRef = useRef<StructNode>(focus);
  const [from, setFrom] = useState<StructNode | null>(null);

  const stop = useCallback(() => {
    cancelRef.current?.();
    cancelRef.current = null;
  }, []);

  const step = useCallback((v: View) => {
    viewRef.current = v;
    setView(v);
  }, []);

  const setImmediate = useCallback(
    (next: View) => {
      stop();
      goalRef.current = next;
      step(next);
      setFrom(null);
    },
    [stop, step],
  );

  const animateTo = useCallback(
    (next: View, arc = false) => {
      stop();
      const start = viewRef.current;
      goalRef.current = next;

      if (sameView(start, next)) {
        step(next);
        setFrom(null);

        return;
      }

      const interp = arc ? interpolateZoom(start, next) : (e: number) => lerpView(start, next, e);
      cancelRef.current = animateCamera(
        (e) => step(e < 1 ? interp(e) : next),
        () => {
          cancelRef.current = null;
          step(next);
          setFrom(null);
        },
      );
    },
    [stop, step],
  );

  useEffect(() => stop, [stop]);

  useEffect(() => {
    const prev = lastFocusRef.current;
    const prevNode = lastNodeRef.current;
    const nextFrame = frame(focus);
    lastFocusRef.current = { id: focus.id, frame: nextFrame };
    lastNodeRef.current = focus;

    // Same node with unchanged pack geometry (e.g. scoped dots arriving): preserve free pan/zoom.
    if (prev.id === focus.id && sameView(prev.frame, nextFrame)) return;

    if (prev.id !== focus.id) setFrom(prevNode);
    animateTo(nextFrame, prev.id !== focus.id);
  }, [focus, animateTo]);

  return {
    view,
    from,
    current: () => viewRef.current,
    goal: () => goalRef.current,
    live: setImmediate,
    animateTo,
  };
}

const HEALTH_LABEL = new Map(HEALTH.map((h) => [h.id, h.label]));

const nonZero = (counts?: Record<string, number>) =>
  counts ? Object.fromEntries(Object.entries(counts).filter(([, v]) => v > 0)) : undefined;

/** Nearest enclosing Area or Concept note path for a node, or null (root / unfiled). */
export function ownerPathOf(n: StructNode): string | null {
  for (let p = n.parent; p; p = p.parent) {
    if (p.area || p.concept) return p.id;
  }

  return null;
}

/** Up to `limit` drawn claim note paths inside `n` (one past RELATED_MAX so coverage stays exact). */
export function claimPathsOf(
  n: StructNode,
  filter?: (c: StructNode) => boolean,
  limit = 41,
): string[] {
  const out: string[] = [];

  const walk = (node: StructNode) => {
    for (const child of node.children) {
      if (out.length >= limit) return;

      if (child.claim) {
        if (!filter || filter(child)) out.push(child.claim.path);
      } else if (child.children.length) {
        walk(child);
      }
    }
  };

  walk(n);

  return out;
}

const NODE_CITE_CACHE = new WeakMap<StructNode, { product: string; cite: CiteProps }>();

function buildNodeCite(n: StructNode, product: string): CiteProps {
  if (n.kind === "claim" && n.claim) {
    return claimCite(n.claim, { health: n.health ? HEALTH_LABEL.get(n.health) : undefined });
  }

  if (n.kind === "area" && n.area) {
    return areaCite(n.area, {
      product,
      context: {
        drawnHere: drawnCount(n),
        dominantHealth: n.health ? HEALTH_LABEL.get(n.health) : undefined,
        healthTally: nonZero(n.tally),
      },
    });
  }

  if (n.kind === "concept" && n.concept) {
    return conceptCite(n.concept, {
      claims: claimPathsOf(n),
      product,
      context: {
        drawnHere: drawnCount(n),
        dominantHealth: n.health ? HEALTH_LABEL.get(n.health) : undefined,
        healthTally: nonZero(n.tally),
      },
    });
  }

  if (n.kind === "batch") {
    return claimsCite(n.parent ? `${n.title} in ${n.parent.title}` : n.title, {
      claims: [],
      total: n.count,
      owner: ownerPathOf(n),
      values: {
        grouping: "health batch",
        health: n.title,
        in: n.parent?.title,
        product,
      },
    });
  }

  if (n.kind === "rest") {
    const area = n.parent?.area;

    return claimsCite(area ? `${n.title} in ${area.title}` : n.title, {
      claims: claimPathsOf(n),
      total: drawnCount(n),
      owner: area?.id ?? ownerPathOf(n),
      values: {
        grouping: "area remainder",
        domains: area?.domains,
        healthTally: nonZero(n.tally),
        product,
      },
    });
  }

  if (n.kind === "unfiled") {
    return claimsCite(n.title, {
      claims: claimPathsOf(n),
      total: drawnCount(n),
      values: {
        grouping: "unfiled",
        healthTally: nonZero(n.tally),
        product,
      },
    });
  }

  if (n.kind === "more") {
    return claimsCite(n.title, {
      claims: claimPathsOf(n),
      total: drawnCount(n),
      owner: ownerPathOf(n),
      values: {
        grouping: "folded",
        items: n.children.slice(0, 20).map((c) => c.title),
        itemCount: n.children.length,
        healthTally: nonZero(n.tally),
        product,
      },
    });
  }

  return claimsCite(n.title, {
    claims: claimPathsOf(n),
    total: drawnCount(n),
    values: {
      grouping: "knowledge base",
      healthTally: nonZero(n.tally),
      product,
    },
  });
}

/** Select-for-chat descriptor for a Structure circle or dot, cached per node and product scope. */
export function nodeCite(n: StructNode, product: string): CiteProps {
  const cached = NODE_CITE_CACHE.get(n);

  if (cached && cached.product === product) return cached.cite;

  const cite = buildNodeCite(n, product);
  NODE_CITE_CACHE.set(n, { product, cite });

  return cite;
}

/** Every claim as a circle in pack units; the stage scales the group, so zooming never re-renders them. */
const Dots = memo(function Dots({
  nodes,
  spot,
  product,
}: {
  nodes: StructNode[];
  spot: Health | null;
  product: string;
}) {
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
          {...nodeCite(n, product)}
        />
      ))}
    </>
  );
});

const day = (iso: string | null) => (iso ? iso.slice(0, 10) : "");

/** A source's details, by its note path. */
export type SourceOf = (id: string) =>
  | {
      id: string;
      title: string;
      headline?: string | null;
      kind?: string | null;
      date: string | null;
      claims?: number;
    }
  | undefined;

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
        const fallbackTitle = p.split("/").pop()!.replace(/\.md$/i, "");
        const cite = n?.claim
          ? claimCite(n.claim, { relation: "contradicts", contradicts: c.path })
          : claimCite(
              { path: p, title: n?.title ?? fallbackTitle },
              { relation: "contradicts", contradicts: c.path },
            );

        return n ? (
          <button
            key={p}
            type="button"
            className="ks-sat"
            data-health="contested"
            onClick={() => onFocus(n)}
            {...cite}
          >
            <small>Contradicts</small>
            {n.title}
          </button>
        ) : (
          <NoteLink key={p} path={p} className="ks-sat" data-health="contested" {...cite}>
            <small>Contradicts</small>
            {fallbackTitle}
          </NoteLink>
        );
      })}
      {source && c.sourceId && (
        <NoteLink path={c.sourceId} className="ks-sat" {...sourceCite(source)}>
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
  onStepOut,
  spot,
  height,
  narrow,
  meter,
  product = "",
  ribbon,
  corners,
  sourceOf,
  camera,
}: {
  focus: StructNode;
  nodes: Map<string, StructNode>;
  onFocus: (node: StructNode) => void;
  onStepOut?: () => boolean | void;
  spot: Health | null;
  height: number;
  narrow: boolean;
  meter: MeterStore;
  /** Current product scope ("" = all products), carried in select-for-chat descriptors. */
  product?: string;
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

  // Texts and pills keep clear of the floating chrome (crumbs, ribbon, corner cards, hint, zoom
  // control), and the framed root circle keeps clear of the corner cards.
  const [float, setFloat] = useState<{ ribbon: Box[]; corners: Box[] }>({
    ribbon: [],
    corners: [],
  });

  const floatRef = useRef(float);
  floatRef.current = float;

  const measureChrome = useCallback(() => {
    const el = ref.current;

    if (!el) return;
    const o = el.getBoundingClientRect();

    if (!o.width || !o.height) return;

    const zoomEl = el.querySelector(":scope > .kb-zoom");
    const hintEl = el.querySelector(":scope > .kb-hint");
    const crumbsEl = el.querySelector(":scope > .kb-crumbs");

    const zoomRect = zoomEl?.getBoundingClientRect();
    const zoomW = zoomRect ? Math.ceil(zoomRect.width) : 0;
    const zoomH = zoomRect ? Math.ceil(o.bottom - zoomRect.top) : 0;
    const crumbsRect = crumbsEl?.getBoundingClientRect();
    const crumbsH = crumbsRect ? Math.ceil(crumbsRect.bottom - o.top) : 44;

    const stackHint = !!hintEl && zoomW > 0 && o.width - zoomW - 24 < 150;

    if (stackHint) el.setAttribute("data-stack-hint", "");
    else el.removeAttribute("data-stack-hint");

    el.style.setProperty("--ks-zoom-w", `${zoomW}px`);
    el.style.setProperty("--ks-zoom-h", `${zoomH}px`);
    el.style.setProperty("--ks-crumbs-h", `${crumbsH}px`);

    const hintRect = hintEl?.getBoundingClientRect();
    const hintH = hintRect ? Math.ceil(o.bottom - hintRect.top) : 0;
    el.style.setProperty("--ks-hint-h", `${hintH}px`);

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

    const next = {
      ribbon: boxes(":scope > .ks-ribbon, :scope > .kb-crumbs"),
      corners: boxes(":scope > .ks-corner, :scope > .kb-hint, :scope > .kb-zoom"),
    };

    if (JSON.stringify(next) !== JSON.stringify(floatRef.current)) {
      floatRef.current = next;
      setFloat(next);
    }
  }, []);

  useEffect(() => {
    const el = ref.current;

    if (!el) return;

    const resize = new ResizeObserver(([e]) => {
      if (e.contentRect.width) setWidth(e.contentRect.width);
      measureChrome();
    });

    resize.observe(el);

    const mutate = new MutationObserver(() => measureChrome());
    mutate.observe(el, { childList: true });

    return () => {
      resize.disconnect();
      mutate.disconnect();
    };
  }, [measureChrome]);

  useLayoutEffect(() => {
    measureChrome();
  }, [measureChrome, width, height, focus, narrow, !!ribbon, !!corners, spot]);

  const blocked = [...float.ribbon, ...float.corners];

  // Crumbs (and the ribbon on wide screens) sit along the stage's top edge; the pack centres in
  // the clear room below them. The whole pack stays clear of the corner cards; a focus deeper in
  // fills the stage under them.
  const top = narrow ? 40 : 44;
  const bottomPad = narrow ? 48 : 0;
  const cy = top + (height - top - bottomPad) / 2;

  const clear =
    focus.parent || narrow
      ? Infinity
      : Math.min(
          ...float.corners.map((b) =>
            Math.hypot(
              Math.max(b.l - width / 2, 0, width / 2 - b.r),
              Math.max(b.t - cy, 0, cy - b.b),
            ),
          ),
        );

  const fit = Math.max(
    240,
    Math.min(width, height - top - bottomPad, clear * 2.04) - (narrow ? 6 : 24),
  );
  const k = fit / view[2];
  const sx = (n: StructNode) => width / 2 + (n.x - view[0]) * k;
  const sy = (n: StructNode) => cy + (n.y - view[1]) * k;
  const cameraNode = viewFocus(focus, view);
  const viewPath = new Set(ancestors(cameraNode));
  const root = viewPath.values().next().value!;
  // Containers around the focus and the current camera view (plus the focus a zoom is leaving,
  // where the tree drawn now holds it: a new focus can redraw the tree), and the dots inside them.
  const leaving = from ? nodes.get(from.id) : undefined;
  const around = useMemo(() => {
    const list = [
      ...new Set([
        ...(leaving ? marks(leaving) : []),
        ...marks(focus),
        ...(cameraNode !== focus ? marks(cameraNode) : []),
      ]),
    ];

    return {
      circles: list.sort((a, b) => a.depth - b.depth || b.r - a.r),
      dots: list.flatMap((n) => n.children.filter(isDot)),
    };
  }, [focus, leaving, cameraNode]);

  const onScreen = (x: number, y: number, r: number, pad = 40) =>
    x + r >= -pad && x - r <= width + pad && y + r >= -pad && y - r <= height + pad;

  const drawn = around.circles.filter((n) => {
    const r = n.r * k;

    return r >= 1 && onScreen(sx(n), sy(n), r);
  });

  const labels = drawn.flatMap((n) => {
    const l = viewPath.has(n) ? null : label(n, n.r * k, cameraNode, narrow);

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
    const claimFocused = n === focus && view[2] <= frame(focus)[2] * 2.5;
    let tier = tierOf(sr, claimFocused);

    // Inside a focused concept: fewer, whole headlines rather than many short labels.
    if (tier === "label" && n.parent === cameraNode) tier = "headline";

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
  const lead = candidates[0]?.tier === "full" ? candidates.slice(0, 1) : [];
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

  const { minW, maxW } = useMemo(
    () => viewBounds(root, nodes.values(), focus),
    [root, nodes, focus],
  );

  const clickNode = (n: StructNode) =>
    n === focus ? focus.parent && onFocus(focus.parent) : onFocus(n);

  const zoomAt = (mx: number, my: number, factor: number, source?: CameraSource) => {
    const base = source === "pointer" ? zoom.current() : zoom.goal();
    const next = zoomViewAt(base, factor, mx, my, { width, cy, fit }, root, minW, maxW);

    if (source === "pointer") zoom.live(next);
    else zoom.animateTo(next);
  };

  const panBy = (dx: number, dy: number, source?: CameraSource) => {
    const base = source === "pointer" ? zoom.current() : zoom.goal();
    const next = panViewBy(base, dx, dy, fit, root, minW, maxW);

    if (source === "pointer") zoom.live(next);
    else zoom.animateTo(next);
  };

  const fitFocus = () => zoom.animateTo(frame(focus));

  useImperativeHandle(camera, () => ({
    zoomAt: (x, y, factor) => zoomAt(x, y, factor, "key"),
    panBy: (dx, dy) => panBy(dx, dy, "key"),
    fit: fitFocus,
  }));

  useCamera(ref, {
    zoomAt,
    panBy,
    fit: fitFocus,
    stepOut: onStepOut,
    click: (e) => {
      if (e.target === ref.current || e.target instanceof SVGSVGElement)
        if (focus.parent) onFocus(focus.parent);
    },
  });

  const crumbItems = useMemo(() => {
    const trail = ancestors(focus);
    const seen = new Map<string, number>();

    for (const n of trail) seen.set(n.title, (seen.get(n.title) ?? 0) + 1);

    const name = (n: StructNode) =>
      seen.get(n.title)! > 1 && (n.kind === "area" || n.kind === "concept")
        ? `${n.title} (${n.kind})`
        : n.title;

    return trail.map((n) => ({
      key: n.id,
      label: name(n),
      onClick: n === focus ? undefined : () => onFocus(n),
    }));
  }, [focus, onFocus]);

  const canZoomIn = view[2] > minW * 1.01;
  const canZoomOut = view[2] < maxW * 0.99;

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
      className="ks-stage kb-canvas"
      data-ribbon={ribbon ? "" : undefined}
      style={{ height }}
      tabIndex={0}
      role="region"
      aria-roledescription="canvas"
      aria-label={`${focus.title}. Scroll to zoom, drag to pan, click a circle to open, Esc to step out, 0 to fit.`}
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
              clickNode(n);
            }}
            onMouseEnter={() => setHover(n)}
            onMouseLeave={() => setHover((h) => (h === n ? null : h))}
            {...nodeCite(n, product)}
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
              clickNode(n.kind === "batch" ? n.parent! : n);
            }}
            onMouseOver={(e) => setHover(dotAt(e))}
            onMouseOut={() => setHover(null)}
          >
            <Dots nodes={around.dots} spot={spot} product={product} />
          </g>
        )}
        {ties.map((n) => (
          <line
            key={n.id}
            className="ks-tie"
            aria-hidden="true"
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
              data-camera-ignore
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
                {...nodeCite(n, product)}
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
      <Crumbs items={crumbItems} />
      {ribbon && (
        <div className="ks-ribbon" data-camera-ignore="pointer" {...nodeCite(focus, product)}>
          {ribbon}
        </div>
      )}
      {corners}
      <CanvasHint />
      <ZoomControl
        level={focus.title}
        onZoomIn={() => zoomAt(width / 2, cy, ZOOM_STEP, "key")}
        onZoomOut={() => zoomAt(width / 2, cy, 1 / ZOOM_STEP, "key")}
        onFit={fitFocus}
        canZoomIn={canZoomIn}
        canZoomOut={canZoomOut}
      />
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
