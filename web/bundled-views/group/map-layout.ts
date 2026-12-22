// Positions for the Overview map (SPEC-0117 US1). Pure and deterministic: the
// same input always yields the same positions, with no randomness.
//
// Nodes get a small force layout seeded on a golden-angle spiral. It is turned
// several ways, and each turn is spread over the box: a node needs room for its
// circle and its one-line name together, so the largest take theirs first and
// the rest settle beside them. The turn whose lines pass under the fewest nodes
// and names is kept. When the box cannot hold every name, the smallest nodes go
// without. A name sits below or above its node, where fewer lines cross it.

export type LayoutNode = {
  id: string;
  radius: number;
  label: string;
};

export type LayoutEdge = { a: string; b: string; links: number };

export type LayoutInput = {
  width: number;
  height: number;
  /** Most notes first: a crowded map drops the last labels. */
  nodes: readonly LayoutNode[];
  edges: readonly LayoutEdge[];
};

export type Point = { x: number; y: number };

export type MapLayout = {
  positions: ReadonlyMap<string, Point>;
  /** The middle of each label's baseline; a node without one has no room for it. */
  labels: ReadonlyMap<string, Point>;
};

const ITERATIONS = 300;

/** Average glyph width at the map's 13px label, generous so a box covers the drawn text. */
export const GLYPH = 6.8;

/** A label's line, and the gap between it and its node. */
const LINE = 16;

const LABEL_GAP = 4;

/** Clear space kept around a node and its label, and inside the box. */
const PAD = 3;

/** The share of the box that nodes and names may fill. */
const FULL = 0.65;

/** How finely `settle` looks for free room, in pixels. */
const STEP = 6;

const labelWidth = (label: string) => label.length * GLYPH;

/** Half of the room a node takes, its label included. The node sits in the middle, so either side can hold the label. */
function room(node: LayoutNode, labelled: boolean) {
  return {
    x: Math.max(node.radius, labelled ? labelWidth(node.label) / 2 : 0) + PAD,
    y: node.radius + (labelled ? (LINE + LABEL_GAP) / 2 : 0) + PAD,
  };
}

function forces(nodes: readonly LayoutNode[], edges: readonly LayoutEdge[], size: number) {
  const golden = Math.PI * (3 - Math.sqrt(5));

  const points = nodes.map((_, index) => {
    const reach = 40 * Math.sqrt(index + 0.5);

    return { x: reach * Math.cos(index * golden), y: reach * Math.sin(index * golden) };
  });

  const index = new Map(nodes.map((node, at) => [node.id, at]));
  const k = (size / Math.sqrt(Math.max(nodes.length, 1))) * 0.8;

  for (let step = 0; step < ITERATIONS; step++) {
    const limit = 18 * (1 - step / ITERATIONS) + 0.4;
    const shift = points.map((point) => ({ x: -point.x * 0.2, y: -point.y * 0.2 }));

    const pull = (from: number, to: number, strength: (distance: number) => number) => {
      const dx = points[from].x - points[to].x;
      const dy = points[from].y - points[to].y;
      const distance = Math.hypot(dx, dy) || 0.01;
      const force = strength(distance) / distance;
      shift[from].x += dx * force;
      shift[from].y += dy * force;
      shift[to].x -= dx * force;
      shift[to].y -= dy * force;
    };

    for (let a = 0; a < nodes.length; a++)
      for (let b = a + 1; b < nodes.length; b++) pull(a, b, (distance) => (k * k) / distance);

    for (const edge of edges) {
      const a = index.get(edge.a);
      const b = index.get(edge.b);

      if (a !== undefined && b !== undefined && a !== b)
        pull(
          a,
          b,
          (distance) =>
            -((distance * distance) / k) * (0.2 + Math.log10(edge.links + 1) / 4) * 0.35,
        );
    }

    points.forEach((point, at) => {
      const length = Math.hypot(shift[at].x, shift[at].y) || 1;
      point.x += (shift[at].x / length) * Math.min(length, limit);
      point.y += (shift[at].y / length) * Math.min(length, limit);
    });
  }

  return points;
}

/** The drawing turned by `angle`, and mirrored when asked. */
const turned = (points: readonly Point[], angle: number, mirror: boolean): Point[] =>
  points.map(({ x, y }) => ({
    x: (mirror ? -1 : 1) * (x * Math.cos(angle) - y * Math.sin(angle)),
    y: x * Math.sin(angle) + y * Math.cos(angle),
  }));

/**
 * Spread the points over the box, each node's room inside it. Half by distance
 * and half by order: a tight cluster opens up, and neighbors stay neighbors.
 */
function spread(points: Point[], rooms: readonly Point[], width: number, height: number) {
  for (const [axis, size] of [
    ["x", width],
    ["y", height],
  ] as const) {
    const order = points.map((_, at) => at).sort((a, b) => points[a][axis] - points[b][axis]);
    const low = points[order[0]]?.[axis] ?? 0;
    const span = (points[order[order.length - 1]]?.[axis] ?? 0) - low;

    const shares = order.map((at, place) =>
      span > 1 ? ((points[at][axis] - low) / span + place / (order.length - 1)) / 2 : 0.5,
    );

    order.forEach((at, place) => {
      const inside = Math.max(size - 2 * rooms[at][axis], 0);
      points[at][axis] = rooms[at][axis] + shares[place] * inside;
    });
  }
}

/**
 * Give each node, the largest first, the free room nearest its point. False
 * when some node has none left; it then stays where it was drawn.
 */
function settle(points: Point[], rooms: readonly Point[], width: number, height: number) {
  const taken: number[] = [];
  let clear = true;

  const free = (x: number, y: number, room: Point) =>
    taken.every(
      (other) =>
        Math.abs(points[other].x - x) >= rooms[other].x + room.x ||
        Math.abs(points[other].y - y) >= rooms[other].y + room.y,
    );

  points.forEach((point, at) => {
    const room = rooms[at];

    if (!free(point.x, point.y, room)) {
      let best: Point | null = null;
      let near = Infinity;

      for (let x = room.x; x <= width - room.x; x += STEP) {
        for (let y = room.y; y <= height - room.y; y += STEP) {
          const away = (point.x - x) ** 2 + (point.y - y) ** 2;

          if (away < near && free(x, y, room)) {
            best = { x, y };
            near = away;
          }
        }
      }

      if (best) points[at] = best;
      else clear = false;
    }

    taken.push(at);
  });

  return clear;
}

/** Whether the line from `a` to `b` passes through a box around `at`. */
function crosses(at: Point, half: Point, a: Point, b: Point) {
  // Liang–Barsky clipping: some t in [0, 1] lies inside the box.
  let from = 0;
  let to = 1;

  for (const [step, slack] of [
    [a.x - b.x, a.x - at.x + half.x],
    [b.x - a.x, at.x + half.x - a.x],
    [a.y - b.y, a.y - at.y + half.y],
    [b.y - a.y, at.y + half.y - a.y],
  ]) {
    if (step === 0) {
      if (slack < 0) return false;
      continue;
    }

    if (step < 0) from = Math.max(from, slack / step);
    else to = Math.min(to, slack / step);

    if (from > to) return false;
  }

  return true;
}

/** The names to try first: all of them, or the largest nodes' that leave some of the box clear. */
function nameable(nodes: readonly LayoutNode[], width: number, height: number) {
  let used = 0;

  return nodes.flatMap((node) => {
    const half = room(node, true);
    used += 4 * half.x * half.y;

    return half.x * 2 <= width && used <= width * height * FULL ? [node.id] : [];
  });
}

const TURNS = 12;

type Line = { a: number; b: number; weight: number };

/** The turn that leaves the least on top of something else, and whether every node is clear. */
function place(
  drawn: readonly Point[],
  rooms: readonly Point[],
  lines: readonly Line[],
  width: number,
  height: number,
) {
  let best: { points: Point[]; cost: number; clear: boolean } | null = null;

  for (let turn = 0; turn < TURNS * 2; turn++) {
    const points = turned(drawn, (turn * Math.PI) / TURNS, turn >= TURNS);
    spread(points, rooms, width, height);
    const clear = settle(points, rooms, width, height);
    let cost = clear ? 0 : 1000;

    // Lines that pass under a node or its name.
    points.forEach((at, own) => {
      for (const { a, b, weight } of lines)
        if (a !== own && b !== own && crosses(at, rooms[own], points[a], points[b])) cost += weight;
    });

    if (best === null || cost < best.cost - 0.001) best = { points, cost, clear };
  }

  return best ?? { points: [], clear: true };
}

export function layoutMap({ width, height, nodes, edges }: LayoutInput): MapLayout {
  const drawn = forces(nodes, edges, Math.sqrt(width * height));
  const index = new Map(nodes.map((node, at) => [node.id, at]));

  const lines = edges.flatMap((edge): Line[] => {
    const a = index.get(edge.a);
    const b = index.get(edge.b);

    return a === undefined || b === undefined
      ? []
      : [{ a, b, weight: Math.log10(edge.links + 1) + 1 }];
  });

  const names = nameable(nodes, width, height);

  const attempt = () => {
    const named = new Set(names);
    const rooms = nodes.map((node) => room(node, named.has(node.id)));

    return { named, ...place(drawn, rooms, lines, width, height) };
  };

  let placed = attempt();

  while (!placed.clear && names.length > 0) {
    names.pop();
    placed = attempt();
  }

  const { named, points } = placed;
  const labels = new Map<string, Point>();

  nodes.forEach((node, at) => {
    if (!named.has(node.id)) return;
    const { x, y } = points[at];
    const half = { x: labelWidth(node.label) / 2, y: LINE / 2 };
    const reach = node.radius + LABEL_GAP / 2;

    // The room is centred on the node and its name, so the circle moves half a line the other way.
    const sides = [1, -1].map((side) => {
      const middle = y + side * reach;

      return {
        side,
        middle,
        crossed: lines
          .filter((line) => crosses({ x, y: middle }, half, points[line.a], points[line.b]))
          .reduce((sum, line) => sum + line.weight, 0),
      };
    });

    // Below unless the line above is clearly clearer, so names sit alike.
    const { side, middle } = sides[1].crossed + 1 < sides[0].crossed ? sides[1] : sides[0];
    points[at] = { x, y: y - (side * (LINE + LABEL_GAP)) / 2 };
    labels.set(node.id, { x, y: middle + 4.5 });
  });

  return { positions: new Map(nodes.map((node, at) => [node.id, points[at]])), labels };
}
