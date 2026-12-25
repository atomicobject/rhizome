---
type: ReferenceDoc
summary: "Persisted unified-graph ranking signals: per-doc HITS authority/hub + communities, and anchor PageRank over call edges."
reference-kind: analysis
derived-from:
  - docs/reference-notes/Indexing pipeline - Graph signals (doc scores + anchor PageRank).md
last-verified: 2026-12-24
status: active
---

# Indexing pipeline - Graph signals (doc scores + anchor PageRank)

Persisted, graph-derived ranking signals over the **unified doc graph** (notes + code, scored from `noderead.GraphFacts`). Distinct from the in-memory vault graph in [[Graph analysis (wikilinks + communities + authority)]]. Depth: [[Graph (Hub)]].

## What it computes

- **Doc scores** — `ComputeDocScores` (`pkg/graph/index/doc_scores.go`): HITS hub/authority over **doc-domain edges only** (`calls` excluded), plus `weightedLabelPropagation` communities over the **full undirected** adjacency (calls included), 20 iters. Embedded/section endpoints roll up to their owner note (`graphScoreDocNode`). Persisted to `graph_doc_scores`.
- **Anchor PageRank** — `ComputeAnchorPageRank` (`pkg/graph/index/anchor_pagerank.go`): `algorithms.PageRank` (damping 0.85, 30 iters) over caller→callee anchor edges from `intel_edges(kind='calls')`. Persisted to `graph_anchor_scores`.

## Produced

After the final writer drain, `pkg/app/indexing/unified_post.go` normally runs `compute_graph` for note changes, code indexing or forced graph work. The queued writer publishes both score families before the batch acknowledges the graph ticket.

### When an explicit batch can reuse scores

A prose edit can retire a note’s score even when no edge changes. `pkg/app/indexing/unified_graph_reuse.go` holds the batch lease across three checks.

1. Before structural publication, require the previous proof version, database incarnation and graph revision. Recovery, forced reindexing and reverse-index resets disable reuse. Automatic boot catch-up and live scheduling keep their existing paths.
2. Before ownership cleanup, require ready metadata and current projections whose source hashes match. Save existing scores for at most 512 distinct canonical note paths. Code or ontology data, non-note transitions, capture failure or no saved scores rule out reuse.
3. After publication drains, check eligibility again. `check_graph_inputs` hashes the ordered note paths and versions, distinct section paths, and all stored edge endpoints, kinds and exact confidence scores. It includes scope and parser hashes and indexer versions. An alias change that retargets a link changes the digest even when the edge count stays constant.

A match lets the queued writer restore only missing rows with their original timestamps. It records the new graph revision and metadata generation in the same transaction. A mismatch requires full scoring. Errors abort before acknowledgement, leaving the graph ticket for recovery. Bump `GraphScoreReuseVersion` in `pkg/store/graph_score_reuse.go` when score algorithms, their inputs or the proof format change.

## Consumed

Seeded search can use older restored scores while both the metadata generation and graph revision match the restore transaction. See `GraphRetriever.storeGraphFresh` in `pkg/search/retrieval/graph.go`.

- `GraphDocScoreRanker` — `graph_hits_authority`, `graph_hits_hub`, `same_community`, `graph_edge_confidence` evidence.
- `GraphAnchorScoreRanker` — `graph_anchor_pagerank` evidence.

## Contracts

- `ReplaceGraphDocScores` / `ReplaceAnchorScores` do a full `DELETE`+reinsert; edge rebuilds clear stale per-path links (incl. for deletions) before recompute.
- Scores are read-only request inputs once written; structure can return without scores, which backfill asynchronously.

## Related

- [[Graph (Hub)]]
- [[Graph analysis (wikilinks + communities + authority)]]
