# Model Workflows, Rules, Data, Behaviors, and Components

Start with the command that prints every record kind, its fields and links, the allowed values, and an example of each. It reads the validator's own tables, so there is no need to open the script or the ontology:

```bash
node .rhizome/modules/kb/scripts/kb-graph.mjs schema
```

Write the YAML records with `kb-graph.mjs apply` or `link` rather than by hand, so ids, links, predicates, product scope and `quote_hash` are checked together.

## 1. Choose the Record

| YAML array | Use for |
| --- | --- |
| `items:` | Workflows, ordered steps, components, MCP servers, autonomous agents, contracts, entities, behaviors, states, events, commands, policies, options, actors |
| `claims:` | Specimens, hypotheses, tensions, decisions, follow-ups, falsifiers, and attributed links between records (`subjects --[predicate]--> objects`) |
| `rules:` | Invariants, hard requirements, business, review and mapping rules, guardrails, UX constraints, and `modeling_convention` extensions |
| `attributes:` | Data model attributes owned by a `Concept` or an entity item |
| `transitions:` | Event-Storm, statechart and TLA+ transitions |
| `checks:` | Evals, falsifier probes, reconciliations, tests and TLA+ proofs |

### Keep facts and proposals separate

Model the narrowest supported proposition. If only the goal is agreed, keep the proposed implementation in a separate option or hypothesis. Leave a suggested grader off the agreed check's `graderKind`. A report that two records are linked does not establish a physical foreign key, cardinality or nullability. Verify those details against a schema or code before asserting them. Keep a proposed check distinct from an observed result.

## 2. What Each Kind Is For

- **As-is reality.** Before you design a `to_be` workflow, record the manual workarounds as steps with `mode: as_is` and a `surfaceKind` of `manual`, `email`, `notes` or `spreadsheet`. Record the gap as a `specimen` with what was `observed` and what was `expected`, linked by `predicate: violates` to the rule it breaks.
- **Rules.** Give a hard invariant `severity: critical` or `high`. List the surfaces it must hold on in `appliesToSurfaceKinds` (`web_ui`, `api`, `mcp_server`, `agent`), so the coverage audit can name the ones that miss it.
- **Tool servers and agents.** Both are components. A tool server has `surfaceKind: mcp_server` with `protocol` and `authScheme`. An agent has `surfaceKind: agent` with `autonomy`, `humanGate` and `guidanceRefs`.
- **Foreign keys.** Put them in `referencesEntity`, not only in `summary`, or the data model views and collision audits cannot see them. `owner` names a concept note or an entity item. Physical columns go in `sourceColumns` (`["ERP_ORD.CUST_NO"]`).
- **Behaviors.** States and events are items whose `parent` is the behavior. A transition links `behavior`, `fromState`, `event` and `toState`, with `emittedBy` and `handledBy` for the components involved.
- **Code and proofs.** Trace to code with `codeRefs` (`"src/intake/router.ts#routeFailure"`). A check that passed records `latestRun` and `verifiedCommit`.

### Follow-ups (`kind: follow-up`)

A follow-up is a commitment made in a meeting or thread: a person or team says they will do a concrete thing, or accepts a request (the recipient owns it). Hopes, ideas, and questions nobody takes stay assertions.

Require evidence of both acceptance and identity. “Caller B: I’ll verify the import” establishes the action. A likely match from a roster or technical role cannot establish the actor. Keep “Caller B” in provenance, record the action as an Assertion and leave ownership open. Do not create a placeholder actor or put a guessed name in the headline, participants or `owner`. Once a reliable mapping or explicit confirmation identifies the speaker, cite it alongside the commitment and file the follow-up once.

Keep all follow-ups in one file, such as `model/delivery/follow-ups.yaml`:

- `id` is `fu-<source code>-<slug from meaning>`. The `headline` has owner, verb and object in the present tense.
- `owner` is the actor ids of who commits, always a list.
- `due` is resolved from the source date: "tomorrow" on a December 8 call is `"2026-12-09"`. Use `when` only if there is no date.
- `validFrom` is the day it was promised. `closedOn` is the date of the closing evidence.
- `subjects` are the questions, milestones, decisions and risks it advances. `evidence` is the assertions from the same passage.
- `ticket` is a tracker key once filed. `legacyIds` holds a migrated tool's follow-up ids.

`provenance.speaker` is who commits, not who asked. Close a follow-up only on evidence (`references/curate.md` §1). Never store "overdue": readers compute it from `due` and `status: open` (`references/inquire.md` §6).

Give each person actor an `organization` (the organization actor's ID) so the views group owners by organization. Tag the vault's own organization `home`; the views list what other organizations owe ahead of what the home organization owes:

```yaml
items:
  - id: act-org-acme
    kind: actor
    subkind: org
    name: "Acme Consulting (Acme)"   # a trailing parenthetical is the short name rows show
    tags: [home]
  - id: act-sam-lee
    kind: actor
    subkind: person
    name: "Sam Lee"
    organization: act-org-northwind
```

## 3. Writing Safely with `kb-graph.mjs`

```bash
# Add records, or replace whole records that have the same id (inline JSON or a JSON file path; quote_hash computes automatically)
node .rhizome/modules/kb/scripts/kb-graph.mjs apply \
  --file model/intake.yaml \
  --input '{"items":[{"id":"wf-intake","kind":"workflow","name":"Client Intake Workflow"}]}'

# Create a validated reified KbClaim edge (canonical predicate enforced; auto-computes quote_hash when --source/--locator are given)
node .rhizome/modules/kb/scripts/kb-graph.mjs link \
  --file model/intake.yaml \
  --id=clm-f06-violates-inv \
  --from step-intake-06 \
  --predicate violates \
  --to INV-NO-SILENT-DROP \
  --headline "Step 06 silently drops malformed intake records" \
  --source intake-interview \
  --locator L12-L18

# Read-only: resolve a passage and compute (or verify with --expected-hash) its SHA-256 quote_hash
node .rhizome/modules/kb/scripts/kb-graph.mjs cite \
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
    kbId name subkind surfaceKind protocol authScheme autonomy humanGate guidanceRefs codeRefs notePath
    enforces { kbId title ruleKind severity }
    dependsOn { __typename ... on KbEndpoint { kbId } ... on Node { title } }
  }
}
```

### Inspect logical data model attributes and foreign keys

```graphql
query InspectDataModel {
  kbAttribute(first: 100) {
    kbId name dataType cardinality keyRole nullable sensitivity sourceSystems sourceColumns notePath
    ownerIds
    owner { __typename ... on KbEndpoint { kbId } ... on Node { title ref { notePath } } }
    referencesEntityIds
    referencesEntity { __typename ... on KbEndpoint { kbId } ... on Node { title ref { notePath } } }
  }
}
```

### Inspect transitions and TLA+ / verification checks

```graphql
query InspectBehaviorAndChecks {
  kbTransition(first: 100) {
    kbId transitionKind name guard effect notePath
    behavior { kbId name formalSpecRefs }
    fromState { __typename ... on KbEndpoint { kbId } ... on Node { title } }
    event { __typename ... on KbEndpoint { kbId } ... on Node { title } }
    toState { __typename ... on KbEndpoint { kbId } ... on Node { title } }
    handledBy { __typename ... on KbEndpoint { kbId } ... on Node { title } }
    enforces { kbId title severity }
  }
  kbCheck(first: 100) {
    kbId checkKind title method evalStatus latestRun verifiedCommit formalSpecRef codeRefs notePath
    subjects { __typename ... on KbEndpoint { kbId } ... on Node { title } }
    verifies { __typename ... on KbEndpoint { kbId } ... on Node { title } }
  }
}
```
