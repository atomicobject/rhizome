# Curate Tensions, Lineage, Scope, and Freshness

Use this reference to keep the hybrid Knowledge Base healthy over time without destroying epistemic history.

## Choose the scope

**Ingestion pass.** Use the run checklist and new sources. Check open follow-ups against those sources (§1). Compare affected records with their existing neighbors for duplicates, corrections, tensions and missing Concept links. Reuse canonical records. Close only on dated evidence, resolve supported tensions, supersede clearly replaced claims with lineage (§§1–2), and file clear matches to existing Concepts (§6). An unresolved disagreement stays visible. Propose ambiguous record merges, new Concepts or Neighborhoods and human decisions. Area structure needs no approval: ingest §4 evolves it. Verify changes (§4), add both former and current membership to the checklist and return to ingest §4. Skip vault-wide triage.

**Standalone curation.** For "curate the KB", use the requested scope or the active KB. Inspect open follow-ups, tensions, supersessions and filing gaps. Use §5 for broader triage when available. Apply supported repairs under the same evidence rules, verify, then evolve the Area structure and refresh affected summaries using `references/neighborhoods.md` §7 and `references/areas.md` §§3 and 6. Report changes and outstanding decisions. For a review-only request, report proposals without edits.

### Concept review

During either pass, look for names used interchangeably, different things sharing a name, and exceptions that the current definition cannot explain. In the requested scope, inspect overlapping definitions and shared claims even when everything is already filed. For routine corroboration, reuse the match and its origin trail. For a new abstraction, disputed identity or proposed change, follow [Review Concept boundaries](concepts.md) before editing. In a one-product team KB, `concept-overlaps.js` lists leads for up to 20 Concepts or a proposed name, `evidence-reconcile.js` checks up to 12 records against their words and whatever opposes them, and `concept-snapshot.js` with `concept-verify.js` compares links before and after. Run them from `.rhizome/modules/kb/scripts/reads/` as `rzm agent code execute --input '<json>' < <script>`. They propose nothing and write nothing. After refresh, check that the resulting accounts preserve the distinction.

## 1. Resolve Open Tensions Cleanly

Never delete an open `KbClaim(kind: "tension")` once resolved. Close it with traceable lineage:

1. Verify the evidence or eligible active decision (excluding `draft`, `withdrawn`, and `superseded` decisions) that resolves the tension (passing `KbCheck`, new verified `Source` passage, or recorded active human `decision`).
2. Update the tension's `status` to `resolved` AND add a resolving `KbClaim` with `predicate: "resolves"`, `subjects: [<decision-or-evidence-id>]`, `objects: [<tension-id>]`, and verified provenance:
   ```bash
   node .rhizome/modules/kb/scripts/kb-graph.mjs link \
     --file model/decisions.yaml \
     --id=clm-resolve-q3-cutoff \
     --from clm-dec-federated-crm \
     --predicate resolves \
     --to clm-tension-q3-cutoff \
     --headline "Phased federated rollout resolves Q3 compliance cutoff tension"
   ```

### Close Follow-ups on Evidence

A `KbClaim(kind: "follow-up")` closes the same way, and only on evidence. After every ingest, list the open follow-ups (`references/inquire.md` §6) and check each against the new sources:

1. Find a report of completion or explicit withdrawal dated on or after `validFrom`. A restated plan is insufficient. If an undated annotation says “done”, preserve that report as an Assertion and flag the missing date. Do not use the original meeting date or filing time to date a later annotation. Without dated closing evidence, stop here for this follow-up.
2. Reuse or write the claim or Assertion citing the passage. Link it first, so an interrupted close leaves an open follow-up that the next sweep finds already linked, never a closed one with no evidence:
   ```bash
   node .rhizome/modules/kb/scripts/kb-graph.mjs link \
     --file model/delivery/follow-ups.yaml \
     --id=rel-resolves-a-wk1209-sam-sent-export-sample-fu-wk1208-sam-sends-export-sample \
     --from a-wk1209-sam-sent-export-sample \
     --predicate resolves \
     --to fu-wk1208-sam-sends-export-sample \
     --headline "Sam's Dec 9 note that the sample went out closes the export-sample follow-up"
   ```
3. Re-send the whole follow-up through `kb-graph.mjs apply` (a partial upsert drops list fields) with `status: done` or `dropped` and `closedOn` set to the evidence's date.

A follow-up with no closing evidence stays `open`, even past due.

## 2. Supersede Stale or Corrected Claims

### Reconcile each changed proposition

Work within the authorized product and audience. Use the same pass during ingest and standalone curation.

1. **Identify the subject.** Search names, acronyms and former terms across items, Concepts, claims and Assertions. Compare role, product, time and linked neighbors. Reuse a stable ID for a confirmed match and keep the alternate wording discoverable in the evidence. Similar names alone warrant a proposed match. Never fuse distinct products or silently merge Concepts.
2. **Separate origin from representation.** Match the event, speaker, passage and underlying observation. Reuse equivalent records on replay. A recap, transcript and summary of one meeting share an origin. Preserve each independent observation with its own locator. Never replace the first citation with the last or count a YAML claim and its Markdown counterpart twice.
3. **Check what changed.** Compare the exact subject, condition, effective interval and authority on both sides. Trace each confirmed decision back to the claims it actually replaces. Retire only a wholly displaced proposition. For a narrower change, preserve the surviving rule and its source, record the exception and flag any ambiguous pairing. A proposal, later recap or observed workaround cannot revoke an agreement. Keep conflicting accounts citable with a challenge or contradiction and state what would settle it.
4. **Revisit questions in both formats.** Look for an explicit answer to each affected question, including ones buried in earlier source text. Keep a partially answered tension open. Link the evidence and name the remaining condition. Use §1 only when the whole tension is settled. Preserve unanswered conditions, cite a tentative answer as such and identify who can settle it if known. An unanswered question becomes a follow-up only when someone accepts the work.
5. **Read back both layers.** After verification, follow the affected IDs through related Assertions and Concept links. Apply §6 to displaced Assertions where authorized. Check the old and new summary memberships after refresh. A YAML status change alone cannot retire a Markdown member. Flag any stale summary, missing assertion support or disagreement between layers before reporting success.

### Record a replacement

When someone tells you the change directly, their message is the evidence: save it under `sources/_raw/` with a `Source` note, set `attestation: "human-stated"` and the speaker, and date the decision when they say it was made. `kb-graph.mjs supersede --help` and `kb-graph.mjs schema` cover the commands and fields.

When newer verified evidence replaces an older `KbClaim`, first upsert the replacement claim (`clm-intake-gap-v2`) with its `provenance` via `kb-graph.mjs apply`, then run `kb-graph.mjs supersede` so the prior claim becomes `status: superseded` and a `predicate: "supersedes"` claim links them:

```bash
node .rhizome/modules/kb/scripts/kb-graph.mjs supersede \
  --file model/intake.yaml \
  --old clm-intake-gap-v1 \
  --new clm-intake-gap-v2 \
  --reason "Dead-letter queue now captures malformed payloads; retry alert still missing"
```

For legacy Markdown notes (`sources/`, `concepts/`, `assertions/`, `artifacts/`) that must move or rename, always use `rzm note move` (via the `rhizome` skill) so wikilinks follow the file.

## 3. Audit Product Scope and Cross-Product Isolation

In multi-product KBs (`products/<slug>/`), keep product-specific records isolated while shared account records tag `products: ["*"]` (or remain unscoped at account root):

- Run `node .rhizome/modules/kb/scripts/kb-graph.mjs audit --product <slug>` to catch any `CROSS_PRODUCT_LEAK` where a record in product A references a record belonging exclusively to product B.
- For bespoke cross-layer curation reads (e.g., joining open tensions, active decisions excluding `draft`/`withdrawn`/`superseded`, and Markdown note bodies), compose an inline `rzm agent code execute <<'JS'` query (`references/inquire.md`).
- This queue lists explicitly open tensions only. For a complete review, also inspect scoped claims without the status filter and Markdown questions (`references/inquire.md`, “Current decisions and open questions”). Review missing or unfamiliar statuses separately. Check pagination and resolving evidence before reporting a count.

```graphql
query CurationQueue {
  openTensions: kbClaim(filters: [
    { field: "kind", op: eq, value: "tension" },
    { field: "status", op: eq, value: "open" }
  ], first: 50) {
    kbId headline severity status optionGroup products notePath
    subjects { __typename ... on KbEndpoint { kbId } ... on Node { title } }
    objects { __typename ... on KbEndpoint { kbId } ... on Node { title } }
  }
}
```

- Find claims missing a `provenanceQuoteHash` via an inline code-mode filter (do **not** use `{ field: "provenanceQuoteHash", op: exists, value: "false" }`—`exists` ignores `value` and returns *verified* claims) or run `node .rhizome/modules/kb/scripts/verify-quotes.mjs --model-only`:

```bash
rzm agent code execute --session-id <id> <<'JS'
const r = await rzm.ontologyQuery({ query: `{ kbClaim(first: 200) { kbId kind headline status provenanceSource passageLocator provenanceQuoteHash notePath } }` });
const claims = r.payload?.data?.kbClaim ?? [];
return {
  unverified: claims.filter(c => !c.provenanceQuoteHash && !["draft", "withdrawn", "superseded"].includes(c.status)),
  truncated: Boolean(r.payload?.extensions?.typedRoots?.kbClaim?.hasMore),
};
JS
```

## 4. Refresh Index and Verify Quotes After Curation

After any curation batch:

1. Verify quote integrity across Markdown `Assertion`s and YAML `KbClaim`s:
   ```bash
   node .rhizome/modules/kb/scripts/verify-quotes.mjs --strict
   ```
2. Run deterministic graph audit:
   ```bash
   node .rhizome/modules/kb/scripts/kb-graph.mjs audit --verify-quotes --packet
   ```
3. When `rzm` is available, reindex and validate strict ontology references:
   ```bash
   rzm index
   rzm validate ontology
   node .rhizome/modules/kb/scripts/check.mjs
   ```
   Confirm the check reports `"ok":true`. In a trusted repository `rzm kb check` runs the same script.

## 5. Triage Unfiled Claims and Hygiene (read-only reports)

`triage.mjs` finds curation work from stored embeddings plus Jev and never edits the vault. Act on Markdown `Assertion` proposals with `assertions.mjs` (§6), act on YAML `KbClaim` updates with `kb-graph.mjs` (§1 and §2), place Concepts and create Areas with `areas.mjs evolve` (`references/areas.md` §3), and get a person's approval for new Concepts or neighborhoods (`references/neighborhoods.md` §6 has the details):

- **Unfiled claims:** `node .rhizome/modules/kb/scripts/triage.mjs unfiled --json --out .rhizome/state/kb-triage/unfiled.json` proposes existing Concepts for assertions that link none (high and medium tiers), Areas for Concepts in no Area, and names for new Concepts or Areas from homeless clusters.
- **Hygiene:** `node .rhizome/modules/kb/scripts/triage.mjs hygiene --concept concepts/<slug>.md` (or `--since <ISO>`, or `--by-concept`) flags unlinked near-duplicates, likely supersessions, contradictions, and answered questions with pair links and scores. Confirm each against the claims' sources before linking `supersedes`, `contradicts`, `resolves`, or `duplicate`.
- Without Jev credentials both print embedding-only shortlists marked `unscreened`; report them as unscreened.
- Dense Concepts (more than 30 claims) can be split into `Neighborhood` notes with `neighborhoods.mjs propose-split`, and `neighborhoods.mjs attach` files new claims into accepted neighborhoods (`references/neighborhoods.md`).

## 6. Apply Markdown Assertion Batches (`assertions.mjs`)

Use `assertions.mjs` to apply validated, idempotent frontmatter updates to Markdown `Assertion` notes (`concepts`, `status`, and map-shaped `connections`). It runs as a dry run by default and writes atomically per file only with `--apply`. Before writing any file, it validates the whole batch for file existence, note types, allowed statuses and predicates, `.rhizome/source-ownership.yml`, and product scope. All untouched frontmatter lines and body bytes stay identical.

1. **Apply screened `triage.mjs unfiled --json` concept links (dry run first):**
   ```bash
   node .rhizome/modules/kb/scripts/assertions.mjs apply \
     --from-triage .rhizome/state/kb-triage/unfiled.json \
     --min-score 0.8
   ```
   Review the planned diff summary and any tiny-Concept review note, then write:
   ```bash
   node .rhizome/modules/kb/scripts/assertions.mjs apply \
     --from-triage .rhizome/state/kb-triage/unfiled.json \
     --min-score 0.8 \
     --apply
   ```
   `--from-triage` rejects `unscreened` reports and `hygiene` reports so unreviewed pairs are never auto-written.

2. **Apply confirmed hygiene pairs or custom edits via `--input <file.jsonl|json>`:**
   Write one JSON object per line (or a JSON array) with `assertion` and any of `addConcepts`, `removeConcepts`, `status`, and `addConnections` (`[{predicate, target}]`). When superseding a Markdown `Assertion`, add `supersedes` on the newer claim. Add `superseded-by` and `status: "superseded"` on the older claim so `triage.mjs`, `areas.mjs`, and `neighborhoods.mjs` exclude it:
   ```json
   {"assertion":"assertions/reminders-24h.md","addConnections":[{"predicate":"supersedes","target":"assertions/reminders-48h.md"}]}
   {"assertion":"assertions/reminders-48h.md","status":"superseded","addConnections":[{"predicate":"superseded-by","target":"assertions/reminders-24h.md"}]}
   ```
   Preview, then apply:
   ```bash
   node .rhizome/modules/kb/scripts/assertions.mjs apply --input .rhizome/state/kb-triage/ops.jsonl
   node .rhizome/modules/kb/scripts/assertions.mjs apply --input .rhizome/state/kb-triage/ops.jsonl --apply
   ```

3. **Reindex and verify after `--apply`:**
   ```bash
   rzm index
   node .rhizome/modules/kb/scripts/verify-quotes.mjs --strict
   ```
   Rerun `triage.mjs unfiled` or `triage.mjs hygiene` on the same scope to confirm filed claims and settled pairs drop as expected.
