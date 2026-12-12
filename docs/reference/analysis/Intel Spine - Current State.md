---
type: ReferenceDoc
summary: "Concise current-state map of the intel spine: canonical tables, update paths, and query helpers."
reference-kind: analysis
derived-from:
  - docs/reference-notes/Intel Spine - Current State.md
last-verified: 2026-12-11
status: active
---

# Intel Spine - Current State

## Summary

The intel spine keeps canonical code anchors, doc sections, ontology nodes, chunks, embeddings, and typed edges in the unified SQLite index.

## Current durable shape

- `intel_code_anchors`
- `intel_doc_sections`
- `ontology_nodes`
- `intel_edges`
- `intel_chunks`
- `intel_embeddings`
- `ontology_node_embedding_state`
- `intel_fts`

Ontology node chunks use `owner_type=ontology_node` in `intel_chunks`. Their vectors still live in `intel_embeddings`, but schema-sensitive invalidation metadata is sidecarred in `ontology_node_embedding_state` so code and untyped note chunks do not carry ontology-only columns.

## Durable edge kinds

SPEC-0011 freezes `defines`, `mentions`, `calls`, and `tests` as the durable *minimum*. The store uses `IsCodeRefEdge` in `pkg/anchors/edge_kinds.go` to select code references.

- Document links include `wikilink`, `coderef` and `mentions`.
- Code references include `calls`, `type_ref`, `member_ref`, `imports` and `tests`.
- Structural `defines` edges connect module anchors to symbols.

## Related

- [[semantic-code-index-spine]]
- [[Code Intel - Data model (anchors, sections, edges)]]
