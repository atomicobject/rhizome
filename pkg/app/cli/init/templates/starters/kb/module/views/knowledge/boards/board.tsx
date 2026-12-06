// The Boards screen: a breadcrumb, the board at the current path, and the zoom between boards.
// Esc or a breadcrumb steps back out.
import { useEffect, useMemo, useRef, type ReactNode } from "react";
import { NoteLink } from "@rhizome/kit";
import type { VaultOutline } from "../vault/model.ts";
import { AreaCard, ClaimPager, ConceptCard, GroupCard, type Open } from "./cards.tsx";
import { AreaFacts, Findings, KindLens, RiskMatrixLens, TimelineLens } from "./lenses.tsx";
import {
  cardLayout,
  claimKinds,
  joinPath,
  kindLabel,
  plural,
  resolveBoard,
  splitPath,
  step,
  type Board,
  type CardsView,
} from "./model.ts";
import { useZoomLanding, zoomTo } from "./zoom.ts";
import "./style.css";

export function BoardScreen({ outline, path }: { outline: VaultOutline; path: string }) {
  const board = useMemo(() => resolveBoard(outline, path), [outline, path]);
  const root = useRef<HTMLElement>(null);
  const steps = splitPath(board.path);
  useZoomLanding(board.path, root);

  const open: Open = (s, card) => zoomTo(joinPath([...steps, s]), "in", card, s);
  const back = (i: number) => zoomTo(board.crumbs[i].path, "out", root.current, steps[i]);

  const depth = board.crumbs.length;
  useEffect(() => {
    if (depth < 2) return;

    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented) return;

      if (
        e.target instanceof Element &&
        e.target.closest("input, textarea, select, [contenteditable]")
      )
        return;
      e.preventDefault();
      back(depth - 2);
    };

    window.addEventListener("keydown", onKey);

    return () => window.removeEventListener("keydown", onKey);
  });

  return (
    <>
      {depth > 1 && <Crumbs board={board} onBack={back} />}
      <section ref={root} className="kbb-board" aria-labelledby="kbb-title">
        <Contents board={board} outline={outline} onOpen={open} />
      </section>
    </>
  );
}

function Crumbs({ board, onBack }: { board: Board; onBack: (i: number) => void }) {
  const last = board.crumbs.length - 1;

  return (
    <nav className="kbb-crumbs" aria-label="Board path">
      <ol>
        {board.crumbs.map((c, i) => (
          <li key={c.path}>
            {i < last ? (
              <button type="button" onClick={() => onBack(i)}>
                {c.label}
              </button>
            ) : (
              <span aria-current="page">{c.label}</span>
            )}
          </li>
        ))}
      </ol>
      <span className="kbb-hint">Esc steps out</span>
    </nav>
  );
}

function Head({ title, note, children }: { title: string; note?: string; children?: ReactNode }) {
  return (
    <header className="kbb-head">
      <h2 id="kbb-title" tabIndex={-1} data-board-title>
        {title}
      </h2>
      {note && (
        <NoteLink path={note} className="kbb-open">
          Open note
        </NoteLink>
      )}
      {children && <p className="kbb-caption">{children}</p>}
    </header>
  );
}

function Contents({
  board,
  outline,
  onOpen,
}: {
  board: Board;
  outline: VaultOutline;
  onOpen: Open;
}) {
  const v = board.view;
  const product = outline.product;

  if (v.kind === "claims") {
    const scope = { conceptId: v.concept.id, kind: v.claimKind };

    return (
      <>
        <Head title={`${kindLabel(v.claimKind)} claims`}>
          {plural(v.count, "claim")} in {v.concept.title}
        </Head>
        <ClaimPager key={board.path} scope={product ? { ...scope, product } : scope} />
      </>
    );
  }

  if (v.kind === "concept") {
    const c = v.concept;
    const kinds = claimKinds(c);
    const areas = outline.areas.filter((a) => c.areaIds.includes(a.id)).map((a) => a.title);

    return (
      <>
        <Head title={c.title} note={c.id}>
          {plural(c.members, "claim")}
          {areas.length > 0 && ` · in ${areas.join(", ")}`}
        </Head>
        {c.headline && <p className="kbb-lede">{c.headline}</p>}
        {kinds ? (
          <div className="kbb-grid">
            {kinds.map((k) => (
              <GroupCard
                key={k.kind}
                label={kindLabel(k.kind)}
                count={plural(k.count, "claim")}
                preview={[]}
                step={step.kind(k.kind)}
                onOpen={onOpen}
              />
            ))}
          </div>
        ) : (
          <ClaimPager
            key={board.path}
            scope={product ? { conceptId: c.id, product } : { conceptId: c.id }}
          />
        )}
      </>
    );
  }

  if (v.group) {
    const n = v.areas.length + v.concepts.length;

    return (
      <>
        <Head title={v.group}>
          {plural(n, v.areas.length ? "area" : "concept")} folded from{" "}
          {v.area?.title ?? "the top board"}
        </Head>
        <Cards view={v} onOpen={onOpen} />
      </>
    );
  }

  if (!v.area)
    return (
      <>
        <Head title="Areas">
          {plural(v.areas.length, "top-level area")} over {plural(outline.total, "claim")}
          {outline.unfiled > 0 && `; ${plural(outline.unfiled, "claim")} in no area yet`}
        </Head>
        <Cards view={v} onOpen={onOpen} />
      </>
    );
  const area = v.area;

  return (
    <>
      <Head title={area.title} note={area.id} />
      <AreaFacts area={area} />
      <Findings area={area} />
      <Cards view={v} onOpen={onOpen} />
      <div className="kbb-lenses">
        <RiskMatrixLens area={area} product={product} />
        <TimelineLens area={area} product={product} />
        <KindLens area={area} />
      </div>
    </>
  );
}

function Cards({ view, onOpen }: { view: CardsView; onOpen: Open }) {
  const layout = cardLayout(view);

  const areas = [
    ...layout.areas.items.map((a) => (
      <AreaCard key={a.id} area={a} step={step.area(a.id)} onOpen={onOpen} />
    )),
    ...layout.areas.groups.map((g) => (
      <GroupCard
        key={g.key}
        label={g.label}
        count={plural(g.items.length, "area")}
        preview={g.items.map((a) => a.title)}
        step={step.group("areas", g.key)}
        onOpen={onOpen}
      />
    )),
  ];

  const concepts = [
    ...layout.concepts.items.map((c) => (
      <ConceptCard key={c.id} concept={c} step={step.concept(c.id)} onOpen={onOpen} />
    )),
    ...layout.concepts.groups.map((g) => (
      <GroupCard
        key={g.key}
        label={g.label}
        count={plural(g.items.length, "concept")}
        preview={g.items.map((c) => c.title)}
        step={step.group("concepts", g.key)}
        onOpen={onOpen}
      />
    )),
  ];

  if (!areas.length && !concepts.length)
    return <p className="kbb-quiet">No child areas or concepts are linked to this area yet.</p>;
  const both = areas.length > 0 && concepts.length > 0;

  return (
    <>
      {areas.length > 0 && (
        <div>
          {both && <h3 className="kbb-subhead">Sub-areas</h3>}
          <div className="kbb-grid">{areas}</div>
        </div>
      )}
      {concepts.length > 0 && (
        <div>
          {both && <h3 className="kbb-subhead">Concepts</h3>}
          <div className="kbb-grid">{concepts}</div>
        </div>
      )}
    </>
  );
}
