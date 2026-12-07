// An area's board on the canvas: its summary and live facts up top, a board per child area,
// concept and domain tag with its most telling claims as readable cards, the typed lenses that
// have something to show, its findings as stickies, and the areas it shares claims with.
import type { ReactNode } from "react";
import type { AreaVM, ClaimDotVM, VaultOutline } from "../vault/model.ts";
import { GroupCard } from "./cards.tsx";
import { PHONE, READABLE, useFrame, useHeight, useMasonry, useWorld } from "./canvas.tsx";
import {
  areaSlots,
  informative,
  readableCols,
  relationLabel,
  sharedKinds,
  type Spacing,
} from "./layout.ts";
import { AreaFacts, KindLens, RiskMatrixLens, TimelineLens, areaTimeline } from "./lenses.tsx";
import { Sticky, SubBoard } from "./marks.tsx";
import { cardLayout, plural, riskMatrix, step, type CardsView } from "./model.ts";
import { spacingFor, type OpenSteps } from "./top.tsx";

/** Rows of readable cards a sub-board shows before its count tile; two cards a column. */
const CARD_ROWS = 3;

export function AreaCanvas({
  outline,
  view,
  area,
  dots,
  picked,
  onOpen,
  onOpenArea,
}: {
  outline: VaultOutline;
  view: CardsView;
  area: AreaVM;
  dots: ClaimDotVM[] | null;
  picked: string;
  onOpen: OpenSteps;
  onOpenArea: (id: string, el: HTMLElement) => void;
}) {
  const frame = useFrame();
  const phone = frame.w < PHONE;
  const s: Spacing = spacingFor(frame.w, 400, 36);
  const most = phone ? 1 : readableCols(frame.w, s, READABLE, { min: 1, max: 6 });
  const areas = new Map(outline.areas.map((a) => [a.id, a]));
  const concepts = new Map(outline.concepts.map((c) => [c.id, c]));
  const layout = cardLayout(view);
  const shown = new Set([...layout.areas.items, ...layout.concepts.items].map((x) => x.id));
  const slots = areaSlots(area, areas, concepts, dots).filter((x) => !x.id || shown.has(x.id));
  const product = outline.product;

  const board = (
    key: string,
    kind: string,
    node: ReactNode,
    stepKey?: string,
    open?: (el: HTMLElement) => void,
    span = 1,
  ) => ({
    key,
    span,
    node: (
      <article
        className="kbb-b"
        data-kind={kind}
        data-step={stepKey}
        onClick={
          open
            ? (e) => {
                if (e.target instanceof Element && e.target.closest("[data-pick], button, a"))
                  return;
                open(e.currentTarget);
              }
            : undefined
        }
      >
        {node}
      </article>
    ),
  });

  const related = area.related.flatMap((r) => {
    const a = areas.get(r.id);

    return a ? [{ a, shared: r.shared }] : [];
  });

  // Bigger boards span more columns, widest first, so the narrow ones fill in around them.
  const bySpan = slots
    .map((slot) => ({
      slot,
      span: Math.min(most, slot.total > 60 ? 3 : slot.total > 12 ? 2 : 1),
    }))
    .sort((a, b) => b.span - a.span);

  const m0 = riskMatrix(area.stats);
  const timeline = areaTimeline(area, dots, outline.sources);
  const lenses = [
    m0 && informative(m0.cells.flat())
      ? board("risk", "lens", <RiskMatrixLens area={area} product={product} dots={dots} />)
      : null,
    timeline && informative(timeline.bins.map((b) => b.count))
      ? board("time", "lens", <TimelineLens area={area} product={product} t={timeline} />)
      : null,
    informative(Object.values(area.stats.byKind))
      ? board("kinds", "lens", <KindLens area={area} />)
      : null,
  ].flatMap((x) => (x ? [x] : []));

  const items: { key: string; span: number; node: ReactNode }[] = [
    ...bySpan.map(({ slot, span }) => {
      const st = slot.id
        ? slot.kind === "child"
          ? step.area(slot.id)
          : step.concept(slot.id)
        : undefined;
      const open = st ? (el: HTMLElement) => onOpen([st], el) : undefined;

      return board(
        slot.key,
        slot.kind,
        <SubBoard
          slot={slot}
          size="m"
          cards={span * 2 * CARD_ROWS}
          picked={picked}
          onOpen={open ?? null}
        />,
        st,
        open,
        span,
      );
    }),
    ...[...layout.areas.groups, ...layout.concepts.groups].map((g) => ({
      key: g.key,
      span: 1,
      node: (
        <GroupCard
          label={g.label}
          count={plural(
            g.items.length,
            layout.areas.groups.includes(g as never) ? "area" : "concept",
          )}
          preview={g.items.map((x) => x.title)}
          step={step.group(layout.areas.groups.includes(g as never) ? "areas" : "concepts", g.key)}
          onOpen={(st, el) => onOpen([st], el)}
        />
      ),
    })),
    ...lenses,
    ...area.findings.map((f, i) => ({
      key: `finding:${i}`,
      span: 1,
      node: <Sticky area={area.id} finding={f} index={i} tilt={i + 1} picked={picked} />,
    })),
    ...(related.length
      ? [
          board(
            "related",
            "related",
            <>
              <h3 className="kbb-b-title kbb-b-title-s">Shares claims with</h3>
              <ul className="kbb-related">
                {related.map(({ a, shared }) => {
                  const [one, two] = relationLabel(
                    shared,
                    dots ? sharedKinds(dots, area.id, a.id) : null,
                  );

                  return (
                    <li key={a.id}>
                      <button
                        type="button"
                        data-step={step.area(a.id)}
                        onClick={(e) => onOpenArea(a.id, e.currentTarget)}
                      >
                        {a.title}
                      </button>
                      <span>
                        {one}
                        {two && ` · ${two}`}
                      </span>
                    </li>
                  );
                })}
              </ul>
            </>,
          ),
        ]
      : []),
  ];

  const headH = useHeight(28);
  const spans = items.map((i) => i.span);
  const m = useMasonry(
    items.map((i) => i.key),
    s,
    { top: headH.h, spans, cols: { min: Math.min(most, Math.max(...spans)), max: most } },
  );
  useWorld(m.packed.W, m.packed.H, READABLE / s.colW);
  const headW = phone ? s.colW : Math.min(m.packed.W - 2 * s.margin, 2 * s.colW + s.colGap);

  return (
    <div
      className="kbb-canvas-board"
      style={{ height: m.packed.H, visibility: m.ready && headH.h ? undefined : "hidden" }}
    >
      <header
        ref={headH.ref}
        className="kbb-area-head"
        style={{ left: s.margin, top: s.margin, width: headW }}
      >
        <h2 id="kbb-title" tabIndex={-1} data-board-title className="kbb-hand">
          {view.group ?? area.title}
        </h2>
        {view.group ? (
          <p className="kbb-lede">
            {plural(
              view.areas.length + view.concepts.length,
              view.areas.length ? "area" : "concept",
            )}{" "}
            folded from {area.title}
          </p>
        ) : (
          <AreaFacts area={area} clamp={phone} />
        )}
      </header>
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
    </div>
  );
}
