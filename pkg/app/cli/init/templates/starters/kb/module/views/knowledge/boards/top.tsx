// The top board: one big board per top-level area, each a miniature of its child areas and
// concepts with their claims; labelled connectors between areas that share claims; stickies with
// the areas' findings; and boards for where the claims came from and what is decided or open.
import type { ReactNode } from "react";
import type { AreaVM, ClaimDotVM, SourceVM, VaultOutline } from "../vault/model.ts";
import { Badge, KindBar } from "./cards.tsx";
import { PHONE, useFrame, useHeight, useMasonry, useWorld } from "./canvas.tsx";
import {
  areaSlots,
  connectors,
  firstSentence,
  ledger,
  links,
  relationLabel,
  sharedKinds,
  sourceBins,
  type Rect,
  type Spacing,
} from "./layout.ts";
import { Chips, Sticky, SubBoard } from "./marks.tsx";
import { cardLayout, plural, shortDate, step, type CardsView } from "./model.ts";

/** Opens the board `steps` further in; `el` is where the zoom starts. */
export type OpenSteps = (steps: string[], el: HTMLElement) => void;

const fmt = (n: number) => n.toLocaleString("en-US");

/** Past this many claims a sub-board takes the inset's whole width, so no column runs long. */
const WIDE = 64;

export function spacingFor(w: number, wide = 420): Spacing {
  return w < PHONE
    ? { colW: Math.max(280, w - 24), colGap: 0, rowGap: 30, margin: 12 }
    : { colW: wide, colGap: 116, rowGap: 40, margin: 34 };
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
  const areas = new Map(outline.areas.map((a) => [a.id, a]));
  const concepts = new Map(outline.concepts.map((c) => [c.id, c]));
  const layout = cardLayout(view);
  const top = !view.group;

  const items: { key: string; sticky: boolean; span?: number; node: ReactNode }[] = [
    ...layout.areas.items.map((a, i) => ({
      key: a.id,
      sticky: a.findings.length > 0,
      node: (
        <AreaBoard
          area={a}
          tilt={i}
          slots={areaSlots(a, areas, concepts, dots)}
          picked={picked}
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
            node: <LedgerBoard outline={outline} dots={dots} picked={picked} />,
          },
          {
            key: "sources",
            sticky: false,
            span: phone ? 1 : 2,
            node: <SourcesBoard sources={outline.sources} picked={picked} phone={phone} />,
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
      cols: phone ? { min: 1, max: 1 } : { min: 2, max: 6 },
    },
  );
  useWorld(m.packed.W, m.packed.H);

  // A connector stays clear of the sticky pinned under its board.
  const boxes = new Map<string, Rect & { col: number }>();

  for (const it of items) {
    const r = m.at.get(it.key);

    if (r) boxes.set(it.key, { ...r, h: r.h - (it.sticky ? 96 : 0) });
  }

  const cons = phone || !m.ready ? [] : connectors(links(layout.areas.items), boxes);
  const latest = outline.sources.reduce((d, x) => (x.date && x.date > d ? x.date : d), "");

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
            ? `what we know, in ${plural(view.areas.length, "area")} and ${plural(outline.concepts.length, "concept")}${latest ? `, as of ${shortDate(latest, new Date())}` : ""}`
            : `${plural(view.areas.length, "area")} folded together`}
        </p>
      </header>
      <svg className="kbb-ink" width={m.packed.W} height={m.packed.H} aria-hidden="true">
        {cons.map((c) => (
          <g key={`${c.a}|${c.b}`}>
            <path
              d={`M${c.x1 + 8} ${c.y1}C${c.x1 + 50} ${c.y1 - 18} ${c.x2 - 50} ${c.y2 - 18} ${c.x2 - 8} ${c.y2}`}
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
            style={{ left: (c.x1 + c.x2) / 2, top: c.y1 - 8, maxWidth: s.colGap - 6 }}
            title={`${areas.get(c.a)?.title} and ${areas.get(c.b)?.title} ${one}`}
          >
            {one}
            {two && <small>{two}</small>}
          </div>
        );
      })}
    </div>
  );
}

function AreaBoard({
  area,
  tilt,
  slots,
  picked,
  onOpen,
}: {
  area: AreaVM;
  tilt: number;
  slots: ReturnType<typeof areaSlots>;
  picked: string;
  onOpen: OpenSteps;
}) {
  const s = area.stats;
  const here = step.area(area.id);

  return (
    <>
      <article
        className="kbb-b"
        data-kind="area"
        data-step={here}
        onClick={(e) => {
          if (e.target instanceof Element && e.target.closest("[data-pick]")) return;
          onOpen([here], e.currentTarget);
        }}
      >
        <header className="kbb-b-head">
          <button type="button" className="kbb-b-title" aria-label={`Open ${area.title}`}>
            {area.title}
          </button>
          <p className="kbb-b-sub">{firstSentence(area.summary) ?? "No summary yet."}</p>
        </header>
        {slots.length > 0 && (
          <div className="kbb-portal">
            {[...slots.filter((x) => x.total <= WIDE), ...slots.filter((x) => x.total > WIDE)].map(
              (slot) => (
                <SubBoard
                  key={slot.key}
                  slot={slot}
                  size="s"
                  picked={picked}
                  wide={slot.total > WIDE && slots.length > 1}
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
              ),
            )}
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

/** Decisions beside open questions, each grouped by the top-level area it lives in. */
function LedgerBoard({
  outline,
  dots,
  picked,
}: {
  outline: VaultOutline;
  dots: ClaimDotVM[] | null;
  picked: string;
}) {
  const decided = dots ? ledger(dots, ["decision"], outline) : null;
  const open = dots ? ledger(dots, ["question"], outline) : null;
  const nd = decided
    ? decided.reduce((n, g) => n + g.dots.length, 0)
    : (outline.byKind.decision ?? 0);
  const nq = open ? open.reduce((n, g) => n + g.dots.length, 0) : (outline.byKind.question ?? 0);
  const tops = outline.areas.filter((a) => !a.parentId);

  const half = (
    label: string,
    groups: typeof decided,
    count: (a: AreaVM) => number,
    tone: string,
  ) => (
    <div className="kbb-half">
      <h4 className="kbb-hand">{label}</h4>
      {groups
        ? groups.map((g) => (
            <div key={g.key} className="kbb-lg">
              <span className="kbb-lg-title">
                {g.title} <span className="kbb-sub-n">{g.dots.length}</span>
              </span>
              <Chips dots={g.dots} size="s" picked={picked} />
            </div>
          ))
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
    <article className="kbb-b" data-kind="ledger">
      <header className="kbb-b-head">
        <h3 className="kbb-b-title">What&rsquo;s decided, what&rsquo;s still open</h3>
        <p className="kbb-b-sub">
          {plural(nd, "decision")} and {plural(nq, "open question")}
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

/** Sources in time columns, each a card sized by the claims it gave. */
function SourcesBoard({
  sources,
  picked,
  phone,
}: {
  sources: SourceVM[];
  picked: string;
  phone: boolean;
}) {
  const bins = sourceBins(sources, phone ? 5 : 10);
  const claims = sources.reduce((n, x) => n + x.claims, 0);
  const dated = bins.filter((b) => b.key !== "undated");

  return (
    <article className="kbb-b" data-kind="sources">
      <header className="kbb-b-head">
        <h3 className="kbb-b-title">Where it came from</h3>
        <p className="kbb-b-sub">
          {plural(sources.length, "source")} gave {plural(claims, "claim")}
          {dated.length > 1 && `, ${dated[0].label} to ${dated[dated.length - 1].label}`}
        </p>
      </header>
      {bins.length ? (
        <div
          className="kbb-portal kbb-srcs"
          style={{ gridTemplateColumns: `repeat(${bins.length}, minmax(0, 1fr))` }}
        >
          {bins.map((b) => (
            <div key={b.key} className="kbb-src-col">
              <span className="kbb-src-label">{b.label}</span>
              <span className="kbb-src-stack">
                {b.sources.map((x) => {
                  const key = `source:${x.id}`;

                  return (
                    <i
                      key={x.id}
                      data-pick={key}
                      data-on={picked === key || undefined}
                      data-shape={SHAPES[x.kind ?? ""] ?? "doc"}
                      style={{
                        blockSize: Math.round(12 + Math.min(22, Math.sqrt(x.claims) * 2.6)),
                      }}
                      title={`${x.title}${x.date ? `, ${x.date}` : ""}: ${plural(x.claims, "claim")}`}
                    >
                      <b>{x.title}</b>
                    </i>
                  );
                })}
              </span>
            </div>
          ))}
        </div>
      ) : (
        <p className="kbb-none">No sources yet</p>
      )}
    </article>
  );
}
