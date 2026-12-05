---
name: ao-kb-rhizome
description: Legacy AO KB toolkit companion skill for inspecting compiled `_model/*.yaml` bindings (`AOKBModel_*`), AO `kb_query.py` claim gating, and toolkit-managed `/ao-kb:*` workflows in multi-product or single-product toolkit vaults. For native graph-first modeling, cross-layer inquiry, ingestion, hypotheses, extension, and challenge workflows, use the primary `ao-kb` skill instead; setup and repair belong to `ao-kb-setup`.
---

# AO KB Toolkit Companion (`_model/*.yaml` & `/ao-kb:*`)

> **Primary KB workflow:** Use the `ao-kb` skill for native graph-first modeling (`model/**/*.yaml`), cross-layer `KbClaim` inquiry, parallel transcript ingestion, hypothesis comparison, Tier 1/2 ontology extension, and deterministic + Agent-as-Judge challenge (with or without `rzm`). Load **this** skill only when working beside `atomic-ai-prompt-toolkit/plugins/ao-kb` (`/ao-kb:*` skills, `kb_query.py` band/status gating, or read-only compiled `_model/*.yaml` `AOKBModel_*` bindings).

**First, check that Rhizome is installed:** `command -v rzm || ls -d /Applications/Rhizome*.app ~/.local/share/rhizome*/bin 2>/dev/null`. If that finds nothing, stop reading, use the AO skill alone (or `ao-kb`'s standalone `kb-graph.mjs` for `model/**/*.yaml`), and don't mention Rhizome. If it finds something but Rhizome calls fail, that is a broken setup: see `references/failures-and-freshness.md`.

In a toolkit-managed vault, AO's skills call their own scripts (`kb_query.py`, `scripts/build-site`) while Rhizome adds paraphrase recall, typed filters and cross-tabs, joins, `_model/*.yaml`-to-evidence edges, links between compiled model records, and coverage metadata. AO's rules still govern every toolkit answer: index freshness, citing tool output, superseded claims, named disputes, product prefixes, and sensitivity.

Three rules hold throughout toolkit-managed paths:

- **AO writes legacy paths, Rhizome reads them.** Change AO toolkit Markdown (`assertions/`, `_conflicts.md`) and `_model/*.yaml` only through the `/ao-kb:*` skill in use and its writers (for native `model/**/*.yaml`, use `ao-kb` + `kb-graph.mjs`). The file move is the exception: when an `/ao-kb:*` procedure moves or renames a note, do that one step with `rzm note move` so links follow the file, then finish the procedure's other steps (`alongside-ao-writes.md`).
- **AO's judgments are read, never recomputed.** Bands, basis lines, current or superseded status, conflict state and winner, origin, ceilings, horizons, alignment, readiness, health, and `unmodelled` come from AO output, or the answer says they are unavailable.
- **Beside AO's required scripts.** When an `/ao-kb:*` skill names a script for a step, run it, then add Rhizome reads. `{ao-kb}` below is the AO plugin root, as the AO skill in use names it.

The `rhizome` skill owns sessions, code-mode mechanics, runtime access, and generic GraphQL discovery; read its code-mode reference before your first `rzm agent code execute`.

## Steps

0. **Route first.** If the task is native modeling, inquiry, ingestion, or challenge over `model/**/*.yaml`, switch to `ao-kb`. Continue here only for `/ao-kb:*` companion work or legacy `_model/*.yaml` inspection.
1. **Run what the AO skill requires first,** including its own index rebuild (`build_kb_index.js`) where it calls for one.
2. **Check readiness before the first Rhizome read.** Run `node .rhizome/modules/ao-kb/scripts/check.mjs` with `RZM` set to the launcher that works in this session (no trust needed; under a second). Read `bindings.dependencies` first: `rzm` not ready is the launcher layer, not the index (`references/failures-and-freshness.md`). Knowledge reads need `knowledgeReady` and `knowledgeIndexReady`; legacy `_model/*.yaml` reads need `modelReady` and `indexReady`. When the needed bindings flag is true and its index flag false, run `node .rhizome/modules/ao-kb/bindings/cli.mjs index` once with the same `RZM`, then check again. Still false: use AO's reads for anything that depends on freshness, and offer `ao-kb-setup`.
3. **Check scope.** Start or reuse one `rzm agent` session and run `orient.js` with the product scope the AO call uses. Rhizome answers only the part its scope covers; AO answers the rest.
4. **Pick the Rhizome read** from the core table. One simple read can use the CLI; related reads use code mode or a script.
5. **Gate claim-bearing answers with AO.** After a successful `build_kb_index.js`, write `python3 {ao-kb}/skills/query/kb_query.py --kb . search --type assertion --history --json --limit 0 [--product <slug>]` to a scratch file; pass the path to scripts instead of printing it. Each row's `current` is `true`, `false`, or `null`; `null` and a missing index mean unknown. Quote `band` and `basis` as given; they are `null` until `claim_weight.py --build-index` has run. Model-only reads skip this step (`references/answering-and-evidence.md`).
6. **Report provenance and coverage.** Name the tool behind each number. Keep coverage status, truncation, unresolved references, scope, and freshness with the data.
7. **After an AO write,** rerun `check.mjs` and follow `references/alongside-ao-writes.md`.
8. **For anything leaving the team,** apply the audience rule in `references/answering-and-evidence.md` before writing a word.

## Legacy Toolkit Read Table

| Question | AO keeps (run or cite it) | Rhizome adds |
| --- | --- | --- |
| What does the toolkit KB say about X | `kb_query.py search` (required in query); status and bands from step 5 | Typed query with `semantic:` (top 10–20 candidates) or `text:` with `filters`, labelled lexical |
| Find toolkit records by id, kind, product, date, status | `kb_query.py get`, `search` flags | Typed roots with `filters`; exact `aoId` filters (`references/query-patterns.md`) |
| Counts and cross-tabs | `kb_query.py stats`, `gaps` | `inventory.js` |
| Where a legacy Assertion came from | `kb_query.py get` | `ao-kb-claim-to-source`; raw passage in `sources/_raw/<file>` |
| What rests on a legacy Assertion | `scripts/build-site trace impact` (transitive) | `ao-kb-reverse-impact` (one hop: connections, artifacts, `_model/` records) |
| An artifact's or concept's evidence | `kb_query.py links` | `ao-kb-artifact-evidence`, `ao-kb-concept-evidence` |
| Legacy `_model/*.yaml` records and links | `scripts/build-site metamodel`, `reasons`; `model.py --check` | `model-links.js`, `ao-kb-model-to-evidence` |
| Disputes in `_conflicts.md` | `_conflicts.md` as `conflicts.py` last wrote it | `conflictEntry { title fields { label value } assertions { aoId path } }` (navigation only) |
| Pending suggestions | suggest-review's queue | `submission` records by `status` as context |

Recipes run as `rzm agent query-recipe run --id <id> --anchor <path>`, or `rzm.queryRecipe({ op: "run", id, anchor })` in code mode.

## Activities

| Activity | Read |
| --- | --- |
| Query, briefing, meeting prep, readiness evidence, tracing, impact, client wording | `references/answering-and-evidence.md` |
| Inbox, curate, suggest, suggest-review, generate, writeback, link audit | `references/alongside-ao-writes.md` |
| Legacy `_model/*.yaml`, lenses, definition/pursuit site checks, metamodel changes | `references/product-model.md` |
| Knowledge views and the experience | `references/knowledge-views.md` |
| Any legacy query beyond the recipes | `references/knowledge-schema.md`, then `references/query-patterns.md` |
| A Rhizome call fails, or a result looks empty, stale, or wrong | `references/failures-and-freshness.md` |

## Legacy Scripts

Run each from the KB root without trust: `rzm agent code execute --session-id <id> --input '<json>' < .rhizome/modules/ao-kb/scripts/reads/<name>.js`. Each takes `aoProducts` (`null` for account-wide), refuses an uncovered product, and returns coverage beside its data.

- `orient.js` `{ aoProducts, counts? }`: Rhizome's scope against the AO call's, semantic search availability, model kinds, and root totals with `counts`.
- `inventory.js` `{ type, groupBy, aoProducts, filters?, aoClaimsFile?, includeArchived? }`: counts of one concrete type split current, history, and unknown when given step 5's file.
- `model-links.js` `{ aoProducts, kinds?, record?, limit? }`: per legacy `_model/*.yaml` kind, resolved/unresolved/out-of-scope references, orphan records, and ungrounded rows (pass `--timeout 3m`).
