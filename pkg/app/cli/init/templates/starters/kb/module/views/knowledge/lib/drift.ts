/** Drift's read (Curation's Gaps & drift tab): what `observations` needs to report sync drift,
 * unresolved references, missing Sources links and retired claims, and nothing else. It selects
 * no body, so the server answers it from the index; the whole-KB evidence read it replaces carries
 * every claim and source body. Kit-free, so `node --experimental-strip-types` can import it. */
import { noteRef } from "./queries.ts";
import type { Artifact, Assertion, Declaring, Knowledge, RecordLink } from "./knowledge.ts";

const REF = "ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }";

/** The index names the notes that need a second read for authored section values. */
export const DRIFT_QUERY = `{
  assertion(first: 5000) {
    ${REF} path kbId title headline status validUntil updatedAt provenanceSource
    frontmatterSupports frontmatterRefines frontmatterDependsOn frontmatterContradicts frontmatterSupersedes
    frontmatterResolves frontmatterRelatesTo frontmatterCorroboratedBy frontmatterSupportedBy frontmatterSupersededBy frontmatterResolvedBy
    sources: sourcesSection { notePath }
    connections: connectionsSection { notePath }
  }
  source(first: 5000) { path kbId }
  concept(first: 5000) { path kbId }
  artifact(first: 5000) {
    ${REF} path kbId title headline name graphSyncedAt
    supportedBy { path } additionalAssertionReferences { path } conceptReferences { path }
    sourceReferences { path } artifactReferences { path }
  }
}`;
export const DRIFT_ROOTS = ["assertion", "source", "concept", "artifact"] as const;

export const DRIFT_SECTIONS = `... on Assertion {
  path connectionsSection { workspace { fields { name values } } }
  sourcesSection { citations { recordedLink sources { path } } }
}`;

type Key = { path: string; kbId?: string | null };
export type DriftClaim = Pick<
  Assertion,
  | "ref"
  | "path"
  | "kbId"
  | "title"
  | "headline"
  | "status"
  | "validUntil"
  | "updatedAt"
  | "provenanceSource"
> &
  Partial<Record<`frontmatter${string}`, string[]>> & {
    sources?: { notePath: string } | null;
    connections?: { notePath: string } | null;
  };
export type DriftRead = {
  assertion: DriftClaim[];
  source: Key[];
  concept: Key[];
  artifact: (RecordLink &
    Pick<Artifact, "graphSyncedAt"> &
    Record<
      | "supportedBy"
      | "additionalAssertionReferences"
      | "conceptReferences"
      | "sourceReferences"
      | "artifactReferences",
      { path: string }[]
    >)[];
};
export type DriftSections = Pick<Declaring, "path" | "connectionsSection"> & {
  sourcesSection?: {
    citations: { recordedLink?: string | null; sources: { path: string }[] }[];
  } | null;
};

/** The refs `DRIFT_SECTIONS` is read for: a path holding `#` is not a plain note ref. */
export const sectionRefs = (claims: DriftClaim[]) =>
  claims
    .filter((claim) => claim.connections || claim.sources)
    .map(({ path }) => noteRef(path));

/** The read as `observations` takes it. Nothing here carries a claim's kind, its concepts, a body
 * or the conflict registry, so only the groups Drift shows are whole: the two sync groups,
 * dangling references, missing Sources links and retired claims. */
export function driftKnowledge(read: DriftRead, sections: DriftSections[]): Knowledge {
  const bullets = new Map(sections.map((s) => [s.path, s]));
  return {
    assertion: read.assertion.map(({ connections: _, sources: _sources, ...claim }) => ({
      ...claim,
      concepts: [],
      ...bullets.get(claim.path),
    })),
    source: read.source,
    concept: read.concept,
    artifact: read.artifact,
    conflictRegistry: [],
  } as unknown as Knowledge;
}
