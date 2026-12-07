// The top board: one big board per top-level area, each a miniature of its child areas, concepts
// and tags; labelled connectors between areas that share claims, the strongest pairs side by
// side; stickies with the areas' findings; and boards for what is decided or open and where the
// claims came from. On a phone each area is a compact card in a scrolling column instead.
import { useState, type CSSProperties, type ReactNode } from "react";
import type { AreaVM, ClaimDotVM, SourceVM, VaultOutline } from "../vault/model.ts";
import { groupOf } from "../lib/kinds.ts";
import { Badge, KindBar } from "./cards.tsx";
import { PHONE, READABLE, useFrame, useHeight, useMasonry, useWorld } from "./canvas.tsx";
import {
  areaSlots,
  byKindThenDate,
  chainOrder,
  connectors,
  firstSentence,
  ledger,
  links,
  readableCols,
  relationLabel,
  sharedKinds,
  sourceBins,
  stickyText,
  type LedgerGroup,
  type Rect,
  type Spacing,
} from "./layout.ts";
import { Sticky, SubBoard, slotCite, usePick } from "./marks.tsx";
import { areaCite, claimCite, findingCite, sourceCite } from "../lib/cite.ts";
import { cardLayout, plural, shortDate, step, type CardsView } from "./model.ts";

/** Opens the board `steps` further in; `el` is where the zoom starts. */
export type OpenSteps = (steps: string[], el: HTMLElement) => void;

const fmt = (n: number) => n.toLocaleString("en-US");

/** A phone's single column, or columns `colW` wide with room for connector labels between. */
export function spacingFor(w: number, colW = 420, colGap = 96): Spacing {
  return w < PHONE
    ? { colW: Math.max(280, w - 24), colGap: 0, rowGap: 24, margin: 12 }
    : { colW, colGap, rowGap: 40, margin: 34 };
}

export function TopBoard({
  outline,
  view,
  title,
  dots,
  picked,
  onOpen,
}: {
  outline: VaultOutline;
  view: CardsView;
  title: string;
  dots: ClaimDotVM[] | null;
  picked: string;
  onOpen: OpenSteps;
}) {
  const frame = useFrame();
  const phone = frame.w < PHONE;
  const s = spacingFor(frame.w);
  const most = phone ? 1 : readableCols(frame.w, s, READABLE, { min: 1, max: 6 });
  const areas = new Map(outline.areas.map((a) => [a.id, a]));
  const concepts = new Map(outline.concepts.map((c) => [c.id, c]));
  const layout = cardLayout(view);
  const top = !view.group;
  const pairs = links(layout.areas.items);
  const now = new Date();
  const days = outline.sources.flatMap((x) => (x.date ? [x.date.slice(0, 10)] : [])).sort();

  const items: { key: string; sticky: boolean; span?: number; node: ReactNode }[] = [
    ...chainOrder(layout.areas.items, pairs).map((a, i) => ({
      key: a.id,
      sticky: !phone && a.findings.length > 0,
      node: phone ? (
        <PhoneArea area={a} dots={dots} picked={picked} product={outline.product} onOpen={onOpen} />
      ) : (
        <AreaBoard
          area={a}
          areas={areas}
          tilt={i}
          slots={areaSlots(a, areas, concepts, dots)}
          picked={picked}
          outline={outline}
          onOpen={onOpen}
        />
      ),
    })),
    ...layout.areas.groups.map((g) => ({
      key: g.key,
      sticky: false,
      node: (
        <article
          className="kbb-b"
          data-kind="group"
          data-step={step.group("areas", g.key)}
          onClick={(e) => onOpen([step.group("areas", g.key)], e.currentTarget)}
        >
          <header className="kbb-b-head">
            <button type="button" className="kbb-b-title">
              {g.label}
            </button>
            <p className="kbb-b-sub">{plural(g.items.length, "area")} folded together</p>
          </header>
          <ul className="kbb-folded">
            {g.items.map((a) => (
              <li key={a.id}>{a.title}</li>
            ))}
          </ul>
        </article>
      ),
    })),
    ...(top
      ? [
          {
            key: "ledger",
            sticky: false,
            span: phone ? 1 : Math.min(2, most),
            node: <LedgerBoard outline={outline} dots={dots} picked={picked} onOpen={onOpen} />,
          },
          {
            key: "under",
            sticky: false,
            node: (
              <Sticky tilt={3}>
                Underneath it all: {plural(outline.total, "claim")}, from{" "}
                {plural(outline.sources.length, "source")}
                {outline.unfiled > 0 && `; ${fmt(outline.unfiled)} in no area yet`}.
              </Sticky>
            ),
          },
          // Its width is time, so it takes the whole bottom row.
          {
            key: "sources",
            sticky: false,
            span: 99,
            node: (
              <SourcesBoard
                sources={outline.sources}
                picked={picked}
                cols={phone ? 3 : Math.max(4, most * 2)}
                onOpen={onOpen}
              />
            ),
          },
        ]
      : []),
  ];

  const head = useHeight(phone ? 18 : 26);
  const m = useMasonry(
    items.map((i) => i.key),
    s,
    {
      top: head.h,
      spans: items.map((i) => i.span ?? 1),
      cols: { min: Math.min(most, 2), max: most },
    },
  );
  useWorld(m.packed.W, m.packed.H, READABLE / s.colW);

  // A connector stays clear of the sticky pinned under its board.
  const boxes = new Map<string, Rect & { col: number }>();

  for (const it of items) {
    const r = m.at.get(it.key);

    if (r) boxes.set(it.key, { ...r, h: r.h - (it.sticky ? 96 : 0) });
  }

  const cons = phone || !m.ready ? [] : connectors(pairs, boxes);

  return (
    <div
      className="kbb-canvas-board"
      style={{ height: m.packed.H, visibility: m.ready && head.h ? undefined : "hidden" }}
    >
      <header
        ref={head.ref}
        className="kbb-top-head"
        style={{ left: s.margin, top: s.margin, width: phone ? s.colW : 2 * s.colW + s.colGap }}
      >
        <h2 id="kbb-title" tabIndex={-1} data-board-title className="kbb-hand">
          {top ? title : view.group}
        </h2>
        <p>
          {top
            ? `What we know, in ${plural(view.areas.length, "area")} and ${plural(outline.concepts.length, "concept")}${days.length ? `, as of ${shortDate(days[days.length - 1], now)}` : ""}`
            : `${plural(view.areas.length, "area")} folded together`}
        </p>
      </header>
      <svg className="kbb-ink" width={m.packed.W} height={m.packed.H} aria-hidden="true">
        {cons.map((c) => (
          <g key={`${c.a}|${c.b}`}>
            <path
              d={`M${c.x1 + 8} ${c.y1}C${c.x1 + 40} ${c.y1 - 16} ${c.x2 - 40} ${c.y2 - 16} ${c.x2 - 8} ${c.y2}`}
            />
            <circle cx={c.x1 + 8} cy={c.y1} r={4.5} />
            <circle cx={c.x2 - 8} cy={c.y2} r={4.5} />
          </g>
        ))}
      </svg>
      {items.map((it) => {
        const r = m.at.get(it.key)!;

        return (
          <div
            key={it.key}
            ref={m.ref(it.key)}
            className="kbb-unit"
            style={{ left: r.x, top: r.y, width: r.w }}
          >
            {it.node}
          </div>
        );
      })}
      {cons.map((c) => {
        const [one, two] = relationLabel(c.shared, dots ? sharedKinds(dots, c.a, c.b) : null);

        return (
          <div
            key={`${c.a}|${c.b}`}
            className="kbb-link"
            style={{ left: (c.x1 + c.x2) / 2, top: c.y1 - 8, maxWidth: s.colGap - 4 }}
            title={`${areas.get(c.a)?.title} and ${areas.get(c.b)?.title} share ${plural(c.shared, "claim")}`}
          >
            {one}
            {two && <small>{two}</small>}
          </div>
        );
      })}
    </div>
  );
}

/** The area it shares the most claims with, as a way across. */
function MostShared({
  area,
  areas,
  onOpen,
}: {
  area: AreaVM;
  areas: Map<string, AreaVM>;
  onOpen: OpenSteps;
}) {
  const best = area.related.find((r) => r.shared > 0 && areas.has(r.id));

  if (!best) return null;
  const to = step.area(best.id);

  return (
    <button
      type="button"
      className="kbb-best"
      data-step={to}
      title={`Open ${areas.get(best.id)!.title}`}
      onClick={(e) => {
        e.stopPropagation();
        onOpen([to], e.currentTarget);
      }}
    >
      Shares the most with <b>{areas.get(best.id)!.title}</b> · {fmt(best.shared)}
    </button>
  );
}

function AreaBoard({
  area,
  areas,
  tilt,
  slots,
  picked,
  outline,
  onOpen,
}: {
  area: AreaVM;
  areas: Map<string, AreaVM>;
  tilt: number;
  slots: ReturnType<typeof areaSlots>;
  picked: string;
  outline: VaultOutline;
  onOpen: OpenSteps;
}) {
  const product = outline.product;
  const s = area.stats;
  const here = step.area(area.id);

  return (
    <>
      <article
        className="kbb-b"
        data-kind="area"
        data-step={here}
        {...areaCite(area, { product })}
        onClick={(e) => {
          if (e.target instanceof Element && e.target.closest("[data-pick], button")) return;
          onOpen([here], e.currentTarget);
        }}
      >
        <header className="kbb-b-head">
          <button
            type="button"
            className="kbb-b-title"
            aria-label={`Open ${area.title}`}
            onClick={(e) => {
              e.stopPropagation();
              onOpen([here], e.currentTarget.closest("article")!);
            }}
          >
            {area.title}
          </button>
          <p className="kbb-b-sub">{firstSentence(area.summary) ?? "No summary yet."}</p>
        </header>
        {slots.length > 0 && (
          <div className="kbb-portal">
            {slots.map((slot) => (
              <SubBoard
                key={slot.key}
                slot={slot}
                size="s"
                picked={picked}
                cite={slotCite(slot, { outline, owner: area.id })}
                onOpen={
                  slot.id
                    ? (el) =>
                        onOpen(
                          [
                            here,
                            slot.kind === "child" ? step.area(slot.id!) : step.concept(slot.id!),
                          ],
                          el,
                        )
                    : null
                }
              />
            ))}
          </div>
        )}
        <footer className="kbb-b-foot">
          <KindBar byKind={s.byKind} />
          <span className="kbb-stats">
            <span>{plural(s.members, "claim")}</span>
            {s.openRisks > 0 && (
              <span className="kbb-risk">{plural(s.openRisks, "open risk")}</span>
            )}
            {s.decisions > 0 && <span>{plural(s.decisions, "decision")}</span>}
            <Badge area={area} />
          </span>
          <MostShared area={area} areas={areas} onOpen={onOpen} />
        </footer>
      </article>
      {area.findings.length > 0 && (
        <Sticky
          area={area.id}
          finding={area.findings[0]}
          index={0}
          more={area.findings.length - 1}
          tilt={tilt}
          picked={picked}
        />
      )}
    </>
  );
}

/** A phone's area card: title, a folded summary, stats, and its findings and risks to read. */
function PhoneArea({
  area,
  dots,
  picked,
  product,
  onOpen,
}: {
  area: AreaVM;
  dots: ClaimDotVM[] | null;
  picked: string;
  product: string;
  onOpen: OpenSteps;
}) {
  const [more, setMore] = useState(false);
  const s = area.stats;
  const here = step.area(area.id);
  const risks = dots
    ? byKindThenDate(dots.filter((d) => d.kind === "risk" && d.areaIds.includes(area.id))).slice(
        0,
        2,
      )
    : [];

  return (
    <article
      className="kbb-b kbb-pa"
      data-kind="area"
      data-step={here}
      {...areaCite(area, { product })}
      onClick={(e) => {
        if (e.target instanceof Element && e.target.closest("[data-pick], button")) return;
        onOpen([here], e.currentTarget);
      }}
    >
      <header className="kbb-b-head">
        <h3 className="kbb-b-title">{area.title}</h3>
        <p className="kbb-pa-sum" data-clamp={!more || undefined}>
          {area.summary ?? "No summary yet."}
        </p>
        {area.summary && (
          <button type="button" className="kbb-toggle" onClick={() => setMore(!more)}>
            {more ? "Less" : "More"}
          </button>
        )}
      </header>
      <KindBar byKind={s.byKind} />
      <span className="kbb-stats">
        <span>{plural(s.members, "claim")}</span>
        {s.openRisks > 0 && <span className="kbb-risk">{plural(s.openRisks, "open risk")}</span>}
        {s.decisions > 0 && <span>{plural(s.decisions, "decision")}</span>}
      </span>
      {(area.findings.length > 0 || risks.length > 0) && (
        <ul className="kbb-pa-rows">
          {area.findings.slice(0, 2).map((f, i) => {
            const key = `findings:${area.id}:${i}`;

            return (
              <li
                key={key}
                data-pick={key}
                data-tone="finding"
                data-on={picked === key || undefined}
                {...findingCite(area.id, f, i)}
              >
                <small>Finding</small>
                {stickyText(f.text)}
              </li>
            );
          })}
          {risks.map((d) => {
            const key = `claim:${d.path}`;

            return (
              <li
                key={key}
                data-pick={key}
                data-g="risks"
                data-on={picked === key || undefined}
                {...claimCite(d)}
              >
                <small>Risk</small>
                {d.title}
              </li>
            );
          })}
        </ul>
      )}
      <span className="kbb-pa-open" aria-hidden="true">
        Open {area.title} ›
      </span>
    </article>
  );
}

/** How many of a group's claims the ledger names; the rest open as a list. */
const LEDGER_ROWS = 3;

/** Decisions beside open questions, each under the top-level areas that hold them, so the counts
 * match the area boards'. */
function LedgerBoard({
  outline,
  dots,
  picked,
  onOpen,
}: {
  outline: VaultOutline;
  dots: ClaimDotVM[] | null;
  picked: string;
  onOpen: OpenSteps;
}) {
  const here = step.ledger();
  const pick = usePick();
  const said = new Map(outline.sources.map((x) => [x.id, x.date ?? ""]));
  const when = (d: ClaimDotVM) => (d.sourceId && said.get(d.sourceId)) || d.createdAt || "";
  const decided = dots ? ledger(dots, ["decision"], outline) : null;
  const open = dots ? ledger(dots, ["question"], outline) : null;
  const nd = dots
    ? dots.filter((d) => d.kind === "decision").length
    : (outline.byKind.decision ?? 0);
  const nq = dots
    ? dots.filter((d) => d.kind === "question").length
    : (outline.byKind.question ?? 0);
  const tops = outline.areas.filter((a) => !a.parentId);

  const group = (g: LedgerGroup, label: string) => {
    const newest = [...g.dots].sort((a, b) => (when(a) < when(b) ? 1 : when(a) > when(b) ? -1 : 0));

    return (
      <div key={g.key} className="kbb-lg">
        <span className="kbb-lg-title">
          {g.title} <span className="kbb-sub-n">{fmt(g.dots.length)}</span>
        </span>
        <ul className="kbb-lg-rows">
          {newest.slice(0, LEDGER_ROWS).map((d) => {
            const key = `claim:${d.path}`;

            return (
              <li
                key={d.path}
                data-pick={key}
                data-g={groupOf(d.kind)}
                data-on={picked === key || undefined}
                title={d.title}
                {...claimCite(d)}
              >
                {d.title}
              </li>
            );
          })}
        </ul>
        {g.dots.length > LEDGER_ROWS && (
          <button
            type="button"
            className="kbb-lg-more"
            onClick={() =>
              pick({
                type: "list",
                title: `${label}: ${g.title}`,
                caption: plural(g.dots.length, label === "Decided" ? "decision" : "open question"),
                paths: newest.map((d) => d.path),
              })
            }
          >
            {fmt(g.dots.length - LEDGER_ROWS)} more
          </button>
        )}
      </div>
    );
  };

  const half = (
    label: string,
    groups: LedgerGroup[] | null,
    count: (a: AreaVM) => number,
    tone: string,
  ) => (
    <div className="kbb-half">
      <h4>{label}</h4>
      {groups
        ? groups.map((g) => group(g, label))
        : tops
            .filter((a) => count(a) > 0)
            .sort((a, b) => count(b) - count(a))
            .map((a) => (
              <div key={a.id} className="kbb-lg">
                <span className="kbb-lg-title">{a.title}</span>
                <span
                  className="kbb-count-bar"
                  data-g={tone}
                  style={{ inlineSize: `${Math.min(100, 8 + count(a))}%` }}
                >
                  {fmt(count(a))}
                </span>
              </div>
            ))}
    </div>
  );

  return (
    <article
      className="kbb-b"
      data-kind="ledger"
      data-step={here}
      onClick={(e) => {
        if (e.target instanceof Element && e.target.closest("[data-pick], button")) return;
        onOpen([here], e.currentTarget);
      }}
    >
      <header className="kbb-b-head">
        <button
          type="button"
          className="kbb-b-title"
          aria-label="Open What’s decided, what’s still open"
          onClick={(e) => {
            e.stopPropagation();
            onOpen([here], e.currentTarget.closest("article")!);
          }}
        >
          What&rsquo;s decided, what&rsquo;s still open
        </button>
        <p className="kbb-b-sub">
          {plural(nd, "decision")} and {plural(nq, "open question")}, under each area that holds
          them
        </p>
      </header>
      <div className="kbb-portal kbb-ledger">
        {half("Decided", decided, (a) => a.stats.decisions, "intent")}
        {half("Still open", open, (a) => a.stats.byKind.question ?? 0, "risks")}
      </div>
    </article>
  );
}

const SHAPES: Record<string, string> = {
  meeting: "talk",
  "raw-transcript": "talk",
  transcript: "talk",
  call: "talk",
  interview: "talk",
};

/** Sources in time columns, each a card naming the claims it gave. */
function SourcesBoard({
  sources,
  picked,
  cols,
  onOpen,
}: {
  sources: SourceVM[];
  picked: string;
  cols: number;
  onOpen: OpenSteps;
}) {
  const here = step.sources();
  const bins = sourceBins(sources, cols);
  const claims = sources.reduce((n, x) => n + x.claims, 0);
  const days = sources.flatMap((x) => (x.date ? [x.date.slice(0, 10)] : [])).sort();
  const now = new Date();

  return (
    <article
      className="kbb-b"
      data-kind="sources"
      data-step={here}
      onClick={(e) => {
        if (e.target instanceof Element && e.target.closest("[data-pick], button")) return;
        onOpen([here], e.currentTarget);
      }}
    >
      <header className="kbb-b-head">
        <button
          type="button"
          className="kbb-b-title"
          aria-label="Open Where it came from"
          onClick={(e) => {
            e.stopPropagation();
            onOpen([here], e.currentTarget.closest("article")!);
          }}
        >
          Where it came from
        </button>
        <p className="kbb-b-sub">
          {plural(sources.length, "source")} gave {plural(claims, "claim")}
          {days.length > 1 &&
            days[0] !== days[days.length - 1] &&
            `, ${shortDate(days[0], now)} to ${shortDate(days[days.length - 1], now)}`}
        </p>
      </header>
      {bins.length ? (
        <div className="kbb-portal kbb-srcs" style={{ "--n": bins.length } as CSSProperties}>
          {bins.map((b) => {
            // Sources that gave nothing yet are counted, not drawn, so the board stays about claims.
            const gave = b.sources.filter((x) => x.claims > 0);
            const quiet = b.sources.length - gave.length;

            return (
              <div key={b.key} className="kbb-src-col">
                <span className="kbb-src-label">{b.label}</span>
                <span className="kbb-src-stack">
                  {gave.map((x) => {
                    const key = `source:${x.id}`;

                    return (
                      <i
                        key={x.id}
                        data-pick={key}
                        data-on={picked === key || undefined}
                        data-shape={SHAPES[x.kind ?? ""] ?? "doc"}
                        title={`${x.title}${x.date ? `, ${x.date}` : ""}: ${plural(x.claims, "claim")}`}
                        {...sourceCite(x)}
                      >
                        <b>{x.title}</b>
                        <small>{plural(x.claims, "claim")}</small>
                      </i>
                    );
                  })}
                </span>
                {quiet > 0 && (
                  <span className="kbb-src-quiet">
                    {gave.length ? "and " : ""}
                    {plural(quiet, "source")} with no claims yet
                  </span>
                )}
              </div>
            );
          })}
        </div>
      ) : (
        <p className="kbb-none">No sources yet</p>
      )}
    </article>
  );
}
