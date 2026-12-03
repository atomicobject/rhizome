---
name: ao-kb-rhizome
description: Load with every /ao-kb:* skill (query, process, curate, generate, definition, system-model, suggest, suggest-review, kb-next) and for any question about this AO knowledge base, such as its claims, concepts, sources, artifacts, decisions, conflicts, counts, product model, evidence, or impact, or a Knowledge view. Adds Rhizome reads beside AO's scripts and keeps writes with AO. Needs Rhizome installed (`rzm` on PATH or a Rhizome app); setup and repair belong to ao-kb-setup.
---

# AO KB with Rhizome

**First, check that Rhizome is installed:** `command -v rzm || ls -d /Applications/Rhizome*.app ~/.local/share/rhizome*/bin 2>/dev/null`. If that finds nothing, stop reading, use the AO skill alone, and don't mention Rhizome. If it finds something but Rhizome calls fail, that is a broken setup: see `references/failures-and-freshness.md`.

AO's skills work without Rhizome, so they call their own scripts (`kb_query.py`, `scripts/build-site`, and the rest) the whole read surface. In this KB Rhizome adds reads beside them: paraphrase recall, typed filters and cross-tabs, joins, model-to-evidence edges, links between model records, and coverage metadata. AO's rules still govern every answer: its index freshness rule, citing tool output, superseded claims, named disputes, product prefixes, and sensitivity.

Three rules hold throughout:

- **AO writes, Rhizome reads.** Change AO knowledge only through the AO skill in use and its writers. Rhizome's edit sessions, `setField`, and heading renames are for `.rhizome/` files and views. The file move is the exception: when an `/ao-kb:*` procedure moves or renames a note (an archive into `_archived/`, a reshape), do that one step with `rzm note move` so links follow the file, then finish the procedure's other steps (`alongside-ao-writes.md`).
- **AO's judgments are read, never recomputed.** Bands, basis lines, current or superseded status, conflict state and winner, origin, ceilings, horizons, alignment, readiness, health, and `unmodelled` come from AO output, or the answer says they are unavailable.
- **Beside AO's required scripts.** When the AO skill names a script for a step, run it, then add Rhizome reads. `{ao-kb}` below is the AO plugin root, as the AO skill in use names it.

The `rhizome` skill owns sessions, code-mode mechanics, runtime access, and generic GraphQL discovery; read its code-mode reference before your first `rzm agent code execute`.

## Steps

0. **Find the activity** in the table below. If Rhizome adds nothing to it, stop reading here.
1. **Run what the AO skill requires first,** including its own index rebuild (`build_kb_index.js`) where it calls for one.
2. **Check readiness before the first Rhizome read.** Run `node .rhizome/modules/ao-kb/scripts/check.mjs` with `RZM` set to the launcher that works in this session (no trust needed; under a second). Read `bindings.dependencies` first: `rzm` not ready is the launcher layer, not the index (`references/failures-and-freshness.md`). Knowledge reads need `knowledgeReady` and `knowledgeIndexReady`; model reads need `modelReady` and `indexReady`. When the needed bindings flag is true and its index flag false, files changed since the index wrapper last ran: run `node .rhizome/modules/ao-kb/bindings/cli.mjs index` once with the same `RZM`, then check again. Still false: use AO's reads for anything that depends on freshness, and offer `ao-kb-setup`.
3. **Check scope.** Start or reuse one `rzm agent` session and run `orient.js` with the product scope the AO call uses. Rhizome answers only the part its scope covers; AO answers the rest.
4. **Pick the Rhizome read** from the core table. One simple read can use the CLI; related reads use code mode or a script.
5. **Gate claim-bearing answers with AO.** After a successful `build_kb_index.js`, write `python3 {ao-kb}/skills/query/kb_query.py --kb . search --type assertion --history --json --limit 0 [--product <slug>]` to a scratch file; its rows are large, so pass the path to scripts instead of printing it. Each row's `current` is `true`, `false`, or `null`; `null` and a missing index mean unknown. A Rhizome claim missing from the rows is archived (its path is under `_archived/`), outside the `--product` scope, or unknown. Quote `band` and `basis` as given; they are `null` until `claim_weight.py --build-index` has run. Model-only reads skip this step. `references/answering-and-evidence.md` has the details, including product endpoint checks.
6. **Report provenance and coverage.** Name the tool behind each number. Keep coverage status, truncation, unresolved references, scope, and freshness with the data.
7. **After an AO write,** rerun `check.mjs` and follow `references/alongside-ao-writes.md`.
8. **For anything leaving the team,** apply the audience rule in `references/answering-and-evidence.md` before writing a word. Rhizome reads carry no sensitivity ceiling.

## Core table

| Question | AO keeps (run or cite it) | Rhizome adds |
| --- | --- | --- |
| What does the KB say about X | `kb_query.py search` (required in query); status and bands from step 5 | One typed query with `semantic:` for paraphrase recall: top 10 to 20 candidates, each unread until opened. For exact terms (names, ids, jargon), or without embeddings, `text:` with any `filters`, labelled lexical |
| Find records by id, kind, confidence, product, date, status | `kb_query.py get`, `search` flags | Typed roots with `filters`; exact `aoId` filters (`references/query-patterns.md`) |
| Counts and cross-tabs | `kb_query.py stats`, `gaps` for any number in an AO report | `inventory.js` |
| Where a claim came from | `kb_query.py get` | `ao-kb-claim-to-source`; the raw passage by reading `sources/_raw/<file>` |
| What rests on a claim | `scripts/build-site trace impact` (transitive) | `ao-kb-reverse-impact` (one hop: connections, artifacts, model records) |
| An artifact's or concept's evidence | `kb_query.py links` | `ao-kb-artifact-evidence`, `ao-kb-concept-evidence` |
| Model records, their evidence, links between them | `scripts/build-site metamodel`, `reasons`; `model.py --check` | `model-links.js`, `ao-kb-model-to-evidence` |
| Disputes | `_conflicts.md` as `conflicts.py` last wrote it, plus `kb_query.py links <id> --rel contradicts` or `derived` on each claim relied on | `conflictEntry { title fields { label value } assertions { aoId path } }`; Rhizome's contradiction fields are navigation only |
| Pending suggestions | suggest-review's queue | `submission` records by `status` as context |
| Past decisions | `kb_query.py decisions <terms>`, then that entry | Search finds mentions; the log is untyped |
| Meeting prep | `open_questions.py prep` and `answers` (team-only input) | `ao-kb-reverse-impact` on the questions worth asking |
| Phase, readiness, what's next | `phase-state.md`, `kb_next.py`, readiness prompts | `inventory.js` evidence per layer, lens, or product |

Recipes run as `rzm agent query-recipe run --id <id> --anchor <path>`, or `rzm.queryRecipe({ op: "run", id, anchor })` in code mode.

## Activities

| Activity | Read |
| --- | --- |
| Query, briefing, meeting prep, kb-next context, readiness evidence, tracing, impact, client or outside wording | `references/answering-and-evidence.md` |
| Inbox, curate, suggest, suggest-review, generate, writeback, artifact ingest, link audit | `references/alongside-ao-writes.md` |
| System model, lenses, definition and pursuit site checks, metamodel or config changes | `references/product-model.md` |
| Knowledge views and the experience, or showing someone a page | `references/knowledge-views.md` |
| Any query beyond the recipes | `references/knowledge-schema.md`, then `references/query-patterns.md` |
| A Rhizome call fails, or a result looks empty, stale, or wrong | `references/failures-and-freshness.md` |
| Normalize names, scaffold, kb-wrap-up | Nothing; AO's skill covers it |

## Scripts

Run each from the KB root without trust: `rzm agent code execute --session-id <id> --input '<json>' < .rhizome/modules/ao-kb/scripts/reads/<name>.js`. Each takes `aoProducts` (the AO call's product scope, `null` for account-wide), refuses a product Rhizome's projection does not cover, and returns coverage beside its data.

- `orient.js` `{ aoProducts, counts? }`: Rhizome's scope against the AO call's, semantic search availability, model kinds and their origins, and root totals with `counts`. No readiness claim; that is `check.mjs`.
- `inventory.js` `{ type, groupBy, aoProducts, filters?, aoClaimsFile?, includeArchived? }`: counts of one concrete type (a kind's interface has no root; given one, the script names its types) by the named fields, split current, history, and unknown when given step 5's file. Archived records are counted separately.
- `model-links.js` `{ aoProducts, kinds?, record?, limit? }`: per model kind, resolved, unresolved, and out-of-scope reference values (another product's record in a shared projection), records no other kind references (by source kind and field), and records citing neither a claim nor a decision. With `record`, that record's links in and out and the per-type `coverage`. Reads every model record, so pass `--timeout 3m`.

## Questions nobody anticipated

1. **Discover:** `check.mjs` and `orient.js` if not yet run; then only the types you need, with `rzm.ontologyQuerySchema({ types: [...] })`, or `__type(name: "AOKBModelRecord") { possibleTypes { name fields { name } } }` for model kinds.
2. **Compose:** filters, relations, and field selection in GraphQL; code mode to join, page, and shape.
3. **Check against the source and against AO:** open two or three authored files behind a positive result. For a count or an absence claim, compare AO's population for the same quantity and report both when they differ, with the likely reason (archived files, superseded claims, product scope, legacy kinds).
4. **State coverage:** coverage status, nested list bounds, unresolved references, scope, untyped files left out, freshness.
5. **Say what is partial:** when the ontology does not model a relationship or the data sits in an untyped file, read the file and say the answer was assembled by hand.
