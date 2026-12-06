// Strata (SPEC-0145 US8): how understanding formed over time. A river of the KB's top-level areas
// (the top 8 by members, the rest folded into Other), sources pinned on it by date, decisions under
// the axis. Hover a pin for what it added; click a period to zoom in; Esc or Back out returns.
// Everything comes from the vault outline; nothing here reads claims one by one.
import { useEffect, useMemo, useState } from "react";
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
import { AreaHeader, ProductFilter } from "./area-tabs.tsx";
import { useVaultOutline } from "./vault/data.ts";
import type { VaultOutline } from "./vault/model.ts";
import {
  OTHER,
  buildBands,
  datedSources,
  format,
  isoOf,
  kbSpan,
  parseWindow,
  type Band,
  type Span,
} from "./strata/layout.ts";
import { periodName, periodOf } from "./strata/pins.ts";
import { River } from "./strata/river.tsx";
import "./knowledge.css";
import "./strata/style.css";

/** strata.yaml's params. */
type Params = { product?: string; from?: string; to?: string; compressed?: boolean };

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
    { setViewParams, openNote } = usePageNavigation();

  const compressed = params.compressed === true;

  const sources = useMemo(() => datedSources(outline.sources), [outline.sources]),
    span = useMemo(() => kbSpan(outline, sources), [outline, sources]);

  const [expanded, setExpanded] = useState(false),
    [focus, setFocus] = useState<string | null>(null),
    [hint, setHint] = useState(() => !hintDismissed()),
    [history, setHistory] = useState<Span[]>([]);

  const bands = useMemo(
    () => (span ? buildBands(outline, sources, span, expanded) : []),
    [outline, sources, span, expanded],
  );

  const win = useMemo(
    () => (span ? parseWindow(params.from, params.to, span) : null),
    [span, params.from, params.to],
  );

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

  const dismissHint = () => {
    setHint(false);

    try {
      localStorage.setItem(HINT_KEY, "1");
    } catch {
      // Private windows and blocked storage just show the card again next time.
    }
  };

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;

      if (hint) dismissHint();
      else if (zoomed) back();
    };

    window.addEventListener("keydown", onKey);

    return () => window.removeEventListener("keydown", onKey);
  });

  const top = outline.areas.filter((a) => a.parentId === null),
    decisions = sources.reduce((n, s) => n + s.decisions, 0);

  return (
    <>
      <AreaHeader title="Strata">
        How understanding formed: {plural(outline.total, "claim")} from{" "}
        {plural(outline.sources.length, "source")} with {plural(decisions, "decision")}
        {span ? `, ${dateRange(span)}` : ""}.
      </AreaHeader>
      <ProductFilter
        products={outline.products}
        value={outline.product}
        onChange={(v) => setViewParams({ product: v || null, from: null, to: null })}
      />
      {!top.length ? (
        <NoAreas />
      ) : !span || !win ? (
        <p className="ak-footnote">
          No claim or source in this KB has a date yet, so there is no timeline to draw.
        </p>
      ) : (
        <>
          <div className="st-toolbar">
            <nav className="st-crumbs" aria-label="Time window">
              {zoomed ? (
                <>
                  <button type="button" className="st-crumb" onClick={() => show(null)}>
                    All time
                  </button>
                  <span aria-hidden="true">›</span>
                  <b>{windowName(win)}</b>
                </>
              ) : (
                <b>All time · {dateRange(span)}</b>
              )}
            </nav>
            {zoomed && (
              <Button size="sm" onClick={back}>
                ↑ Back out · Esc
              </Button>
            )}
            <span className="st-spacer" />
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
            <Button size="sm" variant="ghost" onClick={() => setHint(true)}>
              How to read
            </Button>
          </div>
          <div className="st-layout">
            <div className="st-stage">
              <River
                bands={bands}
                span={span}
                win={win}
                sources={sources}
                compressed={compressed}
                focus={focus}
                onFocus={setFocus}
                onZoom={zoom}
                onOpen={(path) => openNote(path)}
              />
              {hint && <HowToRead onClose={dismissHint} />}
              <p className="st-caption">
                ◆ Decisions recorded, under the source or period they came from · band height =
                claims; a claim in two areas counts in both
                {outline.unfiled
                  ? ` · ${plural(outline.unfiled, "claim")} in no area are not drawn`
                  : ""}
                .
              </p>
            </div>
            <Legend
              bands={bands}
              focus={focus}
              onFocus={setFocus}
              expanded={expanded}
              onExpand={() => setExpanded((e) => !e)}
            />
          </div>
        </>
      )}
    </>
  );
}

/** Where each band stands now: totals for the whole KB, not the window. */
function Legend({
  bands,
  focus,
  onFocus,
  expanded,
  onExpand,
}: {
  bands: Band[];
  focus: string | null;
  onFocus: (key: string | null) => void;
  expanded: boolean;
  onExpand: () => void;
}) {
  const folded = bands.some((b) => b.key === OTHER);

  return (
    <aside className="st-legend" aria-label="Where each area stands">
      <h2>Where each area stands</h2>
      {[...bands].reverse().map((band) => {
        const sum = (pick: (s: Band["areas"][number]["stats"]) => number) =>
          band.areas.reduce((n, a) => n + pick(a.stats), 0);

        const members = sum((s) => s.members),
          validated = sum((s) => s.byConfidence.validated ?? 0),
          hypothesis = sum((s) => s.byConfidence.hypothesis ?? 0),
          risks = sum((s) => s.openRisks),
          decisions = sum((s) => s.decisions);

        const meta = [
          members ? `${Math.round((100 * validated) / members)}% validated` : null,
          risks ? plural(risks, "open risk") : null,
          decisions ? plural(decisions, "decision") : null,
        ].filter(Boolean);

        return (
          <div
            key={band.key}
            className={`st-row${focus && focus !== band.key ? " is-dim" : ""}`}
            onPointerEnter={() => onFocus(band.key)}
            onPointerLeave={() => onFocus(null)}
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
            <span className="st-row-count">{nf(members)}</span>
            <span
              className="st-conf"
              title="Validated · working hypothesis · guess or unset"
              aria-hidden="true"
            >
              <i style={{ flex: validated }} />
              <i style={{ flex: hypothesis }} />
              <i style={{ flex: Math.max(0, members - validated - hypothesis) }} />
            </span>
            {meta.length > 0 && <span className="st-row-meta">{meta.join(" · ")}</span>}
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
        Bar: validated, working hypothesis, the rest. Counts include child areas.
      </p>
    </aside>
  );
}

function HowToRead({ onClose }: { onClose: () => void }) {
  return (
    <section className="st-hint" aria-label="How to read Strata">
      <h2>How to read Strata</h2>
      <ul>
        <li>
          <b>Time runs left to right.</b> Each band is a top-level area; its height is how many of
          its claims the KB held by then.
        </li>
        <li>
          <b>Pins on the river are sources</b> on the date they were recorded: ● meeting, ■ brief, ▲
          deck, ◆ other. A bigger pin added more claims. When pins would crowd, they group into ◯
          week, month or quarter pins.
        </li>
        <li>
          <b>Hover a pin</b> to see what it added; its slice of each band lights up. <b>Click</b> a
          group to zoom into that period, or a source to open it.
        </li>
        <li>
          <b>Esc</b> or <b>Back out</b> returns. <b>Compressed</b> squeezes big jumps so small
          sources stay visible.
        </li>
      </ul>
      <Button size="sm" onClick={onClose}>
        Got it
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
