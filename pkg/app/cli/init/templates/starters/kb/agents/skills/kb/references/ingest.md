# Ingest Sources and Disentangle into the Graph

Use this reference to turn raw transcripts, interviews, architecture docs, schemas, CSV/JSON/SQL exports, or TLA+ specs into verified `Source` notes and structured YAML `RECORD`s without losing provenance or duplicating records on interruption.

## 1. Archive Raw Evidence and Create the `Source` Spine Note

1. **Preserve the raw input unchanged:** Move or copy the incoming file from `_inbox/` (or external path) into `sources/_raw/<source-slug>.<ext>` (or `products/<slug>/sources/_raw/<source-slug>.<ext>` in product mode).
   - Supported citable text extensions for locator resolution and SHA-256 `quote_hash` verification: `.md`, `.txt`, `.csv`, `.tsv`, `.json`, `.jsonl`, `.sql`, `.yaml`, `.yml`, `.xml`, `.tla`, `.cfg`.
   - Never symlink raw evidence files (`verify-quotes.mjs` and `read-evidence.mjs` refuse symlinks).
2. **Create the Markdown `Source` spine note** at `sources/<source-slug>.md`:
   ```yaml
   ---
   id: src-<source-slug>
   name: "<Human source title>"
   headline: "<One-line summary of what this source covers>"
   kind: interview # interview | workshop | spec | export | code_review | email | ticket
   sourceDate: "2026-12-04"
   locator_scheme: line # line | section
   path:
     - sources/_raw/<source-slug>.md
   products: [core]
   ---
   ```
   Include a concise human-readable abstract in the note body, keeping raw verbatim text untouched in `sources/_raw/`. For legacy `locator_scheme: timestamp` sources backed by a raw `.md`/`.txt` transcript, timestamp spans remain `unsupported` in `verify-quotes.mjs`; cite explicit `L<start>-L<end>` line spans on the raw transcript in new YAML `KbClaim`s so `kb-graph.mjs cite`/`apply` computes a verified SHA-256 `quote_hash`.

## 2. Map → Reduce Parallel Specialist Disentanglement

Large transcripts and multi-topic docs mix workflows, schema columns, hard constraints, system surfaces, and open disagreements in the same paragraph. Split extraction cleanly into **read-only Map specialists** followed by a **single Coordinator Reduce writer**:

### Map Phase (Read-Only Parallel Specialists)

Each specialist reads the raw file (with exact line numbers) plus relevant existing IDs—using exact GraphQL `filters:` (e.g., `{ field: "kbId", op: eq, value: "..." }`) or `kb-graph.mjs query`, **not** `inquire.js`, for ID lookups—and returns a **pure JSON patch proposal** (no direct YAML writes by Map workers):

| Specialist | Extracts | Target `RECORD` Types |
| --- | --- | --- |
| **1. Evidence & Quotes** | High-signal factual assertions, speaker attribution, exact `L<start>-L<end>` or `Section > Sub` locators | `KbClaim(kind: "assertion" \| "specimen")` |
| **2. Logical Data Model & Entities** | Domain entities, canonical keys, attributes, physical `sourceColumns`, explicit `referencesEntity` FKs, schema collisions | `Concept` proposals, `KbItem(kind: "entity")`, `KbAttribute`, `KbClaim(kind: "specimen")` |
| **3. Workflows, Rules & Invariants** | As-is / to-be workflows, ordered steps (`order`, `actor`, `handledBy`), hard requirements, invariants, exceptions, target surfaces. **Explicitly extract as-is workarounds, shadow channels (`surfaceKind: manual \| email \| notes \| spreadsheet`), exceptions, and who-does-it-differently** as `mode: as_is` items + `KbClaim(kind: "specimen", observed: ..., expected: ...)` claims. | `KbItem(kind: "workflow" \| "step")`, `KbRule`, `KbClaim(kind: "specimen" \| predicate: "violates" \| "enforces")` |
| **4. Components, MCP, Agents & Behaviors** | Services, web/API/MCP surfaces, autonomous agents (`autonomy`, `humanGate`), state machines, events, transitions, checks/TLA+ refs | `KbItem(kind: "component" \| "behavior" \| "state" \| "event")`, `KbTransition`, `KbCheck` |
| **5. Tensions, Risks, Hypotheses & Follow-ups** | Contradictions against existing records, competing design options, falsifier probes, explicit open risks (`impact because cause`), and opportunities (load `references/steer.md` for framing & `team-only` sensitivity rules). **Follow-ups**: every commitment someone makes or accepts (owner, action, due date resolved from the source date), written `status: open` (shape in `references/model.md`); also report passages that show an earlier follow-up done or dropped so the coordinator closes it (`references/curate.md` §1) | `KbItem(kind: "option")`, `KbClaim(kind: "hypothesis" \| "tension" \| "falsifier" \| "follow-up")` |

For small single-topic sources (<200 lines) or single-agent environments, run the same 5 extraction lenses sequentially in one pass (`references/orchestration.md`).

### Reduce Phase (Single Coordinator Writer)

The coordinator merges proposals, resolves canonical IDs against existing records to avoid duplicates, checks for contradictions with existing claims, and writes atomically in one idempotent batch:

```bash
node .rhizome/modules/kb/scripts/kb-graph.mjs apply \
  --file model/<topic>.yaml \
  --batch \
  --input /tmp/ingest-batch-<source-slug>.json
```

What `kb-graph.mjs apply --batch --input <file>` enforces automatically (note: `quote_hash` computes automatically whenever `provenance.source` and `provenance.locator` are present; pass `--recompute-hashes` only to refresh existing hashes):
- **Idempotent upserts by `id`:** Re-running the same batch updates existing records in place by `id` instead of creating duplicate entries.
- **Automatic `quote_hash` computation:** Resolves `provenance.source` + `provenance.locator` against `sources/_raw/` using `locators-core.mjs` normalization and writes `sha256:<hex>`.
- **Canonical predicate & kind validation:** Rejects unknown predicates or invalid record shapes before touching disk.
- **Cross-product isolation:** Refuses references that cross product boundaries unless the target is shared (`products: ["*"]` or unscoped account root).
- **Optimistic concurrency:** Pass `--expected-hash <sha256>` when updating an existing YAML file so concurrent edits fail loudly rather than silently overwriting.
- **Touched areas:** the result's `touchedAreas` names the Area notes whose concepts or domain tags the batch's records name; list them in your ingest report and leave their text to the weekly refresh (`references/areas.md`).
- **Check `warnings.length === 0`, not just `ok: true`:** Inspect the `warnings` array returned by `kb-graph.mjs apply` (e.g., skipped hash resolution or missing decision metadata) before moving on.

## 3. Post-Ingest Verification

Always run verification immediately after the Reduce batch:

1. **Quote verification (works with or without Rhizome):**
   ```bash
   node .rhizome/modules/kb/scripts/verify-quotes.mjs --strict
   ```
   To compute a single passage hash directly, run `node .rhizome/modules/kb/scripts/verify-quotes.mjs --compute --source <source-slug> --locator L12-L18`. Inspect the actual per-claim verification status on every newly authored claim (do not treat `unsupported` or `skipped` as verified) and fix any `UNVERIFIED_QUOTE` or locator mismatch before reporting success.
2. **Deterministic graph audit:**
   ```bash
   node .rhizome/modules/kb/scripts/kb-graph.mjs audit --verify-quotes --packet
   ```
   (Or write the bounded `JudgePacket` to disk via `--verify-quotes --emit-judge-packet /tmp/judge-packet.json`.)
3. **Rhizome index & strict ontology validation (when `rzm` is available):**
   ```bash
   rzm index
   rzm validate ontology
   ```

## 4. Exact Resume / Replay Protocol (Interrupted Workers)

If a Map specialist or Reduce batch is interrupted mid-ingest, **never start over with fresh random IDs** and **never discard partial provenance**:

1. **Inspect what landed on disk:** Check `sources/<source-slug>.md` and run `kb-graph.mjs query --type KbClaim --text <source-slug>` to list claims already written for this source.
2. **Preserve deterministic IDs:** Assign stable, deterministic IDs keyed to topic/entity/claim semantics (e.g., `clm-<source-slug>-<topic>-01`, `attr-<entity>-<field>`, `wf-<slug>`) so replayed Map proposals map to the exact same `id`.
3. **Re-run only missing Map specialists** (or re-run all 5 into a fresh batch file), passing the already-landed IDs as context so specialists do not mint aliases.
4. **Replay Reduce idempotently:** Run `kb-graph.mjs apply --file model/<topic>.yaml --batch --input <batch.json>` (`quote_hash` computes automatically from `provenance.source` + `provenance.locator`). Because `apply` upserts by `id`, already-written records are reconciled cleanly with **zero duplicate claims** and **zero dropped provenance**.
5. **Re-verify:** Run `verify-quotes.mjs --strict` and `kb-graph.mjs audit --verify-quotes --packet` to confirm every replayed claim resolves to a verified `quote_hash` and zero dangling references remain.
