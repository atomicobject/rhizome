// Strata (SPEC-0145 US8): how understanding formed over time. A river of the KB's top-level areas
// (the top 8 by claims, the rest folded into Other), sources pinned on it by date, decisions under
// the axis. Hover a pin for what it added; click a period to zoom in, a source for its claims; Esc or
// Back out returns. The river comes from the vault outline's grouped counts, each claim drawn once
// in its home area; individual claims (`useClaimDots`, up to the cap) add risks, decision cuts and
// claim lists.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { RefObject } from "react";
import { CircleHelp } from "lucide-react";
import { Button } from "@rhizome/ui";
import {
  NoteLink,
  SectionBody,
  Segmented,
  sectionStatus,
  useMarkReady,
  usePageNavigation,
  useViewParams,
} from "@rhizome/kit";
import { ProductFilter } from "./area-tabs.tsx";
import { DOT_CAP, useClaimDots, useVaultOutline } from "./vault/data.ts";
import type { ClaimDotVM, VaultOutline } from "./vault/model.ts";
import {
  OTHER,
  bandIndex,
  buildBands,
  claimEvents,
  dataDays,
  datedSources,
  format,
  isoOf,
  kbSpan,
  parseWindow,
  type Band,
  type Span,
} from "./strata/layout.ts";
import { periodName, periodOf } from "./strata/pins.ts";
import { CardClaims, SourcePanel, type BySource } from "./strata/panel.tsx";
import { River } from "./strata/river.tsx";
import "./knowledge.css";
import "./strata/style.css";

/** strata.yaml's params. */
type Params = {
  product?: string;
  from?: string;
  to?: string;
  compressed?: boolean;
  /** The source whose claims the side panel shows. */
  source?: string;
  /** Most claims to read one by one; past it the view keeps to grouped counts. */
  dots?: number;
};

const HINT_KEY = "rhizome.kb.strata.hint-dismissed";

const nf = (n: number) => n.toLocaleString("en-US");

const plural = (n: number, word: string) => `${nf(n)} ${word}${n === 1 ? "" : "s"}`;

const dateRange = (win: Span) =>
  `${format(win.start, { month: "short", day: "numeric", year: "numeric" })} – ${format(win.end - 1, { month: "short", day: "numeric", year: "numeric" })}`;

function windowName(win: Span) {
  const gran = periodOf(win);

  return gran ? periodName(gran, win.start) : dateRange(win);
}

function hintDismissed() {
  try {
    return localStorage.getItem(HINT_KEY) === "1";
  } catch {
    return false;
  }
}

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
    [pinned, setPinned] = useState<string | null>(null),
    [hint, setHint] = useState<"strip" | "pop" | null>(() => (hintDismissed() ? null : "strip")),
    [sheet, setSheet] = useState(false),
    [history, setHistory] = useState<Span[]>([]),
    layout = useRef<HTMLDivElement>(null);

  const bands = useMemo(
    () => (span ? buildBands(outline, sources, span, expanded) : []),
    [outline, sources, span, expanded],
  );

  const bandOf = useMemo(() => bandIndex(bands), [bands]),
    byKey = useMemo(() => new Map(bands.map((b) => [b.key, b])), [bands]),
    data = useMemo(() => (span ? dataDays(bands, span) : null), [bands, span]);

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

  const win = useMemo(
    () => (span ? parseWindow(params.from, params.to, span) : null),
    [span, params.from, params.to],
  );

  const selected = sources.find((s) => s.id === params.source) ?? null;

  useEffect(() => {
    if (selected) setSheet(true);
  }, [selected]);

  const zoomed = !!span && !!win && (win.start > span.start || win.end < span.end);

  const show = (next: Span | null) => {
    const whole = !next || !span || (next.start <= span.start && next.end >= span.end);

    setViewParams({
      from: !next || whole ? null : isoOf(next.start),
      to: !next || whole ? null : isoOf(next.end),
    });
  };

  const zoom = (next: Span) => {
    if (win) setHistory((h) => [...h, win]);
    show(next);
  };

  const back = () => {
    show(history.at(-1) ?? null);
    setHistory((h) => h.slice(0, -1));
  };

  const select = (id: string | null) => setViewParams({ source: id });

  /** A band picked out by hover, else the one followed by a click or tap. */
  const focus = hovered ?? pinned,
    follow = (key: string) => setPinned((p) => (p === key ? null : key));

  const dismissHint = () => {
    setHint(null);

    try {
      localStorage.setItem(HINT_KEY, "1");
    } catch {
      // Private windows and blocked storage just show the strip again next time.
    }
  };

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;

      if (hint) dismissHint();
      else if (selected) select(null);
      else if (pinned) setPinned(null);
      else if (zoomed) back();
    };

    window.addEventListener("keydown", onKey);

    return () => window.removeEventListener("keydown", onKey);
  });

  const top = outline.areas.filter((a) => a.parentId === null),
    idle = sources.filter((s) => !s.claims).length;

  return (
    <>
      <header className="st-head">
        <h1>Strata</h1>
        <nav className="st-crumbs" aria-label="Time window">
          {zoomed && win ? (
            <>
              <button type="button" className="st-crumb" onClick={() => show(null)}>
                All time
              </button>
              <span aria-hidden="true">›</span>
              <b>{windowName(win)}</b>
              <Button size="sm" onClick={back}>
                ↑ Back out · Esc
              </Button>
            </>
          ) : (
            <span>
              {plural(outline.total, "claim")} · {plural(outline.sources.length, "source")} ·{" "}
              {plural(outline.byKind.decision ?? 0, "decision")}
              {data ? ` · ${dateRange(data)}` : ""}
            </span>
          )}
        </nav>
        <span className="st-spacer" />
        <ProductFilter
          products={outline.products}
          value={outline.product}
          onChange={(v) =>
            setViewParams({ product: v || null, from: null, to: null, source: null })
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
        {span && hint !== "strip" && (
          <button
            type="button"
            className="st-help"
            aria-label="How to read Strata"
            aria-expanded={hint === "pop"}
            onClick={() => setHint((h) => (h === "pop" ? null : "pop"))}
          >
            <CircleHelp size={16} aria-hidden="true" />
          </button>
        )}
        {hint === "pop" && <HowToRead pop onClose={() => setHint(null)} />}
      </header>
      {!top.length ? (
        <NoAreas />
      ) : !span || !win ? (
        <p className="ak-footnote">
          No claim or source in this KB has a date yet, so there is no timeline to draw.
        </p>
      ) : (
        <>
          {hint === "strip" && <HowToRead onClose={dismissHint} />}
          <div ref={layout} className={`st-layout${selected ? " is-reading" : ""}`}>
            <div className="st-stage">
              <River
                bands={bands}
                span={span}
                win={win}
                sources={sources}
                compressed={compressed}
                focus={focus}
                onFocus={setHovered}
                onFollow={follow}
                followed={pinned}
                onZoom={zoom}
                selected={selected}
                onSelect={select}
                events={events}
                renderClaims={(item) => (
                  <CardClaims outline={outline} item={item} all={bySource} cap={cap} />
                )}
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
                    followed={pinned}
                    expanded={expanded}
                    onExpand={() => setExpanded((e) => !e)}
                  />
                )}
              </div>
            </div>
            {!selected && <Leaders layout={layout} focus={focus} />}
          </div>
        </>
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
  onExpand: () => void;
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
              {band.key === OTHER ? (
                <button type="button" className="st-crumb" onClick={onExpand}>
                  {band.title} ▸ expand
                </button>
              ) : (
                <NoteLink path={band.key} className="link-title">
                  {band.title}
                </NoteLink>
              )}
            </span>
            <span className="st-row-count" title="Claims in this area, child areas included">
              {nf(members)}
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

function HowToRead({ onClose, pop = false }: { onClose: () => void; pop?: boolean }) {
  return (
    <section className={pop ? "st-hint is-pop" : "st-hint"} aria-label="How to read Strata">
      <p>
        <b>How understanding formed.</b> Time runs left to right; each band is a top-level area, as
        tall as the claims it held, each claim counted once in its home area. Pins are sources on
        the day they were recorded (● meeting, ■ document, ▲ deck, ◆ other), sized by the claims
        they added; ◯ groups a crowded week. <b>Hover</b> a pin for what it added; <b>click</b> a
        group or chip to zoom, a source for its claims; drag the strip at the top to pick a range.{" "}
        <b>Esc</b> backs out.
      </p>
      <Button size="sm" onClick={onClose}>
        {pop ? "Close" : "Got it"}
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
