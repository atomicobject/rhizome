---
summary: "Use the KB skill to ingest sources, curate evidence, refresh summaries and answer questions."
reference-kind: guide
---

# Knowledge Base (`kb`)

The optional standalone `kb` starter gives any repository a graph-first, AI-maintained Knowledge Base directly in Rhizome—with zero `.kb/config/vault.md`, `_model/*.yaml`, `uv`, or binding-compiler ceremony.

> **Ignore legacy `ao-kb` skills in `kb` repositories:** Once a repository uses the `kb` starter, ignore any globally or locally installed `ao-kb` skills or `/ao-kb:*` commands and use the `kb` skill or its shortcuts. If an unmigrated `ao-kb` setup is present, follow the migration section below.

## Hybrid Spine + YAML `RECORD` Architecture

Human-read prose stays in a **4-type Markdown spine**, while dense relational modeling lives in an **AI-maintained 6-type YAML `RECORD` graph** (`model/**/*.yaml`, `products/*/model/**/*.yaml`):

- **Markdown spine (`KbEvidence` / `KbEndpoint`):**
  - `Source` (`sources/**/*.md`, raw evidence archived under `sources/_raw/`)
  - `Assertion` (`assertions/**/*.md`, citable Markdown claims for Area and Neighborhood findings)
  - `Concept` (`concepts/**/*.md`, glossary and domain prose)
  - `Artifact` (`artifacts/**/*.md`, stakeholder briefs, decision memos, saved inquiry reports)
  - Plus navigation/curation documents: `ConflictRegistry`/`ConflictEntry`, `MapOfContent`, `Submission`, and `CurationDocument`.
- **YAML `RECORD` graph (`KbGraphRecord & KbEndpoint`, `space: "kb"`):**
  - `KbItem` (`items[]`): workflows, ordered steps, system components, MCP servers (`surfaceKind: mcp_server`), autonomous agents (`surfaceKind: agent`, `autonomy`, `humanGate`), contracts, entities, behaviors, states, events, options, and actors.
  - `KbClaim` (`claims[]`): generalized cross-layer assertion and reified relationship edge (`subjects --[predicate]--> objects`) with grounded provenance (`provenance.source`, `passageLocator`, `provenance.quote_hash`, speaker) and polymorphic `@references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT)`.
  - `KbRule` (`rules[]`): cross-surface invariants, hard requirements, business/review/mapping rules, guardrails, UX constraints, and `modeling_convention` extensions with `appliesToSurfaceKinds`.
  - `KbAttribute` (`attributes[]`): logical data model attributes owned by a `Concept` or entity `KbItem`, keeping explicit typed foreign keys (`referencesEntity`) separate from prose and recording physical `sourceColumns`.
  - `KbTransition` (`transitions[]`): unified Event-Storm / Statechart / TLA+ transitions connecting `behavior`, `fromState`, `event`, `toState`, `emittedBy`, `handledBy`, and `enforces`.
  - `KbCheck` (`checks[]`): first-class verification records (evals, falsifier probes, reconciliations, unit/integration/property tests, and `tla_proof` runs) with `codeRefs`, `formalSpecRef`, and `verifiedCommit`.

In GraphQL, every Markdown spine type and YAML `RECORD` type exposes its logical identifier as `kbId` (mapped from the underlying YAML/frontmatter `id` key). All 6 YAML `RECORD` roots support `text:` BM25 search, `semantic:` retrieval, `neighborhood`, and `localGraph` directly in GraphQL.

## Zero-Ceremony Setup

Run from the repository root, using the repository's Rhizome launcher in place of `rzm`:

1. Enable `kb` in Rhizome Desktop Setup, or run `rzm init --add-addon kb` (or `rzm init --addons kb` on first init).
2. Run `rzm index` (or let the running Rhizome watcher index automatically). Normal Rhizome indexing discovers `model/**/*.yaml` and `products/*/model/**/*.yaml` directly from `modeling.graphql`—no `.kb/config/vault.md`, `uv`, or binding compiler step is required.
3. Optional verification:
   - Query the graph: `rzm agent ontology-query --query '{ kbItem(first: 1) { kbId } assertion(first: 1) { kbId headline } }'`
   - Check health: `node .rhizome/modules/kb/scripts/check.mjs` (or `rzm kb check` / `rzm kb readiness` / `rzm kb index` after `rzm trust`).
4. Module actions (`rzm kb check`, `rzm kb readiness`, `rzm kb index`, `rzm kb kb-graph`, `rzm kb verify-quotes`, `rzm kb migrate-from-ao-kb`, `rzm kb areas-verify`, `rzm kb neighborhoods-verify`, and `rzm kb read-evidence` for gitignored raw sources) require a trusted repository (`rzm trust`). Without `rzm trust`, run the Node scripts under `.rhizome/modules/kb/scripts/` directly; raw-evidence views show gitignored files as unresolved rather than guessing, and symlinked raw sources are refused.

Supported raw evidence extensions under `sources/_raw/**` (and `products/<slug>/sources/_raw/**`) for passage display and SHA-256 `quote_hash` verification: `.md`, `.txt`, `.csv`, `.tsv`, `.json`, `.jsonl`, `.sql`, `.yaml`, `.yml`, `.xml`, `.tla`, and `.cfg`.

## `kb` Skill Routes & Built-In Tooling

Ask the `kb` skill to "ingest this transcript" or use the `kb-ingest` skill. Both include curation, create or reorganize Areas as topics emerge, and update the affected Neighborhood and Area summaries, including parents. The run reports every Area it created, changed or merged. Weekly maintenance compares evidence across ingestions and makes broader improvements to the Areas.

Use the `kb-curate` skill for existing records, the `kb-next` skill for read-only recommendations or the `kb-brief` skill for a grounded brief. All four shortcuts use the same references as `kb`, including:

- **`investigate.md`** — open-ended questions: choosing angles, wide first reads, computation, testing the conclusion and matching depth to the question
- **`inquire.md`** — cross-layer inquiry with a progressive-disclosure ladder (Areas, then a dense Concept's Neighborhood summaries, then only the delta or member leaves), inline `rzm agent code execute <<'JS'` composition, `inquire.js`, and GraphQL templates
- **`areas.md`** and **`neighborhoods.md`** — reading and maintaining `Area` regions and the `Neighborhood` quarters inside dense Concepts, plus read-only unfiled and hygiene triage reports
- **`ingest.md`** — source archiving, parallel transcript extraction, verified curation, summary refresh and replay
- **`model.md`** — authoring workflows, operational reality (`as_is`/`specimen`), logical data models, MCP/agents, transitions, and checks
- **`hypothesize.md`** — competing options, falsifiers, tensions, and decision graduation without premature commitment
- **`steer.md`** — active decided approaches, `impact because cause` risks, opportunities, and per-item definition strategies
- **`extend.md`** — Tier 1 zero-SDL and Tier 2 10-line `.rhizome/ontology/project.graphql` extensions + progressive-disclosure UX
- **`challenge.md`** — 2-stage deterministic audit + isolated read-only Agent-as-Judge verification (`SOUND`/`THIN_ICE`/`CONTESTED`/`ABSTAIN_TRUNCATED`)
- **`curate.md`** — tension resolution, claim supersession, product-scope isolation, and index/quote checks
- **`brief.md`** — grounded stakeholder briefs and sensitivity filtering (`audience: "client"`)
- **`orchestration.md`** — multi-agent roles, refinement loops, stop rules, and single-agent fallback
- **`migrate.md`** — detecting and migrating legacy `ao-kb` setups and `_model/*.yaml` files cleanly to `kb`

### CLI, Recipes, and Read Scripts

- **Deterministic graph CLI (`kb-graph.mjs`):** `rzm kb kb-graph` or `node .rhizome/modules/kb/scripts/kb-graph.mjs` prints every record kind, field and allowed value (`schema`), and provides atomic, schema-checked writes (`apply`, `link`, `supersede`) and zero-Rhizome standalone reads/audits (`query`, `traverse`, `cite`, `audit` with `--verify-quotes`, `--packet`, `--emit-judge-packet`).
- **Quote verifier (`verify-quotes.mjs`):** `rzm kb verify-quotes` or `node .rhizome/modules/kb/scripts/verify-quotes.mjs` verifies (`--strict`) and computes (`--compute --source <src> --locator <loc>`) SHA-256 `quote_hash` across both Markdown `Assertion`s and YAML `KbClaim`s. `--strict` exits 1 and names each quote that changed or cannot be found in its source. A locator it cannot read, such as a timestamp, does not fail.
- **New failures only:** save a report of `verify-quotes.mjs`, `areas.mjs verify` or `neighborhoods.mjs verify`, then run the same command with `--baseline <file>`. Failures the saved report already had do not count.
- **Query recipes:** `kb-modeling.yaml` ships 6 modeling recipes (`kb-workflow-trace`, `kb-hypothesis-lineage`, `kb-component-checks`, `kb-behavior-trace`, `kb-invariant-coverage`, `kb-thin-ice`) beside 5 Markdown spine recipes in `kb.yaml` (`kb-claim-to-source`, `kb-reverse-impact`, `kb-concept-evidence`, `kb-artifact-evidence`, `kb-model-to-evidence`).
- **Inquiry commands (`.rhizome/modules/kb/scripts/reads/`):** `survey.js` searches claims and assertions from several angles at once. `trace.js` follows one record to its claims, corrections, rules, checks and original passages. `passages.js` opens the words behind chosen records. `follow-ups.js` lists open commitments as overdue, upcoming and undated. When meaning search is off, `survey.js` searches by words and says so. Agents can import the functions behind the first three from `lib/evidence.mjs` and combine them in code mode. These are team reads and refuse a client audience.
- **Code-mode read scripts (`.rhizome/modules/kb/scripts/reads/`):** `inquire.js`, `thin-ice.js`, `workflow-audit.js`, `behavior-audit.js`, and `invariant-coverage.js` accept `kbProducts` (and `products`) and report `recallMode` and truncation explicitly. `areas.js` returns live Area facts, and `neighborhoods.js` returns one Concept's neighborhood summaries with freshness flags and its unassigned pool.

## Neighborhoods and Triage (Dense Concepts and Unfiled Claims)

Once a `Concept` passes about 30 assertions, it can be split into `Neighborhood` notes (`neighborhoods/<concept-slug>/<slug>.md`): 4 to 8 named topical quarters, each with an explicit sorted `members` list of assertion `kbId`s, an agent-written `## Summary`, and cited `## Findings`. The Atlas draws them as a dense city's sectors, and agents read them before raw claims. Eligibility, unassigned claims, counts, and freshness are computed on read; `Concept` and `Assertion` files are never edited.

- **Read:** `rzm agent code execute --input '{"concept": "concepts/<slug>.md"}' < .rhizome/modules/kb/scripts/reads/neighborhoods.js`.
- **Maintain:** `node .rhizome/modules/kb/scripts/neighborhoods.mjs` with `propose-split --concept <path>` (prints a Ward-clustered proposal; a person approves before `--apply` writes it), `attach [--apply]` (prunes stale ids and files new claims into accepted neighborhoods), `check`, `packet --top 5`, `apply --neighborhood <path> --input <file>`, and `verify` (also `rzm kb neighborhoods-verify`). The weekly `kb/neighborhoods` task runs `check` free and starts an agent only when a neighborhood needs a refresh.
- **Triage (read-only):** `node .rhizome/modules/kb/scripts/triage.mjs unfiled` proposes Concepts for assertions that link none, Areas for Concepts in no Area, and new Concepts or Areas from homeless clusters. `triage.mjs hygiene --concept <path>` (or `--since <ISO>`, or `--by-concept`) reports unlinked duplicates, supersessions, contradictions, and answered questions. Neither writes a note; without Jev credentials both print embedding-only shortlists marked unscreened.
- **Apply Markdown assertion batches:** `node .rhizome/modules/kb/scripts/assertions.mjs apply` (`--input <file.jsonl|json>` or `--from-triage <unfiled-report.json> --min-score <0..1>`) validates every op before writing, prints a dry-run diff summary by default, and writes frontmatter `concepts`, `status`, and map-shaped `connections` atomically with `--apply` while preserving untouched frontmatter and body bytes.
- **`similarNodes`:** the GraphQL root behind these scripts scores exact cosine similarity and on-read group centroids over already-stored node embeddings, with zero embedding API calls, bounded inputs, and honest `unembeddedCount` and `truncated` reporting. It fails with `SEMANTIC_UNAVAILABLE` when vectors are unavailable.

## 2-Tier Ontology Self-Extension & Knowledge Base Site

- **Tier 1 (Zero-SDL):** Use open `KbItem.kind`/`subkind`, `KbClaim.subkind`, custom predicates declared via `KbRule(ruleKind: "modeling_convention")`, and extra YAML fields (automatically searchable via `recordOwnText`).
- **Tier 2 (10-line `.rhizome/ontology/project.graphql`):** Declare project-local YAML `RECORD` types implementing `KbGraphRecord & KbEndpoint` with `@source(shape: RECORD, space: "kb", key: {field: "id"})` and `kbId: String @field(path: "id")` (keep `KbEvidence` Markdown-only).
- **Knowledge Base site (`group: Knowledge Base`):** Every page is a list with the open record beside it, and its first line says what the page found. **Home** lists the topics by area; choose one to read what it holds. **Open in Boards** and **Open in Atlas** take you to that area in **Explore**, the first item under Knowledge Base. Switch between Boards, Atlas, Strata and Structure to keep exploring the same subject and product. Use the **Decision check** tab beside Home to find a decision, see what needs a look or browse evidence. **Knowledge** has the same topics with their map, holdings and sources by date, alongside the other sidebar pages for Decisions, System, Definition & delivery and Curation (including **Invariant coverage** when data is available). Use **Add to a request** on several rows to hand them to an agent together. Every view obeys `SPEC-0135 R1`: authored records, deterministic computed checks, and Agent-as-Judge findings stay separated, missing or truncated data is disclosed explicitly, views never write directly, and request buttons hand drafts to chat.

## Migrating from `ao-kb`

Repositories using the legacy `ao-kb` starter can move to standalone `kb` without losing any authored notes (`assertions/`, `sources/`, `concepts/`, `artifacts/`, `model/`, `products/`, `MOCs/`):

1. Preview migration findings without modifying files:
   ```bash
   node .rhizome/modules/kb/scripts/migrate-from-ao-kb.mjs --dry-run
   ```
2. Apply the migration, switch the add-on, and reindex:
   ```bash
   node .rhizome/modules/kb/scripts/migrate-from-ao-kb.mjs --apply
   rzm init --remove-addon ao-kb --add-addon kb
   rzm index
   ```
3. Verify ontology health and quotes (`rzm validate ontology`, `node .rhizome/modules/kb/scripts/check.mjs`, `node .rhizome/modules/kb/scripts/verify-quotes.mjs --strict`).
4. If legacy `artifacts/_assets/_model/*.yaml` files remain, follow `kb`'s `references/migrate.md` to convert them incrementally into `model/*.yaml` via `kb-graph.mjs apply` while keeping the originals intact until verified.

## Re-init, Removal, and Ejection

- Re-run `rzm init` to receive managed updates; locally edited files are preserved for explicit reconciliation.
- `rzm init --remove-addon kb` removes unedited starter assets without touching authored Knowledge Base notes or `model/**/*.yaml`.
- `rzm init --eject kb` keeps installed files and stops managing them; `rzm init --restore kb` resumes management.
