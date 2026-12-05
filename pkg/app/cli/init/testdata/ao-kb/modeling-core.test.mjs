import { test, describe } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { dirname, resolve } from "node:path";

import {
  CANONICAL_PREDICATES,
  ITEM_KINDS,
  CLAIM_KINDS,
  RULE_KINDS,
  CHECK_KINDS,
  SEVERITY_RANK,
  DIAGNOSTIC_CODE_PRIORITY,
  isRestrictedSensitivity,
  normalizeAudience,
  scrubAllSourceReferences,
  filterSnapshotForClient,
  filterSnapshotByScope,
  resolveRecordProductScope,
  inSelectedProductScope,
  recordInSelectedProduct,
  buildWorkflowSwimlanes,
  buildBehaviorGraph,
  buildNativeSystemMap,
  buildInvariantCoverageMatrix,
  buildHypothesisArena,
  buildLogicalDataModel,
  buildThinIceReport,
  buildJudgePacket,
} from "../../templates/starters/ao-kb/module/scripts/lib/modeling-core.mjs";

const __dirname = dirname(fileURLToPath(import.meta.url));
const CORE_PATH = resolve(
  __dirname,
  "../../templates/starters/ao-kb/module/scripts/lib/modeling-core.mjs",
);

describe("modeling-core vocabulary and browser safety", () => {
  test("exports the exact 20 canonical active-voice predicates and schema kind vocabularies", () => {
    assert.deepEqual(CANONICAL_PREDICATES, [
      "supports",
      "challenges",
      "contradicts",
      "supersedes",
      "refines",
      "falsifies",
      "annotates",
      "blocks",
      "resolves",
      "chooses",
      "rejects",
      "competes_with",
      "enforces",
      "violates",
      "depends_on",
      "maps_to",
      "owns",
      "triggers",
      "implements",
      "verifies",
    ]);
    assert.equal(CANONICAL_PREDICATES.length, 20);
    assert.ok(ITEM_KINDS.includes("workflow"));
    assert.ok(ITEM_KINDS.includes("step"));
    assert.ok(ITEM_KINDS.includes("component"));
    assert.ok(CLAIM_KINDS.includes("tension"));
    assert.ok(CLAIM_KINDS.includes("decision"));
    assert.ok(RULE_KINDS.includes("invariant"));
    assert.ok(CHECK_KINDS.includes("tla_proof"));
    assert.ok(SEVERITY_RANK.critical > SEVERITY_RANK.high);
    assert.ok(SEVERITY_RANK.high > SEVERITY_RANK.medium);
    assert.ok(SEVERITY_RANK.medium > SEVERITY_RANK.low);
  });

  test("contains zero node:* imports so it remains browser-safe", async () => {
    const source = await readFile(CORE_PATH, "utf8");
    assert.equal(/from\s+["']node:/.test(source), false);
    assert.equal(/require\s*\(\s*["']node:/.test(source), false);
  });
});

describe("inSelectedProductScope", () => {
  const registered = ["alpha", "beta"];

  test("isolates products/<slug>/model/... paths from sibling products while admitting shared model/...", () => {
    const alphaYaml = { aoId: "wf-a", notePath: "products/alpha/model/workflows.yaml" };
    const betaYaml = { aoId: "wf-b", ref: { notePath: "products/beta/model/workflows.yaml" } };
    const sharedYaml = { aoId: "wf-shared", notePath: "model/workflows.yaml" };

    assert.equal(inSelectedProductScope(alphaYaml, "alpha", registered), true);
    assert.equal(inSelectedProductScope(alphaYaml, "beta", registered), false);
    assert.equal(inSelectedProductScope(betaYaml, "alpha", registered), false);
    assert.equal(inSelectedProductScope(betaYaml, "beta", registered), true);
    assert.equal(inSelectedProductScope(sharedYaml, "alpha", registered), true);
    assert.equal(inSelectedProductScope(sharedYaml, "beta", registered), true);
  });

  test("recognizes <dir>/<slug>/... spine notes and products[] tags", () => {
    const flatAlpha = { path: "assertions/alpha/a-1.md" };
    const flatBeta = { path: "assertions/beta/a-2.md" };
    const nestedArtifactBeta = { path: "artifacts/briefs/beta/launch.md" };
    const taggedAlpha = { notePath: "model/rules.yaml", products: ["alpha"] };
    const wildcardShared = { notePath: "model/rules.yaml", products: ["*"] };
    const emptyTagsShared = { notePath: "model/rules.yaml", products: [] };

    assert.equal(inSelectedProductScope(flatAlpha, "alpha", registered), true);
    assert.equal(inSelectedProductScope(flatAlpha, "beta", registered), false);
    assert.equal(inSelectedProductScope(flatBeta, "alpha", registered), false);
    assert.equal(inSelectedProductScope(nestedArtifactBeta, "alpha", registered), false);
    assert.equal(inSelectedProductScope(nestedArtifactBeta, "beta", registered), true);

    assert.equal(inSelectedProductScope(taggedAlpha, "alpha", registered), true);
    assert.equal(inSelectedProductScope(taggedAlpha, "beta", registered), false);
    assert.equal(inSelectedProductScope(wildcardShared, "beta", registered), true);
    assert.equal(inSelectedProductScope(emptyTagsShared, "beta", registered), true);

    // Account-wide / unselected scope admits all records.
    assert.equal(inSelectedProductScope(flatBeta, null, registered), true);
    assert.equal(inSelectedProductScope(taggedAlpha, "*", registered), true);

    assert.deepEqual(resolveRecordProductScope(flatAlpha, registered), {
      kind: "product",
      products: ["alpha"],
      source: "path",
    });
  });
});

describe("buildWorkflowSwimlanes", () => {
  test("groups steps, sorts by order then aoId, computes handoffs, and emits deterministic flags", () => {
    const items = [
      { aoId: "wf-intake", kind: "workflow", name: "Patient Intake", status: "active" },
      { aoId: "comp-portal", kind: "component", name: "Patient Portal", surfaceKind: "ui" },
      { aoId: "comp-ehr", kind: "component", name: "EHR Sync", surfaceKind: "api" },
      // Authored out of order (order 3 before order 1) + duplicate order 2 to test NON_MONOTONIC_ORDER.
      {
        aoId: "step-3",
        kind: "step",
        name: "Sync chart",
        order: 3,
        parentIds: ["wf-intake"],
        handledByIds: ["comp-ehr"],
        enforcesIds: ["rule-hipaa"],
      },
      {
        aoId: "step-1",
        kind: "step",
        name: "Submit form",
        order: 1,
        actor: "Patient",
        parentIds: ["wf-intake"],
        handledByIds: ["comp-portal"],
      },
      {
        aoId: "step-2b",
        kind: "step",
        name: "Verify coverage",
        order: 2,
        parentIds: ["wf-intake"],
        // Missing both actor and handledBy -> MISSING_ACTOR
      },
      {
        aoId: "step-2a",
        kind: "step",
        name: "Triage intake",
        order: 2,
        actor: "Nurse",
        parentIds: ["wf-intake"],
        handledByIds: ["comp-ehr"],
      },
    ];

    const claims = [
      {
        aoId: "cl-1",
        kind: "assertion",
        predicate: "supports",
        subjectIds: ["step-1"],
        provenanceSource: "s-interview-1",
      },
      {
        aoId: "cl-2",
        kind: "assertion",
        predicate: "supports",
        subjectIds: ["step-2a"],
        evidenceIds: ["a-100"],
      },
      {
        aoId: "cl-challenge",
        kind: "tension",
        predicate: "challenges",
        severity: "high",
        status: "open",
        subjectIds: ["step-2a"],
        headline: "Triage SLA disputed",
      },
    ];

    const rules = [
      { aoId: "rule-hipaa", ruleKind: "invariant", title: "PHI encrypted in transit", severity: "critical" },
    ];

    const result = buildWorkflowSwimlanes({ items, claims, rules });
    assert.equal(result.workflows.length, 1);

    const wf = result.workflows[0];
    assert.deepEqual(
      wf.steps.map((s) => s.id),
      ["step-1", "step-2a", "step-2b", "step-3"],
      "steps must be sorted deterministically by numeric order then aoId",
    );

    // Step 1 -> Step 2a crosses Patient -> Nurse and comp-portal -> comp-ehr.
    const firstHandoff = wf.handoffs.find((h) => h.fromStepId === "step-1" && h.toStepId === "step-2a");
    assert.ok(firstHandoff);
    assert.equal(firstHandoff.crossActor, true);
    assert.equal(firstHandoff.crossComponent, true);

    // Step 3 attaches enforced rule.
    const step3 = wf.steps.find((s) => s.id === "step-3");
    assert.equal(step3.rules.length, 1);
    assert.equal(step3.rules[0].aoId, "rule-hipaa");

    // Flags emitted deterministically with rules cited.
    const codes = new Set(result.flags.map((f) => f.code));
    assert.ok(codes.has("UNGROUNDED_STEP"));
    assert.ok(codes.has("MISSING_ACTOR"));
    assert.ok(codes.has("CONTESTED_STEP"));
    assert.ok(codes.has("NON_MONOTONIC_ORDER"));

    const ungroundedSubjects = result.flags
      .filter((f) => f.code === "UNGROUNDED_STEP")
      .map((f) => f.subjectRef);
    assert.deepEqual(ungroundedSubjects.sort(), ["step-2b", "step-3"]);

    const missingActor = result.flags.find((f) => f.code === "MISSING_ACTOR");
    assert.equal(missingActor.subjectRef, "step-2b");
    assert.ok(missingActor.rule);

    const contested = result.flags.find((f) => f.code === "CONTESTED_STEP");
    assert.equal(contested.subjectRef, "step-2a");
    assert.equal(contested.severity, "high");
  });
});

describe("buildBehaviorGraph", () => {
  test("detects orphan behavior nodes, unlinked invariants, stale/missing TLA+ proofs, and unguarded transitions", () => {
    const items = [
      {
        aoId: "beh-lock",
        kind: "behavior",
        name: "Lease Lock Protocol",
        formalSpecRefs: ["specs/LeaseLock.tla"],
      },
      { aoId: "st-free", kind: "state", name: "Free" },
      { aoId: "st-held", kind: "state", name: "Held" },
      { aoId: "ev-acquire", kind: "event", name: "AcquireRequested" },
      { aoId: "st-orphan", kind: "state", name: "AbandonedState" },
      {
        aoId: "beh-clean",
        kind: "behavior",
        name: "Clean Verified Protocol",
        formalSpecRefs: ["specs/Clean.tla"],
      },
      { aoId: "st-c1", kind: "state", name: "Idle" },
      { aoId: "st-c2", kind: "state", name: "Done" },
    ];

    const transitions = [
      {
        aoId: "tr-acquire",
        name: "Acquire lease",
        behaviorIds: ["beh-lock"],
        fromStateIds: ["st-free"],
        eventIds: ["ev-acquire"],
        toStateIds: ["st-held"],
        guard: "holder == NONE", // Guard present without enforcesIds -> MISSING_GUARD_ENFORCEMENT
      },
      {
        aoId: "tr-clean",
        name: "Complete clean",
        behaviorIds: ["beh-clean"],
        fromStateIds: ["st-c1"],
        toStateIds: ["st-c2"],
        guard: "tokenValid",
        enforcesIds: ["rule-enforced"],
      },
    ];

    const rules = [
      { aoId: "rule-enforced", ruleKind: "invariant", title: "Token valid", severity: "high" },
      { aoId: "rule-unlinked", ruleKind: "invariant", title: "Mutual exclusion", severity: "critical" },
    ];

    const checks = [
      {
        aoId: "chk-tla-stale",
        checkKind: "tla_proof",
        title: "TLC LeaseLock",
        evalStatus: "stale",
        formalSpecRef: "specs/LeaseLock.tla",
        subjectIds: ["beh-lock"],
      },
      {
        aoId: "chk-tla-pass",
        checkKind: "tla_proof",
        title: "TLC Clean",
        evalStatus: "passing",
        formalSpecRef: "specs/Clean.tla",
        subjectIds: ["beh-clean"],
        verifiesIds: ["rule-enforced"],
      },
    ];

    const graph = buildBehaviorGraph({ items, transitions, rules, checks });
    assert.equal(graph.behaviors.length, 2);
    assert.equal(graph.edges.length, 2);

    const byCode = (code) => graph.flags.filter((f) => f.code === code);
    assert.deepEqual(
      byCode("ORPHAN_BEHAVIOR_NODE").map((f) => f.subjectRef),
      ["st-orphan"],
    );
    assert.deepEqual(
      byCode("UNLINKED_INVARIANT").map((f) => f.subjectRef),
      ["rule-unlinked"],
    );
    assert.deepEqual(
      byCode("MISSING_GUARD_ENFORCEMENT").map((f) => f.subjectRef),
      ["tr-acquire"],
    );

    const staleSubjects = byCode("STALE_PROOF").map((f) => f.subjectRef).sort();
    assert.deepEqual(staleSubjects, ["beh-lock", "chk-tla-stale"]);
  });
});

describe("buildNativeSystemMap", () => {
  test("groups components by surfaceKind and flags unconstrained MCP/agent, failing/unrun checks, and missing contract targets", () => {
    const items = [
      {
        aoId: "comp-mcp-rogue",
        kind: "component",
        name: "Unconstrained MCP Server",
        surfaceKind: "mcp_server",
      },
      {
        aoId: "comp-agent-safe",
        kind: "component",
        name: "Guarded Triage Agent",
        surfaceKind: "agent",
        autonomy: "supervised",
        enforcesIds: ["rule-1"],
      },
      {
        aoId: "comp-api",
        kind: "component",
        name: "Booking API",
        surfaceKind: "api",
      },
      {
        aoId: "ctr-api-v1",
        kind: "contract",
        name: "POST /bookings",
        parentIds: ["comp-api"],
      },
      {
        aoId: "ctr-dangling",
        kind: "contract",
        name: "Orphan Webhook",
        parentIds: ["comp-missing"],
      },
    ];

    const rules = [{ aoId: "rule-1", ruleKind: "guardrail", title: "Human approval required", severity: "high" }];
    const checks = [
      {
        aoId: "chk-pass",
        checkKind: "eval",
        title: "Agent guardrail eval",
        evalStatus: "passing",
        subjectIds: ["comp-agent-safe"],
      },
      {
        aoId: "chk-fail",
        checkKind: "integration_test",
        title: "Booking API contract test",
        evalStatus: "failing",
        subjectIds: ["comp-api"],
      },
    ];
    const claims = [
      {
        aoId: "spec-1",
        kind: "specimen",
        headline: "Sample JSON payload",
        subjectIds: ["comp-api"],
      },
    ];
    const attributes = [
      { aoId: "attr-1", name: "booking_id", ownerIds: ["comp-api"] },
    ];

    const map = buildNativeSystemMap({ items, claims, rules, checks, attributes });
    assert.deepEqual(Object.keys(map.surfaceGroups).sort(), ["agent", "api", "mcp_server"]);

    const apiComp = map.components.find((c) => c.id === "comp-api");
    assert.equal(apiComp.contracts.length, 1);
    assert.equal(apiComp.specimens.length, 1);
    assert.equal(apiComp.attributes.length, 1);

    const byCode = (code) => map.flags.filter((f) => f.code === code);
    assert.deepEqual(
      byCode("UNCONSTRAINED_AGENT_OR_MCP").map((f) => f.subjectRef),
      ["comp-mcp-rogue"],
    );
    assert.deepEqual(
      byCode("FAILING_OR_UNRUN_CHECK").map((f) => f.subjectRef),
      ["chk-fail"],
    );
    assert.deepEqual(
      byCode("MISSING_CONTRACT_TARGET").map((f) => f.subjectRef),
      ["ctr-dangling"],
    );
  });
});

describe("buildInvariantCoverageMatrix", () => {
  test("classifies rules as covered, partial, uncovered, and violated across surfaces and supports filtering", () => {
    const items = [
      { aoId: "c-ui", kind: "component", name: "Web UI", surfaceKind: "ui", enforcesIds: ["r-covered", "r-partial", "r-violated"] },
      { aoId: "c-api", kind: "component", name: "REST API", surfaceKind: "api", enforcesIds: ["r-covered"] },
      { aoId: "c-mcp", kind: "component", name: "MCP Server", surfaceKind: "mcp_server" },
    ];
    const transitions = [
      { aoId: "tr-1", name: "Check policy", handledByIds: ["c-mcp"], enforcesIds: ["r-covered"] },
    ];
    const rules = [
      {
        aoId: "r-covered",
        ruleKind: "invariant",
        title: "Tenant isolation",
        severity: "critical",
        appliesToSurfaceKinds: ["ui", "api", "mcp_server"],
      },
      {
        aoId: "r-partial",
        ruleKind: "invariant",
        title: "Rate limit",
        severity: "high",
        appliesToSurfaceKinds: ["ui", "api"],
      },
      {
        aoId: "r-uncovered",
        ruleKind: "hard_requirement",
        title: "Audit log immutable",
        severity: "high",
        appliesToSurfaceKinds: ["api", "mcp_server"],
      },
      {
        aoId: "r-violated",
        ruleKind: "invariant",
        title: "No PII in URL",
        severity: "critical",
        appliesToSurfaceKinds: ["ui"],
      },
    ];
    const checks = [
      { aoId: "chk-tenant", checkKind: "integration_test", evalStatus: "passing", verifiesIds: ["r-covered"] },
    ];
    const claims = [
      {
        aoId: "cl-viol",
        kind: "assertion",
        predicate: "violates",
        subjectIds: ["c-ui"],
        objectIds: ["r-violated"],
        headline: "SSN passed in query string",
      },
    ];

    const matrix = buildInvariantCoverageMatrix({ rules, items, transitions, checks, claims });
    assert.deepEqual(matrix.summary, {
      total: 4,
      covered: 1,
      partial: 1,
      planned_only: 0,
      uncovered: 1,
      violated: 1,
      unverifiedByChecksCount: 3,
    });

    const row = (id) => matrix.rows.find((r) => r.ruleId === id);
    assert.equal(row("r-covered").coverageStatus, "covered");
    assert.deepEqual(row("r-covered").missingSurfaces, []);
    assert.equal(row("r-covered").unverifiedByChecks, false);

    assert.equal(row("r-partial").coverageStatus, "partial");
    assert.deepEqual(row("r-partial").missingSurfaces, ["api"]);
    assert.equal(row("r-partial").unverifiedByChecks, true);

    assert.equal(row("r-uncovered").coverageStatus, "uncovered");
    assert.deepEqual(row("r-uncovered").missingSurfaces, ["api", "mcp_server"]);

    assert.equal(row("r-violated").coverageStatus, "violated");
    assert.equal(row("r-violated").violatingClaims.length, 1);

    // Filter by ruleKind and severity.
    const criticalOnly = buildInvariantCoverageMatrix(
      { rules, items, transitions, checks, claims },
      { severity: "critical", ruleKind: "invariant" },
    );
    assert.deepEqual(
      criticalOnly.rows.map((r) => r.ruleId),
      ["r-covered", "r-violated"],
    );
  });
});

describe("buildHypothesisArena", () => {
  test("detects duplicate-origin inflation and premature commitment on open high-severity tension", () => {
    const items = [
      { aoId: "opt-a", kind: "option", name: "Event Sourcing", subkind: "storage-arch" },
      { aoId: "opt-b", kind: "option", name: "CRUD + Audit Table", subkind: "storage-arch" },
    ];
    const claims = [
      {
        aoId: "c-sup-1",
        kind: "hypothesis",
        optionGroup: "storage-arch",
        predicate: "supports",
        subjectIds: ["opt-a"],
        provenanceSource: "s-workshop-1",
        headline: "Replayability helps debugging",
      },
      {
        aoId: "c-sup-2",
        kind: "hypothesis",
        optionGroup: "storage-arch",
        predicate: "supports",
        subjectIds: ["opt-a"],
        provenanceSource: "s-workshop-1", // Same origin -> DUPLICATE_ORIGIN_INFLATION
        headline: "Full audit trail out of box",
      },
      {
        aoId: "c-sup-3",
        kind: "hypothesis",
        optionGroup: "storage-arch",
        predicate: "supports",
        subjectIds: ["opt-a"],
        provenanceSource: "s-bench-2",
        headline: "Write throughput benchmark passes",
      },
      {
        aoId: "c-tens-1",
        kind: "tension",
        optionGroup: "storage-arch",
        severity: "high",
        status: "open",
        subjectIds: ["opt-a"],
        headline: "Projection lag breaks read-your-writes",
      },
      {
        aoId: "c-dec-1",
        kind: "decision",
        optionGroup: "storage-arch",
        predicate: "chooses",
        objectIds: ["opt-a"],
        headline: "Adopt Event Sourcing",
      },
    ];

    const arena = buildHypothesisArena({ items, claims });
    assert.equal(arena.groups.length, 1);

    const grp = arena.groups[0];
    assert.equal(grp.optionGroup, "storage-arch");
    const optA = grp.options.find((o) => o.id === "opt-a");
    assert.equal(optA.supportTally.totalClaims, 3);
    assert.equal(optA.supportTally.distinctOriginCount, 2);

    const dupFlag = arena.flags.find((f) => f.code === "DUPLICATE_ORIGIN_INFLATION");
    assert.ok(dupFlag);
    assert.equal(dupFlag.subjectRef, "opt-a");
    assert.deepEqual(dupFlag.evidenceRefs.sort(), ["c-sup-1", "c-sup-2"]);

    const prematureFlag = arena.flags.find((f) => f.code === "PREMATURE_COMMITMENT");
    assert.ok(prematureFlag);
    assert.equal(prematureFlag.subjectRef, "c-dec-1");
    assert.ok(prematureFlag.evidenceRefs.includes("c-tens-1"));

    // Once tension is resolved, PREMATURE_COMMITMENT disappears.
    const resolvedClaims = claims.map((c) =>
      c.aoId === "c-tens-1" ? { ...c, status: "resolved" } : c,
    );
    const resolvedArena = buildHypothesisArena({ items, claims: resolvedClaims });
    assert.equal(
      resolvedArena.flags.some((f) => f.code === "PREMATURE_COMMITMENT"),
      false,
    );
  });

  test("PREMATURE_COMMITMENT fires ONLY on chosen subjects (opt-unified) and NOT on rejected objects (opt-federated)", () => {
    const items = [
      { aoId: "opt-unified", kind: "option", name: "Unified CRM", subkind: "crm-arch" },
      { aoId: "opt-federated", kind: "option", name: "Federated CRM", subkind: "crm-arch" },
    ];
    const claims = [
      {
        aoId: "cl-tens-shared",
        kind: "tension",
        optionGroup: "crm-arch",
        severity: "high",
        status: "open",
        subjectIds: ["opt-unified"],
        objectIds: ["opt-federated"],
        headline: "Unified migration conflicts with Q3 cutoff",
      },
      {
        aoId: "cl-dec-unified",
        kind: "decision",
        optionGroup: "crm-arch",
        predicate: "chooses",
        subjectIds: ["opt-unified"],
        objectIds: ["opt-federated"],
        headline: "Choose Unified CRM over Federated CRM",
      },
    ];

    const arena = buildHypothesisArena({ items, claims });
    const premature = arena.flags.filter((f) => f.code === "PREMATURE_COMMITMENT");
    assert.equal(premature.length, 1, "must emit exactly one PREMATURE_COMMITMENT, not a duplicate on rejected objects");
    assert.equal(premature[0].subjectRef, "cl-dec-unified");
    assert.equal(premature[0].details.chosenOptionId, "opt-unified");

    const grp = arena.groups[0];
    const optUnified = grp.options.find((o) => o.id === "opt-unified");
    const optFederated = grp.options.find((o) => o.id === "opt-federated");
    assert.deepEqual(optUnified.chosenBy, ["cl-dec-unified"]);
    assert.deepEqual(optFederated.chosenBy, []);
  });
});

describe("buildLogicalDataModel", () => {
  test("separates explicit referencesEntityIds FKs from ambient claim links and flags collisions & missing PKs", () => {
    const concepts = [
      { aoId: "con-customer", title: "Customer", path: "concepts/customer.md" },
    ];
    const items = [
      { aoId: "ent-order", kind: "entity", name: "Order" },
      { aoId: "ent-invoice", kind: "entity", name: "Invoice" },
    ];
    const attributes = [
      {
        aoId: "attr-cust-id",
        name: "customer_id",
        dataType: "uuid",
        keyRole: "pk",
        ownerIds: ["con-customer"],
        sourceSystems: ["legacy-crm", "erp"],
        sourceColumns: ["crm.customers.id", "erp.party.party_id"],
      },
      {
        aoId: "attr-order-id",
        name: "order_id",
        dataType: "uuid",
        keyRole: "pk",
        ownerIds: ["ent-order"],
      },
      {
        aoId: "attr-order-cust-fk",
        name: "customer_id",
        dataType: "uuid",
        keyRole: "fk",
        cardinality: "many-to-one",
        ownerIds: ["ent-order"],
        referencesEntityIds: ["con-customer"],
      },
      // Invoice has attributes but NO pk -> MISSING_PK, plus conflicting status dataType -> DATA_MODEL_COLLISION
      {
        aoId: "attr-inv-status-1",
        name: "status",
        dataType: "enum",
        ownerIds: ["ent-invoice"],
        sourceColumns: ["billing.invoices.status"],
      },
      {
        aoId: "attr-inv-status-2",
        name: "status",
        dataType: "int",
        ownerIds: ["ent-invoice"],
        sourceColumns: ["erp.ar_docs.stat_cd"],
      },
    ];
    const claims = [
      // Ambient prose/claim link between Order and Invoice must NOT appear in foreignKeys!
      {
        aoId: "cl-ambient",
        kind: "relation",
        predicate: "depends_on",
        subjectIds: ["ent-invoice"],
        objectIds: ["ent-order"],
        headline: "Invoices reference orders in billing narrative",
      },
      // Explicit data_collision tension
      {
        aoId: "cl-collision",
        kind: "tension",
        subkind: "data_collision",
        severity: "high",
        status: "open",
        subjectIds: ["con-customer"],
        headline: "CRM customer_id vs ERP party_id key mismatch",
      },
    ];

    const er = buildLogicalDataModel({ concepts, items, attributes, claims });
    assert.equal(er.entities.length, 3);

    // Only explicit referencesEntityIds produces an ER foreign key.
    assert.equal(er.foreignKeys.length, 1);
    assert.equal(er.foreignKeys[0].fromEntityId, "ent-order");
    assert.equal(er.foreignKeys[0].toEntityId, "con-customer");
    assert.equal(er.foreignKeys[0].resolved, true);

    // Ambient link stays strictly separate.
    assert.equal(er.ambientLinks.length, 1);
    assert.equal(er.ambientLinks[0].fromEntityId, "ent-invoice");
    assert.equal(er.ambientLinks[0].toEntityId, "ent-order");

    // Multi-system mapping surfaced.
    assert.equal(er.multiSystemMappings.length, 1);
    assert.equal(er.multiSystemMappings[0].attributeId, "attr-cust-id");

    // Flags: MISSING_PK on ent-invoice, DATA_MODEL_COLLISION on both ent-invoice and con-customer.
    const missingPk = er.flags.filter((f) => f.code === "MISSING_PK");
    assert.deepEqual(
      missingPk.map((f) => f.subjectRef),
      ["ent-invoice"],
    );

    const collisions = er.flags.filter((f) => f.code === "DATA_MODEL_COLLISION");
    assert.deepEqual(
      collisions.map((f) => f.subjectRef).sort(),
      ["con-customer", "ent-invoice"],
    );
  });
});

describe("buildThinIceReport and buildJudgePacket", () => {
  test("aggregates all thin-ice codes deterministically, sorts critical > high > medium > low, handles truncation, and bounds JudgePacket", () => {
    const snapshot = {
      selectedProduct: "alpha",
      registeredProducts: ["alpha", "beta"],
      truncated: { kbClaim: true },
      items: [
        // Cross-product leak: alpha item depends on beta item
        {
          aoId: "comp-alpha-mcp",
          kind: "component",
          name: "Alpha MCP",
          surfaceKind: "mcp_server",
          notePath: "products/alpha/model/system.yaml",
          dependsOnIds: ["comp-beta-secret"],
        },
        {
          aoId: "comp-beta-secret",
          kind: "component",
          name: "Beta Secret Service",
          surfaceKind: "api",
          notePath: "products/beta/model/system.yaml",
        },
        {
          aoId: "beh-1",
          kind: "behavior",
          name: "Sync State Machine",
          formalSpecRefs: ["specs/Sync.tla"],
          notePath: "products/alpha/model/behavior.yaml",
        },
        {
          aoId: "opt-1",
          kind: "option",
          name: "Option One",
          subkind: "grp-1",
          notePath: "products/alpha/model/options.yaml",
        },
        {
          aoId: "ent-1",
          kind: "entity",
          name: "Account",
          notePath: "products/alpha/model/data.yaml",
        },
      ],
      claims: [
        {
          aoId: "cl-unverified",
          kind: "assertion",
          predicate: "supports",
          subjectIds: ["ent-1"],
          provenanceSource: "s-1",
          passageLocator: "L10-L15",
          // Missing provenanceQuoteHash -> UNVERIFIED_QUOTE
          notePath: "products/alpha/model/claims.yaml",
        },
        {
          aoId: "cl-viol",
          kind: "assertion",
          predicate: "violates",
          objectIds: ["rule-crit"],
          subjectIds: ["comp-alpha-mcp"],
          notePath: "products/alpha/model/claims.yaml",
        },
        {
          aoId: "cl-tens-high",
          kind: "tension",
          subkind: "data_collision",
          optionGroup: "grp-1",
          severity: "high",
          status: "open",
          subjectIds: ["opt-1", "ent-1"],
          headline: "High tension & data collision",
          notePath: "products/alpha/model/claims.yaml",
        },
        {
          aoId: "cl-dec",
          kind: "decision",
          optionGroup: "grp-1",
          predicate: "chooses",
          objectIds: ["opt-1"],
          headline: "Pick Option One prematurely",
          notePath: "products/alpha/model/claims.yaml",
        },
        {
          aoId: "cl-dup-1",
          kind: "hypothesis",
          optionGroup: "grp-1",
          predicate: "supports",
          subjectIds: ["opt-1"],
          provenanceSource: "s-dup",
          notePath: "products/alpha/model/claims.yaml",
        },
        {
          aoId: "cl-dup-2",
          kind: "hypothesis",
          optionGroup: "grp-1",
          predicate: "supports",
          subjectIds: ["opt-1"],
          provenanceSource: "s-dup",
          notePath: "products/alpha/model/claims.yaml",
        },
      ],
      rules: [
        {
          aoId: "rule-crit",
          ruleKind: "invariant",
          title: "Never expose cross-tenant data",
          severity: "critical",
          appliesToSurfaceKinds: ["mcp_server"],
          notePath: "products/alpha/model/rules.yaml",
        },
        {
          aoId: "rule-uncov",
          ruleKind: "invariant",
          title: "Idempotent writes",
          severity: "high",
          appliesToSurfaceKinds: ["mcp_server"],
          notePath: "products/alpha/model/rules.yaml",
        },
      ],
      transitions: [],
      checks: [
        {
          aoId: "chk-tla",
          checkKind: "tla_proof",
          title: "Sync proof",
          evalStatus: "stale",
          formalSpecRef: "specs/Sync.tla",
          subjectIds: ["beh-1"],
          notePath: "products/alpha/model/checks.yaml",
        },
      ],
      attributes: [],
      concepts: [],
    };

    const report = buildThinIceReport(snapshot);
    assert.equal(report.status, "thin_ice");
    assert.equal(report.truncated, true);
    assert.deepEqual(report.truncatedRoots, ["kbClaim"]);

    const codes = new Set(report.findings.map((f) => f.code));
    for (const expectedCode of [
      "UNGROUNDED_DESIGN_NODE",
      "UNVERIFIED_QUOTE",
      "UNCOVERED_INVARIANT",
      "VIOLATED_INVARIANT",
      "STALE_PROOF",
      "UNRESOLVED_HIGH_TENSION",
      "PREMATURE_COMMITMENT",
      "DUPLICATE_ORIGIN_INFLATION",
      "ORPHAN_BEHAVIOR_NODE",
      "UNCONSTRAINED_AGENT_OR_MCP",
      "DATA_MODEL_COLLISION",
      "CROSS_PRODUCT_LEAK",
      "TRUNCATED_READ",
    ]) {
      assert.ok(codes.has(expectedCode), `expected thin-ice report to emit ${expectedCode}`);
    }

    // Verify monotonic descending severity sort (critical > high > medium > low).
    for (let i = 1; i < report.findings.length; i++) {
      const prevRank = SEVERITY_RANK[report.findings[i - 1].severity];
      const curRank = SEVERITY_RANK[report.findings[i].severity];
      assert.ok(prevRank >= curRank, `findings must be sorted by severity descending at index ${i}`);
    }

    // Verify bounded JudgePacket preserves truncation metadata and epistemic contract.
    const packet = buildJudgePacket(snapshot, {
      focus: "Verify release readiness",
      maxFindings: 5,
      maxItems: 2,
      maxClaims: 3,
    });
    assert.equal(packet.meta.readTruncated, true);
    assert.equal(packet.meta.packetTruncated, true);
    assert.equal(packet.deterministicAudit.findings.length, 5);
    assert.equal(packet.meta.bounds.findings.truncated, true);
    assert.equal(packet.authoredSummary.items.length, 2);
    assert.equal(packet.authoredSummary.claims.length, 3);
    assert.equal(packet.epistemicContract.discloseTruncation, true);
    assert.equal(packet.epistemicContract.authoredTruthSeparateFromComputedFlags, true);

    // Must be cleanly JSON-serializable.
    const roundTripped = JSON.parse(JSON.stringify(packet));
    assert.equal(roundTripped.meta.focus, "Verify release readiness");
  });

  test("returns sound status with zero findings on a clean grounded snapshot", () => {
    const cleanSnapshot = {
      items: [
        {
          aoId: "comp-api",
          kind: "component",
          name: "Booking API",
          surfaceKind: "api",
          enforcesIds: ["r-1"],
        },
      ],
      rules: [
        {
          aoId: "r-1",
          ruleKind: "hard_requirement",
          title: "Auth required",
          severity: "high",
          appliesToSurfaceKinds: ["api"],
        },
      ],
      checks: [
        {
          aoId: "chk-1",
          checkKind: "integration_test",
          title: "Auth test",
          evalStatus: "passing",
          subjectIds: ["comp-api"],
          verifiesIds: ["r-1"],
        },
      ],
      claims: [
        {
          aoId: "cl-1",
          kind: "assertion",
          predicate: "supports",
          subjectIds: ["comp-api"],
          provenanceSource: "s-1",
          passageLocator: "L1-L5",
          provenanceQuoteHash: "sha256:abc123",
        },
      ],
      transitions: [],
      attributes: [],
      concepts: [],
    };

    const report = buildThinIceReport(cleanSnapshot);
    assert.equal(report.status, "sound");
    assert.equal(report.truncated, false);
    assert.deepEqual(report.findings, []);
  });

  test("JudgePacket includes verifiedCommit/formalSpecRef/codeRefs in authoredSummary.checks & STALE_PROOF.details and quoteStatus in authoredSummary.claims", () => {
    const snapshot = {
      items: [
        {
          aoId: "beh-sync",
          kind: "behavior",
          name: "Sync State Machine",
          formalSpecRefs: ["specs/Sync.tla"],
          codeRefs: ["pkg/sync/machine.go"],
          notePath: "model/sync.yaml",
        },
      ],
      claims: [
        {
          aoId: "cl-verified",
          kind: "assertion",
          predicate: "supports",
          subjectIds: ["beh-sync"],
          provenanceSource: "s-spec",
          passageLocator: "L1-L2",
          provenanceQuoteHash: "sha256:aaa",
          notePath: "model/sync.yaml",
        },
        {
          aoId: "cl-mismatch",
          kind: "assertion",
          predicate: "supports",
          subjectIds: ["beh-sync"],
          provenanceSource: "s-spec",
          passageLocator: "L3-L4",
          provenanceQuoteHash: "sha256:bbb",
          notePath: "model/sync.yaml",
        },
        {
          aoId: "cl-no-locator",
          kind: "assertion",
          predicate: "annotates",
          subjectIds: ["beh-sync"],
          notePath: "model/sync.yaml",
        },
      ],
      checks: [
        {
          aoId: "chk-tla-sync",
          checkKind: "tla_proof",
          title: "TLC Sync Proof",
          evalStatus: "stale",
          verifiedCommit: "abc1234",
          formalSpecRef: "specs/Sync.tla#InvSafe",
          codeRefs: ["specs/Sync.tla", "specs/Sync.cfg"],
          subjectIds: ["beh-sync"],
          notePath: "model/sync.yaml",
        },
      ],
      rules: [],
      transitions: [],
      attributes: [],
      concepts: [],
    };

    const quoteResults = [
      { id: "cl-verified", file: "model/sync.yaml", status: "verified" },
      { id: "cl-mismatch", file: "model/sync.yaml", status: "mismatch" },
    ];

    const packet = buildJudgePacket(snapshot, { quoteResults });

    // Check STALE_PROOF details carry verifiedCommit, formalSpecRef, and codeRefs.
    const staleCheckFlag = packet.deterministicAudit.findings.find(
      (f) => f.code === "STALE_PROOF" && f.subjectRef === "chk-tla-sync",
    );
    assert.ok(staleCheckFlag);
    assert.equal(staleCheckFlag.details.verifiedCommit, "abc1234");
    assert.equal(staleCheckFlag.details.formalSpecRef, "specs/Sync.tla#InvSafe");
    assert.deepEqual(staleCheckFlag.details.codeRefs, ["specs/Sync.tla", "specs/Sync.cfg"]);

    const staleNodeFlag = packet.deterministicAudit.findings.find(
      (f) => f.code === "STALE_PROOF" && f.subjectRef === "beh-sync",
    );
    assert.ok(staleNodeFlag);
    assert.equal(staleNodeFlag.details.verifiedCommit, "abc1234");
    assert.equal(staleNodeFlag.details.formalSpecRef, "specs/Sync.tla#InvSafe");
    assert.deepEqual(staleNodeFlag.details.codeRefs, [
      "pkg/sync/machine.go",
      "specs/Sync.cfg",
      "specs/Sync.tla",
    ]);

    // Check authoredSummary.checks carries verifiedCommit, formalSpecRef, and codeRefs.
    const chkSummary = packet.authoredSummary.checks.find((c) => c.id === "chk-tla-sync");
    assert.ok(chkSummary);
    assert.equal(chkSummary.verifiedCommit, "abc1234");
    assert.equal(chkSummary.formalSpecRef, "specs/Sync.tla#InvSafe");
    assert.deepEqual(chkSummary.codeRefs, ["specs/Sync.tla", "specs/Sync.cfg"]);

    // Check authoredSummary.claims carries per-claim quoteStatus from quoteResults.
    const byId = new Map(packet.authoredSummary.claims.map((c) => [c.id, c]));
    assert.equal(byId.get("cl-verified").quoteStatus, "verified");
    assert.equal(byId.get("cl-mismatch").quoteStatus, "mismatch");
    assert.equal(byId.get("cl-no-locator").quoteStatus, null);
  });

  test("emits SINGLE_SPEAKER_CONCENTRATION when multiple transcripts cite only one speaker", () => {
    const arena = buildHypothesisArena({
      items: [{ aoId: "opt-ext", kind: "option", name: "Chrome Extension", status: "proposed" }],
      claims: [
        {
          aoId: "cl-tue",
          kind: "hypothesis",
          optionGroup: "intake-surface",
          predicate: "supports",
          subjectIds: ["opt-ext"],
          provenanceSource: "s-tue-call",
          provenanceSpeaker: "Sean",
          provenanceSpeakerRole: "end-user",
          headline: "Sean wants extension button in browser",
        },
        {
          aoId: "cl-fri",
          kind: "hypothesis",
          optionGroup: "intake-surface",
          predicate: "supports",
          subjectIds: ["opt-ext"],
          provenanceSource: "s-fri-call",
          provenanceSpeaker: "sean",
          provenanceSpeakerRole: "stakeholder",
          headline: "Sean repeats extension preference",
        },
      ],
    });
    const opt = arena.groups[0].options[0];
    assert.equal(opt.supportTally.distinctOriginCount, 2);
    assert.equal(opt.supportTally.distinctSpeakerCount, 1);
    assert.deepEqual(opt.supportTally.speakers, ["Sean"]);
    assert.deepEqual(opt.supportTally.speakerRoles, { "end-user": 1, stakeholder: 1 });
    const flag = arena.flags.find((f) => f.code === "SINGLE_SPEAKER_CONCENTRATION");
    assert.ok(flag);
    assert.equal(flag.subjectRef, "opt-ext");
    assert.equal(flag.details.speaker, "Sean");

    // Adding a second distinct speaker clears SINGLE_SPEAKER_CONCENTRATION.
    const corroborated = buildHypothesisArena({
      items: [{ aoId: "opt-ext", kind: "option", name: "Chrome Extension", status: "proposed" }],
      claims: [
        {
          aoId: "cl-tue",
          kind: "hypothesis",
          optionGroup: "intake-surface",
          predicate: "supports",
          subjectIds: ["opt-ext"],
          provenanceSource: "s-tue-call",
          provenanceSpeaker: "Sean",
        },
        {
          aoId: "cl-fri",
          kind: "hypothesis",
          optionGroup: "intake-surface",
          predicate: "supports",
          subjectIds: ["opt-ext"],
          provenanceSource: "s-fri-call",
          provenanceSpeaker: "Jordan",
        },
      ],
    });
    assert.equal(corroborated.groups[0].options[0].supportTally.distinctSpeakerCount, 2);
    assert.equal(
      corroborated.flags.some((f) => f.code === "SINGLE_SPEAKER_CONCENTRATION"),
      false,
    );
  });

  test("exempts exploratory option/to_be/proposed items from UNGROUNDED_DESIGN_NODE, honors legacy Markdown Assertions, and surfaces open blocking ConflictEntry records", () => {
    const report = buildThinIceReport({
      items: [
        { aoId: "opt-proto", kind: "option", name: "Exploratory Prototype", status: "proposed" },
        { aoId: "wf-future", kind: "workflow", name: "Future Intake", mode: "to_be" },
        { aoId: "step-future", kind: "step", name: "Draft Lead", mode: "to_be", parentIds: ["wf-future"], actor: "Agent" },
        { aoId: "comp-legacy-grounded", kind: "component", name: "CRM Sync", conceptIds: ["crm-lane"] },
        { aoId: "comp-truly-ungrounded", kind: "component", name: "Mystery Service" },
      ],
      claims: [],
      assertions: [
        {
          aoId: "a-crm-sync",
          headline: "CRM sync updates hubspot deals",
          status: "active",
          provenanceSource: "s-call-1",
          _mdLinks: ["crm-lane"],
        },
      ],
      conflicts: [
        {
          aoId: "cf-003",
          title: "Agents in MVP scope",
          status: "open",
          severity: "high",
          blocking: true,
          claims: ["a-crm-sync"],
        },
      ],
    });

    const ungroundedIds = report.findings
      .filter((f) => f.code === "UNGROUNDED_DESIGN_NODE" || f.code === "UNGROUNDED_STEP")
      .map((f) => f.subjectRef);
    assert.deepEqual(ungroundedIds, ["comp-truly-ungrounded"]);

    const conflictFlag = report.findings.find(
      (f) => f.code === "UNRESOLVED_HIGH_TENSION" && f.subjectRef === "cf-003",
    );
    assert.ok(conflictFlag);
    assert.equal(conflictFlag.severity, "high");
  });

  test("Phase 1a regressions: settled conflict states stay closed, contradicting Markdown Assertions do not ground nodes, predicate-less hypotheses do not ground, step.grounded reflects legacy grounding, and buildJudgePacket filters sensitivity for client audience", () => {
    const snapshot = {
      items: [
        { aoId: "wf-main", kind: "workflow", name: "Main Flow" },
        { aoId: "step-legacy", kind: "step", name: "Legacy Grounded Step", parentIds: ["wf-main"], actor: "Ops", conceptIds: ["c-ops"] },
        { aoId: "comp-contradicted", kind: "component", name: "Contradicted Service" },
        { aoId: "comp-hyp-only", kind: "component", name: "Hypothesis Only Service" },
        { aoId: "comp-secret", kind: "component", name: "Internal Margin Engine", sensitivity: "team-only" },
      ],
      claims: [
        {
          aoId: "cl-hyp-bare",
          kind: "hypothesis",
          headline: "Maybe comp-hyp-only handles webhooks",
          status: "open",
          subjects: ["comp-hyp-only"],
          provenanceSource: "s-call-1",
        },
        {
          aoId: "cl-risk-open",
          kind: "risk",
          headline: "Launch slips 2 weeks because vendor sandbox access is unapproved",
          status: "open",
          severity: "high",
          sensitivity: "team-only",
          subjects: ["comp-secret"],
        },
        {
          aoId: "cl-public-support",
          kind: "assertion",
          predicate: "supports",
          headline: "Main flow starts with ops intake",
          status: "active",
          sensitivity: "client-ready",
          subjects: ["wf-main"],
          provenanceSource: "s-call-1",
        },
      ],
      rules: [
        {
          aoId: "rule-internal",
          ruleKind: "guardrail",
          title: "Internal rate-limit policy",
          severity: "high",
          sensitivity: "internal",
        },
        {
          aoId: "rule-public",
          ruleKind: "business_rule",
          title: "Invoice totals must match line sums",
          severity: "high",
          sensitivity: "client-ready",
        },
      ],
      checks: [
        {
          aoId: "chk-internal",
          checkKind: "eval",
          title: "Internal margin check",
          evalStatus: "passing",
          sensitivity: "confidential",
          subjects: ["comp-secret"],
        },
      ],
      assertions: [
        {
          aoId: "a-contradicts-only",
          headline: "Comp contradicted is actually retired",
          status: "active",
          provenanceSource: "s-call-1",
          _mdConnections: [{ relation: "contradicts", target: "comp-contradicted" }],
          _mdLinks: ["comp-contradicted"],
        },
        {
          aoId: "a-supports-ops",
          headline: "Ops runs legacy grounded step via GraphQL sourcesSection",
          status: "active",
          sourcesSection: { citations: [{ recordedLink: "[[s-call-1]]", sources: [{ aoId: "s-call-1" }] }] },
          concepts: [{ aoId: "c-ops", name: "Ops" }],
        },
      ],
      conflicts: [
        { aoId: "cf-101", title: "Team resolved", status: "resolved-team", severity: "high", blocking: true },
        { aoId: "cf-102", title: "Auto superseded", status: "auto-superseded", severity: "high", blocking: true },
        { aoId: "cf-103", title: "Accepted tradeoff", status: "accepted-trade-off", severity: "high", blocking: true },
        { aoId: "cf-104", title: "Closed edge removed", status: "closed-edge-removed", severity: "high", blocking: true },
        { aoId: "cf-105", title: "Still open", status: "open-needs-owner", severity: "high", blocking: true },
      ],
    };

    const report = buildThinIceReport(snapshot);

    // 1. Settled AO conflict states do NOT emit UNRESOLVED_HIGH_TENSION; open-needs-owner and open risk DO.
    const unresolvedRefs = report.findings
      .filter((f) => f.code === "UNRESOLVED_HIGH_TENSION")
      .map((f) => f.subjectRef);
    assert.deepEqual(unresolvedRefs, ["cf-105", "cl-risk-open"]);

    // 2. Contradicting assertion and predicate-less hypothesis do NOT clear UNGROUNDED_DESIGN_NODE.
    const ungroundedRefs = report.findings
      .filter((f) => f.code === "UNGROUNDED_DESIGN_NODE")
      .map((f) => f.subjectRef);
    assert.ok(ungroundedRefs.includes("comp-contradicted"), "contradicting assertion must not ground comp-contradicted");
    assert.ok(ungroundedRefs.includes("comp-hyp-only"), "predicate-less hypothesis must not ground comp-hyp-only");
    assert.ok(!ungroundedRefs.includes("step-legacy"), "sourcesSection + concept assertion must ground step-legacy");

    // 3. Workflow step.grounded reflects legacy Markdown Assertion grounding too.
    const stepLegacy = report.layers.workflows.workflows[0].steps.find((s) => s.id === "step-legacy");
    assert.equal(stepLegacy.grounded, true);

    // 4. buildJudgePacket projects sensitivity and strips restricted records when audience === "client".
    const internalPacket = buildJudgePacket(snapshot, { thinIceReport: report });
    assert.equal(internalPacket.meta.audience, "internal");
    assert.equal(internalPacket.meta.restrictedOmittedCount, 0);
    assert.equal(
      internalPacket.authoredSummary.claims.find((c) => c.id === "cl-risk-open").sensitivity,
      "team-only",
    );

    const clientPacket = buildJudgePacket(snapshot, { thinIceReport: report, audience: "client" });
    assert.equal(clientPacket.meta.audience, "client");
    assert.equal(clientPacket.meta.restrictedOmittedCount, 4); // comp-secret, cl-risk-open, rule-internal, chk-internal
    assert.equal(clientPacket.authoredSummary.items.some((i) => i.id === "comp-secret"), false);
    assert.equal(clientPacket.authoredSummary.claims.some((c) => c.id === "cl-risk-open"), false);
    assert.equal(clientPacket.authoredSummary.rules.some((r) => r.id === "rule-internal"), false);
    assert.equal(clientPacket.authoredSummary.checks.some((c) => c.id === "chk-internal"), false);
    assert.equal(
      clientPacket.deterministicAudit.findings.some((f) => f.subjectRef === "cl-risk-open" || f.subjectRef === "comp-secret"),
      false,
    );
    assert.equal(clientPacket.authoredSummary.claims.some((c) => c.id === "cl-public-support"), true);
    assert.equal(
      clientPacket.coverageSummary.invariantRows.some((r) => r.ruleId === "rule-internal"),
      false,
      "client coverageSummary.invariantRows must exclude internal rules",
    );
  });

  test("Greptile P1 security regression: client JudgePacket never leaks restricted rule IDs, titles, hypothesis groups, or audit counts even when unfiltered thinIceReport is passed", () => {
    const snapshot = {
      items: [
        {
          aoId: "comp-public-api",
          kind: "component",
          name: "Public Booking API",
          surfaceKind: "api",
          enforcesIds: ["rule-public-auth", "rule-team-only-margin"],
        },
        {
          aoId: "ctr-public",
          kind: "contract",
          name: "Booking Webhook",
          parentIds: ["comp-public-api", "comp-internal-pricing"],
        },
        {
          aoId: "comp-internal-pricing",
          kind: "component",
          name: "Secret Margin Calculator",
          surfaceKind: "api",
          sensitivity: "team-only",
        },
        {
          aoId: "opt-secret-vendor",
          kind: "option",
          name: "Confidential Vendor Renegotiation",
          subkind: "secret-pricing-strategy",
          sensitivity: "leadership",
        },
      ],
      rules: [
        {
          aoId: "rule-public-auth",
          ruleKind: "invariant",
          title: "All public bookings require OAuth token",
          severity: "high",
          sensitivity: "client-ready",
          appliesToSurfaceKinds: ["api"],
        },
        {
          aoId: "rule-team-only-margin",
          ruleKind: "invariant",
          title: "Confidential 42% gross margin floor must never be disclosed",
          severity: "critical",
          sensitivity: "team-only",
          appliesToSurfaceKinds: ["api", "mcp_server"],
        },
      ],
      claims: [
        {
          aoId: "cl-public-ground-api",
          kind: "assertion",
          predicate: "supports",
          headline: "Booking API enforces OAuth in gateway",
          subjectIds: ["comp-public-api"],
          provenanceSource: "src-public-spec",
          passageLocator: "L1-L3",
          provenanceQuoteHash: "sha256:public123",
          sensitivity: "client-ready",
        },
        {
          aoId: "cl-public-ground-ctr",
          kind: "assertion",
          predicate: "supports",
          headline: "Booking webhook delivers confirmation payload",
          subjectIds: ["ctr-public"],
          provenanceSource: "src-public-webhook",
          passageLocator: "L4-L6",
          provenanceQuoteHash: "sha256:public456",
          sensitivity: "client-ready",
        },
        {
          aoId: "cl-secret-violation",
          kind: "assertion",
          predicate: "violates",
          headline: "Secret discount code bypasses 42% margin floor",
          subjectIds: ["comp-internal-pricing"],
          objectIds: ["rule-team-only-margin"],
          provenanceSource: "src-internal-audit",
          sensitivity: "confidential",
        },
      ],
      checks: [
        {
          aoId: "chk-public-auth",
          checkKind: "integration_test",
          title: "OAuth booking test",
          evalStatus: "passing",
          subjectIds: ["comp-public-api"],
          verifiesIds: ["rule-public-auth", "rule-team-only-margin"],
          sensitivity: "client-ready",
        },
        {
          aoId: "chk-secret-margin",
          checkKind: "eval",
          title: "Confidential margin eval",
          evalStatus: "failing",
          subjectIds: ["comp-internal-pricing"],
          verifiesIds: ["rule-team-only-margin"],
          sensitivity: "internal",
        },
      ],
      attributes: [
        {
          aoId: "attr-secret-cost",
          name: "wholesale_cost_cents",
          ownerIds: ["comp-internal-pricing"],
          sensitivity: "confidential",
        },
      ],
      transitions: [
        {
          aoId: "tr-secret-override",
          name: "Executive margin override",
          sensitivity: "leadership",
        },
      ],
      concepts: [
        {
          aoId: "con-secret-tier",
          title: "Internal Discount Tier",
          sensitivity: "internal",
        },
      ],
      assertions: [
        {
          aoId: "a-secret-note",
          headline: "Secret vendor rebate note",
          sensitivity: "private",
        },
      ],
      conflicts: [
        {
          aoId: "cf-secret-exec",
          title: "Confidential executive disagreement on margin floor",
          status: "open",
          severity: "critical",
          blocking: true,
          sensitivity: "leadership",
        },
      ],
      sources: [
        {
          aoId: "src-public-spec",
          title: "Public API Spec",
          sensitivity: "client-ready",
        },
        {
          aoId: "src-internal-audit",
          title: "Internal Margin Audit Transcript",
          sensitivity: "restricted",
        },
      ],
      artifacts: [
        {
          aoId: "art-secret-deck",
          title: "Internal Pricing Board Deck",
          sensitivity: "team_only",
        },
      ],
    };

    const beforeSnapshot = JSON.stringify(snapshot);
    const unfilteredReport = buildThinIceReport(snapshot);
    assert.equal(unfilteredReport.status, "thin_ice");
    assert.ok(
      unfilteredReport.layers.invariantCoverage.rows.some((r) => r.ruleId === "rule-team-only-margin"),
      "unfiltered internal report must still include the team-only rule",
    );

    assert.ok(
      unfilteredReport.layers.hypothesisArena.groups.some((g) => g.optionGroup === "secret-pricing-strategy"),
      "unfiltered internal report must still include the leadership-only hypothesis group",
    );

    // Passing the unfiltered thinIceReport with audience: "client" MUST NOT reuse it.
    const clientPacket = buildJudgePacket(snapshot, {
      thinIceReport: unfilteredReport,
      audience: "client",
      focus: "Client architecture sign-off",
    });

    // Input snapshot must never be mutated (SPEC-0135 R1).
    assert.equal(JSON.stringify(snapshot), beforeSnapshot);

    assert.equal(clientPacket.meta.audience, "client");
    // 12 restricted records across all collections:
    // comp-internal-pricing, opt-secret-vendor, rule-team-only-margin, cl-secret-violation,
    // chk-secret-margin, attr-secret-cost, tr-secret-override, con-secret-tier,
    // a-secret-note, cf-secret-exec, src-internal-audit, art-secret-deck = 12 records.
    assert.equal(clientPacket.meta.restrictedOmittedCount, 12);

    // Client-scoped audit status, counts, and coverage summary must reflect ONLY public records.
    assert.equal(clientPacket.deterministicAudit.status, "sound");
    assert.equal(clientPacket.deterministicAudit.counts.total, 0);
    assert.deepEqual(clientPacket.deterministicAudit.findings, []);
    assert.deepEqual(clientPacket.coverageSummary.invariants, {
      total: 1,
      covered: 1,
      partial: 0,
      planned_only: 0,
      uncovered: 0,
      violated: 0,
      unverifiedByChecksCount: 0,
    });
    assert.deepEqual(
      clientPacket.coverageSummary.invariantRows.map((r) => r.ruleId),
      ["rule-public-auth"],
    );
    assert.equal(
      clientPacket.coverageSummary.hypothesisGroups.some((g) => g.optionGroup === "secret-pricing-strategy"),
      false,
      "client coverageSummary.hypothesisGroups must exclude restricted-only option groups",
    );

    // Public records must still be included, with references to restricted IDs scrubbed.
    const publicApi = clientPacket.authoredSummary.items.find((i) => i.id === "comp-public-api");
    assert.ok(publicApi);
    assert.deepEqual(publicApi.enforcesIds, ["rule-public-auth"]);
    const publicCtr = clientPacket.authoredSummary.items.find((i) => i.id === "ctr-public");
    assert.ok(publicCtr);
    assert.deepEqual(publicCtr.parentIds, ["comp-public-api"]);
    const publicChk = clientPacket.authoredSummary.checks.find((c) => c.id === "chk-public-auth");
    assert.ok(publicChk);
    assert.deepEqual(publicChk.verifiesIds, ["rule-public-auth"]);

    // Zero restricted IDs or confidential titles may appear anywhere in the serialized client packet.
    const serialized = JSON.stringify(clientPacket);
    for (const secretToken of [
      "rule-team-only-margin",
      "Confidential 42% gross margin floor",
      "comp-internal-pricing",
      "Secret Margin Calculator",
      "opt-secret-vendor",
      "secret-pricing-strategy",
      "cl-secret-violation",
      "chk-secret-margin",
      "attr-secret-cost",
      "tr-secret-override",
      "con-secret-tier",
      "a-secret-note",
      "cf-secret-exec",
      "src-internal-audit",
      "art-secret-deck",
    ]) {
      assert.equal(
        serialized.includes(secretToken),
        false,
        `serialized client JudgePacket must not contain restricted token "${secretToken}"`,
      );
    }
  });
});

describe("PR #207 field-test regressions (Bugs 1-4)", () => {
  test("Bug 1: filterSnapshotForClient and normalizeAudience strip restricted records & references for client audiences", () => {
    assert.equal(normalizeAudience("client"), "client");
    assert.equal(normalizeAudience("external"), "client");
    assert.equal(normalizeAudience("public"), "client");
    assert.equal(normalizeAudience("internal"), "internal");
    assert.equal(normalizeAudience(null), "internal");
    assert.equal(isRestrictedSensitivity("team-only"), true);
    assert.equal(isRestrictedSensitivity("internal"), true);
    assert.equal(isRestrictedSensitivity("client-ready"), false);

    const snapshot = {
      items: [
        { aoId: "comp-pub", kind: "component", name: "Public API", surfaceKind: "api", enforcesIds: ["rule-pub", "rule-priv"] },
        { aoId: "comp-priv", kind: "component", name: "Secret Engine", surfaceKind: "api", sensitivity: "team-only" },
      ],
      rules: [
        { aoId: "rule-pub", ruleKind: "invariant", title: "Public rule", severity: "high", appliesToSurfaceKinds: ["api"] },
        { aoId: "rule-priv", ruleKind: "invariant", title: "Secret margin rule", severity: "critical", sensitivity: "internal", appliesToSurfaceKinds: ["api"] },
      ],
      claims: [
        { aoId: "cl-pub", kind: "assertion", predicate: "supports", subjectIds: ["comp-pub"], provenanceSource: "s-pub" },
        { aoId: "cl-priv", kind: "tension", severity: "high", status: "open", headline: "Internal team conflict", sensitivity: "team-only", subjectIds: ["comp-priv"] },
      ],
    };

    const filtered = filterSnapshotForClient(snapshot);
    assert.equal(filtered.restrictedOmittedCount, 3);
    assert.equal(filtered.snapshot.items.length, 1);
    assert.deepEqual(filtered.snapshot.items[0].enforcesIds, ["rule-pub"]);

    const clientReport = buildThinIceReport(filtered.snapshot);
    const serialized = JSON.stringify(clientReport);
    for (const secret of ["comp-priv", "Secret Engine", "rule-priv", "Secret margin rule", "cl-priv", "Internal team conflict"]) {
      assert.equal(serialized.includes(secret), false, `client report must not leak "${secret}"`);
    }
  });

  test("Bug 2: sourceOrderPreserved: false suppresses false-positive sequence NON_MONOTONIC_ORDER while keeping missing/duplicate order checks and clean sorting", () => {
    const items = [
      { aoId: "wf-sales", kind: "workflow", name: "Sales Intake" },
      // Delivered in SQLite/title order: step-07 before step-01 before step-03
      { aoId: "step-07", kind: "step", name: "Close Deal", order: 7, actor: "AE", parentIds: ["wf-sales"] },
      { aoId: "step-01", kind: "step", name: "Capture Lead", order: 1, actor: "SDR", parentIds: ["wf-sales"] },
      { aoId: "step-03", kind: "step", name: "Qualify", order: 3, actor: "AE", parentIds: ["wf-sales"] },
    ];
    const claims = items
      .filter((i) => i.kind === "step")
      .map((s) => ({
        aoId: `cl-${s.aoId}`,
        kind: "assertion",
        predicate: "supports",
        subjectIds: [s.aoId],
        provenanceSource: "s-call-1",
      }));

    // Default (YAML file order preserved): emits NON_MONOTONIC_ORDER because order 1 follows order 7.
    const yamlOrder = buildWorkflowSwimlanes({ items, claims });
    assert.ok(
      yamlOrder.flags.some((f) => f.code === "NON_MONOTONIC_ORDER"),
      "YAML declaration order must still flag out-of-order steps",
    );

    // GraphQL / code-mode (sourceOrderPreserved: false): ZERO false-positive NON_MONOTONIC_ORDER.
    const gqlOrder = buildWorkflowSwimlanes({ items, claims }, { sourceOrderPreserved: false });
    assert.equal(
      gqlOrder.flags.some((f) => f.code === "NON_MONOTONIC_ORDER"),
      false,
      "GraphQL order must not emit false-positive NON_MONOTONIC_ORDER",
    );
    assert.deepEqual(
      gqlOrder.workflows[0].steps.map((s) => s.id),
      ["step-01", "step-03", "step-07"],
    );

    // Threaded through buildThinIceReport as well.
    const report = buildThinIceReport({ items, claims }, { sourceOrderPreserved: false });
    assert.equal(report.findings.some((f) => f.code === "NON_MONOTONIC_ORDER"), false);

    // Missing order and duplicate order STILL emit flags even when sourceOrderPreserved: false.
    const itemsWithDupAndMissing = [
      ...items,
      { aoId: "step-03-dup", kind: "step", name: "Duplicate Qualify", order: 3, actor: "AE", parentIds: ["wf-sales"] },
      { aoId: "step-no-order", kind: "step", name: "Unordered Step", actor: "AE", parentIds: ["wf-sales"] },
    ];
    const dupResult = buildWorkflowSwimlanes(
      { items: itemsWithDupAndMissing, claims },
      { sourceOrderPreserved: false },
    );
    const nonMono = dupResult.flags.filter((f) => f.code === "NON_MONOTONIC_ORDER");
    assert.equal(nonMono.length, 2, "must still flag duplicate order and missing order");
    assert.ok(nonMono.some((f) => f.subjectRef === "step-03-dup" && /duplicates order 3/i.test(f.message)));
    assert.ok(nonMono.some((f) => f.subjectRef === "step-no-order" && /missing numeric order/i.test(f.message)));
  });

  test("Bug 3: timestamp locator unsupported entries collapse into one low UNSUPPORTED_LOCATOR_SCHEME finding and JudgePacket sorts by diagnostic priority", () => {
    const timestampAssertions = [];
    for (let i = 0; i < 80; i++) {
      timestampAssertions.push({
        aoId: `a-ts-${String(i).padStart(3, "0")}`,
        headline: `Legacy call transcript observation ${i}`,
        status: "active",
        path: `assertions/ts-${String(i).padStart(3, "0")}.md`,
        provenanceSource: "s-call-recording",
        provenanceLocator: `00:${String(i % 60).padStart(2, "0")}:00-00:${String(i % 60).padStart(2, "0")}:30`,
        quoteVerificationStatus: "unsupported",
        quoteUnsupportedScheme: "timestamp",
      });
    }
    // Also add a bare timestamp assertion without pre-set quoteVerificationStatus (e.g. from GraphQL read).
    timestampAssertions.push({
      aoId: "a-ts-bare",
      headline: "Bare timestamp locator without quote_hash",
      status: "active",
      path: "assertions/ts-bare.md",
      provenanceSource: "s-call-recording",
      provenanceLocator: "12:04-12:45",
    });

    const snapshot = {
      items: [
        { aoId: "comp-api", kind: "component", name: "Orders API", surfaceKind: "api" },
        { aoId: "opt-a", kind: "option", name: "Option A", subkind: "arch" },
      ],
      rules: [
        { aoId: "rule-viol", ruleKind: "invariant", title: "No cross-tenant read", severity: "high", appliesToSurfaceKinds: ["api"] },
        { aoId: "rule-uncov", ruleKind: "invariant", title: "Idempotent writes", severity: "high", appliesToSurfaceKinds: ["api"] },
      ],
      checks: [
        { aoId: "chk-fail", checkKind: "integration_test", title: "Orders API test", evalStatus: "failing", subjectIds: ["comp-api"] },
      ],
      claims: [
        {
          aoId: "cl-viol",
          kind: "assertion",
          predicate: "violates",
          subjectIds: ["comp-api"],
          objectIds: ["rule-viol"],
          notePath: "model/orders.yaml",
        },
        {
          aoId: "cl-model-bad-quote",
          kind: "assertion",
          predicate: "supports",
          subjectIds: ["comp-api"],
          provenanceSource: "s-spec",
          passageLocator: "L1-L2",
          provenanceQuoteHash: "sha256:bad",
          quoteVerified: false,
          quoteVerificationStatus: "mismatch",
          notePath: "model/orders.yaml",
        },
        // Single-speaker concentration (medium)
        { aoId: "cl-sp-1", kind: "hypothesis", optionGroup: "arch", predicate: "supports", subjectIds: ["opt-a"], provenanceSource: "s-1", provenanceSpeaker: "Alice" },
        { aoId: "cl-sp-2", kind: "hypothesis", optionGroup: "arch", predicate: "supports", subjectIds: ["opt-a"], provenanceSource: "s-2", provenanceSpeaker: "Alice" },
      ],
      assertions: [
        ...timestampAssertions,
        {
          aoId: "a-real-mismatch",
          headline: "Real text quote mismatch",
          status: "active",
          path: "assertions/real-mismatch.md",
          provenanceSource: "s-doc",
          provenanceLocator: "L1-L2",
          provenanceQuoteHash: "sha256:stale",
          quoteVerified: false,
          quoteVerificationStatus: "mismatch",
        },
      ],
    };

    const report = buildThinIceReport(snapshot);

    // 81 timestamp assertions collapse into ONE low-severity UNSUPPORTED_LOCATOR_SCHEME finding!
    const unsupportedFlags = report.findings.filter((f) => f.code === "UNSUPPORTED_LOCATOR_SCHEME");
    assert.equal(unsupportedFlags.length, 1);
    assert.equal(unsupportedFlags[0].severity, "low");
    assert.equal(unsupportedFlags[0].subjectRef, "locator_scheme:timestamp");
    assert.equal(unsupportedFlags[0].details.count, 81);
    assert.equal(unsupportedFlags[0].details.samplePaths.length, 10);

    // Only the 2 real quote failures remain UNVERIFIED_QUOTE (high).
    const unverifiedFlags = report.findings.filter((f) => f.code === "UNVERIFIED_QUOTE");
    assert.equal(unverifiedFlags.length, 2);
    assert.deepEqual(
      unverifiedFlags.map((f) => f.subjectRef),
      ["cl-model-bad-quote", "a-real-mismatch"],
      "native model/ UNVERIFIED_QUOTE must sort ahead of legacy Markdown UNVERIFIED_QUOTE",
    );

    // JudgePacket with tight maxFindings keeps high-value diagnostic findings ahead of UNVERIFIED_QUOTE!
    const packet = buildJudgePacket(snapshot, { maxFindings: 5 });
    const topCodes = packet.deterministicAudit.findings.map((f) => f.code);
    assert.deepEqual(topCodes, [
      "VIOLATED_INVARIANT",
      "FAILING_OR_UNRUN_CHECK",
      "UNCOVERED_INVARIANT",
      "UNVERIFIED_QUOTE", // native model/
      "UNVERIFIED_QUOTE", // legacy assertion
    ]);
    assert.equal(packet.deterministicAudit.findings[3].subjectRef, "cl-model-bad-quote");
    assert.equal(packet.deterministicAudit.findings[4].subjectRef, "a-real-mismatch");
    assert.ok(DIAGNOSTIC_CODE_PRIORITY.VIOLATED_INVARIANT < DIAGNOSTIC_CODE_PRIORITY.UNVERIFIED_QUOTE);
    assert.ok(DIAGNOSTIC_CODE_PRIORITY.UNVERIFIED_QUOTE < DIAGNOSTIC_CODE_PRIORITY.UNSUPPORTED_LOCATOR_SCHEME);
  });

  test("Bug 4: buildInvariantCoverageMatrix refuses to credit proposed/planned/paused/deprecated components or standalone declarative transitions as active coverage", () => {
    const items = [
      { aoId: "c-api-active", kind: "component", name: "Active API", surfaceKind: "api", status: "active", enforcesIds: ["r-active", "r-partial"] },
      { aoId: "c-web-proposed", kind: "component", name: "Proposed Web UI", surfaceKind: "web_ui", status: "proposed", enforcesIds: ["r-planned-only", "r-partial"] },
      { aoId: "c-agent-planned", kind: "component", name: "Planned Agent", surfaceKind: "agent", status: "planned", enforcesIds: ["r-planned-only"] },
      { aoId: "c-job-paused", kind: "component", name: "Paused Worker", surfaceKind: "background_job", status: "paused", enforcesIds: ["r-paused"] },
      { aoId: "c-cli-deprecated", kind: "component", name: "Legacy CLI", surfaceKind: "cli", status: "deprecated", enforcesIds: ["r-deprecated"] },
      { aoId: "c-mcp-tobe", kind: "component", name: "Future MCP", surfaceKind: "mcp_server", mode: "to_be", enforcesIds: ["r-tobe-transition"] },
    ];
    const transitions = [
      // Pure declarative transition with NO active component handling it.
      { aoId: "tr-declarative", name: "Approve Quote", enforcesIds: ["r-transition-only"] },
      // Transition handled ONLY by a to_be/proposed component.
      { aoId: "tr-planned-handler", name: "Agent Dispatch", handledByIds: ["c-mcp-tobe"], enforcesIds: ["r-tobe-transition"] },
    ];
    const rules = [
      { aoId: "r-active", ruleKind: "invariant", title: "Active API auth", severity: "high", appliesToSurfaceKinds: ["api"] },
      { aoId: "r-planned-only", ruleKind: "invariant", title: "Proposed UI + Agent guardrail", severity: "critical", appliesToSurfaceKinds: ["web_ui", "agent"] },
      { aoId: "r-partial", ruleKind: "invariant", title: "Active API + Proposed UI", severity: "high", appliesToSurfaceKinds: ["api", "web_ui"] },
      { aoId: "r-paused", ruleKind: "invariant", title: "Paused worker limit", severity: "high", appliesToSurfaceKinds: ["background_job"] },
      { aoId: "r-deprecated", ruleKind: "invariant", title: "Deprecated CLI check", severity: "medium", appliesToSurfaceKinds: ["cli"] },
      { aoId: "r-transition-only", ruleKind: "invariant", title: "Declarative transition only", severity: "high", appliesToSurfaceKinds: ["api"] },
      { aoId: "r-tobe-transition", ruleKind: "invariant", title: "To-be transition handler", severity: "high", appliesToSurfaceKinds: ["mcp_server"] },
    ];

    const matrix = buildInvariantCoverageMatrix({ rules, items, transitions });
    const row = (id) => matrix.rows.find((r) => r.ruleId === id);

    // 1. Active component enforces r-active -> covered
    assert.equal(row("r-active").coverageStatus, "covered");
    assert.deepEqual(row("r-active").missingSurfaces, []);
    assert.deepEqual(row("r-active").activeEnforcers.map((c) => c.aoId), ["c-api-active"]);
    assert.deepEqual(row("r-active").plannedEnforcers, []);

    // 2. Only proposed/planned components -> planned_only, missingSurfaces retained, emits UNCOVERED_INVARIANT
    assert.equal(row("r-planned-only").coverageStatus, "planned_only");
    assert.deepEqual(row("r-planned-only").coveredSurfaces, []);
    assert.deepEqual(row("r-planned-only").missingSurfaces, ["agent", "web_ui"]);
    assert.deepEqual(row("r-planned-only").activeEnforcers, []);
    assert.deepEqual(row("r-planned-only").plannedEnforcers.map((c) => c.aoId), ["c-agent-planned", "c-web-proposed"]);
    assert.equal(row("r-planned-only").surfaces.web_ui.covered, false);
    assert.deepEqual(row("r-planned-only").surfaces.web_ui.plannedComponentIds, ["c-web-proposed"]);
    const plannedFlag = matrix.flags.find((f) => f.code === "UNCOVERED_INVARIANT" && f.subjectRef === "r-planned-only");
    assert.ok(plannedFlag, "planned_only invariant must emit UNCOVERED_INVARIANT");
    assert.equal(plannedFlag.details.coverageStatus, "planned_only");

    // 3. Active API + Proposed Web UI -> partial, web_ui stays in missingSurfaces
    assert.equal(row("r-partial").coverageStatus, "partial");
    assert.deepEqual(row("r-partial").coveredSurfaces, ["api"]);
    assert.deepEqual(row("r-partial").missingSurfaces, ["web_ui"]);
    assert.deepEqual(row("r-partial").activeEnforcers.map((c) => c.aoId), ["c-api-active"]);
    assert.deepEqual(row("r-partial").plannedEnforcers.map((c) => c.aoId), ["c-web-proposed"]);

    // 4. Paused & deprecated components do NOT count as active coverage -> uncovered
    assert.equal(row("r-paused").coverageStatus, "uncovered");
    assert.deepEqual(row("r-paused").missingSurfaces, ["background_job"]);
    assert.deepEqual(row("r-paused").activeEnforcers, []);

    assert.equal(row("r-deprecated").coverageStatus, "uncovered");
    assert.deepEqual(row("r-deprecated").missingSurfaces, ["cli"]);
    assert.deepEqual(row("r-deprecated").activeEnforcers, []);

    // 5. Declarative transition alone does NOT cover api surface -> uncovered
    assert.equal(row("r-transition-only").coverageStatus, "uncovered");
    assert.deepEqual(row("r-transition-only").missingSurfaces, ["api"]);
    assert.deepEqual(row("r-transition-only").activeEnforcers, []);

    // 6. Transition handled by to_be component -> planned_only, NOT covered!
    assert.equal(row("r-tobe-transition").coverageStatus, "planned_only");
    assert.deepEqual(row("r-tobe-transition").missingSurfaces, ["mcp_server"]);
    assert.deepEqual(row("r-tobe-transition").plannedEnforcers.map((c) => c.aoId), ["c-mcp-tobe"]);

    // 7. Standalone declarative transition with ZERO declared surfaces and ZERO active components -> uncovered (not covered!)
    const noSurfaceMatrix = buildInvariantCoverageMatrix({
      rules: [{ aoId: "r-bare-tr", ruleKind: "invariant", title: "Bare transition rule", severity: "high" }],
      items: [],
      transitions: [{ aoId: "tr-bare", name: "Bare transition", enforcesIds: ["r-bare-tr"] }],
    });
    assert.equal(noSurfaceMatrix.rows[0].coverageStatus, "uncovered");
    assert.ok(noSurfaceMatrix.flags.some((f) => f.code === "UNCOVERED_INVARIANT" && f.subjectRef === "r-bare-tr"));

    // Summary counts all statuses accurately.
    assert.deepEqual(matrix.summary, {
      total: 7,
      covered: 1,
      partial: 1,
      planned_only: 2,
      uncovered: 3,
      violated: 0,
      unverifiedByChecksCount: 7,
    });
  });
});

describe("PR #207 council hardening regressions", () => {
  test("normSeverity treats severity: 'hard' as 'high' on rules and findings", () => {
    const matrix = buildInvariantCoverageMatrix({
      rules: [
        {
          aoId: "rule-hard",
          ruleKind: "hard_requirement",
          title: "Hard latency SLA",
          severity: "hard",
          appliesToSurfaceKinds: ["api"],
        },
      ],
      items: [{ aoId: "comp-api", kind: "component", name: "API", surfaceKind: "api", status: "active" }],
    });
    const flag = matrix.flags.find((f) => f.code === "UNCOVERED_INVARIANT" && f.subjectRef === "rule-hard");
    assert.ok(flag);
    assert.equal(flag.severity, "high", "severity: hard must normalize to high, not medium/low");

    const filteredHigh = buildInvariantCoverageMatrix(
      {
        rules: [
          { aoId: "rule-hard", ruleKind: "hard_requirement", title: "Hard SLA", severity: "hard" },
          { aoId: "rule-low", ruleKind: "business_rule", title: "Low rule", severity: "low" },
        ],
        items: [],
      },
      { severity: "high" },
    );
    assert.deepEqual(filteredHigh.rows.map((r) => r.ruleId), ["rule-hard"]);
  });

  test("filterSnapshotForClient suppresses false MISSING_PK when restricted PK attribute is redacted without leaking it", () => {
    const snapshot = {
      items: [
        { aoId: "ent-customer", kind: "entity", name: "Customer" },
        { aoId: "ent-no-pk", kind: "entity", name: "Orphan Entity" },
      ],
      attributes: [
        { aoId: "attr-ssn-pk", name: "ssn_secret_pk", keyRole: "pk", sensitivity: "confidential", ownerIds: ["ent-customer"] },
        { aoId: "attr-display", name: "display_name", keyRole: null, ownerIds: ["ent-customer"] },
      ],
      claims: [
        { aoId: "cl-g", kind: "assertion", predicate: "supports", subjectIds: ["ent-customer", "ent-no-pk"], provenanceSource: "s-pub" },
      ],
    };

    const filtered = filterSnapshotForClient(snapshot);
    assert.deepEqual(filtered.redactedPkOwnerIds, ["ent-customer"]);
    assert.equal(filtered.snapshot.attributes.length, 1);

    const report = buildThinIceReport(filtered.snapshot);
    const missingPkRefs = report.findings.filter((f) => f.code === "MISSING_PK").map((f) => f.subjectRef);
    assert.equal(missingPkRefs.includes("ent-customer"), false, "redacted PK must suppress false MISSING_PK");
    assert.equal(missingPkRefs.includes("ent-no-pk"), true, "truly PK-less entity still emits MISSING_PK");

    const serialized = JSON.stringify(report);
    assert.equal(serialized.includes("attr-ssn-pk"), false);
    assert.equal(serialized.includes("ssn_secret_pk"), false);
  });

  test("multi-product selectedProducts: ['a', 'b'] admits a, b, and shared while excluding product c", () => {
    const registered = ["a", "b", "c"];
    const recA = { aoId: "item-a", kind: "component", name: "Comp A", products: ["a"], notePath: "model/a.yaml" };
    const recB = { aoId: "item-b", kind: "component", name: "Comp B", products: ["b"], notePath: "products/b/model/b.yaml" };
    const recC = { aoId: "item-c", kind: "component", name: "Comp C", products: ["c"], notePath: "products/c/model/c.yaml" };
    const recShared = { aoId: "item-shared", kind: "component", name: "Shared Comp", products: ["*"], notePath: "model/shared.yaml" };

    assert.equal(recordInSelectedProduct(recA, ["a", "b"], registered), true);
    assert.equal(recordInSelectedProduct(recB, ["a", "b"], registered), true);
    assert.equal(recordInSelectedProduct(recShared, ["a", "b"], registered), true);
    assert.equal(recordInSelectedProduct(recC, ["a", "b"], registered), false);

    const snap = {
      registeredProducts: registered,
      items: [
        { ...recA, dependsOnIds: ["item-c"] },
        recB,
        recC,
        recShared,
      ],
      claims: [],
    };
    const scoped = filterSnapshotByScope(snap, { selectedProducts: ["a", "b"], registeredProducts: registered });
    assert.deepEqual(
      scoped.items.map((i) => i.aoId),
      ["item-a", "item-b", "item-shared"],
    );

    const report = buildThinIceReport(snap, { selectedProducts: ["a", "b"], registeredProducts: registered });
    const leak = report.findings.find((f) => f.code === "CROSS_PRODUCT_LEAK" && f.subjectRef === "item-a");
    assert.ok(leak, "reference from product a to excluded product c must emit CROSS_PRODUCT_LEAK");
    assert.equal(leak.details.targetId, "item-c");

    const packet = buildJudgePacket(snap, { selectedProducts: ["a", "b"], registeredProducts: registered });
    assert.equal(packet.authoredSummary.items.some((i) => i.id === "item-c"), false);
    assert.deepEqual(packet.meta.selectedProducts, ["a", "b"]);
  });

  test("DANGLING_RESOLUTION and CIRCULAR_GROUNDING fire deterministically even without optionGroup", () => {
    const snapshot = {
      items: [],
      claims: [
        {
          aoId: "risk-open-high",
          kind: "tension",
          subkind: "risk",
          headline: "Database failover untested",
          severity: "high",
          status: "open",
          provenanceSource: "s-call-1",
          passageLocator: "L10-L20",
          provenanceQuoteHash: "sha256:aaa",
        },
        {
          aoId: "dec-dangling-circular",
          kind: "decision",
          predicate: "resolves",
          headline: "Accept failover plan",
          status: "active",
          objectIds: ["risk-open-high"],
          provenanceSource: "s-call-1",
          passageLocator: "L10-L20",
          provenanceQuoteHash: "sha256:aaa",
        },
        {
          aoId: "risk-closed",
          kind: "tension",
          headline: "Old auth gap",
          severity: "critical",
          status: "resolved",
          provenanceSource: "s-call-2",
          passageLocator: "L5-L9",
          provenanceQuoteHash: "sha256:bbb",
        },
        {
          aoId: "dec-circular-closed",
          kind: "decision",
          predicate: "resolves",
          headline: "Resolved auth gap using same passage",
          status: "active",
          objectIds: ["risk-closed"],
          provenanceSource: "s-call-2",
          passageLocator: "L5-L9",
          provenanceQuoteHash: "sha256:bbb",
        },
      ],
    };

    const report = buildThinIceReport(snapshot);
    const dangling = report.findings.filter((f) => f.code === "DANGLING_RESOLUTION");
    assert.equal(dangling.length, 1);
    assert.equal(dangling[0].severity, "high");
    assert.equal(dangling[0].subjectRef, "dec-dangling-circular");

    const circular = report.findings.filter((f) => f.code === "CIRCULAR_GROUNDING");
    assert.equal(circular.length, 2);
    assert.ok(circular.every((f) => f.severity === "medium"));
    assert.match(circular[0].message, /Stage 2 Judge must verify/);
  });

  test("legacy missing-hash UNVERIFIED_QUOTE rolls up by source when >10 while native model/ & mismatch stay individual high", () => {
    const legacyUnhashed = Array.from({ length: 12 }, (_, i) => ({
      aoId: `a-legacy-${String(i).padStart(2, "0")}`,
      headline: `Legacy unhashed ${i}`,
      status: "active",
      path: `assertions/legacy-${i}.md`,
      provenanceSource: i < 7 ? "s-doc-a" : "s-doc-b",
      provenanceLocator: `L${i + 1}-L${i + 2}`,
      quoteVerified: false,
      quoteVerificationStatus: "unverified",
    }));
    const snapshot = {
      items: [],
      claims: [
        {
          aoId: "cl-model-unhashed",
          kind: "assertion",
          headline: "Native model unhashed claim",
          provenanceSource: "s-spec",
          passageLocator: "L1-L2",
          notePath: "model/core.yaml",
        },
      ],
      assertions: [
        ...legacyUnhashed,
        {
          aoId: "a-real-mismatch",
          headline: "Real mismatch assertion",
          status: "active",
          path: "assertions/mismatch.md",
          provenanceSource: "s-doc-a",
          provenanceLocator: "L99-L100",
          provenanceQuoteHash: "sha256:bad",
          quoteVerified: false,
          quoteVerificationStatus: "mismatch",
        },
      ],
    };

    const report = buildThinIceReport(snapshot);
    const unverified = report.findings.filter((f) => f.code === "UNVERIFIED_QUOTE");
    const rollups = unverified.filter((f) => f.details?.rollup === true);
    const individuals = unverified.filter((f) => !f.details?.rollup);

    assert.equal(rollups.length, 2, "12 legacy unhashed assertions across 2 sources roll up into 2 source findings");
    assert.ok(rollups.every((f) => f.severity === "low"));
    assert.deepEqual(rollups.map((f) => [f.details.source, f.details.count]), [
      ["s-doc-a", 7],
      ["s-doc-b", 5],
    ]);

    assert.equal(individuals.length, 2, "native model unhashed + genuine mismatch stay individual high findings");
    assert.ok(individuals.every((f) => f.severity === "high"));
    assert.deepEqual(
      individuals.map((f) => f.subjectRef),
      ["cl-model-unhashed", "a-real-mismatch"],
    );
  });

  test("buildJudgePacket caps hypothesisGroups (preserving totalHypothesisGroups) and prioritizes focus matches before truncation", () => {
    const items = [];
    const claims = [];
    const rules = [];
    for (let i = 0; i < 30; i++) {
      const tag = String(i).padStart(2, "0");
      items.push({ aoId: `opt-${tag}`, kind: "option", subkind: `grp-${tag}`, name: `Option ${tag}` });
      claims.push({
        aoId: `cl-hyp-${tag}`,
        kind: "hypothesis",
        optionGroup: `grp-${tag}`,
        headline: `Hypothesis ${tag}`,
        subjectIds: [`opt-${tag}`],
      });
      rules.push({
        aoId: `rule-${tag}`,
        ruleKind: "invariant",
        title: `Generic rule ${tag}`,
        severity: "high",
        appliesToSurfaceKinds: ["api"],
      });
    }
    // Add one target group/rule/claim/finding at the very end alphabetically ("zzz-checkout")
    items.push({ aoId: "wf-zzz-checkout", kind: "workflow", name: "Checkout Settlement Workflow" });
    items.push({ aoId: "opt-zzz-checkout", kind: "option", subkind: "zzz-checkout-group", name: "Checkout Option" });
    claims.push({
      aoId: "cl-zzz-checkout",
      kind: "tension",
      optionGroup: "zzz-checkout-group",
      severity: "medium",
      status: "open",
      headline: "Checkout settlement race",
      subjectIds: ["wf-zzz-checkout", "opt-zzz-checkout"],
    });
    rules.push({
      aoId: "rule-zzz-checkout",
      ruleKind: "invariant",
      title: "Checkout settlement idempotency",
      severity: "low",
      appliesToSurfaceKinds: ["api"],
    });

    const packet = buildJudgePacket(
      { items, claims, rules },
      {
        focus: "zzz-checkout",
        maxFindings: 3,
        maxClaims: 3,
        maxRules: 3,
        maxItems: 3,
        maxHypothesisGroups: 5,
      },
    );

    assert.equal(packet.coverageSummary.totalHypothesisGroups, 31);
    assert.equal(packet.coverageSummary.hypothesisGroups.length, 5);
    assert.equal(packet.meta.bounds.hypothesisGroups.truncated, true);
    assert.equal(packet.coverageSummary.hypothesisGroups[0].optionGroup, "zzz-checkout-group");
    assert.equal(packet.coverageSummary.invariantRows[0].ruleId, "rule-zzz-checkout");
    assert.ok(packet.authoredSummary.claims.some((c) => c.id === "cl-zzz-checkout"));
    assert.ok(packet.authoredSummary.items.some((i) => i.id === "wf-zzz-checkout"));
    assert.ok(packet.deterministicAudit.findings.some((f) => f.subjectRef === "wf-zzz-checkout" || f.subjectRef === "rule-zzz-checkout"));
  });

  test("Council Round 2: product-scoped redactedPkOwnerIds prevents product c restricted PK from suppressing MISSING_PK on a shared entity", () => {
    const registered = ["a", "b", "c"];
    const snapshot = {
      registeredProducts: registered,
      items: [
        { aoId: "ent-shared", kind: "entity", name: "Shared Account", products: ["*"], notePath: "model/shared.yaml" },
        { aoId: "ent-prod-a", kind: "entity", name: "Product A Profile", products: ["a"], notePath: "model/a.yaml" },
      ],
      attributes: [
        {
          aoId: "attr-shared-name",
          name: "display_name",
          keyRole: "none",
          ownerIds: ["ent-shared"],
          products: ["*"],
          notePath: "model/shared.yaml",
        },
        {
          aoId: "attr-c-secret-pk",
          name: "c_only_secret_pk",
          keyRole: "pk",
          sensitivity: "confidential",
          ownerIds: ["ent-shared"],
          products: ["c"],
          notePath: "products/c/model/c.yaml",
        },
        {
          aoId: "attr-a-secret-pk",
          name: "a_secret_pk",
          keyRole: "pk",
          sensitivity: "confidential",
          ownerIds: ["ent-prod-a"],
          products: ["a"],
          notePath: "model/a.yaml",
        },
      ],
      claims: [],
    };

    const clientFilter = filterSnapshotForClient(snapshot, {
      selectedProducts: ["a", "b"],
      registeredProducts: registered,
    });
    assert.deepEqual(
      clientFilter.redactedPkOwnerIds,
      ["ent-prod-a"],
      "out-of-scope product c restricted PK must NOT be added to redactedPkOwnerIds",
    );

    const scopedClient = filterSnapshotByScope(clientFilter.snapshot, {
      selectedProducts: ["a", "b"],
      registeredProducts: registered,
    });
    const ldm = buildLogicalDataModel(scopedClient);
    const ldmMissingPk = ldm.flags.filter((f) => f.code === "MISSING_PK").map((f) => f.subjectRef);
    assert.deepEqual(
      ldmMissingPk,
      ["ent-shared"],
      "shared entity must still emit MISSING_PK when only an out-of-scope product c PK was redacted",
    );

    const report = buildThinIceReport(clientFilter.snapshot, {
      selectedProducts: ["a", "b"],
      registeredProducts: registered,
    });
    const reportMissingPk = report.findings.filter((f) => f.code === "MISSING_PK").map((f) => f.subjectRef);
    assert.deepEqual(reportMissingPk, ["ent-shared"]);
    assert.equal(JSON.stringify(report).includes("c_only_secret_pk"), false);
    assert.equal(JSON.stringify(report).includes("a_secret_pk"), false);
  });

  test("Council Round 2: draft, withdrawn, proposed, and inactive decisions do NOT trigger DANGLING_RESOLUTION or CIRCULAR_GROUNDING while active decisions still do", () => {
    const snapshot = {
      items: [],
      claims: [
        {
          aoId: "risk-open-crit",
          kind: "tension",
          subkind: "risk",
          headline: "Ledger double-write race",
          severity: "critical",
          status: "open",
          provenanceSource: "s-call-1",
          passageLocator: "L10-L20",
          provenanceQuoteHash: "sha256:aaa",
        },
        {
          aoId: "dec-draft",
          kind: "decision",
          predicate: "resolves",
          headline: "Draft ledger fix",
          status: "draft",
          objectIds: ["risk-open-crit"],
          provenanceSource: "s-call-1",
          passageLocator: "L10-L20",
          provenanceQuoteHash: "sha256:aaa",
        },
        {
          aoId: "dec-withdrawn",
          kind: "decision",
          predicate: "resolves",
          headline: "Withdrawn ledger fix",
          status: "withdrawn",
          objectIds: ["risk-open-crit"],
          provenanceSource: "s-call-1",
          passageLocator: "L10-L20",
          provenanceQuoteHash: "sha256:aaa",
        },
        {
          aoId: "dec-proposed",
          kind: "decision",
          predicate: "resolves",
          headline: "Proposed ledger fix",
          status: "proposed",
          objectIds: ["risk-open-crit"],
          provenanceSource: "s-call-1",
          passageLocator: "L10-L20",
          provenanceQuoteHash: "sha256:aaa",
        },
        {
          aoId: "dec-archived-prefix",
          kind: "decision",
          predicate: "resolves",
          headline: "Archived ledger fix",
          status: "archived-2025",
          objectIds: ["risk-open-crit"],
          provenanceSource: "s-call-1",
          passageLocator: "L10-L20",
          provenanceQuoteHash: "sha256:aaa",
        },
        {
          aoId: "dec-active",
          kind: "decision",
          predicate: "resolves",
          headline: "Active ledger fix",
          status: "active",
          objectIds: ["risk-open-crit"],
          provenanceSource: "s-call-1",
          passageLocator: "L10-L20",
          provenanceQuoteHash: "sha256:aaa",
        },
        {
          aoId: "dec-default-status",
          kind: "decision",
          predicate: "resolves",
          headline: "Default-status ledger fix",
          objectIds: ["risk-open-crit"],
          provenanceSource: "s-call-1",
          passageLocator: "L10-L20",
          provenanceQuoteHash: "sha256:aaa",
        },
      ],
    };

    const report = buildThinIceReport(snapshot);
    const danglingIds = report.findings
      .filter((f) => f.code === "DANGLING_RESOLUTION")
      .map((f) => f.subjectRef)
      .sort();
    const circularIds = report.findings
      .filter((f) => f.code === "CIRCULAR_GROUNDING")
      .map((f) => f.subjectRef)
      .sort();

    assert.deepEqual(danglingIds, ["dec-active", "dec-default-status"]);
    assert.deepEqual(circularIds, ["dec-active", "dec-default-status"]);
  });

  test("Greptile P2: section heading formatted like timestamp (12:04) with mismatch emits UNVERIFIED_QUOTE instead of UNSUPPORTED_LOCATOR_SCHEME", () => {
    const report = buildThinIceReport({
      claims: [
        {
          aoId: "cl-section-1204-mismatch",
          kind: "assertion",
          headline: "Section 12:04 heading mismatch",
          provenanceSource: "s-runbook",
          locatorScheme: "section",
          passageLocator: "12:04",
          provenanceQuoteHash: "sha256:stale",
          quoteVerified: false,
          quoteVerificationStatus: "mismatch",
        },
        {
          aoId: "cl-section-1204-verified",
          kind: "assertion",
          headline: "Section 12:04 heading verified",
          provenanceSource: "s-runbook",
          locatorScheme: "section",
          passageLocator: "12:04",
          provenanceQuoteHash: "sha256:good",
          quoteVerified: true,
          quoteVerificationStatus: "verified",
        },
      ],
    });
    assert.equal(report.findings.filter((f) => f.code === "UNSUPPORTED_LOCATOR_SCHEME").length, 0);
    const unverified = report.findings.filter((f) => f.code === "UNVERIFIED_QUOTE");
    assert.equal(unverified.length, 1);
    assert.equal(unverified[0].severity, "high");
    assert.equal(unverified[0].subjectRef, "cl-section-1204-mismatch");
  });

  test("Greptile P1 security: redactAllSources fails closed on unchecked source IDs in subjectIds/objectIds and other polymorphic fields while keeping visible non-source IDs", () => {
    const snapshot = {
      items: [
        { aoId: "comp-pub", kind: "component", name: "Public Checkout API", surfaceKind: "api", status: "active" },
        { aoId: "item-pub", kind: "entity", name: "Order Entity" },
        { aoId: "comp-secret", kind: "component", name: "Internal Secret Engine", sensitivity: "confidential" },
      ],
      concepts: [
        { aoId: "c-billing", name: "Billing", path: "concepts/billing.md" },
      ],
      claims: [
        {
          aoId: "cl-pub-tension",
          kind: "tension",
          headline: "Checkout reconciliation risk",
          predicate: "challenges",
          severity: "high",
          status: "open",
          provenanceSource: "s-unread-secret",
          passageLocator: "L1-L2",
          evidenceIds: ["s-unread-secret"],
          subjectIds: ["comp-pub", "s-unread-secret", "comp-secret"],
          subjects: [
            { __typename: "KbItem", aoId: "comp-pub", sensitivity: "public" },
            { __typename: "Source", aoId: "s-unread-secret", title: "Unread Secret Source" },
            { aoId: "s-untyped-unread", title: "Untyped Unread Object" },
          ],
          objectIds: ["s-unread-secret", "item-pub", "sources/billing.md"],
          objects: [
            { __typename: "KbItem", aoId: "item-pub", sensitivity: "public" },
            { __typename: "CustomTier2", aoId: "t2-visible-hydrated", sensitivity: "public" },
            { __typename: "CustomTier2", aoId: "t2-secret-hydrated", sensitivity: "team-only" },
          ],
          relatedIds: ["c-billing", "s-unread-secret"],
          linkedIds: ["comp-pub", "s-unread-secret"],
          targetIds: ["item-pub", "s-unread-secret"],
          referencesIds: ["billing", "s-unread-secret"],
          mentionsIds: ["comp-pub", "s-unread-secret"],
          appliesToIds: ["comp-pub", "s-unread-secret"],
        },
      ],
      rules: [
        {
          aoId: "rule-pub",
          ruleKind: "invariant",
          title: "Positive order total",
          severity: "high",
          appliesToSurfaceKinds: ["api"],
          appliesToIds: ["comp-pub", "s-unread-secret"],
        },
      ],
      sources: [
        // Incomplete source read: s-unread-secret is NOT present here!
        { aoId: "s-pub-1", title: "Public Spec", path: "sources/public-spec.md", sensitivity: "public" },
      ],
      truncated: true,
      truncatedRoots: ["source"],
    };

    const clientFilter = filterSnapshotForClient(snapshot, { redactAllSources: true });
    const filteredClaim = clientFilter.snapshot.claims.find((c) => c.aoId === "cl-pub-tension");
    assert.ok(filteredClaim);
    assert.deepEqual(filteredClaim.subjectIds, ["comp-pub"]);
    assert.deepEqual(filteredClaim.objectIds, ["item-pub"]);
    assert.deepEqual(filteredClaim.relatedIds, ["c-billing"]);
    assert.deepEqual(filteredClaim.linkedIds, ["comp-pub"]);
    assert.deepEqual(filteredClaim.targetIds, ["item-pub"]);
    assert.deepEqual(filteredClaim.referencesIds, ["billing"]);
    assert.deepEqual(filteredClaim.mentionsIds, ["comp-pub"]);
    assert.deepEqual(filteredClaim.appliesToIds, ["comp-pub"]);
    assert.deepEqual(filteredClaim.subjects.map((s) => s.aoId), ["comp-pub"]);
    assert.deepEqual(filteredClaim.objects.map((o) => o.aoId), ["item-pub", "t2-visible-hydrated"]);

    const filteredRule = clientFilter.snapshot.rules.find((r) => r.aoId === "rule-pub");
    assert.deepEqual(filteredRule.appliesToIds, ["comp-pub"]);

    const report = buildThinIceReport(clientFilter.snapshot);
    const judgePacket = buildJudgePacket(clientFilter.snapshot, {
      audience: "client",
      clientFilter,
      thinIceReport: report,
    });

    const claimSummary = judgePacket.authoredSummary.claims.find((c) => c.id === "cl-pub-tension");
    assert.ok(claimSummary);
    assert.deepEqual(claimSummary.subjectIds, ["comp-pub"]);
    assert.deepEqual(claimSummary.objectIds, ["item-pub", "t2-visible-hydrated"]);

    const tensionFinding = judgePacket.deterministicAudit.findings.find(
      (f) => f.code === "UNRESOLVED_HIGH_TENSION" && f.subjectRef === "cl-pub-tension",
    );
    assert.ok(tensionFinding);
    assert.ok(tensionFinding.evidenceRefs.includes("comp-pub"));
    assert.ok(tensionFinding.evidenceRefs.includes("item-pub"));
    assert.equal(tensionFinding.evidenceRefs.includes("s-unread-secret"), false);
    assert.ok(
      judgePacket.deterministicAudit.findings.some((f) => f.code === "TRUNCATED_READ"),
      "TRUNCATED_READ disclosure must survive fail-closed finding filtering",
    );

    const combinedJson = JSON.stringify({ report, judgePacket });
    for (const leaked of ["s-unread-secret", "s-untyped-unread", "t2-secret-hydrated", "comp-secret", "sources/billing.md"]) {
      assert.equal(combinedJson.includes(leaked), false, `must never leak "${leaked}"`);
    }

    // Direct scrubAllSourceReferences(record) without knownNonSourceIds fails closed on string IDs.
    const directScrub = scrubAllSourceReferences({
      aoId: "cl-direct",
      subjectIds: ["comp-pub", "s-unread-secret"],
      subjects: [
        { __typename: "KbItem", aoId: "comp-pub", sensitivity: "public" },
        { __typename: "Source", aoId: "s-unread-secret" },
      ],
    });
    assert.deepEqual(directScrub.subjectIds, []);
    assert.deepEqual(directScrub.subjects.map((s) => s.aoId), ["comp-pub"]);

    // Defense-in-depth in buildJudgePacket: prebuilt findings with unchecked subjectRef / evidenceRefs are filtered
    // while visible non-source IDs and synthetic refs (locator_scheme:*, option_group:*, TRUNCATED_READ) survive.
    const syntheticReport = {
      ...report,
      findings: [
        ...report.findings,
        {
          code: "UNRESOLVED_HIGH_TENSION",
          severity: "high",
          rule: "test.unchecked_subject",
          subjectRef: "s-unread-secret",
          message: "Unchecked subject finding",
          evidenceRefs: ["comp-pub"],
        },
        {
          code: "UNRESOLVED_HIGH_TENSION",
          severity: "high",
          rule: "test.unchecked_evidence",
          subjectRef: "cl-pub-tension",
          message: "Finding with unchecked evidence ref",
          evidenceRefs: ["comp-pub", "s-unread-secret", "item-pub"],
        },
        {
          code: "UNSUPPORTED_LOCATOR_SCHEME",
          severity: "low",
          rule: "evidence.quote.unsupported_locator_scheme",
          subjectRef: "locator_scheme:timestamp",
          message: "Timestamp locator scheme",
          evidenceRefs: ["cl-pub-tension", "s-unread-secret"],
        },
        {
          code: "DUPLICATE_ORIGIN_INFLATION",
          severity: "medium",
          rule: "epistemic.option.duplicate_origin",
          subjectRef: "option_group:checkout",
          message: "Option group synthetic ref",
          evidenceRefs: ["comp-pub"],
        },
      ],
    };
    const defendedPacket = buildJudgePacket(clientFilter.snapshot, {
      audience: "client",
      clientFilter,
      thinIceReport: syntheticReport,
    });
    assert.equal(
      defendedPacket.deterministicAudit.findings.some((f) => f.subjectRef === "s-unread-secret"),
      false,
      "unchecked subjectRef must be omitted from JudgePacket findings",
    );
    assert.ok(defendedPacket.meta.restrictedOmittedFindingsCount >= 1);
    const cleanedEvFinding = defendedPacket.deterministicAudit.findings.find(
      (f) => f.rule === "test.unchecked_evidence",
    );
    assert.deepEqual(cleanedEvFinding.evidenceRefs, ["comp-pub", "item-pub"]);
    const locFinding = defendedPacket.deterministicAudit.findings.find(
      (f) => f.subjectRef === "locator_scheme:timestamp",
    );
    assert.ok(locFinding, "locator_scheme:* synthetic ref must survive");
    assert.deepEqual(locFinding.evidenceRefs, ["cl-pub-tension"]);
    assert.ok(
      defendedPacket.deterministicAudit.findings.some((f) => f.subjectRef === "option_group:checkout"),
      "option_group:* synthetic ref must survive",
    );
    assert.equal(JSON.stringify(defendedPacket).includes("s-unread-secret"), false);
  });
});
