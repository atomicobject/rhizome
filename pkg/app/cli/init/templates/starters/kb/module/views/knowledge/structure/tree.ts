// The Structure view's circle tree, built from the vault outline: areas, then child areas and
// concepts, plus an "Unfiled" circle. With every claim in scope at hand (`useClaimDots`), each
// claim is a dot in its home concept, or in its area's "Other claims" circle, and circle area
// follows the dots inside, so a circle's figure on the canvas is the claims drawn in it. Past the
// cap, concepts hold kind groups and circles are sized by distinct member counts: an area's and a
// concept's circle area is its own member count, and an area's members that no circle inside it
// accounts for fill an "Other claims" circle. Siblings pack largest first. Pure and kit-free so
// `node --test` can import it.
import { KIND_GROUPS, NO_KIND, cmp, groupOf, isOpen, type GroupId } from "../lib/kinds.ts";
import type {
  AreaVM,
  ClaimDotVM,
  ClaimScope,
  ConceptVM,
  Counts,
  VaultOutline,
} from "../vault/model.ts";
import { pack } from "./pack.ts";

export type NodeKind = "root" | "area" | "concept" | "kind" | "rest" | "unfiled" | "more" | "claim";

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
  /** Unique and stable: an area, concept or claim path, `<parent>#<kind>`, `<area>#rest`, `<parent>#more`, or `#unfiled`. */
  id: string;
  kind: NodeKind;
  title: string;
  /** Distinct member claims (areas, concepts, kind groups), at least this many (rest), or items folded (more). */
  count: number;
  /** Leaf weight, and an area's or concept's own; other parents enclose their children. */
  value: number;
  area?: AreaVM;
  concept?: ConceptVM;
  /** A kind group's raw kind ("" when not recorded); its colour group, or a concept's dominant one. */
  rawKind?: string;
  group?: GroupId;
  /** The claims a kind group stands for, paged on demand. */
  scope?: ClaimScope;
  /** A dot's claim, its health, and (with dots) the health of every claim drawn inside a circle. */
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

/** Above this many children a circle folds its smallest into one "N more" circle; dots never fold. */
export const MAX_CHILDREN = 16;

/** Circles drawn at once, the SCALE.md budget, and with dots, whose own count the cap bounds. */
export const MAX_MARKS = 100;
export const MAX_MARKS_DOTS = 400;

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

function kindLeaves(parentId: string, byKind: Counts, scope: ClaimScope): StructNode[] {
  return Object.entries(byKind)
    .filter(([, n]) => n > 0)
    .sort(([a], [b]) => cmp(a, b))
    .map(([kind, n]) =>
      node({
        id: `${parentId}#${kind}`,
        kind: "kind",
        title: kindTitle(kind),
        count: n,
        value: n,
        rawKind: kind,
        group: groupOf(kind || null),
        scope: { ...scope, kind },
      }),
    );
}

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

/** Without dots, areas and concepts weigh their own members; other parents enclose their children. */
const bySize = (n: StructNode) => n.kind === "area" || n.kind === "concept";

/** Subtree weight, the size a circle ends up drawn at. */
const weight = (n: StructNode, sized: (n: StructNode) => boolean): number =>
  n.children.length && !sized(n) ? n.children.reduce((s, c) => s + weight(c, sized), 0) : n.value;

/** The health most of a circle's dots have, ties to the earlier in `HEALTH`. */
export function dominantHealth(t: Tally): Health | undefined {
  let best: Health | undefined;

  for (const { id } of HEALTH) if (t[id] && (!best || t[id] > t[best])) best = id;

  return best;
}

/**
 * The concept a claim's dot sits in: of its concepts in the tree, one drawn in its home area,
 * then the smallest, ties to the lowest id, so a small concept keeps the claims it shares.
 */
export function homeConcept(
  dot: Pick<ClaimDotVM, "conceptIds" | "homeId">,
  concepts: Map<string, { members: number; drawnIn: string | null }>,
): string | null {
  let best: string | null = null;

  const rank = (id: string) => {
    const c = concepts.get(id)!;

    return [c.drawnIn === dot.homeId ? 0 : 1, c.members] as const;
  };

  for (const id of dot.conceptIds) {
    if (!concepts.has(id)) continue;

    if (best === null) {
      best = id;
      continue;
    }

    const [a, b] = [rank(id), rank(best)];

    if (a[0] < b[0] || (a[0] === b[0] && (a[1] < b[1] || (a[1] === b[1] && cmp(id, best) < 0))))
      best = id;
  }

  return best;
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

/** The kind group holding most of a concept's claims, ties to the earlier group. */
function dominant(byKind: Counts): GroupId {
  const sums = new Map<GroupId, number>();

  for (const [kind, n] of Object.entries(byKind))
    sums.set(groupOf(kind || null), (sums.get(groupOf(kind || null)) ?? 0) + n);

  return KIND_GROUPS.map((g) => g.id).reduce((best, id) =>
    (sums.get(id) ?? 0) > (sums.get(best) ?? 0) ? id : best,
  );
}

/** Keeps the largest children (ties by id) and folds the rest into one "N more" circle. */
function fold(n: StructNode, sized: (n: StructNode) => boolean): void {
  n.children.forEach((c) => fold(c, sized));
  const parts = n.children.filter((c) => c.kind !== "claim");

  if (parts.length <= MAX_CHILDREN) return;

  const ranked = [...parts].sort((a, b) => weight(b, sized) - weight(a, sized) || cmp(a.id, b.id));

  const keep = new Set(ranked.slice(0, MAX_CHILDREN - 1));
  const rest = parts.filter((c) => !keep.has(c));

  const more = node({
    id: `${n.id}#more`,
    kind: "more",
    title: `${rest.length} more`,
    count: rest.length,
    children: rest,
  });

  fold(more, sized);
  n.children = [...n.children.filter((c) => c.kind === "claim" || keep.has(c)), more];
}

/**
 * Largest circle first, ties by id, as the comp packs: front-chain packing in that order leaves
 * the smallest gaps. Dots keep their health order, after any circles beside them.
 */
function order(n: StructNode, sized: (n: StructNode) => boolean): void {
  const circles = n.children.filter((c) => c.kind !== "claim");
  const w = new Map(circles.map((c) => [c, weight(c, sized)]));

  circles.sort((a, b) => w.get(b)! - w.get(a)! || cmp(a.id, b.id));
  n.children = [...circles, ...n.children.filter((c) => c.kind === "claim")];
  circles.forEach((c) => order(c, sized));
}

/** With dots: every circle's health tally and dominant health. */
function tallyUp(n: StructNode): Tally {
  if (n.kind === "claim") return { ...emptyTally(), [n.health!]: 1 };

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
export const holdsDots = (n: StructNode) =>
  n.children.length > 0 && n.children.every((c) => c.kind === "claim");

function link(n: StructNode, parent: StructNode | null, depth: number) {
  n.parent = parent;
  n.depth = depth;

  for (const c of n.children) link(c, n, depth + 1);
}

/** A concept with no dot of its own, as many dots' area as it takes to read as a circle. */
const EMPTY_CONCEPT = 4;

/**
 * The laid-out circle tree for an outline, with every node by id. With `dots`, every claim in
 * scope, each claim is drawn once as a dot; without, concepts hold kind groups.
 */
export function buildTree(outline: VaultOutline, dots?: ClaimDotVM[] | null) {
  const areas = new Map(outline.areas.map((a) => [a.id, a]));
  const homed = new Map<string, ConceptVM[]>();
  const homeless: ConceptVM[] = [];
  const drawnIn = new Map<string, { members: number; drawnIn: string | null }>();

  for (const c of outline.concepts) {
    const home = displayHome(c, areas);
    drawnIn.set(c.id, { members: c.members, drawnIn: home?.id ?? null });

    if (home) homed.set(home.id, [...(homed.get(home.id) ?? []), c]);
    else homeless.push(c);
  }

  // Each claim's dot: in its home concept, else its home area, else Unfiled.
  const inConcept = new Map<string, ClaimDotVM[]>();
  const inArea = new Map<string, ClaimDotVM[]>();
  const loose: ClaimDotVM[] = [];
  const add = (m: Map<string, ClaimDotVM[]>, k: string, d: ClaimDotVM) =>
    m.set(k, [...(m.get(k) ?? []), d]);

  for (const d of dots ?? []) {
    const c = homeConcept(d, drawnIn);

    if (c) add(inConcept, c, d);
    else if (d.homeId && areas.has(d.homeId)) add(inArea, d.homeId, d);
    else loose.push(d);
  }

  const sized = (n: StructNode) => !dots && bySize(n);
  const byId = (a: { id: string }, b: { id: string }) => cmp(a.id, b.id);

  const conceptNode = (c: ConceptVM) => {
    const children = dots
      ? dotLeaves(inConcept.get(c.id) ?? [])
      : kindLeaves(c.id, c.byKind, { conceptId: c.id });

    return node({
      id: c.id,
      kind: "concept",
      title: c.title,
      count: c.members,
      concept: c,
      group: dominant(c.byKind),
      children,
      value: dots ? (children.length ? 0 : EMPTY_CONCEPT) : Math.max(c.members, 1),
    });
  };

  const seen = new Set<string>();

  const areaNode = (a: AreaVM): StructNode => {
    seen.add(a.id);

    const childAreas = a.childIds
      .map((id) => areas.get(id))
      .filter((c): c is AreaVM => !!c && !seen.has(c.id))
      .sort(byId)
      .map(areaNode);

    const concepts = (homed.get(a.id) ?? []).sort(byId).map(conceptNode);
    let children = [...childAreas, ...concepts];

    if (dots) {
      // Claims homed here that no concept holds: an "Other claims" circle, or the area's own dots.
      const own = dotLeaves(inArea.get(a.id) ?? []);

      if (children.length && own.length)
        children.push(
          node({
            id: `${a.id}#rest`,
            kind: "rest",
            title: "Other claims",
            count: own.length,
            children: own,
          }),
        );
      else if (!children.length) children = own;
    } else {
      // Members through domain tags, or through concepts drawn in another area, are under no
      // circle here. Overlapping children make this a lower bound.
      const rest = a.stats.members - children.reduce((s, c) => s + c.count, 0);

      if (children.length && rest > 0)
        children.push(
          node({
            id: `${a.id}#rest`,
            kind: "rest",
            title: "Other claims",
            count: rest,
            value: rest,
          }),
        );

      // An area with nothing inside shows its own kind mix.
      if (!children.length) children = kindLeaves(a.id, a.stats.byKind, { areaId: a.id });
    }

    return node({
      id: a.id,
      kind: "area",
      title: a.title,
      count: a.stats.members,
      area: a,
      children,
      value: Math.max(a.stats.members, 1),
    });
  };

  const top = outline.areas.filter((a) => !a.parentId || !areas.has(a.parentId)).sort(byId);
  const children = top.map(areaNode);

  // A cycle in parent links leaves areas unreached from the top; still draw them.
  for (const a of [...outline.areas].sort(byId)) if (!seen.has(a.id)) children.push(areaNode(a));

  if (outline.unfiled > 0 || homeless.length || loose.length) {
    children.push(
      node({
        id: UNFILED,
        kind: "unfiled",
        title: "Unfiled",
        count: outline.unfiled,
        value: Math.max(outline.unfiled, 1),
        children: [...homeless.sort(byId).map(conceptNode), ...dotLeaves(loose)],
      }),
    );
  }

  const root = node({ id: "", kind: "root", title: "All areas", count: outline.total, children });
  fold(root, sized);
  order(root, sized);
  link(root, null, 0);

  if (dots) {
    tallyUp(root);
    // Dots touch (each is drawn smaller than its circle) and circles sit close, so the claims get
    // the room; each circle that can carry an arc label keeps a clear rim for it.
    pack(
      root,
      PACK_SIZE,
      (n, depth) => (holdsDots(n) ? 0 : depth ? 4 : 6),
      () => false,
      (n) => (!n.parent ? 0 : holdsDots(n) ? (n.kind === "area" ? 18 : 5) : 12),
    );
  } else {
    // Kind groups sit close inside their concept; containers keep the comp's roomier padding,
    // whose rim leaves room for an arc label.
    pack(
      root,
      PACK_SIZE,
      (n, depth) => (n.kind === "concept" ? 3 : ([40, 32, 20][depth] ?? 12)),
      sized,
    );
  }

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
 * Past the cap for the whole KB: the outermost area or concept around the focus whose claims are
 * few enough to draw as dots, or null.
 */
export const dotScope = (focus: StructNode, cap: number) =>
  ancestors(focus).find((n) => (n.kind === "area" || n.kind === "concept") && n.count <= cap) ??
  null;

/**
 * Draws one area's or concept's claims as dots inside the circle it already has: lays its subtree
 * out with `dots` as `buildTree` would, scales that into place, and swaps it in, so nothing outside
 * moves. Mutates `tree` and returns it with a new node index.
 */
export function graftDots(
  tree: ReturnType<typeof buildTree>,
  outline: VaultOutline,
  scopeId: string,
  dots: ClaimDotVM[],
) {
  const at = tree.nodes.get(scopeId);
  const laid = buildTree(outline, dots).nodes.get(scopeId);

  if (!at || !laid || !laid.r) return tree;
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

export const ancestors = (n: StructNode) => {
  const out: StructNode[] = [];

  for (let a: StructNode | null = n; a; a = a.parent) out.unshift(a);

  return out;
};

/**
 * The circles to draw around a focus, at most `limit`: the path from the root, the focus's
 * children, then each deeper level (to three below), largest first as far as the budget goes
 * (keeping room for the siblings), then the focus's siblings, with their children if all fit.
 */
export function marks(focus: StructNode, limit = MAX_MARKS): StructNode[] {
  const out = ancestors(focus).filter((n) => n.kind !== "claim");

  // Dots are drawn apart from circles, wherever their circle is.
  const childrenOf = (list: StructNode[]) =>
    list
      .flatMap((n) => n.children)
      .filter((n) => n.kind !== "claim")
      .sort((a, b) => b.r - a.r);

  const fits = (list: StructNode[], cap = limit) => {
    if (out.length + list.length > cap) return false;
    out.push(...list);

    return true;
  };

  const siblings = (focus.parent?.children ?? [])
    .filter((n) => n !== focus && n.kind !== "claim")
    .sort((a, b) => b.r - a.r);
  const room = limit - siblings.length;

  // The focus's own children always draw; folding keeps them to MAX_CHILDREN.
  let level = childrenOf([focus]);
  out.push(...level.slice(0, Math.max(0, limit - out.length)));

  for (let depth = 2; depth <= 3; depth++) {
    level = childrenOf(level);

    if (!level.length) break;

    if (!fits(level, room)) {
      out.push(...level.slice(0, Math.max(0, room - out.length)));
      break;
    }
  }

  if (fits(siblings)) fits(childrenOf(siblings));

  return out;
}

/**
 * Screen radii where labels start: a rim arc on padded containers (smaller on a phone, in a
 * smaller font) and on concepts, centred text.
 */
const ARC_MIN = 48;
const ARC_MIN_SMALL = 34;
const ARC_CONCEPT = 84;
const PILL_AREA = 18;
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

/** With dots, the claims drawn inside a circle (its size follows them); past the cap, undefined. */
export const drawnCount = (n: StructNode) =>
  n.tally ? HEALTH.reduce((s, h) => s + n.tally![h.id], 0) : undefined;

/** A circle's figure on the canvas: what its size follows, drawn claims with dots, else members. */
export const countLabel = (n: StructNode) =>
  n.kind === "more" ? "" : ` · ${(drawnCount(n) ?? n.count).toLocaleString()}`;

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

  return { arc: true, title: shorten(n.title, fits), count, size };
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
 * and concepts once they are large; smaller circles get a centred title cut to fit, the tiniest
 * none. Every concept from about 22 px is named. Two levels below the focus only areas, concepts
 * and leaves are labelled, kind groups only inside a concept large enough for an arc, and an
 * area's "Other claims" stays a quiet ring until its area is the focus.
 */
export function label(n: StructNode, r: number, focus: StructNode, small = false): Label | null {
  const below = n.depth - focus.depth;
  const arcMin = small ? ARC_MIN_SMALL : ARC_MIN;
  const pillMin = n.kind === "concept" ? PILL_CONCEPT : PILL_LABEL;
  const pill = (): Label => ({
    arc: false,
    title: shorten(n.title, Math.max(6, Math.floor(r / 3.5))),
  });

  if (n.kind === "claim" || (n.kind === "rest" && n.parent !== focus)) return null;

  // A concept or "Other claims" full of dots: a centred title over them while they are small,
  // a rim arc once they carry their own text.
  if (n.kind !== "area" && holdsDots(n)) {
    if (below > 3) return null;

    if (dotRadius(n.children[0], r / n.r) >= TIERS[1].from)
      return r >= arcMin ? arc(n, r, small) : null;

    return r >= pillMin ? pill() : null;
  }

  if (below > 2) return null;

  // Kind groups two levels down would collide with their concept's centred title.
  if (n.kind === "kind" && below > 1 && (r * n.parent!.r) / n.r < ARC_CONCEPT) return null;

  if (n.children.length && r >= (n.kind === "concept" ? ARC_CONCEPT : arcMin))
    return arc(n, r, small);

  if (r < (n.kind === "area" ? PILL_AREA : pillMin)) return null;

  if (n.children.length && n.kind !== "area" && n.kind !== "concept" && below > 1) return null;

  return pill();
}

/**
 * Containers whose claims lean uncertain, drawn with a dashed ring as the comp draws them: with
 * dots, a concept or remainder whose dominant health is contested, hypothesis or guess; past the
 * cap, a hypothesis or question kind group, or a concept whose most common confidence is a
 * hypothesis, a guess or none.
 */
export function unsure(n: StructNode): boolean {
  if (n.tally)
    return (
      (n.kind === "concept" || n.kind === "rest") &&
      (n.health === "contested" || n.health === "hypothesis" || n.health === "guess")
    );

  if (n.kind === "kind") return n.rawKind === "hypothesis" || n.rawKind === "question";

  if (n.kind !== "concept" || !n.concept) return false;
  const [top] = Object.entries(n.concept.byConfidence).sort(([a, x], [b, y]) => y - x || cmp(a, b));

  return !!top && top[0] !== "validated";
}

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
      n = n.children.find((c) => Math.hypot(c.x - view[0], c.y - view[1]) <= c.r);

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

/** Where a pill may sit, in radii from its circle's centre, tried in order. */
const NUDGES = [
  [0, 0],
  [0, -0.55],
  [0, 0.55],
  [0.5, 0],
  [-0.5, 0],
];

/**
 * Title pills, shallowest `rank` first and then the largest circle, so an area keeps its name
 * before the concepts inside it. Each takes the first nudge clear of `avoid` (arc labels) and of
 * those already placed, or is dropped. A pill is up to 2.2 radii wide (at least 14 characters)
 * and wraps to two lines; sizes are estimated from the font size, at about 0.55em a character.
 */
export function placePills<
  T extends { x: number; y: number; r: number; title: string; rank?: number },
>(items: T[], font = 12, avoid: Box[] = []): (T & { width: number })[] {
  const placed: Box[] = [...avoid];
  const out: (T & { width: number })[] = [];
  const em = font * 0.55;

  for (const it of [...items].sort((a, b) => (a.rank ?? 0) - (b.rank ?? 0) || b.r - a.r)) {
    const max = Math.max(em * 14, it.r * 2.2);
    const text = it.title.length * em;
    const width = Math.min(max, text + 20);
    const height = Math.min(2, Math.ceil(text / (max - 20))) * font * 1.25 + 6;

    // The centre first, then towards the top or bottom of the circle, then to either side.
    for (const [dx, dy] of NUDGES) {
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
