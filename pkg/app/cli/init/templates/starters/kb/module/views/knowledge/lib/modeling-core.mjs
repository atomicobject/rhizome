/**
 * Deterministic, browser-safe modeling & inquiry core for Knowledge Base (SPEC-0144 v5).
 *
 * Pure ES module with zero Node-only imports and zero TypeScript syntax so it runs
 * identically in Node 22+ scripts/tests and Vite/TypeScript browser views.
 *
 * Obeys SPEC-0135 R1:
 * - Never mutates inputs.
 * - Keeps authored truth separate from deterministic computed checks.
 * - Every emitted finding cites its deterministic rule, subjectRef, and evidenceRefs.
 * - Missing or truncated inputs are surfaced explicitly rather than inferred as complete.
 */

export const CANONICAL_PREDICATES = Object.freeze([
  // Epistemic / Argumentation
  "supports",
  "challenges",
  "contradicts",
  "supersedes",
  "refines",
  "falsifies",
  "annotates",
  // Decision / Tension / Options
  "blocks",
  "resolves",
  "chooses",
  "rejects",
  "competes_with",
  // Architecture / Data / Behavior / Verification
  "enforces",
  "violates",
  "depends_on",
  "maps_to",
  "owns",
  "triggers",
  "implements",
  "verifies",
]);

export const ITEM_KINDS = Object.freeze([
  "workflow",
  "step",
  "component",
  "contract",
  "entity",
  "behavior",
  "state",
  "event",
  "command",
  "policy",
  "option",
  "actor",
]);

export const CLAIM_KINDS = Object.freeze([
  "assertion",
  "hypothesis",
  "tension",
  "decision",
  "specimen",
  "falsifier",
  "relation",
  "follow-up",
  "question",
  "risk",
]);

export const RULE_KINDS = Object.freeze([
  "invariant",
  "hard_requirement",
  "business_rule",
  "review_rule",
  "mapping_rule",
  "guardrail",
  "ux_constraint",
  "modeling_convention",
]);

export const CHECK_KINDS = Object.freeze([
  "eval",
  "falsifier",
  "reconciliation",
  "unit_test",
  "integration_test",
  "property_test",
  "tla_proof",
]);

export const SEVERITY_RANK = Object.freeze({
  critical: 4,
  high: 3,
  medium: 2,
  low: 1,
});

export const DIAGNOSTIC_CODE_PRIORITY = Object.freeze({
  VIOLATED_INVARIANT: 10,
  FAILING_OR_UNRUN_CHECK: 20,
  UNCOVERED_INVARIANT: 30,
  STALE_PROOF: 35,
  DATA_MODEL_COLLISION: 40,
  PREMATURE_COMMITMENT: 50,
  DANGLING_RESOLUTION: 55,
  UNRESOLVED_HIGH_TENSION: 60,
  UNCONSTRAINED_AGENT_OR_MCP: 65,
  CROSS_PRODUCT_LEAK: 70,
  UNREADABLE_MODEL_FILE: 72,
  TRUNCATED_READ: 75,
  SINGLE_SPEAKER_CONCENTRATION: 80,
  CIRCULAR_GROUNDING: 85,
  DUPLICATE_ORIGIN_INFLATION: 90,
  DUPLICATE_ORIGIN_AMPLIFICATION: 90,
  UNVERIFIED_QUOTE: 100,
  CONTESTED_STEP: 110,
  ORPHAN_BEHAVIOR_NODE: 120,
  UNLINKED_INVARIANT: 125,
  MISSING_GUARD_ENFORCEMENT: 130,
  MISSING_CONTRACT_TARGET: 135,
  MISSING_PK: 140,
  MISSING_ACTOR: 145,
  UNGROUNDED_STEP: 150,
  UNGROUNDED_DESIGN_NODE: 155,
  NON_MONOTONIC_ORDER: 160,
  UNSUPPORTED_LOCATOR_SCHEME: 900,
});

const PLANNED_COMPONENT_STATUSES = new Set([
  "proposed",
  "planned",
  "draft",
  "exploratory",
  "hypothesis",
]);
const INACTIVE_COMPONENT_STATUSES = new Set([
  "proposed",
  "planned",
  "paused",
  "deprecated",
  "retired",
  "draft",
  "archived",
  "exploratory",
  "hypothesis",
  "superseded",
  "withdrawn",
  "rejected",
  "dropped",
]);
const TIMESTAMP_LOCATOR_RE = /^\d{1,2}:\d{2}(?::\d{2})?(?:-\d{1,2}:\d{2}(?::\d{2})?)?$/;
const LINE_LOCATOR_RE = /^L\d+(?:-L\d+)?$/;
const CLIENT_AUDIENCES = new Set(["client", "external", "public", "client-ready", "client_ready"]);

const BEHAVIOR_NODE_KINDS = new Set(["behavior", "state", "event", "command", "policy"]);
const CHALLENGING_PREDICATES = new Set([
  "challenges",
  "contradicts",
  "falsifies",
  "violates",
  "blocks",
]);
const SUPPORTING_PREDICATES = new Set(["supports", "refines", "verifies"]);
export const CLOSED_STATUSES = new Set([
  "resolved",
  "closed",
  "settled",
  "accepted",
  "retracted",
  "withdrawn",
  "superseded",
  "auto-superseded",
  "dropped",
  "rejected",
  "dismissed",
]);
const CLOSED_STATUS_PREFIXES = [
  "resolved-",
  "resolved_",
  "closed-",
  "closed_",
  "settled-",
  "settled_",
  "accepted-",
  "accepted_",
  "auto-superseded",
  "superseded-",
  "superseded_",
  "withdrawn-",
  "retracted-",
];
export const RESTRICTED_SENSITIVITIES = new Set([
  "internal",
  "team-only",
  "team_only",
  "restricted",
  "confidential",
  "leadership",
  "private",
]);
const CHALLENGING_LEGACY_RELATIONS = new Set([
  "contradicts",
  "challenges",
  "refutes",
  "opposes",
  "disputes",
  "falsifies",
  "violates",
  "blocks",
  "conflicts_with",
  "conflicts-with",
  "contradicted-by",
  "contradicted_by",
]);
export const PASSING_EVAL_STATUSES = new Set(["passing", "pass", "passed", "verified", "ok", "green"]);
export const FAILING_EVAL_STATUSES = new Set(["failing", "fail", "failed", "error", "red"]);
const AGENT_OR_MCP_SURFACES = new Set([
  "agent",
  "autonomous_agent",
  "mcp",
  "mcp_server",
  "mcp_tool",
]);
export const PK_KEY_ROLES = new Set(["pk", "primary", "primary_key", "composite_pk"]);
const OWNED_ROOT_DIRS = new Set(["assertions", "sources", "concepts", "artifacts", "model"]);

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

function normLower(value) {
  return typeof value === "string" ? value.trim().toLowerCase() : "";
}

function normSeverity(value, fallback = "medium") {
  const s = normLower(value);
  if (s === "hard") return "high";
  return Object.prototype.hasOwnProperty.call(SEVERITY_RANK, s) ? s : fallback;
}

function normalizePath(raw) {
  if (typeof raw !== "string") return "";
  return raw.replace(/\\/g, "/").replace(/^\.\//, "").replace(/^\/+/, "");
}

function pathOf(record) {
  if (!record || typeof record !== "object") return "";
  return normalizePath(record.notePath ?? record.ref?.notePath ?? record.path ?? "");
}

function idOf(record) {
  if (!record || typeof record !== "object") return "";
  const candidate =
    record.kbId ??
    record.aoId ??
    record.id ??
    record.ref?.ref ??
    record.notePath ??
    record.ref?.notePath ??
    record.path ??
    "";
  return typeof candidate === "string" ? candidate.trim() : String(candidate ?? "");
}

function labelOf(record) {
  if (!record || typeof record !== "object") return "";
  return (
    record.name ??
    record.title ??
    record.headline ??
    record.statement ??
    idOf(record)
  );
}

function listOfStrings(value) {
  if (value == null) return [];
  if (typeof value === "string") {
    const trimmed = value.trim();
    return trimmed ? [trimmed] : [];
  }
  if (!Array.isArray(value)) return [];
  const out = [];
  const seen = new Set();
  for (const item of value) {
    if (typeof item !== "string") continue;
    const trimmed = item.trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    out.push(trimmed);
  }
  return out;
}

/**
 * Extracts target IDs from either a mirrored `*Ids` scalar array or a hydrated
 * relation array/YAML scalar array, deduplicated in authored order.
 */
function linkedIds(record, idsField, relField) {
  if (!record || typeof record !== "object") return [];
  const out = [];
  const seen = new Set();
  const push = (val) => {
    if (typeof val === "string") {
      const trimmed = val.trim();
      if (trimmed && !seen.has(trimmed)) {
        seen.add(trimmed);
        out.push(trimmed);
      }
      return;
    }
    if (val && typeof val === "object") {
      const targetId = idOf(val);
      if (targetId && !seen.has(targetId)) {
        seen.add(targetId);
        out.push(targetId);
      }
    }
  };
  for (const raw of [record[idsField], record[relField]]) {
    if (Array.isArray(raw)) {
      for (const entry of raw) push(entry);
    } else if (raw != null) {
      push(raw);
    }
  }
  return out;
}

function isOpenStatus(status) {
  const s = normLower(status);
  if (!s) return true;
  if (CLOSED_STATUSES.has(s)) return false;
  return !CLOSED_STATUS_PREFIXES.some((prefix) => s.startsWith(prefix));
}

export function isRestrictedSensitivity(value) {
  const s = normLower(value);
  return s.length > 0 && RESTRICTED_SENSITIVITIES.has(s);
}

export function recordSensitivity(record) {
  if (!record || typeof record !== "object") return undefined;
  return record.sensitivity ?? record.projectSensitivity;
}

export function isRecordRestricted(record) {
  return isRestrictedSensitivity(recordSensitivity(record));
}

export function normalizeAudience(value) {
  const a = normLower(value);
  return CLIENT_AUDIENCES.has(a) ? "client" : "internal";
}

export function isActiveEnforcingComponent(comp) {
  if (!comp || typeof comp !== "object") return false;
  if (normLower(comp.mode) === "to_be") return false;
  const status = normLower(comp.status);
  if (status && INACTIVE_COMPONENT_STATUSES.has(status)) return false;
  return true;
}

function isPlannedEnforcingComponent(comp) {
  if (!comp || typeof comp !== "object") return false;
  if (normLower(comp.mode) === "to_be") return true;
  const status = normLower(comp.status);
  return status.length > 0 && PLANNED_COMPONENT_STATUSES.has(status);
}

function isPassingCheck(check) {
  return PASSING_EVAL_STATUSES.has(normLower(check?.evalStatus));
}

function isClaimGrounded(claim) {
  if (!claim || typeof claim !== "object") return false;
  if (typeof claim.provenanceSource === "string" && claim.provenanceSource.trim().length > 0) {
    return true;
  }
  if (linkedIds(claim, "evidenceIds", "evidence").length > 0) {
    return true;
  }
  if (normLower(claim.attestation) === "verified") {
    return true;
  }
  return false;
}

export const INACTIVE_DECISION_STATUSES = new Set([
  "draft",
  "proposed",
  "candidate",
  "pending",
  "withdrawn",
  "retracted",
  "superseded",
  "auto-superseded",
  "archived",
  "rejected",
  "dropped",
  "closed",
  "resolved",
  "obsolete",
  "deprecated",
]);
const INACTIVE_DECISION_STATUS_PREFIXES = [
  "draft-",
  "draft_",
  "proposed-",
  "proposed_",
  "candidate-",
  "candidate_",
  "pending-",
  "pending_",
  "withdrawn-",
  "withdrawn_",
  "retracted-",
  "retracted_",
  "superseded-",
  "superseded_",
  "auto-superseded",
  "archived-",
  "archived_",
  "rejected-",
  "rejected_",
  "dropped-",
  "dropped_",
  "closed-",
  "closed_",
  "resolved-",
  "resolved_",
  "obsolete-",
  "obsolete_",
  "deprecated-",
  "deprecated_",
];

function isActiveClaim(claim) {
  const s = normLower(claim?.status);
  return s !== "retracted" && s !== "superseded" && s !== "rejected" && s !== "dropped";
}

function isActiveDecisionClaim(claim) {
  if (!claim || typeof claim !== "object") return false;
  if (normLower(claim.kind) !== "decision") return false;
  const s = normLower(claim.status);
  if (!s) return true;
  if (INACTIVE_DECISION_STATUSES.has(s)) return false;
  return !INACTIVE_DECISION_STATUS_PREFIXES.some((prefix) => s.startsWith(prefix));
}

function isChallengingClaim(claim) {
  if (!claim || typeof claim !== "object") return false;
  if (!isActiveClaim(claim)) return false;
  if (CHALLENGING_PREDICATES.has(normLower(claim.predicate))) return true;
  const kind = normLower(claim.kind);
  if ((kind === "tension" || kind === "risk") && isOpenStatus(claim.status)) return true;
  return false;
}

function isSupportingClaim(claim) {
  if (!claim || typeof claim !== "object") return false;
  if (!isActiveClaim(claim)) return false;
  const kind = normLower(claim.kind);
  const pred = normLower(claim.predicate);
  if (kind === "tension" || kind === "falsifier" || kind === "risk" || kind === "question" || kind === "follow-up") return false;
  if (CHALLENGING_PREDICATES.has(pred) || pred === "rejects") return false;
  if (SUPPORTING_PREDICATES.has(pred)) return true;
  if (kind === "hypothesis") return false;
  // Assertions, decisions, specimens, or annotating claims without an adversarial predicate count as supporting context.
  return !pred || pred === "annotates" || pred === "implements" || pred === "enforces" || kind === "assertion";
}

function makeFlag({ code, severity = "medium", rule, subjectRef, message, evidenceRefs = [], details }) {
  const flag = {
    code,
    severity: normSeverity(severity, "medium"),
    rule,
    subjectRef: subjectRef || "",
    message,
    evidenceRefs: listOfStrings(evidenceRefs),
  };
  if (details !== undefined) {
    flag.details = details;
  }
  return flag;
}

function flagCodePriority(flag) {
  const code = String(flag?.code ?? "");
  if (code === "UNVERIFIED_QUOTE") {
    if (flag?.details?.rollup === true) return 850;
    const storage = normLower(flag?.details?.storage);
    const np = normalizePath(flag?.details?.notePath ?? "");
    const isLegacyAssertion =
      storage === "assertion" ||
      (!storage &&
        (np.startsWith("assertions/") ||
          /\/assertions\//.test(np) ||
          /^Assertion\b/.test(String(flag?.message ?? ""))));
    return isLegacyAssertion ? 105 : 100;
  }
  return Object.prototype.hasOwnProperty.call(DIAGNOSTIC_CODE_PRIORITY, code)
    ? DIAGNOSTIC_CODE_PRIORITY[code]
    : 500;
}

function compareFlags(a, b) {
  const rankDiff = (SEVERITY_RANK[b.severity] ?? 0) - (SEVERITY_RANK[a.severity] ?? 0);
  if (rankDiff !== 0) return rankDiff;
  const prioDiff = flagCodePriority(a) - flagCodePriority(b);
  if (prioDiff !== 0) return prioDiff;
  const codeDiff = String(a.code ?? "").localeCompare(String(b.code ?? ""));
  if (codeDiff !== 0) return codeDiff;
  const subjDiff = String(a.subjectRef ?? "").localeCompare(String(b.subjectRef ?? ""));
  if (subjDiff !== 0) return subjDiff;
  return String(a.message ?? "").localeCompare(String(b.message ?? ""));
}

function sortFlags(flags) {
  return [...flags].sort(compareFlags);
}

function dedupeAndSortFlags(flags) {
  const seen = new Set();
  const out = [];
  for (const flag of flags) {
    const key = `${flag.code}|${flag.subjectRef}|${flag.rule}|${flag.message}`;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(flag);
  }
  return sortFlags(out);
}

function indexById(records) {
  const map = new Map();
  for (const rec of records ?? []) {
    const id = idOf(rec);
    if (id && !map.has(id)) map.set(id, rec);
  }
  return map;
}

function collectAllRecordReferences(record) {
  if (!record || typeof record !== "object") return [];
  const pairs = [
    ["parentIds", "parent"],
    ["conceptIds", "concept"],
    ["handledByIds", "handledBy"],
    ["dependsOnIds", "dependsOn"],
    ["enforcesIds", "enforces"],
    ["governedByIds", "governedBy"],
    ["automatesIds", "automates"],
    ["carriesIds", "carries"],
    ["subjectIds", "subjects"],
    ["objectIds", "objects"],
    ["evidenceIds", "evidence"],
    ["appliesToIds", "appliesTo"],
    ["sourceSystemIds", "sourceSystems"],
    ["targetSystemIds", "targetSystems"],
    ["ownerIds", "owner"],
    ["referencesEntityIds", "referencesEntity"],
    ["behaviorIds", "behavior"],
    ["fromStateIds", "fromState"],
    ["eventIds", "event"],
    ["toStateIds", "toState"],
    ["emittedByIds", "emittedBy"],
    ["verifiesIds", "verifies"],
  ];
  const out = [];
  const seen = new Set();
  for (const [idsField, relField] of pairs) {
    for (const target of linkedIds(record, idsField, relField)) {
      if (!seen.has(target)) {
        seen.add(target);
        out.push(target);
      }
    }
  }
  return out;
}

function uniqueSorted(values) {
  return [...new Set(values.filter(Boolean))].sort((a, b) => a.localeCompare(b));
}

// ---------------------------------------------------------------------------
// 1. Product Scope
// ---------------------------------------------------------------------------

/**
 * Resolves a record's effective product scope from its path and product tags.
 * Supports both Markdown spine notes (`path`) and YAML RECORDs (`notePath` / `ref.notePath`).
 */
export function resolveRecordProductScope(record, registeredProducts = []) {
  const registered = new Set(listOfStrings(registeredProducts));
  const p = pathOf(record);

  if (p) {
    const parts = p.split("/");
    // 1. Marked product root: products/<slug>/...
    if (parts[0] === "products" && parts.length >= 2 && parts[1]) {
      return { kind: "product", products: [parts[1]], source: "path" };
    }
    // 2. Multi-flat / owned folder: <dir>/<slug>/... when <slug> is a registered product.
    if (parts.length >= 3 && registered.size > 0) {
      const [root, folder, child, ...rest] = parts;
      if (registered.has(folder) && (OWNED_ROOT_DIRS.has(root) || parts.length >= 3)) {
        return { kind: "product", products: [folder], source: "path" };
      }
      // artifacts/<group>/<slug>/<file> (matches scope.mjs knowledgeProductTags)
      if (root === "artifacts" && rest.length > 0 && !folder.startsWith("_") && registered.has(child)) {
        return { kind: "product", products: [child], source: "path" };
      }
    }
  }

  // 3. Explicit `products:` tags (also accepting kbProductTags / aoProductTags / v_products).
  const rawTags = record?.products ?? record?.kbProductTags ?? record?.aoProductTags ?? record?.v_products;
  const tags = listOfStrings(rawTags);
  if (tags.length === 0) {
    return { kind: "shared", products: ["*"], source: "implicit-shared" };
  }
  if (tags.includes("*")) {
    return { kind: "shared", products: tags, source: "tags" };
  }
  return { kind: "product", products: tags, source: "tags" };
}

/**
 * Normalizes single-product (`selectedProduct`) or multi-product (`selectedProducts`, Array/Set)
 * selection into either `null` (unrestricted / account-wide) or a non-empty deduplicated array of slugs.
 */
export function normalizeSelectedProducts(selectedProduct, selectedProducts = null) {
  const raw =
    selectedProducts != null &&
    ((Array.isArray(selectedProducts) && selectedProducts.length > 0) ||
      (selectedProducts instanceof Set && selectedProducts.size > 0) ||
      (typeof selectedProducts === "string" && selectedProducts.trim().length > 0))
      ? selectedProducts
      : selectedProduct;

  if (raw == null) return null;
  const list =
    raw instanceof Set
      ? [...raw]
      : Array.isArray(raw)
        ? raw
        : typeof raw === "string"
          ? [raw]
          : [];
  const cleaned = [];
  const seen = new Set();
  for (const item of list) {
    if (typeof item !== "string") continue;
    const trimmed = item.trim();
    if (!trimmed) continue;
    if (trimmed === "*") return null;
    if (!seen.has(trimmed)) {
      seen.add(trimmed);
      cleaned.push(trimmed);
    }
  }
  return cleaned.length > 0 ? cleaned : null;
}

/**
 * Returns whether a Markdown spine note or YAML RECORD is in scope for `selectedProduct`
 * (a single slug, `"*"`, `null`, or a multi-product Array/Set of allowed slugs).
 * - Missing/null/empty/`"*"` admits all records.
 * - `products/<slug>/...` belongs exclusively to `<slug>`.
 * - `<dir>/<slug>/...` (where `<slug>` is in `registeredProducts`) belongs exclusively to `<slug>`.
 * - `products:` array containing `"*"` or missing/empty means shared (admitted for any product).
 */
export function inSelectedProductScope(record, selectedProduct, registeredProducts = []) {
  const allowed = normalizeSelectedProducts(selectedProduct);
  if (!allowed) return true;
  if (!record || typeof record !== "object") return false;
  const scope = resolveRecordProductScope(record, registeredProducts);
  if (scope.kind === "shared") return true;
  return scope.products.some((p) => allowed.includes(p));
}

export const recordInSelectedProduct = inSelectedProductScope;

/**
 * Returns a non-mutating copy of `snapshot` scoped to `selectedProduct` / `selectedProducts`.
 */
export function filterSnapshotByScope(snapshot = {}, opts = {}) {
  const allowed = normalizeSelectedProducts(
    opts.selectedProduct ?? snapshot.selectedProduct ?? null,
    opts.selectedProducts ?? snapshot.selectedProducts ?? null,
  );
  const registeredProducts = opts.registeredProducts ?? snapshot.registeredProducts ?? [];
  if (!allowed) {
    return {
      ...snapshot,
      selectedProduct: opts.selectedProduct ?? snapshot.selectedProduct ?? null,
      selectedProducts: null,
    };
  }
  const scoped = {
    ...snapshot,
    selectedProduct: allowed.length === 1 ? allowed[0] : null,
    selectedProducts: allowed,
  };
  for (const key of SNAPSHOT_COLLECTIONS) {
    if (Array.isArray(snapshot[key])) {
      scoped[key] = snapshot[key].filter((r) => inSelectedProductScope(r, allowed, registeredProducts));
    }
  }
  return scoped;
}

// ---------------------------------------------------------------------------
// 2. Workflow Swimlanes
// ---------------------------------------------------------------------------

const EXPLORATORY_ITEM_STATUSES = new Set(["proposed", "exploratory", "draft", "hypothesis"]);

function isExploratoryItem(item) {
  if (!item || typeof item !== "object") return false;
  const kind = normLower(item.kind);
  const status = normLower(item.status);
  const mode = normLower(item.mode);
  return kind === "option" || mode === "to_be" || EXPLORATORY_ITEM_STATUSES.has(status);
}

function isGroundedLegacyAssertion(assertion) {
  if (!assertion || typeof assertion !== "object") return false;
  const status = normLower(assertion.status);
  if (status === "superseded" || status === "withdrawn" || status === "retracted" || status === "archived") {
    return false;
  }
  const kind = normLower(assertion.kind);
  if (kind === "question" || kind === "tension" || kind === "contradiction") {
    return false;
  }
  const hasProv = typeof assertion.provenanceSource === "string" && assertion.provenanceSource.trim().length > 0;
  const hasSource = typeof assertion.source === "string" && assertion.source.trim().length > 0;
  const hasMdSources = Array.isArray(assertion._mdSources) && assertion._mdSources.length > 0;
  const hasSources = Array.isArray(assertion.sources) && assertion.sources.length > 0;
  const hasSourcesSection =
    Array.isArray(assertion.sourcesSection?.citations) && assertion.sourcesSection.citations.length > 0;
  const hasEvidence = linkedIds(assertion, "evidenceIds", "evidence").length > 0;
  return hasProv || hasSource || hasMdSources || hasSources || hasSourcesSection || hasEvidence;
}

function extractLegacyTargetStem(raw) {
  const cleaned = raw
    .replace(/^\[\[|\]\]$/g, "")
    .split("|")[0]
    .split("#")[0]
    .trim()
    .replace(/\.md$/i, "");
  if (!cleaned) return "";
  const parts = cleaned.split("/");
  return parts[parts.length - 1].trim();
}

function addLegacyTarget(set, raw) {
  if (typeof raw === "string") {
    const trimmed = raw.trim();
    if (!trimmed) return;
    set.add(trimmed);
    const stem = extractLegacyTargetStem(trimmed);
    if (stem) set.add(stem);
    return;
  }
  if (raw && typeof raw === "object") {
    const tid = idOf(raw);
    if (tid) addLegacyTarget(set, tid);
    const p = pathOf(raw);
    if (p) addLegacyTarget(set, p);
  }
}

function collectLegacyAssertionTargets(assertion) {
  const opposed = new Set();
  if (Array.isArray(assertion._mdConnections)) {
    for (const conn of assertion._mdConnections) {
      if (conn && typeof conn.target === "string" && CHALLENGING_LEGACY_RELATIONS.has(normLower(conn.relation))) {
        addLegacyTarget(opposed, conn.target);
      }
    }
  }
  for (const raw of listOfStrings(assertion.frontmatterContradicts)) addLegacyTarget(opposed, raw);
  for (const raw of listOfStrings(assertion.contradictsRows)) addLegacyTarget(opposed, raw);
  if (Array.isArray(assertion.connectionsSection?.contradicts)) {
    for (const entry of assertion.connectionsSection.contradicts) addLegacyTarget(opposed, entry);
  }
  if (assertion.connections && typeof assertion.connections === "object" && !Array.isArray(assertion.connections)) {
    for (const [rel, targets] of Object.entries(assertion.connections)) {
      if (!CHALLENGING_LEGACY_RELATIONS.has(normLower(rel))) continue;
      for (const t of listOfStrings(targets)) addLegacyTarget(opposed, t);
    }
  }

  const out = new Set();
  const addPositive = (raw) => {
    const tmp = new Set();
    addLegacyTarget(tmp, raw);
    for (const candidate of tmp) {
      if (opposed.has(candidate)) return;
    }
    for (const candidate of tmp) out.add(candidate);
  };

  for (const id of linkedIds(assertion, "subjectIds", "subjects")) addPositive(id);
  for (const id of linkedIds(assertion, "objectIds", "objects")) addPositive(id);
  for (const id of linkedIds(assertion, "conceptIds", "concepts")) addPositive(id);
  if (Array.isArray(assertion.concepts)) {
    for (const c of assertion.concepts) addPositive(c);
  }
  for (const id of listOfStrings(assertion.about)) addPositive(id);
  for (const id of listOfStrings(assertion.supportsRows)) addPositive(id);
  for (const id of listOfStrings(assertion.frontmatterSupports)) addPositive(id);
  for (const id of listOfStrings(assertion.frontmatterRefines)) addPositive(id);
  if (assertion.connectionsSection && typeof assertion.connectionsSection === "object") {
    for (const key of ["supports", "refines", "grounds", "exemplifies", "implements"]) {
      const list = assertion.connectionsSection[key];
      if (Array.isArray(list)) {
        for (const entry of list) addPositive(entry);
      }
    }
  }
  if (assertion.connections && typeof assertion.connections === "object" && !Array.isArray(assertion.connections)) {
    for (const [rel, targets] of Object.entries(assertion.connections)) {
      if (CHALLENGING_LEGACY_RELATIONS.has(normLower(rel))) continue;
      for (const t of listOfStrings(targets)) addPositive(t);
    }
  }
  if (Array.isArray(assertion._mdConnections)) {
    for (const conn of assertion._mdConnections) {
      if (conn && typeof conn.target === "string" && !CHALLENGING_LEGACY_RELATIONS.has(normLower(conn.relation))) {
        addPositive(conn.target);
      }
    }
  }
  for (const id of listOfStrings(assertion._mdLinks)) addPositive(id);
  return out;
}

/**
 * Groups `KbItem(kind: "workflow")` and child `KbItem(kind: "step")` into ordered
 * swimlanes, computes actor/component handoff edges, attaches claims and rules,
 * and emits deterministic flags:
 * - `UNGROUNDED_STEP`
 * - `MISSING_ACTOR`
 * - `CONTESTED_STEP`
 * - `NON_MONOTONIC_ORDER`
 */
export function buildWorkflowSwimlanes(
  { items = [], claims = [], rules = [], assertions = [] } = {},
  options = {},
) {
  const sourceOrderPreserved = options?.sourceOrderPreserved !== false;
  const itemsById = indexById(items);
  const rulesById = indexById(rules);
  const workflowsList = items
    .filter((item) => normLower(item?.kind) === "workflow")
    .sort((a, b) => {
      const ao = typeof a.order === "number" ? a.order : Number.POSITIVE_INFINITY;
      const bo = typeof b.order === "number" ? b.order : Number.POSITIVE_INFINITY;
      if (ao !== bo) return ao - bo;
      return idOf(a).localeCompare(idOf(b));
    });
  const workflowIds = new Set(workflowsList.map((w) => idOf(w)));
  const allSteps = items.filter((item) => normLower(item?.kind) === "step");

  // Index claims by referenced subject/object ID.
  const claimsByTarget = new Map();
  const addClaimTarget = (targetId, claim) => {
    if (!targetId) return;
    if (!claimsByTarget.has(targetId)) claimsByTarget.set(targetId, []);
    const list = claimsByTarget.get(targetId);
    if (!list.includes(claim)) list.push(claim);
  };
  for (const claim of claims) {
    for (const sid of linkedIds(claim, "subjectIds", "subjects")) addClaimTarget(sid, claim);
    for (const oid of linkedIds(claim, "objectIds", "objects")) addClaimTarget(oid, claim);
  }
  const legacyGroundedTargets = new Set();
  for (const assertion of assertions) {
    if (!isGroundedLegacyAssertion(assertion)) continue;
    for (const t of collectLegacyAssertionTargets(assertion)) legacyGroundedTargets.add(t);
  }

  // Index rules by appliesTo target ID.
  const rulesByTarget = new Map();
  for (const rule of rules) {
    for (const tid of linkedIds(rule, "appliesToIds", "appliesTo")) {
      if (!rulesByTarget.has(tid)) rulesByTarget.set(tid, []);
      rulesByTarget.get(tid).push(rule);
    }
  }

  // Group steps into parent workflows preserving authored input order for monotonicity check.
  const authoredStepsByWorkflow = new Map();
  for (const wfId of workflowIds) authoredStepsByWorkflow.set(wfId, []);
  const unassignedSteps = [];

  for (const step of allSteps) {
    const parents = linkedIds(step, "parentIds", "parent").filter((pid) => workflowIds.has(pid));
    if (parents.length === 0) {
      unassignedSteps.push(step);
    } else {
      for (const pid of parents) {
        authoredStepsByWorkflow.get(pid).push(step);
      }
    }
  }

  const flags = [];

  const analyzeStep = (step, workflowId) => {
    const stepId = idOf(step);
    const handledByIds = linkedIds(step, "handledByIds", "handledBy");
    const handledByItems = handledByIds.map((hid) => itemsById.get(hid)).filter(Boolean);
    const actor = typeof step.actor === "string" && step.actor.trim() ? step.actor.trim() : null;

    let laneId = null;
    let laneLabel = null;
    let laneKind = "unassigned";
    if (actor) {
      laneId = actor;
      laneLabel = actor;
      laneKind = "actor";
    } else if (handledByIds.length > 0) {
      const primary = handledByItems[0];
      laneId = handledByIds[0];
      laneLabel = primary ? labelOf(primary) : handledByIds[0];
      laneKind = primary?.kind || "component";
    }

    if (!actor && handledByIds.length === 0) {
      flags.push(
        makeFlag({
          code: "MISSING_ACTOR",
          severity: "medium",
          rule: "workflow.step.requires_actor_or_handler",
          subjectRef: stepId,
          message: `Step "${labelOf(step)}" declares neither an actor nor a handledBy component.`,
          evidenceRefs: workflowId ? [workflowId] : [],
        }),
      );
    }

    const stepClaims = claimsByTarget.get(stepId) ?? [];
    const supportingClaims = stepClaims.filter((c) => isSupportingClaim(c));
    const groundedSupportingClaims = supportingClaims.filter((c) => isClaimGrounded(c));
    const challengingClaims = stepClaims.filter((c) => isChallengingClaim(c));
    const stepConcepts = linkedIds(step, "conceptIds", "concept");
    const groundedByLegacyAssertion =
      legacyGroundedTargets.has(stepId) || stepConcepts.some((cid) => legacyGroundedTargets.has(cid));

    if (groundedSupportingClaims.length === 0 && !groundedByLegacyAssertion && !isExploratoryItem(step)) {
      flags.push(
        makeFlag({
          code: "UNGROUNDED_STEP",
          severity: "medium",
          rule: "workflow.step.requires_grounded_supporting_claim",
          subjectRef: stepId,
          message:
            supportingClaims.length === 0
              ? `Step "${labelOf(step)}" has no supporting KbClaim or Markdown Assertion grounding it in evidence.`
              : `Step "${labelOf(step)}" has ${supportingClaims.length} supporting claim(s), none with recorded provenanceSource or evidence.`,
          evidenceRefs: supportingClaims.map((c) => idOf(c)),
        }),
      );
    }

    if (challengingClaims.length > 0) {
      const maxChallengeSev = challengingClaims.some((c) => {
        const s = normSeverity(c.severity, "low");
        return s === "critical" || s === "high";
      })
        ? "high"
        : "medium";
      flags.push(
        makeFlag({
          code: "CONTESTED_STEP",
          severity: maxChallengeSev,
          rule: "workflow.step.active_challenging_or_tension_claim",
          subjectRef: stepId,
          message: `Step "${labelOf(step)}" has ${challengingClaims.length} active challenging/tension claim(s).`,
          evidenceRefs: challengingClaims.map((c) => idOf(c)),
        }),
      );
    }

    const enforcedRuleIds = linkedIds(step, "enforcesIds", "enforces");
    const attachedRulesMap = new Map();
    for (const rid of enforcedRuleIds) {
      const r = rulesById.get(rid);
      attachedRulesMap.set(rid, r ?? { kbId: rid, missing: true });
    }
    for (const r of rulesByTarget.get(stepId) ?? []) {
      attachedRulesMap.set(idOf(r), r);
    }

    return {
      id: stepId,
      name: labelOf(step),
      order: typeof step.order === "number" && Number.isFinite(step.order) ? step.order : null,
      status: step.status ?? null,
      actor,
      handledByIds,
      laneId,
      laneLabel,
      laneKind,
      grounded: groundedSupportingClaims.length > 0 || groundedByLegacyAssertion,
      contested: challengingClaims.length > 0,
      supportingClaims,
      challengingClaims,
      rules: [...attachedRulesMap.values()],
      item: step,
    };
  };

  const workflows = workflowsList.map((wf) => {
    const wfId = idOf(wf);
    const authoredSteps = authoredStepsByWorkflow.get(wfId) ?? [];

    // Check missing order, duplicate order, and (when sourceOrderPreserved) sequence monotonicity.
    const orderCheckSteps = sourceOrderPreserved
      ? authoredSteps
      : [...authoredSteps].sort((a, b) => idOf(a).localeCompare(idOf(b)));
    const seenOrders = new Map();
    let prevOrder = null;
    let prevStepId = null;
    const anyHasOrder = orderCheckSteps.some((s) => typeof s.order === "number" && Number.isFinite(s.order));
    for (const step of orderCheckSteps) {
      const sid = idOf(step);
      const ord = typeof step.order === "number" && Number.isFinite(step.order) ? step.order : null;
      if (ord === null) {
        if (anyHasOrder) {
          flags.push(
            makeFlag({
              code: "NON_MONOTONIC_ORDER",
              severity: "low",
              rule: "workflow.step.monotonic_order",
              subjectRef: sid,
              message: `Step "${labelOf(step)}" in workflow "${labelOf(wf)}" is missing numeric order while sibling steps are ordered.`,
              evidenceRefs: [wfId],
            }),
          );
        }
        continue;
      }
      if (seenOrders.has(ord)) {
        flags.push(
          makeFlag({
            code: "NON_MONOTONIC_ORDER",
            severity: "medium",
            rule: "workflow.step.unique_monotonic_order",
            subjectRef: sid,
            message: `Step "${labelOf(step)}" duplicates order ${ord} already used by "${seenOrders.get(ord)}" in workflow "${labelOf(wf)}".`,
            evidenceRefs: [wfId, seenOrders.get(ord)],
          }),
        );
      } else {
        seenOrders.set(ord, sid);
      }
      if (sourceOrderPreserved && prevOrder !== null && ord < prevOrder) {
        flags.push(
          makeFlag({
            code: "NON_MONOTONIC_ORDER",
            severity: "low",
            rule: "workflow.step.unique_monotonic_order",
            subjectRef: sid,
            message: `Step "${labelOf(step)}" has order ${ord} after "${prevStepId}" (order ${prevOrder}) in workflow "${labelOf(wf)}".`,
            evidenceRefs: [wfId, prevStepId],
          }),
        );
      }
      prevOrder = ord;
      prevStepId = sid;
    }

    const sortedSteps = [...authoredSteps]
      .sort((a, b) => {
        const ao = typeof a.order === "number" && Number.isFinite(a.order) ? a.order : Number.POSITIVE_INFINITY;
        const bo = typeof b.order === "number" && Number.isFinite(b.order) ? b.order : Number.POSITIVE_INFINITY;
        if (ao !== bo) return ao - bo;
        return idOf(a).localeCompare(idOf(b));
      })
      .map((step) => analyzeStep(step, wfId));

    // Extract distinct ordered lanes.
    const lanesMap = new Map();
    for (const s of sortedSteps) {
      const key = s.laneId ?? "__unassigned__";
      if (!lanesMap.has(key)) {
        lanesMap.set(key, {
          id: key,
          label: s.laneLabel ?? "Unassigned",
          kind: s.laneKind,
          stepIds: [],
        });
      }
      lanesMap.get(key).stepIds.push(s.id);
    }

    // Compute handoff edges between consecutive sorted steps across actors or components.
    const handoffs = [];
    for (let i = 0; i < sortedSteps.length - 1; i++) {
      const from = sortedSteps[i];
      const to = sortedSteps[i + 1];
      const crossActor = Boolean(from.actor || to.actor) && from.actor !== to.actor;
      const fromSet = new Set(from.handledByIds);
      const handlersOverlap = to.handledByIds.some((h) => fromSet.has(h));
      const crossComponent =
        (from.handledByIds.length > 0 || to.handledByIds.length > 0) &&
        !handlersOverlap &&
        from.handledByIds.join(",") !== to.handledByIds.join(",");
      const crossLane = (from.laneId ?? null) !== (to.laneId ?? null);
      if (crossActor || crossComponent || crossLane) {
        handoffs.push({
          fromStepId: from.id,
          toStepId: to.id,
          fromActor: from.actor,
          toActor: to.actor,
          fromHandlers: from.handledByIds,
          toHandlers: to.handledByIds,
          fromLane: from.laneId ?? "__unassigned__",
          toLane: to.laneId ?? "__unassigned__",
          crossActor,
          crossComponent,
        });
      }
    }

    const wfClaims = claimsByTarget.get(wfId) ?? [];
    const wfRulesMap = new Map();
    for (const rid of linkedIds(wf, "enforcesIds", "enforces")) {
      wfRulesMap.set(rid, rulesById.get(rid) ?? { kbId: rid, missing: true });
    }
    for (const r of rulesByTarget.get(wfId) ?? []) {
      wfRulesMap.set(idOf(r), r);
    }

    return {
      id: wfId,
      name: labelOf(wf),
      status: wf.status ?? null,
      lanes: [...lanesMap.values()],
      steps: sortedSteps,
      handoffs,
      claims: wfClaims,
      rules: [...wfRulesMap.values()],
      item: wf,
    };
  });

  const analyzedUnassigned = unassignedSteps
    .sort((a, b) => idOf(a).localeCompare(idOf(b)))
    .map((s) => analyzeStep(s, null));

  return {
    workflows,
    unassignedSteps: analyzedUnassigned,
    flags: dedupeAndSortFlags(flags),
  };
}

// ---------------------------------------------------------------------------
// 3. Behavior / Event-Storm / Statechart / TLA+ Graph
// ---------------------------------------------------------------------------

/**
 * Builds the unified Event-Storm / Statechart / TLA+ graph from
 * `KbItem(kind: "behavior" | "state" | "event" | "command" | "policy")`,
 * `KbTransition`, `KbRule`, and `KbCheck(checkKind: "tla_proof")`.
 *
 * Emits deterministic flags:
 * - `ORPHAN_BEHAVIOR_NODE`
 * - `UNLINKED_INVARIANT`
 * - `STALE_PROOF`
 * - `MISSING_GUARD_ENFORCEMENT`
 */
export function buildBehaviorGraph({ items = [], transitions = [], rules = [], checks = [] } = {}) {
  const nodes = items
    .filter((item) => BEHAVIOR_NODE_KINDS.has(normLower(item?.kind)))
    .sort((a, b) => idOf(a).localeCompare(idOf(b)));
  const nodesById = indexById(nodes);
  const behaviorNodeIds = new Set(nodesById.keys());

  const tlaChecks = checks.filter((c) => normLower(c?.checkKind) === "tla_proof");
  const touchedNodeIds = new Set();
  const enforcedRuleIds = new Set();
  const verifiedRuleIdsByCheck = new Set();

  for (const check of checks) {
    for (const vid of linkedIds(check, "verifiesIds", "verifies")) {
      verifiedRuleIdsByCheck.add(vid);
    }
  }

  const edges = [];
  const transitionsByBehavior = new Map();
  const flags = [];

  const sortedTransitions = [...transitions].sort((a, b) => idOf(a).localeCompare(idOf(b)));

  for (const t of sortedTransitions) {
    const tId = idOf(t);
    const behaviorIds = linkedIds(t, "behaviorIds", "behavior");
    const fromStateIds = linkedIds(t, "fromStateIds", "fromState");
    const eventIds = linkedIds(t, "eventIds", "event");
    const toStateIds = linkedIds(t, "toStateIds", "toState");
    const emittedByIds = linkedIds(t, "emittedByIds", "emittedBy");
    const handledByIds = linkedIds(t, "handledByIds", "handledBy");
    const tEnforcesIds = linkedIds(t, "enforcesIds", "enforces");

    for (const id of [
      ...behaviorIds,
      ...fromStateIds,
      ...eventIds,
      ...toStateIds,
      ...emittedByIds,
      ...handledByIds,
    ]) {
      touchedNodeIds.add(id);
    }
    for (const rid of tEnforcesIds) enforcedRuleIds.add(rid);

    const guard = typeof t.guard === "string" && t.guard.trim() ? t.guard.trim() : null;
    if (guard && tEnforcesIds.length === 0) {
      flags.push(
        makeFlag({
          code: "MISSING_GUARD_ENFORCEMENT",
          severity: "medium",
          rule: "behavior.transition.guard_requires_enforced_rule",
          subjectRef: tId,
          message: `Transition "${labelOf(t)}" declares guard "${guard}" without linking any KbRule in enforces.`,
          evidenceRefs: [...behaviorIds, ...fromStateIds, ...toStateIds],
        }),
      );
    }

    const edge = {
      id: tId,
      name: labelOf(t),
      transitionKind: t.transitionKind ?? null,
      guard,
      effect: t.effect ?? null,
      behaviorIds,
      fromStateIds,
      eventIds,
      toStateIds,
      emittedByIds,
      handledByIds,
      enforcesIds: tEnforcesIds,
      transition: t,
    };
    edges.push(edge);

    const scopes = behaviorIds.length > 0 ? behaviorIds : ["__unscoped__"];
    for (const bId of scopes) {
      if (!transitionsByBehavior.has(bId)) transitionsByBehavior.set(bId, []);
      transitionsByBehavior.get(bId).push(edge);
    }
  }

  // Also check if a behavior item itself enforces rules.
  for (const node of nodes) {
    for (const rid of linkedIds(node, "enforcesIds", "enforces")) {
      enforcedRuleIds.add(rid);
    }
  }

  // Detect ORPHAN_BEHAVIOR_NODE: state/event/command/policy/behavior with zero transition participation.
  for (const node of nodes) {
    const nid = idOf(node);
    const kind = normLower(node.kind);
    if (!touchedNodeIds.has(nid)) {
      flags.push(
        makeFlag({
          code: "ORPHAN_BEHAVIOR_NODE",
          severity: "medium",
          rule: "behavior.node.must_participate_in_transition",
          subjectRef: nid,
          message: `Behavior node "${labelOf(node)}" (kind: ${kind}) is not connected to any KbTransition.`,
          evidenceRefs: linkedIds(node, "parentIds", "parent"),
        }),
      );
    }
  }

  // Detect STALE_PROOF on TLA+ checks and formalSpecRefs.
  const passingProofsBySubject = new Map();
  const passingProofSpecRefs = new Set();

  for (const proof of tlaChecks) {
    const pid = idOf(proof);
    const status = normLower(proof.evalStatus);
    const subjects = [
      ...linkedIds(proof, "subjectIds", "subjects"),
      ...linkedIds(proof, "verifiesIds", "verifies"),
    ];
    if (status === "stale" || FAILING_EVAL_STATUSES.has(status)) {
      flags.push(
        makeFlag({
          code: "STALE_PROOF",
          severity: "high",
          rule: "behavior.tla_proof.must_be_passing_and_fresh",
          subjectRef: pid,
          message: `TLA+ proof "${labelOf(proof)}" has evalStatus "${proof.evalStatus}".`,
          evidenceRefs: subjects,
          details: {
            evalStatus: proof.evalStatus,
            formalSpecRef: proof.formalSpecRef ?? null,
            verifiedCommit: proof.verifiedCommit ?? null,
            codeRefs: listOfStrings(proof.codeRefs),
          },
        }),
      );
    } else if (PASSING_EVAL_STATUSES.has(status)) {
      for (const sid of subjects) {
        if (!passingProofsBySubject.has(sid)) passingProofsBySubject.set(sid, []);
        passingProofsBySubject.get(sid).push(proof);
      }
      if (typeof proof.formalSpecRef === "string" && proof.formalSpecRef.trim()) {
        passingProofSpecRefs.add(proof.formalSpecRef.trim());
      }
    }
  }

  for (const node of nodes) {
    const nid = idOf(node);
    const specRefs = listOfStrings(node.formalSpecRefs);
    if (specRefs.length === 0) continue;
    const hasPassingBySubject = (passingProofsBySubject.get(nid)?.length ?? 0) > 0;
    const hasPassingByRef = specRefs.some((ref) => passingProofSpecRefs.has(ref));
    if (!hasPassingBySubject && !hasPassingByRef) {
      const relatedProofs = tlaChecks.filter((p) => {
        const targets = [
          ...linkedIds(p, "subjectIds", "subjects"),
          ...linkedIds(p, "verifiesIds", "verifies"),
        ];
        return targets.includes(nid) || (p.formalSpecRef && specRefs.includes(p.formalSpecRef.trim()));
      });
      const relatedProofIds = relatedProofs.map((p) => idOf(p));
      const firstRelated = relatedProofs[0] ?? null;
      const relatedCodeRefs = uniqueSorted([
        ...listOfStrings(node.codeRefs),
        ...relatedProofs.flatMap((p) => listOfStrings(p.codeRefs)),
      ]);
      flags.push(
        makeFlag({
          code: "STALE_PROOF",
          severity: "high",
          rule: "behavior.formal_spec.requires_passing_tla_proof",
          subjectRef: nid,
          message: `Behavior node "${labelOf(node)}" declares formalSpecRefs (${specRefs.join(", ")}) with no passing tla_proof KbCheck.`,
          evidenceRefs: relatedProofIds,
          details: {
            formalSpecRefs: specRefs,
            formalSpecRef: firstRelated?.formalSpecRef ?? specRefs[0] ?? null,
            verifiedCommit: firstRelated?.verifiedCommit ?? null,
            codeRefs: relatedCodeRefs,
          },
        }),
      );
    }
  }

  // Detect UNLINKED_INVARIANT: invariant rule (or rule targeting a behavior node) with no transition enforcement and no check verification.
  for (const rule of rules) {
    const rid = idOf(rule);
    const isInvariant = normLower(rule.ruleKind) === "invariant";
    const appliesTo = linkedIds(rule, "appliesToIds", "appliesTo");
    const targetsBehavior = appliesTo.some((tid) => behaviorNodeIds.has(tid));
    if (!isInvariant && !targetsBehavior) continue;

    if (!enforcedRuleIds.has(rid) && !verifiedRuleIdsByCheck.has(rid)) {
      flags.push(
        makeFlag({
          code: "UNLINKED_INVARIANT",
          severity: normSeverity(rule.severity, "medium") === "critical" ? "high" : "medium",
          rule: "behavior.invariant.must_link_transition_or_check",
          subjectRef: rid,
          message: `Rule "${labelOf(rule)}" is not enforced by any KbTransition or verified by any KbCheck.`,
          evidenceRefs: appliesTo,
        }),
      );
    }
  }

  const behaviors = nodes
    .filter((n) => normLower(n.kind) === "behavior")
    .map((b) => {
      const bid = idOf(b);
      const bTransitions = transitionsByBehavior.get(bid) ?? [];
      const bProofs = tlaChecks.filter((p) => {
        const targets = [
          ...linkedIds(p, "subjectIds", "subjects"),
          ...linkedIds(p, "verifiesIds", "verifies"),
        ];
        return targets.includes(bid);
      });
      return {
        id: bid,
        name: labelOf(b),
        status: b.status ?? null,
        lifecycleStates: listOfStrings(b.lifecycleStates),
        formalSpecRefs: listOfStrings(b.formalSpecRefs),
        transitions: bTransitions,
        proofs: bProofs,
        item: b,
      };
    });

  return {
    nodes: nodes.map((n) => ({
      id: idOf(n),
      kind: normLower(n.kind),
      name: labelOf(n),
      status: n.status ?? null,
      formalSpecRefs: listOfStrings(n.formalSpecRefs),
      connected: touchedNodeIds.has(idOf(n)),
      item: n,
    })),
    edges,
    behaviors,
    proofs: tlaChecks,
    flags: dedupeAndSortFlags(flags),
  };
}

// ---------------------------------------------------------------------------
// 4. Native System Map
// ---------------------------------------------------------------------------

/**
 * Builds the open-kind component map over `KbItem(kind: "component")` grouped by
 * `surfaceKind` / `subkind`, attaching contracts, enforced rules, governed behaviors,
 * owned attributes, checks, and specimens.
 *
 * Emits deterministic flags:
 * - `UNCONSTRAINED_AGENT_OR_MCP`
 * - `FAILING_OR_UNRUN_CHECK`
 * - `MISSING_CONTRACT_TARGET`
 */
export function buildNativeSystemMap({
  items = [],
  claims = [],
  rules = [],
  checks = [],
  attributes = [],
} = {}) {
  const itemsById = indexById(items);
  const rulesById = indexById(rules);

  const componentItems = items
    .filter((i) => normLower(i?.kind) === "component")
    .sort((a, b) => idOf(a).localeCompare(idOf(b)));
  const componentIds = new Set(componentItems.map((c) => idOf(c)));
  const contractItems = items
    .filter((i) => normLower(i?.kind) === "contract")
    .sort((a, b) => idOf(a).localeCompare(idOf(b)));

  const flags = [];

  // Map contracts to parent/target components and flag orphaned/missing targets.
  const contractsByComponent = new Map();
  for (const cid of componentIds) contractsByComponent.set(cid, []);

  const analyzedContracts = contractItems.map((contract) => {
    const contractId = idOf(contract);
    const targetIds = uniqueSorted([
      ...linkedIds(contract, "parentIds", "parent"),
      ...linkedIds(contract, "handledByIds", "handledBy"),
      ...linkedIds(contract, "dependsOnIds", "dependsOn"),
    ]);
    const resolvedTargets = targetIds.filter((tid) => itemsById.has(tid));
    const unresolvedTargets = targetIds.filter((tid) => !itemsById.has(tid));

    if (targetIds.length === 0 || unresolvedTargets.length > 0) {
      flags.push(
        makeFlag({
          code: "MISSING_CONTRACT_TARGET",
          severity: "medium",
          rule: "system.contract.requires_valid_target_component",
          subjectRef: contractId,
          message:
            targetIds.length === 0
              ? `Contract "${labelOf(contract)}" declares no parent, handledBy, or dependsOn target.`
              : `Contract "${labelOf(contract)}" references unknown target(s): ${unresolvedTargets.join(", ")}.`,
          evidenceRefs: unresolvedTargets,
        }),
      );
    }

    for (const tid of resolvedTargets) {
      if (contractsByComponent.has(tid)) {
        contractsByComponent.get(tid).push(contract);
      }
    }

    return {
      id: contractId,
      name: labelOf(contract),
      protocol: contract.protocol ?? null,
      direction: contract.direction ?? null,
      authScheme: contract.authScheme ?? null,
      targetIds,
      unresolvedTargets,
      item: contract,
    };
  });

  // Index attributes by owner.
  const attrsByOwner = new Map();
  for (const attr of attributes) {
    for (const oid of linkedIds(attr, "ownerIds", "owner")) {
      if (!attrsByOwner.has(oid)) attrsByOwner.set(oid, []);
      attrsByOwner.get(oid).push(attr);
    }
  }

  // Index claims by subject/object.
  const claimsByTarget = new Map();
  for (const claim of claims) {
    const targets = uniqueSorted([
      ...linkedIds(claim, "subjectIds", "subjects"),
      ...linkedIds(claim, "objectIds", "objects"),
    ]);
    for (const tid of targets) {
      if (!claimsByTarget.has(tid)) claimsByTarget.set(tid, []);
      claimsByTarget.get(tid).push(claim);
    }
  }

  // Index checks by subject/verifies and emit FAILING_OR_UNRUN_CHECK.
  const checksByTarget = new Map();
  for (const check of checks) {
    const checkId = idOf(check);
    const targets = uniqueSorted([
      ...linkedIds(check, "subjectIds", "subjects"),
      ...linkedIds(check, "verifiesIds", "verifies"),
    ]);
    for (const tid of targets) {
      if (!checksByTarget.has(tid)) checksByTarget.set(tid, []);
      checksByTarget.get(tid).push(check);
    }

    const status = normLower(check.evalStatus);
    if (!PASSING_EVAL_STATUSES.has(status)) {
      const isFailing = FAILING_EVAL_STATUSES.has(status);
      flags.push(
        makeFlag({
          code: "FAILING_OR_UNRUN_CHECK",
          severity: isFailing ? "high" : "medium",
          rule: "system.check.must_be_passing",
          subjectRef: checkId,
          message: `Verification check "${labelOf(check)}" is not passing (evalStatus: ${check.evalStatus || "unrun"}).`,
          evidenceRefs: targets,
          details: { evalStatus: check.evalStatus ?? null, checkKind: check.checkKind ?? null },
        }),
      );
    }
  }

  const surfaceGroupsMap = new Map();

  const components = componentItems.map((comp) => {
    const compId = idOf(comp);
    const surfaceKind = comp.surfaceKind || comp.subkind || "unspecified";
    const normSurface = normLower(surfaceKind);
    const compContracts = contractsByComponent.get(compId) ?? [];
    const compContractIds = compContracts.map((c) => idOf(c));

    const enforcesIds = linkedIds(comp, "enforcesIds", "enforces");
    const enforcedRules = enforcesIds.map((rid) => rulesById.get(rid) ?? { kbId: rid, missing: true });

    const governedByIds = linkedIds(comp, "governedByIds", "governedBy");
    const governedBy = governedByIds.map((gid) => itemsById.get(gid) ?? { kbId: gid, missing: true });

    const ownedAttributes = attrsByOwner.get(compId) ?? [];

    const attachedChecksSet = new Set();
    for (const target of [compId, ...compContractIds]) {
      for (const chk of checksByTarget.get(target) ?? []) attachedChecksSet.add(chk);
    }
    const attachedChecks = [...attachedChecksSet].sort((a, b) => idOf(a).localeCompare(idOf(b)));
    const passingChecks = attachedChecks.filter((c) => isPassingCheck(c));

    const compClaims = claimsByTarget.get(compId) ?? [];
    const specimens = compClaims.filter((c) => normLower(c.kind) === "specimen");

    const isAgentOrMcp =
      AGENT_OR_MCP_SURFACES.has(normSurface) ||
      AGENT_OR_MCP_SURFACES.has(normLower(comp.subkind)) ||
      Boolean(comp.autonomy);

    if (isAgentOrMcp && enforcesIds.length === 0 && passingChecks.length === 0) {
      flags.push(
        makeFlag({
          code: "UNCONSTRAINED_AGENT_OR_MCP",
          severity: "high",
          rule: "system.agent_or_mcp.requires_enforced_rule_or_passing_check",
          subjectRef: compId,
          message: `Component "${labelOf(comp)}" (${surfaceKind}) has no enforced KbRule and no passing KbCheck.`,
          evidenceRefs: attachedChecks.map((c) => idOf(c)),
          details: { surfaceKind, autonomy: comp.autonomy ?? null, humanGate: comp.humanGate ?? null },
        }),
      );
    }

    const entry = {
      id: compId,
      name: labelOf(comp),
      surfaceKind,
      subkind: comp.subkind ?? null,
      status: comp.status ?? null,
      owner: comp.owner ?? null,
      autonomy: comp.autonomy ?? null,
      humanGate: comp.humanGate ?? null,
      contracts: compContracts,
      enforcesIds,
      enforcedRules,
      governedByIds,
      governedBy,
      attributes: ownedAttributes,
      checks: attachedChecks,
      passingCheckCount: passingChecks.length,
      specimens,
      claims: compClaims,
      item: comp,
    };

    if (!surfaceGroupsMap.has(surfaceKind)) surfaceGroupsMap.set(surfaceKind, []);
    surfaceGroupsMap.get(surfaceKind).push(entry);

    return entry;
  });

  const surfaceGroups = {};
  for (const key of [...surfaceGroupsMap.keys()].sort((a, b) => a.localeCompare(b))) {
    surfaceGroups[key] = surfaceGroupsMap.get(key);
  }

  return {
    components,
    contracts: analyzedContracts,
    surfaceGroups,
    flags: dedupeAndSortFlags(flags),
  };
}

// ---------------------------------------------------------------------------
// 5. Cross-Surface Invariant Coverage Matrix
// ---------------------------------------------------------------------------

/**
 * Computes scoped cross-surface coverage for each `KbRule`:
 * - Maps active enforcing components (`enforcesIds`), transitions (`enforcesIds`),
 *   verifying `KbCheck`s (`verifiesIds`), and `enforces`/`verifies`/`violates` `KbClaim`s.
 * - Separates active production enforcers from planned/proposed/paused/deprecated components.
 * - Produces `coverageStatus`: `"covered" | "partial" | "planned_only" | "uncovered" | "violated"`.
 * - Surfaces `missingSurfaces`, `activeEnforcers`, `plannedEnforcers`, `unverifiedByChecks`, and `violatingClaims`.
 */
export function buildInvariantCoverageMatrix(
  { rules = [], items = [], transitions = [], checks = [], claims = [] } = {},
  opts = {},
) {
  const severityFilter = opts.severity ? new Set(listOfStrings(opts.severity).map(normLower)) : null;
  const ruleKindFilter = opts.ruleKind ? new Set(listOfStrings(opts.ruleKind).map(normLower)) : null;
  const rulebookFilter = opts.rulebook ? normLower(opts.rulebook) : null;

  const components = items.filter((i) => normLower(i?.kind) === "component");
  const activeComponents = components.filter((c) => isActiveEnforcingComponent(c));
  const componentsById = indexById(components);
  const activeSurfaces = uniqueSorted(
    opts.surfaceKinds
      ? listOfStrings(opts.surfaceKinds)
      : activeComponents.map((c) => c.surfaceKind || c.subkind).filter(Boolean),
  );

  // Pre-index enforcing components, enforcing transitions, verifying checks, and rule claims.
  const enforcingComponentsByRule = new Map();
  for (const comp of components) {
    for (const rid of linkedIds(comp, "enforcesIds", "enforces")) {
      if (!enforcingComponentsByRule.has(rid)) enforcingComponentsByRule.set(rid, []);
      enforcingComponentsByRule.get(rid).push(comp);
    }
  }

  const enforcingTransitionsByRule = new Map();
  for (const t of transitions) {
    for (const rid of linkedIds(t, "enforcesIds", "enforces")) {
      if (!enforcingTransitionsByRule.has(rid)) enforcingTransitionsByRule.set(rid, []);
      enforcingTransitionsByRule.get(rid).push(t);
    }
  }

  const verifyingChecksByRule = new Map();
  for (const chk of checks) {
    for (const rid of linkedIds(chk, "verifiesIds", "verifies")) {
      if (!verifyingChecksByRule.has(rid)) verifyingChecksByRule.set(rid, []);
      verifyingChecksByRule.get(rid).push(chk);
    }
  }

  const ruleClaimsByRule = new Map();
  const addRuleClaim = (rid, claim) => {
    if (!rid) return;
    if (!ruleClaimsByRule.has(rid)) ruleClaimsByRule.set(rid, []);
    const arr = ruleClaimsByRule.get(rid);
    if (!arr.includes(claim)) arr.push(claim);
  };
  for (const claim of claims) {
    const pred = normLower(claim?.predicate);
    if (pred !== "enforces" && pred !== "violates" && pred !== "verifies") continue;
    if (!isActiveClaim(claim)) continue;
    for (const oid of linkedIds(claim, "objectIds", "objects")) addRuleClaim(oid, claim);
    for (const sid of linkedIds(claim, "subjectIds", "subjects")) addRuleClaim(sid, claim);
  }

  const filteredRules = rules
    .filter((rule) => {
      if (severityFilter) {
        const rawSev = normLower(rule.severity);
        const normSev = rawSev ? normSeverity(rawSev, rawSev) : "";
        if (!severityFilter.has(rawSev) && !severityFilter.has(normSev)) return false;
      }
      if (ruleKindFilter && !ruleKindFilter.has(normLower(rule.ruleKind))) return false;
      if (rulebookFilter && normLower(rule.rulebook) !== rulebookFilter) return false;
      return true;
    })
    .sort((a, b) => {
      const sevDiff =
        (SEVERITY_RANK[normSeverity(b.severity, "low")] ?? 0) -
        (SEVERITY_RANK[normSeverity(a.severity, "low")] ?? 0);
      if (sevDiff !== 0) return sevDiff;
      return idOf(a).localeCompare(idOf(b));
    });

  const flags = [];
  const summary = {
    total: filteredRules.length,
    covered: 0,
    partial: 0,
    planned_only: 0,
    uncovered: 0,
    violated: 0,
    unverifiedByChecksCount: 0,
  };

  const rows = filteredRules.map((rule) => {
    const ruleId = idOf(rule);
    const declaredSurfaces = uniqueSorted(listOfStrings(rule.appliesToSurfaceKinds));
    const requiredSurfaces = declaredSurfaces.length > 0 ? declaredSurfaces : activeSurfaces;

    const enforcingComponents = (enforcingComponentsByRule.get(ruleId) ?? []).sort((a, b) =>
      idOf(a).localeCompare(idOf(b)),
    );
    const enforcingTransitions = (enforcingTransitionsByRule.get(ruleId) ?? []).sort((a, b) =>
      idOf(a).localeCompare(idOf(b)),
    );
    const verifyingChecks = (verifyingChecksByRule.get(ruleId) ?? []).sort((a, b) =>
      idOf(a).localeCompare(idOf(b)),
    );
    const passingChecks = verifyingChecks.filter((c) => isPassingCheck(c));

    const ruleClaims = ruleClaimsByRule.get(ruleId) ?? [];
    const enforcingClaims = ruleClaims.filter((c) => normLower(c.predicate) === "enforces");
    const verifyingClaims = ruleClaims.filter((c) => normLower(c.predicate) === "verifies");
    const violatingClaims = ruleClaims.filter((c) => normLower(c.predicate) === "violates");

    const activeEnforcerMap = new Map();
    const plannedEnforcerMap = new Map();

    // Build surface coverage map: ONLY active components satisfy component surfaces.
    const surfaceMap = new Map();
    const ensureSurface = (s) => {
      if (!surfaceMap.has(s)) {
        surfaceMap.set(s, {
          surfaceKind: s,
          covered: false,
          componentIds: [],
          plannedComponentIds: [],
          inactiveComponentIds: [],
          transitionIds: [],
          claimIds: [],
        });
      }
      return surfaceMap.get(s);
    };
    for (const s of requiredSurfaces) ensureSurface(s);

    const recordComponentEnforcement = (comp, { transitionId = null, claimId = null } = {}) => {
      const cid = idOf(comp);
      const sk = comp.surfaceKind || comp.subkind || "unspecified";
      const cell = ensureSurface(sk);
      if (isActiveEnforcingComponent(comp)) {
        cell.covered = true;
        if (!transitionId && !claimId && !cell.componentIds.includes(cid)) {
          cell.componentIds.push(cid);
        }
        if (transitionId && !cell.transitionIds.includes(transitionId)) {
          cell.transitionIds.push(transitionId);
        }
        if (claimId && !cell.claimIds.includes(claimId)) {
          cell.claimIds.push(claimId);
        }
        activeEnforcerMap.set(cid, comp);
      } else if (isPlannedEnforcingComponent(comp)) {
        if (!cell.plannedComponentIds.includes(cid)) {
          cell.plannedComponentIds.push(cid);
        }
        plannedEnforcerMap.set(cid, comp);
      } else {
        if (!cell.inactiveComponentIds.includes(cid)) {
          cell.inactiveComponentIds.push(cid);
        }
      }
    };

    for (const comp of enforcingComponents) {
      recordComponentEnforcement(comp);
    }

    for (const t of enforcingTransitions) {
      const tId = idOf(t);
      const bCell = ensureSurface("behavior");
      bCell.covered = true;
      bCell.transitionIds.push(tId);
      // Credit a component surface ONLY when an active handling/emitting component backs this transition.
      for (const cid of [
        ...linkedIds(t, "handledByIds", "handledBy"),
        ...linkedIds(t, "emittedByIds", "emittedBy"),
      ]) {
        const comp = componentsById.get(cid);
        if (comp) {
          recordComponentEnforcement(comp, { transitionId: tId });
        }
      }
    }

    for (const claim of enforcingClaims) {
      const claimId = idOf(claim);
      for (const sid of linkedIds(claim, "subjectIds", "subjects")) {
        const comp = componentsById.get(sid);
        if (comp) {
          recordComponentEnforcement(comp, { claimId });
        }
      }
    }

    const activeEnforcers = [...activeEnforcerMap.values()].sort((a, b) =>
      idOf(a).localeCompare(idOf(b)),
    );
    const plannedEnforcers = [...plannedEnforcerMap.values()].sort((a, b) =>
      idOf(a).localeCompare(idOf(b)),
    );

    const coveredSurfaces = requiredSurfaces.filter((s) => surfaceMap.get(s)?.covered);
    const missingSurfaces = requiredSurfaces.filter((s) => !surfaceMap.get(s)?.covered);
    const unverifiedByChecks = passingChecks.length === 0;
    if (unverifiedByChecks) summary.unverifiedByChecksCount += 1;

    let coverageStatus;
    if (violatingClaims.length > 0) {
      coverageStatus = "violated";
    } else if (requiredSurfaces.length > 0) {
      if (missingSurfaces.length === 0) {
        coverageStatus = "covered";
      } else if (coveredSurfaces.length > 0) {
        coverageStatus = "partial";
      } else if (plannedEnforcers.length > 0) {
        coverageStatus = "planned_only";
      } else {
        coverageStatus = "uncovered";
      }
    } else {
      if (activeEnforcers.length > 0) {
        coverageStatus = "covered";
      } else if (plannedEnforcers.length > 0) {
        coverageStatus = "planned_only";
      } else {
        coverageStatus = "uncovered";
      }
    }

    summary[coverageStatus] += 1;

    if (coverageStatus === "violated") {
      flags.push(
        makeFlag({
          code: "VIOLATED_INVARIANT",
          severity: normSeverity(rule.severity, "critical"),
          rule: "invariant.coverage.no_active_violation",
          subjectRef: ruleId,
          message: `Rule "${labelOf(rule)}" has ${violatingClaims.length} active violating claim(s).`,
          evidenceRefs: violatingClaims.map((c) => idOf(c)),
          details: { missingSurfaces, violatingClaimCount: violatingClaims.length },
        }),
      );
    } else if (
      coverageStatus === "uncovered" ||
      coverageStatus === "partial" ||
      coverageStatus === "planned_only"
    ) {
      const ruleSev = normSeverity(rule.severity, "medium");
      flags.push(
        makeFlag({
          code: "UNCOVERED_INVARIANT",
          severity: ruleSev === "critical" ? "critical" : ruleSev === "high" ? "high" : "medium",
          rule: "invariant.coverage.all_required_surfaces_enforced",
          subjectRef: ruleId,
          message:
            coverageStatus === "planned_only"
              ? missingSurfaces.length > 0
                ? `Rule "${labelOf(rule)}" is planned_only (no active enforcement); missing active enforcement on surface(s): ${missingSurfaces.join(", ")}.`
                : `Rule "${labelOf(rule)}" has only planned/proposed enforcement and zero active production enforcers.`
              : missingSurfaces.length > 0
                ? `Rule "${labelOf(rule)}" is ${coverageStatus}; missing enforcement on surface(s): ${missingSurfaces.join(", ")}.`
                : `Rule "${labelOf(rule)}" has no active enforcing component.`,
          evidenceRefs: uniqueSorted([
            ...activeEnforcers.map((c) => idOf(c)),
            ...plannedEnforcers.map((c) => idOf(c)),
            ...enforcingTransitions.map((t) => idOf(t)),
          ]),
          details: {
            coverageStatus,
            requiredSurfaces,
            missingSurfaces,
            unverifiedByChecks,
            activeEnforcerIds: activeEnforcers.map((c) => idOf(c)),
            plannedEnforcerIds: plannedEnforcers.map((c) => idOf(c)),
          },
        }),
      );
    }

    const surfaces = {};
    for (const [k, v] of [...surfaceMap.entries()].sort((a, b) => a[0].localeCompare(b[0]))) {
      surfaces[k] = v;
    }

    return {
      ruleId,
      title: labelOf(rule),
      ruleKind: rule.ruleKind ?? null,
      rulebook: rule.rulebook ?? null,
      severity: rule.severity ?? null,
      requiredSurfaces,
      coveredSurfaces,
      missingSurfaces,
      coverageStatus,
      unverifiedByChecks,
      surfaces,
      activeEnforcers,
      plannedEnforcers,
      enforcingComponents,
      enforcingTransitions,
      verifyingChecks,
      passingChecks,
      enforcingClaims,
      verifyingClaims,
      violatingClaims,
      rule,
    };
  });

  return {
    rows,
    summary,
    activeSurfaces,
    flags: dedupeAndSortFlags(flags),
  };
}

// ---------------------------------------------------------------------------
// 6. Hypothesis Arena
// ---------------------------------------------------------------------------

/**
 * Builds the competing option comparison matrix grouped by `optionGroup` across
 * `KbItem(kind: "option")` and `KbClaim(kind: "hypothesis" | "tension" | "decision" | "falsifier" | "relation")`.
 *
 * Tallies distinct-origin supporting vs challenging evidence, surfaces unresolved tensions,
 * and emits deterministic flags:
 * - `DUPLICATE_ORIGIN_INFLATION`
 * - `PREMATURE_COMMITMENT`
 */
export function buildHypothesisArena({ items = [], claims = [], checks = [] } = {}) {
  const optionItems = items
    .filter((i) => normLower(i?.kind) === "option")
    .sort((a, b) => idOf(a).localeCompare(idOf(b)));
  const optionItemsById = indexById(optionItems);

  const ARENA_CLAIM_KINDS = new Set(["hypothesis", "tension", "decision", "falsifier", "relation"]);
  const ARENA_PREDICATES = new Set([
    "supports",
    "challenges",
    "contradicts",
    "falsifies",
    "chooses",
    "rejects",
    "competes_with",
    "blocks",
    "resolves",
  ]);

  // First pass: map option/claim IDs to optionGroup when declared.
  const groupByEntityId = new Map();
  for (const opt of optionItems) {
    const oid = idOf(opt);
    const grp =
      (typeof opt.optionGroup === "string" && opt.optionGroup.trim()) ||
      (typeof opt.subkind === "string" && opt.subkind.trim()) ||
      linkedIds(opt, "parentIds", "parent")[0] ||
      null;
    if (grp) groupByEntityId.set(oid, grp);
  }
  for (const claim of claims) {
    const cid = idOf(claim);
    const grp = typeof claim.optionGroup === "string" && claim.optionGroup.trim() ? claim.optionGroup.trim() : null;
    if (grp) {
      groupByEntityId.set(cid, grp);
      for (const target of [
        ...linkedIds(claim, "subjectIds", "subjects"),
        ...linkedIds(claim, "objectIds", "objects"),
      ]) {
        if (optionItemsById.has(target) && !groupByEntityId.has(target)) {
          groupByEntityId.set(target, grp);
        }
      }
    }
  }

  // Resolve group for any claim (explicit optionGroup, else inherited from referenced option/claim).
  const groupForClaim = (claim) => {
    if (typeof claim.optionGroup === "string" && claim.optionGroup.trim()) {
      return claim.optionGroup.trim();
    }
    for (const target of [
      ...linkedIds(claim, "subjectIds", "subjects"),
      ...linkedIds(claim, "objectIds", "objects"),
    ]) {
      if (groupByEntityId.has(target)) return groupByEntityId.get(target);
    }
    return null;
  };

  // Group options and arena claims.
  const groupData = new Map();
  const ensureGroup = (name) => {
    if (!groupData.has(name)) {
      groupData.set(name, {
        optionGroup: name,
        optionsMap: new Map(),
        claims: [],
        tensions: [],
        decisions: [],
      });
    }
    return groupData.get(name);
  };

  for (const opt of optionItems) {
    const oid = idOf(opt);
    const grpName = groupByEntityId.get(oid) ?? "__ungrouped__";
    const grp = ensureGroup(grpName);
    grp.optionsMap.set(oid, {
      id: oid,
      name: labelOf(opt),
      kind: "option",
      status: opt.status ?? null,
      record: opt,
    });
  }

  for (const claim of claims) {
    const kind = normLower(claim?.kind);
    const pred = normLower(claim?.predicate);
    const grpName = groupForClaim(claim);
    if (!grpName && !ARENA_CLAIM_KINDS.has(kind) && !ARENA_PREDICATES.has(pred)) continue;
    const resolvedGroup = grpName ?? "__ungrouped__";
    const grp = ensureGroup(resolvedGroup);
    grp.claims.push(claim);

    if (kind === "hypothesis") {
      const cid = idOf(claim);
      const targets = [
        ...linkedIds(claim, "subjectIds", "subjects"),
        ...linkedIds(claim, "objectIds", "objects"),
      ];
      const linksExistingOption = targets.some((t) => grp.optionsMap.has(t));
      if (!linksExistingOption && !grp.optionsMap.has(cid)) {
        grp.optionsMap.set(cid, {
          id: cid,
          name: labelOf(claim),
          kind: "hypothesis",
          status: claim.status ?? null,
          record: claim,
        });
      }
    }
    if (kind === "tension" || kind === "risk") grp.tensions.push(claim);
    if (kind === "decision" || pred === "chooses" || pred === "rejects") grp.decisions.push(claim);
  }

  const flags = [];
  const groups = [];

  for (const grpName of [...groupData.keys()].sort((a, b) => a.localeCompare(b))) {
    const grp = groupData.get(grpName);
    const optionEntries = [...grp.optionsMap.values()].sort((a, b) => a.id.localeCompare(b.id));
    const optionIdsSet = new Set(optionEntries.map((o) => o.id));

    const openTensions = grp.tensions
      .filter((t) => isOpenStatus(t.status))
      .sort((a, b) => idOf(a).localeCompare(idOf(b)));

    const analyzeEvidenceSet = (optionId, optionName, list, polarity) => {
      const byOrigin = new Map();
      const distinctOrigins = new Set();
      const bySpeaker = new Map();
      const speakerRoles = {};
      let attributedCount = 0;
      for (const c of list) {
        const prov = typeof c.provenanceSource === "string" && c.provenanceSource.trim()
          ? c.provenanceSource.trim()
          : null;
        const fallbackOrigin = linkedIds(c, "evidenceIds", "evidence")[0] ?? null;
        const origin = prov ?? fallbackOrigin;
        if (origin) distinctOrigins.add(origin);
        if (prov) {
          if (!byOrigin.has(prov)) byOrigin.set(prov, []);
          byOrigin.get(prov).push(c);
        }
        const rawSpeaker =
          typeof c.provenanceSpeaker === "string" && c.provenanceSpeaker.trim()
            ? c.provenanceSpeaker.trim()
            : typeof c.provenance?.speaker === "string" && c.provenance.speaker.trim()
              ? c.provenance.speaker.trim()
              : null;
        if (rawSpeaker) {
          attributedCount++;
          const speakerKey = rawSpeaker.toLowerCase();
          if (!bySpeaker.has(speakerKey)) {
            bySpeaker.set(speakerKey, { label: rawSpeaker, claims: [] });
          }
          bySpeaker.get(speakerKey).claims.push(c);
        }
        const rawRole =
          typeof c.provenanceSpeakerRole === "string" && c.provenanceSpeakerRole.trim()
            ? c.provenanceSpeakerRole.trim().toLowerCase()
            : typeof c.provenance?.speaker_role === "string" && c.provenance.speaker_role.trim()
              ? c.provenance.speaker_role.trim().toLowerCase()
              : null;
        if (rawRole) {
          speakerRoles[rawRole] = (speakerRoles[rawRole] ?? 0) + 1;
        }
      }
      for (const [origin, dupClaims] of [...byOrigin.entries()].sort((a, b) => a[0].localeCompare(b[0]))) {
        if (dupClaims.length >= 2) {
          flags.push(
            makeFlag({
              code: "DUPLICATE_ORIGIN_INFLATION",
              severity: "medium",
              rule: "hypothesis.evidence.distinct_origin_required",
              subjectRef: optionId,
              message: `Option "${optionName}" has ${dupClaims.length} ${polarity} claims citing the exact same provenanceSource "${origin}".`,
              evidenceRefs: dupClaims.map((c) => idOf(c)),
              details: {
                optionGroup: grpName,
                polarity,
                provenanceSource: origin,
                claimCount: dupClaims.length,
              },
            }),
          );
        }
      }
      if (bySpeaker.size === 1 && attributedCount === list.length && distinctOrigins.size >= 2) {
        const [{ label: onlySpeaker, claims: speakerClaims }] = [...bySpeaker.values()];
        flags.push(
          makeFlag({
            code: "SINGLE_SPEAKER_CONCENTRATION",
            severity: "medium",
            rule: "hypothesis.evidence.distinct_speaker_required",
            subjectRef: optionId,
            message: `Option "${optionName}" has ${speakerClaims.length} ${polarity} claims across ${distinctOrigins.size} sources, but all are attributed to a single speaker ("${onlySpeaker}"). Repetition by one speaker is persistence, not independent corroboration.`,
            evidenceRefs: speakerClaims.map((c) => idOf(c)),
            details: {
              optionGroup: grpName,
              polarity,
              speaker: onlySpeaker,
              distinctOriginCount: distinctOrigins.size,
              distinctSpeakerCount: 1,
              speakerRoles,
              claimCount: speakerClaims.length,
            },
          }),
        );
      }
      const speakers = [...bySpeaker.values()]
        .map((entry) => entry.label)
        .sort((a, b) => a.localeCompare(b));
      return {
        totalClaims: list.length,
        distinctOriginCount: distinctOrigins.size,
        origins: [...distinctOrigins].sort((a, b) => a.localeCompare(b)),
        distinctSpeakerCount: speakers.length,
        speakers,
        speakerRoles,
      };
    };

    const options = optionEntries.map((opt) => {
      const oid = opt.id;
      const relatedClaims = grp.claims.filter((c) => {
        if (idOf(c) === oid) return false;
        const refs = [
          ...linkedIds(c, "subjectIds", "subjects"),
          ...linkedIds(c, "objectIds", "objects"),
        ];
        return refs.includes(oid);
      });

      const supportingClaims = relatedClaims.filter((c) => {
        if (!isActiveClaim(c)) return false;
        const pred = normLower(c.predicate);
        const kind = normLower(c.kind);
        if (kind === "tension" || kind === "decision" || kind === "falsifier") return false;
        return SUPPORTING_PREDICATES.has(pred) || (!pred && kind === "assertion");
      });

      const challengingClaims = relatedClaims.filter((c) => {
        if (!isActiveClaim(c)) return false;
        const pred = normLower(c.predicate);
        const kind = normLower(c.kind);
        return CHALLENGING_PREDICATES.has(pred) || kind === "falsifier";
      });

      const optOpenTensions = openTensions.filter((t) => {
        const refs = [
          ...linkedIds(t, "subjectIds", "subjects"),
          ...linkedIds(t, "objectIds", "objects"),
        ];
        return refs.includes(oid);
      });

      const choosingDecisions = grp.decisions.filter((d) => {
        if (!isActiveClaim(d)) return false;
        const pred = normLower(d.predicate);
        const isChoose = pred === "chooses" || (!pred && normLower(d.kind) === "decision");
        if (!isChoose) return false;
        const subIds = linkedIds(d, "subjectIds", "subjects");
        const targets = subIds.length > 0 ? subIds : linkedIds(d, "objectIds", "objects");
        return targets.includes(oid);
      });

      const rejectingDecisions = grp.decisions.filter((d) => {
        if (!isActiveClaim(d)) return false;
        if (normLower(d.predicate) !== "rejects") return false;
        const targets = [
          ...linkedIds(d, "objectIds", "objects"),
          ...linkedIds(d, "subjectIds", "subjects"),
        ];
        return targets.includes(oid);
      });

      const supportTally = analyzeEvidenceSet(oid, opt.name, supportingClaims, "supporting");
      const challengeTally = analyzeEvidenceSet(oid, opt.name, challengingClaims, "challenging");

      const relatedChecks = checks.filter((chk) => {
        const refs = [
          ...linkedIds(chk, "subjectIds", "subjects"),
          ...linkedIds(chk, "verifiesIds", "verifies"),
        ];
        return refs.includes(oid);
      });

      // Check PREMATURE_COMMITMENT: decision chooses this option while a high/critical tension on it (or group-wide) remains open.
      if (choosingDecisions.length > 0) {
        const blockingTensions = openTensions.filter((t) => {
          const sev = normSeverity(t.severity, "low");
          if (sev !== "high" && sev !== "critical") return false;
          const refs = [
            ...linkedIds(t, "subjectIds", "subjects"),
            ...linkedIds(t, "objectIds", "objects"),
          ];
          const targetsThisOption = refs.includes(oid);
          const targetsAnyOptionInGroup = refs.some((r) => optionIdsSet.has(r));
          // Match tensions directly on this option, or group-level tensions that don't isolate another option.
          return targetsThisOption || !targetsAnyOptionInGroup;
        });

        if (blockingTensions.length > 0) {
          for (const dec of choosingDecisions) {
            flags.push(
              makeFlag({
                code: "PREMATURE_COMMITMENT",
                severity: blockingTensions.some((t) => normLower(t.severity) === "critical")
                  ? "critical"
                  : "high",
                rule: "hypothesis.decision.no_open_high_tension_on_chosen_option",
                subjectRef: idOf(dec),
                message: `Decision "${labelOf(dec)}" chooses option "${opt.name}" while ${blockingTensions.length} high/critical tension(s) remain open.`,
                evidenceRefs: [oid, ...blockingTensions.map((t) => idOf(t))],
                details: {
                  optionGroup: grpName,
                  chosenOptionId: oid,
                  openTensionIds: blockingTensions.map((t) => idOf(t)),
                },
              }),
            );
          }
        }
      }

      return {
        id: oid,
        name: opt.name,
        kind: opt.kind,
        status: opt.status,
        supportingClaims,
        challengingClaims,
        supportTally,
        challengeTally,
        openTensions: optOpenTensions,
        chosenBy: choosingDecisions.map((d) => idOf(d)),
        rejectedBy: rejectingDecisions.map((d) => idOf(d)),
        checks: relatedChecks,
        record: opt.record,
      };
    });

    // Also detect duplicate-origin inflation on group-level claims when no explicit option existed.
    if (options.length === 0 && grp.claims.length >= 2) {
      const sup = grp.claims.filter((c) => isSupportingClaim(c));
      const ch = grp.claims.filter((c) => isChallengingClaim(c));
      analyzeEvidenceSet(grpName, grpName, sup, "supporting");
      analyzeEvidenceSet(grpName, grpName, ch, "challenging");
    }

    groups.push({
      optionGroup: grpName,
      options,
      openTensions,
      allTensions: grp.tensions,
      decisions: grp.decisions,
      claims: grp.claims,
    });
  }

  return {
    groups,
    flags: dedupeAndSortFlags(flags),
  };
}

// ---------------------------------------------------------------------------
// 7. Logical Data Model ER Builder
// ---------------------------------------------------------------------------

/**
 * Builds the Logical Data Model ER graph over `Concept`s and `KbItem(kind: "entity")`
 * with `KbAttribute`s.
 *
 * Strictly separates explicit typed `referencesEntityIds` FK edges from ambient
 * `KbClaim`/prose links, surfaces multi-system `sourceColumns` mappings, and emits:
 * - `DATA_MODEL_COLLISION`
 * - `MISSING_PK`
 */
export function buildLogicalDataModel(
  {
    concepts = [],
    items = [],
    attributes = [],
    claims = [],
    redactedPkOwnerIds = [],
  } = {},
  opts = {},
) {
  const redactedPkOwners = new Set([
    ...listOfStrings(redactedPkOwnerIds),
    ...listOfStrings(opts?.redactedPkOwnerIds),
  ]);
  const entityItems = items.filter((i) => normLower(i?.kind) === "entity");
  const conceptsById = indexById(concepts);
  const entityItemsById = indexById(entityItems);

  // Determine which Concepts participate in the data model (referenced as owner or FK target).
  const participatingEntityIds = new Set(entityItemsById.keys());
  const attrsByOwner = new Map();
  const unownedAttributes = [];

  for (const attr of attributes) {
    const owners = linkedIds(attr, "ownerIds", "owner");
    const fkTargets = linkedIds(attr, "referencesEntityIds", "referencesEntity");
    for (const target of fkTargets) {
      if (conceptsById.has(target) || entityItemsById.has(target)) {
        participatingEntityIds.add(target);
      }
    }
    if (owners.length === 0) {
      unownedAttributes.push(attr);
      continue;
    }
    for (const ownerId of owners) {
      participatingEntityIds.add(ownerId);
      if (!attrsByOwner.has(ownerId)) attrsByOwner.set(ownerId, []);
      attrsByOwner.get(ownerId).push(attr);
    }
  }

  const flags = [];
  const foreignKeys = [];
  const multiSystemMappings = [];

  const sortedEntityIds = [...participatingEntityIds].sort((a, b) => a.localeCompare(b));
  const entityIdsSet = new Set(sortedEntityIds);

  const entities = sortedEntityIds.map((eid) => {
    const itemRec = entityItemsById.get(eid) ?? null;
    const conceptRec = conceptsById.get(eid) ?? null;
    const rec = itemRec ?? conceptRec;
    const entityKind = itemRec ? "entity" : conceptRec ? "concept" : "external";
    const entityName = rec ? labelOf(rec) : eid;

    const ownedAttrs = (attrsByOwner.get(eid) ?? []).sort((a, b) =>
      idOf(a).localeCompare(idOf(b)),
    );

    const hasVisiblePk = ownedAttrs.some((a) => PK_KEY_ROLES.has(normLower(a.keyRole)));
    const hasPk = hasVisiblePk || redactedPkOwners.has(eid);
    if (!hasPk && (ownedAttrs.length > 0 || entityKind === "entity")) {
      flags.push(
        makeFlag({
          code: "MISSING_PK",
          severity: "medium",
          rule: "data_model.entity.requires_primary_key_attribute",
          subjectRef: eid,
          message: `Entity "${entityName}" has no KbAttribute with keyRole "pk" (primary key).`,
          evidenceRefs: ownedAttrs.map((a) => idOf(a)),
          details: { canonicalKey: itemRec?.canonicalKey ?? null, attributeCount: ownedAttrs.length },
        }),
      );
    }

    // Track attribute name collisions & source column conflicts within the entity.
    const byAttrName = new Map();
    for (const attr of ownedAttrs) {
      const aid = idOf(attr);
      const normName = normLower(attr.name);
      if (normName) {
        if (!byAttrName.has(normName)) byAttrName.set(normName, []);
        byAttrName.get(normName).push(attr);
      }

      const srcSystems = listOfStrings(attr.sourceSystems);
      const srcColumns = listOfStrings(attr.sourceColumns);
      if (srcColumns.length > 1 || srcSystems.length > 1) {
        multiSystemMappings.push({
          entityId: eid,
          entityName,
          attributeId: aid,
          attributeName: attr.name ?? aid,
          dataType: attr.dataType ?? null,
          sourceSystems: srcSystems,
          sourceColumns: srcColumns,
        });
      }

      // Explicit typed FK edges ONLY from referencesEntityIds / referencesEntity.
      const fkTargets = linkedIds(attr, "referencesEntityIds", "referencesEntity");
      for (const targetId of fkTargets) {
        foreignKeys.push({
          attributeId: aid,
          attributeName: attr.name ?? aid,
          fromEntityId: eid,
          toEntityId: targetId,
          cardinality: attr.cardinality ?? null,
          nullable: attr.nullable ?? null,
          keyRole: attr.keyRole ?? null,
          resolved: entityItemsById.has(targetId) || conceptsById.has(targetId),
        });
      }
    }

    for (const [normName, group] of [...byAttrName.entries()].sort((a, b) => a[0].localeCompare(b[0]))) {
      if (group.length < 2) continue;
      const types = uniqueSorted(group.map((a) => normLower(a.dataType)).filter(Boolean));
      const colSets = uniqueSorted(
        group.map((a) => listOfStrings(a.sourceColumns).sort().join(",")).filter(Boolean),
      );
      if (types.length > 1 || colSets.length > 1) {
        flags.push(
          makeFlag({
            code: "DATA_MODEL_COLLISION",
            severity: "high",
            rule: "data_model.attribute.conflicting_type_or_source_columns",
            subjectRef: eid,
            message: `Entity "${entityName}" has conflicting definitions for attribute "${normName}" (types: ${types.join(" vs ") || "unspecified"}).`,
            evidenceRefs: group.map((a) => idOf(a)),
            details: { attributeName: normName, dataTypes: types, sourceColumnSets: colSets },
          }),
        );
      }
    }

    return {
      id: eid,
      name: entityName,
      entityKind,
      canonicalKey: itemRec?.canonicalKey ?? null,
      hasPrimaryKey: hasPk,
      attributes: ownedAttrs.map((a) => ({
        id: idOf(a),
        name: a.name ?? idOf(a),
        dataType: a.dataType ?? null,
        cardinality: a.cardinality ?? null,
        keyRole: a.keyRole ?? null,
        nullable: a.nullable ?? null,
        sensitivity: a.sensitivity ?? null,
        sourceSystems: listOfStrings(a.sourceSystems),
        sourceColumns: listOfStrings(a.sourceColumns),
        referencesEntityIds: linkedIds(a, "referencesEntityIds", "referencesEntity"),
        attribute: a,
      })),
      record: rec,
    };
  });

  // Separate ambient claim/prose links between entities & detect open data_collision tensions.
  const attributeIdsSet = new Set(attributes.map((a) => idOf(a)));
  const ambientLinks = [];

  for (const claim of claims) {
    const cid = idOf(claim);
    const kind = normLower(claim?.kind);
    const subkind = normLower(claim?.subkind);
    const subjects = linkedIds(claim, "subjectIds", "subjects");
    const objects = linkedIds(claim, "objectIds", "objects");

    if (kind === "tension" && subkind === "data_collision" && isOpenStatus(claim.status)) {
      const targetRef =
        subjects.find((s) => entityIdsSet.has(s) || attributeIdsSet.has(s)) ??
        objects.find((o) => entityIdsSet.has(o) || attributeIdsSet.has(o)) ??
        cid;
      flags.push(
        makeFlag({
          code: "DATA_MODEL_COLLISION",
          severity: normSeverity(claim.severity, "high"),
          rule: "data_model.tension.open_data_collision",
          subjectRef: targetRef,
          message: `Open data_collision tension "${labelOf(claim)}" affects logical data model.`,
          evidenceRefs: uniqueSorted([cid, ...subjects, ...objects]),
          details: { claimId: cid, subkind: claim.subkind },
        }),
      );
    }

    // Collect ambient entity-to-entity claim links strictly outside `foreignKeys`.
    const entitySubjects = subjects.filter((s) => entityIdsSet.has(s));
    const entityObjects = objects.filter((o) => entityIdsSet.has(o));
    if (entitySubjects.length > 0 && entityObjects.length > 0) {
      for (const fromId of entitySubjects) {
        for (const toId of entityObjects) {
          if (fromId === toId) continue;
          ambientLinks.push({
            claimId: cid,
            fromEntityId: fromId,
            toEntityId: toId,
            predicate: claim.predicate ?? null,
            kind: claim.kind ?? null,
            headline: labelOf(claim),
          });
        }
      }
    }
  }

  return {
    entities,
    foreignKeys,
    ambientLinks,
    unownedAttributes,
    multiSystemMappings,
    flags: dedupeAndSortFlags(flags),
  };
}

// ---------------------------------------------------------------------------
// 8. Thin-Ice Report & Bounded Stage 2 JudgePacket
// ---------------------------------------------------------------------------

function extractTruncatedRoots(snapshot, opts = {}) {
  const roots = new Set();
  if (Array.isArray(snapshot?.truncatedRoots)) {
    for (const r of snapshot.truncatedRoots) {
      if (typeof r === "string" && r.trim()) roots.add(r.trim());
    }
  }
  if (snapshot?.truncated && typeof snapshot.truncated === "object" && !Array.isArray(snapshot.truncated)) {
    for (const [key, val] of Object.entries(snapshot.truncated)) {
      if (val) roots.add(key);
    }
  }
  if (typeof opts.pageLimit === "number" && opts.pageLimit > 0) {
    const collections = [
      "items",
      "claims",
      "rules",
      "attributes",
      "transitions",
      "checks",
      "concepts",
      "assertions",
      "sources",
      "artifacts",
    ];
    for (const key of collections) {
      if (Array.isArray(snapshot?.[key]) && snapshot[key].length >= opts.pageLimit) {
        roots.add(key);
      }
    }
  }
  return [...roots].sort((a, b) => a.localeCompare(b));
}

/**
 * Aggregates deterministic thin-ice findings across all modeling & evidence layers.
 *
 * Emits and deterministically sorts (critical > high > medium > low):
 * - `UNGROUNDED_DESIGN_NODE`
 * - `UNVERIFIED_QUOTE`
 * - `UNCOVERED_INVARIANT`
 * - `VIOLATED_INVARIANT`
 * - `STALE_PROOF`
 * - `UNRESOLVED_HIGH_TENSION`
 * - `PREMATURE_COMMITMENT`
 * - `DUPLICATE_ORIGIN_INFLATION`
 * - `ORPHAN_BEHAVIOR_NODE`
 * - `UNCONSTRAINED_AGENT_OR_MCP`
 * - `DATA_MODEL_COLLISION`
 * - `CROSS_PRODUCT_LEAK`
 * - `TRUNCATED_READ`
 * (plus layer-specific diagnostics such as `MISSING_ACTOR`, `CONTESTED_STEP`, `MISSING_PK`, etc.)
 */
export function buildThinIceReport(snapshot = {}, opts = {}) {
  const effectiveSelectedProducts = normalizeSelectedProducts(
    opts.selectedProduct ?? snapshot.selectedProduct ?? null,
    opts.selectedProducts ?? snapshot.selectedProducts ?? null,
  );
  const selectedProduct =
    effectiveSelectedProducts && effectiveSelectedProducts.length === 1
      ? effectiveSelectedProducts[0]
      : (opts.selectedProduct ?? snapshot.selectedProduct ?? null);
  const registeredProducts = opts.registeredProducts ?? snapshot.registeredProducts ?? [];

  const rawItems = Array.isArray(snapshot.items) ? snapshot.items : [];
  const rawClaims = Array.isArray(snapshot.claims) ? snapshot.claims : [];
  const rawRules = Array.isArray(snapshot.rules) ? snapshot.rules : [];
  const rawAttributes = Array.isArray(snapshot.attributes) ? snapshot.attributes : [];
  const rawTransitions = Array.isArray(snapshot.transitions) ? snapshot.transitions : [];
  const rawChecks = Array.isArray(snapshot.checks) ? snapshot.checks : [];
  const rawConcepts = Array.isArray(snapshot.concepts) ? snapshot.concepts : [];
  const rawAssertions = Array.isArray(snapshot.assertions) ? snapshot.assertions : [];
  const rawConflicts = Array.isArray(snapshot.conflicts) ? snapshot.conflicts : [];
  const rawSources = Array.isArray(snapshot.sources) ? snapshot.sources : [];
  const rawArtifacts = Array.isArray(snapshot.artifacts) ? snapshot.artifacts : [];

  const allRawRecords = [
    ...rawItems,
    ...rawClaims,
    ...rawRules,
    ...rawAttributes,
    ...rawTransitions,
    ...rawChecks,
    ...rawConcepts,
    ...rawAssertions,
    ...rawSources,
    ...rawArtifacts,
  ];
  const allRecordsById = indexById(allRawRecords);

  const flags = [];

  // 1. Cross-product leak detection before scoping down.
  if (effectiveSelectedProducts && effectiveSelectedProducts.length > 0) {
    const scopeLabel =
      effectiveSelectedProducts.length === 1
        ? `product "${effectiveSelectedProducts[0]}"`
        : `products [${effectiveSelectedProducts.join(", ")}]`;
    for (const rec of allRawRecords) {
      const recId = idOf(rec);
      const recInScope = inSelectedProductScope(rec, effectiveSelectedProducts, registeredProducts);
      if (!recInScope) continue;
      for (const targetId of collectAllRecordReferences(rec)) {
        const target = allRecordsById.get(targetId);
        if (!target) continue;
        if (!inSelectedProductScope(target, effectiveSelectedProducts, registeredProducts)) {
          const targetScope = resolveRecordProductScope(target, registeredProducts);
          flags.push(
            makeFlag({
              code: "CROSS_PRODUCT_LEAK",
              severity: "high",
              rule: "scope.product.no_cross_product_reference",
              subjectRef: recId,
              message: `Record "${labelOf(rec)}" in ${scopeLabel} references out-of-scope target "${targetId}" (products: ${targetScope.products.join(", ")}).`,
              evidenceRefs: [targetId],
              details: {
                selectedProduct: effectiveSelectedProducts.length === 1 ? effectiveSelectedProducts[0] : null,
                selectedProducts: effectiveSelectedProducts,
                targetId,
                targetProducts: targetScope.products,
                targetPath: pathOf(target),
              },
            }),
          );
        }
      }
    }
  }

  // Scope collections when product scope is active.
  const scopeFilter = (arr) =>
    effectiveSelectedProducts && effectiveSelectedProducts.length > 0
      ? arr.filter((r) => inSelectedProductScope(r, effectiveSelectedProducts, registeredProducts))
      : arr;

  const items = scopeFilter(rawItems);
  const claims = scopeFilter(rawClaims);
  const rules = scopeFilter(rawRules);
  const attributes = scopeFilter(rawAttributes);
  const transitions = scopeFilter(rawTransitions);
  const checks = scopeFilter(rawChecks);
  const concepts = scopeFilter(rawConcepts);
  const assertions = scopeFilter(rawAssertions);
  const conflicts = scopeFilter(rawConflicts);

  // 2. Run all 6 layer builders.
  const workflows = buildWorkflowSwimlanes(
    { items, claims, rules, assertions },
    { sourceOrderPreserved: opts.sourceOrderPreserved },
  );
  const behaviors = buildBehaviorGraph({ items, transitions, rules, checks });
  const systemMap = buildNativeSystemMap({ items, claims, rules, checks, attributes });
  const invariantCoverage = buildInvariantCoverageMatrix(
    { rules, items, transitions, checks, claims },
    opts.invariantMatrixOpts ?? {},
  );
  const hypothesisArena = buildHypothesisArena({ items, claims, checks });
  const redactedPkOwnerIds = listOfStrings(opts.redactedPkOwnerIds ?? snapshot.redactedPkOwnerIds ?? []);
  const logicalDataModel = buildLogicalDataModel(
    { concepts, items, attributes, claims, redactedPkOwnerIds },
    { redactedPkOwnerIds },
  );

  flags.push(
    ...workflows.flags,
    ...behaviors.flags,
    ...systemMap.flags,
    ...invariantCoverage.flags,
    ...hypothesisArena.flags,
    ...logicalDataModel.flags,
  );

  // 3. UNGROUNDED_DESIGN_NODE: non-exploratory design KbItems with zero grounded supporting claims or Markdown Assertions.
  const groundedItemIds = new Set();
  for (const claim of claims) {
    if (!isSupportingClaim(claim) || !isClaimGrounded(claim)) continue;
    for (const sid of linkedIds(claim, "subjectIds", "subjects")) groundedItemIds.add(sid);
    for (const oid of linkedIds(claim, "objectIds", "objects")) groundedItemIds.add(oid);
  }
  const legacyGroundedTargets = new Set();
  for (const assertion of assertions) {
    if (!isGroundedLegacyAssertion(assertion)) continue;
    for (const target of collectLegacyAssertionTargets(assertion)) {
      groundedItemIds.add(target);
      legacyGroundedTargets.add(target);
    }
  }
  for (const item of items) {
    const kind = normLower(item?.kind);
    if (kind === "actor" || isExploratoryItem(item)) continue;
    const itemId = idOf(item);
    const itemConcepts = linkedIds(item, "conceptIds", "concept");
    const groundedViaConcept = itemConcepts.some((cid) => legacyGroundedTargets.has(cid));
    if (!groundedItemIds.has(itemId) && !groundedViaConcept) {
      flags.push(
        makeFlag({
          code: "UNGROUNDED_DESIGN_NODE",
          severity: "medium",
          rule: "grounding.design_node.requires_grounded_supporting_claim",
          subjectRef: itemId,
          message: `Design node "${labelOf(item)}" (kind: ${item.kind || "unknown"}) has no grounded supporting KbClaim or Markdown Assertion.`,
          evidenceRefs: [],
          details: { kind: item.kind ?? null },
        }),
      );
    }
  }

  // 4. UNVERIFIED_QUOTE & grouped UNSUPPORTED_LOCATOR_SCHEME across KbClaims and Markdown Assertions.
  const unsupportedByScheme = new Map();
  const missingHashLegacyAssertions = [];
  const detectUnsupportedScheme = (rec, locator) => {
    const vStatus = normLower(rec.quoteVerificationStatus);
    const explicit = normLower(rec.quoteUnsupportedScheme ?? rec.locatorScheme);
    if (vStatus === "unsupported" || vStatus === "unsupported_scheme") {
      return explicit || "unsupported";
    }
    // Honor an existing concrete verification result (verified, mismatch, unresolved, etc.)
    // before guessing a scheme from the locator text (e.g. a section heading named "12:04").
    if (
      rec.quoteVerified === true ||
      rec.quoteVerified === false ||
      (vStatus && vStatus !== "unverified" && vStatus !== "missing_quote_hash")
    ) {
      return null;
    }
    const trimmedLoc = typeof locator === "string" ? locator.trim() : "";
    const locSpan = trimmedLoc.includes("::")
      ? trimmedLoc.slice(trimmedLoc.indexOf("::") + 2).trim()
      : trimmedLoc;
    if (explicit === "timestamp" && LINE_LOCATOR_RE.test(locSpan)) {
      return null;
    }
    if (explicit === "timestamp" || explicit === "view" || explicit === "review") {
      return explicit;
    }
    const src = typeof rec.provenanceSource === "string" ? rec.provenanceSource.trim() : "";
    if (src.startsWith("view:")) return "view";
    if (src.startsWith("review:")) return "review";
    if (!explicit && locSpan && TIMESTAMP_LOCATOR_RE.test(locSpan)) return "timestamp";
    return null;
  };

  const checkQuoteRecord = (rec, isAssertion) => {
    const rid = idOf(rec);
    const locator = rec.passageLocator ?? rec.provenanceLocator ?? "";
    const quoteHash = rec.provenanceQuoteHash ?? rec.quoteHash ?? "";
    const vStatus = normLower(rec.quoteVerificationStatus);
    const unsupportedScheme = detectUnsupportedScheme(rec, locator);

    if (unsupportedScheme) {
      if (!unsupportedByScheme.has(unsupportedScheme)) {
        unsupportedByScheme.set(unsupportedScheme, []);
      }
      unsupportedByScheme.get(unsupportedScheme).push({
        id: rid,
        path: pathOf(rec) || rid,
        isAssertion,
      });
      return;
    }

    const hasLocator = typeof locator === "string" && locator.trim().length > 0;
    const hasHash = typeof quoteHash === "string" && quoteHash.trim().length > 0;

    const isGenuineFailureStatus =
      vStatus === "mismatch" ||
      vStatus === "failed" ||
      vStatus === "missing_source" ||
      vStatus === "source_missing" ||
      vStatus === "out_of_range" ||
      vStatus === "parse_error" ||
      vStatus === "unresolved" ||
      vStatus === "malformed" ||
      vStatus === "source-text-missing";

    const isMissingHashOnly =
      hasLocator &&
      !hasHash &&
      rec.quoteVerified !== true &&
      (vStatus === "unverified" ||
        vStatus === "missing_quote_hash" ||
        (vStatus === "" && rec.quoteVerified !== false));

    if (isGenuineFailureStatus || (rec.quoteVerified === false && !isMissingHashOnly)) {
      flags.push(
        makeFlag({
          code: "UNVERIFIED_QUOTE",
          severity: "high",
          rule: "evidence.quote.hash_must_match_source_passage",
          subjectRef: rid,
          message: `${isAssertion ? "Assertion" : "Claim"} "${labelOf(rec)}" failed quote verification (${rec.quoteVerificationStatus || "mismatch"}).`,
          evidenceRefs: listOfStrings(rec.provenanceSource),
          details: {
            locator: locator || null,
            quoteHash: quoteHash || null,
            status: rec.quoteVerificationStatus ?? "mismatch",
            storage: isAssertion ? "assertion" : "model",
            notePath: pathOf(rec) || null,
          },
        }),
      );
      return;
    }

    if (isMissingHashOnly) {
      if (isAssertion) {
        missingHashLegacyAssertions.push({
          rec,
          id: rid,
          path: pathOf(rec) || rid,
          source: typeof rec.provenanceSource === "string" && rec.provenanceSource.trim()
            ? rec.provenanceSource.trim()
            : "(unknown source)",
          locator: locator.trim(),
        });
        return;
      }
      flags.push(
        makeFlag({
          code: "UNVERIFIED_QUOTE",
          severity: "high",
          rule: "evidence.quote.locator_requires_quote_hash",
          subjectRef: rid,
          message: `Claim "${labelOf(rec)}" cites passage locator "${locator}" without a verified quote_hash.`,
          evidenceRefs: listOfStrings(rec.provenanceSource),
          details: {
            locator: locator.trim(),
            quoteHash: null,
            status: rec.quoteVerificationStatus ?? "unverified",
            storage: "model",
            notePath: pathOf(rec) || null,
          },
        }),
      );
    }
  };
  for (const claim of claims) checkQuoteRecord(claim, false);
  for (const assertion of assertions) checkQuoteRecord(assertion, true);

  if (missingHashLegacyAssertions.length > 10) {
    const bySource = new Map();
    for (const entry of missingHashLegacyAssertions) {
      if (!bySource.has(entry.source)) bySource.set(entry.source, []);
      bySource.get(entry.source).push(entry);
    }
    for (const [src, entries] of [...bySource.entries()].sort((a, b) => a[0].localeCompare(b[0]))) {
      const sortedEntries = [...entries].sort((a, b) => a.id.localeCompare(b.id));
      const sampleLimit = 10;
      const sampleIds = sortedEntries.slice(0, sampleLimit).map((e) => e.id);
      const samplePaths = uniqueSorted(sortedEntries.map((e) => e.path)).slice(0, sampleLimit);
      flags.push(
        makeFlag({
          code: "UNVERIFIED_QUOTE",
          severity: "low",
          rule: "evidence.quote.legacy_missing_hash_rollup",
          subjectRef: `source:${src}`,
          message: `${sortedEntries.length} legacy assertion(s) citing "${src}" have passage locators without verified quote_hash values.`,
          evidenceRefs: sampleIds,
          details: {
            rollup: true,
            storage: "assertion",
            source: src,
            count: sortedEntries.length,
            sampleIds,
            samplePaths,
          },
        }),
      );
    }
  } else {
    for (const entry of missingHashLegacyAssertions) {
      flags.push(
        makeFlag({
          code: "UNVERIFIED_QUOTE",
          severity: "medium",
          rule: "evidence.quote.locator_requires_quote_hash",
          subjectRef: entry.id,
          message: `Assertion "${labelOf(entry.rec)}" cites passage locator "${entry.locator}" without a verified quote_hash.`,
          evidenceRefs: listOfStrings(entry.rec.provenanceSource),
          details: {
            locator: entry.locator,
            quoteHash: null,
            status: entry.rec.quoteVerificationStatus ?? "unverified",
            storage: "assertion",
            notePath: pathOf(entry.rec) || null,
          },
        }),
      );
    }
  }

  for (const [scheme, entries] of [...unsupportedByScheme.entries()].sort((a, b) =>
    a[0].localeCompare(b[0]),
  )) {
    const sortedEntries = [...entries].sort((a, b) => a.id.localeCompare(b.id));
    const sampleLimit = 10;
    const sampleIds = sortedEntries.slice(0, sampleLimit).map((e) => e.id);
    const samplePaths = uniqueSorted(sortedEntries.map((e) => e.path)).slice(0, sampleLimit);
    flags.push(
      makeFlag({
        code: "UNSUPPORTED_LOCATOR_SCHEME",
        severity: "low",
        rule: "evidence.quote.unsupported_locator_scheme",
        subjectRef: `locator_scheme:${scheme}`,
        message: `${sortedEntries.length} record(s) use unsupported "${scheme}" passage locator scheme (cannot be text-hash verified).`,
        evidenceRefs: sampleIds,
        details: {
          scheme,
          count: sortedEntries.length,
          assertionCount: sortedEntries.filter((e) => e.isAssertion).length,
          claimCount: sortedEntries.filter((e) => !e.isAssertion).length,
          sampleIds,
          samplePaths,
        },
      }),
    );
  }

  // 5. UNRESOLVED_HIGH_TENSION, DANGLING_RESOLUTION, and CIRCULAR_GROUNDING across KbClaims and legacy ConflictEntry records.
  const scopedClaimsById = indexById(claims);
  const claimProvenancePair = (c) => {
    const src = String(c?.provenanceSource ?? c?.provenance?.source ?? "").trim();
    const loc = String(c?.passageLocator ?? c?.provenanceLocator ?? c?.provenance?.locator ?? "").trim();
    return { src, loc };
  };

  for (const claim of claims) {
    const kind = normLower(claim?.kind);
    const pred = normLower(claim?.predicate);
    if (isActiveDecisionClaim(claim) && pred === "resolves") {
      const decId = idOf(claim);
      const decProv = claimProvenancePair(claim);
      const targetIds = uniqueSorted([
        ...linkedIds(claim, "objectIds", "objects"),
        ...linkedIds(claim, "subjectIds", "subjects"),
      ]);
      for (const tid of targetIds) {
        if (!tid || tid === decId) continue;
        const target = scopedClaimsById.get(tid);
        if (!target) continue;
        const tKind = normLower(target.kind);
        if (tKind !== "tension" && tKind !== "risk") continue;
        const tSev = normSeverity(target.severity, "low");
        if (isOpenStatus(target.status) && (tSev === "critical" || tSev === "high")) {
          flags.push(
            makeFlag({
              code: "DANGLING_RESOLUTION",
              severity: "high",
              rule: "epistemic.decision.resolves_target_must_not_remain_open",
              subjectRef: decId,
              message: `Active decision "${labelOf(claim)}" resolves ${tSev}-severity ${tKind} "${labelOf(target)}" (${tid}), but the target remains open.`,
              evidenceRefs: [decId, tid],
              details: {
                decisionId: decId,
                targetId: tid,
                targetSeverity: tSev,
                targetStatus: target.status ?? null,
                optionGroup: claim.optionGroup ?? target.optionGroup ?? null,
              },
            }),
          );
        }
        const tgtProv = claimProvenancePair(target);
        if (
          decProv.src &&
          decProv.loc &&
          tgtProv.src &&
          tgtProv.loc &&
          decProv.src === tgtProv.src &&
          decProv.loc === tgtProv.loc
        ) {
          flags.push(
            makeFlag({
              code: "CIRCULAR_GROUNDING",
              severity: "medium",
              rule: "epistemic.decision.requires_independent_grounding_from_resolved_risk",
              subjectRef: decId,
              message: `Decision "${labelOf(claim)}" and resolved ${tKind} "${labelOf(target)}" (${tid}) share the exact same passage (${decProv.src} @ ${decProv.loc}); Stage 2 Judge must verify the passage actually establishes an independent decision, not just the risk.`,
              evidenceRefs: [decId, tid, decProv.src],
              details: {
                decisionId: decId,
                targetId: tid,
                provenanceSource: decProv.src,
                passageLocator: decProv.loc,
              },
            }),
          );
        }
      }
    }

    if (kind !== "tension" && kind !== "risk") continue;
    if (!isOpenStatus(claim.status)) continue;
    const sev = normSeverity(claim.severity, "low");
    if (sev === "high" || sev === "critical") {
      flags.push(
        makeFlag({
          code: "UNRESOLVED_HIGH_TENSION",
          severity: sev,
          rule: "epistemic.tension.high_severity_unresolved",
          subjectRef: idOf(claim),
          message: `Open ${sev}-severity ${kind === "risk" || normLower(claim.subkind) === "risk" ? "risk" : "tension"} "${labelOf(claim)}" remains unresolved.`,
          evidenceRefs: uniqueSorted([
            ...linkedIds(claim, "subjectIds", "subjects"),
            ...linkedIds(claim, "objectIds", "objects"),
            ...linkedIds(claim, "evidenceIds", "evidence"),
          ]),
          details: { optionGroup: claim.optionGroup ?? null, subkind: claim.subkind ?? null },
        }),
      );
    }
  }
  for (const conflict of conflicts) {
    if (conflict?.open === false) continue;
    if (!isOpenStatus(conflict?.status ?? conflict?.state)) continue;
    const sev = normLower(conflict?.severity);
    const isBlocking = conflict?.blocking === true || normLower(conflict?.blocking) === "true";
    if (isBlocking || sev === "high" || sev === "critical") {
      const effectiveSev = sev === "critical" ? "critical" : "high";
      flags.push(
        makeFlag({
          code: "UNRESOLVED_HIGH_TENSION",
          severity: effectiveSev,
          rule: "epistemic.tension.high_severity_unresolved",
          subjectRef: idOf(conflict),
          message: `Open legacy conflict "${labelOf(conflict)}" remains unresolved.`,
          evidenceRefs: uniqueSorted([
            ...listOfStrings(conflict.claims),
            ...listOfStrings(conflict.evidenceRefs),
          ]),
          details: { source: "conflict_registry", blocking: isBlocking },
        }),
      );
    }
  }

  // 6. TRUNCATED_READ explicit reporting.
  const truncatedRoots = extractTruncatedRoots(snapshot, opts);
  const isTruncated = snapshot?.truncated === true || truncatedRoots.length > 0;
  if (isTruncated) {
    flags.push(
      makeFlag({
        code: "TRUNCATED_READ",
        severity: "high",
        rule: "read.completeness.explicit_truncation_disclosure",
        subjectRef: truncatedRoots.length > 0 ? truncatedRoots.join(",") : "snapshot",
        message:
          truncatedRoots.length > 0
            ? `Read snapshot was truncated at root(s): ${truncatedRoots.join(", ")}; findings may be incomplete.`
            : "Read snapshot is marked truncated; findings may be incomplete.",
        evidenceRefs: truncatedRoots,
        details: { truncatedRoots },
      }),
    );
  }

  const sortedFindings = dedupeAndSortFlags(flags);

  const counts = {
    total: sortedFindings.length,
    critical: 0,
    high: 0,
    medium: 0,
    low: 0,
    byCode: {},
  };
  for (const f of sortedFindings) {
    counts[f.severity] = (counts[f.severity] ?? 0) + 1;
    counts.byCode[f.code] = (counts.byCode[f.code] ?? 0) + 1;
  }

  const status =
    counts.critical > 0 || counts.high > 0
      ? "thin_ice"
      : counts.total > 0
        ? "caution"
        : "sound";

  return {
    status,
    truncated: isTruncated,
    truncatedRoots,
    selectedProduct,
    selectedProducts: effectiveSelectedProducts,
    counts,
    findings: sortedFindings,
    layers: {
      workflows,
      behaviors,
      systemMap,
      invariantCoverage,
      hypothesisArena,
      logicalDataModel,
    },
  };
}

const SNAPSHOT_COLLECTIONS = Object.freeze([
  "items",
  "claims",
  "rules",
  "attributes",
  "transitions",
  "checks",
  "concepts",
  "assertions",
  "conflicts",
  "sources",
  "artifacts",
]);

const NON_SOURCE_SNAPSHOT_COLLECTIONS = Object.freeze([
  "items",
  "claims",
  "rules",
  "attributes",
  "transitions",
  "checks",
  "concepts",
  "assertions",
  "artifacts",
  "conflicts",
]);

const POLYMORPHIC_ENDPOINT_FIELDS = Object.freeze([
  "subjectIds",
  "subjects",
  "objectIds",
  "objects",
  "appliesToIds",
  "appliesTo",
  "relatedIds",
  "related",
  "linkedIds",
  "links",
  "targetIds",
  "targets",
  "referencesIds",
  "references",
  "mentionsIds",
  "mentions",
]);

const SOURCE_PATH_RE = /^(?:products\/[^/]+\/)?sources\//i;

const RECORD_REFERENCE_FIELDS = Object.freeze([
  "parentIds",
  "parent",
  "conceptIds",
  "concept",
  "concepts",
  "handledByIds",
  "handledBy",
  "dependsOnIds",
  "dependsOn",
  "enforcesIds",
  "enforces",
  "governedByIds",
  "governedBy",
  "automatesIds",
  "automates",
  "carriesIds",
  "carries",
  "subjectIds",
  "subjects",
  "objectIds",
  "objects",
  "evidenceIds",
  "evidence",
  "appliesToIds",
  "appliesTo",
  "relatedIds",
  "related",
  "linkedIds",
  "links",
  "targetIds",
  "targets",
  "referencesIds",
  "references",
  "mentionsIds",
  "mentions",
  "sourceSystemIds",
  "sourceSystems",
  "targetSystemIds",
  "targetSystems",
  "ownerIds",
  "owner",
  "referencesEntityIds",
  "referencesEntity",
  "behaviorIds",
  "behavior",
  "fromStateIds",
  "fromState",
  "eventIds",
  "event",
  "toStateIds",
  "toState",
  "emittedByIds",
  "emittedBy",
  "verifiesIds",
  "verifies",
  "claims",
  "evidenceRefs",
  "about",
  "frontmatterSupports",
  "frontmatterRefines",
  "frontmatterContradicts",
  "supportsRows",
  "contradictsRows",
  "_mdLinks",
  "_mdSources",
  "sources",
  "sourceReferences",
]);

function addRecordIdentifiers(targetSet, rec, excludeSet = null) {
  if (!rec || typeof rec !== "object") return;
  const add = (val) => {
    if (typeof val !== "string") return;
    const trimmed = val.trim();
    if (!trimmed) return;
    if (excludeSet && excludeSet.has(trimmed)) return;
    targetSet.add(trimmed);
  };
  add(idOf(rec));
  add(rec.kbId);
  add(rec.aoId);
  add(rec.id);
  add(rec.ref?.ref);
  for (const rawPath of [pathOf(rec), rec.notePath, rec.path, rec.ref?.notePath]) {
    const p = normalizePath(rawPath);
    if (!p || /\.ya?ml$/i.test(p)) continue;
    add(p);
    const stem = extractLegacyTargetStem(p);
    if (stem) add(stem);
  }
}

function addRestrictedIdentifiers(restrictedIds, rec) {
  addRecordIdentifiers(restrictedIds, rec);
}

function isKnownNonSourceId(rawId, knownNonSourceIds) {
  if (typeof rawId !== "string" || !knownNonSourceIds || knownNonSourceIds.size === 0) {
    return false;
  }
  const trimmed = rawId.trim();
  if (!trimmed) return false;
  if (knownNonSourceIds.has(trimmed)) return true;
  const unwrapped = trimmed.replace(/^\[\[|\]\]$/g, "").split("|")[0].split("#")[0].trim();
  if (!unwrapped) return false;
  const norm = normalizePath(unwrapped);
  if (norm && SOURCE_PATH_RE.test(norm)) {
    return false;
  }
  if (norm && knownNonSourceIds.has(norm)) return true;
  const noExt = norm.replace(/\.md$/i, "");
  if (noExt && knownNonSourceIds.has(noExt)) return true;
  const stem = extractLegacyTargetStem(trimmed);
  if (stem && knownNonSourceIds.has(stem)) return true;
  return false;
}

function isKnownNonSourceEntry(entry, knownNonSourceIds) {
  if (typeof entry === "string") {
    return isKnownNonSourceId(entry, knownNonSourceIds);
  }
  if (entry && typeof entry === "object" && !Array.isArray(entry)) {
    if (isRecordRestricted(entry)) return false;
    const typeName = typeof entry.__typename === "string" ? entry.__typename.trim() : "";
    if (typeName) {
      return typeName.toLowerCase() !== "source";
    }
    if (!knownNonSourceIds || knownNonSourceIds.size === 0) return false;
    for (const candidate of [idOf(entry), entry.kbId, entry.aoId, entry.id, entry.ref?.ref]) {
      if (isKnownNonSourceId(candidate, knownNonSourceIds)) return true;
    }
    const p = pathOf(entry);
    if (p && !/\.ya?ml$/i.test(p) && isKnownNonSourceId(p, knownNonSourceIds)) {
      return true;
    }
    return false;
  }
  return false;
}

function collectHydratedKnownNonSourceIds(record, knownNonSourceIds, restrictedIds) {
  if (!record || typeof record !== "object") return;
  const inspect = (entry) => {
    if (!entry || typeof entry !== "object" || Array.isArray(entry)) return;
    if (isRecordRestricted(entry)) return;
    const typeName = typeof entry.__typename === "string" ? entry.__typename.trim() : "";
    if (!typeName || typeName.toLowerCase() === "source") return;
    addRecordIdentifiers(knownNonSourceIds, entry, restrictedIds);
  };
  for (const field of POLYMORPHIC_ENDPOINT_FIELDS) {
    const raw = record[field];
    if (Array.isArray(raw)) {
      for (const entry of raw) inspect(entry);
    } else if (raw && typeof raw === "object") {
      inspect(raw);
    }
  }
}

function buildKnownNonSourceIds(snapshot = {}, { extraVisibleNonSourceIds = null, restrictedIds = null } = {}) {
  const knownNonSourceIds = new Set();
  if (extraVisibleNonSourceIds) {
    for (const id of extraVisibleNonSourceIds) {
      if (typeof id === "string" && id.trim() && !(restrictedIds && restrictedIds.has(id.trim()))) {
        knownNonSourceIds.add(id.trim());
      }
    }
  }
  for (const key of NON_SOURCE_SNAPSHOT_COLLECTIONS) {
    const rawArr = Array.isArray(snapshot[key]) ? snapshot[key] : [];
    for (const rec of rawArr) {
      if (isRecordRestricted(rec)) continue;
      addRecordIdentifiers(knownNonSourceIds, rec, restrictedIds);
      collectHydratedKnownNonSourceIds(rec, knownNonSourceIds, restrictedIds);
    }
  }
  return knownNonSourceIds;
}

function normalizeEndpointSensitivity(entry) {
  if (
    !entry ||
    typeof entry !== "object" ||
    Array.isArray(entry) ||
    !Object.prototype.hasOwnProperty.call(entry, "projectSensitivity")
  ) {
    return entry;
  }
  const { projectSensitivity, ...rest } = entry;
  if (rest.sensitivity === undefined && projectSensitivity !== undefined) {
    rest.sensitivity = projectSensitivity;
  }
  return rest;
}

export function normalizeProjectSensitivity(record) {
  if (!record || typeof record !== "object") return record;
  let clone = null;
  const ensureClone = () => {
    if (!clone) clone = { ...record };
    return clone;
  };
  if (Object.prototype.hasOwnProperty.call(record, "projectSensitivity")) {
    const next = ensureClone();
    if (next.sensitivity === undefined && next.projectSensitivity !== undefined) {
      next.sensitivity = next.projectSensitivity;
    }
    delete next.projectSensitivity;
  }
  for (const field of RECORD_REFERENCE_FIELDS) {
    const raw = record[field];
    if (raw == null) continue;
    if (Array.isArray(raw)) {
      let changed = false;
      const mapped = raw.map((entry) => {
        const norm = normalizeEndpointSensitivity(entry);
        if (norm !== entry) changed = true;
        return norm;
      });
      if (changed) ensureClone()[field] = mapped;
    } else if (typeof raw === "object") {
      const norm = normalizeEndpointSensitivity(raw);
      if (norm !== raw) ensureClone()[field] = norm;
    }
  }
  return clone ?? record;
}

const SOURCE_SCALAR_FIELDS = [
  "provenanceSource",
  "passageLocator",
  "provenanceLocator",
  "provenanceQuoteHash",
  "quoteHash",
  "provenanceSpeaker",
  "provenanceSpeakerRole",
  "source",
];
const SOURCE_COLLECTION_FIELDS = [
  "sourceReferences",
  "evidenceIds",
  "evidence",
  "sources",
  "_mdSources",
];

/**
 * Fail-closed scrubber that strips all provenance, source-reference, and evidence
 * references from a record when client-mode `source` lookup is incomplete or failed,
 * and filters polymorphic `KbEndpoint` reference fields to entries provably known
 * not to be an unread restricted `Source`.
 */
export function scrubAllSourceReferences(record, knownNonSourceIds = null) {
  if (!record || typeof record !== "object") return record;
  const allowedNonSourceIds =
    knownNonSourceIds instanceof Set
      ? knownNonSourceIds
      : knownNonSourceIds
        ? new Set(knownNonSourceIds)
        : null;
  let clone = null;
  const ensureClone = () => {
    if (!clone) clone = { ...record };
    return clone;
  };

  for (const field of SOURCE_SCALAR_FIELDS) {
    if (record[field] != null) {
      ensureClone()[field] = null;
    }
  }

  for (const field of SOURCE_COLLECTION_FIELDS) {
    const raw = record[field];
    if (raw == null) continue;
    if (Array.isArray(raw)) {
      if (raw.length > 0) ensureClone()[field] = [];
    } else {
      ensureClone()[field] = null;
    }
  }

  for (const field of [...POLYMORPHIC_ENDPOINT_FIELDS, "evidenceRefs"]) {
    const raw = record[field];
    if (raw == null) continue;
    if (Array.isArray(raw)) {
      const filtered = raw.filter((entry) => isKnownNonSourceEntry(entry, allowedNonSourceIds));
      if (filtered.length !== raw.length) {
        ensureClone()[field] = filtered;
      }
    } else if (!isKnownNonSourceEntry(raw, allowedNonSourceIds)) {
      ensureClone()[field] = null;
    }
  }

  if (record.provenance && typeof record.provenance === "object" && !Array.isArray(record.provenance)) {
    const nextProv = { ...record.provenance };
    let changed = false;
    for (const k of ["source", "locator", "quote_hash", "quoteHash", "speaker", "speaker_role", "speakerRole"]) {
      if (nextProv[k] != null) {
        nextProv[k] = null;
        changed = true;
      }
    }
    if (changed) ensureClone().provenance = nextProv;
  }

  if (Array.isArray(record.sourcesSection?.citations) && record.sourcesSection.citations.length > 0) {
    ensureClone().sourcesSection = { ...record.sourcesSection, citations: [] };
  }

  return clone ?? record;
}

function collectHydratedRestrictedIds(record, restrictedIds) {
  if (!record || typeof record !== "object") return;
  const inspect = (entry) => {
    if (entry && typeof entry === "object" && isRecordRestricted(entry)) {
      addRestrictedIdentifiers(restrictedIds, entry);
    }
  };
  for (const field of RECORD_REFERENCE_FIELDS) {
    const raw = record[field];
    if (Array.isArray(raw)) {
      for (const entry of raw) inspect(entry);
    } else if (raw && typeof raw === "object") {
      inspect(raw);
    }
  }
  if (record.connectionsSection && typeof record.connectionsSection === "object") {
    for (const targets of Object.values(record.connectionsSection)) {
      if (Array.isArray(targets)) {
        for (const entry of targets) inspect(entry);
      }
    }
  }
  if (Array.isArray(record.sourcesSection?.citations)) {
    for (const cit of record.sourcesSection.citations) {
      if (Array.isArray(cit?.sources)) {
        for (const entry of cit.sources) inspect(entry);
      }
    }
  }
}

function isRestrictedRefEntry(val, restrictedIds) {
  if (typeof val === "string") {
    const trimmed = val.trim();
    if (!trimmed) return false;
    if (restrictedIds.has(trimmed)) return true;
    const stem = extractLegacyTargetStem(trimmed);
    return stem.length > 0 && restrictedIds.has(stem);
  }
  if (val && typeof val === "object") {
    if (isRecordRestricted(val)) return true;
    const tid = idOf(val);
    if (tid.length > 0 && restrictedIds.has(tid)) return true;
    const p = pathOf(val);
    if (p.length > 0) {
      if (restrictedIds.has(p)) return true;
      const stem = extractLegacyTargetStem(p);
      if (stem.length > 0 && restrictedIds.has(stem)) return true;
    }
    return false;
  }
  return false;
}

export function stripRestrictedReferences(record, restrictedIds = new Set()) {
  if (!record || typeof record !== "object") return record;
  let clone = null;
  const ensureClone = () => {
    if (!clone) clone = { ...record };
    return clone;
  };

  if (Object.prototype.hasOwnProperty.call(record, "projectSensitivity")) {
    const next = ensureClone();
    if (next.sensitivity === undefined && next.projectSensitivity !== undefined) {
      next.sensitivity = next.projectSensitivity;
    }
    delete next.projectSensitivity;
  }

  for (const field of RECORD_REFERENCE_FIELDS) {
    const raw = record[field];
    if (raw == null) continue;
    if (Array.isArray(raw)) {
      let changed = false;
      const filtered = [];
      for (const entry of raw) {
        if (isRestrictedRefEntry(entry, restrictedIds)) {
          changed = true;
          continue;
        }
        const normalized = normalizeEndpointSensitivity(entry);
        if (normalized !== entry) changed = true;
        filtered.push(normalized);
      }
      if (changed) {
        ensureClone()[field] = filtered;
      }
    } else if (isRestrictedRefEntry(raw, restrictedIds)) {
      ensureClone()[field] = null;
    } else {
      const normalized = normalizeEndpointSensitivity(raw);
      if (normalized !== raw) {
        ensureClone()[field] = normalized;
      }
    }
  }

  for (const scalarField of ["provenanceSource", "source"]) {
    if (typeof record[scalarField] === "string" && isRestrictedRefEntry(record[scalarField], restrictedIds)) {
      ensureClone()[scalarField] = null;
    }
  }

  if (
    record.provenance &&
    typeof record.provenance === "object" &&
    typeof record.provenance.source === "string" &&
    isRestrictedRefEntry(record.provenance.source, restrictedIds)
  ) {
    ensureClone().provenance = { ...record.provenance, source: null };
  }

  if (Array.isArray(record._mdConnections)) {
    const filtered = record._mdConnections.filter(
      (conn) => !(conn && typeof conn.target === "string" && isRestrictedRefEntry(conn.target, restrictedIds)),
    );
    if (filtered.length !== record._mdConnections.length) {
      ensureClone()._mdConnections = filtered;
    }
  }

  if (record.connections && typeof record.connections === "object" && !Array.isArray(record.connections)) {
    let changed = false;
    const nextConnections = {};
    for (const [rel, targets] of Object.entries(record.connections)) {
      if (Array.isArray(targets)) {
        const filtered = targets.filter((t) => !isRestrictedRefEntry(t, restrictedIds));
        if (filtered.length !== targets.length) changed = true;
        nextConnections[rel] = filtered;
      } else if (isRestrictedRefEntry(targets, restrictedIds)) {
        changed = true;
        nextConnections[rel] = null;
      } else {
        nextConnections[rel] = targets;
      }
    }
    if (changed) ensureClone().connections = nextConnections;
  }

  if (record.connectionsSection && typeof record.connectionsSection === "object") {
    let changed = false;
    const nextSection = {};
    for (const [rel, targets] of Object.entries(record.connectionsSection)) {
      if (Array.isArray(targets)) {
        const filtered = targets.filter((t) => !isRestrictedRefEntry(t, restrictedIds));
        if (filtered.length !== targets.length) changed = true;
        nextSection[rel] = filtered;
      } else {
        nextSection[rel] = targets;
      }
    }
    if (changed) ensureClone().connectionsSection = nextSection;
  }

  if (Array.isArray(record.sourcesSection?.citations)) {
    const filtered = record.sourcesSection.citations.filter((cit) => {
      if (!cit || typeof cit !== "object") return true;
      if (typeof cit.recordedLink === "string" && isRestrictedRefEntry(cit.recordedLink, restrictedIds)) {
        return false;
      }
      if (Array.isArray(cit.sources) && cit.sources.some((s) => isRestrictedRefEntry(s, restrictedIds))) {
        return false;
      }
      return true;
    });
    if (filtered.length !== record.sourcesSection.citations.length) {
      ensureClone().sourcesSection = { ...record.sourcesSection, citations: filtered };
    }
  }

  return clone ?? record;
}

/**
 * Returns a non-mutating client-safe copy of `snapshot` with all restricted-sensitivity
 * records removed and all references to restricted record IDs scrubbed from remaining records.
 * Preserves raw truncation disclosure (`truncatedRoots`) and records non-sensitive
 * `redactedPkOwnerIds` for public entities whose primary-key attribute was redacted.
 */
export function filterSnapshotForClient(snapshot = {}, opts = {}) {
  const effectiveSelectedProducts = normalizeSelectedProducts(
    opts.selectedProduct ?? snapshot.selectedProduct ?? opts.thinIceReport?.selectedProduct ?? null,
    opts.selectedProducts ?? snapshot.selectedProducts ?? opts.thinIceReport?.selectedProducts ?? null,
  );
  const registeredProducts = opts.registeredProducts ?? snapshot.registeredProducts ?? [];
  const filterByProduct = (arr, scope) =>
    scope && scope.length > 0
      ? (arr ?? []).filter((r) => inSelectedProductScope(r, scope, registeredProducts))
      : (arr ?? []);

  const restrictedIds = new Set();
  if (opts.extraRestrictedIds) {
    for (const id of opts.extraRestrictedIds) {
      if (typeof id === "string" && id.trim()) restrictedIds.add(id.trim());
    }
  }
  const redactAllSources = Boolean(opts.redactAllSources);
  let restrictedOmittedCount = 0;

  for (const key of SNAPSHOT_COLLECTIONS) {
    const rawArr = Array.isArray(snapshot[key]) ? snapshot[key] : [];
    for (const rec of rawArr) {
      if (isRecordRestricted(rec)) {
        addRestrictedIdentifiers(restrictedIds, rec);
      } else {
        collectHydratedRestrictedIds(rec, restrictedIds);
      }
    }
    for (const rec of filterByProduct(rawArr, effectiveSelectedProducts)) {
      if (isRecordRestricted(rec)) {
        restrictedOmittedCount++;
      }
    }
  }

  // Record public owner entity IDs whose PK attribute was redacted so buildLogicalDataModel
  // suppresses false-positive MISSING_PK without exposing the restricted PK attribute itself.
  // Scope to attributes inside the active product scope so out-of-scope restricted PKs never
  // suppress a genuine MISSING_PK on a shared entity.
  const redactedPkOwnerIds = new Set();
  for (const attr of filterByProduct(
    Array.isArray(snapshot.attributes) ? snapshot.attributes : [],
    effectiveSelectedProducts,
  )) {
    if (!isRecordRestricted(attr)) continue;
    if (!PK_KEY_ROLES.has(normLower(attr.keyRole))) continue;
    for (const ownerId of linkedIds(attr, "ownerIds", "owner")) {
      if (ownerId && !restrictedIds.has(ownerId)) {
        redactedPkOwnerIds.add(ownerId);
      }
    }
  }
  const sortedRedactedPkOwners = [...redactedPkOwnerIds].sort((a, b) => a.localeCompare(b));

  const knownNonSourceIds = redactAllSources
    ? buildKnownNonSourceIds(snapshot, {
        extraVisibleNonSourceIds: opts.extraVisibleNonSourceIds,
        restrictedIds,
      })
    : null;

  const rawTruncatedRoots = extractTruncatedRoots(snapshot, opts);
  const clientSnapshot = {
    ...snapshot,
    truncatedRoots: rawTruncatedRoots,
    redactedPkOwnerIds: sortedRedactedPkOwners,
  };
  for (const key of SNAPSHOT_COLLECTIONS) {
    const rawArr = Array.isArray(snapshot[key]) ? snapshot[key] : [];
    clientSnapshot[key] = rawArr
      .filter((rec) => !isRecordRestricted(rec))
      .map((rec) => {
        const stripped = stripRestrictedReferences(rec, restrictedIds);
        return redactAllSources ? scrubAllSourceReferences(stripped, knownNonSourceIds) : stripped;
      });
  }

  return {
    snapshot: clientSnapshot,
    restrictedIds,
    restrictedOmittedCount,
    redactedPkOwnerIds: sortedRedactedPkOwners,
    ...(redactAllSources ? { redactAllSources: true, knownNonSourceIds } : {}),
  };
}

/**
 * Builds a bounded, deterministic JSON `JudgePacket` for Stage 2 isolated Agent-as-Judge
 * evaluation, preserving SPEC-0135 R1 separation between authored truth, deterministic
 * audit findings, and explicit truncation bounds.
 */
export function buildJudgePacket(snapshot = {}, opts = {}) {
  const maxFindings = opts.maxFindings ?? 50;
  const maxItems = opts.maxItems ?? 40;
  const maxClaims = opts.maxClaims ?? 60;
  const maxRules = opts.maxRules ?? 40;
  const maxChecks = opts.maxChecks ?? 40;
  const maxHypothesisGroups = opts.maxHypothesisGroups ?? 25;
  const audience = normalizeAudience(opts.audience);

  const requestedSelectedProducts = normalizeSelectedProducts(
    opts.selectedProduct ?? snapshot.selectedProduct ?? opts.thinIceReport?.selectedProduct ?? null,
    opts.selectedProducts ?? snapshot.selectedProducts ?? opts.thinIceReport?.selectedProducts ?? null,
  );
  const requestedSelectedProduct =
    requestedSelectedProducts && requestedSelectedProducts.length === 1
      ? requestedSelectedProducts[0]
      : (opts.selectedProduct ?? snapshot.selectedProduct ?? opts.thinIceReport?.selectedProduct ?? null);
  const registeredProducts = opts.registeredProducts ?? snapshot.registeredProducts ?? [];

  const filterByProduct = (arr, scope) =>
    scope && scope.length > 0
      ? (arr ?? []).filter((r) => inSelectedProductScope(r, scope, registeredProducts))
      : (arr ?? []);

  let restrictedIds = new Set();
  let restrictedOmittedCount = 0;
  let redactAllSources = false;
  let knownNonSourceIds = null;
  let effectiveSnapshot = snapshot;
  let report;

  if (audience === "client") {
    const canReuseClientReport =
      Boolean(opts.clientFilter) &&
      opts.clientFilter.snapshot === snapshot &&
      Boolean(opts.thinIceReport);
    if (canReuseClientReport) {
      effectiveSnapshot = opts.clientFilter.snapshot;
      restrictedIds = opts.clientFilter.restrictedIds ?? new Set();
      restrictedOmittedCount = opts.clientFilter.restrictedOmittedCount ?? 0;
      redactAllSources = Boolean(opts.clientFilter.redactAllSources || opts.redactAllSources);
      knownNonSourceIds = redactAllSources
        ? (opts.clientFilter.knownNonSourceIds ??
            buildKnownNonSourceIds(effectiveSnapshot, {
              extraVisibleNonSourceIds: opts.extraVisibleNonSourceIds,
              restrictedIds,
            }))
        : null;
      report = opts.thinIceReport;
    } else {
      const filtered = filterSnapshotForClient(snapshot, {
        ...opts,
        selectedProduct: requestedSelectedProduct,
        selectedProducts: requestedSelectedProducts,
        registeredProducts,
      });
      effectiveSnapshot = filtered.snapshot;
      restrictedIds = filtered.restrictedIds;
      restrictedOmittedCount = filtered.restrictedOmittedCount;
      redactAllSources = Boolean(filtered.redactAllSources);
      knownNonSourceIds = filtered.knownNonSourceIds ?? null;
      // Never reuse an unfiltered opts.thinIceReport for client packets; always audit the filtered snapshot.
      report = buildThinIceReport(effectiveSnapshot, {
        ...opts,
        selectedProduct: requestedSelectedProduct,
        selectedProducts: requestedSelectedProducts,
        registeredProducts,
      });
    }
  } else {
    report =
      opts.thinIceReport ??
      buildThinIceReport(snapshot, {
        ...opts,
        selectedProduct: requestedSelectedProduct,
        selectedProducts: requestedSelectedProducts,
        registeredProducts,
      });
  }

  const effectiveScope = normalizeSelectedProducts(
    report.selectedProduct,
    report.selectedProducts ?? requestedSelectedProducts,
  );
  const selectedProduct = report.selectedProduct;
  const scopeFilter = (arr) => filterByProduct(arr, effectiveScope);

  const scopedItems = scopeFilter(effectiveSnapshot.items);
  const scopedClaims = scopeFilter(effectiveSnapshot.claims);
  const scopedRules = scopeFilter(effectiveSnapshot.rules);
  const scopedChecks = scopeFilter(effectiveSnapshot.checks);

  // Focus-aware prioritization before truncating packet bounds.
  const rawFocus =
    typeof (opts.focus ?? opts.question) === "string"
      ? String(opts.focus ?? opts.question).trim()
      : "";
  const focusLower = rawFocus.toLowerCase();
  const focusTokens = focusLower
    ? focusLower
        .split(/[\s,;/|]+/)
        .map((t) => t.trim())
        .filter((t) => t.length >= 2)
    : [];

  const focusScore = (...fields) => {
    if (!focusLower) return 0;
    const hay = fields
      .flatMap((v) => (Array.isArray(v) ? v : [v]))
      .filter((v) => v != null && v !== "")
      .map((v) => String(v).toLowerCase())
      .join(" ");
    if (!hay) return 0;
    let score = 0;
    if (hay.includes(focusLower)) score += 100;
    for (const tok of focusTokens) {
      if (hay.includes(tok)) score += 10;
    }
    return score;
  };
  const focusTier = (score) => (score >= 100 ? 2 : score > 0 ? 1 : 0);

  const focusedIds = new Set();
  if (focusLower) {
    for (const item of scopedItems) {
      if (focusScore(idOf(item), labelOf(item), item.subkind, item.summary) > 0) {
        focusedIds.add(idOf(item));
      }
    }
    // Include child items (e.g., steps) belonging to focused workflows/parents.
    for (const item of scopedItems) {
      if (linkedIds(item, "parentIds", "parent").some((pid) => focusedIds.has(pid))) {
        focusedIds.add(idOf(item));
      }
    }
    for (const rule of scopedRules) {
      if (focusScore(idOf(rule), labelOf(rule), rule.rulebook, rule.category) > 0) {
        focusedIds.add(idOf(rule));
      }
    }
    for (const claim of scopedClaims) {
      if (focusScore(idOf(claim), labelOf(claim), claim.statement, claim.optionGroup) > 0) {
        focusedIds.add(idOf(claim));
      }
    }
    for (const check of scopedChecks) {
      if (focusScore(idOf(check), labelOf(check), check.formalSpecRef) > 0) {
        focusedIds.add(idOf(check));
      }
    }
  }

  const isAllowedSyntheticFindingRef = (ref) => {
    if (typeof ref !== "string") return false;
    const trimmed = ref.trim();
    return trimmed.startsWith("locator_scheme:") || trimmed.startsWith("option_group:");
  };
  const isAllowedClientFindingRef = (ref, finding) => {
    if (typeof ref !== "string" || !ref.trim()) return true;
    const trimmed = ref.trim();
    if (restrictedIds.has(trimmed)) return false;
    if (!redactAllSources) return true;
    if (finding?.code === "TRUNCATED_READ") return true;
    if (isAllowedSyntheticFindingRef(trimmed)) return true;
    return isKnownNonSourceId(trimmed, knownNonSourceIds);
  };

  const visibleFindings = [];
  let omittedFindingsCount = 0;
  for (const f of report.findings) {
    if (audience === "client" && f.subjectRef && !isAllowedClientFindingRef(f.subjectRef, f)) {
      omittedFindingsCount++;
      continue;
    }
    if (
      audience === "client" &&
      Array.isArray(f.evidenceRefs) &&
      f.evidenceRefs.some((ref) => !isAllowedClientFindingRef(ref, f))
    ) {
      visibleFindings.push({
        ...f,
        evidenceRefs: f.evidenceRefs.filter((ref) => isAllowedClientFindingRef(ref, f)),
      });
    } else {
      visibleFindings.push(f);
    }
  }
  const findingFocusScore = (f) => {
    if (!focusLower) return 0;
    let score = focusScore(f.subjectRef, f.message, f.code, f.evidenceRefs, f.details?.optionGroup);
    if (focusedIds.has(f.subjectRef) || (f.evidenceRefs ?? []).some((ref) => focusedIds.has(ref))) {
      score += 50;
    }
    return score;
  };
  visibleFindings.sort((a, b) => {
    if (focusLower) {
      const tierDiff = focusTier(findingFocusScore(b)) - focusTier(findingFocusScore(a));
      if (tierDiff !== 0) return tierDiff;
    }
    return compareFlags(a, b);
  });

  // Prioritize IDs referenced in deterministic findings so bounded packets keep high-signal records.
  const priorityIds = new Set();
  for (const f of visibleFindings.slice(0, maxFindings)) {
    if (f.subjectRef) priorityIds.add(f.subjectRef);
    for (const ref of f.evidenceRefs) priorityIds.add(ref);
  }

  const boundSlice = (records, limit, project, scoreFn = null) => {
    const sorted = [...records].sort((a, b) => {
      if (focusLower && scoreFn) {
        const tierDiff = focusTier(scoreFn(b)) - focusTier(scoreFn(a));
        if (tierDiff !== 0) return tierDiff;
      }
      const ap = priorityIds.has(idOf(a)) ? 0 : 1;
      const bp = priorityIds.has(idOf(b)) ? 0 : 1;
      if (ap !== bp) return ap - bp;
      return idOf(a).localeCompare(idOf(b));
    });
    const sliced = sorted.slice(0, Math.max(0, limit)).map(project);
    return {
      rows: sliced,
      meta: {
        included: sliced.length,
        total: sorted.length,
        truncated: sliced.length < sorted.length,
      },
    };
  };

  const boundedFindings = visibleFindings.slice(0, Math.max(0, maxFindings));
  const findingsMeta = {
    included: boundedFindings.length,
    total: visibleFindings.length,
    truncated: boundedFindings.length < visibleFindings.length,
  };

  const itemsSlice = boundSlice(
    scopedItems,
    maxItems,
    (i) => ({
      id: idOf(i),
      kind: i.kind ?? null,
      subkind: i.subkind ?? null,
      name: labelOf(i),
      surfaceKind: i.surfaceKind ?? null,
      status: i.status ?? null,
      sensitivity: i.sensitivity ?? null,
      actor: i.actor ?? null,
      order: i.order ?? null,
      enforcesIds: linkedIds(i, "enforcesIds", "enforces"),
      parentIds: linkedIds(i, "parentIds", "parent"),
      notePath: pathOf(i) || null,
    }),
    (i) =>
      focusScore(idOf(i), labelOf(i), i.subkind, i.summary, linkedIds(i, "parentIds", "parent")) +
      (focusedIds.has(idOf(i)) ? 50 : 0),
  );

  const rawQuoteResults =
    opts.quoteResults ??
    opts.quoteVerification?.results ??
    snapshot.quoteResults ??
    null;
  const quoteStatusByPathId = new Map();
  const quoteStatusById = new Map();
  if (Array.isArray(rawQuoteResults)) {
    for (const entry of rawQuoteResults) {
      if (!entry || typeof entry !== "object") continue;
      const status = typeof entry.status === "string" && entry.status.trim() ? entry.status.trim() : null;
      if (!status) continue;
      const eid = typeof entry.id === "string" ? entry.id.trim() : "";
      const efile = normalizePath(entry.file ?? entry.notePath ?? "");
      if (efile && eid) quoteStatusByPathId.set(`${efile}|${eid}`, status);
      if (eid && !quoteStatusById.has(eid)) quoteStatusById.set(eid, status);
    }
  } else if (rawQuoteResults instanceof Map) {
    for (const [k, v] of rawQuoteResults.entries()) {
      const status = typeof v === "string" ? v : v?.status;
      if (typeof status === "string" && status.trim()) quoteStatusById.set(String(k), status.trim());
    }
  } else if (rawQuoteResults && typeof rawQuoteResults === "object") {
    for (const [k, v] of Object.entries(rawQuoteResults)) {
      const status = typeof v === "string" ? v : v?.status;
      if (typeof status === "string" && status.trim()) quoteStatusById.set(k, status.trim());
    }
  }

  const resolveClaimQuoteStatus = (c) => {
    const cid = idOf(c);
    const cpath = pathOf(c);
    if (cpath && cid && quoteStatusByPathId.has(`${cpath}|${cid}`)) {
      return quoteStatusByPathId.get(`${cpath}|${cid}`);
    }
    if (cid && quoteStatusById.has(cid)) {
      return quoteStatusById.get(cid);
    }
    if (typeof c.quoteVerificationStatus === "string" && c.quoteVerificationStatus.trim()) {
      return c.quoteVerificationStatus.trim();
    }
    if (typeof c.quoteStatus === "string" && c.quoteStatus.trim()) {
      return c.quoteStatus.trim();
    }
    if (c.quoteVerified === true) return "verified";
    if (c.quoteVerified === false) return "mismatch";
    return null;
  };

  const claimsSlice = boundSlice(
    scopedClaims,
    maxClaims,
    (c) => ({
      id: idOf(c),
      kind: c.kind ?? null,
      subkind: c.subkind ?? null,
      headline: labelOf(c),
      statement: c.statement ?? null,
      predicate: c.predicate ?? null,
      status: c.status ?? null,
      severity: c.severity ?? null,
      sensitivity: c.sensitivity ?? null,
      optionGroup: c.optionGroup ?? null,
      provenanceSource: c.provenanceSource ?? null,
      passageLocator: c.passageLocator ?? null,
      provenanceQuoteHash: c.provenanceQuoteHash ?? null,
      quoteStatus: resolveClaimQuoteStatus(c),
      subjectIds: linkedIds(c, "subjectIds", "subjects"),
      objectIds: linkedIds(c, "objectIds", "objects"),
      evidenceIds: linkedIds(c, "evidenceIds", "evidence"),
      notePath: pathOf(c) || null,
    }),
    (c) => {
      const refs = [
        ...linkedIds(c, "subjectIds", "subjects"),
        ...linkedIds(c, "objectIds", "objects"),
      ];
      return (
        focusScore(idOf(c), labelOf(c), c.statement, c.optionGroup, refs) +
        (focusedIds.has(idOf(c)) || refs.some((r) => focusedIds.has(r)) ? 50 : 0)
      );
    },
  );

  const rulesSlice = boundSlice(
    scopedRules,
    maxRules,
    (r) => ({
      id: idOf(r),
      ruleKind: r.ruleKind ?? null,
      title: labelOf(r),
      severity: r.severity ?? null,
      sensitivity: r.sensitivity ?? null,
      appliesToSurfaceKinds: listOfStrings(r.appliesToSurfaceKinds),
      confirmationStatus: r.confirmationStatus ?? null,
      notePath: pathOf(r) || null,
    }),
    (r) =>
      focusScore(idOf(r), labelOf(r), r.rulebook, r.category, linkedIds(r, "appliesToIds", "appliesTo")) +
      (focusedIds.has(idOf(r)) ? 50 : 0),
  );

  const checksSlice = boundSlice(
    scopedChecks,
    maxChecks,
    (c) => ({
      id: idOf(c),
      checkKind: c.checkKind ?? null,
      title: labelOf(c),
      evalStatus: c.evalStatus ?? null,
      sensitivity: c.sensitivity ?? null,
      latestRun: c.latestRun ?? null,
      verifiedCommit: c.verifiedCommit ?? null,
      formalSpecRef: c.formalSpecRef ?? null,
      codeRefs: listOfStrings(c.codeRefs),
      subjectIds: linkedIds(c, "subjectIds", "subjects"),
      verifiesIds: linkedIds(c, "verifiesIds", "verifies"),
      notePath: pathOf(c) || null,
    }),
    (c) => {
      const refs = [
        ...linkedIds(c, "subjectIds", "subjects"),
        ...linkedIds(c, "verifiesIds", "verifies"),
      ];
      return (
        focusScore(idOf(c), labelOf(c), c.formalSpecRef, refs) +
        (focusedIds.has(idOf(c)) || refs.some((r) => focusedIds.has(r)) ? 50 : 0)
      );
    },
  );

  // Focus-prioritize invariantRows and hypothesisGroups BEFORE slicing to packet bounds.
  const allInvariantRows = report.layers.invariantCoverage.rows;
  const orderedInvariantRows = focusLower
    ? [...allInvariantRows].sort((a, b) => {
        const aScore =
          focusScore(a.ruleId, a.title, a.rulebook, a.missingSurfaces) +
          (focusedIds.has(a.ruleId) ? 50 : 0);
        const bScore =
          focusScore(b.ruleId, b.title, b.rulebook, b.missingSurfaces) +
          (focusedIds.has(b.ruleId) ? 50 : 0);
        return focusTier(bScore) - focusTier(aScore);
      })
    : allInvariantRows;

  const allHypothesisGroups = report.layers.hypothesisArena.groups;
  const orderedHypothesisGroups = focusLower
    ? [...allHypothesisGroups].sort((a, b) => {
        const groupFocusScore = (g) =>
          focusScore(
            g.optionGroup,
            g.options.flatMap((o) => [o.id, o.name]),
            g.decisions.flatMap((d) => [idOf(d), labelOf(d)]),
            g.openTensions.flatMap((t) => [idOf(t), labelOf(t)]),
          );
        return focusTier(groupFocusScore(b)) - focusTier(groupFocusScore(a));
      })
    : allHypothesisGroups;
  const slicedHypothesisGroups = orderedHypothesisGroups
    .slice(0, Math.max(0, maxHypothesisGroups))
    .map((g) => ({
      optionGroup: g.optionGroup,
      optionCount: g.options.length,
      openTensionCount: g.openTensions.length,
      decisionCount: g.decisions.length,
    }));
  const hypothesisGroupsMeta = {
    included: slicedHypothesisGroups.length,
    total: allHypothesisGroups.length,
    truncated: slicedHypothesisGroups.length < allHypothesisGroups.length,
  };

  const bounds = {
    findings: findingsMeta,
    items: itemsSlice.meta,
    claims: claimsSlice.meta,
    rules: rulesSlice.meta,
    checks: checksSlice.meta,
    hypothesisGroups: hypothesisGroupsMeta,
  };

  const packetTruncated = Object.values(bounds).some((b) => b.truncated);
  const clientRedactionIncomplete =
    audience === "client" && Boolean(opts.clientFilter?.redactAllSources || opts.redactAllSources);

  return {
    meta: {
      schemaVersion: 1,
      focus: opts.focus ?? opts.question ?? null,
      audience,
      restrictedOmittedCount,
      restrictedOmittedFindingsCount: omittedFindingsCount,
      ...(clientRedactionIncomplete ? { clientRedactionIncomplete: true } : {}),
      selectedProduct,
      selectedProducts: effectiveScope,
      readTruncated: report.truncated,
      truncatedRoots: report.truncatedRoots,
      packetTruncated,
      bounds,
    },
    deterministicAudit: {
      status: report.status,
      counts: report.counts,
      findings: boundedFindings,
    },
    coverageSummary: {
      invariants: report.layers.invariantCoverage.summary,
      invariantRows: orderedInvariantRows.slice(0, Math.max(0, maxRules)).map((r) => ({
        ruleId: r.ruleId,
        title: r.title,
        severity: r.severity,
        coverageStatus: r.coverageStatus,
        missingSurfaces: r.missingSurfaces,
        unverifiedByChecks: r.unverifiedByChecks,
      })),
      totalHypothesisGroups: allHypothesisGroups.length,
      hypothesisGroups: slicedHypothesisGroups,
    },
    authoredSummary: {
      items: itemsSlice.rows,
      claims: claimsSlice.rows,
      rules: rulesSlice.rows,
      checks: checksSlice.rows,
    },
    epistemicContract: {
      authoredTruthSeparateFromComputedFlags: true,
      citeOnlyProvidedIdsOrPassages: true,
      discloseTruncation: report.truncated || packetTruncated,
    },
  };
}
