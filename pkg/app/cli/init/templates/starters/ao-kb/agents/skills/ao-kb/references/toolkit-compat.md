# Coexistence, Bootstrapping `model/`, and Graduation with Existing KBs

This starter supports **both** standalone Rhizome-native Knowledge Bases (ready immediately after enabling `ao-kb`—no `refresh-bindings`, `.kb/config/vault.md`, or `uv` required) and existing `atomic-ai-prompt-toolkit/plugins/ao-kb` vaults (schemaVersion 4–8, single-product, multi-flat, marked multi-product, and optional `_model/*.yaml` bindings).

## 0. Bootstrap `model/` from an Existing KB (One-Pass Upgrade)

Use this workflow whenever a user gives a short prompt like *"Use `ao-kb` to build `model/` from this KB"* or *"Upgrade this KB with the YAML graph model"*:

1. **Inventory existing spine evidence:** Read the vault's current `sources/`, `assertions/`, `concepts/`, `artifacts/`, and `.kb/curation/_conflicts.md` (via `rzm agent ontology-query` / `reads/inquire.js`, or directly on disk if standalone). Identify the active product scope (`products/<slug>/` if marked multi-product, else root `model/`).
2. **Model the core layers into topic files under `model/` using `kb-graph.mjs apply`:**
   - **Workflows & system surfaces (`model/system.yaml` or `model/workflows.yaml`):** Extract core workflows, ordered steps (`kind: step`, `parent`, `order`), key domain entities (`kind: entity`, linked to Markdown `Concept`s via `concept`), and concrete surfaces/components (`kind: component`, explicit `surfaceKind` such as `web_ui`, `api`, `mcp_server`, `worker`, `cli`) with `enforces` links to rules.
   - **Hard invariants & checks (`model/rules.yaml`):** Extract non-negotiable business rules, constraints, and guardrails as `KbRule` records with explicit `appliesToSurfaceKinds` and `severity`, paired with any verified tests/evals/reconciliations as `KbCheck` records (`verifies: [ruleId]`).
   - **Risks, opportunities, tensions & active decisions (`model/steering.yaml`):** Capture open project/local risks using `impact because cause` headlines (`kind: risk` or `tension`, tagging `sensitivity: team-only` where internal/client-sensitive), concrete opportunities (`kind: hypothesis`, `subkind: opportunity`), unresolved conflicts/tensions, and active `kind: decision` records with `decidedOn`, `deciders`, `reopeningCondition`, and `evidence` citing real Markdown `Assertion`/`Source` stems or `aoId`s (never invent quotes or IDs; cite real `provenanceSource` + `passageLocator` so `kb-graph.mjs apply` computes valid `quote_hash` values).
3. **Verify & audit before finishing:**
   - Run `node .rhizome/modules/ao-kb/scripts/verify-quotes.mjs --strict` and `node .rhizome/modules/ao-kb/scripts/kb-graph.mjs audit` (or `reads/thin-ice.js`) to catch broken references, ungrounded nodes, or invariant coverage gaps.
   - Run `rzm index` (if `rzm` is available; `model/**/*.yaml` is picked up automatically with no `refresh-bindings` needed).
4. **Report a concise summary:** List the files created under `model/`, counts by type (`KbItem`, `KbRule`, `KbCheck`, `KbClaim`), any invariant coverage gaps or high-severity risks surfaced, and note clearly what came from existing authored notes versus deterministic audit flags.

## 1. Seamless Hybrid Coexistence

Native YAML `RECORD`s (`model/**/*.yaml`, `products/*/model/**/*.yaml`) live cleanly beside toolkit-managed Markdown and legacy `_model/*.yaml`:

- **Untouched Markdown spine:** `sources/`, `assertions/`, `concepts/`, `artifacts/`, and `.kb/curation/_conflicts.md` keep their exact toolkit frontmatter and paths.
- **Cross-layer referencing by `$fileStem` or `aoId`:** Any `KbClaim`, `KbItem`, `KbRule`, `KbAttribute`, `KbTransition`, or `KbCheck` can reference existing toolkit Markdown `Assertion`, `Source`, `Concept`, or `Artifact` notes directly in `subjects`, `objects`, `evidence`, `owner`, `referencesEntity`, or `appliesTo`:
  ```yaml
  claims:
    - id: clm-reconcile-legacy
      kind: relation
      headline: New migration specimen challenges legacy intake assertion
      predicate: challenges
      subjects: [clm-specimen-orphan]   # YAML KbClaim aoId
      objects: [legacy-intake-claim]    # Markdown assertions/legacy-intake-claim.md ($fileStem or aoId)
      evidence: [intake-interview]      # Markdown sources/intake-interview.md ($fileStem or aoId)
      products: [core]
  ```
- **Toolkit writes stay with toolkit:** When a vault actively uses `/ao-kb:process`, `/ao-kb:curate`, or `/ao-kb:suggest` for legacy Markdown assertions or `_model/*.yaml`, keep those paths authored by AO's skills and respect any `.rhizome/source-ownership.yml` rules. Author new graph-first modeling layers in `model/**/*.yaml` via `kb-graph.mjs`.
- **Unified quote verification:** `verify-quotes.mjs` verifies AO SHA-256 `quote_hash` values across **both** legacy Markdown `Assertion` notes and native YAML `KbClaim` records using identical `locators-core.mjs` normalization.

## 2. Inspecting Legacy `_model/*.yaml` vs Native `model/**/*.yaml`

| What You Need | Use |
| --- | --- |
| Read-only inspection of compiled toolkit `_model/*.yaml` (`AOKBModel_*` types), AO's `kb_query.py` status/band gating, or `/ao-kb:*` companion workflow | Load `ao-kb-rhizome` (`model-links.js`, `ao-kb-model-to-evidence`) |
| Native graph modeling, cross-layer `KbClaim`s, workflows, invariants, logical data models, MCP/agent/TLA+ behaviors, hypotheses, deterministic + judge challenge | Use this `ao-kb` skill (`kb-graph.mjs`, `ao-kb-modeling.yaml`, `reads/*.js`) |
| Setup, switching modes (`--native`, `--single`, `--product`), or recovery | Load `ao-kb-setup` |

### Validated Query Joining Native `KbClaim`s with Legacy Markdown `Assertion`s and `Source`s

```graphql
query HybridSpineAndGraph {
  legacyAssertions: assertion(text: "intake", first: 20) {
    aoId title path kind confidence status products
  }
  graphClaims: kbClaim(text: "intake", first: 20) {
    aoId kind headline predicate status provenanceSource passageLocator notePath
    subjects { __typename ... on KbEndpoint { aoId } ... on Node { title ref { notePath } } }
    objects { __typename ... on KbEndpoint { aoId } ... on Node { title ref { notePath } } }
    evidence { __typename ... on KbEndpoint { aoId } ... on Node { title ref { notePath } } }
  }
  sources: source(text: "intake", first: 10) {
    aoId title path kind recordedDate sourcePaths products
  }
}
```

## 3. One-Way Graduation to Native Mode (Optional)

A toolkit vault can adopt `model/**/*.yaml` incrementally without turning off toolkit bindings—`refresh-bindings` automatically adds `model/**/*.yaml` (and `products/<slug>/model/**/*.yaml` in product mode) to `notes.includes` alongside `_model/*.yaml`.

When a team decides to retire `uv`/`kb-site` and operate purely as a Rhizome-native KB:
1. Ensure all needed workflows, rules, attributes, behaviors, and checks are modeled in `model/**/*.yaml` (there is no automatic `_model/*.yaml` → `model/**/*.yaml` converter; graduate intentionally by topic).
2. Run `rzm ao-kb refresh-bindings --native true` (withdraws stale `ao-model.generated.graphql` and records `mode: "native"` in `selection.json` while keeping all Markdown spine notes intact).
3. Reindex (`node .rhizome/modules/ao-kb/bindings/cli.mjs index`) and confirm `rzm ao-kb check` reports `bindingsReady: true` and `indexReady: true`.
