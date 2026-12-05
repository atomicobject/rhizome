// Serves a disposable copy of a synthetic AO KB fixture with the ao-kb starter
// installed, for the AO KB specs (playwright.ao-kb.config.ts). It installs the
// starter through ordinary `rzm init`, exactly as the setup skill does, adds the
// includes the setup skill names, refreshes bindings, indexes, and serves.
//
// The fixture is the first argument, relative to the repository root
// (default testdata/ao-kb/booking). Below AO schemaVersion 8, as in
// testdata/ao-kb-legacy, the knowledge-only route needs no model intermediate.
// The product fixture selects the product its checked intermediate was captured for.
import { spawn, spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

import { refresh } from "../../pkg/app/cli/init/templates/starters/ao-kb/module/bindings/publish.mjs";
import { hash } from "../../pkg/app/cli/init/templates/starters/ao-kb/module/bindings/runtime.mjs";

const repoRoot = process.env.RHIZOME_REPO_ROOT;

const port = process.env.RHIZOME_E2E_PORT;

if (!repoRoot || !port) {
  throw new Error(
    "RHIZOME_REPO_ROOT and RHIZOME_E2E_PORT are required; playwright.ao-kb.config.ts sets both",
  );
}

const scratch = fs.mkdtempSync(path.join(os.tmpdir(), "rhizome-ao-kb-e2e-"));

const fixture = process.argv[2] || "testdata/ao-kb/booking";

const isNative = fixture === "native";

const legacy = path.basename(fixture) === "ao-kb-legacy";

const vault = path.join(scratch, isNative ? "ao-kb-native" : path.basename(fixture));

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

if (isNative) {
  fs.mkdirSync(vault, { recursive: true });
} else {
  fs.cpSync(path.join(repoRoot, fixture), vault, { recursive: true });
}

if (fixture === "testdata/ao-kb/booking") {
  const features = path.join(vault, "artifacts/_assets/_model/features.yaml");

  fs.writeFileSync(
    features,
    fs
      .readFileSync(features, "utf8")
      .replace(
        "    t: Book an appointment\n",
        "    t: Book an appointment\n    gated_by: eligibility-question-specific\n",
      ),
  );
  fs.writeFileSync(
    path.join(vault, "artifacts/_assets/_model/questions.yaml"),
    "questions:\n  - q: eligibility-question-specific\n    text: Check the referral\n    gates: ['feature:FEAT-book']\n  - q: eligibility-question-old\n    text: Older eligibility question\n    gates: ['feature:FEAT-book']\n",
  );
  fs.writeFileSync(
    path.join(vault, "artifacts/_assets/_model/scope-questions.yaml"),
    "questions:\n  - id: SC-keep\n    q: Keep booking as it is?\n  - id: SC-plan\n    q: Keep the plan?\n    decision: Keep it\n    touches: ['feature:FEAT-book']\n",
  );
}

if (fixture === "testdata/ao-kb-product/account") {
  const model = path.join(vault, "products/alpha/artifacts/_assets/_model");
  const features = path.join(model, "features.yaml");

  for (const relativePath of ["assertions/selected.md", "assertions/alpha/selected.md"]) {
    const decision = path.join(vault, relativePath);
    fs.writeFileSync(
      decision,
      fs.readFileSync(decision, "utf8").replace("id:", "kind: decision\nid:"),
    );
  }

  fs.writeFileSync(
    features,
    fs
      .readFileSync(features, "utf8")
      .replace("t: Alpha feature\n", "t: Alpha feature\n    products: [beta]\n"),
  );

  for (const product of ["alpha", "beta"]) {
    fs.writeFileSync(
      path.join(vault, `products/${product}/decisions.md`),
      `# Decisions\n\n## 2026-11-02 - ${product} decision entry\n\n**Why:** ${product === "alpha" ? "[[assertions/selected.md]]" : "Synthetic beta rationale"}\n`,
    );
  }

  fs.writeFileSync(
    path.join(vault, "artifacts/01_define/alpha/definition-briefing-alpha.md"),
    "---\nname: Definition briefing for alpha\nartifactType: definition-briefing\nproducts: [alpha]\n---\nSynthetic briefing.\n",
  );
  fs.writeFileSync(
    path.join(vault, ".kb/curation/_conflicts.md"),
    "# Conflict Registry\n\n## Entries\n\n### cf-002: Distinct selected claims\n\n- **Assertions**: [[a-selected]], [[a-selected-alpha]]\n- **State**: open\n- **Impact**: blocking\n",
  );
  fs.writeFileSync(
    path.join(model, "story-map.yaml"),
    "releases:\n  - key: R1\n    name: Alpha release\n",
  );
  fs.writeFileSync(
    path.join(model, "scope-questions.yaml"),
    "questions:\n  - id: SC-open\n    q: Open Alpha question\n  - id: SC-decided\n    q: Decided Alpha question\n    decision: Keep the existing scope\n",
  );
}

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
    "ao-kb",
    "--agents",
    "claude",
    "--search",
    "off",
    "--binary-manager",
    "external",
  ],
  vault,
);

// Discovery skips hidden directories unless an include names the path (the setup skill's step).
const config = path.join(vault, ".rhizome", "config.yml");

if (isNative) {
  fs.mkdirSync(path.join(vault, "sources"), { recursive: true });
  fs.mkdirSync(path.join(vault, "model"), { recursive: true });

  fs.writeFileSync(
    path.join(vault, "sources/audit-notes.md"),
    `---
id: src-audit-01
name: Audit Notes
headline: Cross-surface invariant audit notes
---
# Audit Notes

Observed retry path dropping malformed intake payloads on MCP server.
`,
  );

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

  // Zero-ceremony native vault: no refresh-bindings, no selection.json, and no
  // manual model/**/*.yaml in notes.includes. Plain `rzm index` automatically
  // discovers static RECORD paths from modeling.graphql and views infer native mode.
} else {
  // Each schema-8 fixture's checked AO intermediate, captured by the starter's adapter.
  const INTERMEDIATES = {
    "testdata/ao-kb/booking": "testdata/ao-kb/model-intermediate.json",
    "testdata/ao-kb-product/account": "testdata/ao-kb-product/intermediate.json",
  };

  const intermediate = legacy
    ? undefined
    : JSON.parse(fs.readFileSync(path.join(repoRoot, INTERMEDIATES[fixture]), "utf8"));

  const product = intermediate?.context.product ?? null;

  // Hidden curation documents need their own include (SPEC-0135 R2).
  const includes = [
    "**/*.md",
    ".kb/curation/*.md",
    ...new Set(intermediate?.sources.map((source) => source.path)),
  ];

  fs.appendFileSync(config, `\nnotes:\n  includes: ${JSON.stringify(includes)}\n`);

  process.env.RZM = rzm;

  const refreshOptions = {
    root: fs.realpathSync(vault),
    directory: path.join(vault, ".rhizome/modules/ao-kb/bindings"),
    selection: { formatVersion: 1, accountRoot: ".", product, toolkit: null },
  };

  const OWNERSHIP = ".rhizome/source-ownership.yml";

  // CI uses the checked AO intermediate, with the production renderer and publisher. Refresh lifts
  // the starter's ownership declaration before it exports; the live adapter would hash the file as
  // it is then, but the product capture predates the lift, so the stand-in hashes it the same way.
  if (intermediate)
    refreshOptions.exportModel = async (root) => {
      const ir = structuredClone(intermediate);
      const file = path.join(root, OWNERSHIP);

      for (const input of ir.inputs)
        if (input.path === OWNERSHIP)
          input.hash = fs.existsSync(file) ? hash(fs.readFileSync(file)) : null;

      return ir;
    };

  await refresh(refreshOptions);
}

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
