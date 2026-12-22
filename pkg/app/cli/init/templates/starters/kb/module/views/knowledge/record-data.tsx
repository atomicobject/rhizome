// The record pages' reads (assertion, source): the opened record's evidence first, then its
// relationships over body-free inventory every page shares. The query text and the assembly are
// in `lib/record-scope.ts`.
import { useQuery } from "@tanstack/react-query";
import type { QueryClient } from "@tanstack/react-query";
import {
  graphql,
  readNodes,
  responseGeneration,
  typedRootCoverage,
  useGraphQL,
} from "@rhizome/kit";
import { objectKey, sourceText } from "./lib/knowledge.ts";
import type { Source } from "./lib/knowledge.ts";
import { readPassage } from "./lib/passage.ts";
import { ORIENTATION_QUERY } from "./lib/queries.ts";
import {
  CONFLICT_REGISTRY_QUERY,
  FRONTMATTER_QUERY,
  SOURCE_INVENTORY_QUERY,
  readAssertionEvidence,
  readAssertionScope,
  readSourceCiters,
  universeOf,
} from "./lib/record-scope.ts";
import type {
  AssertionEvidence,
  FrontmatterInventory,
  Reads,
  Registry,
} from "./lib/record-scope.ts";
import type { Orientation } from "./lib/site.ts";
import { loadSourceDocument } from "./lib/source-document.ts";

const reads = ({ client, signal }: { client: QueryClient; signal?: AbortSignal }): Reads => ({
  graphql,
  nodes: (refs, selection) => readNodes(refs, selection, { signal }),
  complete: (data, root) => typedRootCoverage(data)?.[root]?.status === "complete",
  // Nothing observes it, so an index change does not refetch it: a newer claim reads its own.
  sources: (claim) =>
    client.fetchQuery({
      queryKey: ["kb", "source-inventory", responseGeneration(claim)],
      queryFn: () => graphql(SOURCE_INVENTORY_QUERY),
      staleTime: Infinity,
    }),
});

/** Every record the orientation query names, with the resolvers record links use. The query is
 * the one every site page shares; this does not wait on the Related Concepts pairs. */
export function useUniverse() {
  const query = useGraphQL<Orientation>(ORIENTATION_QUERY);
  return { query, universe: query.data && universeOf(query.data) };
}

/** The assertion at `path` with its citations and their sources' text; null data when `path`
 * names no assertion. */
export function useAssertionEvidence(path: string) {
  return useQuery({
    queryKey: ["kb", "assertion-evidence", path],
    enabled: !!path,
    queryFn: (context) => readAssertionEvidence(path, reads(context)),
  });
}

/** Each citation's recorded passage. Keyed on the evidence read alone, so reading relationships
 * afterwards never reads a passage again. */
export function useEvidencePassages(evidence: AssertionEvidence | null | undefined) {
  return useQuery({
    queryKey: ["kb", "citations", evidence?.a.path, evidence && objectKey(evidence)],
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

/** The assertion's relationships. `queries` is every read the scope waits on, for `sectionStatus`. */
export function useAssertionScope(evidence: AssertionEvidence | null | undefined) {
  const orientation = useGraphQL<Orientation>(ORIENTATION_QUERY);
  const frontmatter = useGraphQL<FrontmatterInventory>(FRONTMATTER_QUERY);
  const registry = useGraphQL<Registry>(CONFLICT_REGISTRY_QUERY);
  const inventory =
    orientation.data && frontmatter.data && registry.data
      ? { orientation: orientation.data, frontmatter: frontmatter.data, registry: registry.data }
      : undefined;
  const scope = useQuery({
    queryKey: [
      "kb",
      "assertion-scope",
      evidence?.a.path,
      evidence && objectKey(evidence),
      inventory && Object.values(inventory).map(objectKey),
    ],
    enabled: !!evidence && !!inventory,
    queryFn: (context) => readAssertionScope(evidence!, inventory!, reads(context)),
    // Any change to the KB's inventory makes a new key; the same record keeps showing its last
    // relationships until the new ones arrive, as it did when one read held them all.
    placeholderData: (previous, query) =>
      query?.queryKey[2] === evidence?.a.path ? previous : undefined,
  });
  return { queries: [orientation, frontmatter, registry, scope] as const, scope: scope.data };
}

/** A source's text and the recorded passages of the claims that cite it, read when `enabled`. */
export function useSourceDocument(source: Source, enabled: boolean) {
  const orientation = useGraphQL<Orientation>(ORIENTATION_QUERY);
  const document = useQuery({
    queryKey: [
      "kb",
      "source-document",
      source.path,
      objectKey(source),
      orientation.data && objectKey(orientation.data),
    ],
    enabled: enabled && !!orientation.data,
    queryFn: async (context) => {
      const citers = await readSourceCiters(source, orientation.data!, reads(context));
      return { ...(await loadSourceDocument(source, citers)), incomplete: citers.incomplete };
    },
  });
  return { orientation, document };
}
