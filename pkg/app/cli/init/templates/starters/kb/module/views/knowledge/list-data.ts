import { useQuery } from "@tanstack/react-query";
import { graphql, readNodes, typedRootCoverage } from "@rhizome/kit";
import { noteRef } from "./lib/queries.ts";
import { readOriginCoverage } from "./lib/origin-coverage.ts";
import { canonicalEvidencePaths } from "./lib/assertion-window.ts";
import type { Replacement } from "./lib/replacements.ts";
import { declaredConnections, objectKey, origin } from "./lib/knowledge.ts";
import type { Assertion, Coverage, Knowledge, RecordLink, Source } from "./lib/knowledge.ts";
import { canonicalEdges, makeResolver } from "./lib/relations.ts";

export type ListData = Pick<Knowledge, "assertion" | "source" | "concept">;
type Indexed = Assertion & {
  hasSources?: { notePath: string };
  hasConnections?: { notePath: string };
};
type Index = Omit<ListData, "assertion"> & {
  assertion: Indexed[];
  artifact?: Pick<RecordLink, "path" | "kbId">[];
};
const ref = "ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }";
const link = ref + " path kbId title headline";

async function details<T extends Assertion | Source>(
  rows: T[],
  selection: string,
  signal: AbortSignal,
) {
  if (!rows.length) return;
  const result = await readNodes<Partial<T> & { path: string }>(
    rows.map((row) => noteRef(row.path)),
    selection,
    {
      signal,
    },
  );
  const found = new Map(result.nodes.map((node) => [node.path, node]));
  if (!result.complete || rows.some((row) => !found.has(row.path)))
    throw new Error(
      result.errors[0]?.message ??
        result.unresolved[0]?.message ??
        "Some record details could not be read.",
    );
  for (const row of rows) Object.assign(row, found.get(row.path));
}

async function readList(concepts: boolean, searchBody: boolean, signal: AbortSignal) {
  const claims = concepts
    ? ""
    : `
    kind confidence status updatedAt priority horizon products validFrom validUntil
    frontmatterSupersedes frontmatterSupersededBy hasConnections: connectionsSection { notePath }
    provenanceQuoteHash
    concepts { ${link} name }`;
  const indexed = await graphql<Index>(`{
    assertion(first: 5000) {
      ${link} provenanceSource provenanceLocator hasSources: sourcesSection { notePath }
      ${claims} ${searchBody ? "content" : ""}
    }
    source(first: 5000) {
      ${link} name frontmatter sourcePaths locatorScheme kind speakerRole ingestedAt extractedAssertionIds
    }
    concept(first: 5000) {
      ${link} name linkedAssertions { path } linkingAssertions { path }
      ${concepts ? "relatedConceptsSection { relatedConcepts { path } }" : ""}
    }
    ${concepts ? "" : "artifact(first: 5000) { path kbId }"}
  }`);
  const coverage = typedRootCoverage(indexed);
  const roots = concepts
    ? ["assertion", "source", "concept"]
    : ["assertion", "source", "concept", "artifact"];
  const incomplete = roots.filter((root) => coverage?.[root]?.status !== "complete");
  const { concept, artifact = [] } = indexed;
  const source = indexed.source.map((s) => ({ ...s, content: "" }));
  const assertion = indexed.assertion.map((a) => ({
    ...a,
    concepts: a.concepts ?? [],
    content: a.content ?? "",
  }));
  await details(
    assertion.filter((a) => a.hasConnections),
    "... on Assertion { path connectionsSection { workspace { fields { name values } } } }",
    signal,
  );
  const data = { assertion, source, concept };
  if (concepts) return { data, edges: [], incomplete };

  // Keep every kind in the resolver so a shared id or slug stays ambiguous.
  const resolve = makeResolver(
    [...assertion, ...source, ...concept, ...artifact].map(({ path, kbId }) => ({
      key: path,
      kbId,
      notePath: path,
    })),
  );
  const { edges } = canonicalEdges(declaredConnections(assertion, resolve));
  return { data, edges, incomplete };
}

export function useList(concepts: boolean, searchBody: boolean) {
  return useQuery({
    queryKey: ["kb", "lists", concepts, searchBody],
    queryFn: ({ signal }) => readList(concepts, searchBody, signal),
    placeholderData: (previous, query) => (query?.queryKey[2] === concepts ? previous : undefined),
  });
}

type RowEvidence = { count: number; coverage: Coverage };
// Per-ListData table-mode citation cache: expanding a bounded window fetches only newly
// visible rows without leaking across generations or colliding with comparison pair reads.
const tableEvidenceCache = new WeakMap<ListData, Map<string, RowEvidence>>();

export function useListEvidence(
  data: ListData,
  rows: Indexed[],
  pair?: Replacement,
  enabled = true,
  keepPrevious = false,
) {
  const selected: Indexed[] = pair ? [pair.current, pair.replaced] : rows;
  const dataKey = objectKey(data);
  const keyPaths = pair
    ? selected.map((a) => a.path)
    : canonicalEvidencePaths(selected.map((a) => a.path));
  return useQuery({
    enabled,
    queryKey: ["kb", "list-evidence", dataKey, !!pair, keyPaths],
    placeholderData:
      !pair && keepPrevious
        ? (previous, previousQuery) =>
            previousQuery?.queryKey[2] === dataKey && previousQuery?.queryKey[3] === false
              ? previous
              : undefined
        : undefined,
    queryFn: async ({ signal }) => {
      if (pair) {
        const claims = selected.map((a) => ({ ...a }));
        await details(
          claims,
          `... on Assertion { path content
            sourcesSection { citations { recordedLink sources { path } } }
          }`,
          signal,
        );
        const source = data.source.map((s) => ({ ...s }));
        const located = new Set<Source>();
        for (const a of claims) {
          if (!a.provenanceLocator) continue;
          const cited = origin(a, source)?.source;
          if (cited) located.add(cited);
        }
        await details([...located], "... on Source { path content }", signal);
        return { pair: { current: claims[0], replaced: claims[1] }, source };
      }

      let cache = tableEvidenceCache.get(data);
      if (!cache) tableEvidenceCache.set(data, (cache = new Map()));
      const seen = new Set<string>();
      const uniqueRows = selected.filter((a) => !seen.has(a.path) && !!seen.add(a.path));
      const missing = uniqueRows.filter((a) => !cache.has(a.path));
      if (missing.length) {
        const claims = missing.map((a) => ({ ...a }));
        await details(
          claims.filter((a) => a.hasSources),
          `... on Assertion { path
            sourcesSection { citations { recordedLink sources { path } } }
          }`,
          signal,
        );
        const source = data.source.map((s) => ({ ...s }));
        const located = new Set<Source>();
        for (const a of claims) {
          if (!a.provenanceLocator) continue;
          const cited = origin(a, source)?.source;
          if (cited) located.add(cited);
        }
        await details([...located], "... on Source { path content }", signal);
        const computed = await readOriginCoverage(claims, source, undefined, signal);
        for (const a of claims) {
          cache.set(a.path, {
            count: a.sourcesSection?.citations.length ?? 0,
            coverage: computed.get(a.path)!,
          });
        }
      }
      return {
        counts: new Map(uniqueRows.map((a) => [a.path, cache.get(a.path)!.count])),
        coverage: new Map(uniqueRows.map((a) => [a.path, cache.get(a.path)!.coverage])),
      };
    },
  });
}
