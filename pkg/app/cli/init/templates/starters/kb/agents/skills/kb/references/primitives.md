# KB recipes, scripts and maintenance

## Recipes (`kb-modeling.yaml` and `kb.yaml`)

Run with `rzm agent query-recipe run --id <id> [--input <k>=<v>]` (or `rzm.queryRecipe({ op: "run", id: "<id>", inputs: { <k>: "<v>" } })` in code mode—note plural `inputs`):

| Recipe ID | Input | Purpose |
| --- | --- | --- |
| `kb-workflow-trace` | `id=<workflow kbId>` | Ordered workflow steps, swimlanes, handoffs, enforced rules, and claims |
| `kb-hypothesis-lineage` | `group=<optionGroup>` | Competing options, hypotheses, tensions, falsifiers, and decisions |
| `kb-component-checks` | `id=<component kbId>` | Component/MCP/agent guardrails, enforced rules, and `KbCheck` status |
| `kb-behavior-trace` | `id=<behavior kbId>` | Event-storm/statechart transitions, guards, states, events, and rules |
| `kb-invariant-coverage` | none | Cross-surface invariant coverage matrix across rules, surfaces, checks, transitions |
| `kb-thin-ice` | none | Rapid bounded sweep of claims, rules, checks, and items for thin-ice triage |

Markdown spine traversal recipes in `kb.yaml`: `kb-claim-to-source`, `kb-reverse-impact`, `kb-concept-evidence`, `kb-artifact-evidence`, and `kb-model-to-evidence`.

## Code-Mode Read Scripts (`.rhizome/modules/kb/scripts/reads/`)

**Scripts vs. inline code mode:** Use scripts for targeted reads whose shape is fixed (`survey.js`, `trace.js`, `passages.js`, `follow-ups.js`), repeatable audits (`thin-ice.js`, `workflow-audit.js`, `behavior-audit.js`, `invariant-coverage.js`) and validated writes (`kb-graph.mjs`). Compose a short inline `rzm agent code execute <<'JS'` program (`inquire.md`) for bespoke cross-layer questions instead of chaining sequential reads.

Run with `rzm agent code execute [--session-id <id>] --input '<json>' < .rhizome/modules/kb/scripts/reads/<name>.js` (omit `--session-id` for 1–2 read calls):

- `survey.js`, `trace.js`, `passages.js`, `follow-ups.js` — search from several angles, follow one record, open original passages, list who owes what. Inputs are in `SKILL.md`. Inline code can import the functions behind the first three from `lib/evidence.mjs` (`inquire.md` §1).
- `inquire.js` — quick cross-layer survey across the 6 YAML `RECORD` roots, 4 Markdown spine roots, and Tier 2 `KbGraphRecord` types (semantic-first by default, compact deduplicated `hits`, optional `includeBody`, explicit `recallMode` and `truncated`).
- `thin-ice.js` — deterministic thin-ice sweep + bounded `JudgePacket` builder.
- `workflow-audit.js` — ordered swimlanes, actor handoffs, ungrounded/contested steps, non-monotonic ordering.
- `behavior-audit.js` — event-storm/statechart graph, orphan nodes, unlinked guards, stale TLA+ proofs.
- `invariant-coverage.js` — cross-surface invariant coverage matrix (`covered`, `partial`, `uncovered`, `violated`).
- `areas.js` — live Area facts: members, breakdowns, "since this summary" delta, failing findings, and maintenance scores (`areas.md`).
- `neighborhoods.js` — one dense Concept's neighborhood summaries, compact findings (`ok`, `citationCount`; pass `"includeCitations": true` for full citation objects), freshness flags, and live unassigned pool (`{"concept": "concepts/<slug>.md"}`; `neighborhoods.md`).

For internal Concept review in a single-product KB, see `concepts.md`.

- `concept-overlaps.js` finds shared names and claims. `evidence-reconcile.js` traces selected IDs to supporting and competing accounts.
- `concept-snapshot.js` records memberships and selected fields. `concept-verify.js` checks the approved changes and lists summaries to revisit.

## Maintenance Actions & CLI

- `rzm kb kb-graph` / `node .rhizome/modules/kb/scripts/kb-graph.mjs`: `schema` (every record kind, field and allowed value), `apply`, `link`, `cite` (read-only), `supersede`, `audit` (`--verify-quotes`, `--packet`, `--packet-only`, `--emit-judge-packet <path>`), `query`, `traverse`.
- `rzm kb verify-quotes` / `node .rhizome/modules/kb/scripts/verify-quotes.mjs`: verify (`--strict`) and compute (`--compute --source <src> --locator <loc>`) SHA-256 `quote_hash` on both Markdown `Assertion`s and YAML `KbClaim`s. `--strict` exits 1 and names each quote that changed or cannot be found.
- To tell new failures from old ones, save a report of `verify-quotes.mjs`, `areas.mjs verify` or `neighborhoods.mjs verify` before you write, and pass it to the same command afterwards with `--baseline <file>`. Every script here prints its commands with `--help`.
- `rzm kb migrate-from-ao-kb` / `node .rhizome/modules/kb/scripts/migrate-from-ao-kb.mjs`: preview (`--dry-run`) and apply (`--apply`) clean migration from legacy `ao-kb` setups to `kb`.
- `node .rhizome/modules/kb/scripts/areas.mjs`: `structure` (read-only) and `evolve --input <file>` to create and reorganize Areas; `check`, `packet --top <K>`, `apply`, `verify` (also `rzm kb areas-verify`) for their text (`areas.md`).
- `node .rhizome/modules/kb/scripts/neighborhoods.mjs`: `propose-split` (a person approves `--apply`), `attach`, `check`, `packet`, `apply`, `verify` (also `rzm kb neighborhoods-verify`); `node .rhizome/modules/kb/scripts/triage.mjs`: read-only `unfiled` and `hygiene` proposal reports (`neighborhoods.md`).
- `node .rhizome/modules/kb/scripts/assertions.mjs`: validated, idempotent batch mutator for Markdown `Assertion` frontmatter (`apply --input <file.jsonl|json>` or `--from-triage <report.json> --min-score <0..1>`; dry run by default, `--apply` to write; `curate.md`).
- For KB health, `node .rhizome/modules/kb/scripts/check.mjs` reports each check. Readiness summarizes those same checks. Run one. If you cannot trust the repository code, inspect the records directly and report which checks you could not run.
- The module actions `rzm kb check`, `rzm kb readiness`, `rzm kb index` and `rzm kb read-evidence` require a trusted checkout. Only a person can grant trust.
