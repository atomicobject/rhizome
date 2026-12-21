// Strata (SPEC-0145 US8): how understanding formed over time. A river of the KB's top-level areas
// (the top 8 by claims, the rest folded into Other), sources pinned on it by date, decisions under
// the axis. Scroll to zoom the time axis around the pointer, drag to pan, click a band or period
// to zoom in, click a source for its claims, Esc to step out, 0 to fit. The river comes from the
// vault outline's grouped counts, each claim drawn once in its home area; individual claims
// (`useClaimDots`, up to the cap) add risks, decision cuts and claim lists.
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { RefObject } from "react";
import { CircleHelp, Pin } from "lucide-react";
import { Button } from "@rhizome/ui";
import {
  NoteLink,
  SectionBody,
  Segmented,
  sectionStatus,
  useMarkReady,
  usePageNavigation,
  useViewParams,
  useViewHeader,
} from "@rhizome/kit";
import { ProductFilter } from "./area-tabs.tsx";
import { ZOOM_STEP, animateCamera, type CameraSource } from "./lib/camera.ts";
import { CanvasHint, Crumbs, ZoomControl, type CrumbItem } from "./lib/canvas-chrome.tsx";
import { DOT_CAP, useClaimDots, useVaultOutline } from "./vault/data.ts";
import type { ClaimDotVM, VaultOutline } from "./vault/model.ts";
import {
  MIN_WINDOW_DAYS,
  OTHER,
  bandIndex,
  buildBands,
  claimEvents,
  clampWindow,
  dataDays,
  datedSources,
  format,
  isoOf,
  kbSpan,
  lerpWindow,
  panWindowBy,
  parseWindow,
  rootIndex,
  zoomWindowAt,
  type Band,
  type Span,
} from "./strata/layout.ts";
import { spanLabel } from "./strata/pins.ts";
import { CardClaims, SourcePanel, type BySource } from "./strata/panel.tsx";
import { River } from "./strata/river.tsx";
import "./knowledge.css";
import "./strata/style.css";

/** strata.yaml's params. */
type Params = {
  mode?: string;
  area?: string;
  concept?: string;
  /** Only a zoom filters the river. A legend selection just pins a band. */
  focus?: string;
  product?: string;
  from?: string;
  to?: string;
  compressed?: boolean;
  /** The source whose claims the side panel shows. */
  source?: string;
  /** Most claims to read one by one; past it the view keeps to grouped counts. */
  dots?: number;
};

type ZoomStop = { win: Span; bandKey: string | null };

const bandPlace = (key: string | null) => ({ area: key === OTHER ? null : key, concept: null });

const cameraKey = (
  span: Span | null,
  focus: string | null,
  from?: string | null,
  to?: string | null,
) => JSON.stringify([span?.start, span?.end, focus, from, to]);

const nf = (n: number) => n.toLocaleString("en-US");

const plural = (n: number, word: string) => `${nf(n)} ${word}${n === 1 ? "" : "s"}`;

const dateRange = (win: Span) =>
  `${format(win.start, { month: "short", day: "numeric", year: "numeric" })} – ${format(win.end - 1, { month: "short", day: "numeric", year: "numeric" })}`;

const isWholeSpan = (win: Span, span: Span) =>
  win.start <= span.start + 0.5 && win.end >= span.end - 0.5;

const sameSpan = (a: Span, b: Span) =>
  Math.abs(a.start - b.start) < 0.25 && Math.abs(a.end - b.end) < 0.25;

function StrataBody({ outline }: { outline: VaultOutline }) {
  const params = useViewParams<Params>(),
    { setViewParams } = usePageNavigation();

  const compressed = params.compressed === true,
    cap = params.dots ?? DOT_CAP;

  const sources = useMemo(
      () => datedSources(outline.sources, outline.areas),
      [outline.sources, outline.areas],
    ),
    span = useMemo(() => kbSpan(outline, sources), [outline, sources]);

  const [expanded, setExpanded] = useState(false),
    [hovered, setHovered] = useState<string | null>(null),
    [localPin, setLocalPin] = useState<string | null>(null),
    [helpOpen, setHelpOpen] = useState(false),
    [sheet, setSheet] = useState(false),
    [history, setHistory] = useState<ZoomStop[]>([]),
    layout = useRef<HTMLDivElement>(null);

  const bandKey = params.focus ?? null;
  const foldedBands = useMemo(
    () => (span ? buildBands(outline, sources, span, false) : []),
    [outline, sources, span],
  );
  const focusInOther = useMemo(
    () => !!bandKey && bandIndex(foldedBands).get(bandKey) === OTHER,
    [foldedBands, bandKey],
  );
  const showSmallAreas = expanded || focusInOther;
  const bands = useMemo(
    () => (span && showSmallAreas ? buildBands(outline, sources, span, true) : foldedBands),
    [outline, sources, span, showSmallAreas, foldedBands],
  );

  const bandOf = useMemo(() => bandIndex(bands), [bands]),
    byKey = useMemo(() => new Map(bands.map((b) => [b.key, b])), [bands]),
    data = useMemo(() => (span ? dataDays(bands, span) : null), [bands, span]);

  // Strata draws top-level bands. Keep a deeper area or topic in the URL until a
  // reader chooses a different band, so switching modes restores the exact place.
  const exploring = params.mode === "strata";
  const pinned = useMemo(() => {
    if (!exploring) return localPin;
    const area = params.area ?? outline.concepts.find((c) => c.id === params.concept)?.areaIds[0];
    if (!area) return localPin;
    const root = rootIndex(outline.areas).get(area);
    return (root && bandOf.get(root)) ?? null;
  }, [exploring, localPin, params.area, params.concept, outline, bandOf]);
  const selectBand = (key: string | null) => {
    if (exploring) setViewParams(bandPlace(key));
    setLocalPin(key === OTHER || !exploring ? key : null);
  };

  const dots = useClaimDots(outline, "all", cap).data,
    complete = dots?.complete === true ? dots.dots : null;

  const events = useMemo(
    () => (complete ? claimEvents(complete, sources, outline.areas, bandOf) : null),
    [complete, sources, outline.areas, bandOf],
  );

  const bySource = useMemo<BySource | null>(() => {
    if (!complete) return null;
    const out = new Map<string, ClaimDotVM[]>();

    for (const d of complete)
      if (d.sourceId) out.set(d.sourceId, [...(out.get(d.sourceId) ?? []), d]);

    return out;
  }, [complete]);

  const paramWin = useMemo(
    () => (span ? parseWindow(params.from, params.to, span) : null),
    [span, params.from, params.to],
  );

  const [camWin, setCamWin] = useState<Span | null>(() => paramWin);
  const win = camWin ?? paramWin;
  const winRef = useRef<Span | null>(win);
  const goalRef = useRef<Span | null>(win);
  const cancelAnimRef = useRef<(() => void) | null>(null);
  const syncTimerRef = useRef(0);
  const paramKey = cameraKey(span, bandKey, params.from, params.to);
  const lastCommittedRef = useRef(paramKey);

  if (!winRef.current && win) winRef.current = win;
  if (!goalRef.current && win) goalRef.current = win;

  const stopAnim = useCallback(() => {
    cancelAnimRef.current?.();
    cancelAnimRef.current = null;
  }, []);

  const clearSync = useCallback(() => {
    if (syncTimerRef.current) {
      window.clearTimeout(syncTimerRef.current);
      syncTimerRef.current = 0;
    }
  }, []);

  useEffect(
    () => () => {
      stopAnim();
      clearSync();
    },
    [stopAnim, clearSync],
  );

  useEffect(() => {
    if (paramKey === lastCommittedRef.current) return;
    stopAnim();
    clearSync();
    setHistory([]);
    lastCommittedRef.current = paramKey;
    winRef.current = paramWin;
    goalRef.current = paramWin;
    setCamWin(paramWin);
  }, [paramKey, paramWin, stopAnim, clearSync]);

  const commitParams = useCallback(
    (next: Span, focus?: string | null) => {
      if (!span) return;
      const whole = isWholeSpan(next, span);
      const from = whole ? null : isoOf(Math.round(next.start));
      const to = whole ? null : isoOf(Math.max(Math.round(next.start) + 1, Math.round(next.end)));
      const zoom = focus === undefined ? null : { focus, ...(exploring && bandPlace(focus)) };
      const key = cameraKey(span, zoom ? zoom.focus : bandKey, from, to);

      if (!zoom && key === lastCommittedRef.current) return;
      lastCommittedRef.current = key;
      if (zoom) setLocalPin(null);
      setViewParams({ from, to, ...zoom });
    },
    [span, bandKey, exploring, setViewParams],
  );

  const scheduleCommit = useCallback(
    (next: Span) => {
      clearSync();
      syncTimerRef.current = window.setTimeout(() => {
        syncTimerRef.current = 0;
        commitParams(next);
      }, 220);
    },
    [clearSync, commitParams],
  );

  const setWinImmediate = useCallback(
    (next: Span) => {
      stopAnim();
      winRef.current = next;
      goalRef.current = next;
      setCamWin(next);
      scheduleCommit(next);
    },
    [stopAnim, scheduleCommit],
  );

  const animateWinTo = useCallback(
    (next: Span, onDone?: (win: Span) => void) => {
      stopAnim();
      clearSync();
      const from = winRef.current;
      goalRef.current = next;

      const finish = () => {
        cancelAnimRef.current = null;
        winRef.current = next;
        setCamWin(next);
        onDone?.(next);
      };

      if (
        !from ||
        (Math.abs(from.start - next.start) < 1e-4 && Math.abs(from.end - next.end) < 1e-4)
      )
        return finish();

      cancelAnimRef.current = animateCamera((e) => {
        const cur = lerpWindow(from, next, e);
        winRef.current = cur;
        setCamWin(cur);
      }, finish);
    },
    [stopAnim, clearSync],
  );

  const activeBand = bandKey ? (byKey.get(bandKey) ?? null) : null;
  const shownBands = useMemo(() => (activeBand ? [activeBand] : bands), [activeBand, bands]);
  const shownSources = useMemo(() => {
    if (!activeBand) return sources;
    const ids = new Set(activeBand.areas.map((a) => a.id));

    return sources.filter((s) => Object.entries(s.roots).some(([id, n]) => n > 0 && ids.has(id)));
  }, [activeBand, sources]);
  const shownEvents = useMemo(
    () => (events && activeBand ? events.filter((e) => e.bands.includes(activeBand.key)) : events),
    [events, activeBand],
  );

  const selected = sources.find((s) => s.id === params.source) ?? null;

  useEffect(() => {
    if (selected) setSheet(true);
  }, [selected]);

  const zoomed = !!span && !!win && !isWholeSpan(win, span);

  const handleCameraZoom = (ratio: number, factor: number, source?: CameraSource) => {
    if (!span || !winRef.current) return;
    const base = source === "pointer" ? winRef.current : (goalRef.current ?? winRef.current);
    const next = zoomWindowAt(base, span, ratio, factor);

    if (source === "pointer") setWinImmediate(next);
    else animateWinTo(next, scheduleCommit);
  };

  const handleCameraPan = (dx: number, plotWidth: number, source?: CameraSource) => {
    if (!span || !winRef.current) return;
    const base = source === "pointer" ? winRef.current : (goalRef.current ?? winRef.current);
    const next = panWindowBy(base, span, dx, plotWidth);

    if (source === "pointer") setWinImmediate(next);
    else animateWinTo(next, scheduleCommit);
  };

  const zoomTo = (target: Span, focus?: string | null) => {
    commitParams(target, focus);
    animateWinTo(target);
  };

  const zoomToSpan = (next: Span) => {
    if (!span || !winRef.current) return;
    const target = clampWindow(next, span);
    const cur = goalRef.current ?? winRef.current;

    if (!sameSpan(cur, target)) setHistory((h) => [...h, { win: cur, bandKey }]);
    zoomTo(target);
  };

  const zoomToBand = (key: string) => {
    if (!span || !winRef.current) return;
    const band = byKey.get(key);

    if (!band || bandKey === key) return;
    const cur = goalRef.current ?? winRef.current;
    setHistory((h) => [...h, { win: cur, bandKey }]);
    let target = cur;

    if (isWholeSpan(cur, span)) {
      const active = dataDays([band], span);
      const padded = clampWindow({ start: active.start - 2, end: active.end + 2 }, span);

      if (padded.end - padded.start < span.end - span.start - 2) target = padded;
    }
    zoomTo(target, key);
  };

  const fit = () => {
    if (!span) return;
    setHistory([]);
    zoomTo(span, null);
  };

  const flyToStop = (stop: ZoomStop, keepHistory: number) => {
    setHistory((h) => h.slice(0, keepHistory));
    zoomTo(stop.win, stop.bandKey);
  };

  const select = (id: string | null) => setViewParams({ source: id });

  /** A band picked out by hover, the zoomed-in band, else one pinned in the legend. */
  const focus = hovered ?? activeBand?.key ?? pinned,
    follow = (key: string) => {
      if (activeBand) {
        if (key === activeBand.key) fit();
        else zoomToBand(key);
      } else selectBand(pinned === key ? null : key);
    };

  const stepOut = () => {
    if (selected) {
      select(null);

      return true;
    }

    if (helpOpen) {
      setHelpOpen(false);

      return true;
    }

    if (pinned && !activeBand) {
      selectBand(null);

      return true;
    }

    if (history.length > 0) {
      flyToStop(history[history.length - 1], history.length - 1);

      return true;
    }

    if (activeBand && win) {
      zoomTo(win, null);

      return true;
    }

    if (span && zoomed) {
      zoomTo(span);

      return true;
    }

    return false;
  };

  // Fallback for Esc when focus sits outside the river canvas (for instance, in SourcePanel).
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented) return;

      if (
        event.target instanceof Element &&
        event.target.closest("input, textarea, select, [contenteditable]")
      )
        return;

      if (stepOut()) event.preventDefault();
    };

    window.addEventListener("keydown", onKey);

    return () => window.removeEventListener("keydown", onKey);
  });

  const crumbs: CrumbItem[] = [];

  if (span && win) {
    const rootStop: ZoomStop = { win: span, bandKey: null };
    const atRoot = !activeBand && isWholeSpan(win, span);

    if (atRoot) {
      crumbs.push({ key: "root", label: "All time" });
    } else {
      crumbs.push({ key: "root", label: "All time", onClick: fit });
      let prev: ZoomStop = rootStop;

      history.forEach((stop, i) => {
        if (!stop.bandKey && isWholeSpan(stop.win, span)) return;
        const label =
          stop.bandKey && stop.bandKey !== prev.bandKey
            ? (byKey.get(stop.bandKey)?.title ?? spanLabel(stop.win))
            : spanLabel(stop.win);

        if (label !== crumbs[crumbs.length - 1].label)
          crumbs.push({ key: `h:${i}:${label}`, label, onClick: () => flyToStop(stop, i) });
        prev = stop;
      });

      const curLabel =
        activeBand && activeBand.key !== prev.bandKey ? activeBand.title : spanLabel(win);

      if (curLabel !== crumbs[crumbs.length - 1].label)
        crumbs.push({ key: "current", label: curLabel });
    }
  }

  const top = outline.areas.filter((a) => a.parentId === null),
    idle = sources.filter((s) => !s.claims).length;

  const canZoomIn =
    !!span &&
    !!win &&
    win.end - win.start > Math.min(MIN_WINDOW_DAYS, span.end - span.start) + 0.05;
  const canZoomOut = !!span && !!win && !isWholeSpan(win, span);

  const { shown } = useViewHeader(null);

  return (
    <>
      <header className="st-head">
        <h1 className={shown ? "sr-only" : undefined}>Strata</h1>
        <p className="st-summary">
          {plural(outline.total, "claim")} · {plural(outline.sources.length, "source")} ·{" "}
          {plural(outline.byKind.decision ?? 0, "decision")}
          {data ? ` · ${dateRange(data)}` : ""}
        </p>
        <span className="st-spacer" />
        <ProductFilter
          products={outline.products}
          value={outline.product}
          onChange={(v) =>
            setViewParams({ product: v || null, focus: null, from: null, to: null, source: null })
          }
        />
        {span && (
          <Segmented
            label="Height"
            value={compressed ? "compressed" : "true"}
            onChange={(v) => setViewParams({ compressed: v === "compressed" ? true : null })}
            options={[
              { value: "true", label: "True height", description: "Band height in claims" },
              {
                value: "compressed",
                label: "Compressed",
                description: "Squeeze big jumps so small sources stay visible",
              },
            ]}
          />
        )}
        {span && (
          <button
            type="button"
            className="st-help"
            aria-label="How to read Strata"
            aria-expanded={helpOpen}
            onClick={() => setHelpOpen((open) => !open)}
          >
            <CircleHelp size={16} aria-hidden="true" />
          </button>
        )}
        {helpOpen && <HowToRead onClose={() => setHelpOpen(false)} />}
      </header>
      {!top.length ? (
        <NoAreas />
      ) : !span || !win ? (
        <p className="ak-footnote">
          No claim or source in this KB has a date yet, so there is no timeline to draw.
        </p>
      ) : (
        <div ref={layout} className={`st-layout${selected ? " is-reading" : ""}`}>
          <div className="st-stage">
            <River
              bands={shownBands}
              span={span}
              win={win}
              sources={shownSources}
              compressed={compressed}
              focus={focus}
              onFocus={setHovered}
              onZoomBand={zoomToBand}
              bandZoomed={!!activeBand}
              onZoom={zoomToSpan}
              onCameraZoom={handleCameraZoom}
              onCameraPan={handleCameraPan}
              onFit={fit}
              onStepOut={stepOut}
              selected={selected}
              onSelect={select}
              events={shownEvents}
              renderClaims={(item) => (
                <CardClaims outline={outline} item={item} all={bySource} cap={cap} />
              )}
              overlay={
                <>
                  <Crumbs label="Time window" items={crumbs} />
                  <CanvasHint />
                  <ZoomControl
                    level={spanLabel(win)}
                    onZoomIn={() => handleCameraZoom(0.5, ZOOM_STEP, "key")}
                    onZoomOut={() => handleCameraZoom(0.5, 1 / ZOOM_STEP, "key")}
                    onFit={fit}
                    canZoomIn={canZoomIn}
                    canZoomOut={canZoomOut}
                  />
                </>
              }
            />
            <p className="st-caption">
              ◆ Decisions
              {events
                ? " by the week they were made, the day when zoomed in"
                : " under the source or period they came from"}
              {events ? " · ⚡ risks opened, as dashed lines when zoomed in" : ""} · band height =
              claims, each counted once in its home area
              {outline.unfiled
                ? ` · ${plural(outline.unfiled, "claim")} in no area are not drawn`
                : ""}
              {idle ? ` · ${plural(idle, "source")} that added no claims are not pinned` : ""}
              {dots && !dots.complete
                ? ` · over ${plural(cap, "claim")}, so risks, decision cuts and claim lists are off`
                : ""}
              .
            </p>
          </div>
          <div className={`st-side${sheet ? " is-open" : ""}`}>
            <button
              type="button"
              className="st-sheet-handle"
              aria-expanded={sheet}
              onClick={() => setSheet((s) => !s)}
            >
              <span>
                {selected ? selected.headline || selected.title : "Where each area stands"}
              </span>
              <span aria-hidden="true">{sheet ? "▾" : "▴"}</span>
            </button>
            <div className="st-side-body">
              {selected ? (
                <SourcePanel
                  outline={outline}
                  source={selected}
                  win={win}
                  bands={byKey}
                  bandOf={bandOf}
                  all={bySource}
                  cap={cap}
                  onClose={() => select(null)}
                />
              ) : (
                <Legend
                  bands={bands}
                  total={outline.total}
                  since={data ? Math.max(span.start, data.end - 7) : span.start}
                  span={span}
                  focus={focus}
                  onFocus={setHovered}
                  onFollow={follow}
                  followed={activeBand?.key ?? pinned}
                  expanded={expanded && !focusInOther}
                  // The URL's focus holds small areas open; the toggle returns once focus leaves Other.
                  onExpand={focusInOther ? undefined : () => setExpanded((e) => !e)}
                />
              )}
            </div>
          </div>
          {!selected && <Leaders layout={layout} focus={focus} />}
        </div>
      )}
    </>
  );
}

/** Coloured curves from each band's end at the river's right edge to its row in the legend,
 * measured from the page after every render and whenever the river or legend resizes or scrolls. */
function Leaders({
  layout,
  focus,
}: {
  layout: RefObject<HTMLDivElement | null>;
  focus: string | null;
}) {
  const [paths, setPaths] = useState<{ key: string; d: string; color: string }[]>([]),
    measure = useRef(() => {});

  measure.current = () => {
    const el = layout.current;

    if (!el) return;
    const box = el.getBoundingClientRect(),
      out: { key: string; d: string; color: string }[] = [];

    for (const end of el.querySelectorAll<SVGCircleElement>("[data-end]")) {
      const key = end.getAttribute("data-end") ?? "",
        swatch = el.querySelector(`[data-row="${CSS.escape(key)}"] .st-swatch`);

      if (!swatch) continue;
      const a = end.getBoundingClientRect(),
        b = swatch.getBoundingClientRect();

      if (!b.height) continue;
      const x1 = a.left + a.width / 2 - box.left,
        y1 = a.top + a.height / 2 - box.top,
        x2 = b.left - box.left - 3,
        y2 = b.top + 9 - box.top,
        dx = Math.max(12, (x2 - x1) / 2),
        n = (v: number) => v.toFixed(1);

      out.push({
        key,
        d: `M${n(x1)},${n(y1)}C${n(x1 + dx)},${n(y1)} ${n(x2 - dx)},${n(y2)} ${n(x2)},${n(y2)}`,
        color: end.getAttribute("fill") ?? "currentColor",
      });
    }

    setPaths((prev) => (JSON.stringify(prev) === JSON.stringify(out) ? prev : out));
  };

  useLayoutEffect(() => measure.current());

  useEffect(() => {
    const el = layout.current,
      legend = el?.querySelector(".st-side-body");

    if (!el) return;
    const update = () => measure.current(),
      observer = new ResizeObserver(update);

    observer.observe(el);
    el.querySelectorAll(".st-canvas, .st-legend").forEach((n) => observer.observe(n));
    legend?.addEventListener("scroll", update);

    return () => {
      observer.disconnect();
      legend?.removeEventListener("scroll", update);
    };
  }, [layout]);

  return (
    <svg className="st-leaders" aria-hidden="true">
      {paths.map((p) => (
        <path
          key={p.key}
          d={p.d}
          stroke={p.color}
          className={focus && focus !== p.key ? "is-dim" : undefined}
        />
      ))}
    </svg>
  );
}

/** Where each band stands now: totals for the whole KB, not the window. */
function Legend({
  bands,
  total,
  since,
  span,
  focus,
  onFocus,
  onFollow,
  followed,
  expanded,
  onExpand,
}: {
  bands: Band[];
  /** Distinct claims in the KB. */
  total: number;
  /** The first day of the last week of data, for what each band gained since. */
  since: number;
  span: Span;
  focus: string | null;
  onFocus: (key: string | null) => void;
  onFollow: (key: string) => void;
  followed: string | null;
  expanded: boolean;
  onExpand?: () => void;
}) {
  const folded = bands.some((b) => b.key === OTHER),
    from = since - span.start;

  return (
    <aside className="st-legend" aria-label="Where each area stands">
      <h2>Where each area stands</h2>
      <p className="st-legend-key">
        Bar: validated · working hypothesis · the rest. +N: added since{" "}
        {format(since, { month: "short", day: "numeric" })}.
      </p>
      {[...bands].reverse().map((band) => {
        const sum = (pick: (s: Band["areas"][number]["stats"]) => number) =>
          band.areas.reduce((n, a) => n + pick(a.stats), 0);

        const members = sum((s) => s.members),
          validated = sum((s) => s.byConfidence.validated ?? 0),
          hypothesis = sum((s) => s.byConfidence.hypothesis ?? 0),
          questions = sum((s) => s.byKind.question ?? 0),
          risks = sum((s) => s.openRisks),
          decisions = sum((s) => s.decisions),
          recent = Math.round(band.cum.at(-1)! - (from > 0 ? band.cum[from - 1] : 0));

        const meta = [
          questions ? `${nf(questions)} open Q` : "",
          risks ? plural(risks, "risk") : "",
          decisions ? `${nf(decisions)} ◆` : "",
          recent ? `+${nf(recent)}` : "",
        ];

        return (
          <div
            key={band.key}
            data-row={band.key}
            className={`st-row${focus && focus !== band.key ? " is-dim" : ""}${followed === band.key ? " is-followed" : ""}`}
            onPointerEnter={() => onFocus(band.key)}
            onPointerLeave={() => onFocus(null)}
            onClick={(e) => {
              if (!(e.target as Element).closest("a, button")) onFollow(band.key);
            }}
          >
            <span className="st-swatch" style={{ background: band.color }} />
            <span className="st-row-title">
              {band.key === OTHER && onExpand ? (
                <button type="button" className="st-crumb" onClick={onExpand}>
                  {band.title} ▸ expand
                </button>
              ) : band.key === OTHER ? (
                band.title
              ) : (
                <NoteLink path={band.key} className="link-title">
                  {band.title}
                </NoteLink>
              )}
            </span>
            <span className="st-row-count" title="Claims in this area, child areas included">
              {nf(members)}
              <button
                type="button"
                className="st-select"
                aria-label={`Select ${band.title}`}
                title={`Select ${band.title}`}
                aria-pressed={followed === band.key}
                onClick={() => onFollow(band.key)}
              >
                <Pin size={14} aria-hidden="true" />
              </button>
            </span>
            <span className="st-conf-row" title="Validated · working hypothesis · guess or unset">
              <span className="st-conf" aria-hidden="true">
                <i style={{ flex: validated }} />
                <i style={{ flex: hypothesis }} />
                <i style={{ flex: Math.max(0, members - validated - hypothesis) }} />
              </span>
              {members ? `${Math.round((100 * validated) / members)}% validated` : ""}
            </span>
            <span className="st-row-meta">
              {meta.map((m, i) =>
                m ? (
                  <span key={i} className={i === 1 ? "is-risk" : i === 3 ? "is-new" : undefined}>
                    {meta.slice(0, i).some(Boolean) ? " · " : ""}
                    {m}
                  </span>
                ) : null,
              )}
            </span>
          </div>
        );
      })}
      {expanded && !folded && bands.length > 8 && (
        <p className="st-legend-note">
          <button type="button" className="st-crumb" onClick={onExpand}>
            ◂ Fold small areas into Other
          </button>
        </p>
      )}
      <p className="st-legend-note">
        Area counts include child areas, and areas share claims, so they add up to more than the{" "}
        {nf(total)} in the KB. The river draws each claim once, in its home area.
      </p>
    </aside>
  );
}

function HowToRead({ onClose }: { onClose: () => void }) {
  return (
    <section className="st-hint is-pop" aria-label="How to read Strata">
      <p>
        <b>How understanding formed.</b> Time runs left to right; each band is a top-level area, as
        tall as the claims it held, each claim counted once in its home area. Pins are sources on
        the day they were recorded (● meeting, ■ document, ▲ deck, ◆ other), sized by the claims
        they added; ◯ groups a crowded week. <b>Scroll</b> to zoom, <b>drag</b> to pan, <b>click</b>{" "}
        a band or period to zoom in, a source for its claims, or drag the minimap strip to pick a
        range.
      </p>
      <Button size="sm" onClick={onClose}>
        Close
      </Button>
    </section>
  );
}

function NoAreas() {
  return (
    <div className="ak-footnote" role="note">
      <p>
        Strata draws one band per top-level Area note, and this KB has none yet. Add the first few
        under <code>areas/</code>: each names its concepts and its <code>domain/</code> tags, and
        its claims are counted from those links. The Areas reference in the kb skill explains how to
        write them.
      </p>
    </div>
  );
}

export default function Strata() {
  const product = useViewParams<Params>().product ?? "";

  const outline = useVaultOutline(product),
    markReady = useMarkReady();

  useEffect(() => {
    if (outline.data) markReady();
  }, [outline.data, markReady]);

  return (
    <main className="ak-page st-page">
      <SectionBody status={sectionStatus(outline)} what="the strata">
        {() => outline.data && <StrataBody outline={outline.data} />}
      </SectionBody>
    </main>
  );
}
