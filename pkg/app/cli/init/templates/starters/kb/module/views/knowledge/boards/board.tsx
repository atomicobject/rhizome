// The Boards screen: the board at the current path on a pan-and-zoom canvas that fills the pane,
// with the shared breadcrumb trail, zoom control, hint line and details for whatever the reader
// picks. Opening a board zooms into it; Esc, a crumb or a double-click on bare paper steps out.
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { ZOOM_STEP } from "../lib/camera.ts";
import { CanvasHint, Crumbs, ZoomControl } from "../lib/canvas-chrome.tsx";
import type { ClaimDotVM, DotScope, VaultOutline } from "../vault/model.ts";
import { useClaimDots } from "../vault/data.ts";
import { AreaCanvas } from "./area.tsx";
import { Canvas, PHONE, useFrame, useMasonry, useWorld, type Zoom } from "./canvas.tsx";
import { ClaimPager } from "./cards.tsx";
import { ConceptCanvas } from "./concept.tsx";
import { Detail } from "./detail.tsx";
import { PickProvider, pickKey, pickOf, type Pick } from "./marks.tsx";
import {
  joinPath,
  kindBreakdown,
  kindLabel,
  plural,
  resolveBoard,
  shortDate,
  splitPath,
  step,
  type Board,
} from "./model.ts";
import { LedgerSubBoard, SourcesSubBoard } from "./overview-sub.tsx";
import { TopBoard } from "./top.tsx";
import { useZoomLanding, zoomTo } from "./zoom.ts";
import "./style.css";

/** What the areas are drawn from. */
function totals(outline: VaultOutline) {
  const latest = outline.sources
    .map((s) => s.date?.slice(0, 10) ?? "")
    .sort()
    .at(-1);
  return [
    plural(outline.concepts.length, "topic"),
    plural(outline.total, "claim"),
    plural(outline.sources.length, "source"),
    latest && `Latest source ${shortDate(latest, new Date())}`,
  ]
    .filter(Boolean)
    .join(" · ");
}

export function BoardScreen({
  outline,
  path,
  productTitle,
  cap,
}: {
  outline: VaultOutline;
  path: string;
  productTitle: string;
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
    v.kind === "cards"
      ? v.area
        ? { areaId: v.area.id }
        : "all"
      : v.kind === "concept"
        ? { conceptId: v.concept.id }
        : v.kind === "ledger"
          ? "all"
          : null;
  const dots = useClaimDots(outline, scope, cap);
  const complete = dots.data?.complete ? dots.data.dots : null;
  const byPath = useMemo(() => new Map((complete ?? []).map((d) => [d.path, d])), [complete]);

  const open = (more: string[], el: HTMLElement) =>
    zoomTo(joinPath([...steps, ...more]), "in", el, more[more.length - 1]);
  const openArea = (id: string, el: HTMLElement) => zoomTo(step.area(id), "in", el, step.area(id));
  const back = (i: number) => zoomTo(board.crumbs[i].path, "out", root.current, steps[i]);
  const depth = board.crumbs.length;

  const stepOut = () => {
    if (pick) {
      setPick(null);

      return true;
    }

    if (depth > 1) {
      back(depth - 2);

      return true;
    }

    return false;
  };

  // Fallback for Esc when focus sits outside the canvas (for instance, in the detail panel).
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented) return;

      if (
        e.target instanceof Element &&
        e.target.closest("input, textarea, select, [contenteditable]")
      )
        return;

      if (stepOut()) e.preventDefault();
    };

    window.addEventListener("keydown", onKey);

    return () => window.removeEventListener("keydown", onKey);
  });

  const picked = pickKey(pick);
  const level = board.crumbs[depth - 1].label;

  return (
    <section ref={root} className="kbb-board" aria-labelledby="kbb-title">
      <Canvas
        resetKey={board.path}
        label={`${level} board. Drag to pan; scroll, pinch, or press + and − to zoom; 0 fits the board.`}
        onStepOut={stepOut}
        onBackOut={depth > 1 ? () => back(depth - 2) : undefined}
        overlay={(zoom) => (
          <>
            {v.kind === "cards" && !v.area && !v.group ? (
              <header className="kbb-overview">
                <h2 id="kbb-title" tabIndex={-1} data-board-title>
                  {productTitle || "Areas"}{" "}
                  <span>{productTitle ? plural(v.areas.length, "area") : v.areas.length}</span>
                </h2>
                <p>{totals(outline)}</p>
                <div className="kbb-legend">
                  {kindBreakdown(outline.byKind).map((g) => (
                    <span key={g.group} title={plural(g.total, "claim")}>
                      <i data-group={g.group} />
                      {g.label}
                    </span>
                  ))}
                </div>
              </header>
            ) : (
              <Crumbs
                label="Board path"
                items={board.crumbs.map((c, i) => ({
                  key: c.path,
                  label: c.label,
                  onClick: i < depth - 1 ? () => back(i) : undefined,
                }))}
              />
            )}
            <DesktopChrome level={level} zoom={zoom} />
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

/** Zoom control and hint line; a phone scrolls natively and needs neither. */
function DesktopChrome({ level, zoom }: { level: string; zoom: Zoom }) {
  const frame = useFrame();

  if (frame.w < PHONE) return null;

  return (
    <>
      <CanvasHint />
      <ZoomControl
        level={level}
        onZoomIn={() => zoom.zoomBy(ZOOM_STEP)}
        onZoomOut={() => zoom.zoomBy(1 / ZOOM_STEP)}
        onFit={zoom.fit}
        canZoomIn={zoom.canZoomIn}
        canZoomOut={zoom.canZoomOut}
      />
    </>
  );
}

function Contents({
  board,
  outline,
  dots,
  picked,
  onOpen,
  onOpenArea,
}: {
  board: Board;
  outline: VaultOutline;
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

  if (v.kind === "concept")
    return (
      <ConceptCanvas
        outline={outline}
        concept={v.concept}
        dots={dots}
        picked={picked}
        onOpen={onOpen}
      />
    );

  if (v.kind === "ledger")
    return <LedgerSubBoard outline={outline} dots={dots} picked={picked} onOpenArea={onOpenArea} />;

  if (v.kind === "sources") return <SourcesSubBoard sources={outline.sources} picked={picked} />;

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
      key={board.path}
      outline={outline}
      view={v}
      dots={dots}
      picked={picked}
      onOpen={onOpen}
    />
  );
}

function Head({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <header className="kbb-head">
      <h2 id="kbb-title" tabIndex={-1} data-board-title>
        {title}
      </h2>
      {children && <p className="kbb-caption">{children}</p>}
    </header>
  );
}

/** One wide board of flowing content, for one kind of a concept's claims. */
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
