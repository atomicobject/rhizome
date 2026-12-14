/** Drift's read (Curation's Gaps & drift tab): what `observations` needs to report sync drift,
 * unresolved references, missing Sources links and retired claims, and nothing else. It selects
 * no body, so the server answers it from the index; the whole-KB evidence read it replaces carries
 * every claim and source body. Kit-free, so `node --experimental-strip-types` can import it. */
import type { Artifact, Assertion, Declaring, Knowledge, RecordLink } from "./knowledge.ts";

const REF = "ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }";

/** Every claim, source, concept and artifact by its indexed fields. `connections` is set when a
 * claim has a Connections section; its bullets follow in `DRIFT_CONNECTIONS`. */
export const DRIFT_QUERY = `{
  assertion(first: 5000) {
    ${REF} path kbId title headline status validUntil updatedAt provenanceSource
    frontmatterSupports frontmatterRefines frontmatterDependsOn frontmatterContradicts frontmatterSupersedes
    frontmatterResolves frontmatterRelatesTo frontmatterCorroboratedBy frontmatterSupportedBy frontmatterSupersededBy frontmatterResolvedBy
    sourcesSection { citations { recordedLink sources { path } } }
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

/** Connections bullets are projected from the note file, and their authored values keep the KB
 * ids that typed links resolve away, so they are read only for the claims that have the section. */
export const DRIFT_CONNECTIONS = `... on Assertion { path connectionsSection { workspace { fields { name values } } } }`;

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
    sourcesSection?: {
      citations: { recordedLink?: string | null; sources: { path: string }[] }[];
    } | null;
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
export type DriftConnections = Pick<Declaring, "path" | "connectionsSection">;

/** The refs `DRIFT_CONNECTIONS` is read for: a path holding `#` is not a plain note ref. */
export const connectionRefs = (claims: DriftClaim[]) =>
  claims
    .filter((claim) => claim.connections)
    .map(({ path }) =>
      path.includes("#") ? JSON.stringify({ notePath: path, kind: "NOTE" }) : path,
    );

/** The read as `observations` takes it. Nothing here carries a claim's kind, its concepts, a body
 * or the conflict registry, so only the groups Drift shows are whole: the two sync groups,
 * dangling references, missing Sources links and retired claims. */
export function driftKnowledge(read: DriftRead, sections: DriftConnections[]): Knowledge {
  const bullets = new Map(sections.map((s) => [s.path, s.connectionsSection]));
  return {
    assertion: read.assertion.map(({ connections: _, ...claim }) => ({
      ...claim,
      concepts: [],
      connectionsSection: bullets.get(claim.path) ?? undefined,
    })),
    source: read.source,
    concept: read.concept,
    artifact: read.artifact,
    conflictRegistry: [],
  } as unknown as Knowledge;
}
