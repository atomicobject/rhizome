// The system map: one connectivity read over the product model's system kinds, then pure
// functions that turn it into nodes, edges and regions for system-map.tsx to draw. Every edge is a
// typed reference field the ontology already resolves (workspace.fields[].links), so the map needs
// no artifact of its own and stays current with the model YAML.
import { useQuery } from "@tanstack/react-query";
import { graphql } from "@rhizome/kit";
import { inProduct } from "./decisions.ts";
import { refKey } from "./knowledge.ts";
import type { Ref } from "./knowledge.ts";
import { MODEL_PARENT, incompleteModelRoots, kindLabel, readModelMembership } from "./lenses.ts";
import { kindOf, rootOf } from "./model.ts";

/** Kinds the map reads; others never appear on it. */
const MAP_KINDS = [
  "boundary",
  "node",
  "connection",
  "service",
  "worker-job",
  "agent",
  "event",
  "timer",
  "collection",
  "app",
  "screen",
  "user",
  "non-user",
];
const REF = "ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }";
const LINK_REF = "ref { notePath fragment typeName }";
// Scalar fields drawn on the map when a kind has them.
const SCALARS = [
  "v_kind",
  "v_horizon",
  "v_status",
  "v_products",
  "v_label",
  "v_protocol",
  "v_route",
];

export type MapRecord = {
  key: string;
  kind: string;
  title: string;
  id?: string | null;
  ref: Ref;
  scalar: Record<string, unknown>;
  products?: string[];
  /** Resolved links by authored field name (`service`, `sources`, `from`...). */
  links: Record<string, string[]>;
};
export type ModelGraph = {
  records: Map<string, MapRecord>;
  incomplete: ReturnType<typeof incompleteModelRoots>;
};

const keyOf = (r: { notePath: string; fragment?: string | null }) =>
  `${r.notePath}#${r.fragment ?? ""}`;
const fieldName = (gql: string) =>
  gql.replace(/^v_/, "").replace(/_5f_/g, "_").replace(/_2d_/g, "-");

type Raw = {
  title: string;
  aoValue?: string | null;
  ref: Ref;
  workspace?: {
    parentRef?: Pick<Ref, "notePath" | "fragment" | "typeName"> | null;
    fields?: {
      name: string;
      links: {
        resolved: boolean;
        ref?: { notePath: string; fragment?: string | null; typeName?: string | null } | null;
      }[];
    }[];
  } | null;
} & Record<string, unknown>;

async function readGraph(): Promise<ModelGraph> {
  const schema = await graphql<{
    __type: { possibleTypes: { name: string; fields: { name: string }[] }[] } | null;
  }>(`
    {
      __type(name: "AOKBModelRecord") {
        possibleTypes {
          name
          fields {
            name
          }
        }
      }
    }
  `);
  // Every origin of each map kind (`single`, or `product` and `account`).
  const types = (schema.__type?.possibleTypes ?? []).filter((t) =>
    MAP_KINDS.includes(kindOf(t.name)),
  );
  if (!types.length) return { records: new Map(), incomplete: [] };
  const data = await graphql<Record<string, Raw[]>>(`{ ${types
    .map((t) => {
      const has = new Set(t.fields.map((f) => f.name));
      const fields = [...SCALARS, "aoProductTags"].filter((f) => has.has(f)).join(" ");
      return `${rootOf(t.name)}(first: 1000) { title aoValue ${REF} ${fields}
          workspace { fields { name links { resolved ${LINK_REF} } } ${MODEL_PARENT} } }`;
    })
    .join("\n")} }`);
  const membership = await readModelMembership(Object.values(data).flat());
  const records = new Map<string, MapRecord>();
  types.forEach((t) => {
    for (const r of data[rootOf(t.name)] ?? []) {
      const links: Record<string, string[]> = {};
      for (const f of r.workspace?.fields ?? []) {
        const targets = f.links.filter((l) => l.resolved && l.ref).map((l) => keyOf(l.ref!));
        if (targets.length) links[fieldName(f.name)] = targets;
      }
      const scalar = Object.fromEntries(
        SCALARS.filter((s) => s in r).map((s) => [s.slice(2), r[s]]),
      );
      records.set(keyOf(r.ref), {
        key: keyOf(r.ref),
        kind: kindOf(t.name),
        title: r.title,
        id: r.aoValue,
        ref: r.ref,
        scalar,
        products: membership.get(refKey(r.ref)),
        links,
      });
    }
  });
  return { records, incomplete: incompleteModelRoots(data) };
}

/** The product model's system kinds with every resolved reference between them. */
export function useModelGraph() {
  return useQuery({ queryKey: ["ao-kb", "model-graph"], queryFn: readGraph });
}

export type MapFilter = { product?: string; horizon?: string; includeUntagged?: boolean };
function visible(r: MapRecord, f: MapFilter) {
  if (!inProduct(r.products, f.product ?? "", f.includeUntagged)) return false;
  if (f.horizon && typeof r.scalar.horizon === "string" && r.scalar.horizon !== f.horizon)
    return false;
  return true;
}

/** What system-map.tsx draws and sizes. A node is a box in a column; `rows` lists records it holds
 * (the agents a node runs, an app's screens). `soft` marks what is not settled or not due yet. */
export type MapRow = { rec: MapRecord; shape: string; soft: boolean };
export type MapNode = {
  id: string;
  col: number;
  /** A one-line node this tall (an event, a user); otherwise a card whose title may wrap. */
  line?: number;
  group?: string;
  rec?: MapRecord;
  title: string;
  shape: string;
  soft: boolean;
  rows?: MapRow[];
};
export type MapEdge = {
  id: string;
  from: string;
  to: string;
  label?: string;
  /** The end whose card lists `label` as a row, where the line meets it. */
  listed?: string;
  title: string;
  soft: boolean;
  rec?: MapRecord;
};
/** A labelled area: around named nodes, or a band across whole columns. */
export type MapRegion = {
  id: string;
  label: string;
  rec?: MapRecord;
  nodes?: string[];
  cols?: [number, number];
};
export type MapModel = {
  nodes: MapNode[];
  edges: MapEdge[];
  regions: MapRegion[];
  cols: number;
  /** The widest space between columns worth having; a narrow page gets less. */
  gap: number;
  /** See `LOptions.slack` and `alignTop` in map-layout.ts. */
  slack?: number;
  alignTop?: boolean;
  /** Records drawn, for the section count. */
  count: number;
};

const LINE_H = 32;
/** The most columns the systems map takes, so it fits a page beside the sidebar. */
const MAX_COLS = 5;
/** Not settled (`status: open`) or not due yet (`horizon: near` or `later`): drawn dashed. */
const soft = (r: MapRecord) =>
  r.scalar.status === "open" || r.scalar.horizon === "later" || r.scalar.horizon === "near";
/** What a record is, for its icon: a node goes by its own kind (actor, database, worker...). */
const shapeOf = (r: MapRecord) => (r.kind === "node" ? String(r.scalar.kind ?? "node") : r.kind);
const node = (r: MapRecord, col: number, extra: Partial<MapNode> = {}): MapNode => ({
  id: r.key,
  col,
  rec: r,
  title: r.title,
  shape: shapeOf(r),
  soft: soft(r),
  ...extra,
});
const row = (r: MapRecord): MapRow => ({ rec: r, shape: shapeOf(r), soft: soft(r) });

/** Longest path from each key to a sink, over `next`; a cycle's closing edge counts for nothing. */
function depths(keys: string[], next: Map<string, string[]>) {
  const depth = new Map<string, number>(),
    open = new Set<string>();
  const visit = (k: string): number => {
    if (depth.has(k)) return depth.get(k)!;
    if (open.has(k)) return -1;
    open.add(k);
    const d = Math.max(0, ...(next.get(k) ?? []).map((n) => visit(n) + 1));
    (open.delete(k), depth.set(k, d));
    return d;
  };
  keys.forEach(visit);
  return depth;
}
const pushTo = (m: Map<string, string[]>, k: string, v: string) =>
  void (m.get(k)?.push(v) ?? m.set(k, [v]));

export type Connection = {
  rec: MapRecord;
  from: MapRecord;
  to: MapRecord;
  carries: string;
  protocol: string;
};
/** The model's connections whose two ends are both on the map, for the table under it. */
export function connectionsOf(g: ModelGraph, f: MapFilter): Connection[] {
  const all = new Map([...g.records.values()].filter((r) => visible(r, f)).map((r) => [r.key, r]));
  return [...all.values()].flatMap((c) => {
    const from = all.get(c.links.from?.[0] ?? ""),
      to = all.get(c.links.to?.[0] ?? "");
    return c.kind === "connection" && from && to
      ? [
          {
            rec: c,
            from,
            to,
            carries: String(c.scalar.label ?? ""),
            protocol: String(c.scalar.protocol ?? ""),
          },
        ]
      : [];
  });
}

/** Systems and integrations. The boundary with the most nodes is the hub, drawn as a band of
 * columns that follow its own connections left to right. Every other node sits to the left when
 * it starts the exchange and to the right when the hub calls it, inside its boundary's region,
 * and lists what crosses on each of its lines. An agent is listed in the node that hosts its
 * service. */
export function architectureMap(g: ModelGraph, f: MapFilter, opts: { agents: boolean }): MapModel {
  const all = [...g.records.values()].filter((r) => visible(r, f));
  const of = (kind: string) => all.filter((r) => r.kind === kind);
  const nodes = of("node"),
    boundaries = of("boundary");
  const boundaryOf = (n: MapRecord) => boundaries.find((b) => n.links.boundary?.includes(b.key));
  const size = (b: MapRecord) => nodes.filter((n) => boundaryOf(n) === b).length;
  const hub = [...boundaries].sort((a, b) => size(b) - size(a))[0];
  const inHub = (n: MapRecord) => !hub || boundaryOf(n) === hub;
  const conns = connectionsOf(g, f).filter((c) => c.from.kind === "node" && c.to.kind === "node");

  // Hub columns: each node as far right as its own connections allow.
  const hubNodes = nodes.filter(inHub);
  const next = new Map<string, string[]>();
  for (const c of conns) if (inHub(c.from) && inHub(c.to)) pushTo(next, c.from.key, c.to.key);
  const depth = depths(
    hubNodes.map((n) => n.key),
    next,
  );
  const deepest = Math.max(0, ...depth.values());
  const layer = (n: MapRecord) => deepest - (depth.get(n.key) ?? 0);

  // Outside nodes go left or right, whichever keeps their lines shorter: one that starts the
  // exchange belongs on the left, one the hub calls on the right, and outside nodes that talk to
  // each other stay on one side. Two passes let the second rule see the first one's answer.
  const outside = nodes.filter((n) => !inHub(n));
  const side = new Map<string, "l" | "r">();
  const cost = (n: MapRecord, s: "l" | "r") =>
    conns.reduce((sum, c) => {
      const other = c.from === n ? c.to : c.to === n ? c.from : undefined;
      if (!other) return sum;
      if (!inHub(other))
        return sum + (side.has(other.key) && side.get(other.key) !== s ? deepest + 1 : 0);
      const crossed = s === "l" ? layer(other) : deepest - layer(other);
      return sum + crossed + ((c.from === n) === (s === "l") ? 0 : 1.5);
    }, 0);
  for (let pass = 0; pass < 2; pass++)
    for (const n of outside) side.set(n.key, cost(n, "l") < cost(n, "r") ? "l" : "r");
  const agents = opts.agents ? of("agent") : [];
  const hostOf = (a: MapRecord) =>
    nodes.find((n) => a.links.service?.some((s) => n.links.hosts?.includes(s)));
  const loose = agents.filter((a) => !hostOf(a));
  const leftCols = outside.some((n) => side.get(n.key) === "l") ? 1 : 0;
  const hasRight = outside.some((n) => side.get(n.key) !== "l") || loose.length > 0;

  // More hub columns than the page has room for: the two neighbouring columns with the fewest
  // nodes share one, and a connection between them runs down it.
  const hubCol = new Map(hubNodes.map((n) => [n.key, layer(n)]));
  let hubCols = deepest + 1;
  const sizeAt = (c: number) => [...hubCol.values()].filter((v) => v === c || v === c + 1).length;
  while (hubCols > Math.max(1, MAX_COLS - leftCols - (hasRight ? 1 : 0))) {
    let at = 0;
    for (let c = 1; c + 1 < hubCols; c++) if (sizeAt(c) < sizeAt(at)) at = c;
    for (const [key, c] of hubCol) if (c > at) hubCol.set(key, c - 1);
    hubCols--;
  }
  const rightCol = leftCols + hubCols;
  const colOf = (n: MapRecord) =>
    inHub(n) ? leftCols + hubCol.get(n.key)! : side.get(n.key) === "l" ? 0 : rightCol;

  const drawn: MapNode[] = nodes.map((n) => {
    const hosted = agents.filter((a) => hostOf(a) === n);
    const b = boundaryOf(n);
    return node(n, colOf(n), {
      rows: hosted.length ? hosted.map(row) : undefined,
      group: inHub(n) ? undefined : `${b?.key ?? "none"}@${colOf(n)}`,
    });
  });
  drawn.push(...loose.map((a) => node(a, rightCol, { group: "agents" })));

  const regions: MapRegion[] = [];
  if (hub && hubNodes.length)
    regions.push({
      id: hub.key,
      label: hub.title,
      rec: hub,
      cols: [leftCols, leftCols + hubCols - 1],
    });
  for (const group of new Set(drawn.flatMap((n) => (n.group ? [n.group] : [])))) {
    const members = drawn.filter((n) => n.group === group);
    const b = members[0].rec && boundaryOf(members[0].rec);
    if (group === "agents")
      regions.push({
        id: group,
        label: "Agents with no host recorded",
        nodes: members.map((n) => n.id),
      });
    else if (b)
      regions.push({ id: group, label: b.title, rec: b, nodes: members.map((n) => n.id) });
  }
  const edges = conns.map((c): MapEdge => ({
    id: c.rec.key,
    from: c.from.key,
    to: c.to.key,
    label: c.carries || c.protocol || undefined,
    listed: inHub(c.from) === inHub(c.to) ? undefined : inHub(c.from) ? c.to.key : c.from.key,
    title: `${c.from.title} → ${c.to.title}${c.carries ? `: ${c.carries}` : ""}${c.protocol ? ` (${c.protocol})` : ""}`,
    soft: soft(c.rec),
    rec: c.rec,
  }));
  return {
    nodes: drawn,
    edges,
    regions,
    cols: rightCol + (hasRight ? 1 : 0),
    gap: 64,
    slack: 16,
    alignTop: true,
    count: drawn.length + agents.length - loose.length,
  };
}

/** What starts each agent and job, and what they emit, read left to right: an event or timer,
 * the agent or job it starts, the events that emits, and whatever those start in turn. */
export function eventMap(g: ModelGraph, f: MapFilter): MapModel & { idle: MapRecord[] } {
  const all = [...g.records.values()].filter((r) => visible(r, f));
  const of = (kind: string) => all.filter((r) => r.kind === kind);
  const has = new Map(all.map((r) => [r.key, r]));
  const actors = [...of("agent"), ...of("worker-job"), ...of("service")];
  const pairs: [string, string, string][] = [];
  for (const a of actors) {
    for (const e of [...(a.links.events ?? []), ...(a.links.timers ?? [])])
      if (has.has(e)) pairs.push([e, a.key, "starts"]);
    for (const e of a.links.emits ?? []) if (has.has(e)) pairs.push([a.key, e, "emits"]);
  }
  const touched = [...new Set(pairs.flatMap(([a, b]) => [a, b]))];
  const next = new Map<string, string[]>();
  for (const [a, b] of pairs) pushTo(next, a, b);
  const depth = depths(touched, next);
  const deepest = Math.max(0, ...depth.values());
  const nodes = touched.map((k) => {
    const r = has.get(k)!;
    return node(r, deepest - depth.get(k)!, {
      line: r.kind === "event" || r.kind === "timer" ? LINE_H : undefined,
    });
  });
  const edges = pairs.map(([a, b, verb]): MapEdge => ({
    id: `${a}>${b}`,
    from: a,
    to: b,
    title: `${has.get(a)!.title} ${verb} ${has.get(b)!.title}`,
    soft: soft(has.get(a)!) || soft(has.get(b)!),
  }));
  return {
    nodes,
    edges,
    regions: [],
    cols: deepest + 1,
    gap: 56,
    count: nodes.length,
    idle: of("event").filter((e) => !depth.has(e.key)),
  };
}

/** Who uses what: users on the left, each app they use on the right with its screens listed. */
export function peopleMap(g: ModelGraph, f: MapFilter): MapModel {
  const all = [...g.records.values()].filter((r) => visible(r, f));
  const of = (kind: string) => all.filter((r) => r.kind === kind);
  const apps = of("app"),
    screens = of("screen"),
    users = of("user");
  const nodes: MapNode[] = users.map((u) => node(u, 0, { line: 36 }));
  const edges: MapEdge[] = [];
  for (const app of apps) {
    const inside = screens.filter((s) => s.links.app?.includes(app.key));
    nodes.push(node(app, 1, { rows: inside.map(row) }));
    for (const u of users)
      if (app.links.users?.includes(u.key))
        edges.push({
          id: `${u.key}>${app.key}`,
          from: u.key,
          to: app.key,
          title: `${u.title} uses ${app.title}`,
          soft: soft(app),
        });
  }
  const loose = screens.filter((s) => !apps.some((a) => s.links.app?.includes(a.key)));
  if (loose.length)
    nodes.push({
      id: "loose-screens",
      col: 1,
      title: "Screens with no app",
      shape: "app",
      soft: true,
      rows: loose.map(row),
    });
  return {
    nodes,
    edges,
    regions: [],
    cols: 2,
    gap: 120,
    slack: 20,
    count: users.length + apps.length + screens.length,
  };
}

export const MAPS = [
  { value: "architecture", label: "Systems & integrations" },
  { value: "events", label: "Agents & events" },
  { value: "people", label: "People & screens" },
];
export { kindLabel };
