import { Repeat2, Search } from "lucide-react";
import {
  Background,
  Controls,
  type Edge,
  MarkerType,
  getNodesBounds,
  type Node,
  ReactFlow,
  useReactFlow,
  useStoreApi,
} from "@xyflow/react";
import { startTransition, useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";

import "@xyflow/react/dist/style.css";

import type { OntologyAtlasResponse } from "../api/types";
import { buildOntologyGraph } from "../lib/ontologyGraph";
import { cachedOntologyLayout } from "../lib/ontologyLayoutCache";
import { typeAccentColor, useTypePalette } from "../lib/typeAccent";
import { HeaderTool } from "./ConfiguredViewHeader";
import { OntologyAtlasFocusContext } from "./ontologyAtlasFocus";
import { OntologyRoutedEdge } from "./OntologyRoutedEdge";
import { OntologyTypeNode } from "./OntologyTypeNode";
import { useTypeLabel } from "./typeLabels";

const nodeTypes = { ontologyType: OntologyTypeNode };

const edgeTypes = { ontologyRouted: OntologyRoutedEdge };

type Props = {
  atlas: OntologyAtlasResponse;
  /** The page header's tools, where the finder goes; without them it sits over the canvas. */
  tools?: HTMLElement | null;
};

type AtlasEdgeData = {
  routedPoints?: { x: number; y: number }[];
  sourceOffset?: number;
  targetOffset?: number;
  kind: EdgeKind;
  accent: string;
  fieldName?: string;
};

type AtlasEdge = Edge<AtlasEdgeData>;

type GraphState = { nodes: Node[]; edges: AtlasEdge[] };

/** Cards keep this far from every edge of the canvas. */
const MARGIN = 24;

/** The zoom at which a card's name, 22 units in atlas.css, still reads at 13px. */
const READABLE_ZOOM = 0.6;

const EMPTY_GRAPH: GraphState = { nodes: [], edges: [] };

type EdgeKind = "relation" | "implements" | "neighbor";

/** Each connector kind has its own line pattern, so the legend can tell them apart without color. */
const EDGE_DASH: Record<EdgeKind, string | undefined> = {
  relation: undefined,
  implements: "6 4",
  neighbor: "1.5 4",
};

const NEUTRAL_EDGE = "var(--text)";

/** A traced connector's color: the source type's, or ink for an interface's implements line. */
function edgeAccent(edge: AtlasEdge) {
  return edge.data?.kind === "implements" ? "var(--text)" : (edge.data?.accent ?? NEUTRAL_EDGE);
}

/**
 * Centers the focused type, or shows the whole map. A map too large to read
 * whole opens at its top left at a size that reads; Fit View zooms out to all of it.
 */
function FocusViewport({ nodes, selected }: { nodes: Node[]; selected: string | null }) {
  const { getNode, setCenter, setViewport, viewportInitialized } = useReactFlow();
  const store = useStoreApi();

  useEffect(() => {
    if (!viewportInitialized || nodes.length === 0) return;
    const node = selected ? getNode(selected) : undefined;

    if (node) {
      void setCenter(
        node.position.x + (node.width ?? 280) / 2,
        node.position.y + (node.height ?? 104) / 2,
        // Center the selected card at a readable zoom.
        { zoom: 1 },
      );

      return;
    }

    const { width, height } = store.getState();
    const bounds = getNodesBounds(nodes);

    const fit = Math.min(
      (width - 2 * MARGIN) / bounds.width,
      (height - 2 * MARGIN) / bounds.height,
    );

    const zoom = Math.min(1, Math.max(READABLE_ZOOM, fit));

    // Centered where the map has room, and from its start where it does not.
    const place = (room: number, start: number, size: number) =>
      Math.max(MARGIN, (room - size * zoom) / 2) - start * zoom;

    void setViewport({
      x: place(width, bounds.x, bounds.width),
      y: place(height, bounds.y, bounds.height),
      zoom,
    });
  }, [viewportInitialized, nodes, selected, getNode, setCenter, setViewport, store]);

  return null;
}

/** React Flow zooms a tenth as far for the same pinch outside macOS; this is its macOS speed. */
function PinchZoom() {
  const { getViewport, setViewport } = useReactFlow();
  const store = useStoreApi();

  useEffect(() => {
    const { domNode } = store.getState();

    const onWheel = (event: WheelEvent) => {
      // A pinch is always in pixels; React Flow keeps wheels that report lines.
      if (!event.ctrlKey || event.deltaMode !== WheelEvent.DOM_DELTA_PIXEL || !domNode) return;
      event.preventDefault();
      event.stopPropagation();
      const { minZoom, maxZoom } = store.getState();
      const { x, y, zoom: from } = getViewport();
      // A pinch moves a few pixels at a time. A mouse notch is about 120, and still zooms one step.
      const delta = Math.min(12, Math.max(-12, event.deltaY));
      const zoom = Math.min(maxZoom, Math.max(minZoom, from * 2 ** (-delta * 0.02)));
      const bounds = domNode.getBoundingClientRect();

      // The point under the fingers stays put.
      const keep = (at: number, start: number) => at - ((at - start) * zoom) / from;

      void setViewport({
        x: keep(event.clientX - bounds.left, x),
        y: keep(event.clientY - bounds.top, y),
        zoom,
      });
    };

    domNode?.addEventListener("wheel", onWheel, { capture: true, passive: false });

    return () => domNode?.removeEventListener("wheel", onWheel, { capture: true });
  }, [getViewport, setViewport, store]);

  return null;
}

export function OntologyGraph({ atlas, tools }: Props) {
  const palette = useTypePalette();
  const typeLabel = useTypeLabel();
  const [selection, setSelected] = useState<string | null>(null);
  const [hovered, setHovered] = useState<string | null>(null);
  const [search, setSearch] = useState("");
  const searchRef = useRef<HTMLInputElement>(null);
  const [attempt, setAttempt] = useState(0);
  const [error, setError] = useState<string | null>(null);

  const [layout, setLayout] = useState<(GraphState & { atlas: OntologyAtlasResponse }) | null>(
    null,
  );

  const graph = layout?.atlas === atlas ? layout : EMPTY_GRAPH;
  const selected = graph.nodes.some((node) => node.id === selection) ? selection : null;

  useEffect(() => {
    let cancelled = false;

    function loadGraph() {
      if (cancelled) return;
      setError(null);
      const built = buildOntologyGraph(atlas);

      for (const node of built.nodes) {
        node.width = Math.max(node.width, 13 * typeLabel(node.id).length + 40);
        const outgoing = built.edges.filter((edge) => edge.source === node.id).length;
        const incoming = built.edges.filter((edge) => edge.target === node.id).length;
        node.height = Math.max(node.height, Math.max(outgoing, incoming) * 18 + 20);
      }

      if (cancelled) return;
      void cachedOntologyLayout(built)
        .then((laidOut) => {
          if (cancelled) return;

          const nodes: Node[] = laidOut.nodes.map((n) => ({
            id: n.id,
            type: "ontologyType",
            position: n.position,
            data: n.data,
            width: n.width,
            height: n.height,
            style: { width: n.width, height: n.height },
            draggable: false,
            selectable: true,
          }));

          const edges: AtlasEdge[] = laidOut.edges.map((e) => {
            const kind: EdgeKind =
              e.type === "implements"
                ? "implements"
                : e.kind === "neighbor"
                  ? "neighbor"
                  : "relation";

            return {
              id: e.id,
              source: e.source,
              target: e.target,
              sourceHandle: e.sourceHandle,
              targetHandle: e.targetHandle,
              type: "ontologyRouted",
              animated: false,
              data: {
                routedPoints: e.points,
                sourceOffset: e.sourceOffset,
                targetOffset: e.targetOffset,
                kind,
                fieldName: e.data?.fieldName,
                accent: typeAccentColor(e.source),
              },
            };
          });

          startTransition(() => {
            setLayout({ atlas, nodes, edges });
          });
        })
        .catch(() => {
          if (!cancelled) setError("Could not arrange the diagram.");
        });
    }

    loadGraph();

    return () => {
      cancelled = true;
    };
  }, [atlas, attempt, palette]);

  // Keep focus styling separate from layout nodes so React Flow retains handle bounds.
  const atlasFocus = useMemo(() => {
    if (!selected) return null;

    const connectedIds = new Set([
      selected,
      ...graph.edges.flatMap(({ source, target }) =>
        source === selected || target === selected ? [source, target] : [],
      ),
    ]);

    return { selectedId: selected, connectedIds };
  }, [graph, selected]);

  // Hovering a card traces its relations without moving the viewport; otherwise the focused type does.
  const traced = hovered ?? selected;

  const touches = (edge: AtlasEdge) =>
    traced !== null && (edge.source === traced || edge.target === traced);

  // At rest every connector is the opaque neutral, 3:1 in both themes, and
  // neighbor links stay hidden; tracing a type draws its links in its color,
  // neighbors included, and fades the rest.
  const edges = graph.edges.flatMap((edge) => {
    const kind = edge.data?.kind ?? "relation";
    const lit = touches(edge);

    if (kind === "neighbor" && !lit) return [];
    const color = lit ? edgeAccent(edge) : NEUTRAL_EDGE;

    return [
      {
        ...edge,
        label: lit ? edge.data?.fieldName : undefined,
        labelStyle: { fill: "var(--text)", fontSize: 14 },
        labelBgStyle: { fill: "var(--surface)" },
        style: {
          stroke: color,
          strokeWidth: 1.5,
          strokeDasharray: EDGE_DASH[kind],
          strokeLinecap: kind === "neighbor" ? ("round" as const) : undefined,
          opacity: traced === null || lit ? 1 : 0.16,
        },
        // Arrowheads read at the fit zoom: 20 units, about 14px.
        markerEnd: { type: MarkerType.ArrowClosed, color, width: 20, height: 20 },
        zIndex: lit ? 1 : 0,
      },
    ];
  });

  const query = search.trim().toLowerCase();

  const listed = query
    ? graph.nodes
        .filter((node) =>
          [node.id, typeLabel(node.id)].some((name) => name.toLowerCase().includes(query)),
        )
        .sort((a, b) => typeLabel(a.id).localeCompare(typeLabel(b.id)))
    : [];

  const focus = (id: string | null) => {
    setSelected(id);
    setSearch("");
  };

  const finder = (
    <div className="configured-view__find-wrap atlas-find" role="search" aria-label="Atlas types">
      <HeaderTool
        className="configured-view__find-toggle"
        icon={<Search size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
        label="Find"
        aria-label="Find on the map"
        tabIndex={-1}
        onClick={() => searchRef.current?.focus()}
      />
      <label className="configured-view__find">
        <Search size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />
        <input
          ref={searchRef}
          className="configured-view__search"
          type="search"
          aria-label="Find a type"
          placeholder="Find a type…"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === "Enter" && listed[0]) {
              event.preventDefault();
              focus(listed[0].id);
            }

            if (event.key === "Escape") {
              setSearch("");
              event.currentTarget.blur();
            }
          }}
        />
      </label>
      {query ? (
        <div className="atlas-find__list">
          {listed.map((node) => (
            <button
              type="button"
              key={node.id}
              aria-label={`Focus ${typeLabel(node.id)}`}
              aria-pressed={selected === node.id}
              onClick={() => focus(node.id)}
            >
              <span className="atlas-find__name">{typeLabel(node.id)}</span>
              <span className="atlas-find__count">
                {node.data.role === "interface" ? "interface" : String(node.data.count ?? 0)}
              </span>
            </button>
          ))}
          {listed.length === 0 ? <p className="atlas-find__empty">No matching types.</p> : null}
        </div>
      ) : null}
    </div>
  );

  return (
    <div className="atlas-workbench">
      <div className="atlas-canvas">
        {error ? (
          <p role="alert" className="atlas-canvas__status">
            {error}{" "}
            <button type="button" onClick={() => setAttempt((value) => value + 1)}>
              Retry
            </button>
          </p>
        ) : graph.nodes.length === 0 ? (
          <p role="status" className="atlas-canvas__status">
            {(atlas.types?.length ?? 0) + (atlas.interfaces?.length ?? 0) > 0
              ? "Arranging types…"
              : "No types to display."}
          </p>
        ) : null}
        <OntologyAtlasFocusContext.Provider value={atlasFocus}>
          <ReactFlow
            nodes={graph.nodes}
            edges={edges}
            nodeTypes={nodeTypes}
            edgeTypes={edgeTypes}
            fitViewOptions={{ padding: `${MARGIN}px` }}
            minZoom={0.15}
            maxZoom={1.5}
            nodesDraggable={false}
            nodesConnectable={false}
            panOnDrag
            panOnScroll
            zoomOnScroll={false}
            zoomOnPinch
            proOptions={{ hideAttribution: true }}
            onNodeMouseEnter={(_, node) => setHovered(node.id)}
            onNodeMouseLeave={() => setHovered(null)}
          >
            <FocusViewport nodes={graph.nodes} selected={selected} />
            <PinchZoom />
            <Background gap={24} size={1} />
            <Controls showInteractive={false} />
          </ReactFlow>
        </OntologyAtlasFocusContext.Provider>
      </div>
      {tools ? createPortal(finder, tools) : finder}
      <div className="atlas-legend" aria-label="Connection legend">
        {selected ? (
          <p className="atlas-legend__trace" role="status">
            <span>
              Tracing <strong>{typeLabel(selected)}</strong>
            </span>
            <button type="button" className="rz-text-button" onClick={() => focus(null)}>
              Show all types
            </button>
          </p>
        ) : null}
        <span>
          <s data-kind="relation" /> Relation
        </span>
        <span>
          <s data-kind="implements" /> Implements
        </span>
        <span>
          <s data-kind="neighbor" /> Neighbor, shown while tracing
        </span>
        <span>
          <Repeat2 size={16} aria-hidden="true" /> Self relation
        </span>
        {!selected && (
          <span className="atlas-legend__hint">
            Point at a card to trace it. Scroll or drag to move.
          </span>
        )}
      </div>
    </div>
  );
}
