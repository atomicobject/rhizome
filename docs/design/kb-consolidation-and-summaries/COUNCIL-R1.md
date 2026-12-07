# Council round 1 + empirical spikes: KB consolidation & neighborhood summaries (2026-12-07)

Reviewed `STRAWMAN.md` alongside three read-only empirical spikes against live CSS KBs (copied into isolated scratch directories; live repos untouched).

| Member | Round 1 (as written) | Expected once revised |
| --- | --- | --- |
| Claude Fable 5.2 (`high`) | 5/10 | 8.5/10 |
| GPT-6.2 Astra (`high`) | 6/10 | 9/10 |

## Unanimous council agreements (adopted into `SPEC-0146`)

1. **Store `Neighborhood` as a Markdown note** under `neighborhoods/<concept-slug>/<slug>.md` with a stable ID (derived from the earliest initial member, per `compounding`'s `reduce.mjs` `clusterId`), one owning `Concept`, explicit sorted `members` (`Assertion.kbId` list in frontmatter, unique within the owning Concept), and `## Summary` + `## Findings` in the body. Keep centroids, suggestions, counts, and layout out of Git.
2. **No ambient backlinks for membership; keep `Concept` prose untouched.** Reading membership from explicit frontmatter `members` (never body/findings links) prevents `## Findings` from self-admitting citations. Leaving `Concept` unchanged (`SPEC-0145` US2) avoids bidirectional membership feedback loops via `memberConcepts`.
3. **Load neighborhoods lazily per selected city, never in the global world outline.** `areas-core.mjs` runs quadratic `[AREA, AREA]` pairs and one GraphQL root alias per distinct `summarizedAt`; copying that pattern to 1,200 neighborhoods would truncate at `GROUP_MAX`. A 100–300 claim city is already fully loaded on city focus (`DOT_CAP = 5,000`).
4. **Markdown `Assertion`s only in v1.** `areas-core.mjs` hard-codes `type: "Assertion"` and `KbClaim` lacks `memberConcepts`, `createdAt`, and `updatedAt`. Defer `KbClaim` parity.
5. **Defer Mode 2 horizontal compaction and automatic `supersedes` writes out of v1.** Both delegates independently found three blocking codebase gaps today:
   - `areas-core.mjs:118-131` applies no active/non-superseded filter in `outlineCalls`, and `groupCounts` rejects `@reverse` — mass supersession would inflate counts and treat compacted notes as "newer claims".
   - `verify-quotes.mjs --strict` skips notes with neither locator nor hash (`:1051`, `:1315`), making a green exit vacuous on synthesized notes.
   - `verifyFindings` flags any Area finding whose cited claim is superseded or edited (`areas-core.mjs:291-292`), causing mass citation rot.
   Ship read-only **proposal reports** for hygiene & unfiled triage in v1, and list those three prerequisites as explicit v2 entry gates for compaction.
6. **Depth 1 (`Neighborhood` under `Concept`) in v1, with a `"too big"` flag (>35 members).** Initial city splits are human-approved proposals (honoring `vault-views/COUNCIL-R1.md` item 6); incremental attachment is bounded/deterministic; unattached claims stay visibly counted as `unassigned` on the parent Concept so neither humans nor agents fall into the stale-summary trap.
7. **Bounded stored-vector Go primitive, no all-vault $O(n^2)$ sqlite-vec scan.** Select bounded sets via the typed-root planner (cap ≤ 5,000), batch-read ordinal-0 `node_body` vectors via `Store.EmbeddingsByChunkIDs`, verify compatible `(provider, model, dimensions)`, compute exact cosine (and optional on-read centroids) in memory in Go, and report `unembeddedCount`, `truncated`, and `model`. Cosine thresholds and clustering algorithms stay in starter JS.
8. **Atlas US6 update is explicit.** When a dense Concept has Neighborhoods, `sectors()` uses neighborhood counts ordered deterministically by neighborhood ID hash (never rotating the city as it grows), mark glyphs continue showing assertion `kind`, `unassigned` claims appear explicitly, and the existing kind-sector layout stays available as a lens toggle.

## Resolving the one council disagreement

- **Go primitive surface:** Fable proposed a GraphQL root `similarNodes(...)` (because `areas.mjs` speaks only `rzm ontology query`, plus `groups` for on-read centroid scoring); Astra proposed a bounded code-mode/agent op (`pkg/app/agentapi/code_operations_ontology.go`) with explicit seed/candidate caps and deferred centroids.
- **Resolution:** Implement one shared Go operation (`pkg/app/operations/ontology_similarity.go`) with Astra's strict seed/candidate/comparison caps and compatibility checks, exposed as a GraphQL root `similarNodes(...)` (just like `groupCounts` in `SPEC-0145` US1) so `rzm ontology query`, code-mode `rzm.ontologyQuery`, and starter scripts share a single contract. Include on-read `groups` centroid scoring (with optional anchor-note blend) because the Unfiled Triage spike proved `blend_30_70` (30% concept note + 70% member centroid) boosts Recall@3 by **+16.8pp** (`78.2% → 95.0%`) while keeping centroids completely out of Git.

## Empirical spike findings folded into `SPEC-0146`

### Spike 1 — CSS Phase 1 (`css-ny-kb`, 331 assertions, 327 active)
- `cos >= 0.75` pruned 53,301 pairs to 249 (0.47%) while capturing 100% of existing `supersedes`/`contradicts` edges (`0.747–0.888`).
- Jev scored 782 pairs in 55.6s for **$0.031**, rejected every `fact`+`question` merge (`cos` up to `0.914`), and caught stale status notes (`0.96`), answered questions (`0.97`, `0.95`), and unflagged contradictions (`0.91`).
- Mode 2 compaction prototype on 6 clusters (40 → 19 notes, -52.5%, `$0.029`/cluster) proved the **1-to-1 preservation + N-to-1 grounding** Jev gate (`$0.0024`), which caught a real LLM overstatement (`grounded = 0.42`). Deferred to v2 behind the three codebase prerequisites above.

### Spike 2 — CSS Phase 2 CLM City (`css-phase2-kb-reference`, `concepts/clm.md`, 96 active direct members)
- **Ward agglomerative clustering** beat average-linkage (which chained into `[86, 6, 2, 2]`) and k-medoids, producing **6 balanced cross-kind neighborhoods** (`[33, 24, 14, 9, 9, 7]`) with **0 singletons, 0 Jev outliers (`0.90–0.97` fit), and 128/128 valid member citations** for **<$0.20 and ~20s**.
- **80/20 temporal incremental assignment** hit **94.7%** (`createdAt`) / **94.4%** (`validFrom`) accuracy, with Jev catching the lone meta-process misfit (`read-inderpal-docs-directly-not-via-llm`, `cos = 0.774` → `belongs = 0.37–0.42`). Calibrated two-band rule: auto-attach `cos >= 0.78 && margin >= 0.02`; Jev top-2 check in `0.72–0.78` or tight margin; `< 0.72` or Jev `< 0.55` stays `unassigned`.
- **Full-prose requirement:** Truncating assertions to 260 chars clipped an operator correction and dropped grounding to `0.42`; neighborhood packets must pass full assertion prose + `confidence` + `validFrom`.
- **Kind-aware hygiene floors:** `cos >= 0.78` caught 19 unlinked declarative supersessions/duplicates inside CLM, while `resolves_question` needed `cos >= 0.74–0.75`.

### Spike 3 — CSS Phase 2 Unfiled Triage (`css-phase2-kb-reference`, 1,004 active assertions, 269 concept-less)
- **735-assertion LOO ablation:** `blend_30_70` (30% concept note + 70% member centroid) beat pure concept-note embeddings by **+16.8pp R@3** (**95.0% R@3, 97.8% R@5**) and rescued 0-member concepts (`agreement-assembly`).
- **100-assertion holdout (zero leakage):** `Jev >= 0.70` hit **91.3% any-hit precision at 92% coverage**; apparent top "false positives" were genuine missing secondary concept links.
- **Full 269 concept-less pool:** **$0.0648 total (~84s)** resolved **71.4% (192/269)** on Pass 1 (`55.0%` into existing Concepts + `16.4%` into 8 proposed new Concepts / 2 Rollup Areas; `~81.4%` after Pass-2 affinity), while cleanly separating ephemeral scheduling chatter (`durable = 0.19–0.31`) and 22 one-off misc rules.
- **Simulated Area placement (Stage B):** Jev placed 4/4 tagless finance concepts into `area-cbo-oversight` while refusing to misfile `css-health` (`cos = 0.914` → `belongs = 0.35`) and `edcap`.

## Council round 2 sign-off (2026-12-07)

| Delegate | Round 1 | Round 2 | Status |
| --- | --- | --- | --- |
| Claude Fable 5.2 (`high`) | 5/10 | 8/10 | Conditional sign-off (9/10 after 9 contract fixes, all applied below) |
| GPT-6.2 Astra (`high`) | 6/10 | 8/10 | Conditional sign-off (all 5 contract fixes applied below) |

### Round 2 contract fixes applied to `SPEC-0146`
1. **`similarNodes` schema & bounds:** Fixed filter input to `FieldFilterInput`; native `nodeId` only at Go boundary; explicit selection truth table allowing cross-type `anchorNodeId` and `memberNodeIds`; clarified 2,000,000 **dot-product** cap, 5,000 distinct nodes, 500 groups, 20,000 member refs; `minScore: -1.0` default and `first` max `50,000` so Ward gets all $n(n-1)/2$ pairs for a ≤300-node city; single fail-loud mixed-model error via `Store.OntologyNodeEmbeddingStatesByChunkIDs`; explicit `SEMANTIC_UNAVAILABLE` error; caller cross-batch `margin` merge rule.
2. **Neighborhood ID, validation & prune path:** Hashed `conceptStableId + "\0" + earliestMemberKbId` (tie-broken by `kbId`); explicit `kbId` and `members` GraphQL declarations; `neighborhoods.mjs verify` owns member resolution/disjointness; stale/retired member IDs are ignored on read, warned in `check`/`verify`, and pruned cleanly by `attach --apply`.
3. **Attachment precedence & rerun determinism:** `< 0.72` checked before tight-margin gray band; Jev attach threshold unified to `>= 0.55` (matching Spike 2); rejected `(assertionContentHash, conceptNeighborhoodSetHash)` cached in `.rhizome/state/` so immediate reruns change zero memberships.
4. **Member-wide freshness & client redaction:** Freshness tracks *all* contributing members (`newSince`, `membershipStale`, `editedMembers`, `retiredMembers`, `newlyRestrictedMembers`, `failingFindings`); any post-summary restriction of a cited or uncited member withholds stale summary/findings prose in client reads until refreshed.
5. **Atlas city read & fallback:** Dedicated city-scoped membership read (independent of `DOT_FIELDS`), sharing `neighborhoods-core.mjs` with `reads/neighborhoods.js`; display-home counts for drawn sectors and all eligible members for the panel; clean fallback to kind sectors when a city exceeds `DOT_CAP` or stays sampled; reworded to "sector order never changes"; required explicit scope or `--by-concept` batching on `triage.mjs hygiene`.
