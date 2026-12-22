import { expect, it } from "vitest";

import {
  GLYPH,
  layoutMap,
  type LayoutInput,
  type LayoutNode,
  type MapLayout,
} from "./map-layout.ts";

const LAYOUT: LayoutInput = {
  width: 460,
  height: 260,
  nodes: [
    { id: "Area", radius: 30, label: "Areas" },
    { id: "Work", radius: 30, label: "Work items" },
    { id: "Release", radius: 17, label: "Releases" },
    { id: "Checklist", radius: 12, label: "Checklists" },
    { id: "Lonely", radius: 8, label: "Lonelies" },
  ],
  edges: [
    { a: "Area", b: "Work", links: 6 },
    { a: "Release", b: "Work", links: 1 },
    { a: "Checklist", b: "Release", links: 1 },
  ],
};

type Box = { left: number; right: number; top: number; bottom: number };

/** The circle and the name of every node, as boxes. */
function boxes(nodes: readonly LayoutNode[], layout: MapLayout) {
  return nodes.map((node) => {
    const at = layout.positions.get(node.id)!;
    const name = layout.labels.get(node.id);
    const half = (node.label.length * GLYPH) / 2;

    const circle: Box = {
      left: at.x - node.radius,
      right: at.x + node.radius,
      top: at.y - node.radius,
      bottom: at.y + node.radius,
    };

    return {
      circle,
      name: name && {
        left: name.x - half,
        right: name.x + half,
        top: name.y - 11,
        bottom: name.y + 3,
      },
    };
  });
}

const overlap = (a: Box, b: Box) =>
  a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;

function expectClear(input: LayoutInput, layout: MapLayout) {
  const drawn = boxes(input.nodes, layout).map(({ circle, name }) => [
    circle,
    ...(name ? [name] : []),
  ]);

  for (const box of drawn.flat()) {
    expect(box.left).toBeGreaterThanOrEqual(0);
    expect(box.right).toBeLessThanOrEqual(input.width);
    expect(box.top).toBeGreaterThanOrEqual(0);
    expect(box.bottom).toBeLessThanOrEqual(input.height);
  }

  drawn.forEach((one, at) => {
    for (const other of drawn.slice(at + 1))
      for (const a of one) for (const b of other) expect(overlap(a, b)).toBe(false);
  });
}

it("lays the map out the same way every time", () => {
  const first = layoutMap(LAYOUT);
  const second = layoutMap(LAYOUT);

  expect([...second.positions]).toEqual([...first.positions]);
  expect([...second.labels]).toEqual([...first.labels]);
});

it.each([
  [460, 260],
  [560, 260],
  [360, 240],
])("keeps every node and name apart and inside a box of %d by %d", (width, height) => {
  const layout = layoutMap({ ...LAYOUT, width, height });

  expect(layout.labels.size).toBe(LAYOUT.nodes.length);
  expectClear({ ...LAYOUT, width, height }, layout);
});

it("draws a node that links with nothing, and spreads the nodes when none does", () => {
  expect(layoutMap(LAYOUT).positions.has("Lonely")).toBe(true);

  const layout = layoutMap({ ...LAYOUT, edges: [] });
  const ys = LAYOUT.nodes.map((node) => layout.positions.get(node.id)!.y);

  expect(Math.max(...ys) - Math.min(...ys)).toBeGreaterThan(40);
  expectClear(LAYOUT, layout);
});

it("leaves out the smallest nodes' names when the box cannot hold them all", () => {
  const nodes = Array.from({ length: 24 }, (_, index) => ({
    id: `T${index}`,
    radius: 30 - index,
    label: `Member type number ${index}`,
  }));

  const edges = nodes.flatMap((a, i) =>
    nodes.slice(i + 1, i + 4).map((b) => ({ a: a.id, b: b.id, links: i + 1 })),
  );

  const layout = layoutMap({ width: 460, height: 260, nodes, edges });

  expect(layout.positions.size).toBe(nodes.length);
  expect(layout.labels.size).toBeLessThan(nodes.length);
  // The names it keeps are the largest nodes'.
  expect([...layout.labels.keys()]).toEqual(
    nodes.slice(0, layout.labels.size).map((node) => node.id),
  );
});

it("draws a node without its name when the name is wider than the box", () => {
  const layout = layoutMap({
    width: 380,
    height: 260,
    nodes: [{ id: "wide", radius: 20, label: "Long name ".repeat(30) }],
    edges: [],
  });

  expect(layout.positions.has("wide")).toBe(true);
  expect(layout.labels.has("wide")).toBe(false);
});
