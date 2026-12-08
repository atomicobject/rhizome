// Derivations over the native model snapshot that record pages, System, and Home share, so every
// count of the same thing comes from one function. Pure: no React, no kit.
import { isActiveDecisionStatus, isActiveEnforcingComponent, isClaimOpenStatus } from "./modeling.ts";
import type {
  KbAssertionRow,
  KbAttributeRow,
  KbCheckRow,
  KbClaimRow,
  KbConceptRow,
  KbItemRow,
  KbRecordBase,
  KbRuleRow,
  KbTransitionRow,
  NativeModelSnapshotResult,
  WorkflowStepSummary,
  WorkflowSwimlane,
} from "./modeling.ts";

export type Snapshot = Pick<
  NativeModelSnapshotResult,
  "items" | "claims" | "rules" | "checks" | "attributes" | "transitions" | "concepts" | "assertions" | "workflows"
>;

export type FoundRecord =
  | { type: "item"; row: KbItemRow }
  | { type: "claim"; row: KbClaimRow }
  | { type: "rule"; row: KbRuleRow }
  | { type: "check"; row: KbCheckRow }
  | { type: "attribute"; row: KbAttributeRow }
  | { type: "transition"; row: KbTransitionRow };

type Named = KbRecordBase & { name?: string | null; headline?: string | null };

export const idOf = (r: KbRecordBase | undefined | null) => String(r?.kbId ?? r?.id ?? "").trim();
export const nameOf = (r: Named | undefined | null) =>
  String(r?.name || r?.title || r?.headline || idOf(r)).trim();
export const ids = (v: readonly string[] | null | undefined) => (v ?? []).filter(Boolean);
const norm = (v: string | null | undefined) => (v ?? "").trim().toLowerCase();

/** The record a node page shows, found by the page's node id. */
export function findRecord(s: Snapshot, nodeId: string | undefined): FoundRecord | undefined {
  if (!nodeId) return undefined;
  const hit = <T extends KbRecordBase>(rows: T[]) => rows.find((r) => r.ref?.nodeId === nodeId);
  const item = hit(s.items);
  if (item) return { type: "item", row: item };
  const claim = hit(s.claims);
  if (claim) return { type: "claim", row: claim };
  const rule = hit(s.rules);
  if (rule) return { type: "rule", row: rule };
  const check = hit(s.checks);
  if (check) return { type: "check", row: check };
  const attribute = hit(s.attributes);
  if (attribute) return { type: "attribute", row: attribute };
  const transition = hit(s.transitions);
  if (transition) return { type: "transition", row: transition };
  return undefined;
}

/** Any model record, KB assertion, or concept by its id. */
export function lookup(s: Snapshot, id: string): Named | undefined {
  for (const rows of [s.items, s.claims, s.rules, s.checks, s.attributes, s.transitions] as Named[][]) {
    const r = rows.find((x) => idOf(x) === id);
    if (r) return r;
  }
  // Markdown spine records last: an entity can be a Concept note, named by kbId or file stem.
  return (s.assertions.find((a) => idOf(a) === id) ??
    s.concepts.find((c) => conceptKeys(c).includes(id))) as Named | undefined;
}

/** The ids a model record can use for a concept: its kbId and its file stem. */
export function conceptKeys(c: KbRecordBase & { path?: string | null }): string[] {
  const stem = (c.path ?? c.ref?.notePath)?.split("/").pop()?.replace(/\.md$/i, "");
  return [idOf(c), stem].filter((k): k is string => !!k);
}

export const itemById = (s: Snapshot, id: string) => s.items.find((i) => idOf(i) === id);
const ruleById = (s: Snapshot, id: string) => s.rules.find((r) => idOf(r) === id);

// ---- Severity

const SEVERITY: Record<string, number> = { critical: 0, high: 1, medium: 2, low: 3 };
const severityRank = (v: string | null | undefined) => SEVERITY[norm(v)] ?? 4;
export const isSevere = (v: string | null | undefined) => severityRank(v) <= 1;
export const bySeverity = <T extends { severity?: string | null }>(a: T, b: T) =>
  severityRank(a.severity) - severityRank(b.severity);

// ---- Claims about a record

const names = (c: KbClaimRow, id: string) => ids(c.subjectIds).includes(id) || ids(c.objectIds).includes(id);
const namesAny = (c: KbClaimRow, set: ReadonlySet<string>) =>
  [...ids(c.subjectIds), ...ids(c.objectIds)].some((x) => set.has(x));

/** An open risk or tension (opportunities excluded). */
export const isOpenRisk = (c: KbClaimRow) =>
  (norm(c.kind) === "tension" || norm(c.kind) === "risk") && isClaimOpenStatus(c.status);

/** Open risks and tensions naming any of `ids` as subject, most severe first. The one count of
 * a record's open risks on every page. */
export function openRisksFor(s: Snapshot, subjectIds: string | readonly string[]): KbClaimRow[] {
  const set = new Set(typeof subjectIds === "string" ? [subjectIds] : subjectIds);
  return s.claims.filter((c) => isOpenRisk(c) && ids(c.subjectIds).some((x) => set.has(x))).sort(bySeverity);
}

/** Active decisions naming any of `ids`. */
export function decisionsFor(s: Snapshot, subjectIds: readonly string[]): KbClaimRow[] {
  const set = new Set(subjectIds);
  return s.claims.filter(
    (c) => norm(c.kind) === "decision" && isActiveDecisionStatus(c.status) && namesAny(c, set),
  );
}

export type EvidenceRow = { id: string; record: Named; claim?: KbClaimRow; assertion?: KbAssertionRow };

/** What backs a record: claims naming it that are not risks or decisions, then the KB claims and
 * assertions its own `evidence` field cites. */
/** Opportunities ("Win: ...") are steering, not evidence. */
const isOpportunity = (c: KbClaimRow) => norm(c.subkind) === "opportunity" || norm(c.kind) === "opportunity";

export function evidenceFor(s: Snapshot, subjectIds: readonly string[], cited: readonly string[] = []): EvidenceRow[] {
  const set = new Set(subjectIds);
  const out = new Map<string, EvidenceRow>();
  for (const c of s.claims) {
    const kind = norm(c.kind);
    // Follow-ups are commitments, not evidence; record pages list them on their own.
    if (kind === "tension" || kind === "risk" || kind === "decision" || kind === "follow-up" || isOpportunity(c) || !namesAny(c, set)) continue;
    out.set(idOf(c), { id: idOf(c), record: c, claim: c });
  }
  for (const id of cited) {
    if (out.has(id)) continue;
    const claim = s.claims.find((c) => idOf(c) === id);
    if (claim) {
      if (!isOpportunity(claim)) out.set(id, { id, record: claim, claim });
      continue;
    }
    const assertion = s.assertions.find((a) => idOf(a) === id);
    if (assertion) out.set(id, { id, record: assertion as Named, assertion });
  }
  return [...out.values()];
}

/** Claims that support a rule (or other record), with the claims that say it is broken apart. */
export function supportOf(s: Snapshot, id: string) {
  const about = s.claims.filter((c) => names(c, id) && !["tension", "risk", "decision", "follow-up"].includes(norm(c.kind)));
  const breaks = about.filter((c) => norm(c.predicate) === "violates" || norm(c.kind) === "specimen");
  return { supports: about.filter((c) => !breaks.includes(c)), breaks };
}

// ---- Checks

type CheckState = "passing" | "failing" | "not run";
export function checkState(c: KbCheckRow): CheckState {
  const v = norm(c.evalStatus);
  // ponytail: mirrors PASSING/FAILING_EVAL_STATUSES in lib/modeling-core.mjs; export those if they grow.
  if (["passing", "pass", "passed", "verified", "ok", "green"].includes(v)) return "passing";
  if (["failing", "fail", "failed", "error", "red", "broken", "stale"].includes(v)) return "failing";
  return "not run";
}
export const checksVerifying = (s: Snapshot, ruleId: string) =>
  s.checks.filter((c) => ids(c.verifiesIds).includes(ruleId));

/** A rule's check coverage in one word, and the checks behind it. */
export function ruleCheckCoverage(s: Snapshot, ruleId: string) {
  const checks = checksVerifying(s, ruleId);
  const states = checks.map(checkState);
  const state: CheckState | "no check" = !checks.length
    ? "no check"
    : states.includes("failing")
      ? "failing"
      : states.includes("passing")
        ? "passing"
        : "not run";
  return { checks, state };
}

/** Checks that test a record directly or verify one of `ruleIds`. */
export function checksTouching(s: Snapshot, id: string, ruleIds: readonly string[]) {
  const rules = new Set(ruleIds);
  return s.checks.filter((c) => ids(c.subjectIds).includes(id) || ids(c.verifiesIds).some((r) => rules.has(r)));
}

// ---- Workflows, steps, handlers

export const workflowsOf = (s: Snapshot): WorkflowSwimlane[] => s.workflows?.workflows ?? [];

export function stepById(s: Snapshot, id: string) {
  for (const wf of workflowsOf(s)) {
    const step = wf.steps.find((st) => st.id === id);
    if (step) return { workflow: wf, step };
  }
  return undefined;
}

/** Rules a step requires: the ones it names and the ones that name it. */
function rulesForStep(s: Snapshot, step: WorkflowStepSummary): KbRuleRow[] {
  const named = ids(step.item.enforcesIds);
  const out = s.rules.filter((r) => named.includes(idOf(r)) || ids(r.appliesToIds).includes(step.id));
  return out.sort(bySeverity);
}

export type StepRuleCoverage = {
  rule: KbRuleRow;
  covered: boolean;
  /** Handlers on a surface the rule applies to (every handler when the rule names no surface). */
  relevant: KbItemRow[];
  /** Relevant handlers that record no enforcement. */
  missing: KbItemRow[];
};

/** A step's rule counts as covered when any of its active, as-is handlers on a surface the rule
 * applies to enforces it; a planned enforcer does not cover it yet. */
export function stepRuleCoverage(s: Snapshot, step: WorkflowStepSummary): StepRuleCoverage[] {
  const handlers = step.handledByIds.map((h) => itemById(s, h)).filter((h): h is KbItemRow => !!h);
  return rulesForStep(s, step).map((rule) => {
    const surfaces = ids(rule.appliesToSurfaceKinds);
    const relevant = surfaces.length
      ? handlers.filter((h) => surfaces.includes(String(h.surfaceKind ?? "")))
      : handlers;
    const enforces = (h: KbItemRow) => isActiveEnforcingComponent(h) && ids(h.enforcesIds).includes(idOf(rule));
    const covered = relevant.some(enforces);
    return { rule, covered, relevant, missing: covered ? [] : relevant.filter((h) => !enforces(h)) };
  });
}

/** Steps a component handles, grouped by workflow in workflow order. */
export function stepsHandledBy(s: Snapshot, componentId: string) {
  return workflowsOf(s)
    .map((workflow) => ({ workflow, steps: workflow.steps.filter((st) => st.handledByIds.includes(componentId)) }))
    .filter((g) => g.steps.length);
}

/** Open risks on a step: naming the step or one of its handlers. */
export const stepRisks = (s: Snapshot, step: WorkflowStepSummary) => openRisksFor(s, [step.id, ...step.handledByIds]);

/** Every id a workflow's risks may name: the workflow, its steps, and their handlers. */
export const workflowScope = (wf: WorkflowSwimlane) => [
  wf.id,
  ...wf.steps.flatMap((st) => [st.id, ...st.handledByIds]),
];

// ---- Rules and their enforcers

/** Components (and transitions) that record enforcement of a rule. */
export function enforcersOf(s: Snapshot, ruleId: string) {
  return {
    items: s.items.filter((i) => norm(i.kind) !== "step" && ids(i.enforcesIds).includes(ruleId)),
    transitions: s.transitions.filter((t) => ids(t.enforcesIds).includes(ruleId)),
  };
}

/** Steps that require a rule, each with its coverage of that rule. */
export function stepsRequiring(s: Snapshot, ruleId: string) {
  return workflowsOf(s).flatMap((workflow) =>
    workflow.steps.flatMap((step) => {
      const cov = stepRuleCoverage(s, step).find((c) => idOf(c.rule) === ruleId);
      return cov ? [{ workflow, step, coverage: cov }] : [];
    }),
  );
}

/** Rules a component enforces, each with its check coverage, most severe first. */
export function rulesEnforcedBy(s: Snapshot, item: KbItemRow) {
  return ids(item.enforcesIds)
    .map((id) => ruleById(s, id))
    .filter((r): r is KbRuleRow => !!r)
    .sort(bySeverity)
    .map((rule) => ({ rule, ...ruleCheckCoverage(s, idOf(rule)) }));
}

/** Step gaps a component is responsible for: steps it handles where it is a relevant handler
 * of an uncovered rule. */
export function gapsOfHandler(s: Snapshot, componentId: string) {
  return stepsHandledBy(s, componentId).flatMap(({ workflow, steps }) =>
    steps.flatMap((step) =>
      stepRuleCoverage(s, step)
        .filter((c) => c.missing.some((h) => idOf(h) === componentId))
        .map((c) => ({ workflow, step, rule: c.rule })),
    ),
  );
}

// ---- Structure

/** Parents from the root down: item parents, an attribute's owner, a transition's behavior. */
export function parentChain(s: Snapshot, found: FoundRecord): Named[] {
  const firstParent = (r: Named | undefined): string | undefined => {
    if (!r) return undefined;
    const row = r as KbItemRow & KbAttributeRow & KbTransitionRow;
    return ids(row.parentIds)[0] ?? ids(row.ownerIds)[0] ?? ids(row.behaviorIds)[0];
  };
  const chain: Named[] = [];
  const seen = new Set<string>([idOf(found.row)]);
  let next = firstParent(found.row as Named);
  while (next && !seen.has(next)) {
    seen.add(next);
    const parent = lookup(s, next);
    if (!parent) break;
    chain.unshift(parent);
    next = firstParent(parent);
  }
  return chain;
}

/** Concepts a record names, by kbId or note slug. */
export function conceptsOf(s: Snapshot, conceptIds: readonly string[]): KbConceptRow[] {
  return conceptIds
    .map((id) =>
      s.concepts.find((c) => conceptKeys(c).includes(id)),
    )
    .filter((c): c is KbConceptRow => !!c);
}

/** Items that depend on a component. */
export const dependentsOf = (s: Snapshot, id: string) => s.items.filter((i) => ids(i.dependsOnIds).includes(id));

/** Every record whose relationship fields name `id`, grouped by how they name it. */
export function inboundOf(s: Snapshot, id: string) {
  const groups = new Map<string, Named[]>();
  const add = (label: string, r: Named) => groups.set(label, [...(groups.get(label) ?? []), r]);
  const rel = (r: Named, fields: [string, readonly string[] | null | undefined][]) => {
    for (const [label, v] of fields) if (ids(v).includes(id)) add(label, r);
  };
  for (const i of s.items)
    rel(i, [
      ["Contains", i.parentIds],
      ["Handles", i.handledByIds],
      ["Used by", i.dependsOnIds],
      ["Governs", i.governedByIds],
    ]);
  for (const a of s.attributes)
    rel(a, [
      ["Attributes", a.ownerIds],
      ["Referenced by", a.referencesEntityIds],
    ]);
  for (const t of s.transitions)
    rel(t, [
      ["Transitions", t.behaviorIds],
      ["Transitions out", t.fromStateIds],
      ["Transitions in", t.toStateIds],
      ["Transitions it triggers", t.eventIds],
      ["Emits", t.emittedByIds],
      ["Handles", t.handledByIds],
    ]);
  for (const r of s.rules) rel(r, [["Rules that apply", r.appliesToIds]]);
  for (const c of s.checks) rel(c, [["Checks", c.subjectIds]]);
  return groups;
}

/** Rules the invariant coverage matrix does not mark covered: the rows Curation's coverage tab
 * counts as gaps. */
export const ruleGaps = (s: Pick<NativeModelSnapshotResult, "thinIce">) =>
  (s.thinIce?.layers.invariantCoverage.rows ?? []).filter((r) => r.coverageStatus !== "covered");

/** Rules with at least one failing check. */
export const rulesWithFailingCheck = (s: Snapshot) =>
  s.rules.filter((r) => ruleCheckCoverage(s, idOf(r)).state === "failing");
