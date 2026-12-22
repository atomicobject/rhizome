// The project's most pressing risks, for Decision check: which records come first, and why each
// one is there.
import { nameOf, idOf, ids, bySeverity, enforcersOf, isOpenRisk, isSevere } from "./lib/records.ts";
import { ruleCheckCoverage, workflowsOf } from "./lib/records.ts";
import { words } from "./lib/labels.ts";
import type { KbClaimRow, KbRuleRow, NativeModelSnapshotResult } from "./lib/modeling.ts";
import type { Task } from "./model-record.tsx";

export type Need = {
  id: string;
  record: KbClaimRow | KbRuleRow;
  /** Lower is more pressing. */
  rank: number;
  severity?: string | null;
  kind: string;
  title: string;
  reason: string;
  task: Task;
  /** The rule a risk row names in its reason. */
  rule?: string;
};

const RANK = { breaksFailing: 0, ruleFailing: 1, risk: 2, ruleNoCheck: 3 };
export const failing = (n: Need) => n.rank <= RANK.ruleFailing;

function riskNeed(native: NativeModelSnapshotResult, c: KbClaimRow): Need | undefined {
  const id = idOf(c);
  const named = new Set([...ids(c.subjectIds), ...ids(c.objectIds)]);
  const rules = native.rules.filter((r) => named.has(idOf(r))).sort(bySeverity);
  const broken = rules.find((r) => ruleCheckCoverage(native, idOf(r)).state === "failing");
  const hit = workflowsOf(native)
    .flatMap((wf) => wf.steps.map((step, i) => ({ wf, step, n: step.order ?? i + 1 })))
    .find(({ step }) => named.has(step.id) || step.handledByIds.some((h) => named.has(h)));
  const rule = broken ?? rules.at(0);
  const reason = broken
    ? `Breaks a rule whose check is failing: ${nameOf(broken)}`
    : rule
      ? `Puts at risk ${nameOf(rule)}`
      : hit && `Affects step ${hit.n} of ${hit.wf.name}`;
  if (!reason) return undefined;
  const title = c.headline || c.title || id;
  const kind = (c.subkind || c.kind || "risk").toLowerCase();
  return {
    id,
    record: c,
    rank: broken ? RANK.breaksFailing : RANK.risk,
    rule: rule && idOf(rule),
    severity: c.severity,
    kind,
    title,
    reason,
    task: {
      label: "Plan approach",
      prompt: `Using the kb skill (references/steer.md), plan an approach for the ${kind} "${title}" (${id}): weigh the evidence on each side, say who should decide, and recommend the cheapest effective next step. Write nothing until I confirm.`,
    },
  };
}

const FAILED = ["failing", "fail", "failed", "broken", "stale"];
function ruleNeed(native: NativeModelSnapshotResult, r: KbRuleRow): Need | undefined {
  const id = idOf(r);
  const { checks, state } = ruleCheckCoverage(native, id);
  let rank: number;
  let reason: string;
  if (state === "failing" && isSevere(r.severity)) {
    rank = RANK.ruleFailing;
    const check = checks.find((c) => FAILED.includes((c.evalStatus ?? "").toLowerCase()));
    reason = check ? `Its check is failing: ${nameOf(check)}` : "Its check is failing";
  } else if (state === "no check" && (r.severity ?? "").toLowerCase() === "critical") {
    rank = RANK.ruleNoCheck;
    const { items, transitions } = enforcersOf(native, id);
    reason =
      items.length + transitions.length
        ? "No check recorded"
        : "No check, and no component records enforcing it";
  } else return undefined;
  const title = nameOf(r);
  return {
    id,
    record: r,
    rank,
    severity: r.severity,
    kind: "rule",
    title,
    reason,
    task: {
      label: "Close the gap",
      prompt: `Using the kb skill (references/challenge.md), close the gap on the rule "${title}" (${id}): ${reason.toLowerCase()}. Propose the enforcement or check to record in model/, from the evidence. Write nothing until I confirm.`,
    },
  };
}

const NEEDS_MAX = 5;
export const WHY =
  "Up to five, most pressing first: risks that break a rule whose check is failing, then severe rules whose check is failing, then other severe open risks, then critical rules with no check.";

export function needsOf(native: NativeModelSnapshotResult): Need[] {
  const all = [
    ...native.claims
      .filter((c) => isOpenRisk(c) && isSevere(c.severity))
      .map((c) => riskNeed(native, c)),
    ...native.rules.map((r) => ruleNeed(native, r)),
  ].filter((n): n is Need => !!n);
  // A rule a risk already names does not get its own row.
  const named = new Set(all.map((n) => n.rule));
  return all
    .filter((n) => n.kind !== "rule" || !named.has(n.id))
    .sort((a, b) => a.rank - b.rank || bySeverity(a, b))
    .slice(0, NEEDS_MAX);
}

/** "1 severe rule", "2 severe risks": counted by kind, in the list's order. */
export function tally(needs: Need[]): string[] {
  const counts = new Map<string, number>();
  for (const n of needs) {
    const key = `severe ${words(n.kind)}`;
    counts.set(key, (counts.get(key) ?? 0) + 1);
  }
  return [...counts].map(([key, n]) => `${n} ${key}${n === 1 ? "" : "s"}`);
}
