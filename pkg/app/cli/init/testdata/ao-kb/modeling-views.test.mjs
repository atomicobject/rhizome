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

  // 2. Explicit selection.json mode === "native": native even when legacy .kb/config/vault.md still exists.
  const explicitNative = await readPersistedProductContext(async (p) => {
    if (p === PERSISTED_SELECTION_PATH) return JSON.stringify({ formatVersion: 1, mode: "native", product: null });
    if (p === VAULT_CONFIG_PATH) return "---\nschemaVersion: 8\n---\n";
    return undefined;
  });
  assert.equal(explicitNative.mode, "native");
  assert.equal(explicitNative.hasLegacyModelBindings, false);
  assert.equal(resolveIsNativeMode(explicitNative, false), true);
  assert.equal(resolveIsNativeMode(explicitNative, true), true);

  // 3. Hybrid toolkit vault: vault.md + active manifest.json / ao-model.generated.graphql + native records -> stays toolkit.
  const hybridByManifest = await readPersistedProductContext(async (p) => {
    if (p === PERSISTED_SELECTION_PATH) return JSON.stringify({ formatVersion: 1, product: null });
    if (p === VAULT_CONFIG_PATH) return "---\nschemaVersion: 8\n---\n";
    if (p === PERSISTED_MODEL_MANIFEST_PATH) {
      return JSON.stringify({ status: "ready", sdlHash: "abc123", sources: [{ path: "artifacts/_assets/_model/features.yaml" }] });
    }
    return undefined;
  });
  assert.equal(hybridByManifest.hasVaultConfig, true);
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

test("NATIVE_MODEL_SNAPSHOT_QUERY fetches Markdown assertions at NATIVE_ASSERTION_LIMIT and grounds YAML components in buildThinIceReport", () => {
  assert.equal(NATIVE_SNAPSHOT_LIMIT, 1000);
  assert.equal(NATIVE_ASSERTION_LIMIT, 5000);
  assert.match(NATIVE_MODEL_SNAPSHOT_QUERY, new RegExp(`\\bassertion\\(first:\\s*${NATIVE_ASSERTION_LIMIT}\\)`));
  assert.match(NATIVE_MODEL_SNAPSHOT_QUERY, new RegExp(`\\bkbItem\\(first:\\s*${NATIVE_SNAPSHOT_LIMIT}\\)`));
  assert.match(NATIVE_MODEL_SNAPSHOT_QUERY, /\bprovenanceQuoteHash\b/);
  assert.match(NATIVE_MODEL_SNAPSHOT_QUERY, /\bconcepts\s*\{\s*aoId name path\s*\}/);
  assert.match(NATIVE_MODEL_SNAPSHOT_QUERY, /\bconnectionsSection\s*\{/);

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
