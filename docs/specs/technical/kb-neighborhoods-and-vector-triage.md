---
type: TechnicalSpec
id: SPEC-0146
aliases:
  - SPEC-0146
  - kb-neighborhoods-and-vector-triage
summary: "Adds a bounded stored-vector similarity and on-read centroid GraphQL read (`similarNodes`), depth-1 `Neighborhood` Markdown notes under dense `Concept`s with explicit member lists, Ward split proposals, two-band incremental attachment, lazy city-scoped Atlas sectors and agent reads, and read-only vector+Jev unfiled-triage and hygiene proposal reports."
spec-status: proposed
last-updated: 2026-12-07
---

# KB neighborhoods and stored-vector triage

## Summary

Once a Knowledge Base grows past a few hundred assertions, two problems appear underneath `SPEC-0145`'s region `Area` notes:

1. **Dense cities lose topical legibility.** A single `Concept` with 80–300 assertions (such as CSS Phase 2's CLM city or SalesBridge's core product city) drops humans in Atlas and agents in inquiry straight from a city title into a wall of individual marks sliced only by `kind`. Claims on the same subtopic—facts, decisions, risks, hypotheses, and open questions—scatter across sectors.
2. **Unfiled pools and stale leaves accumulate silently.** Assertions arrive without `Concept` links (269 of 1,004 in CSS Phase 2; 697 of 1,241 in SalesBridge), older status notes sit active beside newer outcomes, answered questions remain open, and contradictions go unlinked. Scanning every pair with an LLM is $O(n^2)$ and unaffordable.

This spec adds four tightly scoped capabilities, grounded in `SPEC-0145` ([[docs/specs/technical/kb-abstraction-layer-and-vault-views|SPEC-0145]]), Council Rounds 1–2 ([[docs/design/kb-consolidation-and-summaries/COUNCIL-R1|COUNCIL-R1.md]]), and three empirical spikes on CSS KBs:

1. **Bounded stored-vector read (`similarNodes`).** One shared Go operation exposed via GraphQL that batch-reads already-stored ordinal-0 `node_body` vectors for bounded native `nodeId` sets, verifies a single compatible `(provider, model, dimensions)`, computes exact cosine similarity and optional on-read group centroids in memory (zero embedding API calls, zero committed centroids), and reports vector coverage and truncation honestly.
2. **Depth-1 `Neighborhood` notes under dense `Concept`s.** Markdown notes at `neighborhoods/<concept-slug>/<slug>.md` with explicit sorted `members` lists (`Assertion.kbId`), `## Summary`, and assertion-cited `## Findings` reusing `SPEC-0145`'s verification, audience-filtering, and incremental-refresh machinery. Initial city splits are human-approved proposals; incremental attachment is bounded and deterministic; `unassigned` claims stay visibly counted on the owning Concept.
3. **Lazy city-scoped Atlas sectors and agent summary reads.** Zero neighborhood data enters the global world outline. On city focus, Atlas runs a dedicated city-scoped membership read and renders a Concept's neighborhoods as hash-ordered quarters (keeping kind as the mark glyph and kind-sectors as a lens toggle), and agents get one bounded Concept summary read with explicit freshness and parent `unassigned` gates.
4. **Read-only Unfiled Triage and Hygiene proposal reports.** Uses `similarNodes` + Jev (`rzm agent evaluate-batch`) + one bounded LLM naming call (`rzm agent generate`) to propose Concept/Area placements for unfiled assertions, discover missing Concepts/Areas from homeless clusters, and flag unlinked duplicates, supersessions, contradictions, and answered questions—without mutating assertions automatically.

## Relationship to `SPEC-0145`

- **Preserved:** `Area` structure above `Concept` follows `SPEC-0145` (agents evolve it since 2026-12-23); `Concept` schema and prose stay untouched (no generated findings written into `Concept` notes, avoiding bidirectional `memberConcepts` feedback loops); no derived data (counts, centroids, layout positions) is committed to Git; global world outline cost at 50,000 claims stays unchanged.
- **Explicit adjustment to `SPEC-0145` Non-Goals and US6:**
  - `SPEC-0145` deferred embedding clustering and sub-city structure. `SPEC-0146` introduces bounded stored-vector reads and depth-1 `Neighborhood` notes under dense `Concept`s. Initial splits and new Concepts still require a person's approval (honoring `vault-views/COUNCIL-R1.md` item 6); only incremental attachment of newly arriving assertions to already-accepted neighborhoods may run automatically.
  - `SPEC-0145` US6 places a city's claims in kind-ordered sectors. When a `Concept` has accepted `Neighborhood` notes and is rendered undotted/unsampled within `DOT_CAP`, `SPEC-0146` US4 switches default city sectors to Neighborhoods (keeping `kind` on each mark's glyph) and preserves the original kind-sector layout as a lens toggle.

## Goals

- Opening a 100–300 assertion `Concept` in Atlas shows 4–8 named, cited topical Neighborhood quarters (plus any `unassigned` claims) instead of an unlabeled wall of concentric marks, without slowing the global 50k-claim outline.
- An agent orienting on a dense `Concept` reads its Neighborhood summaries and cited findings in one bounded call, with explicit member-level freshness and parent `unassigned` signals telling it whether summaries are current or which leaves it must read.
- Triaging a 250–1,000 assertion `UNFILED` pool costs pennies (Jev + one bounded naming call) and produces reviewable proposals for existing Concept links, missing Concepts/Areas, and unlinked hygiene issues—with zero embedding API calls and zero unattended edits to authored assertions.

## Non-Goals

- **Horizontal leaf compaction (Mode 2) and automatic `supersedes` writes on Markdown assertions.** Deferred until three prerequisite contracts land: (1) an index-filterable active/non-superseded predicate in `groupCounts` and `areas-core.mjs` (currently `outlineCalls` applies no status filter and `groupCounts` rejects `@reverse`), (2) lineage-aware verification in `verify-quotes.mjs --strict` (currently `--strict` skips records with neither locator nor hash), and (3) mechanical citation repointing so superseding leaves does not trigger mass Area/Neighborhood citation rot.
- **Recursive sub-neighborhoods (depth ≥ 2).** v1 ships depth 1 under `Concept` and shows a computed `"too big"` flag above 35 active members.
- **Automatic split or merge of neighborhoods** and centroid persistence in Git.
- **`KbClaim` leaf parity.** `KbClaim` lacks `memberConcepts`, `createdAt`, and `updatedAt` today; v1 covers Markdown `Assertion`s only.
- **`Concept` `summarizedAt` / `## Findings` refresh loops.** `Concept` stays as defined in `SPEC-0145` US2.
- **Countryside (concept-less) neighborhoods.** US5 Unfiled Triage addresses concept-less claims by filing them into Concepts first.
- **Importing `compounding/module/scripts/lib/calls.mjs` directly across starters.** The `kb` starter vendors or shares a minimal `rzm agent evaluate-batch` / `generate` client with its own cache keys and prompt versions.

## Key entities

- **Neighborhood**: a Markdown note at `neighborhoods/<concept-slug>/<slug>.md` (ontology type `Neighborhood`). Frontmatter:
  - `id`: stable logical ID `nbhd-<12-hex>`, derived from `sha256(conceptStableId + "\0" + earliestMemberKbId)` (where `conceptStableId` is the owning Concept's `kbId` or normalized path, and "earliest" ties break by ascending `kbId`), then retained permanently across renames.
  - `title`: 2–5 word Atlas-friendly neighborhood name.
  - `concept`: single `@link` to the owning `Concept` note (frontmatter only; required).
  - `members`: sorted list of explicit `Assertion` logical IDs (`kbId`) accepted into this neighborhood (frontmatter string list; unique within the owning `Concept`; never inferred from body or `## Findings` links).
  - `products`: optional product scope list (`[String!]`, matching `Area.products` and `Assertion.products`).
  - `audience`: `client` (default) or `team`.
  - `summarizedAt`: ISO timestamp when `## Summary` and `## Findings` were last written.
  - `rewrittenAt`: ISO timestamp of the last full rewrite from primary member evidence.
  - `patches`: count of text patches since `rewrittenAt`.
  - `membershipUpdatedAt`: ISO timestamp when `members` last changed (additions or pruning).
  - Body: `## Summary` (2–4 sentences synthesizing facts, goals, decisions, risks, and open questions together while preserving `hypothesis`/`guess` hedging) and `## Findings` (3–5 bullets, each citing one or more member assertions by wikilink).
- **Eligible member**: an `Assertion` that is a current member of the owning `Concept` (`memberConcepts`), matches the active product scope (`products`), is not withdrawn (`withdrawnAt` empty), and is not superseded (`supersededBy`, `frontmatterSupersededBy`, and `connectionsSection.supersededBy` all empty — reusing `areas-core.mjs`'s exact `isWithdrawn` / `isSuperseded` predicates). An `Assertion` belonging to two `Concept`s may belong to one `Neighborhood` in each `Concept`. Any eligible member of a split `Concept` absent from all of that Concept's `Neighborhood.members` lists is **unassigned**.
- **Stored-vector similarity read (`similarNodes`)**: the bounded engine read defined in US1.

## Requirements

- Every stored-vector similarity call enforces explicit engine bounds (nodes, seeds, groups, member refs, dot products) and a single compatible `(provider, model, dimensions)` set, failing loud on mixed models or missing vector storage rather than silently returning partial scores.
- Neighborhood membership is stored explicitly on Markdown `Neighborhood` notes (disjoint within each owning `Concept`, never inferred from `## Findings` links) and leaves `Concept` and `Assertion` files untouched.
- Freshness and `client` audience redaction apply across all contributing members (cited and uncited); any post-summary restriction withholds stale summary/findings prose until refreshed.
- The global 50k-claim Atlas world outline fetches zero `Neighborhood` notes; city neighborhoods load lazily on city focus via the shared `neighborhoods-core.mjs` eligibility module.
- Unfiled triage and hygiene workflows remain strictly read-only proposal reports in v1 and degrade cleanly when Jev credentials are unavailable.

## User Stories

### US1 - Bounded stored-vector similarity and on-read centroids

- id:: ^SPEC-0146-US1
- summary:: A script or agent queries exact cosine neighbors, bounded complete pairwise matrices, or on-read group centroids over already-stored ontology node embeddings in one bounded GraphQL read, without calling an embedding API.
- status:: satisfied

#### Acceptance Criteria

- Go exposes a shared read-only operation (`pkg/ontology/query/similar_nodes.go` for the math, `pkg/ontology/query/roots_similar_nodes.go` for the root; kept in `pkg/ontology/query` to avoid an import cycle with `pkg/app/operations`) surfaced as GraphQL root:
  ```graphql
  similarNodes(
    type: String
    filters: [FieldFilterInput!]
    seedNodeIds: [String!]
    candidateNodeIds: [String!]
    groups: [SimilarityGroupInput!]
    topK: Int = 10
    minScore: Float = -1.0
    first: Int = 2000
  ): SimilarNodesResult!
  ```
  where `FieldFilterInput` is the existing typed-root filter input (`pkg/ontology/query/schema.go`) and `SimilarityGroupInput` is `{ label: String!, memberNodeIds: [String!]!, anchorNodeId: String, anchorWeight: Float = 0.0 }`.
- **Native `nodeId` boundary & selection truth table:**
  - The engine accepts and returns native `ontology_nodes.node_id` values (plus `notePath` for convenience). Starter scripts map kb-local logical `kbId`s to native `nodeId`s via exact typed lookup and reject ambiguity before calling `similarNodes`.
  - `type` and `filters` scope **only** filter-selected sets. Explicit `seedNodeIds`, `candidateNodeIds`, `anchorNodeId`, and `memberNodeIds` may reference any embedded ontology node across types (supporting e.g. `Concept` anchors with `Assertion` group members, or `Concept` seeds against `Assertion`-member Area groups).
  - Selection truth table:
    - `seedNodeIds` omitted → `type` is required; seeds are selected by `type` + `filters` via the typed-root pushdown planner.
    - `seedNodeIds` provided → seeds are exactly `seedNodeIds` (`type`/`filters` apply only to candidates if `candidateNodeIds` and `groups` are both omitted).
    - `groups` provided → group centroid mode (candidate set is `groups`; `candidateNodeIds` must be omitted).
    - `groups` omitted and `candidateNodeIds` provided → pair mode (`seeds × candidateNodeIds`).
    - `groups` omitted and `candidateNodeIds` omitted → self-pair mode (`seeds × seeds`, excluding self-pairs).
  - Unknown types or unpushable residual filters return GraphQL errors.
- **Hard engine bounds (preventing all-vault $O(n^2)$ work):**
  - Distinct loaded nodes (union of seeds, candidates, anchors, and group members): at most **5,000** per call.
  - Seeds: at most **2,000** per call.
  - Groups: at most **500** per call; total `memberNodeIds` references across all groups: at most **20,000**.
  - Vector-pair dot products evaluated: at most **2,000,000** dot products per call (e.g., 300-node complete self-pair matrix = 44,850 dot products; 2,000 seeds × 500 groups = 1,000,000 dot products).
  - `first`: default `2000`, maximum **50,000** (enabling a complete undirected pair matrix of up to 316 nodes in one call for Ward clustering).
  - Exceeding any input/work bound returns an explicit GraphQL error directing the caller to narrow scope or batch, never silent partial evaluation.
- **Stored vectors only (zero embedding API calls) & compatibility:**
  - Reads the deterministic ordinal-0 `node_body` chunk (`owner_type = 'ontology_node'`, `granularity = 'node_body'`, `ord = 0`) for all referenced nodes in batched queries via `Store.EmbeddingsByChunkIDs` (`pkg/store/embedding_reads.go`) and reads `(provider, model, dimensions)` metadata via `Store.OntologyNodeEmbeddingStatesByChunkIDs` (`pkg/store/ontology_embedding_state.go`).
  - **Mixed-model behavior (single deterministic rule):** all embedded nodes in a call must share one `(provider, model, dimensions)`. If mixed providers, models, or dimensions are encountered, return an explicit GraphQL error naming the conflicting models/dimensions.
  - **Unavailable vector store:** if vector storage is uninitialized or disabled (`requireIntelVecPrimary` fails), return a clear typed GraphQL error (`SEMANTIC_UNAVAILABLE`) so callers degrade honestly without crashing silently.
  - Computes L2-normalized exact cosine similarity in memory in Go (no sqlite-vec per-seed KNN loop required inside bounded sets).
- **Two result modes & batching:**
  - **Pair mode:** returns up to `topK` highest-cosine candidates per seed with `score >= minScore` (including negative cosines down to `-1.0` when requested). When seeds and candidates overlap, undirected pair deduplication applies **after** per-seed `topK` selection; results are ordered by `score DESC, seedNodeId ASC, targetNodeId ASC` and capped at `first`.
  - **Group centroid mode:** for each group, computes the L2-normalized mean of its embedded `memberNodeIds` on read; when `anchorNodeId` is set and `anchorWeight` is in `(0, 1]` (e.g. `0.3` for `blend_30_70`), computes `norm(anchorWeight * norm(anchorVec) + (1 - anchorWeight) * norm(memberMean))`, falling back to `norm(anchorVec)` when a group has 0 embedded members. Returns top-`topK` groups per seed with `score` and `margin` (`top1.score - top2.score`, or `null` when fewer than 2 groups are scorable). Centroids are never persisted.
  - **Caller batching contract:** when a starter caller exceeds a single-call bound (e.g., >5,000 distinct group members across all Concepts at 50k claims, or 1,000 seeds × `topK: 5` exceeding `first: 2000`), the caller batches seeds and/or groups, merges top-K per seed in JS, and recomputes `margin` across all scorable groups before applying thresholds.
- **Honest coverage reporting:** Result always includes `{ matches, unembeddedCount, unembeddedNodeIds (capped at 100), truncated, provider, model, dimensions, seedCount, candidateCount }`. Cosine thresholds remain starter policy, never hardcoded Go defaults.
- **Performance target:** On a 300-node city with 1024-dim vectors, a complete 44,850-pair matrix or group-centroid call answers in under **100 ms** warm; on a 1,000-seed × 50-group call (batched within bounds), under **150 ms** warm.
- Saved recipes and code mode (`rzm.ontologyQuery`) return it unchanged. `pkg/ontology/query/CONTEXT.md` and the public GraphQL contract document it.

### US2 - Depth-1 `Neighborhood` notes with explicit membership, prune path, and shared verification

- id:: ^SPEC-0146-US2
- summary:: Dense `Concept`s are subdivided into Markdown `Neighborhood` notes that hold explicit member lists, summaries, and verified assertion citations without modifying `Concept` or `Assertion` files.
- status:: satisfied

#### Acceptance Criteria

- The `kb` ontology declares `Neighborhood` on `neighborhoods/**/*.md` with explicit fields:
  - `kbId: String @field(source: "id")`
  - `title: String @field(source: "title") @display(role: TITLE)`
  - `concept: Concept @link(includeBodyLinks: false, includeBacklinks: false)`
  - `members: [String!] @field(source: "members")`
  - `products: [String!] @field(source: "products")`
  - `audience: String @field(source: "audience")`
  - `summarizedAt: String @field(source: "summarizedAt")`, `rewrittenAt: String @field(source: "rewrittenAt")`, `patches: Int @field(source: "patches")`, `membershipUpdatedAt: String @field(source: "membershipUpdatedAt")`
  - `findingsSection: NeighborhoodFindings @contains(level: H2, heading: "Findings")` exposing `citedAssertions: [Assertion!] @neighbors(direction: OUTBOUND, type: "Assertion", scope: SUBTREE)`.
- `Concept`, `Area`, and `Assertion` note files require zero edits to represent neighborhood membership. `## Findings` links never contribute to membership.
- **Validation layer & prune lifecycle (`neighborhoods.mjs verify` / `rzm kb neighborhoods-verify`):**
  - Because `members` is a string list of logical `kbId`s (not native link bindings), `neighborhoods.mjs verify` enforces resolution and disjointness rather than Rhizome ontology validation:
    - **Hard errors (non-zero exit):** missing/unresolved `concept`, ambiguous `kbId` in `members`, or a `kbId` appearing in more than one `Neighborhood` under the same `Concept`. (An assertion linking two `Concept`s may belong to one `Neighborhood` in each.)
    - **Stale member IDs (non-blocking warning, pruned cleanly):** a `kbId` in `members` whose assertion was deleted, withdrawn, superseded, or unlinked from `concept` is **ignored on read**, reported as a stale-member warning by `check` and `verify`, and pruned automatically by `attach --apply` (which bumps `membershipUpdatedAt`).
- **Shared finding verification & member-wide freshness:**
  - `areas-core.mjs`'s `verifyFindings` is parameterized with a membership predicate (`isMember(assertion)`) so `areas.mjs` and `neighborhoods.mjs` share one verifier covering `uncited`, `unresolved`, `not-member`, `withdrawn`, `superseded`, `edited` (`updatedAt > summarizedAt`), and `restricted`.
  - **Member-wide freshness** (covering *all* contributing members, not just cited findings): a neighborhood is `fresh` iff ALL of:
    1. `newSince === 0` (eligible members with `createdTime > summarizedAt`),
    2. `!membershipStale` (`!membershipUpdatedAt || membershipUpdatedAt <= summarizedAt`),
    3. `editedMembers === 0` (eligible members with `updatedAt > summarizedAt`),
    4. `retiredMembers === 0` (stale/withdrawn/superseded entries in `members`),
    5. `newlyRestrictedMembers === 0` (for `client` neighborhoods: any member whose `sensitivity` is restricted, as SPEC-0145 defines it, and `updatedAt > summarizedAt` or wasn't restricted when summarized), and
    6. `failingFindings === 0`.
- **Audience & product isolation (including post-summary restriction):**
  - Product scope and `audience` rules apply **before** naming or summarizing any neighborhood: `client` neighborhoods exclude restricted claims from naming, packets, and citations while counting them in `restrictedCount`.
  - If any contributing member (cited or uncited) of a `client` neighborhood becomes restricted after `summarizedAt`, or its summary links to a restricted claim, client reads (both Atlas and `reads/neighborhoods.js`) **withhold the stale `## Summary` and affected `## Findings` text**, displaying an explicit `"Summary withheld pending client-safe refresh"` state alongside live counts until refreshed.
- Depth is 1 in v1. A neighborhood whose eligible member count exceeds **35** displays a computed `"too big"` flag (no automatic recursive split in v1). A KB with no `neighborhoods/` directory keeps working identically to `SPEC-0145`.

### US3 - Ward split proposals, two-band incremental attachment, and bounded summary refresh

- id:: ^SPEC-0146-US3
- summary:: Scripts propose balanced cross-kind neighborhoods for dense concepts, deterministically attach new assertions without reshuffling existing neighborhoods, and refresh only dirty summaries.
- status:: satisfied

#### Acceptance Criteria

- **Propose-split (`neighborhoods.mjs propose-split --concept <path>`):**
  - Triggers when a `Concept` has **> 30** eligible assertions (in active product/audience scope) and no existing neighborhoods (or on explicit request). Caps single-pass Ward clustering at **600** eligible members. Amended from 300 after switching to batched pair-matrix fetches. Concepts past 600 error with guidance to pre-split Concepts first, and the skill reference advises reviewing concepts above 300 claims or 10 proposed neighborhoods for a Concept pre-split before applying.
  - Fetches the complete cosine pair matrix via `similarNodes` in seed batches (`seedNodeIds: batch`, `candidateNodeIds: all`, `minScore: -1.0`, `topK: n`, `first <= 50000`, batch size $\lfloor 50000 / n \rfloor$), verifies all $n(n-1)/2$ embedded pairs are present across batches (excluding `unembedded` nodes, which are reported explicitly and left unassigned), converts cosine to Euclidean distance $d = \sqrt{2(1 - \cos)}$ for L2-normalized vectors, and runs **Ward agglomerative clustering** in starter JS (targeting ~4–8 balanced neighborhoods of ~8–30 members; never average-linkage).
  - Vets cluster coherence with Jev (`rzm agent evaluate-batch`, `jev-latest`) when configured, drafts `title`, `## Summary`, and `## Findings` via `rzm agent generate` from **full untruncated assertion prose + `confidence` + `validFrom`** (never clipped excerpts; explicitly preserving `hypothesis`/`guess` hedging), runs Jev grounding check and deterministic citation verification (100% of cited slugs must be valid members of that neighborhood), derives each ID from `sha256(conceptStableId + "\0" + earliestMemberKbId)`, and writes a reviewable proposal packet (never mutates `neighborhoods/` without `--apply` / human approval).
- **Two-band incremental attachment & rerun stability (`neighborhoods.mjs attach [--concept <path>] [--apply]`):**
  - First prunes any stale IDs from existing `members` lists (updating `membershipUpdatedAt` if changed).
  - Scores only **unassigned** eligible assertions of `Concept`s that already have accepted neighborhoods against on-read centroids via `similarNodes(groups: ...)` (using accepted eligible members only, frozen for the batch, respecting `audience` and `products`):
    1. **Below-floor precedence:** `score < 0.72` (evaluated **first**, overriding tight margin) → remains `unassigned`.
    2. **Auto-attach band:** `score >= 0.78` and (`margin === null || margin >= 0.02`) (configurable per embedding model) → appends `kbId` into sorted `members` and updates `membershipUpdatedAt`.
    3. **Gray band:** `0.72 <= score < 0.78` OR (`score >= 0.78 && margin < 0.02`) → when Jev is configured, evaluates `belongs_to_neighborhood` on top-2 neighborhoods; attaches iff Jev `>= 0.55` (matching Spike 2 calibration in `COUNCIL-R1.md`); without Jev, leaves `unassigned` for review.
  - **Rerun determinism:** rejected/unassigned `(assertionContentHash, conceptNeighborhoodSetHash)` decisions are cached in `.rhizome/state/` so an immediate rerun with no new or edited assertions (even after a centroid shifts from newly attached claims in the prior run) makes **zero** membership changes. An assertion is reconsidered only when its content changes or the Concept's neighborhood set changes (split/new neighborhood).
  - When a Concept's `unassigned` pool reaches **≥ 6** assertions, `check` emits a `"new neighborhood proposal"` signal for a person.
- **Check, packet, apply, and weekly task (`neighborhoods.mjs check|packet|apply` + `tasks/neighborhoods.yml`):**
  - Model-free `check` avoids per-`summarizedAt` GraphQL alias fan-out: reads all `Neighborhood` notes (paged) and fetches a single Concept-scoped eligibility read for each Concept that owns neighborhoods (or skips Concepts whose latest member `updatedAt`/`createdAt` predates every child neighborhood's `summarizedAt`), ranking by citation rot / client restriction (hard trigger), `membershipUpdatedAt > summarizedAt`, `newSince` + `editedMembers` churn ratio, `patches` since `rewrittenAt`, and missing summary.
  - `packet --top <K>` (default 5) emits bounded packets with full prose of changed/sampled members up to budget (audience-filtered, excluding superseded/withdrawn).
  - `apply` writes `## Summary` and `## Findings`, stamps `summarizedAt` / `rewrittenAt` / `patches`, and refuses text whose findings fail `verify`.
  - Model/Jev calls live in a `kb`-local client (`module/scripts/lib/model-calls.mjs`) using `rzm agent evaluate-batch` and `rzm agent generate` with content-addressed caching and explicit budget caps (no cross-starter import from `compounding`).

### US4 - Lazy city-scoped Atlas sectors and agent summary read

- id:: ^SPEC-0146-US4
- summary:: Atlas renders a dense city's neighborhoods on city focus via a dedicated city-scoped read without touching the world outline, and agents query a Concept's neighborhood summaries with live freshness gates.
- status:: satisfied

#### Acceptance Criteria

- **World outline unchanged:** `readAreaOutline` and the Atlas whole-world / sampled map fetch **zero** `Neighborhood` notes. Cold outline latency and 50,000-claim scaling targets from `SPEC-0145` remain untouched.
- **Dedicated city-scoped read (independent of `DOT_FIELDS`):**
  - When a person selects or zooms into a `Concept` that has `Neighborhood` notes, Atlas executes one city-scoped GraphQL read fetching that Concept's `Neighborhood` notes and its eligible member assertions with `kbId`, `kind`, `confidence`, `createdAt`, `updatedAt`, `sensitivity`, `products`, `withdrawnAt`, `supersededBy`, `frontmatterSupersededBy`, `connectionsSection.supersededBy`, and `memberConcepts` — sharing **one pure eligibility & membership module** (`views/knowledge/lib/neighborhoods-core.mjs`) with `reads/neighborhoods.js` so Atlas and agents always report identical `unassigned` and member counts.
- **Atlas rendering & fallback:**
  - When the city's claims are drawn undotted/unsampled (within `DOT_CAP`), Atlas feeds **display-home counts** per Neighborhood (plus an `Unassigned` sector whenever `unassigned > 0`) into `sectors()`, ordered deterministically by neighborhood `kbId` hash so **sector order never changes** as claims arrive (while sector angular spans scale proportionally with counts).
  - When a selected city exceeds `DOT_CAP` or remains sampled, drawn marks fall back cleanly to kind sectors while the city panel still shows the full Neighborhood summary list with exact eligible counts.
  - Each claim mark keeps its existing **kind glyph** and confidence terrain, so epistemic mix stays visible inside every topical quarter. A lens toggle switches between **Neighborhoods** (default when present and within `DOT_CAP`) and **By kind** (`SPEC-0145` US6 layout).
  - Selecting a neighborhood opens its panel showing **all eligible members** (noting display-home vs all-member counts for multi-Concept claims), `title`, `## Summary` (or client-redaction notice when withheld), cited `## Findings` with failing-citation badges, live kind/confidence counts, `restrictedCount`, staleness badge (`"Summarized DATE · N newer/edited"` or `"Membership updated since summary"`), and paged member assertions.
- **Agent code-mode read (`module/scripts/reads/neighborhoods.js`):**
  - Input: `{ concept: "concepts/<slug>.md", audience?: "client" | "team", products?: [...] }`. (Semantic search across `Neighborhood` notes reuses `reads/inquire.js` rather than adding a second search path.)
  - Returns per neighborhood: `kbId`, `title`, `concept`, `summary` (withheld if client-redacted), `findings`, `summarizedAt`, `membershipUpdatedAt`, `memberCount`, `newSince`, `editedMembers`, `retiredMembers`, `newlyRestrictedMembers`, `failingFindings`, `restrictedCount`, `tooBig`, `clientWithheld`, and `fresh`.
  - Always returns the owning Concept's live `unassignedCount` (and `unassigned` headlines when `<= 30`) alongside the neighborhoods so an agent never mistakes stale or partial neighborhood coverage for the whole Concept.
  - `kb` skill `references/inquire.md` teaches agents to read `Neighborhood` summaries for dense Concepts first and drill into delta/unassigned or specific neighborhood leaves on demand.

### US5 - Read-only Unfiled Triage and Hygiene proposal reports

- id:: ^SPEC-0146-US5
- summary:: A bounded script uses `similarNodes` and Jev to propose Concept/Area placements for unfiled assertions, discover missing Concepts/Areas, and flag unlinked hygiene issues—strictly read-only.
- status:: satisfied

#### Acceptance Criteria

- **Unfiled triage (`triage.mjs unfiled [--limit N] [--budget USD]`):**
  - Finds active assertions linking zero `Concept`s (and optionally `Concept`s linked to zero `Area`s).
  - **Stage A (existing `Concept` matching):** Calls `similarNodes` in group centroid mode (batching seeds/groups within US1 bounds and recomputing cross-batch margins in JS) with **`anchorWeight: 0.3` (`blend_30_70`: 30% Concept note embedding + 70% member centroid)**, plus a deterministic lexical alias/title match boost for tiny Concepts (`<= 3` members) so small or 0-member Concepts are not starved. Evaluates top-5 candidates per unfiled assertion with Jev (`belongs_to_concept`) and emits tiered placement proposals (`high >= 0.80`, `medium 0.70–0.80`; extra review flag when target Concept has `<= 3` members).
  - **Stage B (unfiled `Concept` → `Area` matching, cleanly detachable if schedule tightens):** When `Area` notes exist, scores unattached Concepts against Area member centroids + Jev `belongs_to_area` using narrow taxonomy criteria (no blanket vendor exclusion) to propose Area membership vs. new Area.
  - **Stage C (homeless cluster discovery):** Clusters remaining unplaced assertions in JS via average-linkage (`avg_cos >= 0.68`, size 4–20), vets each cluster with Jev (`coherent`, `durable` — explicitly demoting ephemeral scheduling/logistical chatter), and makes **at most one bounded `rzm agent generate` call** over the top vetted clusters to propose new `Concept` / `Area` names, 1-sentence descriptions, and outlier flags.
  - Outputs a structured JSON + Markdown proposal report with exact costs, token counts, coverage breakdown (matched to existing / proposed new / ephemeral / singleton), and zero edits to vault files.
- **Read-only Hygiene report (`triage.mjs hygiene (--concept <path> | --since <ISO> | --by-concept) [--budget USD]`):**
  - Requires an explicit scope (`--concept`, `--since`, or `--by-concept` per-Concept batching) so a whole-KB invocation never breaches `similarNodes`'s 5,000-node cap.
  - Fetches bounded candidate pairs via `similarNodes` (pair mode) with kind-aware floors: `minScore: 0.78` for declarative-declarative pairs and `minScore: 0.74` when either assertion has `kind: "question"`, skipping pairs already linked by `supersedes`, `contradicts`, `duplicate`, or `resolves`, and caching adjudicated `(hash(a), hash(b))` pairs.
  - Scores uncached pairs with Jev (`redundant`, `supersedes`, `contradicts`, `resolves_question`) and emits a prioritized curation report with exact pair links and scores. Writes **zero** assertion files and **zero** `supersedes` edges in v1.
- When Jev credentials are unavailable (`rzm agent evaluate-batch --check-credentials` returns `configured: false`), both commands degrade honestly: report the missing credential and emit embedding-only candidate shortlists clearly labeled as unscreened, without failing silently or spending LLM tokens on unvetted pairs.

## Acceptance benchmark (50k-claim & real-KB proof)

Before closing implementation, measure and verify against both a real dense Concept (CSS Phase 2 `concepts/clm.md` and/or SalesBridge's largest Concept) and the 50k-claim synthetic vault (`salesbridge-kb-x40`):
- `similarNodes` answers in `< 100 ms` warm on a 300-assertion complete matrix (44,850 pairs) and `< 150 ms` warm on 1,000 assertions × 50 Concept groups (batched), and rejects >5,000-node or >2,000,000-dot-product calls with explicit errors.
- One end-to-end dense Concept acceptance test covering: an `unassigned` claim, a multi-Concept claim, an edited citation, a previously visible (cited and uncited) member becoming `team-only` after summarization (verifying both Atlas and `reads/neighborhoods.js` withhold pre-restriction text in `client` mode), a low-`DOT_CAP` sampled city fallback test, and an immediate rerun of `attach` confirming zero membership churn.
- Global Atlas world outline latency at 50,000 claims shows zero regression from `SPEC-0145` with 1,200 Neighborhood notes present.
- `triage.mjs unfiled` on `css-phase2-kb-reference` reproduces ≥50% existing-Concept match coverage and runs under `$0.15` total spend.
