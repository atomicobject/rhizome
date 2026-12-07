// The Structure view's circle tree, built from the vault outline: areas, then child areas and
// concepts, plus an "Unfiled" circle. Every claim is drawn once, as a dot in its home concept or in
// its area's "Other claims" circle (`drawnClasses`), and circle area follows the dots inside, so a
// circle's figure on the canvas is the claims drawn in it. With every claim in scope at hand
// (`useClaimDots`) a dot is a claim. Past the cap the same picture comes from grouped counts
// (`drawnTallies`): a dot is a batch standing for up to `unit` claims of one health. An area too
// small to show the circles inside it draws all it holds as its own dots, the top-level circle
// the focus is in is drawn in full at a finer unit of its own, and a focused area or concept
// under the cap swaps its batches for its claims (`drawnTree`). Siblings pack largest first. Pure
// and kit-free so `node --test` can import it.
import { NO_KIND, cmp, isOpen } from "../lib/kinds.ts";
import type {
  AreaVM,
  ClaimDotVM,
  ConceptVM,
  DrawnClass,
  DrawnCounts,
  VaultOutline,
} from "../vault/model.ts";
import { pack, type View } from "./pack.ts";

export type NodeKind =
  | "root"
  | "area"
  | "concept"
  | "rest"
  | "unfiled"
  | "more"
  | "claim"
  | "batch";

/** A claim's standing, the colour of its dot. Derived from kind, confidence and contradicts links. */
export type Health = "risk" | "contested" | "hypothesis" | "validated" | "guess";

/**
 * The health mapping, in priority order: the first rule a claim meets is its health. Open and
 * closed follow the views' one rule (`isOpen`); a closed risk or question counts by its confidence.
 */
export const HEALTH: { id: Health; label: string; rule: string }[] = [
  { id: "risk", label: "Open risk", rule: "Kind risk, not closed" },
  {
    id: "contested",
    label: "Contested",
    rule: "Contradicts or is contradicted, or an open question",
  },
  { id: "hypothesis", label: "Hypothesis", rule: "Confidence hypothesis" },
  { id: "validated", label: "Validated", rule: "Confidence validated" },
  { id: "guess", label: "Guess or unrated", rule: "Confidence guess, or none recorded" },
];

export function healthOf(
  c: Pick<ClaimDotVM, "kind" | "confidence" | "contested" | "status">,
): Health {
  const open = isOpen(c);

  if (c.kind === "risk" && open) return "risk";

  if (c.contested || (c.kind === "question" && open)) return "contested";

  if (c.confidence === "hypothesis") return "hypothesis";

  if (c.confidence === "validated") return "validated";

  return "guess";
}

/** A claim's confidence, unless its health already says it ("Validated", not "Validated · validated"). */
export function extraConfidence(c: Pick<ClaimDotVM, "confidence">, health: Health): string | null {
  const conf = c.confidence ?? "";
  const said =
    (health === "validated" && conf === "validated") ||
    (health === "hypothesis" && conf === "hypothesis") ||
    (health === "guess" && (conf === "guess" || !conf));

  return said || !conf ? null : conf;
}

export type Tally = Record<Health, number>;

const emptyTally = (): Tally => ({ risk: 0, contested: 0, hypothesis: 0, validated: 0, guess: 0 });

export type StructNode = {
  /** Unique and stable: an area, concept or claim path, `<area>#rest`, `<parent>#more`, `#unfiled`, or a batch's `<circle>#<health><i>`. */
  id: string;
  kind: NodeKind;
  title: string;
  /** Distinct member claims (areas, concepts), claims drawn (rest, a batch), or items folded (more). */
  count: number;
  /** A dot's weight, or that of a circle with nothing inside; other circles enclose their children. */
  value: number;
  area?: AreaVM;
  concept?: ConceptVM;
  /** A dot's claim (a batch has none), its health, and the health of every claim drawn inside a circle. */
  claim?: ClaimDotVM;
  health?: Health;
  tally?: Tally;
  parent: StructNode | null;
  children: StructNode[];
  depth: number;
  x: number;
  y: number;
  r: number;
};

export const UNFILED = "#unfiled";

/** A dot: one claim, or past the cap a batch of claims of one health. */
export const isDot = (n: StructNode) => n.kind === "claim" || n.kind === "batch";

/** Above this many children a circle folds its smallest into one "N more" circle; dots never fold. */
export const MAX_CHILDREN = 16;

/** Circles drawn at once; the dots inside them are bounded by the dot cap and `BATCH_DOTS`. */
export const MAX_MARKS = 400;

export const PACK_SIZE = 1000;

const node = (
  n: Partial<StructNode> & Pick<StructNode, "id" | "kind" | "title" | "count">,
): StructNode => ({
  value: 0,
  parent: null,
  children: [],
  depth: 0,
  x: 0,
  y: 0,
  r: 0,
  ...n,
});

export const kindTitle = (kind: string) => (kind ? kind[0].toUpperCase() + kind.slice(1) : NO_KIND);

/**
 * Where a concept is drawn: the deepest area that links it, ties to the lowest id. A concept in
 * several areas is drawn once, there, and its panel names the others.
 */
export function displayHome(concept: ConceptVM, areas: Map<string, AreaVM>): AreaVM | null {
  let home: AreaVM | null = null;

  for (const id of concept.areaIds) {
    const a = areas.get(id);

    if (!a) continue;

    if (!home || a.depth > home.depth || (a.depth === home.depth && cmp(a.id, home.id) < 0))
      home = a;
  }

  return home;
}

/** Subtree weight, the size a circle ends up drawn at. */
const weight = (n: StructNode): number =>
  n.children.length ? n.children.reduce((s, c) => s + weight(c), 0) : n.value;

/** The health most of a circle's dots have, ties to the earlier in `HEALTH`. */
export function dominantHealth(t: Tally): Health | undefined {
  let best: Health | undefined;

  for (const { id } of HEALTH) if (t[id] && (!best || t[id] > t[best])) best = id;

  return best;
}

/**
 * Where each claim is drawn, as an ordered class list: a claim takes the first class holding one
 * of its concepts or tags. Every concept comes first: those drawn in the deepest area, then in
 * the area lowest by id, then the smallest, so a small concept keeps the claims it shares. Then
 * every area by its own domain tags, deepest first, for a claim no concept holds. A claim
 * matching none is unfiled. A grouped count keyed by these classes (`firstClass`) counts claims
 * exactly where `drawnHome` puts their dots.
 */
export function drawnClasses(outline: VaultOutline): DrawnClass[] {
  const areas = new Map(outline.areas.map((a) => [a.id, a]));
  const home = new Map(outline.concepts.map((c) => [c.id, displayHome(c, areas)]));

  const concepts = [...outline.concepts].sort((a, b) => {
    const [x, y] = [home.get(a.id), home.get(b.id)];

    return (
      (y?.depth ?? -1) - (x?.depth ?? -1) ||
      cmp(x?.id ?? "", y?.id ?? "") ||
      a.members - b.members ||
      cmp(a.id, b.id)
    );
  });

  return [
    ...concepts.map((c) => ({ label: c.id, values: [c.id] })),
    ...outline.areas
      .filter((a) => a.domains.length)
      .sort((a, b) => b.depth - a.depth || cmp(a.id, b.id))
      .map((a) => ({ label: a.id, values: a.domains.flatMap((d) => [d, `#${d}`]) })),
  ];
}

const bare = (tag: string) => tag.replace(/^#/, "");

/** Where a claim with these concepts and tags is drawn: the label of the first of `classes` it takes, "" for none. */
export function drawnHome(classes: DrawnClass[]) {
  const first = new Map<string, number>();

  classes.forEach((c, i) => {
    for (const v of c.values) if (!first.has(bare(v))) first.set(bare(v), i);
  });

  return (concepts: string[], tags: string[]) => {
    let at = Infinity;

    for (const c of concepts) at = Math.min(at, first.get(c) ?? Infinity);

    for (const t of tags) at = Math.min(at, first.get(bare(t)) ?? Infinity);

    return classes[at]?.label ?? "";
  };
}

const HEALTH_ORDER = new Map(HEALTH.map((h, i) => [h.id, i]));

/** Dots for claims, grouped by health so colours cluster, newest first within a health. */
function dotLeaves(dots: ClaimDotVM[]): StructNode[] {
  return dots
    .map((d) => ({ d, h: healthOf(d) }))
    .sort(
      (a, b) =>
        HEALTH_ORDER.get(a.h)! - HEALTH_ORDER.get(b.h)! ||
        cmp(b.d.createdAt ?? "", a.d.createdAt ?? "") ||
        cmp(a.d.path, b.d.path),
    )
    .map(({ d, h }) =>
      node({ id: d.path, kind: "claim", title: d.title, count: 1, value: 1, claim: d, health: h }),
    );
}

/** Past the cap a scope draws about this many full dots at most, each a batch of `batchUnit` claims. */
export const BATCH_DOTS = 2500;

const UNITS = [1, 2, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 25000];

/** How many claims a full batch dot stands for, so `claims` draw as at most `BATCH_DOTS` of them. */
export const batchUnit = (claims: number) =>
  UNITS.find((u) => claims <= u * BATCH_DOTS) ?? UNITS[UNITS.length - 1];

/** A batch of a few claims keeps this share of a full dot's area, so it still shows. */
const MIN_BATCH = 0.12;

/**
 * Batch dots for a circle's health tally: per health, a full dot for every `unit` claims and a
 * smaller one for the remainder, so dot area follows claims and no health rounds away.
 */
function batchLeaves(parentId: string, tally: Tally | undefined, unit: number): StructNode[] {
  return HEALTH.flatMap(({ id, label }) => {
    const n = tally?.[id] ?? 0;
    const sizes = [...Array<number>(Math.floor(n / unit)).fill(unit), n % unit].filter(Boolean);

    return sizes.map((count, i) =>
      node({
        id: `${parentId}#${id}${i}`,
        kind: "batch",
        title: label,
        count,
        value: Math.max(count, unit * MIN_BATCH),
        health: id,
      }),
    );
  });
}

/**
 * Health tallies by where claims are drawn (a concept's or area's id, "" for unfiled), from the
 * grouped count over `classes`. The count cannot see contradicts links, so each claim in one
 * moves from the health its fields give it to the one its links do.
 */
export function drawnTallies(classes: DrawnClass[], counts: DrawnCounts): Map<string, Tally> {
  const out = new Map<string, Tally>();
  const at = (home: string) => out.get(home) ?? out.set(home, emptyTally()).get(home)!;
  const homeOf = drawnHome(classes);

  for (const r of counts.rows)
    at(r.home)[
      healthOf({ kind: r.kind || null, confidence: r.confidence || null, status: r.status || null })
    ] += r.count;

  for (const c of counts.contested) {
    const tally = at(homeOf(c.conceptIds, c.tags));
    const [before, after] = [healthOf(c), healthOf({ ...c, contested: true })];

    if (before !== after && tally[before] > 0) {
      tally[before] -= 1;
      tally[after] += 1;
    }
  }

  return out;
}

/** Past the cap: each circle's health tally by where claims are drawn, and the claims a full dot stands for. */
export type Batches = { tallies: Map<string, Tally>; unit: number };

/** Keeps the largest children (ties by id) and folds the rest into one "N more" circle. */
function fold(n: StructNode): void {
  n.children.forEach(fold);
  const parts = n.children.filter((c) => !isDot(c));

  if (parts.length <= MAX_CHILDREN) return;

  const ranked = [...parts].sort((a, b) => weight(b) - weight(a) || cmp(a.id, b.id));

  const keep = new Set(ranked.slice(0, MAX_CHILDREN - 1));
  const rest = parts.filter((c) => !keep.has(c));

  const more = node({
    id: `${n.id}#more`,
    kind: "more",
    title: `${rest.length} more`,
    count: rest.length,
    children: rest,
  });

  fold(more);
  n.children = [...n.children.filter((c) => isDot(c) || keep.has(c)), more];
}

/**
 * Largest circle first, ties by id, as the comp packs: front-chain packing in that order leaves
 * the smallest gaps. Dots keep their health order, after any circles beside them.
 */
function order(n: StructNode): void {
  const circles = n.children.filter((c) => !isDot(c));
  const w = new Map(circles.map((c) => [c, weight(c)]));

  circles.sort((a, b) => w.get(b)! - w.get(a)! || cmp(a.id, b.id));
  n.children = [...circles, ...n.children.filter(isDot)];
  circles.forEach(order);
}

/** Every circle's health tally, from the dots inside it, and its dominant health. */
function tallyUp(n: StructNode): Tally {
  if (isDot(n)) return { ...emptyTally(), [n.health!]: n.count };

  const t = emptyTally();

  for (const c of n.children) {
    const ct = tallyUp(c);

    for (const { id } of HEALTH) t[id] += ct[id];
  }

  n.tally = t;
  n.health = dominantHealth(t);

  return t;
}

/** Whether a circle holds only dots. */
export const holdsDots = (n: StructNode) => n.children.length > 0 && n.children.every(isDot);

function link(n: StructNode, parent: StructNode | null, depth: number) {
  n.parent = parent;
  n.depth = depth;

  for (const c of n.children) link(c, n, depth + 1);
}

/** A concept or area with nothing drawn in it, as many full dots' area as it takes to read as a circle. */
const EMPTY = 4;

/**
 * Room around circles, in full-dot radii, so a pack of many small circles spends its space on
 * claims as one of a few large circles does. Dots touch (each is drawn smaller than its circle);
 * circles sit `GAP` apart; a circle of dots keeps `RIM.dots` clear inside its ring, and a circle
 * that carries an arc label `RIM.arc` (an area over its own claims, `RIM.area`), or that share
 * of its content's radius when larger, so the label has room at any zoom. A circle of batches
 * is named by a pill and keeps the thin rim.
 */
const GAP = { root: 0.71, inner: 0.48 };
const RIM = { dots: 0.6, arc: 1.43, area: 2.14, share: 0.085 };

/**
 * The laid-out circle tree for an outline, with every node by id: with `dots`, every claim in
 * scope, each claim is a dot; without, each circle's tally in `batches` is drawn as batch dots in
 * the same places, and each area in `merged` holds its whole tally as its own dots, with no
 * circle inside it.
 */
export function buildTree(
  outline: VaultOutline,
  dots: ClaimDotVM[] | null,
  batches?: Batches,
  merged?: Map<string, Tally>,
) {
  const areas = new Map(outline.areas.map((a) => [a.id, a]));
  const homed = new Map<string, ConceptVM[]>();
  const homeless: ConceptVM[] = [];

  for (const c of outline.concepts) {
    const home = displayHome(c, areas);

    if (home) homed.set(home.id, [...(homed.get(home.id) ?? []), c]);
    else homeless.push(c);
  }

  // Each claim's dot by where it is drawn: a concept's or an area's id, "" for unfiled.
  const placed = new Map<string, ClaimDotVM[]>();

  if (dots) {
    const homeOf = drawnHome(drawnClasses(outline));

    for (const d of dots) {
      const home = homeOf(d.conceptIds, d.tags);
      const list = placed.get(home);

      if (list) list.push(d);
      else placed.set(home, [d]);
    }
  }

  const unit = dots ? 1 : (batches?.unit ?? 1);
  const byId = (a: { id: string }, b: { id: string }) => cmp(a.id, b.id);

  /** The dots drawn directly in the circle `id`, for the claims whose home is `home`. */
  const dotsAt = (home: string, id = home) =>
    dots ? dotLeaves(placed.get(home) ?? []) : batchLeaves(id, batches?.tallies.get(home), unit);

  const conceptNode = (c: ConceptVM) => {
    const children = dotsAt(c.id);

    return node({
      id: c.id,
      kind: "concept",
      title: c.title,
      count: c.members,
      concept: c,
      children,
      value: children.length ? 0 : EMPTY * unit,
    });
  };

  const seen = new Set<string>();

  const see = (a: AreaVM) => {
    seen.add(a.id);

    for (const id of a.childIds) {
      const c = areas.get(id);

      if (c && !seen.has(id)) see(c);
    }
  };

  const areaNode = (a: AreaVM): StructNode => {
    const whole = merged?.get(a.id);
    const of = { id: a.id, kind: "area", title: a.title, count: a.stats.members, area: a } as const;

    if (whole) {
      see(a);

      return node({ ...of, children: batchLeaves(a.id, whole, unit) });
    }

    seen.add(a.id);

    const childAreas = a.childIds
      .map((id) => areas.get(id))
      .filter((c): c is AreaVM => !!c && !seen.has(c.id))
      .sort(byId)
      .map(areaNode);

    const concepts = (homed.get(a.id) ?? []).sort(byId).map(conceptNode);
    let children = [...childAreas, ...concepts];
    // Claims homed here that no concept holds: an "Other claims" circle, or the area's own dots.
    const own = dotsAt(a.id);

    if (children.length && own.length)
      children.push(
        node({
          id: `${a.id}#rest`,
          kind: "rest",
          title: "Other claims",
          count: own.reduce((s, d) => s + d.count, 0),
          children: own,
        }),
      );
    else if (!children.length) children = own;

    return node({ ...of, children, value: children.length ? 0 : EMPTY * unit });
  };

  const top = outline.areas.filter((a) => !a.parentId || !areas.has(a.parentId)).sort(byId);
  const children = top.map(areaNode);

  // A cycle in parent links leaves areas unreached from the top; still draw them.
  for (const a of [...outline.areas].sort(byId)) if (!seen.has(a.id)) children.push(areaNode(a));
  const loose = dotsAt("", UNFILED);

  if (outline.unfiled > 0 || homeless.length || loose.length) {
    children.push(
      node({
        id: UNFILED,
        kind: "unfiled",
        title: "Unfiled",
        count: outline.unfiled,
        value: Math.max(outline.unfiled, 1),
        children: [...homeless.sort(byId).map(conceptNode), ...loose],
      }),
    );
  }

  const root = node({ id: "", kind: "root", title: "All areas", count: outline.total, children });
  fold(root);
  order(root);
  link(root, null, 0);
  tallyUp(root);

  const dot = Math.sqrt(unit);

  pack(
    root,
    PACK_SIZE,
    (n, depth) => (holdsDots(n) ? 0 : (depth ? GAP.inner : GAP.root) * dot),
    (n, inner) => {
      if (!n.parent) return 0;

      if (!holdsDots(n)) return Math.max(RIM.arc * dot, RIM.share * inner);

      return n.kind === "area" && dots
        ? Math.max(RIM.area * dot, RIM.share * inner)
        : RIM.dots * dot;
    },
  );

  // The root's rim hugs its areas, so the view framed on them shows it whole.
  if (root.children.length) root.r = (frame(root)[2] / 2.06) * 1.01;

  const nodes = new Map<string, StructNode>();

  const index = (n: StructNode) => {
    nodes.set(n.id, n);
    n.children.forEach(index);
  };

  index(root);

  return { root, nodes };
}

/**
 * Past the cap an area drawn smaller than this share of the whole pack's radius is too small to
 * show the circles inside it.
 */
const MERGE_BELOW = 0.14;

/**
 * The areas of a fully drawn tree too small to show the circles inside them, each with the
 * tally of all it holds: drawn again with these as `merged`, they hold that tally as their own
 * dots.
 */
export function mergedAreas({ root }: ReturnType<typeof buildTree>): Map<string, Tally> {
  const out = new Map<string, Tally>();

  const visit = (n: StructNode) => {
    if (n.kind === "area" && n.r < MERGE_BELOW * root.r && n.children.some((c) => !isDot(c)))
      out.set(n.id, n.tally!);
    else n.children.forEach(visit);
  };

  visit(root);

  return out;
}

/**
 * Past the cap for the whole KB: the outermost area or concept around the focus whose claims are
 * few enough to draw as dots, or null.
 */
export const dotScope = (focus: StructNode, cap: number) =>
  ancestors(focus).find((n) => (n.kind === "area" || n.kind === "concept") && n.count <= cap) ??
  null;

/**
 * Swaps what a circle holds for what `laid`, the same circle from another layout of the outline,
 * holds, scaled into the circle `tree` already has, so nothing outside it moves. Mutates both
 * trees and returns `tree` with a new node index.
 */
export function graft(tree: ReturnType<typeof buildTree>, laid: StructNode | undefined) {
  const at = laid && tree.nodes.get(laid.id);

  if (!at || !laid.r) return tree;
  const s = at.r / laid.r;

  const move = (n: StructNode) => {
    n.x = at.x + (n.x - laid.x) * s;
    n.y = at.y + (n.y - laid.y) * s;
    n.r *= s;
    n.children.forEach(move);
  };

  const nodes = new Map(tree.nodes);

  const drop = (n: StructNode) => {
    for (const c of n.children) {
      nodes.delete(c.id);
      drop(c);
    }
  };

  const add = (n: StructNode) => {
    nodes.set(n.id, n);
    n.children.forEach(add);
  };

  drop(at);
  laid.children.forEach(move);
  at.children = laid.children;
  at.tally = laid.tally;
  at.health = laid.health;

  for (const c of at.children) {
    link(c, at, at.depth + 1);
    add(c);
  }

  return { root: tree.root, nodes };
}

/** Draws one area's or concept's claims as dots inside the circle it already has. */
export const graftDots = (
  tree: ReturnType<typeof buildTree>,
  outline: VaultOutline,
  scopeId: string,
  dots: ClaimDotVM[],
) => graft(tree, buildTree(outline, dots).nodes.get(scopeId));

/**
 * The tree drawn past the cap. Areas too small to show the circles inside them hold all their
 * claims as their own dots. The top-level circle `openId`, the one the focus is in, is drawn in
 * full in the circle it has, at the unit its own claims call for. `scoped`, an area or concept
 * under the cap, draws its claims. `unit` is the claims a full dot stands for around the focus.
 */
export function drawnTree(
  outline: VaultOutline,
  batches: Batches,
  openId = "",
  scoped?: { id: string; dots: ClaimDotVM[] },
) {
  const whole = buildTree(outline, null, batches);
  const merged = mergedAreas(whole);
  const open = openId ? whole.nodes.get(openId) : undefined;
  const unit = open ? batchUnit(drawnCount(open)) : batches.unit;
  let tree = merged.size ? buildTree(outline, null, batches, merged) : whole;

  if (open) tree = graft(tree, buildTree(outline, null, { ...batches, unit }).nodes.get(openId));

  if (scoped) tree = graftDots(tree, outline, scoped.id, scoped.dots);

  return { ...tree, unit };
}

export const ancestors = (n: StructNode) => {
  const out: StructNode[] = [];

  for (let a: StructNode | null = n; a; a = a.parent) out.unshift(a);

  return out;
};

/**
 * The circles to draw around a focus, at most `limit`: the path from the root, the focus's
 * children and deeper levels (largest first, keeping room for every ancestor's siblings so
 * zooming or panning out never empties the rest of the pack), then all ancestor siblings from
 * the focus up to the root, then their descendants breadth-first (largest first) as far as the
 * budget goes.
 */
export function marks(focus: StructNode, limit = MAX_MARKS): StructNode[] {
  const chain = ancestors(focus).filter((n) => !isDot(n));
  const out = [...chain];
  const anchor = chain[chain.length - 1];

  if (!anchor) return out;

  // Dots are drawn apart from circles, wherever their circle is.
  const childrenOf = (list: StructNode[]) =>
    list
      .flatMap((n) => n.children)
      .filter((n) => !isDot(n))
      .sort((a, b) => b.r - a.r);

  const pushUpTo = (list: StructNode[], cap = limit) => {
    const take = Math.max(0, cap - out.length);
    const added = list.slice(0, take);
    out.push(...added);

    return added.length === list.length;
  };

  // Siblings at every level on the path back to the root, nearest first, so top-level areas and
  // intermediate branches stay visible whenever the reader zooms or pans out.
  const ancestorSiblings: StructNode[] = [];

  for (let i = chain.length - 1; i > 0; i--) {
    const a = chain[i];
    const sibs = a.parent!.children.filter((n) => n !== a && !isDot(n)).sort((x, y) => y.r - x.r);
    ancestorSiblings.push(...sibs);
  }

  const room = Math.max(out.length, limit - ancestorSiblings.length);

  // The focus's own children always draw; folding keeps them to MAX_CHILDREN.
  let level = childrenOf([anchor]);
  pushUpTo(level, limit);

  for (let depth = 2; depth <= 3; depth++) {
    level = childrenOf(level);

    if (!level.length) break;

    if (!pushUpTo(level, room)) break;
  }

  // Add ancestor siblings, then expand their subtrees breadth-first (largest circles first).
  if (ancestorSiblings.length) {
    const addedSiblings = ancestorSiblings.slice(0, Math.max(0, limit - out.length));
    out.push(...addedSiblings);

    let extra = addedSiblings;

    while (extra.length && out.length < limit) {
      extra = childrenOf(extra);

      if (!extra.length) break;

      if (!pushUpTo(extra, limit)) break;
    }
  } else {
    // At the root (no siblings), continue expanding deeper levels if budget remains.
    while (level.length && out.length < limit) {
      level = childrenOf(level);

      if (!level.length) break;

      if (!pushUpTo(level, limit)) break;
    }
  }

  return out;
}

/**
 * Screen radii where labels start: a rim arc on padded containers (smaller on a phone, in a
 * smaller font) and on concepts, centred text, and a pill hung on the rim of a circle of batches.
 */
const ARC_MIN = 48;
const ARC_MIN_SMALL = 34;
const ARC_CONCEPT = 84;
const PILL_AREA = 18;
const PILL_BATCHES = 13;
const PILL_CONCEPT = 22;
const PILL_LABEL = 26;

/**
 * The share of the rim an arc label may fill, centred on the top (more of a phone's small rims,
 * down towards their sides), and an uppercase character's width in ems.
 */
const ARC_SPAN = 1.25 * Math.PI;
const ARC_SPAN_SMALL = 1.45 * Math.PI;
const ARC_CHAR = 0.68;

/** The radius of an arc label's baseline, inside a circle of screen radius `r`. */
export const arcRadius = (r: number) => Math.max(22, r - 10.5);

/** The claims drawn inside a circle, which its size follows. */
export const drawnCount = (n: StructNode) => HEALTH.reduce((s, h) => s + (n.tally?.[h.id] ?? 0), 0);

/** A circle's figure on the canvas: the claims drawn inside it. */
export const countLabel = (n: StructNode) =>
  n.kind === "more" ? "" : ` · ${drawnCount(n).toLocaleString()}`;

const LEAD = /^\s*[·:\-–—/|,]\s*(?=\S)/;

/**
 * A circle's name on the canvas, without its parent's name, which the circle around it already
 * says: "Intake · Core" inside Intake reads "Core", and "Routing (Core)" inside that, "Routing".
 */
export function shortTitle(n: StructNode): string {
  const p = n.parent;

  if (!p) return n.title;
  const rest = n.title.startsWith(p.title) ? n.title.slice(p.title.length) : "";

  if (LEAD.test(rest)) return rest.replace(LEAD, "");

  for (const name of [p.title, shortTitle(p)]) {
    const tail = ` (${name})`;

    if (n.title.length > tail.length && n.title.endsWith(tail))
      return n.title.slice(0, -tail.length);
  }

  return n.title;
}

function shorten(title: string, max: number) {
  if (title.length <= max) return title;

  return `${title.slice(0, Math.max(6, max - 1)).replace(/\s+\S*$/, "")}…`;
}

type Label =
  | { arc: true; title: string; count: string; size: number }
  | { arc: false; title: string };

function arc(n: StructNode, r: number, small = false): Label {
  const size = Math.max(small ? 9 : 11, Math.min(13, r * 0.072));
  const count = countLabel(n);
  const span = small ? ARC_SPAN_SMALL : ARC_SPAN;
  const fits = Math.floor((arcRadius(r) * span) / (size * ARC_CHAR)) - count.length;

  return { arc: true, title: shorten(shortTitle(n), fits), count, size };
}

/** A dot's drawn radius, as a share of its circle's; the rest is the gap to its neighbours. */
export const DOT_FILL = 0.84;

/** A dot's drawn screen radius at scale `k`. */
export const dotRadius = (n: StructNode, k: number) => n.r * k * DOT_FILL;

export type Tier = "dot" | "label" | "headline" | "card" | "full";

/** Screen-size disclosure: the dot screen radius where each tier starts. Only the focused claim gets the full read. */
export const TIERS: { id: Tier; label: string; from: number }[] = [
  { id: "dot", label: "Dot", from: 0 },
  { id: "label", label: "Label", from: 15 },
  { id: "headline", label: "Headline", from: 40 },
  { id: "card", label: "Mini card", from: 84 },
  { id: "full", label: "Full read", from: Infinity },
];

export function tierOf(screenRadius: number, focused = false): Tier {
  if (focused) return "full";

  for (let i = TIERS.length - 2; i > 0; i--) if (screenRadius >= TIERS[i].from) return TIERS[i].id;

  return "dot";
}

/**
 * The label for a circle off the focus's path, drawn at screen radius `r` (`small` on a phone).
 * Areas, Unfiled and folds carry title and count on a rim arc once it holds a readable title,
 * and concepts once they are large; smaller circles and circles of batches get a title pill, the
 * tiniest none. Every concept from about 22 px is named. Two levels below the focus only areas
 * and concepts are labelled, and an area's "Other claims" stays a quiet ring until its area is
 * the focus.
 */
export function label(n: StructNode, r: number, focus: StructNode, small = false): Label | null {
  const below = n.depth - focus.depth;
  const arcMin = small ? ARC_MIN_SMALL : ARC_MIN;
  const pillMin = n.kind === "concept" ? PILL_CONCEPT : PILL_LABEL;
  const pill = (): Label => ({ arc: false, title: shortTitle(n) });

  if (isDot(n) || (n.kind === "rest" && n.parent !== focus)) return null;

  // A circle full of batches, or a concept or "Other claims" full of claims: a pill while its
  // dots are small, and for claims a rim arc once they carry their own text.
  if (holdsDots(n) && (n.kind !== "area" || n.children[0].kind === "batch")) {
    if (below > 3) return null;
    const [lead] = n.children;

    if (lead.kind === "claim" && dotRadius(lead, r / n.r) >= TIERS[1].from)
      return r >= arcMin ? arc(n, r, small) : null;

    return r >= (lead.kind === "batch" && n.kind === "area" ? PILL_BATCHES : pillMin)
      ? pill()
      : null;
  }

  if (below > 2) return null;

  if (n.children.length && r >= (n.kind === "concept" ? ARC_CONCEPT : arcMin))
    return arc(n, r, small);

  if (r < (n.kind === "area" ? PILL_AREA : pillMin)) return null;

  if (n.children.length && n.kind !== "area" && n.kind !== "concept" && below > 1) return null;

  return pill();
}

/**
 * Containers whose claims lean uncertain, drawn with a dashed ring as the comp draws them: a
 * concept or remainder whose dominant health is contested, hypothesis or guess.
 */
export const unsure = (n: StructNode) =>
  (n.kind === "concept" || n.kind === "rest") &&
  (n.health === "contested" || n.health === "hypothesis" || n.health === "guess");

/** A focused claim's view spans this many of its radii, so its neighbours read around it. */
export const CLAIM_FRAME = 8;

/**
 * The view that frames a circle with a little margin: the root on the bounding circle of what it
 * holds, so the areas fill the stage; a claim wide enough to show its neighbours.
 */
export function frame(n: StructNode): [number, number, number] {
  if (!n.parent && n.children.length) {
    const reach = Math.max(...n.children.map((c) => Math.hypot(c.x - n.x, c.y - n.y) + c.r));

    return [n.x, n.y, reach * 2.06];
  }

  return [n.x, n.y, n.r * (n.kind === "claim" ? CLAIM_FRAME : 2.12)];
}

export type ViewBounds = { minW: number; maxW: number };

/** Zoom bounds `[minW, maxW]` for a pack rooted at `root`, letting the reader zoom past any leaf. */
export function viewBounds(
  root: StructNode,
  nodes: Iterable<StructNode>,
  focus: StructNode,
): ViewBounds {
  const rootW = frame(root)[2];
  let smallestR = Infinity;

  for (const n of nodes) if (n.r > 0 && n.r < smallestR) smallestR = n.r;
  const leaf = Number.isFinite(smallestR) ? smallestR : root.r / 100;
  const focusW = frame(focus)[2];
  const minW = Math.max(1e-4, Math.min(leaf * 2, focusW * 0.25, rootW / 500));
  const maxW = Math.max(rootW * 1.5, focusW * 1.5);

  return { minW, maxW };
}

/** Clamp a `[cx, cy, w]` view to zoom bounds `[minW, maxW]` and keep the viewport centre inside the root pack. */
export function clampView(
  view: View,
  root: Pick<StructNode, "x" | "y" | "r">,
  minW: number,
  maxW: number,
): View {
  const w = Math.max(minW, Math.min(maxW, view[2]));
  const dx = view[0] - root.x;
  const dy = view[1] - root.y;
  const dist = Math.hypot(dx, dy);
  const maxDist = Math.max(0, root.r);

  if (dist > maxDist && dist > 0) {
    const scale = maxDist / dist;

    return [root.x + dx * scale, root.y + dy * scale, w];
  }

  return [view[0], view[1], w];
}

/** Zoom a `[cx, cy, w]` view by `factor` about screen point `(mx, my)`, clamped to the pack. */
export function zoomViewAt(
  view: View,
  factor: number,
  mx: number,
  my: number,
  viewport: { width: number; cy: number; fit: number },
  root: Pick<StructNode, "x" | "y" | "r">,
  minW: number,
  maxW: number,
): View {
  const { width, cy, fit } = viewport;
  const k0 = fit / view[2];
  const wx = view[0] + (mx - width / 2) / k0;
  const wy = view[1] + (my - cy) / k0;
  const w = Math.max(minW, Math.min(maxW, view[2] / factor));
  const k1 = fit / w;

  return clampView([wx - (mx - width / 2) / k1, wy - (my - cy) / k1, w], root, minW, maxW);
}

/** Pan a `[cx, cy, w]` view by screen pixels `(dx, dy)`, clamped to the pack. */
export function panViewBy(
  view: View,
  dx: number,
  dy: number,
  fit: number,
  root: Pick<StructNode, "x" | "y" | "r">,
  minW: number,
  maxW: number,
): View {
  const [x, y, w] = view;

  return clampView([x - (dx * w) / fit, y - (dy * w) / fit, w], root, minW, maxW);
}

/** Interpolate between two views with log-scale zoom that keeps the zoom anchor fixed on every frame. */
export function lerpView(from: View, to: View, e: number): View {
  const w = from[2] * (to[2] / from[2]) ** e;
  const r = Math.abs(to[2] - from[2]) > 1e-6 ? (w - from[2]) / (to[2] - from[2]) : e;

  return [from[0] + (to[0] - from[0]) * r, from[1] + (to[1] - from[1]) * r, w];
}

/** Finding prose without raw wikilink citations (aliased links keep their label; citations render underneath). */
export const findingProse = (text: string): string =>
  text
    .replace(/\[\[[^\]|\n]+\|([^\]\n]+)\]\]/g, "$1")
    .replace(/\s*\(\s*\[\[[^[\]\n]+\]\](?:\s*[,;]\s*\[\[[^[\]\n]+\]\])*\s*\)/g, "")
    .replace(/\s*\[\[[^[\]\n]+\]\]/g, "")
    .replace(/\s+([.,;:])/g, "$1")
    .replace(/\s+/g, " ")
    .trim();

/**
 * The container circle the camera is currently viewing, for drawing marks and labels during free
 * pan/zoom without changing `focus`. Walks up when the camera zooms out past `focus` or pans
 * outside it, and down when the camera zooms in over a child circle.
 */
export function viewFocus(focus: StructNode, view: View): StructNode {
  let cur = isDot(focus) ? (focus.parent ?? focus) : focus;

  if (view[2] <= 0 || frame(cur)[2] <= 0) return cur;

  const off = (n: StructNode) => {
    const w = frame(n)[2];

    return w > 0 ? Math.abs(Math.log(w / view[2])) : Infinity;
  };

  while (cur.parent && Math.hypot(cur.x - view[0], cur.y - view[1]) > cur.r) cur = cur.parent;

  if (frame(cur)[2] / view[2] < 0.85) {
    for (let a = cur.parent; a; a = a.parent)
      if (view[2] >= frame(a)[2] || off(a) <= off(cur)) cur = a;
  }

  if (frame(cur)[2] / view[2] > 1.25) {
    for (;;) {
      const next = cur.children.find(
        (c) => !isDot(c) && c.r > 0 && Math.hypot(c.x - view[0], c.y - view[1]) <= c.r,
      );

      if (!next || off(next) >= off(cur)) break;
      cur = next;
    }
  }

  return cur;
}

/**
 * Where a pinch that left the view at `view` settles: zoomed in, the circle under the view's
 * centre (down from the focus) whose frame is nearest the view's width; zoomed out, the nearest
 * ancestor; otherwise the focus.
 */
export function pinchTarget(focus: StructNode, view: [number, number, number]): StructNode {
  const scale = frame(focus)[2] / view[2];
  const off = (n: StructNode) => Math.abs(Math.log(frame(n)[2] / view[2]));
  let best = focus;

  if (scale > 1.15) {
    for (let n: StructNode | undefined = focus; n;) {
      n = n.children.find(
        (c) => c.kind !== "batch" && Math.hypot(c.x - view[0], c.y - view[1]) <= c.r,
      );

      if (n && off(n) < off(best)) best = n;
    }
  } else if (scale < 0.87) {
    for (let n = focus.parent; n; n = n.parent) if (off(n) < off(best)) best = n;
  }

  return best;
}

const FIND_RANK: Partial<Record<NodeKind, number>> = { area: 0, concept: 1, unfiled: 2, claim: 3 };

/** "Jump to any circle": areas, concepts, Unfiled and claims whose title holds `query`, best first. */
export function findNodes(nodes: Iterable<StructNode>, query: string, limit = 8): StructNode[] {
  const q = query.trim().toLowerCase();

  if (!q) return [];

  // A match at the start of the title, then at the start of a word, then anywhere.
  const score = (n: StructNode) => {
    const t = n.title.toLowerCase();

    return t.startsWith(q) ? 0 : /[\s(/-]/.test(t[t.indexOf(q) - 1] ?? "") ? 1 : 2;
  };

  return [...nodes]
    .filter((n) => FIND_RANK[n.kind] !== undefined && n.title.toLowerCase().includes(q))
    .map((n) => ({ n, s: score(n) }))
    .sort(
      (a, b) =>
        a.s - b.s ||
        FIND_RANK[a.n.kind]! - FIND_RANK[b.n.kind]! ||
        a.n.title.length - b.n.title.length ||
        cmp(a.n.id, b.n.id),
    )
    .slice(0, limit)
    .map(({ n }) => n);
}

/** A screen rectangle, by its edges. */
export type Box = { l: number; t: number; r: number; b: number };

const overlaps = (p: Box, q: Box) => p.l < q.r && q.l < p.r && p.t < q.b && q.t < p.b;

/**
 * Where an arc label's letters sit, as small boxes along the top of the rim, so pills keep clear
 * of it. The text runs outward from its baseline, centred on the top.
 */
export function arcBoxes(
  x: number,
  y: number,
  r: number,
  l: { title: string; count: string; size: number },
): Box[] {
  const rim = arcRadius(r);
  const span = ((l.title.length + l.count.length) * l.size * ARC_CHAR) / rim;
  const mid = rim + l.size * 0.35;
  const half = l.size * 0.6;
  const out: Box[] = [];

  for (let a = -Math.PI / 2 - span / 2; a <= -Math.PI / 2 + span / 2 + 1e-9; a += l.size / rim) {
    const gx = x + mid * Math.cos(a),
      gy = y + mid * Math.sin(a);
    out.push({ l: gx - half, r: gx + half, t: gy - half, b: gy + half });
  }

  return out;
}

/**
 * Where a pill may sit, in radii from its circle's centre, tried in order: the centre first, or
 * for a `rim` pill that would cover most of its circle, on the rim, where the circle shows
 * above it.
 */
const NUDGES = [
  [0, 0],
  [0, -0.55],
  [0, 0.55],
  [0.5, 0],
  [-0.5, 0],
];
const RIM_NUDGES = [[0, 1], [0, -1], ...NUDGES];
const PILL_COVERS = 1.5;

/**
 * Title pills, shallowest `rank` first and then the largest circle, so an area keeps its name
 * before the concepts inside it. Each takes the first nudge clear of `avoid` (arc labels) and of
 * those already placed, or is dropped. A pill is up to 2.2 radii wide (at least 14 characters)
 * and wraps to two lines; sizes are estimated from the font size, at about 0.58em a character
 * with one to spare, so a title of wide letters still fits its line.
 */
export function placePills<
  T extends { x: number; y: number; r: number; title: string; rank?: number; rim?: boolean },
>(items: T[], font = 12, avoid: Box[] = []): (T & { width: number })[] {
  const placed: Box[] = [...avoid];
  const out: (T & { width: number })[] = [];
  const em = font * 0.58;

  for (const it of [...items].sort((a, b) => (a.rank ?? 0) - (b.rank ?? 0) || b.r - a.r)) {
    const max = Math.max(em * 14, it.r * 2.2);
    const text = (it.title.length + 1) * em;
    const width = Math.min(max, text + 20);
    const height = Math.min(2, Math.ceil(text / (max - 20))) * font * 1.25 + 6;

    for (const [dx, dy] of it.rim && width > it.r * PILL_COVERS ? RIM_NUDGES : NUDGES) {
      const x = it.x + dx * it.r;
      const y = it.y + dy * it.r;
      const box = { l: x - width / 2, r: x + width / 2, t: y - height / 2, b: y + height / 2 };

      if (placed.some((p) => overlaps(p, box))) continue;
      placed.push(box);
      out.push({ ...it, x, y, width });
      break;
    }
  }

  return out;
}

/** A claim's text box at a disclosure tier, from its dot's screen radius and its title: whole titles, wrapped. */
export function claimBox(
  tier: Exclude<Tier, "dot">,
  sr: number,
  title: string,
  maxWidth = 440,
): { width: number; height: number } {
  const clamp = (v: number, lo: number, hi: number) => Math.max(lo, Math.min(hi, v));
  const [w, font, chrome] = {
    label: [clamp(sr * 2.2, 110, 190), 12, 8],
    headline: [clamp(sr * 1.9, 150, 240), 12, 26],
    card: [clamp(sr * 1.7, 170, 280), 13, 52],
    full: [clamp(sr * 4, 260, 440), 15, 0],
  }[tier] as [number, number, number];
  const width = Math.min(w, maxWidth);

  if (tier === "full") return { width, height: clamp(sr * 3.6, 260, 440) };
  const perLine = Math.max(8, Math.floor((width - 16) / (font * 0.55)));

  return { width, height: Math.min(4, Math.ceil(title.length / perLine)) * font * 1.3 + chrome };
}

/**
 * Which claims' texts to draw: in order (the caller puts the focus first, then the largest and
 * most central), each whose box is clear of those already placed and of `avoid`; the rest stay
 * dots. Fewer, whole texts rather than many clipped ones.
 */
export function placeTexts<T extends { x: number; y: number; width: number; height: number }>(
  items: T[],
  avoid: Box[] = [],
  limit = Infinity,
): T[] {
  const placed: Box[] = [...avoid];
  const out: T[] = [];

  for (const it of items) {
    if (out.length >= limit) break;
    const box = {
      l: it.x - it.width / 2,
      r: it.x + it.width / 2,
      t: it.y - it.height / 2,
      b: it.y + it.height / 2,
    };

    if (placed.some((p) => overlaps(p, box))) continue;
    placed.push(box);
    out.push(it);
  }

  return out;
}
