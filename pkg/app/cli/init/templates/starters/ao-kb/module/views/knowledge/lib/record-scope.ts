/** One claim's own read: its recorded fields, its citations and the text of the sources they name.
 * A leaf or a claim's page needs this much and no whole-KB read of claim bodies. Kit-free: reads
 * are injected, so `node --test` runs this text. */
import { citations } from "./knowledge.ts";
import type { Assertion, Citation, RecordLink, Source, relationships } from "./knowledge.ts";
import { ROOT_MAX, noteRef } from "./queries.ts";
import { makeResolver } from "./relations.ts";
import type { Orientation } from "./site.ts";

export type Graph = ReturnType<typeof relationships>;
export type Reads = {
  graphql<T>(query: string, variables?: Record<string, string>): Promise<T>;
  nodes<T>(refs: string[], selection: string): Promise<{ nodes: T[]; complete: boolean }>;
  /** Whether typed root `root` of a read's `data` reports complete coverage. */
  complete(data: object, root: string): boolean;
  /** The answer to `SOURCE_INVENTORY_QUERY` at the generation `claim` was read at, read once and kept
   * while a reader moves through claims. */
  sources(claim: object): Promise<{ source: RecordLink[] }>;
};

const REF = "ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }";
const LINK = `${REF} path aoId title headline`;
const SOURCE = `${LINK} name content frontmatter sourcePaths locatorScheme kind speakerRole ingestedAt extractedAssertionIds workspace { capabilities { readOnlyReason } }`;

/** The opened claim and its cited sources with their text. */
export const ASSERTION_EVIDENCE_QUERY = `query AssertionEvidence($ref: String!) {
  node(ref: $ref) { ... on Assertion {
    ${LINK} content kind confidence status attestation validFrom validUntil products
    reviewedBy reviewedAt updatedAt priority horizon speaker speakerRole extractedBy
    provenanceSource provenanceLocator provenanceSpeaker provenanceSpeakerRole provenanceExtractedBy provenanceQuoteHash
    contradictsRows supportsRows
    workspace { capabilities { readOnlyReason } }
    connectionsSection { ${REF} content workspace { fields { name values } } }
    sourcesSection { citations { recordedLink sources { ${SOURCE} } } }
    concepts { ${LINK} name }
  } }
}`;
/** Every source, without its text: what a claim's `provenance.source` resolves against (IDs and
 * slugs, ambiguity included). */
export const SOURCE_INVENTORY_QUERY = `{ source(first: ${ROOT_MAX}) { ${LINK} name } }`;
export const SOURCE_SELECTION = `... on Source { ${SOURCE} }`;

const links = <T>(rows: T[]) => rows as (T & RecordLink)[];
const stub = (s: RecordLink): Source => ({
  ...s,
  content: "",
  sourcePaths: [],
  frontmatter: {},
  extractedAssertionIds: [],
  workspace: { capabilities: {} },
});

// One graph of links per orientation result, shared by every leaf and page in a frame.
const universes = new WeakMap<Orientation, Graph>();
/** Every record the orientation query names, with the resolver record links use and no
 * relationships: enough for a link in a claim's words to open its record. */
export function universeOf(o: Orientation): Graph {
  const held = universes.get(o);
  if (held) return held;
  const all = [
    ...links(o.assertion),
    ...links(o.source),
    ...links(o.concept),
    ...links(o.artifact),
  ] as Graph["all"];
  const resolve = makeResolver(all.map((r) => ({ key: r.path, aoId: r.aoId, notePath: r.path })));
  const graph: Graph = { edges: [], dangling: [], all, resolve };
  universes.set(o, graph);
  return graph;
}

/** The evidence query's claim: each Sources link carries its source in full. */
type Opened = Assertion & { sourcesSection?: { citations: { sources: Source[] }[] } };
export type AssertionEvidence = {
  a: Assertion;
  citations: Citation[];
  /** What a short read left out, named as the page's Incomplete notice names it. */
  incomplete: string[];
};
/** The claim at `path` with its citations, each with its source's text. Null when `path` names no
 * claim. */
export async function readAssertionEvidence(
  path: string,
  reads: Reads,
): Promise<AssertionEvidence | null> {
  const read = await reads.graphql<{ node: Opened | null }>(ASSERTION_EVIDENCE_QUERY, {
    ref: noteRef(path),
  });
  const a = read.node;
  if (!a?.path) return null;
  const inventory = await reads.sources(read);
  let short = !reads.complete(inventory, "source");
  const cited = new Map<string, Source>();
  for (const c of a.sourcesSection?.citations ?? [])
    for (const s of c.sources) cited.set(s.path, s);
  const listed = new Set(inventory.source.map((s) => s.path));
  // Each source once: a duplicate would make the origin's own ID ambiguous.
  const pool = () => [
    ...inventory.source.map((s) => cited.get(s.path) ?? stub(s)),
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
