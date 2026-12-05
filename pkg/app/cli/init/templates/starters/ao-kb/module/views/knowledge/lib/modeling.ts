/**
 * TypeScript wrapper for AO KB deterministic modeling & inquiry builders (SPEC-0144 v5).
 *
 * Re-exports the browser-safe runtime from `./modeling-core.mjs` (co-located inside
 * `views/knowledge/lib/` so Rhizome's custom-view bundler resolves it cleanly) with
 * rich TypeScript types for all 6 YAML RECORD types and computed audit outputs.
 */
// @ts-ignore -- plain browser-safe .mjs module shared with Node scripts
import * as core from "./modeling-core.mjs";
import { readVaultText } from "./passage.ts";
import type { ReadText } from "./passage.ts";

export type CanonicalPredicate =
  | "supports"
  | "challenges"
  | "contradicts"
  | "supersedes"
  | "refines"
  | "falsifies"
  | "annotates"
  | "blocks"
  | "resolves"
  | "chooses"
  | "rejects"
  | "competes_with"
  | "enforces"
  | "violates"
  | "depends_on"
  | "maps_to"
  | "owns"
  | "triggers"
  | "implements"
  | "verifies";

export type ItemKind =
  | "workflow"
  | "step"
  | "component"
  | "contract"
  | "entity"
  | "behavior"
  | "state"
  | "event"
  | "command"
  | "policy"
  | "option"
  | "actor";

export type ClaimKind =
  | "assertion"
  | "hypothesis"
  | "tension"
  | "decision"
  | "specimen"
  | "falsifier"
  | "relation";

export type RuleKind =
  | "invariant"
  | "hard_requirement"
  | "business_rule"
  | "review_rule"
  | "mapping_rule"
  | "guardrail"
  | "ux_constraint"
  | "modeling_convention";

export type CheckKind =
  | "eval"
  | "falsifier"
  | "reconciliation"
  | "unit_test"
  | "integration_test"
  | "property_test"
  | "tla_proof";

export type Severity = "critical" | "high" | "medium" | "low";

export interface NodeRef {
  ref?: string;
  notePath?: string;
  fragment?: string | null;
  kind?: string;
  nodeId?: string;
  typeName?: string | null;
  structuralFingerprint?: string | null;
}

export interface KbEndpointRef {
  aoId?: string | null;
  id?: string | null;
  title?: string | null;
  name?: string | null;
  ref?: NodeRef | null;
}

export interface KbRecordBase {
  id?: string;
  aoId?: string | null;
  products?: string[] | null;
  notePath?: string | null;
  path?: string | null;
  ref?: NodeRef | null;
  [extra: string]: unknown;
}

export interface KbItemRow extends KbRecordBase {
  kind?: string | null;
  subkind?: string | null;
  name?: string | null;
  summary?: string | null;
  surfaceKind?: string | null;
  mode?: string | null;
  order?: number | null;
  status?: string | null;
  maturity?: string | null;
  horizon?: string | null;
  owner?: string | null;
  actor?: string | null;
  protocol?: string | null;
  direction?: string | null;
  authScheme?: string | null;
  autonomy?: string | null;
  humanGate?: string | null;
  canonicalKey?: string | null;
  lifecycleStates?: string[] | null;
  formalSpecRefs?: string[] | null;
  guidanceRefs?: string[] | null;
  codeRefs?: string[] | null;
  tags?: string[] | null;
  sensitivity?: string | null;
  parentIds?: string[] | null;
  parent?: Array<string | KbEndpointRef> | null;
  conceptIds?: string[] | null;
  concept?: Array<string | KbEndpointRef> | null;
  handledByIds?: string[] | null;
  handledBy?: Array<string | KbEndpointRef> | null;
  dependsOnIds?: string[] | null;
  dependsOn?: Array<string | KbEndpointRef> | null;
  enforcesIds?: string[] | null;
  enforces?: Array<string | KbEndpointRef> | null;
  governedByIds?: string[] | null;
  governedBy?: Array<string | KbEndpointRef> | null;
  automatesIds?: string[] | null;
  automates?: Array<string | KbEndpointRef> | null;
  carriesIds?: string[] | null;
  carries?: Array<string | KbEndpointRef> | null;
}

export interface KbClaimRow extends KbRecordBase {
  kind?: string | null;
  subkind?: string | null;
  headline?: string | null;
  statement?: string | null;
  predicate?: string | null;
  status?: string | null;
  confidence?: string | null;
  attestation?: string | null;
  severity?: string | null;
  priority?: string | null;
  horizon?: string | null;
  optionGroup?: string | null;
  decidedOn?: string | null;
  deciders?: string[] | null;
  reopeningCondition?: string | null;
  observed?: string | null;
  expected?: string | null;
  codeRefs?: string[] | null;
  sensitivity?: string | null;
  provenanceSource?: string | null;
  passageLocator?: string | null;
  provenanceQuoteHash?: string | null;
  provenanceSpeaker?: string | null;
  provenanceSpeakerRole?: string | null;
  provenanceExtractedBy?: string | null;
  quoteVerified?: boolean;
  quoteVerificationStatus?: string | null;
  subjectIds?: string[] | null;
  subjects?: Array<string | KbEndpointRef> | null;
  objectIds?: string[] | null;
  objects?: Array<string | KbEndpointRef> | null;
  evidenceIds?: string[] | null;
  evidence?: Array<string | KbEndpointRef> | null;
}

export interface KbRuleRow extends KbRecordBase {
  ruleKind?: string | null;
  title?: string | null;
  rulebook?: string | null;
  category?: string | null;
  severity?: string | null;
  condition?: string | null;
  action?: string | null;
  exception?: string | null;
  confirmationStatus?: string | null;
  appliesToSurfaceKinds?: string[] | null;
  sourceField?: string | null;
  targetField?: string | null;
  codeRefs?: string[] | null;
  sensitivity?: string | null;
  appliesToIds?: string[] | null;
  appliesTo?: Array<string | KbEndpointRef> | null;
  sourceSystemIds?: string[] | null;
  sourceSystems?: Array<string | KbEndpointRef> | null;
  targetSystemIds?: string[] | null;
  targetSystems?: Array<string | KbEndpointRef> | null;
}

export interface KbAttributeRow extends KbRecordBase {
  name?: string | null;
  summary?: string | null;
  dataType?: string | null;
  cardinality?: string | null;
  keyRole?: string | null;
  nullable?: boolean | null;
  sensitivity?: string | null;
  sourceSystems?: string[] | null;
  sourceColumns?: string[] | null;
  ownerIds?: string[] | null;
  owner?: Array<string | KbEndpointRef> | null;
  referencesEntityIds?: string[] | null;
  referencesEntity?: Array<string | KbEndpointRef> | null;
}

export interface KbTransitionRow extends KbRecordBase {
  transitionKind?: string | null;
  name?: string | null;
  guard?: string | null;
  effect?: string | null;
  sensitivity?: string | null;
  behaviorIds?: string[] | null;
  behavior?: Array<string | KbEndpointRef> | null;
  fromStateIds?: string[] | null;
  fromState?: Array<string | KbEndpointRef> | null;
  eventIds?: string[] | null;
  event?: Array<string | KbEndpointRef> | null;
  toStateIds?: string[] | null;
  toState?: Array<string | KbEndpointRef> | null;
  emittedByIds?: string[] | null;
  emittedBy?: Array<string | KbEndpointRef> | null;
  handledByIds?: string[] | null;
  handledBy?: Array<string | KbEndpointRef> | null;
  enforcesIds?: string[] | null;
  enforces?: Array<string | KbEndpointRef> | null;
}

export interface KbCheckRow extends KbRecordBase {
  checkKind?: string | null;
  title?: string | null;
  method?: string | null;
  graderKind?: string | null;
  metric?: string | null;
  targetBar?: string | null;
  observed?: string | null;
  score?: string | null;
  evalStatus?: string | null;
  latestRun?: string | null;
  verifiedCommit?: string | null;
  formalSpecRef?: string | null;
  codeRefs?: string[] | null;
  sensitivity?: string | null;
  subjectIds?: string[] | null;
  subjects?: Array<string | KbEndpointRef> | null;
  verifiesIds?: string[] | null;
  verifies?: Array<string | KbEndpointRef> | null;
  evidenceIds?: string[] | null;
  evidence?: Array<string | KbEndpointRef> | null;
}

export interface KbAssertionRow extends KbRecordBase {
  title?: string | null;
  headline?: string | null;
  abstract?: string | null;
  kind?: string | null;
  confidence?: string | null;
  attestation?: string | null;
  status?: string | null;
  sensitivity?: string | null;
  provenanceSource?: string | null;
  provenanceLocator?: string | null;
  provenanceQuoteHash?: string | null;
  quoteVerified?: boolean;
  quoteVerificationStatus?: string | null;
  supportsRows?: string[] | null;
  contradictsRows?: string[] | null;
  frontmatterSupports?: string[] | null;
  frontmatterRefines?: string[] | null;
  frontmatterContradicts?: string[] | null;
  frontmatterResolves?: string[] | null;
  frontmatterSupersedes?: string[] | null;
  concepts?: Array<{ aoId?: string | null; name?: string | null; path?: string | null }> | null;
  sourcesSection?: {
    citations?: Array<{
      recordedLink?: string | null;
      sources?: Array<{ aoId?: string | null; path?: string | null }> | null;
    }> | null;
  } | null;
  connectionsSection?: {
    supports?: Array<{ aoId?: string | null; path?: string | null }> | null;
    refines?: Array<{ aoId?: string | null; path?: string | null }> | null;
    grounds?: Array<{ aoId?: string | null; path?: string | null }> | null;
    exemplifies?: Array<{ aoId?: string | null; path?: string | null }> | null;
    implements?: Array<{ aoId?: string | null; path?: string | null }> | null;
    contradicts?: Array<{ aoId?: string | null; path?: string | null }> | null;
  } | null;
}

export interface KbConceptRow extends KbRecordBase {
  title?: string | null;
  name?: string | null;
  headline?: string | null;
  abstract?: string | null;
  aliases?: string[] | null;
  tags?: string[] | null;
}

export interface KbConflictRow extends KbRecordBase {
  title?: string | null;
  status?: string | null;
  state?: string | null;
  severity?: string | null;
  open?: boolean;
  blocking?: boolean | string | null;
  claims?: string[] | null;
  evidenceRefs?: string[] | null;
}

export interface ProductScopeResolution {
  kind: "product" | "shared";
  products: string[];
  source: "path" | "tags" | "implicit-shared";
}

export interface DeterministicFlag {
  code: string;
  severity: Severity;
  rule: string;
  subjectRef: string;
  message: string;
  evidenceRefs: string[];
  details?: Record<string, unknown>;
}

export interface WorkflowLane {
  id: string;
  label: string;
  kind: string;
  stepIds: string[];
}

export interface WorkflowStepSummary {
  id: string;
  name: string;
  order: number | null;
  status: string | null;
  actor: string | null;
  handledByIds: string[];
  laneId: string | null;
  laneLabel: string | null;
  laneKind: string;
  grounded: boolean;
  contested: boolean;
  supportingClaims: KbClaimRow[];
  challengingClaims: KbClaimRow[];
  rules: Array<KbRuleRow | { aoId: string; missing: true }>;
  item: KbItemRow;
}

export interface WorkflowHandoff {
  fromStepId: string;
  toStepId: string;
  fromActor: string | null;
  toActor: string | null;
  fromHandlers: string[];
  toHandlers: string[];
  fromLane: string;
  toLane: string;
  crossActor: boolean;
  crossComponent: boolean;
}

export interface WorkflowSwimlane {
  id: string;
  name: string;
  status: string | null;
  lanes: WorkflowLane[];
  steps: WorkflowStepSummary[];
  handoffs: WorkflowHandoff[];
  claims: KbClaimRow[];
  rules: Array<KbRuleRow | { aoId: string; missing: true }>;
  item: KbItemRow;
}

export interface WorkflowSwimlanesOptions {
  sourceOrderPreserved?: boolean;
}

export interface WorkflowSwimlanesResult {
  workflows: WorkflowSwimlane[];
  unassignedSteps: WorkflowStepSummary[];
  flags: DeterministicFlag[];
}

export interface BehaviorNodeSummary {
  id: string;
  kind: string;
  name: string;
  status: string | null;
  formalSpecRefs: string[];
  connected: boolean;
  item: KbItemRow;
}

export interface BehaviorTransitionEdge {
  id: string;
  name: string;
  transitionKind: string | null;
  guard: string | null;
  effect: string | null;
  behaviorIds: string[];
  fromStateIds: string[];
  eventIds: string[];
  toStateIds: string[];
  emittedByIds: string[];
  handledByIds: string[];
  enforcesIds: string[];
  transition: KbTransitionRow;
}

export interface BehaviorSummary {
  id: string;
  name: string;
  status: string | null;
  lifecycleStates: string[];
  formalSpecRefs: string[];
  transitions: BehaviorTransitionEdge[];
  proofs: KbCheckRow[];
  item: KbItemRow;
}

export interface BehaviorGraph {
  nodes: BehaviorNodeSummary[];
  edges: BehaviorTransitionEdge[];
  behaviors: BehaviorSummary[];
  proofs: KbCheckRow[];
  flags: DeterministicFlag[];
}

export interface SystemContractSummary {
  id: string;
  name: string;
  protocol: string | null;
  direction: string | null;
  authScheme: string | null;
  targetIds: string[];
  unresolvedTargets: string[];
  item: KbItemRow;
}

export interface SystemComponentSummary {
  id: string;
  name: string;
  surfaceKind: string;
  subkind: string | null;
  status: string | null;
  owner: string | null;
  autonomy: string | null;
  humanGate: string | null;
  contracts: KbItemRow[];
  enforcesIds: string[];
  enforcedRules: Array<KbRuleRow | { aoId: string; missing: true }>;
  governedByIds: string[];
  governedBy: Array<KbItemRow | { aoId: string; missing: true }>;
  attributes: KbAttributeRow[];
  checks: KbCheckRow[];
  passingCheckCount: number;
  specimens: KbClaimRow[];
  claims: KbClaimRow[];
  item: KbItemRow;
}

export interface NativeSystemMap {
  components: SystemComponentSummary[];
  contracts: SystemContractSummary[];
  surfaceGroups: Record<string, SystemComponentSummary[]>;
  flags: DeterministicFlag[];
}

export interface SurfaceCoverageCell {
  surfaceKind: string;
  covered: boolean;
  componentIds: string[];
  plannedComponentIds?: string[];
  inactiveComponentIds?: string[];
  transitionIds: string[];
  claimIds: string[];
}

export type InvariantCoverageStatus =
  | "covered"
  | "partial"
  | "planned_only"
  | "uncovered"
  | "violated";

export interface InvariantCoverageRow {
  ruleId: string;
  title: string;
  ruleKind: string | null;
  rulebook: string | null;
  severity: string | null;
  requiredSurfaces: string[];
  coveredSurfaces: string[];
  missingSurfaces: string[];
  coverageStatus: InvariantCoverageStatus;
  unverifiedByChecks: boolean;
  surfaces: Record<string, SurfaceCoverageCell>;
  activeEnforcers: KbItemRow[];
  plannedEnforcers: KbItemRow[];
  enforcingComponents: KbItemRow[];
  enforcingTransitions: KbTransitionRow[];
  verifyingChecks: KbCheckRow[];
  passingChecks: KbCheckRow[];
  enforcingClaims: KbClaimRow[];
  verifyingClaims: KbClaimRow[];
  violatingClaims: KbClaimRow[];
  rule: KbRuleRow;
}

export interface InvariantCoverageSummary {
  total: number;
  covered: number;
  partial: number;
  planned_only: number;
  uncovered: number;
  violated: number;
  unverifiedByChecksCount: number;
}

export interface InvariantCoverageMatrix {
  rows: InvariantCoverageRow[];
  summary: InvariantCoverageSummary;
  activeSurfaces: string[];
  flags: DeterministicFlag[];
}

export interface InvariantCoverageOptions {
  severity?: string | string[] | null;
  ruleKind?: string | string[] | null;
  rulebook?: string | null;
  surfaceKinds?: string[] | null;
}

export interface EvidenceTally {
  totalClaims: number;
  distinctOriginCount: number;
  origins: string[];
  distinctSpeakerCount: number;
  speakers: string[];
  speakerRoles: Record<string, number>;
}

export interface HypothesisOptionSummary {
  id: string;
  name: string;
  kind: "option" | "hypothesis";
  status: string | null;
  supportingClaims: KbClaimRow[];
  challengingClaims: KbClaimRow[];
  supportTally: EvidenceTally;
  challengeTally: EvidenceTally;
  openTensions: KbClaimRow[];
  chosenBy: string[];
  rejectedBy: string[];
  checks: KbCheckRow[];
  record: KbItemRow | KbClaimRow;
}

export interface HypothesisOptionGroup {
  optionGroup: string;
  options: HypothesisOptionSummary[];
  openTensions: KbClaimRow[];
  allTensions: KbClaimRow[];
  decisions: KbClaimRow[];
  claims: KbClaimRow[];
}

export interface HypothesisArena {
  groups: HypothesisOptionGroup[];
  flags: DeterministicFlag[];
}

export interface LogicalAttributeSummary {
  id: string;
  name: string;
  dataType: string | null;
  cardinality: string | null;
  keyRole: string | null;
  nullable: boolean | null;
  sensitivity: string | null;
  sourceSystems: string[];
  sourceColumns: string[];
  referencesEntityIds: string[];
  attribute: KbAttributeRow;
}

export interface LogicalEntitySummary {
  id: string;
  name: string;
  entityKind: "entity" | "concept" | "external";
  canonicalKey: string | null;
  hasPrimaryKey: boolean;
  attributes: LogicalAttributeSummary[];
  record: KbItemRow | KbConceptRow | null;
}

export interface ForeignKeyEdge {
  attributeId: string;
  attributeName: string;
  fromEntityId: string;
  toEntityId: string;
  cardinality: string | null;
  nullable: boolean | null;
  keyRole: string | null;
  resolved: boolean;
}

export interface AmbientEntityLink {
  claimId: string;
  fromEntityId: string;
  toEntityId: string;
  predicate: string | null;
  kind: string | null;
  headline: string;
}

export interface MultiSystemMapping {
  entityId: string;
  entityName: string;
  attributeId: string;
  attributeName: string;
  dataType: string | null;
  sourceSystems: string[];
  sourceColumns: string[];
}

export interface LogicalDataModel {
  entities: LogicalEntitySummary[];
  foreignKeys: ForeignKeyEdge[];
  ambientLinks: AmbientEntityLink[];
  unownedAttributes: KbAttributeRow[];
  multiSystemMappings: MultiSystemMapping[];
  flags: DeterministicFlag[];
}

export interface ThinIceSnapshot {
  selectedProduct?: string | null;
  registeredProducts?: string[];
  items?: KbItemRow[];
  claims?: KbClaimRow[];
  rules?: KbRuleRow[];
  attributes?: KbAttributeRow[];
  transitions?: KbTransitionRow[];
  checks?: KbCheckRow[];
  concepts?: KbConceptRow[];
  assertions?: KbAssertionRow[];
  conflicts?: KbConflictRow[];
  sources?: KbRecordBase[];
  artifacts?: KbRecordBase[];
  truncated?: boolean | Record<string, boolean>;
  truncatedRoots?: string[];
}

export interface ThinIceCounts {
  total: number;
  critical: number;
  high: number;
  medium: number;
  low: number;
  byCode: Record<string, number>;
}

export interface ThinIceReport {
  status: "thin_ice" | "caution" | "sound";
  truncated: boolean;
  truncatedRoots: string[];
  selectedProduct: string | null;
  counts: ThinIceCounts;
  findings: DeterministicFlag[];
  layers: {
    workflows: WorkflowSwimlanesResult;
    behaviors: BehaviorGraph;
    systemMap: NativeSystemMap;
    invariantCoverage: InvariantCoverageMatrix;
    hypothesisArena: HypothesisArena;
    logicalDataModel: LogicalDataModel;
  };
}

export interface ThinIceOptions {
  selectedProduct?: string | null;
  registeredProducts?: string[];
  pageLimit?: number;
  sourceOrderPreserved?: boolean;
  invariantMatrixOpts?: InvariantCoverageOptions;
}

export interface BoundedSliceMeta {
  included: number;
  total: number;
  truncated: boolean;
}

export interface JudgePacketOptions extends ThinIceOptions {
  focus?: string | null;
  question?: string | null;
  audience?: "internal" | "client" | null;
  thinIceReport?: ThinIceReport;
  maxFindings?: number;
  maxItems?: number;
  maxClaims?: number;
  maxRules?: number;
  maxChecks?: number;
}

export interface JudgePacket {
  meta: {
    schemaVersion: number;
    focus: string | null;
    audience: "internal" | "client";
    restrictedOmittedCount: number;
    restrictedOmittedFindingsCount: number;
    selectedProduct: string | null;
    readTruncated: boolean;
    truncatedRoots: string[];
    packetTruncated: boolean;
    bounds: {
      findings: BoundedSliceMeta;
      items: BoundedSliceMeta;
      claims: BoundedSliceMeta;
      rules: BoundedSliceMeta;
      checks: BoundedSliceMeta;
    };
  };
  deterministicAudit: {
    status: "thin_ice" | "caution" | "sound";
    counts: ThinIceCounts;
    findings: DeterministicFlag[];
  };
  coverageSummary: {
    invariants: InvariantCoverageSummary;
    invariantRows: Array<{
      ruleId: string;
      title: string;
      severity: string | null;
      coverageStatus: InvariantCoverageStatus;
      missingSurfaces: string[];
      unverifiedByChecks: boolean;
    }>;
    hypothesisGroups: Array<{
      optionGroup: string;
      optionCount: number;
      openTensionCount: number;
      decisionCount: number;
    }>;
  };
  authoredSummary: {
    items: Array<Record<string, unknown>>;
    claims: Array<Record<string, unknown>>;
    rules: Array<Record<string, unknown>>;
    checks: Array<Record<string, unknown>>;
  };
  epistemicContract: {
    authoredTruthSeparateFromComputedFlags: boolean;
    citeOnlyProvidedIdsOrPassages: boolean;
    discloseTruncation: boolean;
  };
}

// ---------------------------------------------------------------------------
// Runtime re-exports from ./modeling-core.mjs
// ---------------------------------------------------------------------------

export const CANONICAL_PREDICATES: readonly CanonicalPredicate[] =
  core.CANONICAL_PREDICATES as readonly CanonicalPredicate[];

export const ITEM_KINDS: readonly ItemKind[] =
  core.ITEM_KINDS as readonly ItemKind[];

export const CLAIM_KINDS: readonly ClaimKind[] =
  core.CLAIM_KINDS as readonly ClaimKind[];

export const RULE_KINDS: readonly RuleKind[] =
  core.RULE_KINDS as readonly RuleKind[];

export const CHECK_KINDS: readonly CheckKind[] =
  core.CHECK_KINDS as readonly CheckKind[];

export const SEVERITY_RANK: Readonly<Record<Severity, number>> =
  core.SEVERITY_RANK as Readonly<Record<Severity, number>>;

export const DIAGNOSTIC_CODE_PRIORITY: Readonly<Record<string, number>> =
  core.DIAGNOSTIC_CODE_PRIORITY as Readonly<Record<string, number>>;

export const isRestrictedSensitivity: (value: unknown) => boolean =
  core.isRestrictedSensitivity as (value: unknown) => boolean;

export const normalizeAudience: (value: unknown) => "internal" | "client" =
  core.normalizeAudience as (value: unknown) => "internal" | "client";

export interface ClientSnapshotFilterResult {
  snapshot: ThinIceSnapshot;
  restrictedIds: Set<string>;
  restrictedOmittedCount: number;
}

export const filterSnapshotForClient: (
  snapshot?: ThinIceSnapshot,
  opts?: ThinIceOptions,
) => ClientSnapshotFilterResult = core.filterSnapshotForClient as (
  snapshot?: ThinIceSnapshot,
  opts?: ThinIceOptions,
) => ClientSnapshotFilterResult;

export const resolveRecordProductScope: (
  record: KbRecordBase | null | undefined,
  registeredProducts?: string[],
) => ProductScopeResolution = core.resolveRecordProductScope as (
  record: KbRecordBase | null | undefined,
  registeredProducts?: string[],
) => ProductScopeResolution;

export const inSelectedProductScope: (
  record: KbRecordBase | null | undefined,
  selectedProduct: string | null | undefined,
  registeredProducts?: string[],
) => boolean = core.inSelectedProductScope as (
  record: KbRecordBase | null | undefined,
  selectedProduct: string | null | undefined,
  registeredProducts?: string[],
) => boolean;

export const buildWorkflowSwimlanes: (
  input?: {
    items?: KbItemRow[];
    claims?: KbClaimRow[];
    rules?: KbRuleRow[];
    assertions?: KbAssertionRow[];
  },
  options?: WorkflowSwimlanesOptions,
) => WorkflowSwimlanesResult = core.buildWorkflowSwimlanes as (
  input?: {
    items?: KbItemRow[];
    claims?: KbClaimRow[];
    rules?: KbRuleRow[];
    assertions?: KbAssertionRow[];
  },
  options?: WorkflowSwimlanesOptions,
) => WorkflowSwimlanesResult;

export const buildBehaviorGraph: (input?: {
  items?: KbItemRow[];
  transitions?: KbTransitionRow[];
  rules?: KbRuleRow[];
  checks?: KbCheckRow[];
}) => BehaviorGraph = core.buildBehaviorGraph as (input?: {
  items?: KbItemRow[];
  transitions?: KbTransitionRow[];
  rules?: KbRuleRow[];
  checks?: KbCheckRow[];
}) => BehaviorGraph;

export const buildNativeSystemMap: (input?: {
  items?: KbItemRow[];
  claims?: KbClaimRow[];
  rules?: KbRuleRow[];
  checks?: KbCheckRow[];
  attributes?: KbAttributeRow[];
}) => NativeSystemMap = core.buildNativeSystemMap as (input?: {
  items?: KbItemRow[];
  claims?: KbClaimRow[];
  rules?: KbRuleRow[];
  checks?: KbCheckRow[];
  attributes?: KbAttributeRow[];
}) => NativeSystemMap;

export const buildInvariantCoverageMatrix: (
  input?: {
    rules?: KbRuleRow[];
    items?: KbItemRow[];
    transitions?: KbTransitionRow[];
    checks?: KbCheckRow[];
    claims?: KbClaimRow[];
  },
  opts?: InvariantCoverageOptions,
) => InvariantCoverageMatrix = core.buildInvariantCoverageMatrix as (
  input?: {
    rules?: KbRuleRow[];
    items?: KbItemRow[];
    transitions?: KbTransitionRow[];
    checks?: KbCheckRow[];
    claims?: KbClaimRow[];
  },
  opts?: InvariantCoverageOptions,
) => InvariantCoverageMatrix;

export const buildHypothesisArena: (input?: {
  items?: KbItemRow[];
  claims?: KbClaimRow[];
  checks?: KbCheckRow[];
}) => HypothesisArena = core.buildHypothesisArena as (input?: {
  items?: KbItemRow[];
  claims?: KbClaimRow[];
  checks?: KbCheckRow[];
}) => HypothesisArena;

export const buildLogicalDataModel: (input?: {
  concepts?: KbConceptRow[];
  items?: KbItemRow[];
  attributes?: KbAttributeRow[];
  claims?: KbClaimRow[];
}) => LogicalDataModel = core.buildLogicalDataModel as (input?: {
  concepts?: KbConceptRow[];
  items?: KbItemRow[];
  attributes?: KbAttributeRow[];
  claims?: KbClaimRow[];
}) => LogicalDataModel;

export const buildThinIceReport: (
  snapshot?: ThinIceSnapshot,
  opts?: ThinIceOptions,
) => ThinIceReport = core.buildThinIceReport as (
  snapshot?: ThinIceSnapshot,
  opts?: ThinIceOptions,
) => ThinIceReport;

export const buildJudgePacket: (
  snapshot?: ThinIceSnapshot,
  opts?: JudgePacketOptions,
) => JudgePacket = core.buildJudgePacket as (
  snapshot?: ThinIceSnapshot,
  opts?: JudgePacketOptions,
) => JudgePacket;

// ---------------------------------------------------------------------------
// Live GraphQL read + hook for Invariant Coverage (SPEC-0144 v5)
// ---------------------------------------------------------------------------

export const INVARIANT_COVERAGE_LIMIT = 200;

const COVERAGE_REF =
  "ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }";

export const INVARIANT_COVERAGE_QUERY = `{
  kbRule(first: ${INVARIANT_COVERAGE_LIMIT}) {
    ${COVERAGE_REF}
    aoId
    title
    ruleKind
    rulebook
    severity
    appliesToSurfaceKinds
    products
  }
  components: kbItem(first: ${INVARIANT_COVERAGE_LIMIT}, filters: [{ field: "kind", op: eq, value: "component" }]) {
    ${COVERAGE_REF}
    aoId
    title
    kind
    subkind
    name
    surfaceKind
    mode
    status
    enforcesIds
    products
  }
  kbTransition(first: ${INVARIANT_COVERAGE_LIMIT}) {
    ${COVERAGE_REF}
    aoId
    title
    transitionKind
    name
    handledByIds
    emittedByIds
    enforcesIds
    products
  }
  kbCheck(first: ${INVARIANT_COVERAGE_LIMIT}) {
    ${COVERAGE_REF}
    aoId
    title
    checkKind
    evalStatus
    verifiesIds
    products
  }
  kbClaim(first: ${INVARIANT_COVERAGE_LIMIT}, filters: [{ field: "predicate", op: in, values: ["enforces", "verifies", "violates"] }]) {
    ${COVERAGE_REF}
    aoId
    title
    kind
    headline
    statement
    predicate
    status
    severity
    subjectIds
    objectIds
    products
  }
}`;

export interface InvariantCoverageQueryResponse {
  kbRule: KbRuleRow[];
  components: KbItemRow[];
  kbTransition: KbTransitionRow[];
  kbCheck: KbCheckRow[];
  kbClaim: KbClaimRow[];
}

export interface CoverageIncompleteRoot {
  root: string;
  status: string;
  returned: number;
}

export interface InvariantCoverageData extends InvariantCoverageMatrix {
  surfaces: string[];
}

export interface InvariantCoverageHookOptions {
  selectedProduct?: string | null;
  registeredProducts?: string[];
}

export interface InvariantCoverageResult {
  data: InvariantCoverageData | undefined;
  isNative: boolean;
  loading: boolean;
  error: Error | null;
  truncated: boolean;
  incomplete: CoverageIncompleteRoot[];
  hasRules: boolean;
  gapCount: number;
  query: {
    isPending: boolean;
    error: Error | null;
    refetch: () => void;
  };
}

export const PERSISTED_SELECTION_PATH = ".rhizome/modules/ao-kb/bindings/selection.json";
export const PERSISTED_KNOWLEDGE_MANIFEST_PATH =
  ".rhizome/modules/ao-kb/bindings/knowledge-manifest.json";
export const PERSISTED_MODEL_MANIFEST_PATH = ".rhizome/modules/ao-kb/bindings/manifest.json";
export const PERSISTED_MODEL_SDL_PATH =
  ".rhizome/modules/ao-kb/ontology/ao-model.generated.graphql";
export const VAULT_CONFIG_PATH = ".kb/config/vault.md";

export interface PersistedProductContext {
  mode: "native" | "toolkit";
  hasVaultConfig: boolean;
  hasLegacyModelBindings: boolean;
  selectedProduct: string | null;
  registeredProducts: string[];
}

export function resolveIsNativeMode(
  context:
    | Pick<PersistedProductContext, "mode" | "hasVaultConfig" | "hasLegacyModelBindings">
    | undefined,
  _hasNativeRecords = false,
): boolean {
  if (!context) return false;
  if (context.mode === "native") return true;
  return !context.hasVaultConfig && !context.hasLegacyModelBindings;
}

const PRODUCT_SLUG_RE = /^[A-Za-z0-9_-]+$/;

function validProductSlug(value: unknown): string | null {
  if (typeof value !== "string") return null;
  const trimmed = value.trim();
  return PRODUCT_SLUG_RE.test(trimmed) ? trimmed : null;
}

function parseVaultFrontmatterProducts(markdown: string | undefined): string[] {
  if (!markdown) return [];
  const clean = markdown.replace(/^\uFEFF/, "").replace(/\r\n?/g, "\n");
  const fm = /^---\n([\s\S]*?)\n---(?:\n|$)/.exec(clean)?.[1] ?? "";
  if (!fm) return [];
  const strip = (s: string) =>
    s
      .replace(/\s+#.*$/, "")
      .trim()
      .replace(/^(['"])(.*)\1$/, "$2");
  const inline = /^products:[ \t]*([^\n]*)/m.exec(fm)?.[1]?.trim();
  if (inline) {
    if (!inline.startsWith("[") || !inline.endsWith("]")) return [];
    return inline
      .slice(1, -1)
      .split(",")
      .map((part) => validProductSlug(strip(part)))
      .filter((s): s is string => s !== null);
  }
  const block = /^products:[ \t]*\n((?:[ \t]*-[^\n]*(?:\n|$))*)/m.exec(fm)?.[1] ?? "";
  return block
    .split("\n")
    .map((line) => validProductSlug(strip(line.replace(/^\s*-\s*/, ""))))
    .filter((s): s is string => s !== null);
}

/**
 * Reads the persisted product selection (`selection.json`) and registered product
 * registry (`knowledge-manifest.json` + `.kb/config/vault.md`) via `readVaultText`.
 * Missing files or `mode: "native"` resolve cleanly to `{ selectedProduct: null, registeredProducts: [] }`.
 */
export async function readPersistedProductContext(
  readText: ReadText = readVaultText,
): Promise<PersistedProductContext> {
  const [selectionText, manifestText, vaultText] = await Promise.all([
    readText(PERSISTED_SELECTION_PATH).catch(() => undefined),
    readText(PERSISTED_KNOWLEDGE_MANIFEST_PATH).catch(() => undefined),
    readText(VAULT_CONFIG_PATH).catch(() => undefined),
  ]);

  let selection: { mode?: unknown; product?: unknown } | null = null;
  try {
    const parsed: unknown = JSON.parse(selectionText ?? "null");
    if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
      selection = parsed as { mode?: unknown; product?: unknown };
    }
  } catch {
    selection = null;
  }

  if (selection?.mode === "native") {
    return {
      mode: "native",
      hasVaultConfig: false,
      hasLegacyModelBindings: false,
      selectedProduct: null,
      registeredProducts: [],
    };
  }

  const selectionProduct = validProductSlug(selection?.product);
  const hasVaultConfig = vaultText !== undefined;

  // Only inspect the large legacy model bindings (manifest.json, ao-model.generated.graphql)
  // when `.kb/config/vault.md` is absent; otherwise `hasVaultConfig` already proves toolkit mode.
  let hasLegacyModelBindings = false;
  if (!hasVaultConfig) {
    const [modelManifestText, modelSdlText] = await Promise.all([
      readText(PERSISTED_MODEL_MANIFEST_PATH).catch(() => undefined),
      readText(PERSISTED_MODEL_SDL_PATH).catch(() => undefined),
    ]);
    hasLegacyModelBindings = Boolean(modelSdlText && modelSdlText.trim().length > 0);
    if (!hasLegacyModelBindings && modelManifestText) {
      try {
        const parsedModel: unknown = JSON.parse(modelManifestText);
        if (parsedModel && typeof parsedModel === "object" && !Array.isArray(parsedModel)) {
          const record = parsedModel as { status?: unknown; sdlHash?: unknown; sources?: unknown };
          if (
            record.status !== "not applicable" &&
            (record.status === "ready" ||
              (typeof record.sdlHash === "string" && record.sdlHash.trim().length > 0) ||
              (Array.isArray(record.sources) && record.sources.length > 0))
          ) {
            hasLegacyModelBindings = true;
          }
        }
      } catch {
        // Unparseable manifest does not prove active legacy model bindings.
      }
    }
  }

  let manifestContext: { product?: unknown; products?: unknown } | null = null;
  try {
    const parsed: unknown = JSON.parse(manifestText ?? "null");
    if (
      parsed &&
      typeof parsed === "object" &&
      "context" in parsed &&
      parsed.context &&
      typeof parsed.context === "object"
    ) {
      manifestContext = parsed.context as { product?: unknown; products?: unknown };
    }
  } catch {
    manifestContext = null;
  }

  const manifestProduct = validProductSlug(manifestContext?.product);
  const selectedProduct = selection !== null ? selectionProduct : manifestProduct;

  const registered = new Set<string>();
  if (Array.isArray(manifestContext?.products)) {
    for (const p of manifestContext.products) {
      const slug = validProductSlug(p);
      if (slug) registered.add(slug);
    }
  }
  if (selectedProduct) {
    for (const slug of parseVaultFrontmatterProducts(vaultText)) {
      registered.add(slug);
    }
  }
  if (manifestProduct) registered.add(manifestProduct);
  if (selectionProduct) registered.add(selectionProduct);

  return {
    mode: "toolkit",
    hasVaultConfig,
    hasLegacyModelBindings,
    selectedProduct,
    registeredProducts: [...registered].sort((a, b) => a.localeCompare(b)),
  };
}

export function buildScopedInvariantCoverage(
  raw: InvariantCoverageQueryResponse,
  { selectedProduct = null, registeredProducts = [] }: InvariantCoverageHookOptions = {},
): {
  data: InvariantCoverageData;
  hasRules: boolean;
  hasNativeRecords: boolean;
  gapCount: number;
} {
  const inScope = <T extends KbRecordBase>(records: T[] | undefined) =>
    (records ?? []).filter((rec) =>
      inSelectedProductScope(rec, selectedProduct, registeredProducts),
    );

  const rules = inScope(raw.kbRule);
  const components = inScope(raw.components);
  const transitions = inScope(raw.kbTransition);
  const checks = inScope(raw.kbCheck);
  const claims = inScope(raw.kbClaim);

  const hasRules = rules.length > 0;
  const hasNativeRecords =
    rules.length + components.length + transitions.length + checks.length + claims.length > 0;
  const matrix = buildInvariantCoverageMatrix({
    rules,
    items: components,
    transitions,
    checks,
    claims,
  });

  const surfaceSet = new Set<string>(matrix.activeSurfaces);
  let hasBehavior = false;
  for (const row of matrix.rows) {
    for (const s of row.requiredSurfaces) {
      if (s === "behavior") hasBehavior = true;
      else surfaceSet.add(s);
    }
    for (const s of Object.keys(row.surfaces)) {
      if (s === "behavior") hasBehavior = true;
      else surfaceSet.add(s);
    }
  }
  const surfaces = [...surfaceSet].sort((a, b) => a.localeCompare(b));
  if (hasBehavior) surfaces.push("behavior");

  const gapCount = matrix.rows.filter((row) => row.coverageStatus !== "covered").length;
  return { data: { ...matrix, surfaces }, hasRules, hasNativeRecords, gapCount };
}

type KitHookBridge = {
  useGraphQL: <T>(
    query: string,
    variables?: Record<string, unknown>,
  ) => {
    data?: T;
    isPending: boolean;
    error: Error | null;
    refetch: () => unknown;
  };
  typedRootCoverage: (
    data: unknown,
  ) => Record<string, { status?: string; returnedCount?: number }> | undefined;
};

type QueryHookBridge = {
  useQuery: <T>(options: {
    queryKey: readonly unknown[];
    queryFn: () => Promise<T>;
    enabled?: boolean;
    staleTime?: number;
  }) => {
    data?: T;
    isPending: boolean;
    error: Error | null;
  };
};

let kitBridge: KitHookBridge | null = null;
try {
  kitBridge = (await import("@rhizome/kit")) as unknown as KitHookBridge;
} catch {
  // Node test runtime (--experimental-strip-types) does not map browser-only @rhizome/kit.
  kitBridge = null;
}

type ReactHookBridge = {
  useMemo: <T>(factory: () => T, deps: readonly unknown[]) => T;
};

let queryBridge: QueryHookBridge | null = null;
try {
  queryBridge = (await import("@tanstack/react-query")) as unknown as QueryHookBridge;
} catch {
  // Node test runtime (--experimental-strip-types) does not map browser-only @tanstack/react-query.
  queryBridge = null;
}

let reactBridge: ReactHookBridge | null = null;
try {
  reactBridge = (await import("react")) as unknown as ReactHookBridge;
} catch {
  // Node test runtime (--experimental-strip-types) does not map browser-only react.
  reactBridge = null;
}

const COVERAGE_ROOTS = [
  "kbRule",
  "components",
  "kbTransition",
  "kbCheck",
  "kbClaim",
] as const;

export function useInvariantCoverage(
  options: InvariantCoverageHookOptions = {},
): InvariantCoverageResult {
  if (!kitBridge) {
    throw new Error("useInvariantCoverage requires the @rhizome/kit browser runtime.");
  }
  const query = kitBridge.useGraphQL<InvariantCoverageQueryResponse>(INVARIANT_COVERAGE_QUERY);
  const contextQuery = queryBridge
    ? queryBridge.useQuery<PersistedProductContext>({
        queryKey: ["ao-kb", "invariant-coverage-product-context"],
        queryFn: () => readPersistedProductContext(),
        staleTime: 30_000,
      })
    : { data: undefined, isPending: false, error: null };

  const waitingForContext = Boolean(queryBridge) && contextQuery.isPending;
  const selectedProduct =
    options.selectedProduct !== undefined
      ? options.selectedProduct
      : (contextQuery.data?.selectedProduct ?? null);
  const registeredProducts =
    options.registeredProducts !== undefined
      ? options.registeredProducts
      : (contextQuery.data?.registeredProducts ?? []);

  const raw = query.data;
  const rootCoverage = raw ? kitBridge.typedRootCoverage(raw) : undefined;
  const incomplete: CoverageIncompleteRoot[] = raw
    ? COVERAGE_ROOTS.flatMap((root) => {
        const rows = raw[root] ?? [];
        const cov = rootCoverage?.[root];
        if (cov && cov.status && cov.status !== "complete") {
          return [
            {
              root,
              status: cov.status,
              returned: cov.returnedCount ?? rows.length,
            },
          ];
        }
        if (rows.length >= INVARIANT_COVERAGE_LIMIT) {
          return [
            {
              root,
              status: "capped",
              returned: rows.length,
            },
          ];
        }
        if (rootCoverage && !cov) {
          return [
            {
              root,
              status: "not reported",
              returned: rows.length,
            },
          ];
        }
        return [];
      })
    : [];

  let data: InvariantCoverageData | undefined;
  let hasRules = false;
  let hasNativeRecords = false;
  let gapCount = 0;

  if (raw && !waitingForContext) {
    const scoped = buildScopedInvariantCoverage(raw, {
      selectedProduct,
      registeredProducts,
    });
    data = scoped.data;
    hasRules = scoped.hasRules;
    hasNativeRecords = scoped.hasNativeRecords;
    gapCount = scoped.gapCount;
  }

  const loading = query.isPending || waitingForContext;
  const isNative = resolveIsNativeMode(contextQuery.data, hasNativeRecords);

  return {
    data,
    isNative,
    loading,
    error: query.error ?? null,
    truncated: incomplete.length > 0,
    incomplete,
    hasRules,
    gapCount,
    query: {
      isPending: loading,
      error: query.error ?? null,
      refetch: () => {
        void query.refetch();
      },
    },
  };
}

// ---------------------------------------------------------------------------
// Unified native YAML RECORD snapshot & mode helpers (SPEC-0144 v5 Phase 1b)
// ---------------------------------------------------------------------------

export const NATIVE_SNAPSHOT_LIMIT = 1000;
export const NATIVE_ASSERTION_LIMIT = 5000;

export const NATIVE_MODEL_SNAPSHOT_QUERY = `{
  kbItem(first: ${NATIVE_SNAPSHOT_LIMIT}) {
    ${COVERAGE_REF}
    aoId
    title
    kind
    subkind
    name
    summary
    surfaceKind
    mode
    order
    status
    owner
    actor
    protocol
    direction
    authScheme
    autonomy
    humanGate
    canonicalKey
    lifecycleStates
    formalSpecRefs
    sensitivity
    products
    notePath
    parentIds
    conceptIds
    handledByIds
    dependsOnIds
    enforcesIds
    governedByIds
  }
  kbClaim(first: ${NATIVE_SNAPSHOT_LIMIT}) {
    ${COVERAGE_REF}
    aoId
    title
    kind
    subkind
    headline
    statement
    predicate
    status
    confidence
    attestation
    severity
    optionGroup
    decidedOn
    deciders
    reopeningCondition
    sensitivity
    products
    notePath
    provenanceSource
    passageLocator
    provenanceQuoteHash
    provenanceSpeaker
    provenanceSpeakerRole
    subjectIds
    objectIds
    evidenceIds
  }
  kbRule(first: ${NATIVE_SNAPSHOT_LIMIT}) {
    ${COVERAGE_REF}
    aoId
    title
    ruleKind
    rulebook
    severity
    condition
    action
    confirmationStatus
    appliesToSurfaceKinds
    sensitivity
    products
    notePath
    appliesToIds
  }
  kbAttribute(first: ${NATIVE_SNAPSHOT_LIMIT}) {
    ${COVERAGE_REF}
    aoId
    title
    name
    summary
    dataType
    cardinality
    keyRole
    nullable
    sensitivity
    sourceSystems
    sourceColumns
    products
    notePath
    ownerIds
    referencesEntityIds
  }
  kbTransition(first: ${NATIVE_SNAPSHOT_LIMIT}) {
    ${COVERAGE_REF}
    aoId
    title
    transitionKind
    name
    guard
    effect
    sensitivity
    products
    notePath
    behaviorIds
    fromStateIds
    eventIds
    toStateIds
    emittedByIds
    handledByIds
    enforcesIds
  }
  kbCheck(first: ${NATIVE_SNAPSHOT_LIMIT}) {
    ${COVERAGE_REF}
    aoId
    title
    checkKind
    method
    targetBar
    observed
    evalStatus
    latestRun
    verifiedCommit
    formalSpecRef
    sensitivity
    products
    notePath
    subjectIds
    verifiesIds
    evidenceIds
  }
  concept(first: ${NATIVE_ASSERTION_LIMIT}) {
    ${COVERAGE_REF}
    aoId
    title
    name
    headline
    path
    products
  }
  assertion(first: ${NATIVE_ASSERTION_LIMIT}) {
    ${COVERAGE_REF}
    aoId
    title
    path
    headline
    kind
    confidence
    status
    sensitivity
    products
    provenanceSource
    provenanceLocator
    provenanceQuoteHash
    supportsRows
    contradictsRows
    frontmatterSupports
    frontmatterRefines
    frontmatterContradicts
    frontmatterResolves
    frontmatterSupersedes
    concepts { aoId name path }
  }
}`;

export interface NativeModelSnapshotQueryResponse {
  kbItem: KbItemRow[];
  kbClaim: KbClaimRow[];
  kbRule: KbRuleRow[];
  kbAttribute: KbAttributeRow[];
  kbTransition: KbTransitionRow[];
  kbCheck: KbCheckRow[];
  concept?: KbConceptRow[];
  assertion: KbAssertionRow[];
}

export interface NativeModelSnapshotResult {
  isNative: boolean;
  hasNativeRecords: boolean;
  selectedProduct: string | null;
  registeredProducts: string[];
  items: KbItemRow[];
  claims: KbClaimRow[];
  rules: KbRuleRow[];
  attributes: KbAttributeRow[];
  transitions: KbTransitionRow[];
  checks: KbCheckRow[];
  concepts: KbConceptRow[];
  assertions: KbAssertionRow[];
  byId: Map<string, KbRecordBase & { name?: string | null; title?: string | null; headline?: string | null }>;
  thinIce: ThinIceReport | undefined;
  systemMap: NativeSystemMap | undefined;
  hypothesisArena: HypothesisArena | undefined;
  workflows: WorkflowSwimlanesResult | undefined;
  behaviors: BehaviorGraph | undefined;
  logicalDataModel: LogicalDataModel | undefined;
  incomplete: CoverageIncompleteRoot[];
  truncated: boolean;
  loading: boolean;
  error: Error | null;
  query: {
    isPending: boolean;
    error: Error | null;
    refetch: () => void;
  };
}

const RESTRICTED_SENSITIVITIES = new Set([
  "internal",
  "team-only",
  "team_only",
  "restricted",
  "confidential",
  "leadership",
  "private",
]);

const CLOSED_CLAIM_STATUSES = new Set([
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

/** Chooses clean ao-kb skill intent in native mode while preserving toolkit slash commands otherwise. */
export function agentPrompt(isNative: boolean, toolkitPrompt: string, nativePrompt: string): string {
  return isNative ? nativePrompt : toolkitPrompt;
}

/** Derives structural altitude from `subjects`: empty subjects = Project, targeted subjects = Local. */
export function claimAltitude(claim: KbClaimRow): "Project" | "Local" {
  const subjects = claim.subjectIds ?? claim.subjects ?? [];
  return Array.isArray(subjects) && subjects.length > 0 ? "Local" : "Project";
}

export function isRestrictedSensitivityValue(sensitivity: string | null | undefined): boolean {
  const s = (sensitivity ?? "").trim().toLowerCase();
  return s.length > 0 && RESTRICTED_SENSITIVITIES.has(s);
}

export function isClaimOpenStatus(status: string | null | undefined): boolean {
  const s = (status ?? "").trim().toLowerCase();
  if (!s) return true;
  if (CLOSED_CLAIM_STATUSES.has(s)) return false;
  return ![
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
  ].some((p) => s.startsWith(p));
}

export function isNativeTensionOrOpportunity(claim: KbClaimRow): boolean {
  const kind = (claim.kind ?? "").trim().toLowerCase();
  const subkind = (claim.subkind ?? "").trim().toLowerCase();
  return kind === "tension" || kind === "risk" || (kind === "hypothesis" && subkind === "opportunity");
}

const INACTIVE_DECISION_STATUSES = new Set([
  "superseded",
  "auto-superseded",
  "retracted",
  "withdrawn",
  "rejected",
  "dropped",
]);

export function isActiveDecisionStatus(status: string | null | undefined): boolean {
  const s = (status ?? "").trim().toLowerCase();
  if (!s) return true;
  if (INACTIVE_DECISION_STATUSES.has(s)) return false;
  return ![
    "superseded-",
    "superseded_",
    "auto-superseded",
    "retracted-",
    "retracted_",
    "withdrawn-",
    "withdrawn_",
    "rejected-",
    "rejected_",
    "dropped-",
    "dropped_",
  ].some((p) => s.startsWith(p));
}

export function isNativeDecisionClaim(claim: KbClaimRow): boolean {
  return (
    (claim.kind ?? "").trim().toLowerCase() === "decision" &&
    isActiveDecisionStatus(claim.status)
  );
}

export function isInactiveNativeDecisionClaim(claim: KbClaimRow): boolean {
  return (
    (claim.kind ?? "").trim().toLowerCase() === "decision" &&
    !isActiveDecisionStatus(claim.status)
  );
}

const SNAPSHOT_ROOTS = [
  "kbItem",
  "kbClaim",
  "kbRule",
  "kbAttribute",
  "kbTransition",
  "kbCheck",
  "concept",
  "assertion",
] as const;

const EMPTY_REGISTERED_PRODUCTS: string[] = [];

export function indexNativeRecordsById({
  items = [],
  claims = [],
  rules = [],
  attributes = [],
  transitions = [],
  checks = [],
  concepts = [],
}: {
  items?: KbItemRow[];
  claims?: KbClaimRow[];
  rules?: KbRuleRow[];
  attributes?: KbAttributeRow[];
  transitions?: KbTransitionRow[];
  checks?: KbCheckRow[];
  concepts?: KbConceptRow[];
}): Map<
  string,
  KbRecordBase & { name?: string | null; title?: string | null; headline?: string | null }
> {
  const byId = new Map<
    string,
    KbRecordBase & { name?: string | null; title?: string | null; headline?: string | null }
  >();
  for (const rec of [...items, ...claims, ...rules, ...attributes, ...transitions, ...checks]) {
    const id = String(rec.aoId ?? rec.id ?? "").trim();
    if (id && !byId.has(id)) byId.set(id, rec);
  }
  for (const concept of concepts) {
    for (const key of [concept.aoId, concept.id, concept.path, concept.ref?.notePath]) {
      const k = String(key ?? "").trim();
      if (k && !byId.has(k)) byId.set(k, concept);
    }
  }
  return byId;
}

export function useNativeModelSnapshot(
  options: InvariantCoverageHookOptions = {},
): NativeModelSnapshotResult {
  if (!kitBridge) {
    throw new Error("useNativeModelSnapshot requires the @rhizome/kit browser runtime.");
  }
  const activeKitBridge = kitBridge;
  const query = activeKitBridge.useGraphQL<NativeModelSnapshotQueryResponse>(
    NATIVE_MODEL_SNAPSHOT_QUERY,
  );
  const contextQuery = queryBridge
    ? queryBridge.useQuery<PersistedProductContext>({
        queryKey: ["ao-kb", "invariant-coverage-product-context"],
        queryFn: () => readPersistedProductContext(),
        staleTime: 30_000,
      })
    : { data: undefined, isPending: false, error: null };

  const waitingForContext = Boolean(queryBridge) && contextQuery.isPending;
  const selectedProduct =
    options.selectedProduct !== undefined
      ? options.selectedProduct
      : (contextQuery.data?.selectedProduct ?? null);
  const registeredProducts =
    options.registeredProducts !== undefined
      ? options.registeredProducts
      : (contextQuery.data?.registeredProducts ?? EMPTY_REGISTERED_PRODUCTS);
  const registeredProductsKey = registeredProducts.join("\0");

  const raw = query.data;
  const ready = Boolean(raw && !waitingForContext);

  const computeDerived = () => {
    const scopedProducts = registeredProductsKey
      ? registeredProductsKey.split("\0")
      : EMPTY_REGISTERED_PRODUCTS;
    const inScope = <T extends KbRecordBase>(rows: T[] | undefined): T[] =>
      (rows ?? []).filter((rec) =>
        inSelectedProductScope(rec, selectedProduct, scopedProducts),
      );

    const items = ready ? inScope(raw?.kbItem) : [];
    const claims = ready ? inScope(raw?.kbClaim) : [];
    const rules = ready ? inScope(raw?.kbRule) : [];
    const attributes = ready ? inScope(raw?.kbAttribute) : [];
    const transitions = ready ? inScope(raw?.kbTransition) : [];
    const checks = ready ? inScope(raw?.kbCheck) : [];
    const concepts = ready ? inScope(raw?.concept) : [];
    const assertions = ready ? inScope(raw?.assertion) : [];

    const hasNativeRecords =
      items.length +
        claims.length +
        rules.length +
        attributes.length +
        transitions.length +
        checks.length >
      0;

    const rootCoverage = raw ? activeKitBridge.typedRootCoverage(raw) : undefined;
    const incomplete: CoverageIncompleteRoot[] = raw
      ? SNAPSHOT_ROOTS.flatMap((root) => {
          if ((root === "assertion" || root === "concept") && !hasNativeRecords) return [];
          const rows = raw[root] ?? [];
          const limit =
            root === "assertion" || root === "concept"
              ? NATIVE_ASSERTION_LIMIT
              : NATIVE_SNAPSHOT_LIMIT;
          const cov = rootCoverage?.[root];
          if (cov && cov.status && cov.status !== "complete") {
            return [{ root, status: cov.status, returned: cov.returnedCount ?? rows.length }];
          }
          if (rows.length >= limit) {
            return [{ root, status: "capped", returned: rows.length }];
          }
          return [];
        })
      : [];

    const byId = indexNativeRecordsById({
      items,
      claims,
      rules,
      attributes,
      transitions,
      checks,
      concepts,
    });

    let thinIce: ThinIceReport | undefined;
    let systemMap: NativeSystemMap | undefined;
    let hypothesisArena: HypothesisArena | undefined;
    let workflows: WorkflowSwimlanesResult | undefined;
    let behaviors: BehaviorGraph | undefined;
    let logicalDataModel: LogicalDataModel | undefined;

    if (ready && hasNativeRecords) {
      thinIce = buildThinIceReport(
        {
          selectedProduct,
          registeredProducts: scopedProducts,
          items,
          claims,
          rules,
          attributes,
          transitions,
          checks,
          concepts,
          assertions,
          truncated: incomplete.length > 0,
          truncatedRoots: incomplete.map((r) => r.root),
        },
        { selectedProduct, registeredProducts: scopedProducts, sourceOrderPreserved: false },
      );
      systemMap = thinIce.layers.systemMap;
      hypothesisArena = thinIce.layers.hypothesisArena;
      workflows = thinIce.layers.workflows;
      behaviors = thinIce.layers.behaviors;
      logicalDataModel = thinIce.layers.logicalDataModel;
    }

    return {
      items,
      claims,
      rules,
      attributes,
      transitions,
      checks,
      concepts,
      assertions,
      hasNativeRecords,
      incomplete,
      byId,
      thinIce,
      systemMap,
      hypothesisArena,
      workflows,
      behaviors,
      logicalDataModel,
    };
  };

  const derived = reactBridge
    ? reactBridge.useMemo(computeDerived, [
        activeKitBridge,
        raw,
        ready,
        selectedProduct,
        registeredProductsKey,
      ])
    : computeDerived();

  const isNative = resolveIsNativeMode(contextQuery.data, derived.hasNativeRecords);
  const loading = query.isPending || waitingForContext;
  return {
    isNative,
    hasNativeRecords: derived.hasNativeRecords,
    selectedProduct,
    registeredProducts,
    items: derived.items,
    claims: derived.claims,
    rules: derived.rules,
    attributes: derived.attributes,
    transitions: derived.transitions,
    checks: derived.checks,
    concepts: derived.concepts,
    assertions: derived.assertions,
    byId: derived.byId,
    thinIce: derived.thinIce,
    systemMap: derived.systemMap,
    hypothesisArena: derived.hypothesisArena,
    workflows: derived.workflows,
    behaviors: derived.behaviors,
    logicalDataModel: derived.logicalDataModel,
    incomplete: derived.incomplete,
    truncated: derived.incomplete.length > 0,
    loading,
    error: query.error ?? null,
    query: {
      isPending: loading,
      error: query.error ?? null,
      refetch: () => {
        void query.refetch();
      },
    },
  };
}
