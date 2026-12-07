# Council round 1: abstraction layer (2026-12-06)

Reviewed `ABSTRACTION-LAYER-DRAFT.md`. Members: Claude Opus (high), GPT Astra (xhigh), Claude Fable, Gemini Neon (ran as gemini-4-neon-high).

| Member | Score once revised |
| --- | --- |
| Claude Opus | 7/10 (4/10 as written) |
| GPT Astra | 9/10 |
| Claude Fable | 7/10 |
| Gemini Neon | 7.5/10 |

## Agreed by all four (adopt)

1. **No primary area per record.** The area tree is single-parent (existing `@display(role: PARENT)`), and record membership is many-to-many. A forced primary area breaks the KB starter rule against inferred primary-concept assignment (`sources-concepts.graphql`, SPEC-0135 D1) and the data. In SalesBridge, 697 of 1,241 claims link no concept, and 128 link two or more. A view that needs to draw each record once computes a display home, and ancestors count distinct ids.
2. **Notes hold judgment only.** An area note holds its title, parent, summary, cited findings and `summarized-at`. Membership, rollups, staleness and dirtiness are computed on read from member `createdAt`/`updatedAt` (the matters pattern). Nothing derived is committed: no fingerprints, cached rollups or per-item positions.
3. **Cut the membership rule language.** Membership comes from typed links plus tags. `domain/*` tags act as the catch-all, since every claim but one carries one.
4. **Starter first.** Build in the KB starter. A shared `Area` interface across starters waits for a second consumer.
5. **Concept stays the city.** Add a region level above concepts and leave Concept, Matter and FeatureArea as they are.
6. **Defer split and merge automation.** Show a computed "too big" flag. Structure changes (create, delete, re-parent, split) need a person. Agents may rewrite summary and findings text only.
7. **Positions are deterministic** from stable ids. Hand pins, if any, go in area frontmatter for the top levels only.
8. **Citation checker.** A script verifies that each finding cites current, non-superseded members.
9. **Scheduled maintenance pass.**
   - A free `check` ranks areas. Signals:
     - citation rot (a hard trigger)
     - churn since the summary, relative to size
     - patches since the last full rewrite
     - unfiled pressure
     - semantic misfit (`semanticQuery` on the summary text: share of top hits that are members)
     - sibling overlap
     - weighted by visibility
   - The prompt refreshes the top K only.
   - After 4 or 5 patches, or on a rotating quiet-area slot, an area is rewritten from primary evidence.
   - Text refreshes bottom-up (leaves, then parents from child summaries). Structure proposals run top-down.
10. **Grounding corrections.**
    - `GET /api/v1/ontology/shape` already shipped.
    - The lifecycle `index:` action is not a post-ingest hook: the KB's version only runs `rzm index`, so "membership at index time" has no hook.
    - Derived-work kinds are internal.

## Live stats beside a stale summary (Drew, after round 1)

Every area exposes live, index-backed data next to its agent text, so stats never wait for a maintenance run. The outline read computes these on each load, cached on the index generation:
- counts by kind and confidence
- open risks and decisions
- recent activity
- related areas
- "since this summary": new claims, superseded or edited citations, newly linked sources

A view always pairs the summary with these live facts and a "summarized on DATE, N newer claims" badge. A stale summary still shows current numbers and what changed. The agent text adds interpretation, and the maintenance pass decides when that text needs rewriting.

## Raised by some, adopted

- **Audience filtering** (Astra, Fable). Filter `team-only` evidence before summarizing or counting, per `references/steer.md:71`.
- **Feedback loop** (Astra). Generated findings must not feed membership: the KB counts links in both directions. Keep findings out of the membership inputs.
- **Same-ID edits** (Astra). An edit to a cited assertion under its existing id must make the finding stale.
- **Ingest reuse** (Opus, Fable, Neon). Ingest reuses the same checks: `semanticQuery` against concept abstracts for placement and duplicate detection, and `kb-graph.mjs apply` reports the touched areas.

## Disagreements and decisions

- **Engine aggregate read.**
  - Neon and Astra want an engine group-by read, because the GraphQL root cap is 5,000 rows (`queries.ts` `ROOT_MAX`) and `/ontology/shape` skips embedded records.
  - Opus and Fable say to compute on read and measure first.
  - **Decision:** the slice computes in a code-mode read and in the view. Measure it on the real KB and on a scaled copy. Add an engine aggregate only if the measurement or the 5,000-row cap requires it.
  - **Checked:** typed roots already page (`pkg/ontology/query/CONTEXT.md`, typed-root coverage).
    - Each response alias reports `extensions.typedRoots[alias]` with `hasMore`, `nextOffset` and `status`, and the default `offset` is 0.
    - A script can read 50k claims as about 10 pages of 5,000.
    - The exception is a residual-filter query that hits the 5,000-candidate safety cap (`status: unknown_candidate_bound`). It returns no next offset, so the filter has to be narrowed or split up, for example by type or tag.
    - The outline read should use indexed filters and page with `offset`.
    - What paging can't fix: counting 50k rows by fetching them, on every view load. If that's slow, add a grouped-count read to the engine.
  - **Measured on the real SalesBridge KB (1,241 assertions, rzm v0.56.0, code mode):**

    | Query | Time |
    | --- | --- |
    | Light fields, warm | 92 ms |
    | Light fields, cold | 210 ms |
    | Full orientation row | 260 ms |
    | One 100-row page | 35 ms |

    - Cost grows with the number of rows. Extrapolated (not measured): 50k rows take about 4 s with light fields and about 10 s with the full row, whatever the page size.
    - So the 5,000 cap isn't what makes this slow, and raising it wouldn't speed anything up.
  - **Revised decision: add a grouped-count read to the engine in this effort.** The current KB views already load every assertion in a single `first: 5000` query (`views/knowledge/lib/queries.ts` `ORIENTATION_QUERY`). Past 5,000 they show a "capped" notice and leave out the rest. At SalesBridge's rate (1,241 claims in 6 weeks), that point arrives around month 6.
    - Keep the 5,000 cap for row lists.
    - Add a grouped count over indexed field values, by kind, confidence, tag, linked concept and month, with filters, so views and the outline get totals without downloading rows.
    - Paging stays for scripts that really need rows.
    - Before building, measure on a generated 50k-claim copy of the KB.
- **Refresh budget.**
  - Astra: 4 areas per run, about 1.2k input tokens each.
  - Others: top 5 to 10 a week, about 4k each, 50k to 150k tokens a week.
  - **Decision:** weekly, top 5 by default (configurable), with a bounded packet per area. Measure real usage.
- **Region level.**
  - Opus: domain tags.
  - Fable: area notes plus `parent` on Concept.
  - Neon: Area notes that link concepts.
  - **Decision:** about 5 to 6 region `Area` notes. Each links its concepts and names its `domain/*` tags. Membership is the linked concepts' members plus tag matches.
- **First view.**
  - Opus and Fable: Atlas.
  - Neon: Boards.
  - Astra: a Pursuit AI board.
  - **Decision:** Drew's full-stop scope covers Atlas, Boards, Strata and Structure. Build the outline read and Atlas first, then the others on the same outline.

## Cut from the first spec

- the membership rule DSL
- member fingerprints
- cached rollups
- per-item positions
- automatic split and merge
- embedding clustering
- a platform `Area` interface
- secondary-grouping entities (lenses are group-bys on existing fields)
- Tours
- a vault-wide download of every headline
