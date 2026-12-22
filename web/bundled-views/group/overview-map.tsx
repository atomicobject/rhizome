// The Overview map (SPEC-0117 US1): one node per type, sized by its notes and
// joined by their links, over the chosen type in the leaf. The table is its
// legend: each row's dot wears the node's colour. The chosen type's links are
// drawn strongly, and pointing at another node shows that one's instead. The
// Matrix holds the same links as text.
import { openView, useTypeColors } from "@rhizome/kit";
import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";

import { UNTYPED, type TypeSummary } from "./aggregate.ts";
import { plural } from "./briefing-parts.tsx";
import { layoutMap, type Point } from "./map-layout.ts";
import { compositionArcs, EdgeTip, nodeRadius } from "./overview-map-parts.tsx";
import {
  edgeKey,
  type LinkModel,
  type MapEdge,
  type OutsideType,
  type ScopeModel,
  type ScopeNode,
} from "./scope.ts";
import { fmt } from "./overview-parts.tsx";

/** Types outside a group drawn beside its own; the table lists every one. */
const OUTSIDE_NODES = 5;

const OUTSIDE_RADIUS = 6;

/** Lines run from 1px to this many, by link count, so none outweighs the nodes it joins. */
const MAX_STROKE = 4;

const DEFAULT_WIDTH = 448;

/**
 * The map's width in CSS pixels. The page holds it, because the leaf is drawn
 * again for every type the reader opens.
 */
export function useMapWidth() {
  const [width, setWidth] = useState(DEFAULT_WIDTH);

  const ref = useMemo(() => {
    let observer: ResizeObserver | undefined;

    return (element: HTMLDivElement | null) => {
      observer?.disconnect();

      if (!element) return;
      const measure = () => element.clientWidth > 0 && setWidth(element.clientWidth);
      measure();

      if (typeof ResizeObserver === "undefined") return;
      observer = new ResizeObserver(measure);
      observer.observe(element);
    };
  }, []);

  return { ref, width };
}

/** Taller as it holds more, within three quarters of its width. */
const mapHeight = (width: number, nodes: number) =>
  Math.round(Math.min(Math.max(190, 130 + 17 * nodes), Math.max(190, width * 0.72), 480));

type OutsideNode = { id: string; label: string; links: number };

export type MapDrawing = {
  nodes: readonly ScopeNode[];
  outside: readonly OutsideNode[];
  links: LinkModel;
  /** Lines to the types outside the group. */
  spokes: readonly { key: string; a: string; b: string; links: number }[];
  positions: ReadonlyMap<string, Point>;
  labels: ReadonlyMap<string, Point>;
  radius: (count: number) => number;
  width: number;
  height: number;
};

const nodeText = (node: ScopeNode) => `${node.label} ${fmt(node.count)}`;

/** The drawing for one width, kept by the page while the reader moves between types. */
export function useMapDrawing(
  nodes: readonly ScopeNode[],
  links: LinkModel,
  outsideTypes: readonly OutsideType[],
  labelOf: (type: string) => string,
  width: number,
): MapDrawing {
  return useMemo(() => {
    const nodeOf = new Map(nodes.flatMap((node) => node.types.map((type) => [type, node.id])));

    const outside = outsideTypes
      .slice(0, OUTSIDE_NODES)
      .map(({ type, links: count }) => ({ id: type, label: labelOf(type), links: count }));

    const spokes = new Map<string, { key: string; a: string; b: string; links: number }>();

    for (const { type, byMember } of outsideTypes.slice(0, OUTSIDE_NODES)) {
      for (const member of byMember) {
        const from = nodeOf.get(member.type);

        if (from === undefined) continue;
        const key = edgeKey(from, type);
        const known = spokes.get(key);
        spokes.set(key, { key, a: from, b: type, links: (known?.links ?? 0) + member.links });
      }
    }

    // A type nothing links with would drift to an edge and say nothing; the table lists it.
    const linked = new Set(
      [...links.edges, ...spokes.values()].flatMap((edge) => [edge.a, edge.b]),
    );

    const drawn = nodes.filter((node) => linked.has(node.id));
    const height = mapHeight(width, drawn.length + outside.length);
    const radius = nodeRadius(drawn, width);

    const layout = layoutMap({
      width,
      height,
      nodes: [
        ...drawn.map((node) => ({
          id: node.id,
          radius: radius(node.count),
          label: nodeText(node),
        })),
        ...outside.map((node) => ({ id: node.id, radius: OUTSIDE_RADIUS, label: node.label })),
      ],
      edges: [...links.edges, ...spokes.values()],
    });

    return {
      nodes: drawn,
      outside,
      links,
      spokes: [...spokes.values()],
      ...layout,
      radius,
      width,
      height,
    };
  }, [nodes, links, outsideTypes, labelOf, width]);
}

type Hot = { kind: "node"; id: string } | { kind: "edge"; edge: MapEdge } | null;

function nodeName(drawing: MapDrawing, node: ScopeNode) {
  const linked = drawing.links.edges.reduce(
    (sum, edge) => sum + (edge.a === node.id || edge.b === node.id ? edge.links : 0),
    0,
  );

  const closed =
    node.kind === "band"
      ? `, closed group of ${node.types.length} ${plural(node.types.length, "type", "types")}`
      : "";

  return `${node.label}, ${fmt(node.count)} ${plural(node.count, "note", "notes")}, ${fmt(linked)} ${plural(linked, "link", "links")}${closed}`;
}

export function ScopeMap({
  model,
  drawing,
  summaries,
  selected,
  onSelect,
  canvas,
  labelOf,
}: {
  model: ScopeModel;
  drawing: MapDrawing;
  summaries: ReadonlyMap<string, TypeSummary>;
  /** The node the open row stands for, if the map draws it. */
  selected: string | null;
  onSelect: (id: string, options: { keyboard: boolean }) => void;
  canvas: (element: HTMLDivElement | null) => void;
  labelOf: (type: string) => string;
}) {
  const [hot, setHot] = useState<Hot>(null);
  const color = useTypeColors();
  const { nodes, outside, links, spokes, positions, labels, width, height } = drawing;
  const group = model.scope.kind === "group" ? model.scope.group : null;
  const at = (id: string): Point => positions.get(id) ?? { x: 0, y: 0 };

  const maxLinks = Math.max(1, ...links.edges.map((edge) => edge.links));
  const stroke = (count: number) => 1 + (MAX_STROKE - 1) * Math.sqrt(Math.min(count / maxLinks, 1));

  // Pointing at a node shows its links; otherwise the open row's show.
  const shown =
    hot?.kind === "node" ? hot.id : selected !== null && positions.has(selected) ? selected : null;

  const isLit = (edge: { key: string; a: string; b: string }) =>
    hot?.kind === "edge" ? hot.edge.key === edge.key : edge.a === shown || edge.b === shown;

  const near = new Set([
    shown,
    ...[...links.edges, ...spokes].filter(isLit).flatMap((edge) => [edge.a, edge.b]),
  ]);

  const isQuiet = (id: string) => (near.size > 1 || hot !== null) && !near.has(id);

  const name = (id: string) => nodes.find((node) => node.id === id)?.label ?? labelOf(id);

  const traceable = (edge: MapEdge) => group !== null && edge.relationLinks > 0;

  const label = (id: string, text: string) => {
    const strong = id === selected || (hot?.kind === "node" && hot.id === id);
    // A crowded map leaves small nodes unnamed until one is open or pointed at.
    const place = labels.get(id) ?? (strong ? { x: at(id).x, y: at(id).y - 12 } : undefined);

    return (
      place && (
        <text
          key={id}
          x={Math.min(Math.max(place.x, text.length * 3.5 + 2), width - text.length * 3.5 - 2)}
          y={place.y}
          data-strong={strong || undefined}
          data-quiet={isQuiet(id) || undefined}
        >
          {text}
        </text>
      )
    );
  };

  const point = (id: string) => ({
    "data-quiet": isQuiet(id) || undefined,
    onMouseEnter: () => setHot({ kind: "node", id }),
    onMouseLeave: () => setHot(null),
    onFocus: () => setHot({ kind: "node", id }),
    onBlur: () => setHot(null),
    // The browser reports a key press on a button role as a click only for real buttons.
    onClick: () => onSelect(id, { keyboard: false }),
    onKeyDown: (event: KeyboardEvent) => {
      if (event.key !== "Enter" && event.key !== " ") return;
      event.preventDefault();
      event.stopPropagation();
      onSelect(id, { keyboard: true });
    },
    tabIndex: 0,
    role: "button",
    "aria-pressed": id === selected,
  });

  const tip = hot?.kind === "edge" ? hot.edge : null;

  const byLit = (
    a: { key: string; a: string; b: string },
    b: { key: string; a: string; b: string },
  ) => Number(isLit(a)) - Number(isLit(b));

  return (
    <div className="ov-map" ref={canvas} style={{ height: `${height}px` }}>
      <svg
        viewBox={`0 0 ${width} ${height}`}
        width={width}
        height={height}
        role="group"
        aria-label={`${group ?? "All notes"} map`}
      >
        {spokes.map((edge) => (
          <line
            key={edge.key}
            className="ov-line"
            data-kind="outside"
            data-lit={isLit(edge) || undefined}
            x1={at(edge.a).x}
            y1={at(edge.a).y}
            x2={at(edge.b).x}
            y2={at(edge.b).y}
          />
        ))}
        {[...links.edges].sort(byLit).map((edge) => (
          <g key={edge.key} className="ov-edge">
            <line
              className="ov-line"
              data-kind={edge.relation ? "relation" : "plain"}
              data-lit={isLit(edge) || undefined}
              x1={at(edge.a).x}
              y1={at(edge.a).y}
              x2={at(edge.b).x}
              y2={at(edge.b).y}
              strokeWidth={stroke(edge.links)}
            />
            <line
              className="ov-line-target"
              data-action={traceable(edge) ? "trace" : undefined}
              x1={at(edge.a).x}
              y1={at(edge.a).y}
              x2={at(edge.b).x}
              y2={at(edge.b).y}
              onMouseEnter={() => setHot({ kind: "edge", edge })}
              onMouseLeave={() => setHot(null)}
              onClick={() => {
                if (group !== null && traceable(edge))
                  openView("group.trace", { kind: "group", group });
              }}
            />
          </g>
        ))}
        {outside.map((node) => (
          <g
            key={node.id}
            className="ov-node"
            data-node={node.id}
            data-kind="outside"
            aria-label={`${node.label}, outside the group, ${fmt(node.links)} ${plural(node.links, "link", "links")}`}
            {...point(node.id)}
          >
            {node.id === selected && (
              <circle
                className="ov-ring"
                cx={at(node.id).x}
                cy={at(node.id).y}
                r={OUTSIDE_RADIUS + 4}
              />
            )}
            <circle
              cx={at(node.id).x}
              cy={at(node.id).y}
              r={OUTSIDE_RADIUS}
              stroke={node.id === UNTYPED ? undefined : color(node.id)}
            />
          </g>
        ))}
        {nodes.map((node) => {
          const { x, y } = at(node.id);
          const r = drawing.radius(node.count);
          const band = Math.max(4, r * 0.32);

          return (
            <g
              key={node.id}
              className="ov-node"
              data-node={node.id}
              data-kind={node.kind}
              aria-label={nodeName(drawing, node)}
              {...point(node.id)}
            >
              {node.id === selected && <circle className="ov-ring" cx={x} cy={y} r={r + 4} />}
              <circle
                cx={x}
                cy={y}
                r={r}
                fill={node.kind === "type" ? color(node.id) : undefined}
              />
              {node.kind === "band" &&
                compositionArcs(
                  node.types.map((type) => ({
                    name: type,
                    count: model.types.get(type)?.count ?? 0,
                  })),
                  color,
                  r,
                ).map((arc) => (
                  <circle
                    key={arc.name}
                    className="ov-arc"
                    cx={x}
                    cy={y}
                    r={r - band / 2}
                    stroke={arc.color}
                    strokeWidth={band}
                    pathLength={100}
                    strokeDasharray={`${arc.share * 100} ${100 - arc.share * 100}`}
                    strokeDashoffset={25 - arc.start * 100}
                  />
                ))}
            </g>
          );
        })}
        {/* Names sit above every node and line, on a halo of the leaf's colour. */}
        <g className="ov-labels" aria-hidden="true">
          {outside.map((node) => label(node.id, node.label))}
          {nodes.map((node) => label(node.id, nodeText(node)))}
        </g>
      </svg>
      {tip && (
        <div
          className="ov-tip"
          role="tooltip"
          data-low={(at(tip.a).y + at(tip.b).y) / 2 > height * 0.6 || undefined}
          style={{
            left: `${Math.min(Math.max((at(tip.a).x + at(tip.b).x) / 2, 110), width - 110)}px`,
            top: `${(at(tip.a).y + at(tip.b).y) / 2}px`,
          }}
        >
          <EdgeTip edge={tip} label={name} summaries={summaries} trace={traceable(tip)} />
        </div>
      )}
    </div>
  );
}

/** Puts focus back on the map node a key press chose, once the leaf is drawn for it. */
export function useMapFocus(selected: string | null) {
  const chosen = useRef<string | null>(null);

  useEffect(() => {
    if (chosen.current === null || chosen.current !== selected) return;

    for (const node of document.querySelectorAll<SVGGElement>(".ov-node"))
      if (node.dataset.node === chosen.current) node.focus({ preventScroll: true });
    chosen.current = null;
  }, [selected]);

  return chosen;
}
