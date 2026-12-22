// What a claim's leaf, a claim's page and a source's page read: the opened record's evidence on its
// own, and the whole-KB read only where relationships or a source's citers need it.
import { useQuery } from "@tanstack/react-query";
import type { QueryClient } from "@tanstack/react-query";
import {
  graphql,
  readNodes,
  responseGeneration,
  typedRootCoverage,
  useGraphQL,
} from "@rhizome/kit";
import { useKnowledge } from "./data.tsx";
import { objectKey, sourceText } from "./lib/knowledge.ts";
import type { Knowledge, Source } from "./lib/knowledge.ts";
import { readPassage } from "./lib/passage.ts";
import { ORIENTATION_QUERY } from "./lib/queries.ts";
import { SOURCE_INVENTORY_QUERY, readAssertionEvidence, universeOf } from "./lib/record-scope.ts";
import type { AssertionEvidence, Graph, Reads } from "./lib/record-scope.ts";
import type { Orientation } from "./lib/site.ts";
import { loadSourceDocument } from "./lib/source-document.ts";

const reads = ({ client, signal }: { client: QueryClient; signal?: AbortSignal }): Reads => ({
  graphql,
  nodes: (refs, selection) => readNodes(refs, selection, { signal }),
  complete: (data, root) => typedRootCoverage(data)?.[root]?.status === "complete",
  // Nothing observes it, so an index change does not refetch it: a newer claim reads its own.
  sources: (claim) =>
    client.fetchQuery({
      queryKey: ["ao-kb", "source-inventory", responseGeneration(claim)],
      queryFn: () => graphql(SOURCE_INVENTORY_QUERY),
      staleTime: Infinity,
    }),
});

/** Every record the orientation query names, with the resolver record links use. */
export function useUniverse() {
  const query = useGraphQL<Orientation>(ORIENTATION_QUERY);
  return { query, graph: query.data && universeOf(query.data) };
}

/** The claim at `path` with its citations and their sources' text; null data when `path` names no
 * claim. */
export function useAssertionEvidence(path: string) {
  return useQuery({
    queryKey: ["ao-kb", "assertion-evidence", path],
    enabled: !!path,
    queryFn: (context) => readAssertionEvidence(path, reads(context)),
  });
}

/** Each citation's recorded passage. */
export function useEvidencePassages(evidence: AssertionEvidence | null | undefined) {
  return useQuery({
    queryKey: ["ao-kb", "citations", evidence?.a.path, evidence && objectKey(evidence)],
    enabled: !!evidence,
    queryFn: () =>
      Promise.all(
        (evidence?.citations ?? []).map(async (c) => ({
          citation: c,
          passage: await readPassage(c.source && sourceText(c.source), c.locator, c.raw),
        })),
      ),
  });
}

export type AssertionScope = { data: Knowledge; graph: Graph; incomplete: string[] };
/** The relationships a claim's page shows, from the whole-KB read. */
export function useAssertionScope() {
  const { query, data, graph, incomplete } = useKnowledge();
  return {
    queries: [query] as const,
    scope: data && graph ? ({ data, graph, incomplete } satisfies AssertionScope) : undefined,
  };
}

/** A source's text and the recorded passages of the claims that cite it, read when `enabled`. */
export function useSourceDocument(source: Source, enabled: boolean) {
  const { query, data, incomplete } = useKnowledge();
  const document = useQuery({
    queryKey: ["ao-kb", "source-document", source.path, objectKey(source), data && objectKey(data)],
    enabled: enabled && !!data,
    queryFn: async () => ({
      ...(await loadSourceDocument(source, data!)),
      incomplete: incomplete.includes("assertion") || incomplete.includes("source"),
    }),
  });
  return { orientation: query, document };
}
