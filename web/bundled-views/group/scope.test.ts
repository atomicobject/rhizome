import type { DisplayGroupMember } from "@rhizome/kit";
import { expect, it } from "vitest";

import { AGGREGATE, AGGREGATE_PARTS, SCOPE_GROUPS, SUMMARIES } from "./__fixtures__/aggregate.ts";
import { TYPE_DOCS } from "./__fixtures__/groups.ts";
import { aggregatePath, parseAggregate, UNTYPED } from "./aggregate.ts";
import {
  edgeKey,
  groupBandId,
  interfaceBandId,
  linkModel,
  mapNodes,
  outsideTypes,
  relationUse,
  scopeModel,
  scopeOf,
  typeLinks,
  type Scope,
  type ScopeInput,
  type ScopeModel,
} from "./scope.ts";

const members =
  AGGREGATE.members ??
  (() => {
    throw new Error("no members");
  })();

const pairs = AGGREGATE.links ?? [];

function built(input: Partial<ScopeInput> & { scope: Scope }): ScopeModel {
  const model = scopeModel({
    groups: SCOPE_GROUPS.groups,
    members,
    summaries: SUMMARIES,
    ...input,
  });

  if (!model) throw new Error("no scope");

  return model;
}

const planning = built({ scope: { kind: "group", group: "Planning" } });

const workspace = built({ scope: { kind: "workspace" } });

const WORK = interfaceBandId("Work");

const everyBand = () => true;

const openBands = () => false;

it("reads one part per request and leaves the others out", () => {
  expect(aggregatePath("links")).toBe("/api/v1/ontology/shape?parts=links");
  const parsed = parseAggregate(AGGREGATE_PARTS.links);

  expect(parsed.members).toBeNull();
  expect(parsed.folders).toBeNull();
  expect(parsed.links?.[1]).toMatchObject({ a: "Area", b: "Story", links: 5, relationLinks: 4 });
  expect(parsed.facts).toEqual({
    rebuilding: false,
    totalNotes: 49,
    typedNotes: 29,
    untypedNotes: 20,
    ambiguousNotes: 3,
  });
  // Change times arrive in seconds and read as milliseconds.
  expect(members.types.get("Story")?.lastChanged).toBeGreaterThan(1e12);
  expect(parseAggregate(null).facts.totalNotes).toBe(0);
});

it("maps the view context to a scope", () => {
  expect(scopeOf({ kind: "workspace" })).toEqual({ kind: "workspace" });
  expect(scopeOf({ kind: "group", group: "Planning" })).toEqual({
    kind: "group",
    group: "Planning",
  });
  expect(scopeOf({ kind: "type", type: "Story" })).toBeNull();
});

it("lists a group's types once, an interface's under its band, most notes first", () => {
  expect(planning.bands).toMatchObject([
    { id: WORK, label: "Work items", types: ["Story", "Bug"], count: 6, issueCount: 2 },
  ]);
  expect(planning.bands[0].members.map((node) => [node.id, node.count])).toEqual([
    ["Story", 4],
    ["Bug", 2],
  ]);
  expect(planning.loose.map((node) => [node.id, node.count])).toEqual([
    ["Area", 6],
    ["Release", 2],
    ["Checklist", 1],
  ]);
  expect(planning.families.get("Story")).toEqual([{ name: "Work", label: "Work items" }]);
  expect(planning.totals).toEqual({ count: 15, issueCount: 2 });
  expect(planning.untyped).toBeNull();
});

it("drops a band that would hold one type, and the group's shared label prefix", () => {
  const story = SCOPE_GROUPS.groups[2].members
    .flatMap((root) => [root, ...root.children])
    .find((entry) => entry.name === "Work")!;

  const alone = built({
    scope: { kind: "group", group: "Solo" },
    groups: [{ name: "Solo", members: [story] }],
    members: {
      ...members,
      types: new Map([...members.types, ["Bug", { ...members.types.get("Bug")!, count: 0 }]]),
    },
  });

  expect(alone.bands).toEqual([]);
  expect(alone.loose.map((node) => node.id)).toEqual(["Story"]);
  expect(alone.empty.map(({ node }) => node.id)).toEqual(["Bug"]);

  const library = built({ scope: { kind: "group", group: "Library" } });
  expect(library.loose.map((node) => node.label)).toEqual(["Glossaries", "Memos"]);
});

it("returns null for a group that no longer exists", () => {
  expect(
    scopeModel({
      scope: { kind: "group", group: "Gone" },
      groups: SCOPE_GROUPS.groups,
      members,
      summaries: SUMMARIES,
    }),
  ).toBeNull();
});

it("leaves embedded types out, and keeps types without notes apart", () => {
  const other = built({ scope: { kind: "group", group: "Other" } });

  expect(other.loose.map((node) => node.id)).toEqual(["Meeting"]);
  expect(other.empty.map(({ node, group }) => [node.id, group])).toEqual([["Notice", null]]);
  expect(other.types.has("Task")).toBe(false);
});

it("bands All notes by named group, then the ungrouped types and the notes without one", () => {
  expect(workspace.bands.map((band) => [band.id, band.count])).toEqual([
    [groupBandId("Library"), 5],
    [groupBandId("People"), 2],
    [groupBandId("Planning"), 15],
  ]);
  expect(workspace.loose.map((node) => node.id)).toEqual(["Meeting"]);
  expect(workspace.untyped).toMatchObject({ id: UNTYPED, label: "No type", count: 20 });
  expect(workspace.groupOf.get("Story")).toBe("Planning");
  expect(workspace.groupOf.has("Meeting")).toBe(false);
  expect(workspace.types.has("Task")).toBe(false);
});

it("draws a closed band as one node and an open band's types in its place", () => {
  const ids = (model: ScopeModel, isClosed: Parameters<typeof mapNodes>[1]) =>
    mapNodes(model, isClosed).map((node) => node.id);

  expect(ids(workspace, everyBand)).toEqual([
    UNTYPED,
    groupBandId("Planning"),
    groupBandId("Library"),
    "Meeting",
    groupBandId("People"),
  ]);
  expect(ids(workspace, (band) => band.id !== groupBandId("Planning"))).toEqual([
    UNTYPED,
    "Area",
    groupBandId("Library"),
    "Meeting",
    "Story",
    "Bug",
    groupBandId("People"),
    "Release",
    "Checklist",
  ]);
  expect(ids(planning, openBands)).toEqual(["Area", "Story", "Bug", "Release", "Checklist"]);
  expect(ids(planning, everyBand)).toEqual(["Area", WORK, "Release", "Checklist"]);
});

it("rolls type-pair links up to the drawn nodes and keeps a node's own links apart", () => {
  const links = linkModel(mapNodes(planning, everyBand), pairs);

  expect(links.edges.map((edge) => [edge.key, edge.links, edge.relation])).toEqual([
    [edgeKey("Area", WORK), 6, true],
    [edgeKey("Checklist", "Release"), 1, true],
    [edgeKey("Release", WORK), 1, true],
  ]);
  expect(links.edgeIndex.get(edgeKey("Area", WORK))).toMatchObject({
    relationLinks: 5,
    plainLinks: 1,
    fields: [
      { type: "Story", field: "area", count: 4 },
      { type: "Bug", field: "area", count: 1 },
    ],
  });
  // Bug links to Story inside the Work band, and Area notes link to each other.
  expect([...links.self]).toEqual([
    ["Area", 2],
    [WORK, 2],
  ]);

  const open = linkModel(mapNodes(planning, openBands), pairs);
  expect(open.edgeIndex.get(edgeKey("Bug", "Story"))?.links).toBe(2);
});

it("classifies an edge by whether relation links are at least half of it", () => {
  const links = linkModel(mapNodes(planning, everyBand), [
    { a: "Area", b: "Release", links: 4, relationLinks: 2, plainLinks: 2, fields: [] },
    { a: "Checklist", b: "Release", links: 3, relationLinks: 1, plainLinks: 2, fields: [] },
  ]);

  expect(links.edgeIndex.get(edgeKey("Area", "Release"))?.relation).toBe(true);
  expect(links.edgeIndex.get(edgeKey("Checklist", "Release"))?.relation).toBe(false);
});

it("keeps a closed group's internal links on its node, not as edges, at All notes", () => {
  const links = linkModel(mapNodes(workspace, everyBand), pairs);

  expect(links.self.get(groupBandId("Planning"))).toBe(12);
  expect(links.edges.map((edge) => [edge.a, edge.b, edge.links, edge.relation])).toEqual([
    ["Meeting", UNTYPED, 6, false],
    ["Meeting", groupBandId("People"), 4, false],
    [UNTYPED, groupBandId("Planning"), 3, false],
    [UNTYPED, groupBandId("Library"), 2, false],
    [groupBandId("People"), groupBandId("Planning"), 2, true],
  ]);
});

it("does not draw a type's own links as an edge between two groups that share it", () => {
  const shared = built({
    scope: { kind: "workspace" },
    groups: [
      ...SCOPE_GROUPS.groups,
      { name: "Triage", members: [{ ...SCOPE_GROUPS.groups[2].members[0], children: [] }] },
    ],
  });

  const links = linkModel(mapNodes(shared, everyBand), pairs);

  expect(
    shared.bands.filter((band) => band.types.includes("Story")).map((band) => band.id),
  ).toEqual([groupBandId("Planning"), groupBandId("Triage")]);
  // Area–Story, Area–Bug, and Release–Bug cross from Planning's own types into
  // Triage's; Bug–Story lies inside both groups, so it counts in each and
  // joins neither to the other.
  expect(links.edgeIndex.get(edgeKey(groupBandId("Planning"), groupBandId("Triage")))?.links).toBe(
    7,
  );
  expect(links.self.get(groupBandId("Triage"))).toBe(2);
  expect(links.self.get(groupBandId("Planning"))).toBe(12);
});

it("lists the types one type links with, and its links among its own notes", () => {
  expect(typeLinks("Area", pairs)).toMatchObject({
    own: 2,
    others: [
      { type: "Story", links: 5, relation: true, plainLinks: 1 },
      { type: "Bug", links: 1, relation: true, plainLinks: 0 },
    ],
  });
  expect(typeLinks("Glossary", pairs)).toEqual({ own: 0, others: [] });
});

it("lists the types outside a group by their links with its own, and none at All notes", () => {
  expect(outsideTypes(planning, pairs)).toEqual([
    { type: UNTYPED, links: 3, byMember: [{ type: "Story", links: 3 }] },
    { type: "Person", links: 2, byMember: [{ type: "Story", links: 2 }] },
  ]);
  expect(outsideTypes(workspace, pairs)).toEqual([]);
});

it("counts the links each relation field makes, unused ones included, broad ones left out", () => {
  const used = (type: keyof typeof TYPE_DOCS) =>
    relationUse(TYPE_DOCS[type], pairs, SUMMARIES).map(({ field, count }) => [field, count]);

  expect(used("Release")).toEqual([
    ["works", 1],
    ["checklist", 1],
    ["area", 0],
  ]);
  // Memo's only link field is typed by the broad `Note`.
  expect(used("Memo")).toEqual([]);

  // A relation toward a type written inside other notes has no counted links.
  const embedded = new Map([
    ...SUMMARIES,
    ["Checklist", { ...SUMMARIES.get("Checklist")!, embedded: true }],
  ]);

  expect(
    relationUse(TYPE_DOCS.Release, pairs, embedded).map((relation) => relation.field),
  ).not.toContain("checklist");
});

/** Interfaces IA(A, B) and IB(B, C) in one group, beside a type X that links to B. */
function overlapping(scope: Scope) {
  const entry = (
    name: string,
    kind: "type" | "interface",
    implementors: string[] = [],
  ): DisplayGroupMember => ({
    name,
    kind,
    label: name,
    pluralLabel: name,
    count: 0,
    issueCount: 0,
    implementors,
    children: implementors.map((type) => entry(type, "type")),
  });

  const stats = (name: string, count: number, issueCount: number) => ({
    name,
    count,
    issueCount,
    lastChanged: null,
    lifecycle: null,
    gaps: [],
  });

  return built({
    scope,
    groups: [
      {
        name: "Ops",
        members: [
          entry("IA", "interface", ["A", "B"]),
          entry("IB", "interface", ["B", "C"]),
          entry("X", "type"),
        ],
      },
    ],
    members: {
      types: new Map(
        (
          [
            ["A", 3, 1],
            ["B", 2, 2],
            ["C", 3, 0],
            ["X", 1, 0],
          ] as const
        ).map(([name, count, issues]) => [name, { ...stats(name, count, issues), targetSets: [] }]),
      ),
      interfaces: new Map([
        ["IA", { ...stats("IA", 5, 3), implementors: ["A", "B"] }],
        ["IB", { ...stats("IB", 5, 2), implementors: ["B", "C"] }],
      ]),
      untyped: { count: 0, links: 0 },
    },
    summaries: new Map(),
  });
}

it("lets overlapping interfaces both hold a shared type and counts it once in totals", () => {
  const ops = overlapping({ kind: "group", group: "Ops" });

  expect(ops.bands.map((band) => [band.id, band.types, band.count])).toEqual([
    [interfaceBandId("IA"), ["A", "B"], 5],
    [interfaceBandId("IB"), ["B", "C"], 5],
  ]);
  expect(ops.totals).toEqual({ count: 9, issueCount: 3 });
  // Two open bands hold B, and the map draws it once.
  expect(
    mapNodes(ops, openBands)
      .map((node) => node.id)
      .sort(),
  ).toEqual(["A", "B", "C", "X"]);

  const links = linkModel(mapNodes(ops, everyBand), [
    { a: "B", b: "X", links: 1, relationLinks: 1, plainLinks: 0, fields: [] },
  ]);

  expect(links.edgeIndex.get(edgeKey(interfaceBandId("IA"), "X"))?.links).toBe(1);
  expect(links.edgeIndex.get(edgeKey(interfaceBandId("IB"), "X"))?.links).toBe(1);
  expect(overlapping({ kind: "workspace" }).bands).toMatchObject([
    { id: groupBandId("Ops"), count: 9, issueCount: 3 },
  ]);
});
