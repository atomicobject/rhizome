import { useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { graphql, responseGeneration, typedRootCoverage, useGraphQL } from "@rhizome/kit";
import {
  citations,
  coverage,
  origin,
  objectKey,
  ownerKey,
  relationships,
  sourceText,
} from "./lib/knowledge.ts";
import type { Knowledge, Assertion, Coverage, Endpoint, Ref } from "./lib/knowledge.ts";
import { readPassage, readVaultText } from "./lib/passage.ts";
import { readSavedAnalysis } from "./lib/saved-analysis.ts";
import { EVIDENCED_BY, readBindingFreshness, typeSpec } from "./lib/model.ts";
import { canonicalEvidencePaths } from "./lib/assertion-window.ts";
import type { FieldLink, ModelFile, ModelRecord, SourceValue, TypeSpec } from "./lib/model.ts";

// Composite section-scoped citations and normalized AO relations need GraphQL;
// a native collection row does not carry the origin-citation coverage contract.
// Roots read up to the public maximum and report typed-root coverage; declared relation
// fields pass no `first`, which returns every row (SPEC-0135 R2c).
export const QUERY = `{
  assertion(first: 5000) {
    ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }
    path aoId title headline content kind confidence status attestation validFrom validUntil products
    reviewedBy reviewedAt updatedAt priority horizon speaker speakerRole extractedBy
    provenanceSource provenanceLocator provenanceSpeaker provenanceSpeakerRole provenanceExtractedBy provenanceQuoteHash
    contradictsRows supportsRows
    frontmatterSupports frontmatterRefines frontmatterDependsOn frontmatterContradicts frontmatterSupersedes
    frontmatterResolves frontmatterRelatesTo frontmatterCorroboratedBy frontmatterSupportedBy frontmatterSupersededBy frontmatterResolvedBy
    workspace { capabilities { readOnlyReason } }
    sourcesSection { citations { recordedLink sources { ref { notePath kind fragment nodeId typeName structuralFingerprint: structural } path aoId title headline } } }
    connectionsSection { ref { notePath kind fragment nodeId typeName structuralFingerprint: structural } content workspace { fields { name values } } }
    concepts { ref { notePath kind fragment nodeId typeName structuralFingerprint: structural } path aoId title headline name }
  }
  source(first: 5000) {
    ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }
    path aoId title name headline content frontmatter sourcePaths locatorScheme kind speakerRole ingestedAt extractedAssertionIds
    workspace { capabilities { readOnlyReason } }
  }
  concept(first: 5000) {
    ref { notePath kind fragment nodeId typeName structuralFingerprint: structural } path aoId title headline name
    linkedAssertions { path } linkingAssertions { path }
    relatedConceptsSection { relatedConcepts { ref { notePath kind fragment nodeId typeName structuralFingerprint: structural } path aoId title headline name } }
  }
  artifact(first: 5000) {
    ref { notePath kind fragment nodeId typeName structuralFingerprint: structural } path aoId title headline name status graphSyncedAt
    supportedBy { ref { notePath kind fragment nodeId typeName structuralFingerprint: structural } path aoId title headline }
    additionalAssertionReferences { ref { notePath kind fragment nodeId typeName structuralFingerprint: structural } path aoId title headline }
    conceptReferences { ref { notePath kind fragment nodeId typeName structuralFingerprint: structural } path aoId title headline name }
    sourceReferences { ref { notePath kind fragment nodeId typeName structuralFingerprint: structural } path aoId title headline name }
    artifactReferences { ref { notePath kind fragment nodeId typeName structuralFingerprint: structural } path aoId title headline name }
  }
  conflictRegistry(first: 5000) {
    groups { entries {
      ref { notePath kind fragment nodeId typeName structuralFingerprint: structural } path title
      assertions { ref { notePath kind fragment nodeId typeName structuralFingerprint: structural } path aoId title headline }
      fields { label value }
    } }
  }
}`;

const ROOTS = ["assertion", "source", "concept", "artifact", "conflictRegistry"] as const;
export function useKnowledge() {
  const query = useGraphQL<Knowledge>(QUERY);
  const graph = useMemo(() => (query.data ? relationships(query.data) : undefined), [query.data]);
  // Roots whose typed-root coverage is not complete; unknown coverage is never complete.
  const coverage = typedRootCoverage(query.data);
  const incomplete = query.data
    ? ROOTS.filter((root) => coverage?.[root]?.status !== "complete")
    : [];
  return { query, data: query.data, graph, capped: incomplete.length > 0, incomplete };
}
export function useSavedAnalysis() {
  return useQuery({ queryKey: ["ao-kb", "saved-analysis"], queryFn: () => readSavedAnalysis() });
}
const coverageCache = new WeakMap<Knowledge, { generation?: string; rows: Map<string, Coverage> }>();

/** Origin-citation coverage for `rows` (every loaded claim by default). */
export function useCoverage(
  data: Knowledge | undefined,
  rows = data?.assertion,
  keepPrevious = false,
) {
  const selected = rows ?? [];
  const generation = responseGeneration(data);
  const dataKey = data ? `${objectKey(data)}:${generation ?? ""}` : undefined;
  const keyPaths = canonicalEvidencePaths(selected.map((a) => a.path));
  return useQuery({
    queryKey: ["ao-kb", "origin-coverage", dataKey, keyPaths],
    enabled: !!data,
    placeholderData: keepPrevious
      ? (previous, previousQuery) =>
          previousQuery?.queryKey[2] === dataKey ? previous : undefined
      : undefined,
    queryFn: async ({ signal, client, queryKey }) => {
      if (!data) return new Map<string, Coverage>();
      // Only new windows in this generation may reuse coverage. Refetches
      // must reread passages even if the claim and source rows are equal.
      const state = client.getQueryState(queryKey);
      let entry = coverageCache.get(data);
      if (
        !entry ||
        entry.generation !== generation ||
        state?.isInvalidated ||
        state?.data !== undefined
      ) {
        entry = { generation, rows: new Map() };
        coverageCache.set(data, entry);
      }
      const cache = entry.rows;
      const uniqueRows = [...new Map(selected.map((a) => [a.path, a])).values()];
      const missing = uniqueRows.filter((a) => !cache.has(a.path));
      if (missing.length) {
        // Many claims cite the same source file, so each file is fetched once per pass.
        const texts = new Map<string, Promise<string | undefined>>();
        const readText = (path: string) => {
          signal?.throwIfAborted();
          let text = texts.get(path);
          if (!text) texts.set(path, (text = readVaultText(path)));
          return text;
        };
        const results = await Promise.all(
          missing.map(async (a) => {
            signal?.throwIfAborted();
            const c = origin(a, data.source ?? []);
            const result = c
              ? await readPassage(c.source && sourceText(c.source), c.locator, c.raw, readText)
              : undefined;
            return [a.path, coverage(c, result)] as const;
          }),
        );
        signal?.throwIfAborted();
        for (const [path, state] of results) cache.set(path, state);
      }
      return new Map<string, Coverage>(uniqueRows.map((a) => [a.path, cache.get(a.path)!]));
    },
  });
}
export function useCitationPassages(a: Assertion, data: Knowledge) {
  const rows = citations(a, data.source);
  return useQuery({
    queryKey: ["ao-kb", "citations", a.path, objectKey(data)],
    queryFn: async () =>
      Promise.all(
        rows.map(async (c) => ({
          citation: c,
          passage: await readPassage(c.source && sourceText(c.source), c.locator, c.raw),
        })),
      ),
  });
}
/** Whether product-model bindings are published: the generated SDL declares
 * `AOKBModelRecord`. Its concrete types are the model record types. */
export function useModelBindings() {
  const query = useGraphQL<{ __type: { possibleTypes: { name: string }[] } | null }>(
    `{ __type(name: "AOKBModelRecord") { possibleTypes { name } } }`,
  );
  return {
    ...query,
    data: query.data && {
      ready: !!query.data.__type,
      types: query.data.__type?.possibleTypes.map((t) => t.name) ?? [],
    },
  };
}

/** The compiler's published binding status; ready only when its manifests say so.
 * A failed refresh may rewrite only the manifests, which the file watcher ignores,
 * so an open view re-reads them while visible and on focus. */
export function useBindingFreshness() {
  return useQuery({
    queryKey: ["ao-kb", "binding-freshness"],
    queryFn: () => readBindingFreshness(),
    staleTime: 0,
    refetchInterval: 30_000,
    refetchOnWindowFocus: "always",
  });
}

export const REF =
  "ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }";
export const ENDPOINT = "notePath kind fragment nodeId typeName structural";
/** At most this many model records are read for one drift pass. */
export const MODEL_CEILING = 2000;
type RawModel = {
  __typename: string;
  title: string;
  ref: Ref;
  aoValue?: string | null;
  workspace?: {
    source?: { value?: SourceValue; address?: string } | null;
    fields?: { name: string; links: FieldLink[] }[];
  } | null;
  evidence?: { truncated: boolean; edges: { target: Endpoint }[] };
};
/** Model records read per request, and requests in flight at once (the browser runs six per
 * server and the live event stream holds one). */
const MODEL_PAGE = 150;
const MODEL_PARALLEL = 4;
/** Model records by key (`notePath#fragment`), each with its native evidence edges. */
export async function readModelRecords(keys: string[]): Promise<ModelRecord[]> {
  const pages: string[][] = [];
  for (let at = 0; at < keys.length; at += MODEL_PAGE) pages.push(keys.slice(at, at + MODEL_PAGE));
  const records: ModelRecord[] = [];
  for (let at = 0; at < pages.length; at += MODEL_PARALLEL)
    records.push(
      ...(await Promise.all(pages.slice(at, at + MODEL_PARALLEL).map(readModelPage))).flat(),
    );
  return records;
}
async function readModelPage(keys: string[]): Promise<ModelRecord[]> {
  const data = await graphql<Record<string, RawModel | null>>(`{ ${keys
    .map(
      (key, i) => `n${i}: node(ref: ${JSON.stringify(key)}) { __typename title ${REF}
          ... on AOKBModelRecord { aoValue } workspace { source fields { name links { value resolved title ${REF} } } }
          evidence: neighborhood(direction: OUTBOUND, relation: "${EVIDENCED_BY}", first: 200) { truncated edges { target { ${ENDPOINT} } } } }`,
    )
    .join("\n")} }`);
  return keys.flatMap((key, i) => {
    const r = data[`n${i}`];
    return r && r.aoValue !== undefined
      ? [
          {
            key,
            ref: r.ref,
            title: r.title,
            typeName: r.__typename,
            aoValue: r.aoValue,
            value: r.workspace?.source?.value,
            evidence: r.evidence?.edges.map((e) => ownerKey(e.target)) ?? [],
            evidenceTruncated: !!r.evidence?.truncated,
            links: Object.fromEntries((r.workspace?.fields ?? []).map((f) => [f.name, f.links])),
          },
        ]
      : [];
  });
}
/** Every model source file with its recorded `synced`, and with `records` the records each
 * holds. Reading those projects each file's source, so callers that need only `synced` skip it. */
export async function readModelFiles(records = true) {
  const data = await graphql<{
    files: (ModelFile & { ref: Ref; workspace?: { structure: { ref: Ref }[] } | null })[];
  }>(`{ files: aOKBModelFile(first: 201) { ${REF} synced ${records ? `workspace { structure { ${REF} } }` : ""} } }`);
  return data.files.map((f) => ({
    notePath: f.ref.notePath,
    synced: f.synced,
    records: (f.workspace?.structure ?? [])
      .filter((s) => s.ref.typeName && s.ref.typeName !== "AOKBModelFile" && s.ref.fragment)
      .map((s) => `${s.ref.notePath}#${s.ref.fragment}`),
  }));
}
/** Labels and `@references` declarations for each type, from the public type docs. */
export async function readTypeSpecs(names: string[]) {
  const specs: Record<string, TypeSpec> = {};
  await Promise.all(
    [...new Set(names)].map(async (name) => {
      const response = await fetch(`/api/v1/ontology/types/${encodeURIComponent(name)}?notes=none`);
      if (!response.ok) throw new Error(`Type documentation for ${name}: HTTP ${response.status}`);
      specs[name] = typeSpec(await response.json(), name);
    }),
  );
  return specs;
}
/** Model records whose declared evidence names this claim (incoming evidenced-by). */
export function useModelCiters(path: string, ready: boolean) {
  return useQuery({
    queryKey: ["ao-kb", "model-citers", path],
    enabled: ready,
    queryFn: async () => {
      const [data, files] = await Promise.all([
        graphql<{
          node: { neighborhood: { truncated: boolean; edges: { target: Endpoint }[] } } | null;
        }>(
          `query Citers($ref: String!) { node(ref: $ref) { neighborhood(direction: INBOUND, relation: "${EVIDENCED_BY}", first: 200) { truncated edges { target { ${ENDPOINT} } } } } }`,
          { ref: path },
        ),
        readModelFiles(false),
      ]);
      const ends = (data.node?.neighborhood.edges ?? []).map((e) => ownerKey(e.target));
      const records = await readModelRecords([...new Set(ends)]);
      return {
        records,
        files,
        truncated: !!data.node?.neighborhood.truncated,
        specs: await readTypeSpecs(records.map((r) => r.typeName)),
      };
    },
  });
}
/** Every model record in the selected product, bounded by MODEL_CEILING. */
export function useModelIndex(ready: boolean) {
  return useQuery({
    queryKey: ["ao-kb", "model-index"],
    enabled: ready,
    queryFn: async () => {
      const files = await readModelFiles();
      const keys = files.flatMap((f) => f.records);
      const records = await readModelRecords(keys.slice(0, MODEL_CEILING));
      return {
        files,
        records,
        capped: keys.length > MODEL_CEILING || files.length > 200,
        specs: await readTypeSpecs(records.map((r) => r.typeName)),
      };
    },
  });
}
