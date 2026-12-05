import assert from "node:assert/strict";
import test from "node:test";
import {
  INVARIANT_COVERAGE_QUERY,
  NATIVE_ASSERTION_LIMIT,
  NATIVE_MODEL_SNAPSHOT_QUERY,
  NATIVE_SNAPSHOT_LIMIT,
  PERSISTED_KNOWLEDGE_MANIFEST_PATH,
  PERSISTED_MODEL_MANIFEST_PATH,
  PERSISTED_MODEL_SDL_PATH,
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
} from "../../templates/starters/ao-kb/module/views/knowledge/lib/modeling.ts";

test("readPersistedProductContext and resolveIsNativeMode infer native mode from vault config without selection.json while preserving toolkit & legacy vaults", async () => {
  // 1. Fresh empty standalone native vault: no selection.json, no vault.md, no legacy manifest/SDL.
  // Must resolve to native EVEN BEFORE the first model/*.yaml record exists (so first ingestion uses ao-kb, not /ao-kb:process).
  const zeroCeremony = await readPersistedProductContext(async () => undefined);
  assert.equal(zeroCeremony.mode, "toolkit");
  assert.equal(zeroCeremony.hasVaultConfig, false);
  assert.equal(zeroCeremony.hasLegacyModelBindings, false);
  assert.equal(zeroCeremony.selectedProduct, null);
  assert.equal(resolveIsNativeMode(zeroCeremony, false), true);
  assert.equal(resolveIsNativeMode(zeroCeremony, true), true);

  // 2. Explicit selection.json mode === "native": native even when legacy .kb/config/vault.md still exists,
  // and never reads large legacy model bindings (manifest.json / ao-model.generated.graphql).
  const explicitNativeReads = [];
  const explicitNative = await readPersistedProductContext(async (p) => {
    explicitNativeReads.push(p);
    if (p === PERSISTED_SELECTION_PATH) return JSON.stringify({ formatVersion: 1, mode: "native", product: null });
    if (p === VAULT_CONFIG_PATH) return "---\nschemaVersion: 8\n---\n";
    return undefined;
  });
  assert.equal(explicitNative.mode, "native");
  assert.equal(explicitNative.hasLegacyModelBindings, false);
  assert.equal(resolveIsNativeMode(explicitNative, false), true);
  assert.equal(resolveIsNativeMode(explicitNative, true), true);
  assert.equal(explicitNativeReads.includes(PERSISTED_MODEL_MANIFEST_PATH), false);
  assert.equal(explicitNativeReads.includes(PERSISTED_MODEL_SDL_PATH), false);

  // 3. Hybrid toolkit vault with vault.md: vault.md already proves toolkit mode, so large
  // manifest.json / ao-model.generated.graphql files are skipped on load.
  const hybridVaultReads = [];
  const hybridByVaultConfig = await readPersistedProductContext(async (p) => {
    hybridVaultReads.push(p);
    if (p === PERSISTED_SELECTION_PATH) return JSON.stringify({ formatVersion: 1, product: null });
    if (p === VAULT_CONFIG_PATH) return "---\nschemaVersion: 8\n---\n";
    if (p === PERSISTED_MODEL_MANIFEST_PATH) {
      return JSON.stringify({ status: "ready", sdlHash: "abc123", sources: [{ path: "artifacts/_assets/_model/features.yaml" }] });
    }
    return undefined;
  });
  assert.equal(hybridByVaultConfig.hasVaultConfig, true);
  assert.equal(resolveIsNativeMode(hybridByVaultConfig, true), false);
  assert.equal(resolveIsNativeMode(hybridByVaultConfig, false), false);
  assert.equal(hybridVaultReads.includes(PERSISTED_MODEL_MANIFEST_PATH), false);
  assert.equal(hybridVaultReads.includes(PERSISTED_MODEL_SDL_PATH), false);

  // 3b. Vault without vault.md but with active manifest.json or ao-model.generated.graphql -> stays toolkit.
  const hybridByManifest = await readPersistedProductContext(async (p) => {
    if (p === PERSISTED_SELECTION_PATH) return JSON.stringify({ formatVersion: 1, product: null });
    if (p === PERSISTED_MODEL_MANIFEST_PATH) {
      return JSON.stringify({ status: "ready", sdlHash: "abc123", sources: [{ path: "artifacts/_assets/_model/features.yaml" }] });
    }
    return undefined;
  });
  assert.equal(hybridByManifest.hasVaultConfig, false);
  assert.equal(hybridByManifest.hasLegacyModelBindings, true);
  assert.equal(resolveIsNativeMode(hybridByManifest, true), false);
  assert.equal(resolveIsNativeMode(hybridByManifest, false), false);

  const hybridBySdl = await readPersistedProductContext(async (p) =>
    p === PERSISTED_MODEL_SDL_PATH ? "type AOKBModel_feature_single @node { aoId: String }" : undefined,
  );
  assert.equal(hybridBySdl.hasLegacyModelBindings, true);
  assert.equal(resolveIsNativeMode(hybridBySdl, true), false);

  // 4. Legacy schemaVersion 5 vault (with or without selection.json): has .kb/config/vault.md, no legacy model bindings -> stays legacy toolkit.
  const legacyV5 = await readPersistedProductContext(async (p) => {
    if (p === VAULT_CONFIG_PATH) return "---\nschemaVersion: 5\n---\n";
    if (p === PERSISTED_KNOWLEDGE_MANIFEST_PATH) return JSON.stringify({ status: "ready", context: { product: null } });
    if (p === PERSISTED_MODEL_MANIFEST_PATH) return JSON.stringify({ status: "not applicable" });
    return undefined;
  });
  assert.equal(legacyV5.hasVaultConfig, true);
  assert.equal(legacyV5.hasLegacyModelBindings, false);
  assert.equal(resolveIsNativeMode(legacyV5, false), false);

  // 5. While context is still loading (undefined), do not prematurely flicker to native.
  assert.equal(resolveIsNativeMode(undefined, true), false);
});

test("readPersistedProductContext fires selection, knowledge-manifest, and vault config reads in parallel", async () => {
  const started = [];
  const resolvers = new Map();
  const pending = readPersistedProductContext(
    (p) =>
      new Promise((resolve) => {
        started.push(p);
        resolvers.set(p, resolve);
      }),
  );

  // All three lightweight context reads must be in flight concurrently before any resolves.
  assert.deepEqual(started, [
    PERSISTED_SELECTION_PATH,
    PERSISTED_KNOWLEDGE_MANIFEST_PATH,
    VAULT_CONFIG_PATH,
  ]);

  resolvers.get(PERSISTED_SELECTION_PATH)(JSON.stringify({ formatVersion: 1, product: "alpha" }));
  resolvers.get(PERSISTED_KNOWLEDGE_MANIFEST_PATH)(
    JSON.stringify({ status: "ready", context: { product: "alpha", products: ["alpha", "beta"] } }),
  );
  resolvers.get(VAULT_CONFIG_PATH)("---\nproducts: [alpha, beta]\n---\n");

  const ctx = await pending;
  assert.equal(ctx.mode, "toolkit");
  assert.equal(ctx.hasVaultConfig, true);
  assert.equal(ctx.selectedProduct, "alpha");
  assert.deepEqual(ctx.registeredProducts, ["alpha", "beta"]);
  assert.equal(started.length, 3, "must not read manifest.json or ao-model.generated.graphql when vault.md is present");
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
    const claim = { aoId: "clm-1", kind: "decision", status };
    assert.equal(isNativeDecisionClaim(claim), false, `active decision predicate must reject ${status}`);
    assert.equal(isInactiveNativeDecisionClaim(claim), true, `inactive decision predicate must match ${status}`);
  }

  assert.equal(isNativeDecisionClaim({ aoId: "clm-active", kind: "decision", status: "active" }), true);
  assert.equal(isInactiveNativeDecisionClaim({ aoId: "clm-active", kind: "decision", status: "active" }), false);
  assert.equal(isNativeDecisionClaim({ aoId: "clm-tension", kind: "tension", status: "open" }), false);
  assert.equal(isInactiveNativeDecisionClaim({ aoId: "clm-tension", kind: "tension", status: "superseded" }), false);
});

test("NATIVE_MODEL_SNAPSHOT_QUERY fetches index-only Markdown assertions at NATIVE_ASSERTION_LIMIT without disk-projected sections", () => {
  assert.equal(NATIVE_SNAPSHOT_LIMIT, 1000);
  assert.equal(NATIVE_ASSERTION_LIMIT, 5000);
  assert.match(NATIVE_MODEL_SNAPSHOT_QUERY, new RegExp(`\\bassertion\\(first:\\s*${NATIVE_ASSERTION_LIMIT}\\)`));
  assert.match(NATIVE_MODEL_SNAPSHOT_QUERY, new RegExp(`\\bkbItem\\(first:\\s*${NATIVE_SNAPSHOT_LIMIT}\\)`));
  for (const field of [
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
  assert.match(NATIVE_MODEL_SNAPSHOT_QUERY, /\bconcepts\s*\{\s*aoId name path\s*\}/);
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
        aoId: "comp-billing",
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
        aoId: "comp-billing",
        kind: "component",
        name: "Billing API",
        surfaceKind: "api",
        conceptIds: ["c-billing"],
      },
    ],
    assertions: [
      {
        aoId: "a-billing-rule",
        headline: "Billing API requires verified tax IDs",
        status: "active",
        path: "assertions/billing-rule.md",
        provenanceSource: "s-interview-01",
        provenanceLocator: "lines:10-14",
        provenanceQuoteHash: "sha256:abc",
        concepts: [{ aoId: "c-billing", name: "Billing", path: "concepts/billing.md" }],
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
        aoId: "rule-future-guard",
        ruleKind: "invariant",
        title: "Guardrail only enforced by proposed agent",
        severity: "critical",
        appliesToSurfaceKinds: ["agent"],
      },
    ],
    components: [
      {
        aoId: "comp-agent-future",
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
  assert.deepEqual(scoped.data.rows[0].plannedEnforcers.map((c) => c.aoId), ["comp-agent-future"]);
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
    aoId: "c-opportunity",
    title: "Opportunity",
    name: "Opportunity",
    path: "concepts/opportunity.md",
    ref: { notePath: "concepts/opportunity.md", kind: "NOTE", nodeId: "note:concepts/opportunity.md" },
  };
  const agency = {
    aoId: "c-agency",
    title: "Federal Agency",
    name: "Federal Agency",
    path: "concepts/agency.md",
    ref: { notePath: "concepts/agency.md", kind: "NOTE", nodeId: "note:concepts/agency.md" },
  };
  const attrs = [
    {
      aoId: "attr-opp-id",
      name: "opportunity_id",
      keyRole: "pk",
      dataType: "uuid",
      ownerIds: ["c-opportunity"],
    },
    {
      aoId: "attr-opp-agency",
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
