// The Overview map's colours, sizes, and line tip (SPEC-0117 US1).
import { plural } from "./briefing-parts.tsx";
import type { TypeSummary } from "./aggregate.ts";
import { fieldLabel } from "./model.ts";
import type { MapEdge, ScopeNode } from "./scope.ts";
import { fmt } from "./overview-parts.tsx";

/** A type's palette color, from the kit's `useTypeColors`. */
export type TypeColor = (name: string) => string;

/** The ring of a closed band's node: one arc per type, sized by its notes. */
export function compositionArcs(
  types: readonly { name: string; count: number }[],
  color: TypeColor,
  radius = 30,
) {
  const parts = types.filter((part) => part.count > 0);
  const total = parts.reduce((sum, part) => sum + part.count, 0);
  const circumference = 2 * Math.PI * (radius - Math.max(4, radius * 0.32) / 2);
  const minimum = Math.min(4 / circumference, 1 / parts.length);
  let remaining = 1;
  let weight = total;
  const shares = new Map<string, number>();

  for (const part of [...parts].sort((a, b) => a.count - b.count)) {
    const share = Math.max(minimum, (remaining * part.count) / weight);
    shares.set(part.name, share);
    remaining -= share;
    weight -= part.count;
  }

  let start = 0;

  return parts.map((part) => {
    const arc = {
      name: part.name,
      color: color(part.name),
      start,
      share: shares.get(part.name) ?? 0,
    };

    start += arc.share;

    return arc;
  });
}

const SMALLEST = 5;

/** A node's area follows its notes. The largest fits the map it is drawn on. */
export function nodeRadius(nodes: readonly ScopeNode[], width: number) {
  const max = Math.max(1, ...nodes.map((node) => node.count));
  const largest = Math.min(36, Math.max(20, width * 0.075));

  return (count: number) => SMALLEST + (largest - SMALLEST) * Math.sqrt(count / max);
}

/** What a line between two types counts. */
export function EdgeTip({
  edge,
  label,
  summaries,
  trace,
}: {
  edge: MapEdge;
  label: (id: string) => string;
  summaries: ReadonlyMap<string, TypeSummary>;
  trace: boolean;
}) {
  return (
    <>
      <b>
        {label(edge.a)} and {label(edge.b)}
      </b>
      <span>
        {fmt(edge.links)} {plural(edge.links, "link", "links")}
      </span>
      {edge.fields.map((field) => (
        <span key={`${field.type}.${field.field}`}>
          {summaries.get(field.type)?.label ?? field.type}: {fieldLabel(field.field)}{" "}
          {fmt(field.count)}
        </span>
      ))}
      {edge.plainLinks > 0 && edge.relationLinks > 0 && (
        <span>In the text {fmt(edge.plainLinks)}</span>
      )}
      {trace && <span>Click to open Trace</span>}
    </>
  );
}
