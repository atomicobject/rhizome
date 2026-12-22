// What an Overview scope holds and how its types link (SPEC-0117). Pure.
//
// The table lists every note type once under a band. At All notes a band is a
// named display group; on a group it is an interface its types share. A closed
// band stands for its types as one node on the map.
//
// - scopeOf(context): the scope a view was opened for.
// - scopeModel(input): the scope's bands, the types in none, and its totals.
// - mapNodes(model, closed): what the map draws.
// - linkModel(nodes, pairs): the links between drawn nodes.
// - typeLinks(type, pairs), outsideTypes(model, pairs, label): one type's
//   links, and the types outside a group that link with it.
// - relationUse(doc, pairs, summaries): a type's relation fields and their links.
import {
  sharedLabelPrefix,
  typeLabel,
  type DisplayGroup,
  type TypeDoc,
  type ViewContext,
} from "@rhizome/kit";

import { pluralLabelOf, wordsOf } from "./members.ts";
import { planMembers, type MemberPlan } from "./model.ts";
import {
  UNGROUPED,
  UNTYPED,
  type FieldCount,
  type LinkPair,
  type MemberFigures,
  type TypeFigures,
  type TypeSummary,
} from "./aggregate.ts";

export type Scope = { kind: "group"; group: string } | { kind: "workspace" };

export function scopeOf(context: ViewContext): Scope | null {
  if (context.kind === "workspace") return { kind: "workspace" };

  return context.kind === "group" ? { kind: "group", group: context.group } : null;
}

export type ScopeNode = {
  /** The type's name, `group:<name>` or `interface:<name>` for a band, or `UNTYPED`. */
  id: string;
  kind: "type" | "band" | "untyped";
  label: string;
  /** Concrete note types the node stands for. */
  types: readonly string[];
  /** Notes, each counted once. */
  count: number;
  issueCount: number;
  lastChanged: number | null;
};

/** A type's row. */
export type TypeNode = ScopeNode & {
  kind: "type";
  /** Its label for one note. */
  one: string;
  description: string;
  stats: TypeFigures | null;
};

/** A heading over types: a named group at All notes, or an interface on a group. */
export type ScopeBand = ScopeNode & {
  kind: "band";
  /** Types with notes, most first. */
  members: readonly TypeNode[];
};

export type Family = { name: string; label: string };

export type ScopeModel = {
  scope: Scope;
  bands: readonly ScopeBand[];
  /** Types with notes that no band holds, most notes first. */
  loose: readonly TypeNode[];
  /** Types without notes, and the group each belongs to. */
  empty: readonly { node: TypeNode; group: string | null }[];
  /** Every note type inside the scope. */
  types: ReadonlyMap<string, TypeNode>;
  /** The interfaces navigation lists that each type implements. */
  families: ReadonlyMap<string, readonly Family[]>;
  /** The named group each type belongs to. */
  groupOf: ReadonlyMap<string, string>;
  /** Notes and problems of the scope's types, each type counted once. */
  totals: { count: number; issueCount: number };
  /** Notes without one decided type; null on a group. */
  untyped: ScopeNode | null;
};

export type ScopeInput = {
  scope: Scope;
  groups: readonly DisplayGroup[];
  members: MemberFigures;
  summaries: ReadonlyMap<string, TypeSummary>;
};

export const groupBandId = (group: string) => `group:${group}`;

export const interfaceBandId = (name: string) => `interface:${name}`;

export const byCount = (a: ScopeNode, b: ScopeNode) =>
  b.count - a.count || a.label.localeCompare(b.label);

/** Notes, problems, and last change of concrete types, each type counted once. */
function totalsOf(types: Iterable<string>, members: MemberFigures) {
  const totals = { count: 0, issueCount: 0, lastChanged: 0 };

  for (const type of new Set(types)) {
    const stats = members.types.get(type);
    totals.count += stats?.count ?? 0;
    totals.issueCount += stats?.issueCount ?? 0;
    totals.lastChanged = Math.max(totals.lastChanged, stats?.lastChanged ?? 0);
  }

  return { ...totals, lastChanged: totals.lastChanged || null };
}

/**
 * A group's members without embedded types, each with every note type it
 * stands for: itself, or the types the shape counts as its implementors, even
 * one an earlier member also holds.
 */
function notePlans(group: DisplayGroup, input: ScopeInput): MemberPlan[] {
  const isNote = (type: string) => !input.summaries.get(type)?.embedded;

  return planMembers(group).flatMap((plan) => {
    if (plan.kind === "type")
      return isNote(plan.name) ? [{ ...plan, concreteTypes: [plan.name] }] : [];

    return [
      {
        ...plan,
        concreteTypes:
          input.members.interfaces.get(plan.name)?.implementors ??
          plan.concreteTypes.filter(isNote),
      },
    ];
  });
}

const typesOf = (plans: readonly MemberPlan[]) => [
  ...new Set(plans.flatMap((plan) => plan.concreteTypes)),
];

function typeNode(name: string, input: ScopeInput, prefix = ""): TypeNode {
  const summary = input.summaries.get(name);
  const stats = input.members.types.get(name) ?? null;

  const labels = {
    label: summary && summary.label !== name ? summary.label : wordsOf(name),
    pluralLabel: pluralLabelOf(name, summary?.pluralLabel),
  };

  return {
    id: name,
    kind: "type",
    label: typeLabel(labels, { plural: true, prefix }),
    one: typeLabel(labels, { prefix }),
    description: summary?.description ?? "",
    types: [name],
    count: stats?.count ?? 0,
    issueCount: stats?.issueCount ?? 0,
    lastChanged: stats?.lastChanged ?? null,
    stats,
  };
}

const withNotes = (nodes: readonly TypeNode[]) =>
  nodes.filter((node) => node.count > 0).sort(byCount);

function band(
  id: string,
  label: string,
  names: readonly string[],
  nodes: ReadonlyMap<string, TypeNode>,
  input: ScopeInput,
): ScopeBand {
  return {
    id,
    kind: "band",
    label,
    types: names,
    ...totalsOf(names, input.members),
    members: withNotes(names.flatMap((name) => nodes.get(name) ?? [])),
  };
}

function familiesOf(plans: readonly MemberPlan[]) {
  const families = new Map<string, Family[]>();

  for (const plan of plans) {
    if (plan.kind !== "interface") continue;

    for (const type of plan.concreteTypes) {
      const held = families.get(type) ?? [];

      if (!held.some((family) => family.name === plan.name))
        held.push({ name: plan.name, label: plan.pluralLabel });
      families.set(type, held);
    }
  }

  return families;
}

function groupScope(input: ScopeInput, name: string): ScopeModel | null {
  const group = input.groups.find((candidate) => candidate.name === name);

  if (!group) return null;
  const plans = notePlans(group, input);
  const names = typesOf(plans);
  const plurals = names.map((type) => pluralLabelOf(type, input.summaries.get(type)?.pluralLabel));
  const prefix = sharedLabelPrefix(plurals);
  const types = new Map(names.map((type) => [type, typeNode(type, input, prefix)]));

  // An interface with one type to show adds nothing over that type's own row.
  const bands = plans
    .flatMap((plan) =>
      plan.kind === "interface"
        ? [
            band(
              interfaceBandId(plan.name),
              typeLabel(plan, { plural: true }),
              plan.concreteTypes,
              types,
              input,
            ),
          ]
        : [],
    )
    .filter((entry) => entry.members.length > 1)
    .sort(byCount);

  const banded = new Set(bands.flatMap((entry) => entry.types));
  const { count, issueCount } = totalsOf(names, input.members);

  return {
    scope: input.scope,
    bands,
    loose: withNotes([...types.values()].filter((node) => !banded.has(node.id))),
    empty: [...types.values()]
      .filter((node) => node.count === 0)
      .sort(byCount)
      .map((node) => ({ node, group: null })),
    types,
    families: familiesOf(plans),
    groupOf: new Map(name === UNGROUPED ? [] : names.map((type) => [type, name])),
    totals: { count, issueCount },
    untyped: null,
  };
}

function workspaceScope(input: ScopeInput): ScopeModel {
  const named = input.groups
    .filter((group) => group.name !== UNGROUPED)
    .map((group) => ({ name: group.name, plans: notePlans(group, input) }));

  const groupOf = new Map<string, string>();

  for (const { name, plans } of named)
    for (const type of typesOf(plans)) if (!groupOf.has(type)) groupOf.set(type, name);

  const names = new Set([
    ...groupOf.keys(),
    ...[...input.members.types.keys()].filter((type) => !input.summaries.get(type)?.embedded),
  ]);

  const types = new Map([...names].map((type) => [type, typeNode(type, input)]));
  const { count, issueCount } = totalsOf(names, input.members);

  return {
    scope: input.scope,
    bands: named
      .map(({ name, plans }) => band(groupBandId(name), name, typesOf(plans), types, input))
      .filter((entry) => entry.members.length > 0),
    loose: withNotes([...types.values()].filter((node) => !groupOf.has(node.id))),
    empty: [...types.values()]
      .filter((node) => node.count === 0)
      .sort(byCount)
      .map((node) => ({ node, group: groupOf.get(node.id) ?? null })),
    types,
    families: familiesOf(input.groups.flatMap((group) => notePlans(group, input))),
    groupOf,
    totals: { count, issueCount },
    untyped: {
      id: UNTYPED,
      kind: "untyped",
      label: NO_TYPE,
      types: [UNTYPED],
      count: input.members.untyped.count,
      issueCount: 0,
      lastChanged: null,
    },
  };
}

/** What a note without one decided type is called. */
export const NO_TYPE = "No type";

/** The scope's bands and types; null when the group no longer exists. */
export function scopeModel(input: ScopeInput): ScopeModel | null {
  return input.scope.kind === "workspace"
    ? workspaceScope(input)
    : groupScope(input, input.scope.group);
}

/**
 * What the map draws, most notes first: each type with notes, or its band
 * while that is closed, and the notes without a type. A type two open bands
 * hold is drawn once.
 */
export function mapNodes(model: ScopeModel, isClosed: (band: ScopeBand) => boolean): ScopeNode[] {
  const drawn = new Map<string, ScopeNode>();

  for (const entry of model.bands)
    for (const node of isClosed(entry) ? [entry] : entry.members) drawn.set(node.id, node);

  for (const node of model.loose) drawn.set(node.id, node);

  if (model.untyped?.count) drawn.set(model.untyped.id, model.untyped);

  return [...drawn.values()].sort(byCount);
}

export type MapEdge = {
  key: string;
  a: string;
  b: string;
  links: number;
  relationLinks: number;
  plainLinks: number;
  /** Relation links by declaring type and field. */
  fields: readonly FieldCount[];
  /** Relation links are at least half of its links. */
  relation: boolean;
};

export type LinkModel = {
  /** Edges between two distinct nodes, most links first. */
  edges: readonly MapEdge[];
  edgeIndex: ReadonlyMap<string, MapEdge>;
  /** Links among a node's own notes. */
  self: ReadonlyMap<string, number>;
};

export const edgeKey = (a: string, b: string) => (a < b ? `${a}\u0000${b}` : `${b}\u0000${a}`);

function mergeFields(into: FieldCount[], fields: readonly FieldCount[]) {
  for (const field of fields) {
    const known = into.find((entry) => entry.type === field.type && entry.field === field.field);

    if (known) known.count += field.count;
    else into.push({ ...field });
  }
}

/** Relation links are at least half of the links. */
const isRelation = (pair: { links: number; relationLinks: number }) =>
  pair.relationLinks * 2 >= pair.links;

function nodesByType(nodes: readonly ScopeNode[]) {
  const held = new Map<string, string[]>();

  for (const node of nodes)
    for (const type of node.types) held.set(type, [...(held.get(type) ?? []), node.id]);

  return held;
}

/**
 * Type-pair links rolled up to the drawn nodes. Links among one type's own
 * notes stay on its nodes, and so does a link whose two ends two groups both
 * hold, so groups sharing notes get no edge from them. A pair joining the
 * same node from both ends counts once there.
 */
export function linkModel(nodes: readonly ScopeNode[], pairs: readonly LinkPair[]): LinkModel {
  const nodesOf = nodesByType(nodes);
  const edges = new Map<string, Omit<MapEdge, "relation"> & { fields: FieldCount[] }>();
  const self = new Map<string, number>();
  const addSelf = (node: string, links: number) => self.set(node, (self.get(node) ?? 0) + links);

  for (const pair of pairs) {
    const from = nodesOf.get(pair.a) ?? [];
    const to = nodesOf.get(pair.b) ?? [];

    if (pair.a === pair.b) {
      for (const node of from) addSelf(node, pair.links);
      continue;
    }

    const counted = new Set<string>();

    for (const a of from) {
      for (const b of to) {
        const key = edgeKey(a, b);

        // Two groups that both hold both ends hold the link inside each.
        if (counted.has(key) || (a !== b && to.includes(a) && from.includes(b))) continue;
        counted.add(key);

        if (a === b) {
          addSelf(a, pair.links);
          continue;
        }

        const edge = edges.get(key) ?? {
          key,
          a: a < b ? a : b,
          b: a < b ? b : a,
          links: 0,
          relationLinks: 0,
          plainLinks: 0,
          fields: [],
        };

        edge.links += pair.links;
        edge.relationLinks += pair.relationLinks;
        edge.plainLinks += pair.plainLinks;
        mergeFields(edge.fields, pair.fields);
        edges.set(key, edge);
      }
    }
  }

  const list = [...edges.values()]
    .map((edge) => ({ ...edge, relation: isRelation(edge) }))
    .sort((a, b) => b.links - a.links || a.key.localeCompare(b.key));

  return { edges: list, edgeIndex: new Map(list.map((edge) => [edge.key, edge])), self };
}

export type TypeLink = {
  /** The type at the other end, or `UNTYPED`. */
  type: string;
  links: number;
  relation: boolean;
  fields: readonly FieldCount[];
  plainLinks: number;
};

const byLinks = (a: { links: number; type: string }, b: { links: number; type: string }) =>
  b.links - a.links || a.type.localeCompare(b.type);

/** The other types one type's notes link with, in either direction, most links first. */
export function typeLinks(type: string, pairs: readonly LinkPair[]) {
  let own = 0;
  const others: TypeLink[] = [];

  for (const pair of pairs) {
    if ((pair.a !== type && pair.b !== type) || pair.links === 0) continue;

    if (pair.a === pair.b) own += pair.links;
    else
      others.push({
        type: pair.a === type ? pair.b : pair.a,
        links: pair.links,
        relation: isRelation(pair),
        fields: pair.fields,
        plainLinks: pair.plainLinks,
      });
  }

  return { own, others: others.sort(byLinks) };
}

export type OutsideType = {
  /** A type outside the group, or `UNTYPED`. */
  type: string;
  links: number;
  /** Its links with each of the group's types, most first. */
  byMember: readonly { type: string; links: number }[];
};

/** The types outside a group whose notes link with its own; empty at All notes. */
export function outsideTypes(model: ScopeModel, pairs: readonly LinkPair[]): OutsideType[] {
  if (model.scope.kind !== "group") return [];
  const found = new Map<string, { type: string; links: number }[]>();

  for (const pair of pairs) {
    const inside = model.types.has(pair.a);

    if (inside === model.types.has(pair.b) || pair.links === 0) continue;
    const [member, other] = inside ? [pair.a, pair.b] : [pair.b, pair.a];
    found.set(other, [...(found.get(other) ?? []), { type: member, links: pair.links }]);
  }

  return [...found]
    .map(([type, byMember]) => ({
      type,
      links: byMember.reduce((sum, entry) => sum + entry.links, 0),
      byMember: byMember.sort(byLinks),
    }))
    .sort(byLinks);
}

export type RelationUse = { field: string; count: number };

/**
 * A type's relation fields and the links its notes make through each, most
 * used first. A broad field typed by `Note` relates to nothing in particular,
 * and the link counts leave out types written inside other notes, so neither
 * is listed.
 */
export function relationUse(
  doc: TypeDoc,
  pairs: readonly LinkPair[],
  summaries: ReadonlyMap<string, TypeSummary>,
): RelationUse[] {
  const counts = new Map<string, number>();

  for (const field of pairs.flatMap((pair) => pair.fields))
    if (field.type === doc.name)
      counts.set(field.field, (counts.get(field.field) ?? 0) + field.count);

  return doc.fields
    .filter(
      (field) =>
        field.kind === "link" &&
        field.typeName &&
        field.typeName !== "Note" &&
        !summaries.get(field.typeName)?.embedded,
    )
    .map((field) => ({ field: field.name, count: counts.get(field.name) ?? 0 }))
    .sort((a, b) => b.count - a.count);
}
