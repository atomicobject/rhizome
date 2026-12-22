// Draws a system map: boxes in columns with an icon for what each is, calm labelled regions
// behind them, and curved connectors. Columns are as wide as their words need and the space
// between them takes what the page has left, so the map fits its frame where it can; where it
// cannot, the frame scrolls and says there is more. Pointing at a box or a line lights what it
// connects and fades the rest.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { CSSProperties, MouseEvent, ReactNode } from "react";
import * as icons from "lucide-react";
import { NodeLink } from "@rhizome/kit";
import { layout } from "./lib/map-layout.ts";
import type { Box, LEdge, LNode, Placed } from "./lib/map-layout.ts";
import type { Ref } from "./lib/knowledge.ts";
import { kindLabel } from "./lib/lenses.ts";
import type { MapEdge, MapModel, MapNode } from "./lib/architecture.ts";
import "./system.css";

type IconType = (props: {
  size?: number;
  className?: string;
  "aria-hidden"?: boolean;
}) => ReactNode;
// What each kind of thing is drawn with, and the word the legend gives it.
const SHAPES: Record<string, [string, string]> = {
  actor: ["User", "Person"],
  user: ["User", "User"],
  "non-user": ["Bot", "System actor"],
  database: ["Database", "Database"],
  collection: ["Database", "Record type"],
  "object-store": ["HardDrive", "File storage"],
  worker: ["Cog", "Worker"],
  "worker-job": ["Cog", "Job"],
  "web-service": ["Globe", "Web service"],
  service: ["Server", "Service"],
  external: ["Cloud", "Outside system"],
  agent: ["Bot", "Agent"],
  event: ["Zap", "Event"],
  timer: ["Timer", "Timer"],
  app: ["AppWindow", "App"],
  screen: ["Monitor", "Screen"],
};
const lib = icons as unknown as Record<string, IconType | undefined>;
const iconOf = (shape: string): IconType =>
  lib[SHAPES[shape]?.[0] ?? "Box"] ?? lib.Box ?? (() => null);
const shapeLabel = (shape: string) => SHAPES[shape]?.[1] ?? kindLabel(shape);
const cx = (...names: (string | false | undefined)[]) => names.filter(Boolean).join(" ");
const PERSON = new Set(["actor", "user"]);

// Sizes the stylesheet draws with (system.css): a card's head, a listed record, a listed exchange.
const HEAD_H = 44,
  TITLE_LINE = 17,
  ROW_H = 24,
  LABEL_LINE = 15;
const HEAD_PAD = 46,
  ROW_PAD = 43,
  LABEL_PAD = 24; // what a box's width spends on icon, gaps and edges
const TITLE = "500 13px",
  ROW = "13px",
  LABEL = "12px";
const MIN_W = 116,
  MAX_W = 236,
  LISTED_W = 164; // column widths; a card that lists exchanges needs the last
const ONE_LINE = 172;
const MIN_GAP = 24;
const slotH = (lines: number) => lines * LABEL_LINE + 8;
/** The line count a box was sized for, for the stylesheet to cut its text at. */
const clamp = (lines: number) => ({ "--sm-lines": lines }) as CSSProperties;

type Measure = (text: string, font: string) => number;
/** Text widths in the page's own font, so a box is as wide as its words. */
function measurer(): Measure {
  const ctx = document.createElement("canvas").getContext("2d");
  const family =
    getComputedStyle(document.documentElement).getPropertyValue("--font-sans").trim() ||
    getComputedStyle(document.body).fontFamily;
  return (text, font) => {
    if (!ctx) return text.length * 7;
    ctx.font = `${font} ${family}`;
    return ctx.measureText(text).width;
  };
}
// Words break after a space or a hyphen, as the browser breaks them.
const pieces = (text: string) => text.split(/(?<=[\s-])/);
function linesAt(text: string, width: number, w: (s: string) => number) {
  let lines = 1,
    line = "";
  for (const piece of pieces(text)) {
    if (line && w((line + piece).trimEnd()) > width) (lines++, (line = piece));
    else line += piece;
  }
  return lines;
}
/** The narrowest width that holds `text` in two lines. */
function twoLines(text: string, w: (s: string) => number) {
  const p = pieces(text);
  return Math.min(
    w(text),
    ...p.slice(1).map((_, i) =>
      Math.max(
        w(
          p
            .slice(0, i + 1)
            .join("")
            .trimEnd(),
        ),
        w(p.slice(i + 1).join("")),
      ),
    ),
  );
}

type Sized = {
  colW: number[];
  nodes: (LNode & { head: number; lines: number })[];
  edges: (LEdge & { lines?: number })[];
};
/** Column widths from what each column holds, then every box's height at that width. A title
 * stays on one line while that needs no more than ONE_LINE and wraps to two past that; `tight`
 * wraps every title, to three lines where two would need more than LISTED_W. */
function size(model: MapModel, tight: boolean, measure: Measure): Sized {
  const title = (s: string) => measure(s, TITLE),
    label = (s: string) => measure(s, LABEL);
  const listed = (n: MapNode) => model.edges.filter((e) => e.listed === n.id && e.label);
  const colW = Array.from({ length: model.cols }, (_, c) => {
    const needs = model.nodes
      .filter((n) => n.col === c)
      .map((n) => {
        const one = title(n.title) + HEAD_PAD,
          two = twoLines(n.title, title) + HEAD_PAD;
        const head =
          n.line || (!tight && one <= ONE_LINE) ? one : tight ? Math.min(two, LISTED_W) : two;
        const rows = (n.rows ?? []).map((r) => measure(r.rec.title, ROW) + ROW_PAD);
        return Math.max(head, ...rows, listed(n).length ? LISTED_W : 0);
      });
    return Math.ceil(Math.min(MAX_W, Math.max(MIN_W, ...needs))) + 2;
  });
  const lines = new Map<string, number>();
  const nodes = model.nodes.map((n) => {
    const w = colW[n.col];
    const titleLines = n.line ? 1 : Math.min(3, linesAt(n.title, w - HEAD_PAD, title));
    const head = n.line ?? Math.max(HEAD_H, titleLines * TITLE_LINE + 12);
    const rows = n.rows?.length ? n.rows.length * ROW_H + 8 : 0;
    let slots = 0;
    for (const e of listed(n)) {
      lines.set(e.id, Math.min(3, linesAt(e.label!, w - LABEL_PAD, label)));
      slots += slotH(lines.get(e.id)!);
    }
    return {
      id: n.id,
      col: n.col,
      group: n.group,
      h: head + rows + slots + (slots ? 2 : 0),
      portH: head,
      slotsAt: head + rows,
      head,
      lines: titleLines,
    };
  });
  const edges = model.edges.map((e) => ({
    id: e.id,
    from: e.from,
    to: e.to,
    lines: lines.get(e.id),
    slot: lines.has(e.id) ? { node: e.listed!, h: slotH(lines.get(e.id)!) } : undefined,
  }));
  return { colW, nodes, edges };
}

/** Lays the map out for a frame `fit` wide: titles on one line if that fits, wrapped if not, and
 * whatever width is left over shared between the columns, up to the model's gap. */
function fitted(model: MapModel, fit: number, measure: Measure): { sized: Sized; placed: Placed } {
  const run = (sized: Sized, gap: number) =>
    layout(sized.nodes, sized.edges, {
      colW: sized.colW,
      gap,
      nodeGap: 14,
      groupGap: 44,
      flatGap: 26,
      top: 36,
      slack: model.slack,
      alignTop: model.alignTop,
    });
  let sized = size(model, false, measure),
    placed = run(sized, MIN_GAP);
  if (fit && placed.width > fit)
    ((sized = size(model, true, measure)), (placed = run(sized, MIN_GAP)));
  const spare = fit - placed.width;
  if (spare > 0 && model.cols > 1)
    placed = run(sized, Math.min(model.gap, MIN_GAP + Math.floor(spare / (model.cols - 1))));
  return { sized, placed };
}

/** A record on the map: a plain click opens it beside the map, a modified one follows the link. */
function Opens({
  node,
  onOpen,
  className,
  children,
}: {
  node: Ref;
  onOpen: (node: Ref) => void;
  className?: string;
  children: ReactNode;
}) {
  const here = (e: MouseEvent) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
    e.preventDefault();
    e.stopPropagation();
    onOpen(node);
  };
  return (
    <span className="sm-opens" onClickCapture={here}>
      <NodeLink node={node} className={className}>
        {children}
      </NodeLink>
    </span>
  );
}

type Exchange = { edge: MapEdge; top: number; h: number; lines: number; state: string };
function NodeBox({
  node,
  box,
  head,
  lines,
  exchanges,
  state,
  onHover,
  onOpen,
}: {
  node: MapNode;
  box: Box;
  head: number;
  lines: number;
  /** What crosses on each of the node's lines, drawn where the line meets it. */
  exchanges: Exchange[];
  state: string;
  onHover: (id: string | null) => void;
  onOpen: (node: Ref) => void;
}) {
  const Icon = iconOf(node.shape);
  return (
    <div
      className={cx(
        "sm-node",
        node.soft && "is-soft",
        PERSON.has(node.shape) && "is-person",
        !!node.line && "is-line",
        state,
      )}
      style={{ left: box.x, top: box.y, width: box.w, height: box.h }}
      title={`${node.title}, ${shapeLabel(node.shape).toLowerCase()}${node.soft ? ", open or not due yet" : ""}`}
      onMouseEnter={() => onHover(node.id)}
      onMouseLeave={() => onHover(null)}
      onFocus={() => onHover(node.id)}
      onBlur={() => onHover(null)}
    >
      <div className="sm-node-head" style={{ height: head, ...clamp(lines) }}>
        <Icon size={14} className="sm-icon" aria-hidden />
        {node.rec ? (
          <Opens node={node.rec.ref} onOpen={onOpen} className="sm-node-title">
            {node.title}
          </Opens>
        ) : (
          <span className="sm-node-title">{node.title}</span>
        )}
      </div>
      {node.rows && node.rows.length > 0 && (
        <ul className="sm-rows">
          {node.rows.map((r) => {
            const RowIcon = iconOf(r.shape);
            return (
              <li
                key={r.rec.key}
                className={r.soft ? "is-soft" : undefined}
                title={`${r.rec.title}, ${shapeLabel(r.shape).toLowerCase()}${r.soft ? `, ${r.rec.scalar.horizon ?? r.rec.scalar.status}` : ""}`}
              >
                <RowIcon size={12} className="sm-icon" aria-hidden />
                <Opens node={r.rec.ref} onOpen={onOpen}>
                  {r.rec.title}
                </Opens>
              </li>
            );
          })}
        </ul>
      )}
      {exchanges.map(({ edge, top, h, lines, state }) => (
        <div
          key={edge.id}
          className={cx("sm-exchange", edge.soft && "is-soft", state)}
          style={{ top, height: h, ...clamp(lines) }}
          title={edge.title}
          onMouseEnter={() => onHover(edge.id)}
          onMouseLeave={() => onHover(node.id)}
        >
          {edge.rec ? (
            <Opens node={edge.rec.ref} onOpen={onOpen}>
              {edge.label}
            </Opens>
          ) : (
            <span>{edge.label}</span>
          )}
        </div>
      ))}
    </div>
  );
}

/** The key under a map: one entry per kind of thing drawn, and what a dashed outline means. */
function Legend({ model }: { model: MapModel }) {
  const shapes = [
    ...new Set(model.nodes.flatMap((n) => [n.shape, ...(n.rows ?? []).map((r) => r.shape)])),
  ];
  const anySoft =
    model.nodes.some((n) => n.soft || n.rows?.some((r) => r.soft)) ||
    model.edges.some((e) => e.soft);
  return (
    <ul className="sm-legend" aria-label="Key">
      {shapes.map((s) => {
        const Icon = iconOf(s);
        return (
          <li key={s}>
            <Icon size={13} className="sm-icon" aria-hidden /> {shapeLabel(s)}
          </li>
        );
      })}
      {anySoft && (
        <li>
          <span className="sm-legend-dash" aria-hidden="true" /> Open, or not due yet
        </li>
      )}
    </ul>
  );
}

export function SystemMap({
  model,
  label,
  chosen,
  onOpen,
}: {
  model: MapModel;
  label: string;
  /** The open record, lit on the map with what it connects to. */
  chosen?: string;
  onOpen: (node: Ref) => void;
}) {
  const [over, setOver] = useState<string | null>(null);
  // The frame's width, and whether the map runs past its right edge.
  const frame = useRef<HTMLDivElement>(null);
  const [fit, setFit] = useState(0);
  const [more, setMore] = useState(false);
  const [fonts, setFonts] = useState(false);
  useEffect(() => void document.fonts?.ready.then(() => setFonts(true)), []);
  const { sized, placed } = useMemo(() => fitted(model, fit, measurer()), [model, fit, fonts]);
  const look = () => {
    const el = frame.current;
    if (!el) return;
    setFit(el.clientWidth);
    setMore(el.scrollLeft + el.clientWidth < el.scrollWidth - 8);
  };
  useLayoutEffect(() => {
    const watch = new ResizeObserver(look);
    watch.observe(frame.current!);
    return () => watch.disconnect();
  }, []);
  useLayoutEffect(look, [placed.width]);
  const sizeOf = new Map(sized.nodes.map((n) => [n.id, n]));
  const edgeOf = new Map(model.edges.map((e) => [e.id, e]));
  // What is lit: a pointed-at node with its lines and neighbours, or one line with its two ends.
  const drawn = (id: string) => edgeOf.has(id) || sizeOf.has(id);
  const holder = model.nodes.find((n) => n.rows?.some((r) => r.rec.key === chosen))?.id;
  const focus = over ?? (chosen && drawn(chosen) ? chosen : (holder ?? null));
  const lit = new Set<string>();
  if (focus) {
    lit.add(focus);
    for (const e of model.edges)
      if (e.id === focus || e.from === focus || e.to === focus)
        (lit.add(e.id), lit.add(e.from), lit.add(e.to));
  }
  const state = (id: string) => (focus ? (lit.has(id) ? "is-lit" : "is-dim") : "");

  const regions = model.regions.flatMap((r) => {
    if (r.cols) {
      const [a, b] = r.cols;
      const span = placed.extent.slice(a, b + 1);
      const top = Math.min(...span.map((e) => e.top)) - 28,
        bottom = Math.max(...span.map((e) => e.bottom)) + 12;
      const x = placed.cols[a].x - 10;
      return [
        {
          r,
          band: true,
          x,
          y: top,
          w: placed.cols[b].x + placed.cols[b].w + 10 - x,
          h: bottom - top,
        },
      ];
    }
    const boxes = (r.nodes ?? []).flatMap((id) => placed.nodes.get(id) ?? []);
    if (!boxes.length) return [];
    const x = Math.min(...boxes.map((b) => b.x)) - 8,
      y = Math.min(...boxes.map((b) => b.y)) - 26;
    return [
      {
        r,
        band: false,
        x,
        y,
        w: Math.max(...boxes.map((b) => b.x + b.w)) + 8 - x,
        h: Math.max(...boxes.map((b) => b.y + b.h)) + 8 - y,
      },
    ];
  });
  // The layout leaves room above for a region's label; a map with none starts at its first box.
  const cut = Math.max(
    0,
    Math.min(...regions.map((g) => g.y), ...[...placed.nodes.values()].map((b) => b.y)) - 2,
  );

  return (
    <>
      <div className="sm-frame">
        <div
          className="sm-scroll"
          role="group"
          aria-label={label}
          tabIndex={0}
          ref={frame}
          onScroll={look}
        >
          <div
            className={cx("sm", !!focus && "has-focus")}
            style={{ width: placed.width, height: placed.height - cut }}
          >
            <div
              className="sm-drawing"
              style={{ top: -cut, width: placed.width, height: placed.height }}
            >
              <svg className="sm-svg" width={placed.width} height={placed.height}>
                {regions.map(({ r, band, x, y, w, h }) => (
                  <rect
                    key={r.id}
                    className={band ? "sm-band" : "sm-region"}
                    x={x}
                    y={y}
                    width={w}
                    height={h}
                    rx={band ? 8 : 6}
                  />
                ))}
                {placed.edges.map((p) => {
                  const e = edgeOf.get(p.id)!;
                  return (
                    <g
                      key={p.id}
                      className={cx(
                        "sm-edge",
                        e.soft && "is-soft",
                        e.rec && "is-link",
                        state(p.id),
                      )}
                      onMouseEnter={() => setOver(p.id)}
                      onMouseLeave={() => setOver(null)}
                      onClick={e.rec ? () => onOpen(e.rec!.ref) : undefined}
                    >
                      <title>{e.title}</title>
                      <path className="sm-hit" d={p.d} />
                      <path className="sm-line" d={p.d} />
                      <path className="sm-tip" d={p.tip} />
                    </g>
                  );
                })}
              </svg>
              {regions.map(({ r, band, x, y }) => (
                <div
                  key={r.id}
                  className="sm-region-label"
                  style={{ left: x + (band ? 12 : 8), top: y + 5 }}
                >
                  {r.rec ? (
                    <Opens node={r.rec.ref} onOpen={onOpen}>
                      {r.label}
                    </Opens>
                  ) : (
                    r.label
                  )}
                </div>
              ))}
              {model.nodes.map((n) => (
                <NodeBox
                  key={n.id}
                  node={n}
                  box={placed.nodes.get(n.id)!}
                  head={sizeOf.get(n.id)!.head}
                  lines={sizeOf.get(n.id)!.lines}
                  exchanges={(placed.slots.get(n.id) ?? []).map((slot) => ({
                    edge: edgeOf.get(slot.edge)!,
                    top: slot.top,
                    h: slot.h,
                    lines: sized.edges.find((e) => e.id === slot.edge)?.lines ?? 1,
                    state: state(slot.edge),
                  }))}
                  state={state(n.id)}
                  onHover={setOver}
                  onOpen={onOpen}
                />
              ))}
            </div>
          </div>
        </div>
        {more && (
          <button
            type="button"
            className="sm-more"
            onClick={() =>
              frame.current?.scrollBy({ left: frame.current.clientWidth * 0.8, behavior: "smooth" })
            }
          >
            More →
          </button>
        )}
      </div>
      <Legend model={model} />
    </>
  );
}
