// Serves a disposable standalone `kb` vault initialized with `rzm init --addons kb`,
// for the KB Playwright specs (playwright.kb.config.ts). Seeds both the Markdown
// evidence spine (sources/, concepts/, assertions/, artifacts/) and native YAML
// graph records (model/*.yaml), indexes via plain `rzm index`, and serves via `rzm serve`.
import { spawn, spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

const repoRoot = process.env.RHIZOME_REPO_ROOT;

const port = process.env.RHIZOME_E2E_PORT;

if (!repoRoot || !port) {
  throw new Error(
    "RHIZOME_REPO_ROOT and RHIZOME_E2E_PORT are required; playwright.kb.config.ts sets both",
  );
}

const scratch = fs.mkdtempSync(path.join(os.tmpdir(), "rhizome-kb-e2e-"));

const vault = path.join(scratch, "kb-native");

const rzm = path.join(scratch, "rzm");

process.on("exit", () => {
  if (fs.existsSync(rzm))
    spawnSync(rzm, ["stop", "--vault", vault], {
      cwd: vault,
      env: { ...process.env, RZM_SKIP_REPO_DELEGATE: "1" },
      stdio: "ignore",
      timeout: 10000,
    });
  fs.rmSync(scratch, { recursive: true, force: true });
});

fs.mkdirSync(vault, { recursive: true });

const goEnv = {
  GOCACHE: process.env.GOCACHE || path.join(repoRoot, ".gocache"),
  GOMODCACHE: process.env.GOMODCACHE || path.join(repoRoot, ".gomodcache"),
  GOTMPDIR: process.env.GOTMPDIR || path.join(repoRoot, ".gotmp"),
  RZM_SKIP_REPO_DELEGATE: "1",
};

for (const dir of [goEnv.GOCACHE, goEnv.GOMODCACHE, goEnv.GOTMPDIR])
  fs.mkdirSync(dir, { recursive: true });

const run = (cmd, args, cwd = repoRoot) => {
  const result = spawnSync(cmd, args, { cwd, env: { ...process.env, ...goEnv }, stdio: "inherit" });

  if (result.status !== 0) process.exit(result.status ?? 1);
};

if (!process.env.RHIZOME_E2E_SKIP_WEB_BUILD)
  run("npm", ["run", "build"], path.join(repoRoot, "web"));

// e2efake trusts the scratch vault's module views without writing a record into
// the person's trust store, which follows the operating-system account home.
run("go", ["build", "-mod=vendor", "-tags", "fts5 e2efake webui", "-o", rzm, "."]);

run("git", ["init", "-q"], vault);

run(
  rzm,
  [
    "init",
    "--workflow",
    "none",
    "--addons",
    "kb",
    "--agents",
    "claude",
    "--search",
    "off",
    "--binary-manager",
    "external",
  ],
  vault,
);

for (const dir of ["sources", "concepts", "assertions", "artifacts", "model", "areas"])
  fs.mkdirSync(path.join(vault, dir), { recursive: true });

fs.writeFileSync(
  path.join(vault, "areas/orders.md"),
  `---
id: area-orders
---
# Orders
`,
);

fs.writeFileSync(
  path.join(vault, "areas/intake.md"),
  `---
id: area-intake
parent: "[[areas/orders.md]]"
concepts: ["[[concepts/order-intake.md]]"]
---
# Intake
`,
);

// Markdown evidence spine notes
fs.writeFileSync(
  path.join(vault, "sources/audit-notes.md"),
  `---
id: src-audit-01
name: Audit Notes
headline: Cross-surface invariant audit notes
kind: note
sourceDate: "2026-12-01"
---
# Audit Notes

Observed retry path dropping malformed intake payloads on MCP server.
`,
);

fs.writeFileSync(
  path.join(vault, "concepts/account.md"),
  `---
id: c-account
name: Account
headline: Billing account owning intake orders
abstract: Customer billing account participating in the logical data model.
---
# Account

Represents the customer billing account that owns intake orders.
`,
);

fs.writeFileSync(
  path.join(vault, "concepts/order-intake.md"),
  `---
id: c-order-intake
name: Order Intake
headline: Intake pipeline across web UI and MCP server
abstract: End-to-end order intake flow spanning web UI capture and MCP persistence.
---
# Order Intake

Coordinates order intake capture, schema validation, and persistence.

## Related Concepts

- [[concepts/account.md]]
`,
);

fs.writeFileSync(
  path.join(vault, "assertions/mcp-retries-need-dlq.md"),
  `---
id: a-mcp-dlq
headline: Failed MCP retries require a dead-letter queue for ops triage
kind: finding
confidence: high
status: active
updatedAt: "2026-12-04"
---
# Failed MCP retries require a dead-letter queue for ops triage

Observed failures in [[concepts/order-intake.md]] show malformed payloads are silently dropped on retry unless routed to a dead-letter queue.

## Sources

- [[sources/audit-notes.md]]
`,
);

fs.writeFileSync(
  path.join(vault, "artifacts/intake-brief.md"),
  `---
id: art-intake-brief
name: Order Intake Brief
headline: Working summary of order intake reliability
artifactType: brief
status: draft
supported_by:
  - "[[assertions/mcp-retries-need-dlq.md]]"
---
# Order Intake Brief

Summary for [[concepts/order-intake.md]] grounded in [[assertions/mcp-retries-need-dlq.md]].
`,
);

// Native YAML graph model records
fs.writeFileSync(
  path.join(vault, "model/coverage.yaml"),
  `items:
  - id: comp-web
    kind: component
    name: Intake Web App
    surfaceKind: web_ui
    enforces: [INV-COVERED, INV-ASSUMED]
  - id: comp-mcp
    kind: component
    name: Order MCP Server
    surfaceKind: mcp_server
    enforces: [INV-COVERED, INV-PARTIAL, INV-MCP-ONLY, INV-VIOLATED, INV-ASSUMED]
  - id: beh-intake
    kind: behavior
    name: Intake State Machine
    lifecycleStates: [draft, submitted]
  - id: st-draft
    kind: state
    name: Draft
    parent: [beh-intake]
  - id: st-submitted
    kind: state
    name: Submitted
    parent: [beh-intake]
  - id: st-archived
    kind: state
    name: Archived
    parent: [beh-intake]
  - id: evt-intake-submitted
    kind: event
    name: IntakeSubmitted
    parent: [beh-intake]
  - id: wf-order-intake
    kind: workflow
    name: Order Intake Flow
    mode: as_is
    summary: End-to-end order submission from ops form into MCP persistence.
  - id: step-enter-intake
    kind: step
    name: Capture order intake
    order: 1
    mode: as_is
    actor: Ops Specialist
    parent: [wf-order-intake]
    handledBy: [comp-web]
    enforces: [INV-COVERED]
  - id: step-validate-mcp
    kind: step
    name: Validate and persist order
    order: 2
    mode: to_be
    actor: Intake Pipeline
    parent: [wf-order-intake]
    handledBy: [comp-mcp]
    enforces: [INV-PARTIAL]
  - id: ent-customer
    kind: entity
    name: Customer
    canonicalKey: customer_id
  - id: ent-order
    kind: entity
    name: Order
    canonicalKey: order_id

attributes:
  - id: attr-account-id
    name: account_id
    dataType: uuid
    keyRole: pk
    nullable: false
    owner: [c-account]
  - id: attr-account-tier
    name: billing_tier
    dataType: string
    nullable: false
    owner: [account]
  - id: attr-customer-id
    name: customer_id
    dataType: uuid
    keyRole: pk
    nullable: false
    owner: [ent-customer]
  - id: attr-order-id
    name: order_id
    dataType: uuid
    keyRole: pk
    nullable: false
    owner: [ent-order]
  - id: attr-order-customer-id
    name: customer_id
    dataType: uuid
    keyRole: fk
    cardinality: many_to_one
    nullable: false
    owner: [ent-order]
    referencesEntity: [ent-customer]
  - id: attr-order-account-id
    name: account_id
    dataType: uuid
    keyRole: fk
    cardinality: many_to_one
    nullable: false
    owner: [ent-order]
    referencesEntity: [c-account]
  - id: attr-order-status
    name: status
    dataType: string
    nullable: false
    owner: [ent-order]

transitions:
  - id: tr-submit-order
    transitionKind: state_transition
    name: Submit validated intake
    behavior: [beh-intake]
    fromState: [st-draft]
    event: [evt-intake-submitted]
    toState: [st-submitted]
    guard: idempotencyKey != null
    effect: Persists intake order with audit timestamp
    handledBy: [comp-mcp]
    enforces: [INV-COVERED]

rules:
  - id: INV-COVERED
    ruleKind: invariant
    title: Require idempotency key on submission
    severity: high
    appliesToSurfaceKinds: [web_ui, mcp_server]
  - id: INV-PARTIAL
    ruleKind: invariant
    title: Validate schema before persistence
    severity: critical
    appliesToSurfaceKinds: [web_ui, mcp_server]
  - id: INV-MCP-ONLY
    ruleKind: guardrail
    title: Bound MCP tool payload size
    severity: medium
    appliesToSurfaceKinds: [mcp_server]
  - id: INV-VIOLATED
    ruleKind: invariant
    title: No silent drop of failed intakes
    severity: critical
    appliesToSurfaceKinds: [mcp_server]
  - id: INV-ASSUMED
    ruleKind: business_rule
    title: Record audit timestamp on mutation
    severity: low

checks:
  - id: chk-idempotency
    checkKind: integration_test
    title: Idempotency key integration test
    evalStatus: passing
    verifies: [INV-COVERED]
  - id: chk-mcp-size
    checkKind: unit_test
    title: MCP payload limit unit test
    evalStatus: passing
    verifies: [INV-MCP-ONLY]

claims:
  - id: clm-silent-drop
    kind: relation
    headline: Retry path drops malformed payloads
    statement: Failed MCP intake retries drop malformed payloads without dead-lettering.
    predicate: violates
    status: active
    severity: critical
    subjects: [comp-mcp]
    objects: [INV-VIOLATED]
    evidence: [audit-notes]
  - id: clm-step-capture-grounded
    kind: assertion
    headline: Ops specialists capture intake orders via web UI
    statement: Ops specialists submit order payloads in Intake Web App before MCP persistence.
    predicate: supports
    status: active
    subjects: [step-enter-intake]
    evidence: [audit-notes]
`,
);

fs.writeFileSync(
  path.join(vault, "model/steering.yaml"),
  `claims:
  - id: clm-risk-erp-ids
    kind: tension
    subkind: risk
    headline: Q3 cutover slips 3 weeks because ERP exports lack stable customer IDs
    statement: If legacy ERP exports omit deterministic customer IDs, duplicate accounts will block UAT sign-off.
    severity: high
    status: open
    attestation: human-stated
    sensitivity: team-only
    provenance:
      speaker: Drew Colthorp
      speaker_role: engineering-lead
  - id: clm-tension-retry-queue
    kind: tension
    headline: Dead-letter queue ownership is split between MCP server and ops dashboard
    statement: Ops wants visibility into malformed payloads before retrying, while MCP server currently drops them silently.
    severity: medium
    status: open
    subjects: [comp-mcp]
    evidence: [audit-notes]
  - id: clm-hyp-dlq-replay
    kind: hypothesis
    subkind: opportunity
    headline: Batch dead-letter replay cuts manual ops triage time in half
    statement: Grouping malformed payloads by schema error code lets ops replay fixed batches in one review pass.
    status: open
    subjects: [comp-web]
    evidence: [audit-notes]
  - id: clm-dec-guided-intake
    kind: decision
    predicate: chooses
    headline: Ship a Guided Increment intake form for ops review before automating retries
    statement: Use Guided Increment with ops staff reacting to a structured dead-letter queue UI before building automated retry heuristics.
    status: active
    decidedOn: "2026-12-05"
    deciders: [Drew Colthorp, Ops Lead]
    reopeningCondition: Manual review volume exceeds 20 failed intakes per week.
    subjects: [comp-web]
    objects: [clm-tension-retry-queue]
    evidence: [audit-notes]
  - id: clm-dec-legacy-cron
    kind: decision
    predicate: chooses
    headline: Poll legacy cron every 60 seconds for failed intakes
    statement: Superseded polling approach replaced by the Guided Increment dead-letter UI.
    status: superseded
    decidedOn: "2026-11-10"
    subjects: [comp-web]
`,
);

// Zero-ceremony standalone KB vault: no refresh-bindings, no uv, no selection.json,
// and no manual model/**/*.yaml in notes.includes. Plain `rzm index` automatically
// discovers static RECORD paths from modeling.graphql.
run(rzm, ["index", "--vault", vault]);

const server = spawn(rzm, ["serve", "--host", "127.0.0.1", "--port", port, "--vault", vault], {
  cwd: repoRoot,
  env: { ...process.env, ...goEnv },
  stdio: "inherit",
});

for (const signal of ["SIGINT", "SIGTERM"]) process.on(signal, () => server.kill(signal));

await new Promise((resolve, reject) => {
  server.once("error", reject);
  server.once("exit", (code) => {
    process.exitCode = code || 0;
    resolve();
  });
});
