import type { OntologyEdge, OntologyGraphModel, OntologyNode } from "./ontologyGraph";

type Rect = { x: number; y: number; w: number; h: number };

type Candidate = { offset: number; size: number; order: number };

/** ELK's padding around the drawing, in card units. */
const LAYOUT_PADDING = 20;

/** The least gap between disconnected groups of types after packing, in card units. */
const COMPONENT_GAP = 40;

/** The packing grid, in card units. */
const PACK_STEP = 10;

/** Bound optional packing work and memory across the whole drawing. */
const MAX_GRID_WORK = 4_000_000;

const MAX_RECT_PAIRS = 400_000;

/** The canvas's usual width over height; packing keeps the drawing near it, so it fits large. */
const VIEW_ASPECT = 1.6;

function boundsOf(rects: readonly Rect[]): Rect {
  const x = Math.min(...rects.map((r) => r.x));
  const y = Math.min(...rects.map((r) => r.y));

  return {
    x,
    y,
    w: Math.max(...rects.map((r) => r.x + r.w)) - x,
    h: Math.max(...rects.map((r) => r.y + r.h)) - y,
  };
}

function candidateSpan(
  axis: "x" | "y",
  box: Rect,
  placed: Rect,
  own: readonly Rect[],
  step: number,
) {
  const dimension = axis === "x" ? "w" : "h";
  const start = placed[axis];
  const end = start + placed[dimension];
  const from = start - box[dimension] - COMPONENT_GAP;
  const gridCount = Math.floor((end + COMPONENT_GAP - from) / step) + 1;

  return {
    count: gridCount + 2,
    candidates: (): Candidate[] => {
      const positions = Array.from({ length: gridCount }, (_, i) => from + i * step);
      positions.push(start, end - box[dimension]);

      // Search in coordinate order and retain the original order for score ties.
      return positions
        .map((position, order) => {
          const offset = position - box[axis];
          const min = Math.min(start, box[axis] + offset);
          let max = end;

          for (const r of own) {
            const shifted = r[axis] + offset;
            max = Math.max(max, shifted + r[dimension]);
          }

          return { offset, size: max - min, order };
        })
        .sort((a, b) => a.offset - b.offset);
    },
  };
}

function firstCandidate(
  candidates: readonly Candidate[],
  start: number,
  size: number,
  boundary: number,
  leadingEdge: boolean,
) {
  let low = 0;
  let high = candidates.length;

  while (low < high) {
    const middle = (low + high) >>> 1;
    const shifted = start + candidates[middle].offset;

    if (
      leadingEdge ? shifted - COMPONENT_GAP >= boundary : shifted + size + COMPONENT_GAP > boundary
    )
      high = middle;
    else low = middle + 1;
  }

  return low;
}

function findPlacement(
  xs: readonly Candidate[],
  ys: readonly Candidate[],
  own: readonly Rect[],
  obstacles: readonly Rect[],
) {
  const stride = xs.length + 1;
  const changes = new Int32Array(stride * (ys.length + 1));

  // Each pair blocks one rectangle of candidate translations. Record its four
  // corners so a prefix sum can recover collision counts for the whole grid.
  for (const r of own) {
    for (const o of obstacles) {
      const xStart = firstCandidate(xs, r.x, r.w, o.x, false);
      const xEnd = firstCandidate(xs, r.x, r.w, o.x + o.w, true);

      if (xStart === xEnd) continue;
      const yStart = firstCandidate(ys, r.y, r.h, o.y, false);
      const yEnd = firstCandidate(ys, r.y, r.h, o.y + o.h, true);

      if (yStart === yEnd) continue;

      changes[yStart * stride + xStart]++;
      changes[yStart * stride + xEnd]--;
      changes[yEnd * stride + xStart]--;
      changes[yEnd * stride + xEnd]++;
    }
  }

  const active = new Int32Array(xs.length);
  let best: { dx: number; dy: number; cost: number; order: number } | undefined;

  for (let row = 0; row < ys.length; row++) {
    const y = ys[row];
    let blocked = 0;

    for (let column = 0; column < xs.length; column++) {
      active[column] += changes[row * stride + column];
      blocked += active[column];

      if (blocked > 0) continue;
      const x = xs[column];
      // The side that limits the zoom, then the area, so ties pick the tightest spot.
      const cost = Math.max(x.size, y.size * VIEW_ASPECT) + (x.size * y.size) / 1e6;
      const order = y.order * xs.length + x.order;

      if (!best || cost < best.cost || (cost === best.cost && order < best.order))
        best = { dx: x.offset, dy: y.offset, cost, order };
    }
  }

  return best;
}

/**
 * ELK stacks disconnected groups of types in a row, which can leave a void
 * beside the largest one. This moves each smaller group with more than one
 * type, largest first, to the free spot at least COMPONENT_GAP clear of every
 * card and line already placed that keeps the drawing smallest at the
 * canvas's aspect. Lone types stay in ELK's packed grid.
 */
export function packComponents(graph: OntologyGraphModel): OntologyGraphModel {
  const root = new Map(graph.nodes.map((node) => [node.id, node.id]));

  const find = (id: string): string => {
    const parent = root.get(id) ?? id;

    return parent === id ? id : find(parent);
  };

  for (const edge of graph.edges)
    if (root.has(edge.source) && root.has(edge.target))
      root.set(find(edge.source), find(edge.target));

  const groups = new Map<string, OntologyNode[]>();

  for (const node of graph.nodes)
    groups.set(find(node.id), [...(groups.get(find(node.id)) ?? []), node]);

  const ordered = [...groups.values()].sort((a, b) => b.length - a.length);
  const moving = ordered.slice(1).filter((group) => group.length > 1);

  if (moving.length === 0) return graph;
  const movingIds = new Set(moving.flat().map((node) => node.id));
  const rect = (node: OntologyNode): Rect => ({ ...node.position, w: node.width, h: node.height });

  const segments = (edge: OntologyEdge): Rect[] =>
    (edge.points ?? []).slice(1).map((point, index) => {
      const from = (edge.points ?? [])[index];

      return {
        x: Math.min(from.x, point.x),
        y: Math.min(from.y, point.y),
        w: Math.abs(point.x - from.x),
        h: Math.abs(point.y - from.y),
      };
    });

  const obstacles: Rect[] = [
    ...graph.nodes.filter((node) => !movingIds.has(node.id)).map(rect),
    ...graph.edges.filter((edge) => !movingIds.has(edge.source)).flatMap(segments),
  ];

  const shifts = new Map<string, { dx: number; dy: number }>();
  let gridWork = 0;
  let rectPairs = 0;

  for (const [index, group] of moving.entries()) {
    const ids = new Set(group.map((node) => node.id));

    const own = [
      ...group.map(rect),
      ...graph.edges.filter((e) => ids.has(e.source)).flatMap(segments),
    ];

    const box = boundsOf(own);
    const placed = boundsOf(obstacles);

    rectPairs += own.length * obstacles.length;

    if (rectPairs > MAX_RECT_PAIRS) return graph;

    // Reserve work for the remaining groups. A coarser grid still tests both flush positions.
    const remainingWork = MAX_GRID_WORK - gridWork;
    const fairShare = remainingWork / (moving.length - index);
    let best: ReturnType<typeof findPlacement>;

    for (let step = PACK_STEP; step <= COMPONENT_GAP; step *= 2) {
      const xs = candidateSpan("x", box, placed, own, step);
      const ys = candidateSpan("y", box, placed, own, step);
      const work = (xs.count + 1) * (ys.count + 1) + (xs.count + ys.count) * own.length;
      const allowance = step === COMPONENT_GAP ? remainingWork : fairShare;

      if (work > allowance) continue;

      gridWork += work;
      best = findPlacement(xs.candidates(), ys.candidates(), own, obstacles);
      break;
    }

    // Earlier moves may occupy a later group's original spot. Fall back to the whole ELK layout.
    if (!best) return graph;

    for (const r of own) obstacles.push({ ...r, x: r.x + best.dx, y: r.y + best.dy });

    for (const id of ids) shifts.set(id, best);
  }

  // Moving a group can leave the old origin empty; start the drawing at ELK's padding again.
  const moved = graph.nodes.map((node) => {
    const { dx, dy } = shifts.get(node.id) ?? { dx: 0, dy: 0 };

    return { x: node.position.x + dx, y: node.position.y + dy };
  });

  const originX = Math.min(...moved.map((point) => point.x)) - LAYOUT_PADDING;
  const originY = Math.min(...moved.map((point) => point.y)) - LAYOUT_PADDING;

  const shift = (id: string) => {
    const { dx, dy } = shifts.get(id) ?? { dx: 0, dy: 0 };

    return { dx: dx - originX, dy: dy - originY };
  };

  return {
    nodes: graph.nodes.map((node) => ({
      ...node,
      position: { x: node.position.x + shift(node.id).dx, y: node.position.y + shift(node.id).dy },
    })),
    edges: graph.edges.map((edge) => ({
      ...edge,
      points: edge.points?.map((point) => ({
        x: point.x + shift(edge.source).dx,
        y: point.y + shift(edge.source).dy,
      })),
    })),
  };
}
