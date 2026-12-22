// The claim and topic lists' read: the whole-KB read every relationship page shares, and each
// shown claim's citations.
import { useMemo } from "react";
import { useCoverage, useKnowledge } from "./data.tsx";
import type { Assertion, Knowledge } from "./lib/knowledge.ts";

export type ListData = Knowledge;

export function useList() {
  const { query, data, graph, incomplete } = useKnowledge();
  return {
    ...query,
    data: data && graph ? { data, edges: graph.edges, incomplete } : undefined,
  };
}

/** Each claim's citation count and what its origin points at. */
export function useListEvidence(
  data: ListData,
  rows: Assertion[],
  keepPrevious = false,
) {
  const coverage = useCoverage(data, rows, keepPrevious);
  const counts = useMemo(
    () => new Map(rows.map((a) => [a.path, a.sourcesSection?.citations.length ?? 0])),
    [rows],
  );
  return { ...coverage, data: coverage.data && { counts, coverage: coverage.data } };
}
