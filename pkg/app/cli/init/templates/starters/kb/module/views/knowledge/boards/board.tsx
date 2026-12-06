// The Boards screen: the board at the current path on a pan-and-zoom canvas that fills the pane,
// with the path, a depth gauge, zoom controls and details for whatever the reader picks. Opening
// a board zooms into it; Esc, a crumb or a double-click on bare paper steps back out.
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Minus, Plus, Scan } from "lucide-react";
import { NoteLink } from "@rhizome/kit";
import type { ClaimDotVM, DotScope, VaultOutline } from "../vault/model.ts";
import { useClaimDots } from "../vault/data.ts";
import { AreaCanvas } from "./area.tsx";
import { Canvas, PHONE, useFrame, useMasonry, useWorld, type Zoom } from "./canvas.tsx";
import { ClaimPager, GroupCard } from "./cards.tsx";
import { Detail } from "./detail.tsx";
import { PickProvider, pickKey, pickOf, type Pick } from "./marks.tsx";
import {
  claimKinds,
  joinPath,
  kindLabel,
  plural,
  resolveBoard,
  splitPath,
  step,
  type Board,
} from "./model.ts";
import { TopBoard } from "./top.tsx";
import { useZoomLanding, zoomTo } from "./zoom.ts";
import "./style.css";

export function BoardScreen({
  outline,
  path,
  title,
  cap,
}: {
  outline: VaultOutline;
  path: string;
  title: string;
  cap?: number;
}) {
  const board = useMemo(() => resolveBoard(outline, path), [outline, path]);
  const root = useRef<HTMLElement>(null);
  const steps = splitPath(board.path);
  useZoomLanding(board.path, root);
  const [pick, setPick] = useState<Pick | null>(null);
  useEffect(() => setPick(null), [board.path]);

  const v = board.view;
  const scope: DotScope | null =
    v.kind === "cards" ? (v.area ? { areaId: v.area.id } : "all") : null;
  const dots = useClaimDots(outline, scope, cap);
  const complete = dots.data?.complete ? dots.data.dots : null;
  const byPath = useMemo(() => new Map((complete ?? []).map((d) => [d.path, d])), [complete]);

  const open = (more: string[], el: HTMLElement) =>
    zoomTo(joinPath([...steps, ...more]), "in", el, more[more.length - 1]);
  const openArea = (id: string, el: HTMLElement) => zoomTo(step.area(id), "in", el, step.area(id));
  const back = (i: number) => zoomTo(board.crumbs[i].path, "out", root.current, steps[i]);
  const depth = board.crumbs.length;

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented) return;

      if (
        e.target instanceof Element &&
        e.target.closest("input, textarea, select, [contenteditable]")
      )
        return;

      if (pick) setPick(null);
      else if (depth > 1) back(depth - 2);
      else return;
      e.preventDefault();
    };

    window.addEventListener("keydown", onKey);

    return () => window.removeEventListener("keydown", onKey);
  });

  const picked = pickKey(pick);
  const more = v.kind === "cards" && (v.areas.length > 0 || v.concepts.length > 0);

  return (
    <section ref={root} className="kbb-board" aria-labelledby="kbb-title">
      <Canvas
        resetKey={board.path}
        label={`${board.crumbs[depth - 1].label} board. Drag to pan; scroll, pinch, or press + and − to zoom; 0 fits the board.`}
        onStepOut={depth > 1 ? () => back(depth - 2) : undefined}
        overlay={(zoom) => (
          <>
            <Crumbs board={board} onBack={back} />
            <Gauge board={board} more={more} zoom={zoom} onBack={back} />
            <Hints depth={depth} />
            {pick && <Detail pick={pick} outline={outline} dots={byPath} onPick={setPick} />}
          </>
        )}
      >
        <PickProvider value={setPick}>
          <div
            onClick={(e) => {
              const p = pickOf(e.target);

              if (!p) return;
              e.stopPropagation();
              setPick(pickKey(p) === picked ? null : p);
            }}
          >
            <Contents
              board={board}
              outline={outline}
              title={title}
              dots={complete}
              picked={picked}
              onOpen={open}
              onOpenArea={openArea}
            />
          </div>
        </PickProvider>
      </Canvas>
    </section>
  );
}

function Crumbs({ board, onBack }: { board: Board; onBack: (i: number) => void }) {
  const last = board.crumbs.length - 1;

  return (
    <nav className="kbb-crumbs kbb-hud" aria-label="Board path">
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
    </nav>
  );
}

/** Where the reader is: the boards they are inside, and how far in or out of this one. */
function Gauge({
  board,
  more,
  zoom,
  onBack,
}: {
  board: Board;
  more: boolean;
  zoom: Zoom;
  onBack: (i: number) => void;
}) {
  const frame = useFrame();
  const last = board.crumbs.length - 1;
  const z = zoom.cam ? Math.log2(zoom.cam.k / zoom.k0) : 0;

  // A phone scrolls natively; the path above says where it is.
  if (frame.w < PHONE) return null;
  const at = Math.max(0, Math.min(1, (z + 1) / 4));

  return (
    <aside className="kbb-gauge kbb-hud" aria-label="Depth and zoom">
      <h4>Depth</h4>
      <ol>
        {board.crumbs.map((c, i) => (
          <li key={c.path} data-on={i === last || undefined}>
            <i />
            {i < last ? (
              <button type="button" onClick={() => onBack(i)}>
                {c.label}
              </button>
            ) : (
              <span>{c.label}</span>
            )}
          </li>
        ))}
        {more && (
          <li data-more>
            <i />
            <span>boards inside</span>
          </li>
        )}
      </ol>
      <div className="kbb-zoom">
        <button type="button" aria-label="Zoom out" onClick={() => zoom.zoomBy(1 / 1.4)}>
          <Minus size={14} aria-hidden="true" />
        </button>
        <span className="kbb-zoombar" aria-hidden="true">
          <b style={{ left: `${at * 100}%` }} />
        </span>
        <button type="button" aria-label="Zoom in" onClick={() => zoom.zoomBy(1.4)}>
          <Plus size={14} aria-hidden="true" />
        </button>
        <button
          type="button"
          aria-label="Fit the board"
          title="Fit the board (0)"
          onClick={zoom.fit}
        >
          <Scan size={14} aria-hidden="true" />
        </button>
      </div>
      <small>{z < -0.4 ? "stepping out" : z > 0.5 ? "leaning in" : `level ${last + 1}`}</small>
    </aside>
  );
}

/** How to move around; a phone scrolls natively and needs none. */
function Hints({ depth }: { depth: number }) {
  const frame = useFrame();

  if (frame.w < PHONE) return null;

  return (
    <p className="kbb-hints kbb-hud">
      <b>Scroll</b> to zoom · <b>drag</b> to pan · <b>click</b> a board to open it, a claim for
      details
      {depth > 1 && (
        <>
          {" "}
          · <b>Esc</b> or <b>double-click</b> paper to step out
        </>
      )}{" "}
      · <b>0</b> to fit
    </p>
  );
}

function Contents({
  board,
  outline,
  title,
  dots,
  picked,
  onOpen,
  onOpenArea,
}: {
  board: Board;
  outline: VaultOutline;
  title: string;
  dots: ClaimDotVM[] | null;
  picked: string;
  onOpen: (steps: string[], el: HTMLElement) => void;
  onOpenArea: (id: string, el: HTMLElement) => void;
}) {
  const v = board.view;
  const product = outline.product;

  if (v.kind === "claims") {
    const scope = { conceptId: v.concept.id, kind: v.claimKind };

    return (
      <Sheet>
        <Head title={`${kindLabel(v.claimKind)} claims`}>
          {plural(v.count, "claim")} in {v.concept.title}
        </Head>
        <ClaimPager key={board.path} scope={product ? { ...scope, product } : scope} />
      </Sheet>
    );
  }

  if (v.kind === "concept") {
    const c = v.concept;
    const kinds = claimKinds(c);
    const areas = outline.areas.filter((a) => c.areaIds.includes(a.id)).map((a) => a.title);

    return (
      <Sheet>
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
                onOpen={(s, el) => onOpen([s], el)}
              />
            ))}
          </div>
        ) : (
          <ClaimPager
            key={board.path}
            scope={product ? { conceptId: c.id, product } : { conceptId: c.id }}
          />
        )}
      </Sheet>
    );
  }

  if (v.area)
    return (
      <AreaCanvas
        outline={outline}
        view={v}
        area={v.area}
        dots={dots}
        picked={picked}
        onOpen={onOpen}
        onOpenArea={onOpenArea}
      />
    );

  return (
    <TopBoard
      outline={outline}
      view={v}
      title={title}
      dots={dots}
      picked={picked}
      onOpen={onOpen}
    />
  );
}

function Head({ title, note, children }: { title: string; note?: string; children?: ReactNode }) {
  return (
    <header className="kbb-head">
      <h2 id="kbb-title" tabIndex={-1} data-board-title className="kbb-hand">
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

/** One wide board of flowing content, for a concept and its claims. */
function Sheet({ children }: { children: ReactNode }) {
  const frame = useFrame();
  const phone = frame.w < PHONE;
  const s = {
    colW: phone ? Math.max(280, frame.w - 24) : Math.min(1120, frame.w - 96),
    colGap: 0,
    rowGap: 0,
    margin: phone ? 12 : 48,
  };
  const m = useMasonry(["sheet"], s);
  useWorld(m.packed.W, m.packed.H);
  const r = m.at.get("sheet")!;

  return (
    <div
      className="kbb-canvas-board"
      style={{ height: m.packed.H, visibility: m.ready ? undefined : "hidden" }}
    >
      <div ref={m.ref("sheet")} className="kbb-unit" style={{ left: r.x, top: r.y, width: s.colW }}>
        <article className="kbb-b kbb-sheet">{children}</article>
      </div>
    </div>
  );
}
