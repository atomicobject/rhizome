// @vitest-environment node

import { expect, it } from "vitest";

import { buildOntologyGraph, layoutOntologyGraph, type OntologyNode } from "./ontologyGraph";
import { packComponents } from "./ontologyPacking";

it("compacts a branching schema with many disconnected pairs", async () => {
  const nodes = Array.from({ length: 173 }, (_, index) => {
    const targets =
      index < 35
        ? [2 * index + 1, 2 * index + 2].filter((child) => child < 35)
        : index % 2 === 1
          ? [index + 1]
          : [];

    return {
      type: {
        name: `Type${index}`,
        fields: targets.map((target) => ({
          name: `to${target}`,
          kind: "link",
          typeName: `Type${target}`,
        })),
      },
      count: 0,
    };
  });

  const graph = buildOntologyGraph({ schemaPresent: true, types: nodes });
  const routed = await layoutOntologyGraph(graph, (layout) => layout);
  const packed = packComponents(routed);

  const area = (cards: OntologyNode[]) => {
    const width =
      Math.max(...cards.map((card) => card.position.x + card.width)) -
      Math.min(...cards.map((card) => card.position.x));

    const height =
      Math.max(...cards.map((card) => card.position.y + card.height)) -
      Math.min(...cards.map((card) => card.position.y));

    return width * height;
  };

  expect(area(packed.nodes)).toBeLessThan(area(routed.nodes) * 0.8);
});

it("preserves the complete layout if a later component spans an enormous grid", () => {
  const cards = [
    { name: "MainA", x: 20, y: 20, next: "MainB" },
    { name: "MainB", x: 20, y: 80, next: "MainC" },
    { name: "MainC", x: 20, y: 140 },
    { name: "PairA", x: 120, y: 20, next: "PairB" },
    { name: "PairB", x: 180, y: 20 },
    { name: "WideA", x: 20, y: 400, next: "WideB" },
    { name: "WideB", x: 1e12, y: 400 },
  ];

  const graph = buildOntologyGraph({
    schemaPresent: true,
    types: cards.map(({ name, next }) => ({
      type: { name, fields: next ? [{ name: "next", kind: "link", typeName: next }] : [] },
      count: 0,
    })),
  });

  const positions = new Map(cards.map(({ name, x, y }) => [name, { x, y }]));

  for (const node of graph.nodes) {
    node.position = positions.get(node.id)!;
    node.width = 40;
    node.height = 40;
  }

  for (const edge of graph.edges) {
    const source = positions.get(edge.source)!;
    const target = positions.get(edge.target)!;
    edge.points =
      source.x === target.x
        ? [
            { x: source.x + 20, y: source.y + 40 },
            { x: target.x + 20, y: target.y },
          ]
        : [
            { x: source.x + 40, y: source.y + 20 },
            { x: target.x, y: target.y + 20 },
          ];
  }

  const compact = {
    nodes: graph.nodes.filter(({ id }) => !id.startsWith("Wide")),
    edges: graph.edges.filter(({ source }) => !source.startsWith("Wide")),
  };

  const original = structuredClone(graph);
  expect(packComponents(compact).nodes).not.toEqual(compact.nodes);
  expect(packComponents(graph)).toEqual(original);
});
