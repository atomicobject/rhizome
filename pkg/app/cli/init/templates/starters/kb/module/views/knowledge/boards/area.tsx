// An area's board on the canvas: its summary and live facts up top, a board per child area,
// concept and domain tag with its most telling claims as readable cards, the typed lenses that
// have something to show, its findings as stickies, and the areas it shares claims with.
import type { ReactNode, RefObject } from "react";
import type { AreaVM, ClaimDotVM, VaultOutline } from "../vault/model.ts";
import { GroupCard } from "./cards.tsx";
import { PHONE, READABLE, useFrame, useHeight, useMasonry, useWorld } from "./canvas.tsx";
import {
  areaSlots,
  informative,
  readableCols,
  relationLabel,
  sharedKinds,
  type Slot,
  type Spacing,
} from "./layout.ts";
import { AreaFacts, KindLens, RiskMatrixLens, TimelineLens, areaTimeline } from "./lenses.tsx";
import { Sticky, SubBoard, slotCite } from "./marks.tsx";
import { areaCite, type CiteProps } from "../lib/cite.ts";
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

  const related = area.related.flatMap((r) => {
    const a = areas.get(r.id);

    return a ? [{ a, shared: r.shared }] : [];
  });

  const m0 = riskMatrix(area.stats);
  const timeline = areaTimeline(area, dots, outline.sources);
  const lenses = [
    m0 && informative(m0.cells.flat())
      ? unit("risk", "lens", <RiskMatrixLens area={area} product={product} dots={dots} />)
      : null,
    timeline && informative(timeline.bins.map((b) => b.count))
      ? unit("time", "lens", <TimelineLens area={area} product={product} t={timeline} />)
      : null,
    informative(Object.values(area.stats.byKind))
      ? unit("kinds", "lens", <KindLens area={area} />)
      : null,
  ].flatMap((x) => (x ? [x] : []));

  const items: Unit[] = [
    ...slotUnits(
      slots,
      most,
      CARD_ROWS,
      picked,
      onOpen,
      (slot) =>
        slot.id ? (slot.kind === "child" ? step.area(slot.id) : step.concept(slot.id)) : null,
      { outline, owner: area.id },
    ),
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
          unit(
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

  return (
    <PaperBoard
      s={s}
      most={most}
      items={items}
      head={(width, ref) => (
        <header
          ref={ref}
          className="kbb-area-head"
          style={{ left: s.margin, top: s.margin, width }}
          {...(view.group ? {} : areaCite(area, { product }))}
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
      )}
    />
  );
}

export type Unit = { key: string; span: number; node: ReactNode };

/** A board on the paper; clicking it (not a pick, button or link inside) opens it. */
export function unit(
  key: string,
  kind: string,
  node: ReactNode,
  stepKey?: string,
  open?: (el: HTMLElement) => void,
  span = 1,
  cite?: CiteProps,
): Unit {
  return {
    key,
    span,
    node: (
      <article
        className="kbb-b"
        data-kind={kind}
        data-step={stepKey}
        {...cite}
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
  };
}

/** One board per slot, its readable claim cards `rows` deep; bigger slots span more columns,
 * widest first, so the narrow ones fill in around them. A slot with a `stepOf` opens as that
 * board; one without lists its claims. */
export function slotUnits(
  slots: Slot[],
  most: number,
  rows: number,
  picked: string,
  onOpen: OpenSteps,
  stepOf: (slot: Slot) => string | null,
  scope: { outline: VaultOutline; owner: string },
): Unit[] {
  return slots
    .map((slot) => ({
      slot,
      span: Math.min(most, slot.total > 60 ? 3 : slot.total > 12 ? 2 : 1),
    }))
    .sort((a, b) => b.span - a.span)
    .map(({ slot, span }) => {
      const st = stepOf(slot);
      const open = st ? (el: HTMLElement) => onOpen([st], el) : undefined;
      const cite = slotCite(slot, scope);

      return unit(
        slot.key,
        slot.kind,
        <SubBoard
          slot={slot}
          size="m"
          cards={span * 2 * rows}
          picked={picked}
          cite={cite}
          onOpen={open ?? null}
        />,
        st ?? undefined,
        open,
        span,
        cite,
      );
    });
}

/** Boards laid out in columns below a heading written on the paper: `head` puts `ref` on it,
 * at the paper's margin, `width` wide. */
export function PaperBoard({
  s,
  most,
  items,
  head,
}: {
  s: Spacing;
  most: number;
  items: Unit[];
  head: (width: number, ref: RefObject<HTMLElement | null>) => ReactNode;
}) {
  const frame = useFrame();
  const headH = useHeight(28);
  const spans = items.map((i) => i.span);
  const m = useMasonry(
    items.map((i) => i.key),
    s,
    { top: headH.h, spans, cols: { min: Math.min(most, Math.max(...spans)), max: most } },
  );
  useWorld(m.packed.W, m.packed.H, READABLE / s.colW);
  const width =
    frame.w < PHONE ? s.colW : Math.min(m.packed.W - 2 * s.margin, 2 * s.colW + s.colGap);

  return (
    <div
      className="kbb-canvas-board"
      style={{ height: m.packed.H, visibility: m.ready && headH.h ? undefined : "hidden" }}
    >
      {head(width, headH.ref)}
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
