import assert from "node:assert/strict";
import test from "node:test";
import {
  INVARIANT_COVERAGE_QUERY,
  NATIVE_ASSERTION_LIMIT,
  NATIVE_MODEL_SNAPSHOT_QUERY,
  NATIVE_SNAPSHOT_LIMIT,
  PERSISTED_SELECTION_PATH,
  VAULT_CONFIG_PATH,
  buildScopedInvariantCoverage,
  buildThinIceReport,
  indexNativeRecordsById,
  isActiveDecisionStatus,
  isInactiveNativeDecisionClaim,
  isNativeDecisionClaim,
  readPersistedProductContext,
  resolveIsNativeMode,
} from "../../templates/starters/kb/module/views/knowledge/lib/modeling.ts";

test("readPersistedProductContext and resolveIsNativeMode always operate in standalone native mode", async () => {
  // 1. Fresh empty standalone kb vault: no selection.json, no vault.md.
  const empty = await readPersistedProductContext(async () => undefined);
  assert.equal(empty.mode, "native");
  assert.equal(empty.hasVaultConfig, false);
  assert.equal(empty.hasLegacyModelBindings, false);
  assert.equal(empty.selectedProduct, null);
  assert.deepEqual(empty.registeredProducts, []);
  assert.equal(resolveIsNativeMode(empty, false), true);
  assert.equal(resolveIsNativeMode(empty, true), true);

  // 2. Vault with optional selection.json and .kb/config/vault.md stays native and merges products.
  const withProducts = await readPersistedProductContext(async (p) => {
    if (p === PERSISTED_SELECTION_PATH) return JSON.stringify({ formatVersion: 1, product: "alpha" });
    if (p === VAULT_CONFIG_PATH) return "---\nschemaVersion: 8\nproducts: [beta, gamma]\n---\n";
    return undefined;
  });
  assert.equal(withProducts.mode, "native");
  assert.equal(withProducts.hasVaultConfig, true);
  assert.equal(withProducts.hasLegacyModelBindings, false);
  assert.equal(withProducts.selectedProduct, "alpha");
  assert.deepEqual(withProducts.registeredProducts, ["alpha", "beta", "gamma"]);
  assert.equal(resolveIsNativeMode(withProducts, false), true);
  assert.equal(resolveIsNativeMode(withProducts, true), true);

  // 3. Even before context loads (undefined), standalone kb is always native mode.
  assert.equal(resolveIsNativeMode(undefined, false), true);
  assert.equal(resolveIsNativeMode(undefined, true), true);
});

test("readPersistedProductContext fires selection and optional vault config reads in parallel", async () => {
  const started = [];
  const resolvers = new Map();
  const pending = readPersistedProductContext(
    (p) =>
      new Promise((resolve) => {
        started.push(p);
        resolvers.set(p, resolve);
      }),
  );

  assert.deepEqual(started, [PERSISTED_SELECTION_PATH, VAULT_CONFIG_PATH]);

  resolvers.get(PERSISTED_SELECTION_PATH)(JSON.stringify({ formatVersion: 1, product: "alpha" }));
  resolvers.get(VAULT_CONFIG_PATH)("---\nproducts: [alpha, beta]\n---\n");

  const ctx = await pending;
  assert.equal(ctx.mode, "native");
  assert.equal(ctx.hasVaultConfig, true);
  assert.equal(ctx.selectedProduct, "alpha");
  assert.deepEqual(ctx.registeredProducts, ["alpha", "beta"]);
  assert.equal(started.length, 2);
});

test("isNativeDecisionClaim excludes superseded/retracted/withdrawn/rejected/dropped decisions while tracking inactive lineage", () => {
  assert.equal(isActiveDecisionStatus("active"), true);
  assert.equal(isActiveDecisionStatus("decided"), true);
  assert.equal(isActiveDecisionStatus(undefined), true);
  assert.equal(isActiveDecisionStatus(""), true);

  for (const status of [
    "superseded",
    "auto-superseded",
    "superseded-by-decision",
    "retracted",
    "retracted_by_author",
    "withdrawn",
    "rejected",
    "dropped",
  ]) {
    assert.equal(isActiveDecisionStatus(status), false, `expected ${status} to be inactive`);
    const claim = { kbId: "clm-1", kind: "decision", status };
    assert.equal(isNativeDecisionClaim(claim), false, `active decision predicate must reject ${status}`);
    assert.equal(isInactiveNativeDecisionClaim(claim), true, `inactive decision predicate must match ${status}`);
  }

  assert.equal(isNativeDecisionClaim({ kbId: "clm-active", kind: "decision", status: "active" }), true);
  assert.equal(isInactiveNativeDecisionClaim({ kbId: "clm-active", kind: "decision", status: "active" }), false);
  assert.equal(isNativeDecisionClaim({ kbId: "clm-tension", kind: "tension", status: "open" }), false);
  assert.equal(isInactiveNativeDecisionClaim({ kbId: "clm-tension", kind: "tension", status: "superseded" }), false);
});

test("NATIVE_MODEL_SNAPSHOT_QUERY fetches index-only Markdown assertions at NATIVE_ASSERTION_LIMIT without disk-projected sections", () => {
  assert.equal(NATIVE_SNAPSHOT_LIMIT, 1000);
  assert.equal(NATIVE_ASSERTION_LIMIT, 5000);
  assert.match(NATIVE_MODEL_SNAPSHOT_QUERY, new RegExp(`\\bassertion\\(first:\\s*${NATIVE_ASSERTION_LIMIT}\\)`));
  assert.match(NATIVE_MODEL_SNAPSHOT_QUERY, new RegExp(`\\bkbItem\\(first:\\s*${NATIVE_SNAPSHOT_LIMIT}\\)`));
  for (const field of [
    "kbId",
    "title",
    "confidence",
    "provenanceSource",
    "provenanceLocator",
    "provenanceQuoteHash",
    "supportsRows",
    "contradictsRows",
    "frontmatterSupports",
    "frontmatterRefines",
    "frontmatterContradicts",
    "frontmatterResolves",
    "frontmatterSupersedes",
  ]) {
    assert.match(NATIVE_MODEL_SNAPSHOT_QUERY, new RegExp(`\\b${field}\\b`), `expected index-backed field ${field}`);
  }
  assert.match(NATIVE_MODEL_SNAPSHOT_QUERY, /\bconcepts\s*\{\s*kbId name path\s*\}/);
  assert.doesNotMatch(
    NATIVE_MODEL_SNAPSHOT_QUERY,
    /\bsourcesSection\b/,
    "sourcesSection forces per-file Markdown disk reads and bypasses the server read cache",
  );
  assert.doesNotMatch(
    NATIVE_MODEL_SNAPSHOT_QUERY,
    /\bconnectionsSection\b/,
    "connectionsSection forces per-file Markdown disk reads and bypasses the server read cache",
  );

  const ungrounded = buildThinIceReport({
    items: [
      {
        kbId: "comp-billing",
        kind: "component",
        name: "Billing API",
        surfaceKind: "api",
        conceptIds: ["c-billing"],
      },
    ],
    assertions: [],
  });
  assert.equal(
    ungrounded.findings.some((f) => f.code === "UNGROUNDED_DESIGN_NODE" && f.subjectRef === "comp-billing"),
    true,
    "component without claims or Markdown assertions should flag UNGROUNDED_DESIGN_NODE",
  );

  const groundedByMarkdown = buildThinIceReport({
    items: [
      {
        kbId: "comp-billing",
        kind: "component",
        name: "Billing API",
        surfaceKind: "api",
        conceptIds: ["c-billing"],
      },
    ],
    assertions: [
      {
        kbId: "a-billing-rule",
        headline: "Billing API requires verified tax IDs",
        status: "active",
        path: "assertions/billing-rule.md",
        provenanceSource: "s-interview-01",
        provenanceLocator: "lines:10-14",
        provenanceQuoteHash: "sha256:abc",
        concepts: [{ kbId: "c-billing", name: "Billing", path: "concepts/billing.md" }],
      },
    ],
  });
  assert.equal(
    groundedByMarkdown.findings.some((f) => f.code === "UNGROUNDED_DESIGN_NODE" && f.subjectRef === "comp-billing"),
    false,
    "component grounded by a Markdown assertion via concept must not flag UNGROUNDED_DESIGN_NODE",
  );
});

test("INVARIANT_COVERAGE_QUERY fetches component status/mode and buildScopedInvariantCoverage flags proposed components as planned_only gaps", () => {
  assert.match(INVARIANT_COVERAGE_QUERY, /components:\s*kbItem[\s\S]*\bstatus\b/);
  assert.match(INVARIANT_COVERAGE_QUERY, /components:\s*kbItem[\s\S]*\bmode\b/);

  const scoped = buildScopedInvariantCoverage({
    kbRule: [
      {
        kbId: "rule-future-guard",
        ruleKind: "invariant",
        title: "Guardrail only enforced by proposed agent",
        severity: "critical",
        appliesToSurfaceKinds: ["agent"],
      },
    ],
    components: [
      {
        kbId: "comp-agent-future",
        kind: "component",
        name: "Proposed Agent",
        surfaceKind: "agent",
        status: "proposed",
        enforcesIds: ["rule-future-guard"],
      },
    ],
    kbTransition: [],
    kbCheck: [],
    kbClaim: [],
  });

  assert.equal(scoped.gapCount, 1);
  assert.equal(scoped.data.rows[0].coverageStatus, "planned_only");
  assert.deepEqual(scoped.data.rows[0].missingSurfaces, ["agent"]);
  assert.deepEqual(scoped.data.rows[0].activeEnforcers, []);
  assert.deepEqual(scoped.data.rows[0].plannedEnforcers.map((c) => c.kbId), ["comp-agent-future"]);
});

test("NATIVE_MODEL_SNAPSHOT_QUERY fetches entity/behavior fields needed by System native visualizers", () => {
  for (const field of ["canonicalKey", "lifecycleStates", "formalSpecRefs"]) {
    assert.match(NATIVE_MODEL_SNAPSHOT_QUERY, new RegExp(`\\b${field}\\b`), `expected kbItem field ${field}`);
  }
});

test("NATIVE_MODEL_SNAPSHOT_QUERY fetches index-only Concepts and resolves Concept owners and FK targets", () => {
  assert.match(NATIVE_MODEL_SNAPSHOT_QUERY, new RegExp(`\\bconcept\\(first:\\s*${NATIVE_ASSERTION_LIMIT}\\)`));
  assert.doesNotMatch(
    NATIVE_MODEL_SNAPSHOT_QUERY,
    /\brelatedConceptsSection\b/,
    "relatedConceptsSection reads Markdown files on disk and must stay out of the snapshot query",
  );

  const opportunity = {
    kbId: "c-opportunity",
    title: "Opportunity",
    name: "Opportunity",
    path: "concepts/opportunity.md",
    ref: { notePath: "concepts/opportunity.md", kind: "NOTE", nodeId: "note:concepts/opportunity.md" },
  };
  const agency = {
    kbId: "c-agency",
    title: "Federal Agency",
    name: "Federal Agency",
    path: "concepts/agency.md",
    ref: { notePath: "concepts/agency.md", kind: "NOTE", nodeId: "note:concepts/agency.md" },
  };
  const attrs = [
    {
      kbId: "attr-opp-id",
      name: "opportunity_id",
      keyRole: "pk",
      dataType: "uuid",
      ownerIds: ["c-opportunity"],
    },
    {
      kbId: "attr-opp-agency",
      name: "agency_id",
      keyRole: "fk",
      dataType: "uuid",
      ownerIds: ["c-opportunity"],
      referencesEntityIds: ["c-agency"],
    },
  ];

  const byId = indexNativeRecordsById({ attributes: attrs, concepts: [opportunity, agency] });
  assert.equal(byId.get("c-opportunity")?.ref?.notePath, "concepts/opportunity.md");
  assert.equal(byId.get("concepts/agency.md")?.name, "Federal Agency");
  assert.equal(byId.get("c-agency")?.ref?.notePath, "concepts/agency.md");

  const report = buildThinIceReport({
    concepts: [opportunity, agency],
    attributes: attrs,
  });
  const entitiesById = new Map(report.layers.logicalDataModel.entities.map((e) => [e.id, e]));
  assert.equal(entitiesById.get("c-opportunity")?.entityKind, "concept");
  assert.equal(entitiesById.get("c-opportunity")?.name, "Opportunity");
  assert.equal(entitiesById.get("c-opportunity")?.record?.ref?.notePath, "concepts/opportunity.md");
  assert.equal(entitiesById.get("c-agency")?.entityKind, "concept");
  assert.equal(entitiesById.get("c-agency")?.name, "Federal Agency");
  assert.equal(entitiesById.get("c-agency")?.record?.ref?.notePath, "concepts/agency.md");
  assert.equal(report.layers.logicalDataModel.foreignKeys[0]?.resolved, true);
});
