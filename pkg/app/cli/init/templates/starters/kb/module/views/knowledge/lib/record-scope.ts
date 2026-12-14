/** Record-page reads for one assertion or one source: the opened record with its citation
 * evidence, then only the declarations and records its relationships name. Whole-KB input is
 * body-free inventory (the orientation query, the frontmatter connections that exist, and the
 * conflict registry); bodies and Connections sections are read for the records in scope only.
 * Kit-free: reads are injected, so `node --test` and the Go integration test run this text. */
import { ARTIFACT_SUPPORTED_BY, REFERENCES, canonicalEdges, makeResolver } from "./relations.ts";
import type { Edge } from "./relations.ts";
import { citations, conflictPair, declaredConnections } from "./knowledge.ts";
import type {
  Artifact,
  Assertion,
  Citation,
  Concept,
  Declaring,
  Knowledge,
  RecordLink,
  Source,
  relationships,
} from "./knowledge.ts";
import { ROOT_MAX } from "./queries.ts";
import type { Orientation } from "./site.ts";

export type Graph = ReturnType<typeof relationships>;
export type Reads = {
  graphql<T>(query: string, variables?: Record<string, string>): Promise<T>;
  nodes<T>(refs: string[], selection: string): Promise<{ nodes: T[]; complete: boolean }>;
  /** Whether typed root `root` of a read's `data` reports complete coverage. */
  complete(data: object, root: string): boolean;
};

/** `neighborhood(first:)` and `nodes(refs:)` both stop at 200. */
const NEIGHBOR_MAX = 200;
/** Supersession hops read before the chain is reported incomplete, as the decision scope does. */
const CHAIN_ROUNDS = 8;

const REF = "ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }";
const LINK = `${REF} path kbId title headline`;
export const FRONTMATTER_FIELDS = [
  "frontmatterSupports",
  "frontmatterRefines",
  "frontmatterDependsOn",
  "frontmatterContradicts",
  "frontmatterSupersedes",
  "frontmatterResolves",
  "frontmatterRelatesTo",
  "frontmatterCorroboratedBy",
  "frontmatterSupportedBy",
  "frontmatterSupersededBy",
  "frontmatterResolvedBy",
] as const;
const DECLARED = `${FRONTMATTER_FIELDS.join(" ")} connectionsSection { ${REF} content workspace { fields { name values } } }`;
const SOURCE = `${LINK} name content frontmatter sourcePaths locatorScheme kind speakerRole ingestedAt extractedAssertionIds`;
const RELATED = `${LINK} kind confidence status validFrom validUntil updatedAt ${DECLARED}`;
const CITER = `${LINK} provenanceSource provenanceLocator sourcesSection { citations { recordedLink sources { ${LINK} } } }`;

/** The opened assertion with every recorded field, its cited sources with their text, and the
 * source inventory its `provenance.source` resolves against (IDs and slugs, ambiguity included). */
export const ASSERTION_EVIDENCE_QUERY = `query AssertionEvidence($ref: String!) {
  node(ref: $ref) { ... on Assertion {
    ${LINK} content kind confidence status attestation validFrom validUntil products
    reviewedBy reviewedAt updatedAt priority horizon speaker speakerRole extractedBy
    provenanceSource provenanceLocator provenanceSpeaker provenanceSpeakerRole provenanceExtractedBy provenanceQuoteHash
    contradictsRows supportsRows
    ${DECLARED}
    sourcesSection { citations { recordedLink sources { ${SOURCE} } } }
    concepts { ${LINK} name }
  } }
  source(first: ${ROOT_MAX}) { ${LINK} name }
}`;
export const SOURCE_SELECTION = `... on Source { ${SOURCE} }`;

/** Every frontmatter connection in the KB, one alias per field, from the index. It is the only way
 * to find a claim that declares a connection in frontmatter: such a value is not an indexed link. */
export const FRONTMATTER_QUERY = `{
  ${FRONTMATTER_FIELDS.map((f) => `${f}: assertion(first: ${ROOT_MAX}, filters: [{ field: "${f}", op: exists }]) { path ${f} }`).join("\n  ")}
}`;
export type FrontmatterInventory = Partial<Record<string, Declaring[]>>;

export const CONFLICT_REGISTRY_QUERY = `{
  conflictRegistry(first: ${ROOT_MAX}) {
    groups { entries { ${REF} path title assertions { ${LINK} } fields { label value } } }
  }
}`;
export type Registry = Pick<Knowledge, "conflictRegistry">;

/** A claim or artifact that may declare a relationship to the opened claim: what it declares and
 * the facts its row shows. No body. */
export const NEIGHBOR_SELECTION = `... on Assertion { ${RELATED} } ... on Artifact { ${LINK} name status graphSyncedAt supportedBy { ${LINK} } additionalAssertionReferences { ${LINK} } }`;
/** The other claim of a registry conflict, whose text the page compares. */
export const CONTESTED_SELECTION = `... on Assertion { ${RELATED} content }`;

export const SOURCE_CITERS_QUERY = `query SourceCiters($ref: String!) { node(ref: $ref) { ... on Source { linkingAssertions { ${CITER} } } } }`;
export const CITER_SELECTION = `... on Assertion { ${CITER} }`;

/** `node(ref:)` reads `#` as a fragment separator, so a note path that holds one is spelled out. */
export const noteRef = (path: string) =>
  path.includes("#") ? JSON.stringify({ notePath: path, kind: "NOTE" }) : path;

const inbound = (type: string) =>
  `neighborhood(direction: INBOUND, type: "${type}", first: ${NEIGHBOR_MAX}) { truncated edges { target { notePath } } }`;
/** Who may declare a connection to each target: the assertion notes that link it, and the
 * assertions whose text spells its KB ID (the index resolves slug links only, so a `[[a-…]]`
 * bullet is found by lexical search). `citers` also reads the artifacts linking the first target.
 * shortcut: a Connections bullet naming a bare slug without link brackets is found by neither;
 * add a slug search if a vault authors those. */
export function declarersQuery(targets: { path: string; kbId?: string | null }[], citers: boolean) {
  return `{
  ${targets
    .map((t, i) =>
      [
        `l${i}: node(ref: ${JSON.stringify(noteRef(t.path))}) { linking: ${inbound("Assertion")}${citers && i === 0 ? ` citing: ${inbound("Artifact")}` : ""} }`,
        ...(t.kbId?.trim()
          ? [
              `k${i}: assertion(text: ${JSON.stringify(t.kbId.trim())}, first: ${NEIGHBOR_MAX}) { path }`,
            ]
          : []),
      ].join("\n  "),
    )
    .join("\n  ")}
}`;
}
type Inbound = { truncated: boolean; edges: { target: { notePath: string } }[] };
type Declarers = Partial<
  Record<`l${number}`, { linking?: Inbound; citing?: Inbound } | null> &
    Record<`k${number}`, { path: string }[]>
>;

// The orientation query selects `ref` on every root; its `Root` type leaves it loose.
const links = <T>(rows: T[]) => rows as (T & RecordLink)[];
const sourceStub = (s: RecordLink & { extractedAssertionIds?: string[] | null }): Source => ({
  ...s,
  content: "",
  sourcePaths: [],
  frontmatter: {},
  extractedAssertionIds: s.extractedAssertionIds ?? [],
});
const claim = (a: Partial<Assertion> & RecordLink): Assertion => ({
  content: "",
  concepts: [],
  ...a,
});
const resolver = (rows: RecordLink[]) =>
  makeResolver(rows.map((r) => ({ key: r.path, kbId: r.kbId, notePath: r.path })));

// One universe per orientation result: every record page in a frame shares its records and
// resolvers instead of holding a graph of the whole KB each.
const universes = new WeakMap<Orientation, ReturnType<typeof buildUniverse>>();
function buildUniverse(o: Orientation) {
  const assertions = links(o.assertion).map((a) => claim(a));
  const sources = links(o.source).map(sourceStub);
  const concepts: Concept[] = links(o.concept).map((c) => ({
    ...c,
    relatedConceptsSection: undefined,
    linkedAssertions: c.linkedAssertions ?? [],
    linkingAssertions: c.linkingAssertions ?? [],
  }));
  const artifacts: Artifact[] = links(o.artifact).map((r) => ({
    ...r,
    supportedBy: [],
    additionalAssertionReferences: [],
    conceptReferences: [],
    sourceReferences: [],
    artifactReferences: [],
  }));
  const all: Graph["all"] = [...assertions, ...sources, ...concepts, ...artifacts];
  const resolve = resolver(all);
  const graph: Graph = { edges: [], dangling: [], all, resolve };
  return {
    assertions,
    sources,
    concepts,
    all,
    byPath: new Map(all.map((r) => [r.path, r] as const)),
    order: new Map(all.map((r, i) => [r.path, i] as const)),
    resolve,
    resolveSource: resolver(sources),
    /** Links resolve and open before any relationship is read: the universe with no edges. */
    graph,
  };
}
/** Every record the orientation query names, as body-free stand-ins, with the resolvers the
 * whole-KB graph used: all four record types for links, sources alone for citations. */
export function universeOf(o: Orientation) {
  let universe = universes.get(o);
  if (!universe) universes.set(o, (universe = buildUniverse(o)));
  return universe;
}

/** The evidence query's claim: each Sources link carries its source in full. */
type Opened = Assertion & { sourcesSection?: { citations: { sources: Source[] }[] } };
export type AssertionEvidence = {
  a: Assertion;
  citations: Citation[];
  /** What a short read left out, named as the page's Incomplete notice names it. */
  incomplete: string[];
};
/** The opened assertion and its citations, each with its source's text. Null when `path` names no
 * assertion. Nothing here waits on a whole-KB read of assertions. */
export async function readAssertionEvidence(
  path: string,
  reads: Reads,
): Promise<AssertionEvidence | null> {
  const data = await reads.graphql<{ node: Opened | null; source: RecordLink[] }>(
    ASSERTION_EVIDENCE_QUERY,
    { ref: noteRef(path) },
  );
  if (!data.node?.path) return null;
  const a = data.node;
  let short = !reads.complete(data, "source");
  const cited = new Map<string, Source>();
  for (const c of a.sourcesSection?.citations ?? [])
    for (const s of c.sources) cited.set(s.path, s);
  const listed = new Set(data.source.map((s) => s.path));
  // Each source once: a duplicate would make the origin's own ID ambiguous.
  const pool = () => [
    ...data.source.map((s) => cited.get(s.path) ?? sourceStub(s)),
    ...[...cited.values()].filter((s) => !listed.has(s.path)),
  ];
  let rows = citations(a, pool());
  const origin = rows.find((c) => c.origin)?.source;
  if (origin && !cited.has(origin.path)) {
    // `provenance.source` names a source the Sources section does not link: read its text too.
    const read = await reads.nodes<Source>([noteRef(origin.path)], SOURCE_SELECTION);
    short ||= !read.complete;
    for (const s of read.nodes) if (s?.path) cited.set(s.path, s);
    rows = citations(a, pool());
  }
  return { a, citations: rows, incomplete: short ? ["source"] : [] };
}

// One index per pair of results: which claims' frontmatter names each record.
const frontmatterIndexes = new WeakMap<
  Orientation,
  WeakMap<FrontmatterInventory, ReturnType<typeof buildFrontmatterIndex>>
>();
function buildFrontmatterIndex(o: Orientation, inventory: FrontmatterInventory) {
  const { resolve } = universeOf(o);
  const rows = new Map<string, Declaring>();
  const declarers = new Map<string, Set<string>>();
  for (const field of FRONTMATTER_FIELDS)
    for (const row of inventory[field] ?? []) {
      rows.set(row.path, { ...rows.get(row.path), ...row });
      for (const raw of row[field] ?? []) {
        const target = resolve(raw);
        if (!target) continue;
        if (!declarers.has(target)) declarers.set(target, new Set());
        declarers.get(target)!.add(row.path);
      }
    }
  return { rows, declarers };
}
function frontmatterIndex(o: Orientation, inventory: FrontmatterInventory) {
  let byInventory = frontmatterIndexes.get(o);
  if (!byInventory) frontmatterIndexes.set(o, (byInventory = new WeakMap()));
  let index = byInventory.get(inventory);
  if (!index) byInventory.set(inventory, (index = buildFrontmatterIndex(o, inventory)));
  return index;
}

// Rows in the order the whole-KB read gave them, so lists keep the order they had.
const byOrder = (order: Map<string, number>) => (x: { path: string }, y: { path: string }) =>
  (order.get(x.path) ?? Infinity) - (order.get(y.path) ?? Infinity);

/** Every record joined to `start` by `supersedes` edges, in either direction. */
function supersession(start: string, edges: Edge[]) {
  const reached = new Set([start]);
  for (let changed = true; changed;) {
    changed = false;
    for (const e of edges)
      if (e.rel === "supersedes" && reached.has(e.from) !== reached.has(e.to)) {
        reached.add(e.from);
        reached.add(e.to);
        changed = true;
      }
  }
  return reached;
}

export type AssertionScope = { data: Knowledge; graph: Graph; incomplete: string[] };
/** The opened assertion's relationships, as the whole-KB graph gave them for this record: its own
 * declarations, every declaration that names it or a claim in its supersession history (Connections
 * bullets by slug or KB ID, declared inverses, unknown fields, frontmatter), the registry conflicts
 * it is in, and the artifacts that cite it. `data` holds every record as a body-free stand-in, with
 * the records in scope read in full where the page shows more than a link.
 * shortcut: a Connections link the index resolves to a note outside the KB, or leaves ambiguous,
 * while the KB resolver would resolve it, is not found; read every Connections section if a vault
 * relies on that. */
export async function readAssertionScope(
  evidence: AssertionEvidence,
  inventory: { orientation: Orientation; frontmatter: FrontmatterInventory; registry: Registry },
  reads: Reads,
): Promise<AssertionScope> {
  const { a } = evidence;
  const { orientation, frontmatter, registry } = inventory;
  const universe = universeOf(orientation);
  const declared = frontmatterIndex(orientation, frontmatter);
  const incomplete = new Set(evidence.incomplete);
  for (const root of ["assertion", "source", "concept", "artifact"])
    if (!reads.complete(orientation, root)) incomplete.add(root);
  if (FRONTMATTER_FIELDS.some((f) => !reads.complete(frontmatter, f)))
    incomplete.add("frontmatter connection");
  if (!reads.complete(registry, "conflictRegistry")) incomplete.add("conflictRegistry");

  const claims = new Map([[a.path, a]]);
  const artifacts = new Map<string, Artifact>();
  const read = async (paths: Iterable<string>, selection: string, what: string) => {
    const refs = [...new Set(paths)].map(noteRef);
    if (!refs.length) return;
    const result = await reads.nodes<RecordLink & Partial<Assertion> & Partial<Artifact>>(
      refs,
      selection,
    );
    if (!result.complete) incomplete.add(what);
    for (const n of result.nodes) {
      if (!n?.path) continue;
      if (n.ref.typeName === "Artifact")
        artifacts.set(n.path, {
          supportedBy: [],
          additionalAssertionReferences: [],
          conceptReferences: [],
          sourceReferences: [],
          artifactReferences: [],
          ...n,
        });
      else claims.set(n.path, claim(n));
    }
  };

  const conflicts = registry.conflictRegistry
    .flatMap((r) => r.groups.flatMap((g) => g.entries))
    .map((c) => conflictPair(c, universe.resolve))
    .filter((pair) => pair.includes(a.path));
  await read(
    conflicts.flat().filter((p) => p !== a.path),
    CONTESTED_SELECTION,
    "assertion",
  );

  let history = new Set([a.path]);
  const declarations = () => {
    const rows = new Map<string, Declaring>();
    for (const member of history)
      for (const path of declared.declarers.get(member) ?? [])
        rows.set(path, declared.rows.get(path)!);
    for (const c of claims.values()) rows.set(c.path, c);
    return canonicalEdges(
      declaredConnections([...rows.values()].sort(byOrder(universe.order)), universe.resolve),
    );
  };
  // Frontmatter declarations are already here, so the history grows through them without a read.
  const grow = () => {
    for (;;) {
      const next = supersession(a.path, declarations().edges);
      if (next.size === history.size) return;
      history = next;
    }
  };

  const asked = new Set<string>();
  for (let round = 0; ; round++) {
    grow();
    const targets = [...history].filter((p) => !asked.has(p));
    if (!targets.length) break;
    if (round === CHAIN_ROUNDS) {
      incomplete.add("linking assertion");
      break;
    }
    const found = await reads.graphql<Declarers>(
      declarersQuery(
        targets.map((path) => ({
          path,
          kbId: claims.get(path)?.kbId ?? universe.byPath.get(path)?.kbId,
        })),
        round === 0,
      ),
    );
    const candidates = new Set(targets);
    targets.forEach((path, i) => {
      asked.add(path);
      const node = found[`l${i}`];
      const ids = found[`k${i}`] ?? [];
      if (node?.linking?.truncated || ids.length >= NEIGHBOR_MAX)
        incomplete.add("linking assertion");
      if (node?.citing?.truncated) incomplete.add("citing artifact");
      for (const e of [...(node?.linking?.edges ?? []), ...(node?.citing?.edges ?? [])])
        candidates.add(e.target.notePath);
      for (const hit of ids) candidates.add(hit.path);
    });
    await read(
      [...candidates].filter((p) => !claims.has(p) && !artifacts.has(p)),
      NEIGHBOR_SELECTION,
      "linking assertion",
    );
  }

  const { edges, dangling } = declarations();
  for (const artifact of [...artifacts.values()].sort(byOrder(universe.order)))
    for (const [rows, rel] of [
      [artifact.supportedBy, ARTIFACT_SUPPORTED_BY],
      [artifact.additionalAssertionReferences, REFERENCES],
    ] as const)
      if (rows.some((r) => r.path === a.path))
        edges.push({ from: artifact.path, to: a.path, rel, declaredBy: [] });
  const cited = new Map(
    evidence.citations.flatMap((c) => (c.source ? [[c.source.path, c.source] as const] : [])),
  );
  return {
    data: {
      assertion: universe.assertions.map((s) => claims.get(s.path) ?? s),
      source: universe.sources.map((s) => cited.get(s.path) ?? s),
      concept: universe.concepts,
      artifact: [...artifacts.values()],
      conflictRegistry: registry.conflictRegistry,
    },
    graph: { edges, dangling, all: universe.all, resolve: universe.resolve },
    incomplete: [...incomplete],
  };
}

/** The claims that cite `source`, for its text margins: the assertions that link it, and those
 * whose `provenance.source` resolves to it. `citations()` decides, against every source. */
export async function readSourceCiters(source: Source, orientation: Orientation, reads: Reads) {
  const universe = universeOf(orientation);
  const data = await reads.graphql<{ node: { linkingAssertions?: Partial<Assertion>[] } | null }>(
    SOURCE_CITERS_QUERY,
    { ref: noteRef(source.path) },
  );
  const linking = links(data.node?.linkingAssertions ?? []);
  const have = new Set(linking.map((l) => l.path));
  const extra = orientation.assertion
    .filter(
      (c) =>
        c.provenanceSource &&
        !have.has(c.path) &&
        universe.resolveSource(c.provenanceSource) === source.path,
    )
    .map((c) => noteRef(c.path));
  const read = extra.length
    ? await reads.nodes<Partial<Assertion> & RecordLink>(extra, CITER_SELECTION)
    : { nodes: [], complete: true };
  return {
    assertion: [...linking, ...read.nodes.filter((n) => n?.path)]
      .map((n) => claim(n))
      .sort(byOrder(universe.order)),
    source: universe.sources.map((s) => (s.path === source.path ? source : s)),
    incomplete:
      !read.complete ||
      !reads.complete(orientation, "assertion") ||
      !reads.complete(orientation, "source"),
  };
}
