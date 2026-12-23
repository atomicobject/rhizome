---
type: EffortNote
id: "EFF-2026-12-23-11-53"
aliases: ["EFF-2026-12-23-11-53"]
name: "Queries during index rewrites"
created-at: "2026-12-23T16:53:21Z"
status: active
summary: "Keep pages usable while the index is rewritten, and show live progress when they cannot be."
governing-specs: ["[[docs/specs/technical/navigation-read-availability-during-indexing|SPEC-0097]]"]
---

# Queries during index rewrites

## Scope

On 2026-12-23 a starter update changed one ontology file while a vault was open. Rhizome rewrote all 77,687 ontology rows in 38 seconds. Every new Boards query waited 10 seconds, then returned `INDEX_INITIALIZING`. The page showed only "Loading the boards…", and the reader refreshed twice. The file's changes were all descriptions, `@guidance`, and `@policy`, which decide no query result.

Included:
- Skip the rewrite when a schema edit changes only documentation.
- Save the published schema in the index database, and answer queries from the previous index while a rewrite runs or after a restart, when that index can answer them.
- Show an indexing display with live progress over a page whose queries cannot be answered.

Excluded: why one write took 36 seconds when the same row count took 3.8 seconds that morning.

## Spec Set (Frozen)

- [[docs/specs/technical/navigation-read-availability-during-indexing|SPEC-0097]] (last updated 2026-12-23 when frozen)

## Stories In Scope (Frozen)

- [[docs/specs/technical/navigation-read-availability-during-indexing#^SPEC-0097-US1|SPEC-0097-US1 - Documentation edits leave the index alone]]
- [[docs/specs/technical/navigation-read-availability-during-indexing#^SPEC-0097-US2|SPEC-0097-US2 - The previous index answers during a rewrite]]
- [[docs/specs/technical/navigation-read-availability-during-indexing#^SPEC-0097-US3|SPEC-0097-US3 - A page that must wait shows indexing progress]]

## Decisions

All accepted by Drew on 2026-12-23.

1. **The previous index answers when a query validates against its schema.** A query that names a new field waits. Nothing guesses at compatibility.
2. **The index database stores the published schema.** Drew chose this over keeping it in memory: "Maybe the schema should be saved in the db? This is a common need." The database is the only source of the previous schema, so restarts and follower processes behave the same way.
3. **The display covers the page's content, not the whole window.** Notes, chat, and navigation keep working. A first index with nothing to serve looks the same on every page that needs it.

## Plan

### Batch 1: documentation edits cause no rewrite

- Extend `materializationHash` in `pkg/ontology/schema/schema_hash.go`, which already ignores type labels, to ignore descriptions, `@guidance`, and `@policy`. `SourceHash` still changes, so guides and query documentation update at once.
- Stored field assessments copy `field.Description` (`build_assessment.go`). Read it from the current schema instead, and check chunk and embedding signatures for the same dependency.
- The first start after this change recomputes the hash and rewrites once.
- Exit: the real `areas.graphql` edit from #350 causes no ontology delta. An edit to a path selector, field source, or link rule still does.

### Batch 2: the previous index answers during a rewrite

- Migrate the index database to store the authored schema files, written in the transaction that publishes their rows. An index that is already current but has none saved gets them without a rewrite.
- Admission picks the current definitions when they match the store. Otherwise it compiles the saved ones, and uses them when the query prepares against them. Otherwise it waits.
- Check the published hash again after execution, and rerun if it moved, so one answer never mixes a schema and an index.
- Do not store these answers in the read cache. Their generation differs from the published one, so existing refresh rules replace them.
- Applies to GraphQL, query recipes, and configured views. Edit sessions and writes still require the current schema.
- Exit: a test holds a rewrite open and gets correct old answers, a wait for a new field, and refreshed answers after publication. Run with `-race`.

### Batch 3: live progress

- Add a progress record to the runtime: step, records done and total, and start time. `/api/v1/status` returns it, and an `index.progress` event carries it, at most four times a second.
- Startup indexing reports through its existing `ProgressBar`. Watcher rewrites report their phases, and the ontology write reports rows as it goes, since that one write was 36 of the 38 seconds.
- Exit: progress advances during a held write, never goes backward, and clears on success, failure, and cancellation.

### Batch 4: the indexing display

- A query that must wait returns `INDEX_INITIALIZING` after about one second instead of ten. The web client and view kit hold it and retry on publication instead of giving up after one retry.
- While a page holds such a query, it shows the display with the step, a bar, counts, and elapsed time. A failed index shows its error and a retry button.
- A rewrite that blocks nothing shows in the toolbar activity indicator, now with progress.
- Exit: component tests, plus a browser run on a disposable vault for blocked, background, failed, and reconnect cases, with screenshots.

### Contracts and documents

SPEC-0097, `graphql-query.md`, `ontology.md`, `web.md`, `openapi.yaml` and its generated client, and the changelog.

### Order

Batch 1 would have prevented this incident. Two lanes run in parallel worktrees: batches 1 and 2, with the shorter server wait from batch 4, and batches 3 and 4. The lead merges them, runs the full gate once, and reviews.

### Plan Approval

Drew approved the three recommendations in chat on 2026-12-23, changing the second: "1 yes / 2 Maybe the schema should be saved in the db? This is a common need. / 3 ok". No current user is configured, so `plan-approved-by` is not set.

## Original Intended Delivery

An index rewrite never leaves a page silently loading.

## Actual Delivered

Nothing yet.

## Execution Notes

- 2026-12-23T16:53:21Z: Drew asked for a modal indexing display with live updates when queries cannot be served, and for indexing in the background when an existing index is close enough.

## Deviations

None.

## Closure Checklist

- [ ] Required quality gates pass.
- [ ] Alignment and actual outcomes are verified.
- [ ] Specs and documentation are reconciled.
- [ ] Follow-ups are triaged.

## Compounding Follow-ups

- Find why `intel.apply_ontology_delta` took 1.4 to 36 seconds for about 77,000 rows on one machine in one day.

## Status

Active. Next: batches 1 and 3.
