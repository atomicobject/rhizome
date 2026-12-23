// Batched node reads (SPEC-0136 R7): `nodes(refs:)` answers at most 200 refs
// and by default only the first 50, so a scope larger than one batch needs
// several reads with `first` set. readNodes does that and merges the answers.
import { queryPublicGraphQLOperation } from "../src/api/client";
import { holdDirectRead } from "../src/query/indexHold";
import type { PublicGraphQLError } from "../src/api/publicGraphQLTypes";
import { recordResponse, stampGeneration, type Truncation } from "./coverage";
import { frameGeneration } from "./generation";

/** The `nodes(refs:)` maximum. */
export const NODES_BATCH_MAX = 200;

/** A ref that did not resolve to a node, with the server's reason. */
export type UnresolvedRef = { requestedRef: string; code: string; message: string };

export type ReadNodesResult<TNode> = {
  /** One entry per distinct node, in the order of the refs that first named it. */
  nodes: TNode[];
  /** Refs that resolved to no node. */
  unresolved: UnresolvedRef[];
  /** GraphQL errors from every batch, such as a field that failed on one record. */
  errors: PublicGraphQLError[];
  /** Capped reads that stopped at their limit; empty when every ref was answered. */
  truncated: Truncation[];
  /** True when every ref resolved, nothing was cut off, and no batch reported an error. */
  complete: boolean;
};

type BatchItem<TNode> = {
  requestedRef: string;
  ref: { notePath: string; kind: string; fragment?: string | null; nodeId?: string | null } | null;
  node: TNode | null;
  error: { code: string; message: string } | null;
};

type BatchData<TNode> = { nodes: { items: BatchItem<TNode>[]; pageInfo: { truncated: boolean } } };

const batchQuery = (selection: string) =>
  `query ReadNodes($refs: [String!]!, $first: Int) { nodes(refs: $refs, first: $first) { items { requestedRef ref { notePath kind fragment nodeId } node { ${selection} } error { code message } } pageInfo { truncated } } }`;

/**
 * Read every node `refs` names with `selection` (fields of the node, usually
 * inline fragments such as `... on Assertion { path title }`), in batches of at
 * most 200. Two refs that name the same node return it once. A batch's field
 * errors and unresolved refs are reported, not thrown; a failed batch throws.
 * Waits while the index cannot answer it yet.
 */
export function readNodes<TNode>(
  refs: readonly string[],
  selection: string,
  options: { signal?: AbortSignal } = {},
): Promise<ReadNodesResult<TNode>> {
  return holdDirectRead(() => readBatches<TNode>(refs, selection, options), options.signal);
}

async function readBatches<TNode>(
  refs: readonly string[],
  selection: string,
  options: { signal?: AbortSignal },
): Promise<ReadNodesResult<TNode>> {
  const unique = [...new Set(refs)];
  const batches: string[][] = [];

  for (let at = 0; at < unique.length; at += NODES_BATCH_MAX)
    batches.push(unique.slice(at, at + NODES_BATCH_MAX));

  const query = batchQuery(selection);

  const read = (batch: string[]) =>
    frameGeneration.read(async () => {
      const response = await queryPublicGraphQLOperation<BatchData<TNode>>(
        query,
        { refs: batch, first: batch.length },
        "ReadNodes",
        { signal: options.signal },
      );

      return {
        data: response,
        generation: response.extensions?.generation,
        validationGeneration: response.extensions?.validationGeneration,
      };
    }, options.signal);

  let responses = await Promise.all(batches.map(read));
  // No refs means no batches, and an empty, complete result with no generation.
  const generationOf = (index: number) => responses[index]?.extensions?.generation;

  const validationGenerationOf = (index: number) =>
    responses[index]?.extensions?.validationGeneration;

  // Batches read independently can straddle a write or validation run: read the
  // ones behind the frame's generation once more, and name a generation only
  // when all agree.
  if (
    responses.some(
      (_, index) =>
        generationOf(index) !== generationOf(0) ||
        validationGenerationOf(index) !== validationGenerationOf(0),
    )
  ) {
    const current = frameGeneration.current();
    const currentValidation = frameGeneration.currentValidation();

    responses = await Promise.all(
      responses.map((response, index) => {
        const genOk = generationOf(index) === current;

        const valOk =
          validationGenerationOf(index) === undefined ||
          validationGenerationOf(index) === currentValidation;

        return genOk && valOk ? response : read(batches[index]);
      }),
    );
  }

  const result: ReadNodesResult<TNode> = {
    nodes: [],
    unresolved: [],
    errors: [],
    truncated: [],
    complete: true,
  };

  const seen = new Set<string>();

  for (const response of responses) {
    const batch = response.data?.nodes;

    if (!batch)
      throw new Error(
        response.errors?.map((error) => error.message).join("\n") ||
          "nodes(refs:) returned no data",
      );

    result.errors.push(...(response.errors ?? []));
    result.truncated.push(...(response.extensions?.truncated ?? []));

    if (batch.pageInfo.truncated)
      result.truncated.push({
        path: ["nodes"],
        returned: batch.items.length,
        limit: NODES_BATCH_MAX,
      });

    for (const item of batch.items) {
      if (!item.node || !item.ref) {
        result.unresolved.push({
          requestedRef: item.requestedRef,
          code: item.error?.code ?? "unresolved_ref",
          message: item.error?.message ?? "node ref did not resolve",
        });

        continue;
      }

      const { notePath, kind, fragment, nodeId } = item.ref;
      const identity = JSON.stringify([notePath, kind, fragment ?? null, nodeId ?? null]);

      if (seen.has(identity)) continue;
      seen.add(identity);
      result.nodes.push(item.node);
    }
  }

  result.complete = !result.unresolved.length && !result.errors.length && !result.truncated.length;
  recordResponse(result, { truncated: result.truncated });

  const distinctStamps: Array<Record<string, never>> = [];
  const seenStamps = new Set<string>();

  for (const response of responses) {
    const key = `${response.extensions?.generation ?? ""}\0${response.extensions?.validationGeneration ?? ""}`;

    if (seenStamps.has(key)) continue;
    seenStamps.add(key);
    const stamp: Record<string, never> = {};
    recordResponse(stamp, response.extensions);
    distinctStamps.push(stamp);
  }

  if (distinctStamps.length > 0) stampGeneration(result, distinctStamps);

  return result;
}
