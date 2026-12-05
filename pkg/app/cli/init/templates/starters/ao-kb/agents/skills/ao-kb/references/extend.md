# Extend the Ontology and Progressive-Disclosure UX

Keep the core 6-type graph lean. Extend only when domain structure repeatedly pays rent, using **Tier 1 (zero-SDL)** first, **Tier 2 (10-line SDL)** when strict typed fields earn their keep, and **progressive-disclosure custom experiences** when humans need domain-specific views over that data.

## 1. Tier 1: Zero-SDL Self-Extension (Start Here)

No schema edits required—immediately indexed, searchable, and valid:

1. **Open `KbItem.kind` & `subkind`:** Add project-specific kinds or subkinds (e.g., `kind: component, subkind: cdc_connector` or `kind: contract, subkind: fhir_bundle`).
2. **Open `KbClaim.subkind` & custom predicates:** Keep canonical predicates for standard relationships; when a domain genuinely needs a new predicate (e.g., `reconciles_against`), declare it in a `KbRule` with `ruleKind: "modeling_convention"` so `kb-graph.mjs` recognizes and documents it:
   ```yaml
   rules:
     - id: CONV-PRED-RECONCILES
       ruleKind: modeling_convention
       title: Allow reconciles_against predicate for migration parity claims
       condition: Claim connects a target migration table or check to a legacy extract
       action: Permit predicate `reconciles_against` in KbClaim records
       products: ["*"]
   ```
3. **Extra YAML fields:** Additional scalar/list properties placed on any `model/**/*.yaml` record are automatically indexed into Rhizome's `recordOwnText` FTS index (`text:` queries find them) even before promoting them to typed SDL fields.

## 2. Tier 2: 10-Line Project-Local SDL (`.rhizome/ontology/project.graphql`)

Promote a recurring domain concept to a first-class YAML `RECORD` type when you need typed SQL-pushed `filters:`, strict `@references`, or dedicated views/tables.

**Non-negotiable SDL rules:**
- **ALWAYS** implement `KbGraphRecord & KbEndpoint` with `@node(locator: EMBEDDED)` and `@source(shape: RECORD, paths: ["model/**/*.yaml", "products/*/model/**/*.yaml"], select: "<array>[]", key: {field: "id"}, space: "ao-kb")`.
- **ALWAYS** expose `aoId: String @field(path: "id")` (the sole required field from `KbGraphRecord & KbEndpoint`) and `@display(group: "Knowledge Base", ..., parent: "KbGraphRecord")`.
- **NEVER** put a YAML `RECORD` type on `KbEvidence` (`KbEvidence` is Markdown-only `TypeRoleNote` so `Query.kbEvidence(...)` stays valid).
- **NEVER** redeclare built-in `Node` fields like `title` or `locator` on a type unless allowed; map `title:` in `@source(title: ["name", "id"])` instead.

### Validated 10-Line Tier 2 Example (`MigrationTable`)

Write to `.rhizome/ontology/project.graphql`:

```graphql-sdl
type MigrationTable implements KbGraphRecord & KbEndpoint
  @node(locator: EMBEDDED)
  @source(
    shape: RECORD
    paths: ["model/**/*.yaml", "products/*/model/**/*.yaml"]
    select: "migrationTables[]"
    key: {field: "id"}
    title: ["name", "id"]
    space: "ao-kb"
    logicalKind: "migration_table"
  )
  @display(group: "Knowledge Base", singular: "Migration table", plural: "Migration tables", parent: "KbGraphRecord") {
  aoId: String @field(path: "id")
  name: String @field(path: "name")
  sourceSystem: String @field(path: "sourceSystem")
  targetSystem: String @field(path: "targetSystem")
  rowCountEstimate: Int @field(path: "rowCountEstimate")
}
```

It immediately plugs into `KbClaim.subjects`/`objects`/`evidence`, `KbCheck.subjects`/`verifies`, `KbRule.appliesTo`, `neighborhood`, `localGraph`, `text:`/`semantic:` roots, and `inquire.js` discovery (note: generic `inquire.js` discovery returns only identity fields—`__typename`, `aoId`, `title`, `ref`—on Tier 2 types; query custom fields like `sourceSystem` or `rowCountEstimate` directly via inline code mode in `references/inquire.md`).

Verify after editing `.rhizome/ontology/project.graphql`:

```bash
rzm validate ontology
node .rhizome/modules/ao-kb/bindings/cli.mjs index
```

## 3. Progressive-Disclosure UX & Bespoke Rhizome Experiences

Do **not** dump empty dashboards on a new KB. Reveal richer visual surfaces progressively only as the KB accumulates the underlying domain records (e.g., show workflow swimlanes once `kind: workflow` + `kind: step` exist; show invariant matrices once `KbRule`s declare `appliesToSurfaceKinds`; show ER views once `KbAttribute`s exist).

When an engagement's latent structure warrants a bespoke human surface—such as a **Migration Reconciliation Board**, **Formal TLA+ Proof Dashboard**, **Clinical Intake Studio**, or **MCP Guardrail Matrix**—bridge to the `rhizome` skill's custom-view and experience guidance:

1. **Load the `rhizome` skill:** Read its `custom-views.md`, `views.md`, `custom-views/experiences.md`, and `custom-views/experience-design.md` reference guides before authoring any view YAML or TSX/HTML.
2. **Start small and mounted:** Put project-specific views under `.rhizome/views/<folder>/` (never overwrite starter module views unless intentionally ejecting), mount them on `group: Knowledge Base`, a concrete `type` (e.g., `MigrationTable`), or `standalone` when spanning multiple types.
3. **Preserve `SPEC-0135 R1` visual honesty:**
   - Reuse `modeling-core.mjs` deterministic builders (`buildWorkflowSwimlanes`, `buildInvariantCoverageMatrix`, `buildBehaviorGraph`, `buildHypothesisArena`, `buildLogicalDataModel`) instead of re-implementing ad-hoc heuristics in UI code.
   - Surface missing fields, truncated reads, and unverified quotes explicitly—never smooth over gaps with fake defaults.
   - Use `SendToChatButton` to hand edits or `kb-graph.mjs` mutations back to an agent rather than silently mutating YAML from a read-only view.
4. **Validate before serving:** Prove every inline GraphQL query and TSX transform with `rzm validate views`, then verify in the browser (`rzm serve`).
