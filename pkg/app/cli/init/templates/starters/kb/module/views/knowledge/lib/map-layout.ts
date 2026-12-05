/** A small layered layout for the system maps. The caller chooses each node's column; this
 * orders the nodes in every column to keep lines from crossing, lines neighbours up, and routes
 * each edge as a curve between columns. An edge that skips columns passes between the nodes of
 * the columns it crosses; one between two nodes of a column is a short arrow when they end up
 * neighbours and a loop beside the column otherwise. Pure and kit-free, so
 * `node --experimental-strip-types` can import it. */

export type LNode = {
  id: string;
  col: number;
  h: number;
  /** Nodes sharing a group stay together in their column. */
  group?: string;
  /** Lines meet the node within this height from its top (a card's head); default: all of it. */
  portH?: number;
  /** Where the node's rows of lines start, from its top (see `LEdge.slot`); default: `portH`. */
  slotsAt?: number;
};
export type LEdge = {
  id: string;
  from: string;
  to: string;
  /** The line meets `node` (one of its ends) at a row of its own, `h` tall. A node's rows stack
   * from its `slotsAt`, in the order of where their lines go. */
  slot?: { node: string; h: number };
};
export type LOptions = {
  /** Width of each column, by column index. */
  colW: number[];
  /** Space between columns. */
  gap: number;
  nodeGap: number;
  groupGap: number;
  /** Space between two neighbours in a column that an arrow joins. */
  flatGap: number;
  top: number;
  /** Start every column at the top, rather than where its neighbours pull it. */
  alignTop?: boolean;
  /** The most empty space allowed between two neighbours in a column, beyond their gap. Unset:
   * a node may sit as far from its column neighbour as its connections pull it. */
  slack?: number;
};
export type Box = { x: number; y: number; w: number; h: number };
/** A line and its arrowhead, both as SVG paths. */
export type PlacedEdge = { id: string; d: string; tip: string };
export type Placed = {
  width: number;
  height: number;
  nodes: Map<string, Box>;
  edges: PlacedEdge[];
  /** Left edge and width of each column. */
  cols: { x: number; w: number }[];
  /** Vertical extent of everything in a column, lines passing through included. */
  extent: { top: number; bottom: number }[];
  /** Each node's rows of lines (`LEdge.slot`), top to bottom, measured from the node's top. */
  slots: Map<string, { edge: string; top: number; h: number }[]>;
};

type Item = LNode & { y: number; dummy?: boolean };
type Chain = { edge: LEdge; path: Item[]; reversed: boolean; same: boolean };

const THROUGH = 6; // height a passing line takes in a column
const EDGE = 12; // space kept beside the first and last column
const avg = (xs: number[]) => xs.reduce((a, b) => a + b, 0) / xs.length;
const push = <K, V>(m: Map<K, V[]>, k: K, v: V) => void (m.get(k)?.push(v) ?? m.set(k, [v]));
const mid = (it: Item) => it.y + it.h / 2;

/** Least-squares values that never decrease (pool adjacent violators). */
function isotonic(z: number[], w: number[]) {
  const blocks: { sum: number; w: number; n: number }[] = [];
  z.forEach((v, i) => {
    blocks.push({ sum: v * w[i], w: w[i], n: 1 });
    while (
      blocks.length > 1 &&
      blocks.at(-2)!.sum / blocks.at(-2)!.w > blocks.at(-1)!.sum / blocks.at(-1)!.w
    ) {
      const b = blocks.pop()!,
        a = blocks.at(-1)!;
      ((a.sum += b.sum), (a.w += b.w), (a.n += b.n));
    }
  });
  return blocks.flatMap((b) => Array<number>(b.n).fill(b.sum / b.w));
}

export function layout(nodes: LNode[], edges: LEdge[], o: LOptions): Placed {
  const count = o.colW.length;
  const items = new Map<string, Item>();
  const columns: Item[][] = Array.from({ length: count }, () => []);
  for (const n of nodes) {
    const it: Item = { ...n, y: 0 };
    (items.set(n.id, it), columns[n.col].push(it));
  }

  // Each edge becomes a chain of items, left to right, with a pass-through in every column it skips.
  const chains: Chain[] = [];
  for (const edge of edges) {
    const a = items.get(edge.from),
      b = items.get(edge.to);
    if (!a || !b || a === b) continue;
    if (a.col === b.col) {
      chains.push({ edge, path: [a, b], reversed: false, same: true });
      continue;
    }
    const reversed = a.col > b.col;
    const [l, r] = reversed ? [b, a] : [a, b];
    const path = [l];
    for (let c = l.col + 1; c < r.col; c++) {
      const d: Item = { id: `${edge.id}@${c}`, col: c, h: THROUGH, y: 0, dummy: true };
      (columns[c].push(d), path.push(d));
    }
    path.push(r);
    chains.push({ edge, path, reversed, same: false });
  }
  const left = new Map<Item, Item[]>(),
    right = new Map<Item, Item[]>();
  for (const c of chains)
    if (!c.same)
      for (let i = 0; i + 1 < c.path.length; i++)
        (push(right, c.path[i], c.path[i + 1]), push(left, c.path[i + 1], c.path[i]));

  // Ungrouped nodes of one column that an edge joins stay together too, the edge pointing down.
  const flat = chains.filter((c) => c.same);
  const joined = new Set(
    flat.flatMap((c) => [`${c.path[0].id}|${c.path[1].id}`, `${c.path[1].id}|${c.path[0].id}`]),
  );
  const head = new Map<Item, Item>(),
    level = new Map<Item, number>();
  const find = (it: Item): Item => (head.has(it) ? find(head.get(it)!) : it);
  for (const c of flat) {
    const [a, b] = c.path.map(find);
    if (a !== b && !c.path[0].group && !c.path[1].group) head.set(a, b);
  }
  for (let i = 0; i < flat.length; i++)
    for (const {
      path: [a, b],
    } of flat)
      if ((level.get(b) ?? 0) <= (level.get(a) ?? 0)) level.set(b, (level.get(a) ?? 0) + 1);

  // Order: sort each column by where its neighbours sit, a few sweeps each way.
  const rank = new Map<Item, number>();
  const index = () => columns.forEach((col) => col.forEach((it, i) => rank.set(it, i)));
  index();
  const reorder = (col: Item[], side: Map<Item, Item[]>) => {
    const v = new Map(
      col.map((it) => [
        it,
        side.get(it) ? avg(side.get(it)!.map((n) => rank.get(n)!)) : rank.get(it)!,
      ]),
    );
    const groups = new Map<string, Item[]>();
    for (const it of col) push(groups, it.group ?? `\0${find(it).id}`, it);
    const within = (a: Item, b: Item) =>
      (level.get(a) ?? 0) - (level.get(b) ?? 0) || v.get(a)! - v.get(b)!;
    const blocks = [...groups.values()].map((g) => ({
      items: g.sort(within),
      v: avg(g.map((it) => v.get(it)!)),
    }));
    blocks.sort((a, b) => a.v - b.v);
    col.splice(0, col.length, ...blocks.flatMap((b) => b.items));
  };
  for (let i = 0; i < 6; i++) {
    for (let c = 1; c < count; c++) (reorder(columns[c], left), index());
    for (let c = count - 2; c >= 0; c--) (reorder(columns[c], right), index());
  }

  // Height: stack each column, then pull every item toward its neighbours without reordering.
  const sep = (a: Item, b: Item) =>
    a.dummy && b.dummy
      ? 5
      : a.group !== b.group
        ? o.groupGap
        : a.dummy || b.dummy
          ? 9
          : joined.has(`${a.id}|${b.id}`)
            ? o.flatGap
            : o.nodeGap;
  const offsets = (col: Item[]) => {
    let s = 0;
    return col.map((it, i) => {
      const at = s;
      s += it.h + (i + 1 < col.length ? sep(it, col[i + 1]) : 0);
      return at;
    });
  };
  for (const col of columns) offsets(col).forEach((at, i) => (col[i].y = at));
  const place = (col: Item[], sides: Map<Item, Item[]>[]) => {
    const off = offsets(col);
    const near = col.map((it) => sides.flatMap((s) => s.get(it) ?? []));
    const z = col.map(
      (it, i) => (near[i].length ? avg(near[i].map(mid)) : mid(it)) - it.h / 2 - off[i],
    );
    const w = col.map((it, i) => (!near[i].length ? 0.05 : it.dummy ? 3 : 1));
    isotonic(z, w).forEach((v, i) => (col[i].y = v + off[i]));
    if (o.slack !== undefined)
      for (let i = 1; i < col.length; i++)
        col[i].y = Math.min(
          col[i].y,
          col[i - 1].y + col[i - 1].h + sep(col[i - 1], col[i]) + o.slack,
        );
  };
  for (let i = 0; i < 8; i++) {
    for (let c = 1; c < count; c++) place(columns[c], [left]);
    for (let c = count - 2; c >= 0; c--) place(columns[c], [right]);
  }
  for (const col of columns) place(col, [left, right]);
  const all = [...columns.flat()];
  for (const col of o.alignTop ? columns : [all]) {
    const shift = o.top - Math.min(...col.map((it) => it.y));
    if (Number.isFinite(shift)) for (const it of col) it.y = Math.round(it.y + shift);
  }

  // A flat edge is an arrow between neighbours, or a loop beside the column when others sit between.
  const adjacent = (c: Chain) => Math.abs(rank.get(c.path[0])! - rank.get(c.path[1])!) === 1;
  const loops = flat.filter((c) => !adjacent(c));
  const loopsIn = (col: number) => loops.filter((c) => c.path[0].col === col).length;
  const bulge = (k: number) => 22 + 8 * (k % 3);
  const margin = (col: number) => (loopsIn(col) ? bulge(Math.min(2, loopsIn(col) - 1)) + 8 : EDGE);
  const cols: { x: number; w: number }[] = [];
  let x = margin(0);
  o.colW.forEach((w, c) => {
    cols.push({ x, w });
    x += w + (c + 1 < count ? o.gap : 0);
  });
  const width = x + (count > 1 ? margin(count - 1) : EDGE);

  // Ports: the lines on one side of a node spread along it, in the order of where they go. A line
  // with a row of its own on the node meets it there instead.
  const ports = new Map<string, number>();
  const sides = new Map<string, { chain: Chain; other: Item }[]>();
  const rows = new Map<Item, { chain: Chain; other: Item; h: number }[]>();
  const outer = (it: Item) => (it.col === 0 ? "l" : "r");
  const meet = (c: Chain, it: Item, side: string, other: Item) =>
    c.edge.slot?.node === it.id && !c.same
      ? push(rows, it, { chain: c, other, h: c.edge.slot.h })
      : push(sides, `${it.id}|${side}`, { chain: c, other });
  for (const c of chains) {
    const [a, b] = [c.path[0], c.path.at(-1)!];
    if (!c.same) (meet(c, a, "r", c.path[1]), meet(c, b, "l", c.path.at(-2)!));
    else if (!adjacent(c)) (meet(c, a, outer(a), b), meet(c, b, outer(b), a));
  }
  for (const [key, list] of sides) {
    const it = items.get(key.slice(0, key.lastIndexOf("|")))!;
    list.sort((p, q) => mid(p.other) - mid(q.other));
    list.forEach((p, k) =>
      ports.set(
        `${p.chain.edge.id}|${it.id}`,
        it.y + (it.portH ?? it.h) * (0.1 + (0.8 * (k + 0.5)) / list.length),
      ),
    );
  }
  const slots: Placed["slots"] = new Map();
  for (const [it, list] of rows) {
    let top = it.slotsAt ?? it.portH ?? 0;
    list.sort((p, q) => mid(p.other) - mid(q.other));
    slots.set(
      it.id,
      list.map((p) => {
        const slot = { edge: p.chain.edge.id, top, h: p.h };
        ports.set(`${slot.edge}|${it.id}`, it.y + top + p.h / 2);
        top += p.h;
        return slot;
      }),
    );
  }
  const portY = (c: Chain, it: Item) => (it.dummy ? mid(it) : ports.get(`${c.edge.id}|${it.id}`)!);
  const tipX = (px: number, y: number, dir: number) => `M${px},${y} l${-7 * dir},-3.6 v7.2 z`;

  const placed: PlacedEdge[] = [];
  const loopAt = new Map<number, number>();
  for (const c of chains) {
    if (c.same && adjacent(c)) {
      // ponytail: two arrows between the same neighbours would overlap; offset them if a model has both.
      const [a, b] = c.path,
        px = cols[a.col].x + cols[a.col].w / 2,
        down = a.y < b.y;
      const [y1, y2] = down ? [a.y + a.h, b.y] : [a.y, b.y + b.h];
      placed.push({
        id: c.edge.id,
        d: `M${px},${y1} L${px},${y2}`,
        tip: `M${px},${y2} l-3.6,${down ? -7 : 7} h7.2 z`,
      });
      continue;
    }
    if (c.same) {
      const [a, b] = c.path,
        dir = outer(a) === "l" ? -1 : 1;
      const px = dir < 0 ? cols[a.col].x : cols[a.col].x + cols[a.col].w;
      const k = loopAt.get(a.col) ?? 0;
      loopAt.set(a.col, k + 1);
      const [y1, y2] = [portY(c, a), portY(c, b)];
      placed.push({
        id: c.edge.id,
        d: `M${px},${y1} C${px + dir * bulge(k)},${y1} ${px + dir * bulge(k)},${y2} ${px},${y2}`,
        tip: tipX(px, y2, -dir),
      });
      continue;
    }
    let d = "";
    c.path.forEach((it, i) => {
      const y = portY(c, it);
      const x1 = cols[it.col].x,
        x2 = x1 + cols[it.col].w;
      if (i === 0) d = `M${x2},${y}`;
      else {
        const prev = c.path[i - 1],
          py = portY(c, prev),
          px = cols[prev.col].x + cols[prev.col].w,
          half = (x1 - px) / 2;
        d += ` C${px + half},${py} ${x1 - half},${y} ${x1},${y}`;
        if (it.dummy) d += ` L${x2},${y}`;
      }
    });
    const end = c.reversed ? c.path[0] : c.path.at(-1)!;
    placed.push({
      id: c.edge.id,
      d,
      tip: tipX(
        c.reversed ? cols[end.col].x + cols[end.col].w : cols[end.col].x,
        portY(c, end),
        c.reversed ? -1 : 1,
      ),
    });
  }

  const boxOf = new Map<string, Box>();
  for (const n of nodes) {
    const it = items.get(n.id)!;
    boxOf.set(n.id, { x: cols[it.col].x, y: it.y, w: cols[it.col].w, h: it.h });
  }
  const extent = columns.map((col) => ({
    top: Math.min(...col.map((it) => it.y)),
    bottom: Math.max(...col.map((it) => it.y + it.h)),
  }));
  const height = Math.max(0, ...all.map((it) => it.y + it.h)) + 18;
  return { width, height, nodes: boxOf, edges: placed, cols, extent, slots };
}
