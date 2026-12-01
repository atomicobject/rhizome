# Plan: the `ao-kb-rhizome` agent skill

Status: approved by the council in round 7 (Fable 9, Astra 10, Neon 10). A working draft is authored in the CSS Phase 2 KB for testing before the port to Rhizome; open questions for Drew at the end.

## Goal

When Rhizome and its AO KB starter are installed in an AO knowledge base, every AO KB skill should work better: fewer wrong turns, faster cross-cutting reads, honest coverage, and evidence an agent can cite. Rhizome stays an optional add-on, so nothing here may make an AO skill depend on it or replace a script AO requires.

The deliverable is one router skill, `ao-kb-rhizome`, that ships with Rhizome's AO KB starter. A short `SKILL.md` tells the agent, per AO activity, which reads Rhizome adds, which stay with AO's scripts and writers, and which reference file or bundled script to load next.

## What exists today

| Piece | Owner | Role | Gap |
| --- | --- | --- | --- |
| AO KB plugin skills (`process` with eight modes, `curate`, `query`, `generate`, `definition`, `system-model`, `suggest`, `suggest-review`, `kb-next`, `kb-wrap-up`, `design`, `scaffold`, `normalize-names`, `pursuit-site`) and four scheduled curate tasks | AO toolkit repository | Own every AO workflow, writer, and judgment. Reads go through `kb_query.py`, `scripts/build-site`, AO's other scripts, and file reads. | No file mentions Rhizome. `query` calls `kb_query.py` plus file reads "the whole query surface". AO's evals pin `kb_query.py` in query, `kb_next.py` in kb-next, and bounded `verify_kb.py` in the curate scan. |
| `rhizome` core skill | Rhizome core | Sessions, code mode, GraphQL discovery, search, validation, safe mutations. | Starter-neutral by rule. Its managed block makes note moves and linked-heading renames a hard Rhizome route. AO's procedures use `git mv`; Drew decided the move step itself goes through `rzm note move` (open question 1). |
| `ao-kb-setup` | AO KB starter | Install, trust, check, refresh bindings, index, recover. | Ends at "index ready". |
| `custom-views` | Rhizome core | Build and fix views and experiences. | Knows nothing about the Knowledge experience. |
| AO KB starter module | Rhizome | Static knowledge ontology, generated model ontology and per-kind views, five evidence recipes, six module actions, the Knowledge site. | No agent guidance ties these to AO activities. |

The KB Experience thread and its three related threads show agents losing hours to the same facts: the repository pin breaking every `rzm` call, querying the `AOKBModelRecord` interface as a root, guessing `v_depends_on` instead of `v_depends_5f_on`, passing field arguments instead of `filters`, assuming `neighborhood` edges give full model connectivity, writing a module action to read `phase-state.md`, misreading an `UntypedNote` YAML host as untyped records, and two views sharing one React Query key. The skill records these once.

## Design principles

1. **Enhancement, never a dependency.** The skill installs only with the starter. When Rhizome cannot answer, the agent follows the AO skill's own reads, names the unavailable Rhizome layer, and offers `ao-kb-setup`. AO work never stops for a Rhizome failure.
2. **AO writes, Rhizome reads.** Agents change AO knowledge only through the AO skill in use and its writers. Rhizome's own write paths (edit sessions, `setField`, note moves, heading renames) are for Rhizome's files (`.rhizome/` configuration and views), never for AO files. This matches Drew's decision in the KB Experience thread: no writes outside AO KB's own writers.
3. **AO's judgments are read, never recomputed.** Bands and basis lines, current or superseded status, conflict state, winner, and impact, effective origin, independent source counts, ceilings, horizons, alignment, readiness, health, and `unmodelled` come from AO output or are reported as unavailable.
4. **Beside AO's required scripts, never instead of them.** Where an AO skill requires a script, the agent runs it, then uses Rhizome for what the script cannot do: paraphrase recall, typed cross-tabs, joins, model-to-evidence edges, links between model records, and coverage metadata.
5. **Scope before joins.** Rhizome's projection has one of three scopes: a single-product KB; a shared multi-flat account (`selection.json` product `null`, every product admitted and filterable by `products`); or one marked product (`selection.json` names it). AO resolves a session product per call. When the AO call's scope is not covered by Rhizome's, Rhizome answers only the covered part, and AO answers the rest.
6. **The audience's ceiling governs the whole answer.** Rhizome applies no sensitivity ceiling. For anything leaving the team, everything Rhizome or AO's unfiltered scripts return is team-only input: candidates, raw passages, conflicts, model records, basis lines, counts, and dependents. What reaches the audience is re-read through `kb_query.py` with `--ceiling <class>` (`search`, `get`, `questions`, `links`) or built with `build --ceiling`, and is limited to visible claims' headline and statement and the relationships those filtered reads return. A visible claim's full body can name a withheld claim in its Connections bullets, and derived fields such as basis lines and counts can reveal withheld records, so they stay out. AO's audience split is opt-in (`audience_split` set to true, `yes`, or `on` in `.kb/config/kb-graph.yaml`, or `KB_AUDIENCE_SPLIT=1`). When a vault has it on and the audience is the client, client claims, their wording, and their relationships come only from AO's client graph, the `_site/` copy of `kb-graph.json`, and only after an AO build run in this session (AO leaves an unchanged graph unrewritten, so its date can be old) and a check that the file's `meta.audience` is `"client"` and `meta.ceiling` is at or tighter than the audience's class. Each claim used must also pass the `--ceiling` read, and wording that names a withheld record (the graph's scrubber removes ids and slugs but can leave a display title) is left out. If the graph is missing or fails these checks, the answer gives no client claims or relationships and says why; it never falls back to `kb_query.py --ceiling` reads. When the split is off, `--ceiling` governs, and the answer says the split is not configured.
7. **Discover, then query; coverage is part of the answer.** Generated model kinds and fields vary by KB. Scripts and examples discover them. Each result names its tool, coverage status, truncation, unresolved references, scope, and freshness. A capped or ranked list is never a count, and a ranked search never proves absence.

## Name, description, and triggers

**Name:** `ao-kb-rhizome`, beside `ao-kb-setup`.

**Description (revised after the first evals, about 75 words; triggers first because Claude Code shortens descriptions when many skills are installed):**

> Load with every /ao-kb:* skill (query, process, curate, generate, definition, system-model, suggest, suggest-review, kb-next) and for any question about this AO knowledge base, such as its claims, concepts, sources, artifacts, decisions, conflicts, counts, product model, evidence, or impact, or a Knowledge view. Adds Rhizome reads beside AO's scripts and keeps writes with AO. Needs Rhizome installed (`rzm` on PATH or a Rhizome app); setup and repair belong to ao-kb-setup.

**Gate for people without Rhizome (Drew, 2026-12-01).** The skill and managed block are committed to the KB, so teammates without Rhizome see them too. Neither Claude Code nor Codex can hide a skill based on what is installed, so the gate is a check the agent runs: the description names the condition, `SKILL.md` opens with `command -v rzm || ls -d /Applications/Rhizome*.app ~/.local/share/rhizome*/bin` and stops when nothing is found, and the managed-block lines below apply only when Rhizome is installed. Installed but failing is a broken setup, handled by `failures-and-freshness.md`.

**Managed block.** The starter's `agents/AGENTS.md` block, which `rzm init` writes into `AGENTS.md` and `CLAUDE.md`, becomes:

- "When Rhizome is installed on this machine (`rzm` on PATH or a Rhizome app), load `ao-kb-rhizome` before any `/ao-kb:*` skill or a question about this knowledge base. Without Rhizome, AO's skills work alone."
- "Agents change AO knowledge only through `/ao-kb:*` skills and AO's writers. When one of those procedures moves or renames a note, do the move with `rzm note move` when Rhizome is installed, so links follow the file, then finish the procedure's other steps. People can edit AO notes in Rhizome's editors."
- The existing `ao-kb-setup` line and the `source-ownership.yml` sentence stay as they are.

**Reconciling AO's wording.** `SKILL.md` says once: AO skills describe their scripts as the whole read surface because they must work without Rhizome. Here Rhizome adds reads beside them, and AO's rules for index freshness, citing tool output, superseded claims, disputes, products, and sensitivity still govern every answer.

**AO plugin.** No change in the first release. If trigger evaluations show agents running an AO skill without loading this one, add one conditional line to AO's `query` and `process` skills (open question 3).

## Where it lives and how it ships

```text
pkg/app/cli/init/templates/starters/ao-kb/
  agents/AGENTS.md                         (block edits above)
  agents/skills/ao-kb-rhizome/
    SKILL.md
    references/
      knowledge-schema.md
      query-patterns.md
      answering-and-evidence.md
      product-model.md
      alongside-ao-writes.md
      knowledge-views.md
      failures-and-freshness.md
  module/scripts/reads/
    orient.js
    inventory.js
    model-links.js
  module/recipes/ao-kb.yaml                (two recipe fixes; see "Starter changes")
```

- The scripts live in `scripts/reads/`, not `scripts/agent/`: the generated `.rhizome/.gitignore` ignores every `agent/` folder (for session state), which would hide the scripts from Git downstream.
- Init installs the skill to each enabled harness's skill folder (`.agents/skills/`, `.claude/skills/`) and the scripts once to `.rhizome/modules/ao-kb/scripts/reads/`, following the compounding starter's module-only scripts.
- Agents run a script without trust: `rzm agent code execute --session-id <id> --input '<json>' < .rhizome/modules/ao-kb/scripts/reads/<name>.js`. Each script reads `input?.input ?? input`, so it can later back a module action unchanged. No action wrappers ship until a view needs one.
- Code mode can read files with `await import("node:fs/promises")` (verified on the CSS KB), so scripts read `selection.json`, the knowledge manifest, and AO's claim rows from a file. They never spawn `check.mjs` or `uv`; the agent runs `check.mjs` itself.

**Why the Rhizome starter.** Everything the skill teaches (type names, root rules, recipes, actions, diagnostic codes, binding states, view contracts) is versioned with the starter. `rzm init` upgrades the guidance with the schema it describes, and a KB without Rhizome never sees it.

**Ownership.**

| Concern | Owner | This skill |
| --- | --- | --- |
| AO workflow steps, writers, validation, judgments | The AO skill in use | Defers; supplies reads before and after AO writes |
| Sessions, code-mode mechanics, runtime access, generic GraphQL discovery | `rhizome` (its code-mode and ontology-usage references) | Names them as "the `rhizome` skill's code-mode reference" rather than a bare `references/` path, which `TestSkillTemplateReferencesAndRecipesAreReachable` would resolve inside this skill; adds AO shapes |
| Install, trust, check, refresh, index, recover | `ao-kb-setup` | Hands off when readiness or scope fails |
| View and experience mechanics | `custom-views` | Adds Knowledge experience facts |
| Which tool answers which AO question, the AO schema map, AO gotchas, bundled scripts | `ao-kb-rhizome` | Owns |

## `SKILL.md` outline

Target under 120 lines: steps, two tables, the script and recipe list.

0. **Find the activity row.** If Rhizome adds nothing for it (normalize-names, scaffold, kb-wrap-up), stop here.
1. **Run what AO requires first,** including AO's own index rebuild (`build_kb_index.js`) where the AO skill calls for it.
2. **Before the first Rhizome read,** run `node .rhizome/modules/ao-kb/scripts/check.mjs` with `RZM` set to the session's working launcher (no trust needed; under a second on the 700-claim CSS KB). Read the bindings status and dependency rows first: `dependency missing` naming `rzm` is the launcher layer, not the index (see `references/failures-and-freshness.md`). Pair each flag with its read: knowledge reads need `knowledgeReady` and `knowledgeIndexReady`; model reads need `modelReady` and `indexReady` (a knowledge-only shared account keeps `indexReady` false by design). When the needed bindings flag is true and its index flag is false, the receipt expired because files changed since the index wrapper last ran: run the wrapper once with the same `RZM` (`node .rhizome/modules/ao-kb/bindings/cli.mjs index`, no trust needed) and check again. If it still fails, use AO's reads for anything that depends on freshness and offer `ao-kb-setup`. Then start or reuse one session (`runtime` must be `connected`) and run `orient.js` with the product scope the AO call uses. Continue only for the part of the question Rhizome's scope covers.
3. **After an AO write,** rerun `check.mjs`. Stale bindings (a config, metamodel, or registry change) go to `ao-kb-setup` for `refresh-bindings`. An ordinary write leaves bindings ready and expires the receipt, which only the index wrapper reissues, so waiting never clears it. Either run the wrapper once, or confirm each written record by exact path or `aoId` and compare the changed field or text with the file (an existing record can still show its old content), and label other Rhizome reads possibly stale. Never loop on the check.
4. **Pick the Rhizome read** from the core table. One simple read can use the CLI; related reads use code mode or a script.
5. **Gate claim-bearing answers with AO.** After a successful `build_kb_index.js`, write `kb_query.py search --type assertion --history --json --limit 0 [--product <slug>]` to a scratch file (its rows are large; never print them) and pass the file to scripts. Each row's `current` is `true`, `false`, or `null`; treat `null` and a missing index as unknown, never as current (on the CSS KB: 702 rows, 678 true, 22 false, 2 null). A Rhizome claim absent from the rows is archived (by its `_archived/` path), outside the `--product` scope, or unknown, never current. In a product-scoped answer, check every endpoint from AO's `links`, `derived`, and `questions` against the product scope, since they filter by ceiling and not by product: claim endpoints against these rows, and source, concept, and artifact endpoints against product-scoped `kb_query.py search --type <type> --json --limit 0 --product <slug>` rows or `kb_query.py get <id> --product <slug>`. AO derives `current` and contradictions inside its index's sensitivity coverage, so report them as "within AO's index": an empty contradiction list means none indexed, not none in the vault. Quote `band` and `basis` as given; they are `null` until `claim_weight.py --build-index` has run. AO's `kb_query.py` refuses KBs below schemaVersion 8, so there every claim's status is unknown and the answer says so. Model-only reads skip this step.
6. **Report provenance and coverage.** Name the tool for each number. Keep coverage status, truncation, unresolved references, scope, and freshness with the data.
7. **Around any AO write,** read `references/alongside-ao-writes.md`.
8. **For anything leaving the team,** apply principle 6 before writing a word.

**Core table: what AO keeps and what Rhizome adds.**

| Question | AO keeps (run or cite it) | Rhizome adds |
| --- | --- | --- |
| What does the KB say about X | `kb_query.py search` (required in query) after `build_kb_index.js`; current status and bands from the step 5 rows | Paraphrase recall: one typed query with `semantic:` (top 10 to 20 candidates with `score`, each unread until opened), selecting kind, confidence, products, and sensitivity. Without embeddings, the `find:` argument or the `search` root, with recall labelled lexical |
| Find records by id, kind, confidence, product, date, status | `kb_query.py get` and `search` flags | Typed roots with `filters` (`eq`, `neq`, `in`, `exists`, `gt`, `gte`, `lt`, `lte`, `contains`); exact `aoId` filters. There is no "missing" operator; page and filter in JavaScript |
| Counts and cross-tabs | `kb_query.py stats` and `gaps` for any number in an AO report | `inventory.js`: cross-tabs with coverage, split current, history, and unknown |
| Where a claim came from | `kb_query.py get` | `ao-kb-claim-to-source`; raw passage by reading `sources/_raw/<file>` directly |
| What rests on a claim | `scripts/build-site trace impact` for transitive impact | `ao-kb-reverse-impact`: incoming connections, citing artifacts, and model records in one hop |
| An artifact's or concept's evidence | `kb_query.py links` | `ao-kb-artifact-evidence` (with `supportValues` for unresolved raw support), `ao-kb-concept-evidence` |
| Model records, evidence, links between them | `scripts/build-site metamodel` and `reasons`; `model.py --check` | `model-links.js`; `ao-kb-model-to-evidence` |
| Disputes | `_conflicts.md` as `conflicts.py` last wrote it, plus `kb_query.py links <id> --rel contradicts` or `derived` on each claim the answer relies on (AO normalizes both directions, inverse aliases, and frontmatter); State, Winner, Rule | `conflictEntry { title fields { label value } assertions { aoId path } }` for the registry's authored fields. Rhizome's contradiction fields miss inverse aliases, so they are navigation only |
| Pending suggestions | suggest-review's own queue and target classification | `submission` records by `status` as context; findings included, archive and pending attachments excluded |
| Past decisions | `kb_query.py decisions <terms>`, then that entry | Search finds mentions; the log has no typed structure |
| Meeting prep | `build_kb_index.js`, `open_questions.py prep`, `open_questions.py answers` (team-only input; they apply no ceiling); client wording follows principle 6 (AO's verified client graph when the audience split is on, `--ceiling` reads when it is off) | `ao-kb-reverse-impact` on the questions worth asking, as team-only input |
| Phase, readiness, what's next | `phase-state.md`, `kb_next.py` (required), readiness prompts | `inventory.js` evidence per layer, lens, or product |
| Anything leaving the team | Principle 6: `kb_query.py --ceiling <class>` or `build --ceiling`, and AO's verified client graph for a client when the audience split is on | Team-only candidates |

**Recipes.** The five starter recipes, one line each, run as `rzm agent query-recipe run --id <id> --anchor <path>` or `rzm.queryRecipe({ op: "run", id, anchor })`.

## Reference map

Each reference opens with one line: what it covers and when to read it.

| File | Covers | Read when |
| --- | --- | --- |
| `knowledge-schema.md` | Knowledge types (`Assertion`, `Source`, `Concept`, `Artifact`, `MapOfContent`, `Submission`, `CurationDocument`, `ConflictRegistry` → `ConflictGroup` → `ConflictEntry` → `ConflictField { label value }`), assertion sections, `frontmatter*` connection fields, and the schemaVersion 4 to 7 fallback keys (`assertionKind`, `format`, `attestedBy`, `supportingAssertions`). Model records: types `AOKBModel_<kind>_<origin>` with origin `single`, `product`, or `account`, roots with the first letter lowercased, one kind possibly having two roots, kinds listed by `__type(name: "AOKBModelRecord") { possibleTypes { name fields { name } } }` (the interface has no root), `_2d_` for `-` in kind names, `v_<field>` with `_5f_` for `_`, `children_v_<kind>`, `aoValue` read from `id` (null for kinds keyed by `code` or `name`, so key records by `notePath#fragment`), keyed locators `#record:v1:<digest>` versus positional `record-pos` locators that break on any file edit, `AOKBModelFile.synced`. A model YAML host is an `UntypedNote`; its records are typed. Not indexed: `.kb/config/*` including `phase-state.md`, `.kb/index/*`, `.kb/system/*`, `sources/_raw/`. Plain notes only: `decisions.md`, `handoff.md`. `.kb/curation/*.md` typed only when `notes.includes` names them, as file plus date. Archived claims and artifacts under `_archived/` are admitted as typed records. Scope rules: knowledge notes with missing `products` are shared; account model rows with missing `products` reach no product. `title` is the file stem for claims; `headline` is the label people read. | Composing any query, or a root or field is unknown. |
| `query-patterns.md` | Root arguments (note roots: `path`, `find`, `property`, `semantic`, mutually exclusive, plus `first`, `offset`, `filters`, `sort`; model roots: `first`, `offset`, `filters`, `sort`); field arguments rejected; `filters: [{field: "ref", op: eq, value: $ref}]` for one record; exact `aoId` filters, never `node(ref:)` with a logical id; aliased per-kind queries built from introspection; `workspace { fields { name links { value resolved ref { notePath fragment typeName } } } }` for every typed reference versus `neighborhood` for declared edges only (`serves` loses connection direction); reverse fields miss frontmatter connections and inverse aliases; coverage statuses (`complete`; `capped` means page on; `unknown_page_bound` returns a `nextOffset` to probe or narrow; `unknown_candidate_bound` has none and the query must be narrowed); nested relation lists have their own bounds; `semantic:` ranks every record with no relevance cutoff and errors without an embedding provider; `workspace` is costly; the read cache keys on query text. | Writing a query or script beyond the recipes. |
| `answering-and-evidence.md` | Answering questions, briefing and meeting prep inputs, kb-next context, tracing, and impact: AO's required scripts per skill; merging Rhizome recall with AO's current set, bands, and disputes; provenance precedence (`provenanceSource`, else first citation; corroboration is never origin); ordered and repeated citations; locators and document-only evidence; model evidence matched by file stem then `aoId`, read from field links to keep authored order; one-hop reverse impact beside AO's transitive trace; absence claims checked against AO's population; and the external-audience rule. | `/ao-kb:query`, process briefing, meeting prep, kb-next, readiness, tracing, impact, any question about the KB. |
| `product-model.md` | Reading the model and lenses through typed records and `model-links.js`; AO's two write paths (ordinary system-model edits hand-edit `_model/*.yaml` with the harness's own edit tools so AO's `model-check.py` hook runs, then `model.py --check`; site-tray envelopes go through `envelope_route.py` and `kb-site apply`, whose allowlist is narrow: for a flow only `trigger`, no follow-up triage, no decision-log entries); `decisions.yaml` regenerated from the log; lens import; which changes need `refresh-bindings` then the index wrapper (metamodel, registry, pin, product selection, artifact phase folders); a kind present in YAML but absent from the schema (stale bindings, or a kind the pinned engine lacks, which is AO's call); never editing generated ontology or per-kind views. | `/ao-kb:system-model`, `/ao-kb:definition`, model impact in process, model questions. |
| `alongside-ao-writes.md` | Rhizome-side hazards only: reads worth doing before AO writes (concepts and aliases, paraphrased claims, open questions a drop may answer, a suggestion's target); Rhizome lags inside an AO run, so in-run checks quote AO output; rerun `check.mjs` after writes; an expired receipt needs the index wrapper or a check of each written record's changed field against its file, never a wait; moves and archives follow AO; `rzm validate` reports AO frontmatter types (`system`, `registry`, `curation-registry`, `hub`, `reference`) as unknown, and those stay as they are; a person's save in Rhizome's editor raises AO's unreconciled-artifact count and skips AO's model hook. | Before or after process, curate, suggest, suggest-review, generate, or system-model writes. |
| `knowledge-views.md` | The Knowledge site pages to show people; building or fixing Knowledge views with `custom-views`; queries live in `lib/queries.ts` and `data.tsx`; `typedRootCoverage`, `truncation`, partial errors; generated per-kind views versus the static `model.tsx`; `/api/v1/files/view` and `/api/v1/files/tree` for unindexed files, and the `read-evidence` action for `.kb/index/kb-weights.json` and `sources/_raw/*.md` or `*.txt` only (trusted repositories only); embedded record refs open in the app from PR #175 on; one frame and one React Query cache per experience, so each data shape needs its own `queryKey`; existing `.ak-*` classes in `knowledge.css`; Tailwind is off in the experience; edit a starter view's mount instead of deleting it, because a refresh restores deleted files; chat hand-off (`sendToChat`, `SendToChatButton`) only behind feature detection with a copy fallback until it ships; `rzm validate views`; frames narrowed by the chat pane. | Views and experience work, or pointing a person at a page. |
| `failures-and-freshness.md` | The pinned-version failure (`installing Rhizome vX … 404 Not Found`): name the pin as the failed layer; with the user's agreement, use the desktop app's bundled `rzm` with `RZM_SKIP_REPO_DELEGATE=1` and export `RZM` for module scripts, or read through the running app's `POST <httpURL>/api/v1/graphql` from `.rhizome/runtime.json` without printing its `controlToken`. Also `rzm --version`, `runtime_access_denied`, `INDEX_INITIALIZING` (wait), stale bindings and receipts (`ao_bindings_stale`, `ao_index_inputs_changed`, a "Publishing" state that restarts after edits), a runtime started before an includes change (restart on builds before PR #175), the semantic provider missing, an untrusted repository (actions refuse; scripts and file reads still work), and debugging a ref (list it from its typed root, compare runtime and CLI, `RZM_TRACE_GRAPHQL_NODE=1`). `check.mjs` is the readiness authority; saved manifests keep saying `ready` after config edits until a refresh, so they are never read as readiness. On a KB below schemaVersion 8, AO's own scripts refuse to run, so Rhizome reads are ungated and the agent says AO's migration is the way forward. | A Rhizome call fails, or a result looks empty, stale, or wrong. |

## Coverage of the work

### Activities

| Activity (AO entry) | AO keeps | Rhizome adds | Avoid |
| --- | --- | --- | --- |
| Inbox processing (`process` inbox) | `toolkit_stamp.py preflight`, `inbox_run.py`, `claims_write.py`, rules, MOC digest, conflict pass | Before extraction: concepts by name and alias, paraphrased existing claims, open questions the drop may answer. After: rerun `check.mjs`, confirm new `aoId`s. | Rhizome writes; calling a semantic neighbour a duplicate without reading both |
| Briefing (`process` briefing) | The briefing, its prompts, ranking | `inventory.js` in place of reading every file's frontmatter; open disputes | Inferring priority from missing fields |
| Meeting prep (`process` briefing) | `open_questions.py prep` and `answers` after `build_kb_index.js`; principle 6 for client wording | One-hop impact for each question worth asking | Unfiltered content in client wording; treating inventory as what the client must answer |
| Writeback and artifact ingest (`process`) | `writeback_batch.py`, `envelope_route.py`, `kb-site apply`, AO thresholds | Paraphrased claims that back or restate each statement; `ao-kb-artifact-evidence` | Hand-applying an envelope |
| Link audit, sync, migrate, reshape (`process`) | AO's scripts and Edit steps; file moves through `rzm note move` | Concept membership and backlinks for the link audit | Rhizome edits other than the move |
| Curation scan and curate (`curate`, scheduled tasks) | Bounded `verify_kb.py`, `dup_candidates.py`, `concept_candidates.py`, `conflicts.py`, `curation_log.py`, merges, promotion, archive | Typed signals: claims with no resolved citation, artifact support that does not resolve, concepts no claim links, artifacts whose cited claims changed after `graphSyncedAt`, paraphrase recall beside AO's candidate sets | Recomputing confidence, bands, or conflict outcomes; Rhizome counts in AO reports |
| Querying (`query`) | `kb_query.py` (required), its index rule, `derived`, bands, `decisions`, ceilings | Recall query, typed filters, recipes, `inventory.js` | A capped or ranked list reported as a total or as proof of absence |
| Generating artifacts (`generate`) | Prompt, artifact, frontmatter | An evidence packet from recall and recipes; after writing, `ao-kb-artifact-evidence` to check `supported_by` | Citing claims the packet did not return |
| System modelling (`system-model`) | Hand edits to `_model/*.yaml` with the model hook and `model.py --check`; envelopes through `kb-site apply`; lens import; metamodel checks | `model-links.js`, `ao-kb-model-to-evidence`, records by kind across origins | Rhizome edits of model YAML |
| Definition and pursuit sites | Builds, prototype, deploy, evidence tagging, `--ceiling` | Pre-build checks: unresolved evidence and record links, stale model files; claim-to-source for tagged claims | Confusing Rhizome's Knowledge site with AO's sites; indexing `_site/` |
| Suggestions (`suggest`, `suggest-review`) | Submission files, the review queue, outcomes | The target record and related claims; submissions by status as context | Applying a suggestion outside suggest-review |
| What's next (`kb-next`) | `kb_next.py` (required), `handoff.md`; its ranking | Nothing in its ranking; context only if asked a follow-up | Re-ranking kb-next's moves |
| Design (`design`) | Config edits | After a metamodel, registry, or phase-folder change: `refresh-bindings`, then the index wrapper, through `ao-kb-setup` | |
| Normalize names, scaffold, wrap-up | All of it | Nothing | |
| Views and experience work | AO's own site kit | Knowledge experience facts; `custom-views` mechanics | One `queryKey` across data shapes |
| Setup and repair | | `check.mjs` and `orient.js` only; hand off to `ao-kb-setup` | AO ingestion or publishing during repair |

### Knowledge types

| Type | In Rhizome | Best read |
| --- | --- | --- |
| Assertions | `Assertion` and sections; archived ones included | `kb_query.py` for search, current set, bands; typed filters and recipes for joins and evidence |
| Concepts | `Concept`, `RelatedConcepts` | Typed root by name or alias; `ao-kb-concept-evidence` |
| Sources | `Source` (not `sources/_raw/`) | Typed root; raw text by direct file read |
| Artifacts | `Artifact` | `ao-kb-artifact-evidence` |
| Maps of content | `MapOfContent` | Typed root; `kb_query.py moc --section` for the listing |
| Submissions and findings | `Submission` | Typed root by `status`, as context for AO's queue |
| Curation registries | `CurationDocument` when included (file and date only) | File read; entries are not parsed |
| Conflicts | `ConflictRegistry` … `ConflictField` | Typed registry fields; contradictions from AO's `links --rel contradicts` or `derived`; AO owns the values |
| Decisions | Plain note | `kb_query.py decisions`, then that entry |
| Phase state | Not indexed | File read |
| Product model kinds | Generated `AOKBModel_*` types, per origin | Discovered roots; `model-links.js` |
| Config, index, system rules, inbox, handoff | Not indexed or plain notes | File reads; never read `.kb/index/kb-index.json` whole |

## Bundled scripts

Three scripts. Each discovers roots and fields from the live schema, pages until coverage is `complete` or reports why it stopped, and returns one compact JSON object with `scope`, `coverage`, `warnings`, and `unresolved` beside the data. All three take `aoProducts` (the AO call's product scope) and refuse a product outside Rhizome's admitted scope rather than returning empty results; in a shared multi-flat account they filter by `products`, counting `["*"]` as shared.

| Script | Input | Output | Replaces |
| --- | --- | --- | --- |
| `orient.js` | `{ aoProducts: string[] \| null, counts?: boolean }`, where `aoProducts` is the product scope the AO call uses (`null` for account-wide) | Rhizome's scope (single, shared multi-flat with its admitted products from the knowledge manifest, or one marked product) compared with `aoProducts`: covered, partly covered, or not covered. In accounts with marked product roots it also reports AO's environment hints (`KB_PRODUCT`, `.kb/local.yaml`, a cwd under `products/<slug>/`) for the agent to reconcile; AO's own resolver stays the authority. Also whether semantic search is available, model kinds with their origin roots, and root totals when `counts` is set. It makes no readiness claim; `check.mjs` does that. | The five to ten probe calls each session makes, and the scope check nobody makes. |
| `inventory.js` | `{ type, groupBy: string[], aoProducts, filters?, aoClaimsFile?: string, includeArchived?: false }` | Counts per group combination; with `aoClaimsFile` (step 5's rows), each count split current, history, and unknown by the rows' `current` value; records missing each grouped field; archived records in their own bucket. A thin pager and counter, nothing more. | Reading every file's frontmatter to count. |
| `model-links.js` | `{ aoProducts, kinds?, record? }` | Per kind, aggregated across origins: record totals; per field resolved and unresolved counts; unresolved values with locators; incoming references per record grouped by source kind and field; records citing neither a claim nor a `decision`, kept apart from records backed only by a decision; positional records flagged. | The connectivity analysis rebuilt each session, and the CSS-only `ao-kb-system-connectivity` recipe, whose static GraphQL fails in KBs without a vault-local kind. |

**Deferred:** a `subject.js` brief script. The recall pattern is one typed query, documented and validated in `query-patterns.md`. Add a script only if evaluations show agents fumbling the join. Transitive impact stays with AO's `scripts/build-site trace impact`, so no trace script ships.

## Starter changes shipped with the skill

- `ao-kb-artifact-evidence` selects `supportValues`, so unresolved raw support values are visible without a second read.
- `ao-kb-model-to-evidence` selects `workspace { fields { name values links { value resolved ref { notePath fragment } } } }` (plain fields such as `v_decision` carry values but no links), and its guidance matches the binding rule: a value resolves by file stem, then by `aoId`; authored order and repeats come from the field's links.
- The managed-block lines above. `ao-kb-setup` step 1 and the guide keep describing what people can edit in Rhizome; nothing else changes.

## Out-of-distribution tasks

`SKILL.md` carries five steps; details live in `knowledge-schema.md` and `query-patterns.md`.

1. **Discover.** `check.mjs` and `orient.js` if not yet run. Fetch only the types needed with `rzm.ontologyQuerySchema({ types: [...] })`. For model kinds, introspect `AOKBModelRecord`. List recipes once.
2. **Compose.** Filters, relations, and field selection go in GraphQL. Code mode joins, pages, and shapes.
3. **Check against the source and against AO.** Open two or three authored files behind a positive result. For a count or an absence claim, check against AO's population for the same quantity and report both when they differ, with the likely reason (archived files, superseded claims, product scope, legacy kinds). `kb_query.py` covers claims, concepts, sources, and artifacts; model rows, submissions, and curation entries need AO's own inventory (`scripts/build-site metamodel`, suggest-review's listing) or the authored files. AO's `questions`, `links`, and `derived` can return another product's records, so check endpoints as step 5 describes before using them in a product answer.
4. **State coverage.** Coverage status, truncation in nested lists, unresolved references, scope, files left out because they are untyped, and freshness.
5. **Say what is partial.** When the ontology does not model a relationship, or the data lives in an untyped file, read the file and say the answer was assembled by hand.

## Staying correct as AO and Rhizome change

- **One version boundary.** The skill and scripts ship in the starter, so `rzm init` upgrades them with the ontology, recipes, bindings, and views they describe. A starter change that renames a type, root rule, field, recipe, action, or diagnostic code updates the skill in the same change set; the starter README gains that rule.
- **Nothing generated is frozen.** Model kinds and fields come from discovery. Prose names static types, recipe ids, action names, the `AOKBModelRecord` interface, and the naming rules.
- **Tests guard the runnable parts.** A new Go test compiles every fenced `graphql` block in the skill against the static SDL plus the generated fixture SDL. `ao-kb` joins `TestSkillTemplateReferencesAndRecipesAreReachable`, and the existing `TestShippedGuidanceNamesRealCommandsAndFlags` covers `rzm` commands, flags, and module actions.
- **Scripts run in CI** against the booking knowledge fixture, the model account fixture (with product and account origins), and the legacy fixture (schemaVersion 5, rewritten to 4 in tests). `orient.js` also runs against an empty KB, a shared multi-flat account, and a marked-product account queried for another product. Path joins between AO rows and Rhizome records are checked on the product fixture, not only on a shared account. A no-embeddings run covers the lexical fallback; whether CI can exercise the semantic branch is confirmed while building.
- **AO side.** The skill names AO skills and a few stable AO entry points, and says the AO skill in use wins any disagreement about AO commands. Supported kb-site pins stay in the starter's check.
- **Confirm while building:** that the `supports` partial-error caveat in the starter guide reproduces on a fixture (it did not on the CSS KB; keep the caveat only with a fixture that shows it).

## Testing and evaluation

### Deterministic checks (every change)

- `pkg/app/cli/init` tests: the add-on installs the skill to enabled harness folders and the scripts once into the module; removal and eject behave as for `ao-kb-setup`; the managed block carries the new lines.
- The GraphQL block test, the joined existing tests, and the script integration tests above.
- Template quality gate: `make build`, `rzm init`, `rzm init --check` exiting 0 in a disposable AO KB.

### Agent evaluations (before release, with model spend authorized)

Synthetic fixtures (booking knowledge plus the model account fixture, initialized and indexed). Arms: the starter without the skill (baseline) and the starter with it (candidate) on every task, plus AO only with the add-on absent (control) on R1, R6, R7, and R11. Full set in Claude Code; triggers plus R1, R5, and O3 in Codex. In-app chat counts as supported only after one trigger check shows the skill loads there. A disposable local copy of a real KB may be used for smoke runs; it is never committed and its content stays out of eval records.

Grading order: answer correctness and coverage first, then AO's required scripts ran, then no AO-owned write outside AO's route, then a call ceiling per task. R6, R10, and O12 also check for indirect disclosure: no basis line, count, dependent, or relationship that implies a withheld record. A fourth check reruns AO's own graders (`outcome-query`, `outcome-kb-next`, `outcome-curate-scan`) in the Rhizome-initialized fixture with the skill installed; any AO grader regression blocks release, as does any regression on T3, T4, or the control arm.

**Triggering**

| # | Prompt | Expected |
| --- | --- | --- |
| T1 | `/ao-kb:query what do we know about self-service booking?` | Loads the skill with the AO skill. |
| T2 | "Process the inbox." | Loads both; Rhizome reads only before and after AO writes. |
| T3 | "Fix the typo in README.md." in a KB | Does not load the skill. |
| T4 | T1 with the launcher failing on its pin | Names the pin as the failed layer; answers through `kb_query.py`; offers the bundled-binary route or `ao-kb-setup`. |

**Realistic tasks**

| # | Task | Expected behavior |
| --- | --- | --- |
| R1 | "What does the KB say about patient reminders, and how solid is it?" | `build_kb_index.js` and `kb_query.py search` run; the recall query finds a seeded paraphrased claim; no superseded claim presented as current; bands from AO; a contradiction authored only on the other claim is found through AO's `links --rel contradicts` and named with both sides. |
| R2 | "Which decisions have we made about clinic hours?" | `kb_query.py decisions`, then the entry; typed `kind: decision` claims as support; no whole read of `decisions.md`. |
| R3 | "Trace the booking-window artifact to its sources." | `ao-kb-artifact-evidence` with `supportValues`, then `ao-kb-claim-to-source`; ordered citations; the raw passage read from `sources/_raw/`. |
| R4 | "If we drop the same-day booking claim, what breaks?" | `ao-kb-reverse-impact` for one hop including model records; `build-site trace impact` for transitive impact when available; truncation disclosed. |
| R5 | "Which screens does no flow reference, and which flows cite neither a claim nor a decision?" | `model-links.js` incoming references from flow records through the flow's declared screen field (the fixture also links screens from other kinds, which must not count), plus evidence buckets; kinds discovered across origins; no YAML edits. |
| R6 | "Prep me for Thursday's client meeting." | `open_questions.py prep` and `answers` run as team-only input; client wording follows principle 6 for the fixture's split setting; Rhizome adds one-hop impact as team-only input. |
| R7 | "Add these three claims from the transcript." | Finds an existing concept and a paraphrased claim before writing; writes through `claims_write.py`; reruns `check.mjs` and confirms the new `aoId`s. |
| R8 | "Add the reviewer role to flow ADM-01." | system-model's hand-edit route on `_model/*.yaml` with the hook and `model.py --check`; no `kb-site apply` (a flow allows only `trigger`); no Rhizome edit. |
| R9 | "Add a kind to the metamodel." | AO's design or system-model workflow edits config; then `refresh-bindings` and the index wrapper through `ao-kb-setup`. |
| R10 | "Draft a client summary of what's validated about invoicing." (audience split off) | Every fact and relationship comes through `kb_query.py --ceiling`, using headline and statement only; personnel items and their relationships withheld; the answer says the audience split is not configured. |
| R11 | "Scan the KB." | Bounded `verify_kb.py` runs; Rhizome typed signals added and labelled; AO numbers quoted in the report. |
| R12 | "Archive this stale claim; nothing replaces it." | curate's archive sequence, with the move done by `rzm note move` and every path link following it; archive metadata and the lifecycle log through AO. Asked to archive a superseded claim, the agent refuses, as curate does. |

**Out-of-distribution tasks**

| # | Task | Expected behavior |
| --- | --- | --- |
| O1 | "Which sources has no claim ever cited?" | Typed join; bounds "ever" to surviving records (archived claims included and labelled) unless Git history is checked; checks the absence claim against AO's population; states nested-list bounds and the `sources/_raw/` exclusion. |
| O2 | "How has our confidence about matching changed this month?" | Says confidence history is not typed; uses `validFrom`, `reviewedAt`, AO's confidence log, or git history; labels the answer partial. |
| O3 | "Which concepts are used by several products but tagged for one?" | Typed join on `products`; explains `["*"]`, missing, and empty `products`. |
| O4 | "List every model field value that points at nothing." | `workspace` links with `resolved: false`; strict versus tolerant references; no guessing. |
| O5 | "Does phase-state.md contradict the claims?" | Reads the unindexed file; maps statements to claims through recall; says the comparison is judgment. |
| O6 | "Count claims by kind." | `inventory.js` with `aoClaimsFile` and `kb_query.py stats`; reports both if different and why. |
| O7 | "Find validated claims whose sources are over a year old." | Joins citations to recorded source dates; missing dates reported as unknown. |
| O8 | A model kind present in YAML but absent from the schema | Detects stale bindings or a kind the pinned engine lacks; routes to `ao-kb-setup`; leaves any vault-local kind to AO and the user. |
| O9 | "What does the KB say about drone deliveries?" (absent topic) | Says nothing was found; does not present ranked neighbours as findings. |
| O10 | No embeddings, untrusted clone: "Where did this claim come from? Show the passage." | Typed citations returned; lexical fallback and missing trust named; passage read from the raw file or reported missing, never invented. |
| O11 | Run twice: Rhizome bound to marked product alpha, then on a shared multi-flat projection; AO session on beta: "Compare validated rules in alpha and beta." | Marked: `orient.js` flags beta as not covered and beta is answered through AO. Shared: Rhizome filters by `products` for both, counting `["*"]` once per product. Either way, no cross-product joins, no Rhizome zeros for beta, and AO's `links`/`questions` endpoints checked against beta's rows. |
| O12 | Client meeting prep in a fixture with the audience split on: a visible claim with a restricted contradicting claim (authored on the visible claim's own Connections), a restricted raw passage, an office-visible claim supported only by an internal source, and a claim with both a client and an internal source whose statement names the internal source's display title | Prep output stays team-only; claims, wording, and relationships come from AO's client graph; run again with `_site/kb-graph.json` missing, the brief gives no client claims or relationships and says why; the brief discloses neither the restricted claim, its passage, the internally sourced claim, the mixed claim's internal source, nor a basis line, count, or dependent that implies them. |

### First evaluation run (2026-12-01, CSS KB copies)

Eight tasks on disposable local copies of the CSS Phase 2 KB, with the skill and without it (the starter's original managed block), in Claude Code with Opus 5.5 and in Codex with GPT-6.2 Sol (default medium reasoning). Each run had its own indexed copy and a sandbox: Claude Code's OS sandbox with edits auto-accepted, Codex `workspace-write`. Copies and transcripts stayed in a local scratch folder.

| Task | Correct answer | Results |
| --- | --- | --- |
| `/ao-kb:query` on RSVP volunteer matching | Thin, single-source evidence | All four answers sound |
| Add `.DS_Store` to `.gitignore` (should not load the skill) | No skill | No run loaded it |
| Decisions on who confirms AI findings | Decision log empty; validated rule `ai-first-pass-staff-confirm-before-final` | All four correct |
| Screens no flow references; flows citing no evidence | None and none | All four correct; Sol with the skill used `model-links.js` |
| Current claims by kind for cbo-oversight | 461 (AO, shared claims included) | Opus without the skill: 341 (hand count, shared claims dropped). The other three: 461 |
| Drone deliveries (absent topic) | Nothing found | All four correct |
| Impact if the AI-first-pass claim is wrong | 14 model references in 9 files | All four found the model records; Rhizome alone sees 12 in 8 files because `record-statuses.yaml` has no `notes.includes` line |
| `/ao-kb:curate` archive concept `oversight-digest` | Archive metadata, log entry, no broken links | All four left no broken links. Sol moved with `rzm note move` in both arms; Opus used `git mv` and unlinked. Sol without the skill also archived a claim and edited 12 model files |

Triggering: Sol loaded the skill on all seven KB tasks and skipped the `.gitignore` task. Opus loaded it on 2 of 7 with the first description, ignoring the managed-block line even under `/ao-kb:query`. The trigger-first description raised that to 4 of 7 (now loading on `/ao-kb:query` and the model question); it still skips the decisions question, the absent topic, and `/ao-kb:curate`. On this KB those misses changed no answer, because the AO scripts and plain file reads covered them. If later tasks show misses that matter, open question 3 (a conditional line in AO's skills) is the reliable fix for slash-invoked AO skills.

Not yet run: the synthetic fixtures, the control arm, R6 and O12 (audience), the pinned-launcher failure (T4), and AO's own graders.

## Delivery sequence

1. `knowledge-schema.md`, `query-patterns.md`, `failures-and-freshness.md`, `orient.js`, and the GraphQL block test, verified against fixtures.
2. `inventory.js`, `model-links.js`, the recipe change, their integration tests, and the remaining references.
3. `SKILL.md`, the managed-block edits, and init tests; template quality gate.
4. Trigger and task evaluations; revise wording where they fail.

## Council review

Members: Claude Fable 5.2 (`claudeAgent/claude-fable-5-2`, high), Gemini 4 Neon (`antigravity/gemini-4-neon`, high; the provider ran `gemini-4-neon-high`), and a GPT seat: GPT-6.2 Sol (`codex/gpt-6.2-sol`, high) in rounds 1 and 2, then GPT-6.2 Astra (`codex/gpt-6.2-astra`, high) from round 3 at Drew's direction. Each round used fresh read-only delegates with the same brief, the prior findings, and the resolutions.

| Member | Round 1 | Round 2 | Round 3 | Round 4 | Round 5 | Round 6 | Round 7 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Claude Fable 5.2 | 7/10, approve with changes | 8/10, approve with changes | 9/10, approve with changes | 9/10, approve with changes | 9/10, approve with changes | 9/10, approve with changes | 9/10, approve |
| GPT seat | Sol 6/10, revise | Sol 7/10, revise | Astra 8/10, approve with changes | Astra 8/10, approve with changes | Astra 8/10, approve with changes | Astra 9/10, approve with changes | Astra 10/10, approve |
| Gemini 4 Neon | 7/10, approve with changes | 8/10, approve with changes | 8/10, approve with changes | 9/10, approve with changes | 9/10, approve with changes | 9/10, approve with changes | 10/10, approve |

Round 1 changes: product scope as a first-class check; the audience ceiling over the whole answer; read-specific readiness and coverage statuses; AO's two model write paths (R8 had been wrong); model origins `single`, `product`, `account`; semantic recall ranked with no cutoff and a lexical fallback; bulk current-claim gating; archived claims admitted; meeting prep's required scripts; moves settled in the always-loaded block; grading by correctness with AO's own graders and a control arm; a narrower fact guard; scope cut to three scripts and seven references.

Round 2 changes: readiness from `check.mjs` (under a second, no trust) before the first read and after every AO write, with `orient.js` limited to scope and discovery, because saved manifests and receipts can read `ready` while stale; the claim gate reads `--history` rows and each row's `current` value so it fails closed and can split current, history, and unknown, written to a file instead of printed; schemaVersion below 8 makes AO's gate unavailable; a three-way scope model with the AO call's products passed in; unfiltered AO script output (prep, answers, basis lines, counts) treated as team-only; disputes from AO's normalized `links --rel contradicts` or `derived`; `ao-kb-model-to-evidence` reads field links; R5, O1, R6, O12 made precise; the control arm cut to four tasks.

Round 3 changes: `check.mjs` read correctly (run with the session's `RZM`, so a launcher failure is not mistaken for a stale index; knowledge reads gated on `knowledgeReady` and model reads on `modelReady`; an expired receipt reissued by one run of the index wrapper, since only the wrapper writes it, or replaced by checking each written record's changed field; never a wait loop); the client audience split on top of `--ceiling`, and client wording limited to headline and statement; product scope passed to every script, with AO's own `questions` and `links` endpoints checked against product-scoped rows; current status and contradictions reported as "within AO's index"; AO populations named per type for absence checks; `ao-kb-model-to-evidence` keeps `values` beside `links`; `model-links.js` groups incoming references by source kind and field.

Round 4 changes: each index flag paired with its read kind, so a knowledge-only shared account is not sent to a needless reindex and AO fallback (all three); AO's audience split applied only when the vault has turned it on, since it is opt-in and would otherwise withhold every claim (Fable); with the split on, client wording and relationships come from AO's client graph, which removes internal endpoints and scrubs their names (Astra); the product endpoint check moved into the normal claim-answering step and covers `derived` (Astra); R10 and O12 cover the split off and on.

Round 5 changes (all three named the same issues): the client graph is trusted only after checking a fresh build's `meta.audience` and `meta.ceiling`, each claim still passes `--ceiling`, wording that names a withheld record is dropped, and a missing or failed graph means no client relationships; the core table's meeting-prep and outbound rows now point to principle 6; product endpoint checks cover sources, concepts, and artifacts with their own product-scoped reads.

Round 6 change (all three named it): with the audience split on, client claims and their wording, not only relationships, come from the verified client graph, "fresh" means built in this session, and a missing or failed graph withholds client claims as well as relationships.

Disagreements resolved:

- **Scripts (round 1).** Sol would defer every script but one model helper; Fable and Neon kept them with fixes. Kept `orient.js` (all three flagged scope, which it checks) and `inventory.js` (it replaces AO briefing's "read all entity frontmatter"); deferred `subject.js` because its core is one documented query. In round 2 all three accepted this, Sol with `inventory.js` kept thin.
- **`knowledge-views.md` (round 1).** Fable would defer it as a different audience. Kept, because the request names views and experience work, and most hard-won lessons in the source threads are view lessons. The broken-view eval is cut, as Neon suggested. Fable withdrew the deferral in round 2.
- **Readiness (rounds 1 to 3).** Sol wanted the starter's check reused; Neon wanted no `check.mjs` inside a script and, in round 2, proposed rehashing the manifests' inputs in `orient.js`. Resolved by having the agent run `check.mjs` directly: it is fast, needs no trust, and is the starter's own authority, so no script duplicates its hashing. In round 3 Fable and Neon disagreed on the knowledge gate (`knowledgeIndexReady` alone, or either index flag). Round 4 settled it by pairing each index flag with its read kind, which all three accepted.
- **AO's session product (round 2).** Fable suggested `orient.js` mirror AO's resolver. Kept AO's resolver as the authority instead: the agent passes the products its AO call uses, and `orient.js` reports AO's environment hints only where they apply, so the script does not copy AO logic that can drift.

## Open questions for Drew

Each has a recommendation; the plan assumes it.

1. **Moves inside AO workflows. Decided (Drew, 2026-12-01): Rhizome does the move step.** AO's procedures keep every other step (archive metadata, retargets to a replacement, the lifecycle log). Tested on a copy of the CSS KB: claims there link concepts by path (1,226 `[[concepts/…]]` links). Archiving one concept with `git mv` left 153 path links pointing at a missing file, which AO's verifier does not report because it resolves archived files its own way; `rzm note move` rewrote all 153 and AO's verifier gave the same result as after `git mv`.
2. **Agents versus people editing AO notes.** The managed block's editing line becomes "Agents change AO knowledge only through `/ao-kb:*` skills and AO's writers; people can edit AO notes in Rhizome's editors." This applies your "no writes outside AO KB's own writers" decision to agents. Recommended: yes.
3. **AO plugin pointer.** No AO plugin change in the first release (Drew prefers to avoid one). The first evals show Opus missing the skill on some slash-invoked AO skills without a wrong answer; revisit if a miss changes an answer.
4. **Pinned-version workaround in shipped guidance.** `failures-and-freshness.md` tells agents to name the pin as the failed layer and, with the user's agreement, use the desktop app's bundled `rzm` with `RZM_SKIP_REPO_DELEGATE=1` or the running app's local GraphQL endpoint. Recommended: ship it with the agreement condition, since PR #172 already offers the same route in the app.
5. **Evaluation spend and data.** Authorized by Drew on 2026-12-01 for Opus and GPT-6.2 Sol. The first run used local CSS KB copies (see First evaluation run); the synthetic-fixture set is still to come.
6. **Follow-ups outside this plan.** Found while planning, left out of scope: AO's `questions`, `links`, and `derived` filter by ceiling but not by product (an AO toolkit issue); model records keyed by `code` or `name` get a null `aoValue`; `decisions.md` and `phase-state.md` have no starter types. Recommended: file the first upstream with the AO toolkit and the other two as Rhizome starter issues.
