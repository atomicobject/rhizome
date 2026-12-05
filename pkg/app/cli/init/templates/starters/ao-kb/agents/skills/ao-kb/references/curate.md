# Curate Tensions, Lineage, Scope, and Freshness

Use this reference to keep the hybrid Knowledge Base healthy over time without destroying epistemic history.

## 1. Resolve Open Tensions Cleanly

Never delete an open `KbClaim(kind: "tension")` once resolved. Close it with traceable lineage:

1. Verify the evidence or decision that resolves the tension (passing `KbCheck`, new verified `Source` passage, or recorded human `decision`).
2. Update the tension's `status` to `resolved` AND add a resolving `KbClaim` with `predicate: "resolves"`, `subjects: [<decision-or-evidence-id>]`, `objects: [<tension-id>]`, and verified provenance:
   ```bash
   node .rhizome/modules/ao-kb/scripts/kb-graph.mjs link \
     --file model/decisions.yaml \
     --id=clm-resolve-q3-cutoff \
     --from clm-dec-federated-crm \
     --predicate resolves \
     --to clm-tension-q3-cutoff \
     --headline "Phased federated rollout resolves Q3 compliance cutoff tension"
   ```

## 2. Supersede Stale or Corrected Claims

When newer verified evidence replaces an older `KbClaim`, first upsert the replacement claim (`clm-intake-gap-v2`) with its `provenance` via `kb-graph.mjs apply`, then run `kb-graph.mjs supersede` so the prior claim becomes `status: superseded` and a `predicate: "supersedes"` claim links them:

```bash
node .rhizome/modules/ao-kb/scripts/kb-graph.mjs supersede \
  --file model/intake.yaml \
  --old clm-intake-gap-v1 \
  --new clm-intake-gap-v2 \
  --reason "Dead-letter queue now captures malformed payloads; retry alert still missing"
```

For legacy Markdown notes (`sources/`, `concepts/`, `assertions/`, `artifacts/`) that must move or rename, always use `rzm note move` (via the `rhizome` skill) so wikilinks follow the file.

## 3. Audit Product Scope and Cross-Product Isolation

In multi-product KBs (`products/<slug>/`), keep product-specific records isolated while shared account records tag `products: ["*"]` (or remain unscoped at account root):

- Run `node .rhizome/modules/ao-kb/scripts/kb-graph.mjs audit --product <slug>` to catch any `CROSS_PRODUCT_LEAK` where a record in product A references a record belonging exclusively to product B.
- Query active open tensions and superseded lineage in GraphQL:

```graphql
query CurationQueue {
  openTensions: kbClaim(filters: [
    { field: "kind", op: eq, value: "tension" },
    { field: "status", op: neq, value: "resolved" }
  ], first: 50) {
    aoId headline severity status optionGroup products notePath
    subjects { __typename ... on KbEndpoint { aoId } ... on Node { title } }
    objects { __typename ... on KbEndpoint { aoId } ... on Node { title } }
  }
  unverifiedClaims: kbClaim(filters: [
    { field: "provenanceQuoteHash", op: exists, value: "false" }
  ], first: 50) {
    aoId kind headline status provenanceSource passageLocator notePath
  }
}
```

## 4. Refresh Index and Verify Quotes After Curation

After any curation batch:

1. Verify quote integrity across Markdown `Assertion`s and YAML `KbClaim`s:
   ```bash
   node .rhizome/modules/ao-kb/scripts/verify-quotes.mjs --strict
   ```
2. Run deterministic graph audit:
   ```bash
   node .rhizome/modules/ao-kb/scripts/kb-graph.mjs audit --verify-quotes --packet
   ```
3. When `rzm` is available, reindex and validate strict ontology references:
   ```bash
   node .rhizome/modules/ao-kb/bindings/cli.mjs index
   rzm validate --check ontology
   ```
   Confirm `rzm ao-kb check` reports `bindingsReady: true` and `indexReady: true`.
