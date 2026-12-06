// An area's board on the canvas: its summary and live facts up top, a board per child area and
// concept with every claim as a chip, the typed lenses as pinned boards, its findings as
// stickies, and the areas it shares claims with.
import type { ReactNode } from "react";
import type { AreaVM, ClaimDotVM, VaultOutline } from "../vault/model.ts";
import { GroupCard } from "./cards.tsx";
import { PHONE, useFrame, useHeight, useMasonry, useWorld } from "./canvas.tsx";
import { areaSlots, relationLabel, sharedKinds } from "./layout.ts";
import { AreaFacts, KindLens, RiskMatrixLens, TimelineLens } from "./lenses.tsx";
import { Sticky, SubBoard } from "./marks.tsx";
import { cardLayout, plural, step, type CardsView } from "./model.ts";
import { spacingFor, type OpenSteps } from "./top.tsx";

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
  const s = spacingFor(frame.w, 400);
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

  // Wider boards first, so the narrow ones fill in around them.
  const bySpan = slots
    .map((slot) => ({ slot, span: phone ? 1 : slot.total > 220 ? 3 : slot.total > 70 ? 2 : 1 }))
    .sort((a, b) => b.span - a.span);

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
        <SubBoard slot={slot} size="m" picked={picked} onOpen={open ?? null} />,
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
    board("risk", "lens", <RiskMatrixLens area={area} product={product} />),
    board("time", "lens", <TimelineLens area={area} product={product} />),
    board("kinds", "lens", <KindLens area={area} />),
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
                        className="kbb-hand"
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
  const widest = Math.max(2, ...spans);
  const m = useMasonry(
    items.map((i) => i.key),
    s,
    { top: headH.h, spans, cols: phone ? { min: 1, max: 1 } : { min: widest, max: widest + 2 } },
  );
  useWorld(m.packed.W, m.packed.H);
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
          <AreaFacts area={area} />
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
