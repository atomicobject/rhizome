# Model Workflows, Rules, Data, Behaviors, and Components

Use this reference to author and query the **6 YAML `RECORD` types** under `model/<topic>.yaml` (or `products/<slug>/model/<topic>.yaml`). Prefer `kb-graph.mjs apply` / `link` over hand-editing YAML so IDs, canonical predicates, product scope, and automatic `quote_hash` computation are validated atomically, and use read-only `kb-graph.mjs cite` to inspect or verify passage hashes.

## 1. The 6 YAML `RECORD` Types

All 6 types live in top-level arrays inside any `model/**/*.yaml` file (`items`, `claims`, `rules`, `attributes`, `transitions`, `checks`) and implement `KbGraphRecord & KbEndpoint`:

| Type | YAML Array | Use For |
| --- | --- | --- |
| `KbItem` | `items:` | Workflows, ordered steps, system components, MCP servers, autonomous agents, contracts, entities, behaviors, states, events, commands, policies, options, actors |
| `KbClaim` | `claims:` | Generalized cross-layer assertions, specimens, hypotheses, tensions, decisions, falsifiers, and attributed reified edges (`subjects --[predicate]--> objects`) |
| `KbRule` | `rules:` | Cross-surface invariants, hard requirements, business/review/mapping rules, guardrails, UX constraints, and `modeling_convention` extensions |
| `KbAttribute` | `attributes:` | Logical data model attributes owned by a `Concept` or entity `KbItem`, with explicit typed `referencesEntity` FKs and physical `sourceColumns` |
| `KbTransition` | `transitions:` | Unified Event-Storm / Statechart / TLA+ transitions connecting `behavior`, `fromState`, `event`, `toState`, `emittedBy`, `handledBy`, and `enforces` |
| `KbCheck` | `checks:` | First-class evals, falsifier probes, reconciliations, unit/integration/property tests, and TLA+ proofs with `codeRefs` and `verifiedCommit` |

Reference targets on polymorphic `KbEndpoint` fields match **either** a Markdown spine note's `$fileStem` (e.g., `intake-interview`, `customer`) **or** any record's logical `aoId` (`id:` field in YAML or frontmatter).

## 2. Concrete YAML Examples

### Workflows, Ordered Steps, and Cross-Surface Invariants

```yaml
items:
  - id: wf-intake
    kind: workflow
    name: Client Intake Workflow
    mode: as_is
    actor: Operations
    products: [core]
  - id: step-intake-06
    kind: step
    name: Route failed intake record
    parent: [wf-intake]
    order: 6
    actor: Intake Worker
    handledBy: [comp-intake-api]
    enforces: [INV-NO-SILENT-DROP]
    codeRefs: ["src/intake/router.ts#routeFailure"]
    products: [core]

rules:
  - id: INV-NO-SILENT-DROP
    ruleKind: invariant
    title: No silent drop of failed intakes
    severity: high # critical | high for hard invariants (matches modeling-core.mjs)
    condition: Intake validation or downstream routing fails
    action: Persist dead-letter record and emit alert
    confirmationStatus: confirmed
    appliesToSurfaceKinds: [web_ui, api, mcp_server, agent]
    appliesTo: [wf-intake, step-intake-06]
    codeRefs: ["src/intake/dlq.ts#persistDeadLetter"]
    products: [core]
```

### Operational Reality (`mode: as_is` Workarounds & `kind: specimen`)

Capture manual workarounds and shadow tools (`surfaceKind: manual | email | notes | spreadsheet`) before designing `to_be` workflows, and ground observed-vs-expected gaps as `KbClaim(kind: "specimen")`:

```yaml
items:
  - id: step-intake-shadow-sheet
    kind: step
    name: Log rush intake overrides in shared Ops spreadsheet
    mode: as_is
    parent: [wf-intake]
    order: 7
    actor: Ops Coordinator
    surfaceKind: spreadsheet
    products: [core]
claims:
  - id: clm-spec-intake-workaround
    kind: specimen
    headline: Ops re-keys malformed rush intakes via email and a side spreadsheet instead of the portal
    observed: Coordinators copy failed payloads into email threads and track manual retries in a local spreadsheet
    expected: All failed intakes persist in the dead-letter queue with automated retry tracking
    subjects: [step-intake-shadow-sheet]
    objects: [INV-NO-SILENT-DROP]
    predicate: violates
    evidence: [ops-walkthrough]
    provenance: { source: ops-walkthrough, locator: L42-L49, quote_hash: "sha256:..." }
    products: [core]
```

### Logical Data Model Attributes (Explicit `referencesEntity` FK vs Prose)

Keep typed foreign keys in `referencesEntity`—never bury FK relationships only in `summary` prose so ER builders and collision audits stay exact:

```yaml
attributes:
  - id: attr-order-customer-id
    name: customer_id
    summary: Foreign key linking canonical Order to canonical Customer
    dataType: uuid
    cardinality: many_to_one
    keyRole: foreign_key
    nullable: false
    sensitivity: internal
    sourceSystems: [comp-legacy-erp, comp-billing-crm]
    sourceColumns: ["ERP_ORD.CUST_NO", "CRM_DEAL.ACCOUNT_ID"]
    owner: [order]                # resolves Markdown Concept concepts/order.md or entity KbItem
    referencesEntity: [customer]  # explicit typed FK to concepts/customer.md
    products: [core]
```

### MCP Servers, Autonomous Agents, Migration Components, and Behaviors (Event-Storm / Statechart / TLA+)

Distinguish **MCP tool servers** (`surfaceKind: mcp_server`, `protocol`, `authScheme`) from **autonomous agents** (`surfaceKind: agent`, `autonomy`, `humanGate`, `guidanceRefs`):

```yaml
items:
  - id: comp-order-mcp
    kind: component
    subkind: mcp_server
    name: Order MCP Server
    surfaceKind: mcp_server
    protocol: mcp-stdio
    authScheme: oauth2-scoped
    enforces: [INV-NO-SILENT-DROP]
    concept: [order]
    codeRefs: ["cmd/order-mcp/server.go"]
    products: [core]
  - id: comp-triage-agent
    kind: component
    subkind: autonomous_agent
    name: Intake Triage Agent
    surfaceKind: agent
    autonomy: supervised
    humanGate: "Requires human approval before refund > $500"
    guidanceRefs: ["agents/triage-policy.md"]
    dependsOn: [comp-order-mcp]
    enforces: [INV-NO-SILENT-DROP]
    products: [core]
  - id: beh-order-fsm
    kind: behavior
    name: Order Approval State Machine
    lifecycleStates: [Pending, Approved, DeadLettered]
    formalSpecRefs: ["specs/Order.tla"]
    products: [core]
  - id: st-pending
    kind: state
    name: Pending
    parent: [beh-order-fsm]
    products: [core]
  - id: st-approved
    kind: state
    name: Approved
    parent: [beh-order-fsm]
    products: [core]
  - id: ev-approve-order
    kind: event
    name: ApproveOrder
    parent: [beh-order-fsm]
    products: [core]

transitions:
  - id: tr-order-approve
    transitionKind: state_transition
    name: Approve pending order
    guard: "order.status == Pending && !intakeFailed"
    effect: "order.status = Approved"
    behavior: [beh-order-fsm]
    fromState: [st-pending]
    event: [ev-approve-order]
    toState: [st-approved]
    emittedBy: [comp-triage-agent]
    handledBy: [comp-order-mcp]
    enforces: [INV-NO-SILENT-DROP]
    products: [core]

checks:
  - id: chk-order-tla
    checkKind: tla_proof
    title: Order FSM TLA+ no-silent-drop proof
    method: TLC model check
    evalStatus: passing
    latestRun: "2026-12-04"
    verifiedCommit: abc1234
    formalSpecRef: "specs/Order.tla#InvNoSilentDrop"
    codeRefs: ["specs/Order.tla", "specs/Order.cfg"]
    subjects: [beh-order-fsm, comp-order-mcp]
    verifies: [INV-NO-SILENT-DROP]
    products: [core]
```

## 3. Writing Safely with `kb-graph.mjs`

```bash
# Upsert one or more records idempotently by id (inline JSON or path to a JSON file; quote_hash computes automatically)
node .rhizome/modules/ao-kb/scripts/kb-graph.mjs apply \
  --file model/intake.yaml \
  --input '{"items":[{"id":"wf-intake","kind":"workflow","name":"Client Intake Workflow"}]}'

# Create a validated reified KbClaim edge (canonical predicate enforced; auto-computes quote_hash when --source/--locator are given)
node .rhizome/modules/ao-kb/scripts/kb-graph.mjs link \
  --file model/intake.yaml \
  --id=clm-f06-violates-inv \
  --from step-intake-06 \
  --predicate violates \
  --to INV-NO-SILENT-DROP \
  --headline "Step 06 silently drops malformed intake records" \
  --source intake-interview \
  --locator L12-L18

# Read-only: resolve a passage and compute (or verify with --expected-hash) its AO SHA-256 quote_hash
node .rhizome/modules/ao-kb/scripts/kb-graph.mjs cite \
  --source intake-interview \
  --locator L12-L18
```

For legacy `locator_scheme: timestamp` sources backed by a raw `.md`/`.txt` transcript, raw timestamp spans stay `unsupported`, while passing explicit `L<start>-L<end>` line spans to `kb-graph.mjs cite`/`apply` resolves the underlying transcript lines and computes a verified SHA-256 `quote_hash`.

To record full speaker metadata (`speaker`, `speaker_role`, `extracted_by`) alongside `source` and `locator`, pass the `provenance` block in `kb-graph.mjs apply`; `quote_hash` computes automatically.

## 4. Validated Read Queries for Modeled Layers

### Inspect components, enforced rules, and code traceability

```graphql
query InspectComponents {
  kbItem(filters: [
    { field: "kind", op: eq, value: "component" },
    { field: "surfaceKind", op: eq, value: "mcp_server" }
  ], first: 50) {
    aoId name subkind surfaceKind protocol authScheme autonomy humanGate guidanceRefs codeRefs notePath
    enforces { aoId title ruleKind severity }
    dependsOn { __typename ... on KbEndpoint { aoId } ... on Node { title } }
  }
}
```

### Inspect logical data model attributes and foreign keys

```graphql
query InspectDataModel {
  kbAttribute(first: 100) {
    aoId name dataType cardinality keyRole nullable sensitivity sourceSystems sourceColumns notePath
    ownerIds
    owner { __typename ... on KbEndpoint { aoId } ... on Node { title ref { notePath } } }
    referencesEntityIds
    referencesEntity { __typename ... on KbEndpoint { aoId } ... on Node { title ref { notePath } } }
  }
}
```

### Inspect transitions and TLA+ / verification checks

```graphql
query InspectBehaviorAndChecks {
  kbTransition(first: 100) {
    aoId transitionKind name guard effect notePath
    behavior { aoId name formalSpecRefs }
    fromState { __typename ... on KbEndpoint { aoId } ... on Node { title } }
    event { __typename ... on KbEndpoint { aoId } ... on Node { title } }
    toState { __typename ... on KbEndpoint { aoId } ... on Node { title } }
    handledBy { __typename ... on KbEndpoint { aoId } ... on Node { title } }
    enforces { aoId title severity }
  }
  kbCheck(first: 100) {
    aoId checkKind title method evalStatus latestRun verifiedCommit formalSpecRef codeRefs notePath
    subjects { __typename ... on KbEndpoint { aoId } ... on Node { title } }
    verifies { __typename ... on KbEndpoint { aoId } ... on Node { title } }
  }
}
```
