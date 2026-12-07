# Strawman: KB Consolidation & Nested Neighborhood Summaries (SPEC-0146)

Status: strawman for council review (Fable + Astra), 2026-12-07. Not a normative spec yet. Builds directly on `SPEC-0145` (`docs/specs/technical/kb-abstraction-layer-and-vault-views.md`).

## Problem

Two distinct scaling failures appear once a `kb` starter vault passes a few hundred assertions (observed directly in CSS Phase 2's 1,004-assertion KB—where `concepts/clm.md` alone holds 286 assertions—and SalesBridge's 1,241-assertion KB):

1. **Leaf sprawl (horizontal):** Assertions accumulate monotonically across meetings and research drops—near-duplicates, obsolete ephemeral status notes (`azure-access-email-drafted` still active beside `azure-access-granted-to-rob-bell`), answered open questions left open, unflagged contradictions, and 5–8 micro-assertions fragmenting a single mechanism or exploratory conversation.
2. **Missing mid-level abstraction inside dense cities (vertical):** `SPEC-0145` added `Area` notes above `Concept` (Regions → optional Sub-regions → Cities), but inside a dense City (100–300 assertions), Atlas currently drops straight to concentric rings of individual marks sliced by assertion `kind`. That shows epistemic mix, not *what the city is about*: claims on the same subtopic (e.g., pricing/licensing, CRM/plugin integration, CLM vendor selection) scatter across fact, goal, risk, decision, and question slices. Agents hit the same wall—either retrieving 15–25 fragmented micro-assertions or truncating at `first:`.

Horizontal consolidation alone cannot fix dense cities, because genuinely distinct epistemic commitments (`decision`, `risk`, `question`, `fact`, `hypothesis`) must stay separate and independently citable. Conversely, vertical summaries alone cannot clean up duplicate or obsolete leaves.

## Grounding: What Rhizome already has (and empirical spike data)

Verified in the repo and in a read-only spike on `css-ny-kb` (331 assertions, 327 active, `voyage-4-lite` 1024-dim embeddings):

- **Stored embeddings:** Every projected ontology node (`Assertion`, `KbClaim`, `Concept`, `Area`, etc.) is already embedded in `intel_chunks` / `intel_embeddings` / `intel_vec_*` (`pkg/embedindex/ontology_node_chunks.go`). `pkg/app/operations/code_similarity.go` already performs stored-vector-to-stored-vector KNN via `Store.EmbeddingsByChunkIDs` + `Store.SearchEmbeddings` (`pkg/store/search_embeddings_knn.go`) with zero re-embedding calls.
  - *Gap:* No Go primitive exposes stored-vector similarity / KNN / centroids for **ontology nodes** (`Assertion`, `KbClaim`, etc.) via CLI, code mode, or GraphQL. GraphQL `semantic:` only embeds text queries.
- **Jev + structured LLM orchestration:** `rzm agent evaluate-batch` (`jev-latest`, `$0.042/1M` input, `$0` output) and `rzm agent generate` (`--schema`) are shipped and wrapped with content-addressed caching, ledgers, and budget caps in `starters/compounding/module/scripts/lib/calls.mjs`.
- **Summary & verification contract (`SPEC-0145`):** `Area` (`starters/kb/module/ontology/areas.graphql`), `groupCounts`, `areas.mjs` (`check`, `packet`, `apply`, `verify`), `tasks/areas.yml`, and `areas-core.mjs` already implement live rollups, `"since this summary"` deltas, audience filtering (`client` vs `team`), citation verification, and bottom-up leaf-first refresh.
- **Non-destructive lifecycle:** Markdown `Assertion` (`assertions.graphql`) and YAML `KbClaim` (`modeling.graphql`) already support `status: superseded`, `supersedes`, `contradicts`, `resolves`, and `verify-quotes.mjs`.
- **Empirical measurements on `css-ny-kb` (327 active assertions):**
  - Stored embeddings: 100% of existing `supersedes` (4) and `contradicts` (1) edges sit at `cos >= 0.747`. `cos >= 0.75` prunes 53,301 pairs to **249 pairs (0.47%)**.
  - Embeddings alone fail: the top cosine pairs (`0.914`, `0.913`, `0.886`) are `fact` + open `question` pairs.
  - Jev batch scoring: 782 pairs (`cos >= 0.70`, 5 `noul` questions) ran in 55.6s for **$0.031**, rejected every fact+question merge, and surfaced stale status supersessions (`0.96`), answered open questions (`0.97`, `0.95`), unflagged contradictions (`0.91`), and tight merge clusters.
  - Mode 2 topical compaction (6 clusters of 6–8 assertions, 40 total, allowing 1–2 output notes + `keepSeparate`, protecting `decision`/`risk`/`question` and separating `validated` vs `hypothesis`/`guess`): **40 → 19 notes (-52.5%)** at `$0.029/cluster` (Claude Sonnet `low`), preserving concrete details (`-10%` chars). Fixed verification gate (**1-to-1 `preserves_facts`** + **N-to-1 `grounded_in_originals`** + `higher_signal`) cost **$0.0024** and caught a real LLM overstatement (`grounded = 0.42` where Sonnet added `"only"`).

*(A parallel spike is currently testing neighborhood generation and incremental centroid assignment on CSS Phase 2's 286-assertion CLM city.)*

## Proposed Design (3 integrated parts)

### Part 1: Engine primitive — Stored-vector ontology similarity & neighborhood read (Go)

Generalize `pkg/app/operations/code_similarity.go` to ontology nodes, reusing `intel_embeddings` + `SearchEmbeddings` (sqlite-vec):

- **Input:** `type` (e.g. `Assertion`, `KbClaim`), optional filters (matching typed-root pushdown filters such as `status`, `kind`, `products`, `sensitivity`, `memberConcepts`, `updatedAt >= since`), `seedNodeIds` (optional—defaults to all matching nodes or nodes modified since timestamp), `topK` (default 10), `minCosine` (default 0.72), `maxPairs` cap.
- **Optional centroid / clustering helper (or vector export):** Either:
  - **(A)** Expose a bounded neighbor-edge read (`ontologySimilar`) returning `{ pairs: [{a, b, cosine}], truncated }` + a centroid-assignment read (`ontologyNearestCentroids`) that assigns seed nodes to member-set centroids inside sqlite-vec / Go, OR
  - **(B)** Also allow local scripts/code-mode to fetch node neighbor graphs cleanly without reading `db.sqlite` directly.
- **No embedding API calls:** Strictly reads stored `intel_embeddings` / `intel_vec_*`. Reports missing/unembedded nodes honestly (`unembeddedCount`, `recallMode`).

### Part 2: Vertical — Arbitrarily nested summary tree (Neighborhoods below `Concept`)

Extend `SPEC-0145`'s progressive-disclosure ladder downward so humans (Atlas/Boards) and agents can orient at summary altitude and drill down to leaves on demand:

```
Region (Area)                 -- human-approved structure (SPEC-0145)
  └─ Sub-region (Area)        -- optional arbitrary depth
       └─ City (Concept)      -- domain entity; rolls up child neighborhoods (or claims if small)
            └─ Neighborhood   -- agent/algorithm-created when city > ~25-30 active claims
                 └─ Sub-nbhd  -- splits recursively only when a neighborhood > ~35-40 claims
                      └─ Assertions / KbClaims (leaves)
```

- **Uniform summary contract at every level:** `summary` (2–4 sentences), `findings` (3–5 cited bullets verified against live members), `summarizedAt`, `rewrittenAt`, `patches`, `audience`, plus live on-read rollups (counts by kind/confidence, open risks/questions, `"N newer claims since summarizedAt"`).
- **Governance seam at `Concept`:** Above `Concept`, `Area` structure remains human-approved (`SPEC-0145`). Below `Concept`, `Neighborhood` structure is **agent-maintained** (created lazily when a Concept or Neighborhood exceeds split threshold; never churned on small cities).
- **Stability without weekly map thrash:**
  1. Initial split uses stored-embedding clustering *across all assertion kinds* (facts, decisions, risks, questions, hypotheses together) within the dense city, vetted by Jev, named & summarized by LLM.
  2. New assertions attach incrementally to the nearest existing neighborhood centroid (cosine + Jev tie-break/rejection when borderline). Misfits accumulate in an `"unclustered"` pool until ~6–8 form a new neighborhood.
  3. Only a neighborhood that outgrows ~35–40 members splits recursively into child neighborhoods (keeping parent ID/position stable).
- **Atlas & Agent integration:**
  - **Atlas:** At City zoom, dense cities render named Neighborhood quarters (sized by member count, tinted by confidence terrain, risk/decision badges) instead of 150–300 concentric dots; zooming into a quarter opens Street level with its ~8–25 assertions. Kind-rings remain available as a lens toggle.
  - **Agents:** `inquire` / code-mode can search and read `Area` / `Concept` / `Neighborhood` summaries first, see exact `"N newer claims"` staleness deltas, fetch only delta claims or zoom into 1–2 matching neighborhoods for `quote_hash`-verified leaf evidence.

### Part 3: Horizontal — `kb` starter dream/consolidation pass

A scheduled task (e.g. `tasks/consolidate.yml`, model-free `check` gate, bounded per-run budget) with two lanes, both strictly non-destructive:

1. **Hygiene lane (incremental seeds, `cos >= 0.75`):**
   - Stored-vector neighbors → Jev scores `redundant`, `supersedes`, `contradicts`, `resolves_question` (content-addressed cache on `(hash(a), hash(b))` so unchanged pairs are never rescored).
   - Pure dedupes & obvious temporal supersessions go to bounded LLM resolution; contradictions & answered open questions emit structured curation proposals.
2. **Compaction lane (opt-in or threshold-triggered on dense concepts/neighborhoods):**
   - Stored-vector agglomerative clustering (`avg_cos >= 0.70`, capped 6–8, protecting `decision`/`risk`/`question`, separating `validated` vs `hypothesis`/`guess`).
   - Jev pre-vets cluster coherence & absence of contradictions.
   - LLM emits 1–2 compacted notes + `keepSeparate`, unioning `sources` and setting `supersedes` on absorbed leaves.
   - **Verification gate:** Jev 1-to-1 `preserves_facts` + N-to-1 `grounded_in_originals` + deterministic `verify-quotes.mjs --strict`, `kb-graph.mjs audit`, `areas.mjs verify`. High-confidence passes can apply (or open a branch/PR); low-scoring items route to human review.
   - **Anti-drift rule:** Never repeatedly compact already-compacted notes without feeding original leaf lineage (or cap compaction depth at 1).

## Open Questions for Council

1. **Storage & ontology shape for `Neighborhood`:** Should Neighborhoods be Markdown notes (e.g. `neighborhoods/*.md` or `areas/...`), YAML `RECORD`s (e.g. `model/neighborhoods.yaml` implementing a shared summary interface), or derived state outside git? Remember: agents need to semantically search them, views need live `groupCounts` over them, and git diff noise matters at 50k claims.
2. **Membership representation for Neighborhoods:** Unlike `Area` (defined by `concepts` + `domains`), a Neighborhood partitions assertions *within* a Concept. How should membership be recorded so `groupCounts` and `"since this summary"` stay live and fast without editing every assertion file? (Explicit `members: [Assertion!]` list on the Neighborhood record? Centroid + override lists? Tag?)
3. **Should `Concept` summaries be unified into the same refresh loop, or kept separate?** Today `Concept` notes have prose/abstracts but no `summarizedAt` / `findings` refresh loop.
4. **Go engine boundary:** What is the cleanest minimal Go API for stored-vector similarity / clustering? Should clustering live in JS/Node over a Go neighbor-edge read (`ontologySimilar`), or should Go compute centroids/clusters? Should it be a GraphQL root, a code-mode op, or a CLI subcommand?
5. **Provenance & `quote_hash` on compacted Markdown `Assertion`s vs YAML `KbClaim`s:** Lineage-backed verification (consolidated claim grounded through its `supersedes` chain to leaf `quote_hash`es) vs adding a multi-provenance array `provenances: [...]`?
6. **Interaction between horizontal compaction and vertical neighborhoods:** Should compaction run *before* neighborhood splitting (fewer, cleaner leaves), or only on-demand/proposal-only while neighborhoods run continuously? Is Mode 2 compaction even worth shipping in v1, or should v1 ship **Go similarity + Hygiene lane + Neighborhood summaries** and defer Mode 2 compaction?
7. **Atlas rendering & scale (50k claims):** What breaks in `views/knowledge/atlas/` and `groupCounts` if a KB has 200 Concepts × 6 Neighborhoods = 1,200 summary nodes (or 2,000+ with recursive sub-neighborhoods)?
8. **Scope & smallest first vertical slice:** What should be cut from `SPEC-0146` v1 to keep scope tight and shippable?
