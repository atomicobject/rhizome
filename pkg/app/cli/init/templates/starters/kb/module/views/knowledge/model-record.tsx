// One reading of a model record, used twice: the leaf beside any list that names it, and its own
// page (record.tsx). `describe` says what the record is, what it answers, and the parts it has;
// what a part names is another record, with a leaf of its own.
import type { ReactNode } from "react";
import { Flag, Mark } from "@rhizome/kit";
import type { LeafFact } from "@rhizome/kit";
import {
  bucketOf,
  isOpen,
  meetingName,
  orgShort,
  owedLabel,
  owedToUs,
  shortDay,
} from "./lib/follow-ups.ts";
import type { FollowUp } from "./lib/follow-ups.ts";
import { capital, plural, sentence, words } from "./lib/labels.ts";
import type {
  KbAttributeRow,
  KbCheckRow,
  KbClaimRow,
  KbItemRow,
  KbRecordBase,
  KbRuleRow,
  KbTransitionRow,
  WorkflowStepSummary,
  WorkflowSwimlane,
} from "./lib/modeling.ts";
import {
  checkState,
  checksTouching,
  checksVerifying,
  conceptsOf,
  decisionsFor,
  dependentsOf,
  enforcersOf,
  evidenceFor,
  findRecord,
  gapsOfHandler,
  idOf,
  ids,
  inboundOf,
  isSevere,
  itemById,
  lookup,
  nameOf,
  openRisksFor,
  parentChain,
  ruleCheckCoverage,
  rulesEnforcedBy,
  stepById,
  stepRisks,
  stepRuleCoverage,
  stepsHandledBy,
  stepsRequiring,
  supportOf,
  workflowScope,
  workflowsOf,
} from "./lib/records.ts";
import type { FoundRecord, Snapshot } from "./lib/records.ts";
import { REQUESTS } from "./follow-ups.tsx";

export type Named = KbRecordBase & { name?: string | null; headline?: string | null };
export type Field = { name: string; values: string[] };
/** One thing a part names. `record` gives it a leaf and a page. */
export type PartRow = {
  key: string;
  record?: Named;
  mark?: ReactNode;
  title?: ReactNode;
  detail?: ReactNode;
  /** What it is to the record, in a word or two. */
  what?: ReactNode;
  /** How it stands. */
  state?: ReactNode;
};
export type Part = { id: string; title: string; note?: string; rows: PartRow[] };
export type Task = { label: string; prompt: string };
export type Description = {
  id: string;
  record: Named;
  kind: string;
  mark: ReactNode;
  title: string;
  /** The title is a sentence someone said or asked, not a thing's name. */
  sentence: boolean;
  /** What stands out about it, then the fact that qualifies it. */
  verdict?: ReactNode;
  after?: ReactNode;
  text?: string;
  facts: (LeafFact & { wide?: boolean })[];
  parts: Part[];
  tasks: Task[];
  steps?: { key: string; label: string; trouble: boolean }[];
};
/** What a description reads besides the snapshot. */
export type Extra = { fields?: Field[]; followUps?: FollowUp[]; today: string };

const low = (v?: string | null) => (v ?? "").trim().toLowerCase();
export const fieldValues = (fields: Field[] | undefined, name: string) =>
  fields?.find((f) => f.name === name)?.values.filter(Boolean) ?? [];
export const listed = (xs: string[]) =>
  xs.length > 1 ? `${xs.slice(0, -1).join(", ")} and ${xs.at(-1)}` : (xs[0] ?? "");

const day = (v?: string | null) => {
  if (!v) return "";
  const d = new Date(/^\d{4}-\d{2}-\d{2}$/.test(v) ? `${v}T00:00:00` : v);
  return Number.isNaN(d.getTime())
    ? v
    : d.toLocaleDateString("en-US", {
        month: "short",
        day: "numeric",
        ...(d.getFullYear() === new Date().getFullYear() ? {} : { year: "numeric" }),
      });
};

// ---- What a record is and how it stands

type Row = Named & {
  kind?: string | null;
  subkind?: string | null;
  surfaceKind?: string | null;
  ruleKind?: string | null;
  checkKind?: string | null;
  dataType?: string | null;
  transitionKind?: string | null;
};
type Shape = FoundRecord["type"] | "assertion" | "concept" | "missing";

/** Which of the model's shapes a record has. A row carries its type only when the read asked. */
export function shapeOf(snap: Snapshot, r: Named): Shape {
  const has = (rows: readonly unknown[]) => rows.includes(r);
  if (has(snap.items)) return "item";
  if (has(snap.claims)) return "claim";
  if (has(snap.rules)) return "rule";
  if (has(snap.checks)) return "check";
  if (has(snap.attributes)) return "attribute";
  if (has(snap.transitions)) return "transition";
  if (has(snap.assertions)) return "assertion";
  if (has(snap.concepts)) return "concept";
  return "missing";
}
export const asFound = (snap: Snapshot, r: Named): FoundRecord | undefined => {
  const type = shapeOf(snap, r);
  return type === "assertion" || type === "concept" || type === "missing"
    ? undefined
    : ({ type, row: r } as FoundRecord);
};

export function claimKind(c: Pick<KbClaimRow, "kind" | "subkind">): string {
  const kind = low(c.kind);
  const sub = low(c.subkind);
  if ((kind === "tension" || kind === "hypothesis") && (sub === "risk" || sub === "opportunity"))
    return sentence(sub);
  if (kind === "assertion" || !kind) return "Claim";
  if (kind === "specimen") return "Example";
  if (kind === "follow-up") return "Follow-up";
  return sentence(kind);
}

/** What a record is, in a word or two: "Web UI component", "Rule", "Risk". */
export function kindOfRecord(snap: Snapshot, r: Named): string {
  const row = r as Row;
  switch (shapeOf(snap, r)) {
    case "claim":
      return claimKind(row);
    case "rule":
      return row.ruleKind ? sentence(row.ruleKind) : "Rule";
    case "check":
      return row.checkKind ? sentence(row.checkKind) : "Check";
    case "attribute":
      return "Attribute";
    case "transition":
      return "Transition";
    case "assertion":
      return row.kind ? sentence(row.kind) : "Assertion";
    case "concept":
      return "Topic";
    case "item":
      return row.kind === "component" && row.surfaceKind
        ? `${sentence(row.surfaceKind)} component`
        : sentence(row.kind) || "Record";
    default:
      return "Not in the model";
  }
}

const CHECK_FILL = {
  passing: "done",
  failing: "solid",
  "not run": "ring",
  "no check": "ring",
} as const;
/** A check's outcome, or the outcome of the checks on a rule. */
export const OutcomeMark = ({ state }: { state: keyof typeof CHECK_FILL }) => (
  <Mark
    kind="outcome"
    fill={CHECK_FILL[state]}
    color={state === "failing" ? "var(--accent-ink)" : undefined}
    label={capital(state)}
  />
);
export const Outcome = ({ state }: { state: keyof typeof CHECK_FILL }) =>
  state === "failing" ? (
    <Flag tone="risk" label="Its last run failed">
      Failing
    </Flag>
  ) : (
    capital(state)
  );
/** A rule nothing is recorded as enforcing here. */
export const GapFlag = () => (
  <Flag tone="warning" label="Nothing records enforcing the rule here">
    Gap
  </Flag>
);
/** When a follow-up is owed, flagged once its date has passed. `short` says only how late it is. */
export function Owed({ f, today, short }: { f: FollowUp; today: string; short?: boolean }) {
  const { text, risk } = owedLabel(f, today);
  return risk ? (
    <Flag tone="risk" label="Its date has passed">
      {short ? text.split(" · ")[1] : text.replace(" · ", ", ")}
    </Flag>
  ) : (
    text
  );
}

const ITEM_COLOR: Record<string, string> = {
  workflow: "var(--type-1)",
  step: "var(--type-1)",
  component: "var(--type-3)",
  entity: "var(--type-5)",
  attribute: "var(--type-5)",
  behavior: "var(--type-6)",
  state: "var(--type-6)",
  event: "var(--type-6)",
  transition: "var(--type-6)",
};
export function RecordMark({ snap, record }: { snap: Snapshot; record: Named }) {
  const row = record as KbClaimRow & Row;
  const shape = shapeOf(snap, record);
  const label = kindOfRecord(snap, record);
  if (shape === "check") return <OutcomeMark state={checkState(record as KbCheckRow)} />;
  if (shape === "rule") return <OutcomeMark state={ruleCheckCoverage(snap, idOf(record)).state} />;
  if (shape === "claim") {
    const kind = low(row.kind);
    const status = low(row.status);
    if (kind === "follow-up")
      return (
        <Mark
          kind="commitment"
          fill={status === "done" ? "done" : status === "dropped" ? "dashed" : "ring"}
          label={sentence(row.status) || "Open"}
        />
      );
    if (["decision", "tension", "risk", "hypothesis", "question"].includes(kind)) {
      const settled = ["resolved", "closed", "decided", "accepted", "active", "answered"].includes(
        status,
      );
      return (
        <Mark
          kind="decision"
          fill={
            ["superseded", "withdrawn", "rejected"].includes(status)
              ? "dashed"
              : settled
                ? "done"
                : "ring"
          }
          label={[label, status && words(status)].filter(Boolean).join(", ")}
        />
      );
    }
    return <Mark kind="type" color="var(--type-4)" label={label} />;
  }
  const color =
    shape === "assertion"
      ? "var(--type-4)"
      : shape === "concept"
        ? "var(--type-2)"
        : (ITEM_COLOR[shape === "item" ? low(row.kind) : shape] ?? "var(--text-faint)");
  return <Mark kind="type" color={color} label={label} />;
}

/** How a record stands, in the last column of any list of them. */
export function stateOf(snap: Snapshot, r: Named): ReactNode {
  const row = r as KbClaimRow & Row;
  switch (shapeOf(snap, r)) {
    case "check":
      return <Outcome state={checkState(r as KbCheckRow)} />;
    case "rule":
      return <Outcome state={ruleCheckCoverage(snap, idOf(r)).state} />;
    case "claim":
      return low(row.kind) === "decision"
        ? day(row.decidedOn) || sentence(row.status)
        : row.severity
          ? sentence(row.severity)
          : sentence(row.status);
    case "item":
      return capital(
        [words((r as KbItemRow).status), words((r as KbItemRow).mode)].filter(Boolean).join(", "),
      );
    default:
      return null;
  }
}

// ---- Parts

const rowOf = (snap: Snapshot, r: Named, over: Partial<PartRow> = {}): PartRow => ({
  key: idOf(r) || nameOf(r),
  record: r,
  what: kindOfRecord(snap, r),
  state: stateOf(snap, r),
  ...over,
});
const part = (id: string, title: string, rows: PartRow[], note?: string): Part[] =>
  rows.length ? [{ id, title, rows, note }] : [];
const named = (snap: Snapshot, list: readonly string[] | null | undefined) =>
  ids(list).map((id) => lookup(snap, id) ?? ({ kbId: id } as Named));

/** The phrases for who said a claim: "Ines, as the client". */
export const said = (c: Pick<KbClaimRow, "provenanceSpeaker" | "provenanceSpeakerRole">) => {
  const role = c.provenanceSpeakerRole;
  if (!c.provenanceSpeaker) return "";
  if (!role) return c.provenanceSpeaker;
  return `${c.provenanceSpeaker}, as ${role === "stakeholder" ? "the client" : role === "end-user" ? "a user" : `the ${words(role)}`}`;
};

const riskRow = (snap: Snapshot, c: KbClaimRow, detail?: ReactNode) =>
  rowOf(snap, c, { detail, what: `${claimKind(c)}` });

/** What every record has whatever its kind: decisions, evidence, follow-ups, topics. */
function shared(
  snap: Snapshot,
  r: Named,
  x: Extra,
  scope: string[],
  withEvidence: boolean,
): Part[] {
  const id = idOf(r);
  const row = r as { conceptIds?: string[] | null; evidenceIds?: string[] | null };
  const follow = (x.followUps ?? []).filter(
    (f) =>
      f.id !== id && (f.advances.some((a) => a.id === id) || f.closings.some((c) => c.id === id)),
  );
  return [
    ...part(
      "decisions",
      "Decisions",
      decisionsFor(snap, scope)
        .filter((d) => idOf(d) !== id)
        .map((d) => rowOf(snap, d, { what: ids(d.deciders).join(", ") || "Decision" })),
    ),
    ...(withEvidence
      ? part(
          "evidence",
          "Evidence",
          evidenceFor(snap, scope, ids(row.evidenceIds)).map((e) =>
            rowOf(snap, e.record, { state: e.claim?.provenanceSpeaker }),
          ),
        )
      : []),
    ...part(
      "follow-ups",
      "Follow-ups",
      follow.map((f) => followUpRow(snap, f, x.today)),
    ),
    ...part(
      "topics",
      "Topics",
      conceptsOf(snap, ids(row.conceptIds)).map((c) => rowOf(snap, c as Named)),
    ),
  ];
}

/** A follow-up as a row: who owes it, and when. */
export function followUpRow(snap: Snapshot, f: FollowUp, today: string): PartRow {
  return {
    key: f.id,
    record: lookup(snap, f.id) ?? ({ kbId: f.id, headline: f.headline, ref: f.ref } as Named),
    mark: <FollowUpMark f={f} />,
    title: f.headline,
    what: f.owners.map((o) => o.name).join(" and "),
    state: <Owed f={f} today={today} short />,
  };
}
export const FollowUpMark = ({ f }: { f: FollowUp }) => (
  <Mark
    kind="commitment"
    fill={
      f.status === "done"
        ? "done"
        : f.status === "dropped"
          ? "dashed"
          : f.owners.some((o) => o.home)
            ? owedToUs(f)
              ? "half"
              : "solid"
            : "ring"
    }
    label={
      f.status !== "open"
        ? sentence(f.status)
        : f.owners.some((o) => o.home)
          ? "Open, yours"
          : "Open, owed to you"
    }
  />
);

// ---- By kind

const STEP_NO = (st: WorkflowStepSummary, i: number) => st.order ?? i + 1;

/** What leaves a step's rules uncovered, a sentence for each handler. */
function stepGaps(snap: Snapshot, step: WorkflowStepSummary) {
  return stepRuleCoverage(snap, step)
    .filter((c) => !c.covered)
    .map((c) => ({
      rule: c.rule,
      why: c.missing.length
        ? `${listed(c.missing.map((h) => nameOf(h)))} ${c.missing.length === 1 ? "records" : "record"} no enforcement of it`
        : `No handler of this step runs on ${ids(c.rule.appliesToSurfaceKinds).map(words).join(" or ") || "its surface"}, where it applies`,
    }));
}

function stepDescription(snap: Snapshot, wf: WorkflowSwimlane, step: WorkflowStepSummary) {
  const at = wf.steps.indexOf(step);
  const coverage = stepRuleCoverage(snap, step);
  const gaps = new Map(stepGaps(snap, step).map((g) => [idOf(g.rule), g.why]));
  const risks = stepRisks(snap, step);
  const from = wf.handoffs.find((h) => h.crossActor && h.toStepId === step.id);
  const to = wf.handoffs.find((h) => h.crossActor && h.fromStepId === step.id);
  const facts: LeafFact[] = [
    { label: "Who acts", value: step.actor },
    {
      label: "Handed over",
      value: [
        from && `From ${from.fromActor || "nobody named"}`,
        to && `${from ? "then to" : "To"} ${to.toActor || "nobody named"}`,
      ]
        .filter(Boolean)
        .join(", "),
    },
    { label: "Status", value: step.status && step.status !== "active" && sentence(step.status) },
  ];
  const parts = [
    ...part(
      "handlers",
      "Handled by",
      step.handledByIds.map((h) => rowOf(snap, itemById(snap, h) ?? { kbId: h })),
    ),
    ...part(
      "rules",
      "Rules it must keep",
      coverage.map((c) =>
        rowOf(snap, c.rule, {
          detail: gaps.get(idOf(c.rule)),
          state: c.covered ? "Enforced" : <GapFlag />,
        }),
      ),
    ),
    ...part(
      "risks",
      "Open risks",
      risks.map((r) => riskRow(snap, r)),
    ),
  ];
  const trouble = [
    gaps.size && plural(gaps.size, "rule gap"),
    risks.length && plural(risks.length, "open risk"),
  ]
    .filter(Boolean)
    .join(" and ");
  return {
    kind: `Step ${STEP_NO(step, at)} of ${wf.steps.length}`,
    verdict: trouble && `${capital(trouble)}.`,
    text: step.item.summary ?? undefined,
    facts: [{ label: "Workflow", value: wf.name }, ...facts],
    parts,
  };
}

/** A step as a row of its workflow: its number, who takes over, and what troubles it. */
export function stepRow(
  snap: Snapshot,
  wf: WorkflowSwimlane,
  step: WorkflowStepSummary,
  i: number,
): PartRow {
  const gaps = stepGaps(snap, step).length;
  const risks = stepRisks(snap, step).length;
  const from = wf.handoffs.find((h) => h.crossActor && h.toStepId === step.id);
  const actor = step.actor || "Nobody named";
  return {
    key: step.id,
    record: step.item,
    mark: <span className="ak-step">{STEP_NO(step, i)}</span>,
    detail: from ? `${actor} takes over from ${from.fromActor || "nobody named"}` : actor,
    what: step.handledByIds.map((h) => nameOf(itemById(snap, h) ?? { kbId: h })).join(", "),
    state: [gaps && plural(gaps, "gap"), risks && plural(risks, "risk")].filter(Boolean).join(", "),
  };
}

function workflowDescription(snap: Snapshot, wf: WorkflowSwimlane) {
  const trouble = wf.steps.filter((s) => stepGaps(snap, s).length || stepRisks(snap, s).length);
  const handoffs = wf.handoffs.filter((h) => h.crossActor).length;
  const scope = new Set(wf.steps.flatMap((s) => [s.id, ...s.handledByIds]));
  // A risk on the workflow itself has no step to sit on.
  const own = openRisksFor(snap, workflowScope(wf)).filter(
    (r) => !ids(r.subjectIds).some((x) => scope.has(x)),
  );
  return {
    verdict: wf.steps.length
      ? trouble.length
        ? `${trouble.length} of ${plural(wf.steps.length, "step")} ${trouble.length === 1 ? "carries" : "carry"} an open risk or a rule gap.`
        : "No step carries an open risk or a rule gap."
      : "It has no steps yet.",
    after: handoffs
      ? `Work changes hands ${handoffs === 1 ? "once" : `${handoffs} times`}.`
      : undefined,
    text: wf.item.summary ?? undefined,
    facts: [
      { label: "Mode", value: sentence(wf.item.mode) },
      { label: "Status", value: sentence(wf.status) },
    ],
    parts: [
      ...part(
        "steps",
        "Steps",
        wf.steps.map((s, i) => stepRow(snap, wf, s, i)),
      ),
      ...part(
        "risks",
        "Risks on the whole workflow",
        own.map((r) => riskRow(snap, r)),
      ),
    ],
    steps: wf.steps.map((s, i) => ({
      key: s.id,
      label: `${STEP_NO(s, i)}. ${s.name}`,
      trouble: trouble.includes(s),
    })),
  };
}

function componentDescription(snap: Snapshot, item: KbItemRow, x: Extra) {
  const id = idOf(item);
  const risks = openRisksFor(snap, id);
  const rules = rulesEnforcedBy(snap, item);
  const ruleIds = ids(item.enforcesIds);
  const checks = checksTouching(snap, id, ruleIds);
  const failing = checks.filter((c) => checkState(c) === "failing");
  const gaps = gapsOfHandler(snap, id);
  const steps = stepsHandledBy(snap, id);
  const handled = steps.reduce((n, g) => n + g.steps.length, 0);
  const severe = risks.filter((r) => isSevere(r.severity));
  const trouble = [
    severe.length && plural(severe.length, "severe risk"),
    failing.length && plural(failing.length, "failing check"),
    gaps.length && plural(gaps.length, "rule gap"),
  ].filter((t): t is string => !!t);
  const does = [
    handled && `handles ${plural(handled, "step")}`,
    rules.length && `enforces ${plural(rules.length, "rule")}`,
  ].filter((t): t is string => !!t);
  return {
    verdict: trouble.length
      ? `${capital(listed(trouble))} ${trouble.length === 1 && /^1 /.test(trouble[0]) ? "needs" : "need"} attention.`
      : "Nothing on it needs attention.",
    after: does.length ? `It ${listed(does)}.` : undefined,
    text: item.summary ?? undefined,
    facts: [
      { label: "Surface", value: sentence(item.surfaceKind) },
      { label: "Status", value: sentence(item.status) },
      { label: "Mode", value: sentence(item.mode) },
      { label: "Autonomy", value: sentence(item.autonomy) },
      { label: "Protocol", value: item.protocol },
      { label: "Owner", value: item.owner },
      {
        label: "Hands over when",
        wide: true,
        value: item.humanGate || fieldValues(x.fields, "humanGate")[0],
      },
    ],
    parts: [
      ...part(
        "risks",
        "Open risks",
        risks.map((r) => riskRow(snap, r)),
      ),
      ...part(
        "gaps",
        "Rules it does not enforce yet",
        gaps.map((g) =>
          rowOf(snap, g.rule, {
            key: `${g.step.id}:${idOf(g.rule)}`,
            detail: `Step ${g.step.order ?? ""} of ${g.workflow.name} needs it`,
            state: <GapFlag />,
          }),
        ),
      ),
      ...part(
        "steps",
        "Steps it handles",
        steps.flatMap(({ workflow, steps: list }) =>
          list.map((s) => ({
            ...stepRow(snap, workflow, s, workflow.steps.indexOf(s)),
            detail: [workflow.name, s.actor].filter(Boolean).join(", "),
            what:
              s.handledByIds.length > 1
                ? `With ${listed(s.handledByIds.filter((h) => h !== id).map((h) => nameOf(itemById(snap, h) ?? { kbId: h })))}`
                : "On its own",
          })),
        ),
      ),
      ...part(
        "rules",
        "Rules it enforces",
        rules.map(({ rule, checks: rc }) =>
          rowOf(snap, rule, {
            detail: rc.length
              ? `Tested by ${listed(rc.map((c) => nameOf(c as Named)))}`
              : undefined,
          }),
        ),
      ),
      ...part(
        "checks",
        rules.length ? "Other checks on it" : "Checks on it",
        checks
          .filter((c) => !ids(c.verifiesIds).some((r) => ruleIds.includes(r)))
          .map((c) =>
            rowOf(snap, c, {
              detail:
                (checkState(c) !== "not run" && c.observed) ||
                (rules.length ? "It tests none of the rules this enforces" : undefined),
            }),
          ),
      ),
      ...part(
        "depends",
        "Depends on",
        named(snap, item.dependsOnIds).map((d) => rowOf(snap, d)),
      ),
      ...part(
        "used-by",
        "Used by",
        dependentsOf(snap, id).map((u) => rowOf(snap, u)),
      ),
    ],
  };
}

function ruleDescription(snap: Snapshot, rule: KbRuleRow, x: Extra) {
  const id = idOf(rule);
  const surfaces = ids(rule.appliesToSurfaceKinds);
  const enforcers = enforcersOf(snap, id);
  const cov = (
    snap as {
      thinIce?: {
        layers: {
          invariantCoverage: {
            rows: {
              ruleId: string;
              activeEnforcers?: KbItemRow[];
              plannedEnforcers?: KbItemRow[];
            }[];
          };
        };
      };
    }
  ).thinIce?.layers.invariantCoverage.rows.find((r) => r.ruleId === id);
  const planned = new Set((cov?.plannedEnforcers ?? []).map(idOf));
  const steps = stepsRequiring(snap, id);
  const gapSteps = steps.filter((s) => !s.coverage.covered);
  const checks = checksVerifying(snap, id);
  const { state } = ruleCheckCoverage(snap, id);
  const { supports, breaks } = supportOf(snap, id);
  const risks = openRisksFor(snap, id);
  const nobody = !enforcers.items.length && !enforcers.transitions.length;
  const missing = [
    ...new Map(gapSteps.flatMap((s) => s.coverage.missing).map((h) => [idOf(h), h])).values(),
  ].filter((h) => !enforcers.items.includes(h));
  const uncovered = surfaces.filter(
    (s) =>
      !enforcers.items.some((i) => i.surfaceKind === s) &&
      !missing.some((i) => i.surfaceKind === s),
  );
  // Every step may keep the rule while a surface it applies to has nothing on it.
  const bare = !nobody && !gapSteps.length && uncovered.length > 0;
  const enforced = nobody
    ? "Nothing records enforcing it"
    : gapSteps.length
      ? `Not enforced at ${gapSteps.length} of the ${plural(steps.length, "step")} that ${steps.length === 1 ? "needs" : "need"} it`
      : bare
        ? `Not enforced on ${listed(uncovered.map(words))}`
        : steps.length
          ? "Enforced at every step that needs it"
          : `Enforced in ${plural(enforcers.items.length + enforcers.transitions.length, "place")}`;
  return {
    kind: "Rule",
    verdict:
      state === "failing"
        ? `${plural(checks.filter((c) => checkState(c) === "failing").length, "check")} on it ${checks.filter((c) => checkState(c) === "failing").length === 1 ? "is" : "are"} failing.`
        : `${enforced}.`,
    after:
      state === "failing"
        ? `${enforced}.`
        : state === "no check"
          ? "No check tests it."
          : state === "not run"
            ? `${plural(checks.length, "check")} tests it, and none has run.`.replace(
                /checks tests/,
                "checks test",
              )
            : `${plural(checks.filter((c) => checkState(c) === "passing").length, "check")} on it passing.`,
    facts: [
      { label: "When", wide: true, value: rule.condition },
      { label: "Then", wide: true, value: rule.action },
      { label: "Except when", wide: true, value: fieldValues(x.fields, "exception")[0] },
      { label: "Severity", value: sentence(rule.severity) },
      { label: "Category", value: sentence(fieldValues(x.fields, "category")[0]) },
      { label: "Confirmed", value: sentence(rule.confirmationStatus) },
      { label: "Applies to", value: surfaces.length > 0 && capital(listed(surfaces.map(words))) },
      {
        label: "Not enforced on",
        value: !bare && uncovered.length > 0 && listed(uncovered.map(words)),
      },
    ],
    parts: [
      ...part("gaps", "Where it is not enforced", [
        ...gapSteps.map((s) => ({
          ...stepRow(snap, s.workflow, s.step, s.workflow.steps.indexOf(s.step)),
          key: s.step.id,
          detail: s.coverage.missing.length
            ? `${s.workflow.name}. ${listed(s.coverage.missing.map((h) => nameOf(h)))} ${s.coverage.missing.length === 1 ? "records" : "record"} no enforcement`
            : `${s.workflow.name}. No handler runs where the rule applies`,
          what: "Step",
          state: <GapFlag />,
        })),
      ]),
      ...part("enforced-by", "Enforced by", [
        ...enforcers.items.map((i) =>
          rowOf(snap, i, { state: planned.has(idOf(i)) ? "Planned" : (stateOf(snap, i) ?? null) }),
        ),
        ...enforcers.transitions.map((t) => rowOf(snap, t as Named)),
      ]),
      ...part(
        "steps",
        "Steps that keep it",
        steps
          .filter((s) => s.coverage.covered)
          .map((s) => ({
            ...stepRow(snap, s.workflow, s.step, s.workflow.steps.indexOf(s.step)),
            detail: s.workflow.name,
            what: "Step",
            state: "Enforced",
          })),
      ),
      ...part(
        "checks",
        "Checks",
        checks.map((c) => rowOf(snap, c, { detail: c.observed || c.method })),
      ),
      ...part(
        "broken",
        "Broken by",
        breaks.map((c) => claimRow(snap, c)),
      ),
      ...part(
        "supports",
        "Where it comes from",
        supports.map((c) => claimRow(snap, c)),
      ),
      ...part(
        "risks",
        "Open risks",
        risks.map((r) => riskRow(snap, r)),
      ),
    ],
  };
}
const claimRow = (snap: Snapshot, c: KbClaimRow) =>
  rowOf(snap, c, {
    detail: c.statement && c.statement !== c.headline ? c.statement : undefined,
    state: c.provenanceSpeaker,
  });

const PREDICATE: Record<string, string> = {
  chooses: "Chooses",
  violates: "Breaks",
  supports: "Supports",
  competes_with: "Competes with",
  resolves: "Resolves",
};
function claimDescription(snap: Snapshot, c: KbClaimRow, x: Extra) {
  const kind = claimKind(c);
  const decision = low(c.kind) === "decision";
  const siblings = c.optionGroup
    ? snap.claims.filter((s) => s.optionGroup === c.optionGroup && idOf(s) !== idOf(c))
    : [];
  const deciders = ids(c.deciders);
  const status = words(c.status);
  // "High risk, open." A question is not high or low, what it holds up is.
  const level = !c.severity
    ? ""
    : low(c.kind) === "question"
      ? `${sentence(c.severity)} severity`
      : `${sentence(c.severity)} ${kind.toLowerCase()}`;
  return {
    verdict: decision
      ? deciders.length || c.decidedOn
        ? `Decided${c.decidedOn ? ` ${day(c.decidedOn)}` : ""}${deciders.length ? ` by ${listed(deciders)}` : ""}${status && !["active", "accepted", "decided"].includes(low(c.status)) ? `, now ${status}` : ""}.`
        : status && `${capital(status)}.`
      : level
        ? `${level}${status ? `, ${status}` : ""}.`
        : status && `${capital(status)}.`,
    text: c.statement && c.statement !== c.headline ? c.statement : undefined,
    facts: [
      { label: "Confidence", value: sentence(c.confidence) },
      { label: decision ? "Said by" : "Raised by", value: said(c) },
      { label: "Priority", value: c.priority && c.priority !== "unset" && sentence(c.priority) },
      { label: "Confirmed by", value: decision && !deciders.length && "Not confirmed yet" },
      { label: "Observed", wide: true, value: fieldValues(x.fields, "observed")[0] ?? c.observed },
      { label: "Expected", wide: true, value: fieldValues(x.fields, "expected")[0] ?? c.expected },
      { label: decision ? "Reopen if" : "Revisit if", wide: true, value: c.reopeningCondition },
    ],
    parts: [
      ...part(
        "objects",
        PREDICATE[low(c.predicate)] ?? "About",
        named(snap, c.objectIds).map((r) => rowOf(snap, r)),
      ),
      ...part(
        "sides",
        "Other sides of this choice",
        siblings.map((s) => rowOf(snap, s)),
      ),
      ...part(
        "affects",
        "Affects",
        named(snap, c.subjectIds).map((r) => rowOf(snap, r)),
      ),
    ],
  };
}

/** A follow-up reads its own shape: owners with their organizations, meetings, closings. */
function followUpDescription(snap: Snapshot, f: FollowUp, today: string) {
  const owed = owedLabel(f, today);
  const undated = isOpen(f) && bucketOf(f, today) === "undated";
  const linked = (
    l: { id: string; title: string; kind: string; ref?: FollowUp["ref"] },
    over: Partial<PartRow> = {},
  ) => {
    const r = lookup(snap, l.id) ?? ({ kbId: l.id, title: l.title, ref: l.ref } as Named);
    return rowOf(snap, r, { title: l.title, what: l.kind || kindOfRecord(snap, r), ...over });
  };
  const owners = f.owners.map((o) => `${o.name}${o.orgName ? ` (${orgShort(o.orgName)})` : ""}`);
  return {
    verdict: undated ? "No date set." : `${owed.text.replace(" · ", ", ")}.`,
    after: owners.length
      ? `${listed(owners)} ${owners.length === 1 ? "owes" : "owe"} it.`
      : "Nobody is named as owing it.",
    text: f.statement && f.statement !== f.headline ? f.statement : undefined,
    facts: [
      { label: "Owed by", value: listed(owners) },
      { label: "Promised", value: f.promisedOn && shortDay(f.promisedOn) },
      { label: "At", value: f.meeting && meetingName(f.meeting) },
      { label: "Closed", value: f.closedOn && shortDay(f.closedOn) },
      { label: "Ticket", value: f.ticket },
    ],
    parts: [
      ...part(
        "closings",
        f.status === "open"
          ? "Evidence that it is done"
          : f.status === "dropped"
            ? "Why it was dropped"
            : "What closed it",
        f.closings.map((c) => linked(c, { state: c.meeting?.date && shortDay(c.meeting.date) })),
      ),
      ...part(
        "advances",
        "Advances",
        f.advances.map((a) => linked(a)),
      ),
    ],
  };
}

const KEYS = ["pk", "primary", "primary_key"];
const FOREIGN = ["fk", "foreign", "foreign_key"];
export const keyWord = (a: KbAttributeRow) => {
  const k = low(a.keyRole);
  if (KEYS.includes(k)) return "Primary key";
  if (FOREIGN.includes(k) || ids(a.referencesEntityIds).length) return "Reference";
  return sentence(a.keyRole);
};
export const attributeRow = (snap: Snapshot, a: KbAttributeRow): PartRow =>
  rowOf(snap, a as Named, {
    detail: a.summary,
    what: [a.dataType, words(a.cardinality)].filter(Boolean).join(", "),
    state: [
      keyWord(a),
      ids(a.referencesEntityIds).length &&
        `to ${listed(named(snap, a.referencesEntityIds).map(nameOf))}`,
    ]
      .filter(Boolean)
      .join(" "),
  });

/** A record of any other kind: what it says, and everything it connects to by how it does. */
function otherDescription(snap: Snapshot, found: FoundRecord, x: Extra) {
  const id = idOf(found.row);
  const links: [string, readonly string[] | null | undefined][] = [];
  let facts: Description["facts"] = [];
  let text: string | undefined;
  let verdict: ReactNode;
  let after: ReactNode;
  const lead: Part[] = [];
  const skip = new Set<string>();
  if (found.type === "item") {
    const i = found.row;
    text = i.summary ?? undefined;
    facts = [
      { label: "Kind", value: sentence(i.subkind) },
      { label: "Status", value: sentence(i.status) },
      { label: "Mode", value: sentence(i.mode) },
      { label: "Key", value: i.canonicalKey && <code className="ak-key">{i.canonicalKey}</code> },
      { label: "Protocol", value: i.protocol },
      {
        label: "States",
        wide: true,
        value: i.lifecycleStates?.length ? i.lifecycleStates.join(", ") : undefined,
      },
    ];
    if (low(i.kind) === "entity") {
      const own = snap.attributes.filter((a) => ids(a.ownerIds).includes(id));
      const noKey = own.length > 0 && !own.some((a) => KEYS.includes(low(a.keyRole)));
      verdict = own.length
        ? `${plural(own.length, "attribute")}${noKey ? ", none of them a primary key" : ""}.`
        : "No attributes yet.";
      lead.push(
        ...part(
          "attributes",
          "Attributes",
          own.map((a) => attributeRow(snap, a)),
        ),
      );
      skip.add("Attributes");
    }
    links.push(
      ["Handled by", i.handledByIds],
      ["Depends on", i.dependsOnIds],
      ["Enforces", i.enforcesIds],
      ["Governed by", i.governedByIds],
    );
  } else if (found.type === "attribute") {
    const a = found.row;
    text = a.summary ?? undefined;
    facts = [
      { label: "Type", value: a.dataType },
      { label: "Holds", value: words(a.cardinality) },
      { label: "Key", value: keyWord(a) },
      {
        label: "Value",
        value: a.nullable === false ? "Required" : a.nullable ? "Optional" : undefined,
      },
      {
        label: "Stored in",
        wide: true,
        value: ids(a.sourceColumns).length > 0 && (
          <code className="ak-key">{ids(a.sourceColumns).join(", ")}</code>
        ),
      },
    ];
    links.push(["References", a.referencesEntityIds]);
  } else if (found.type === "transition") {
    const t = found.row as KbTransitionRow;
    const end = (list?: string[] | null) => listed(named(snap, list).map(nameOf));
    verdict = [
      end(t.fromStateIds) && `From ${end(t.fromStateIds)}`,
      end(t.toStateIds) && `to ${end(t.toStateIds)}`,
    ]
      .filter(Boolean)
      .join(" ");
    if (verdict) verdict = `${verdict}.`;
    after = end(t.eventIds) && `${end(t.eventIds)} sets it off.`;
    facts = [
      { label: "Kind", value: sentence(t.transitionKind) },
      {
        label: "Allowed when",
        wide: true,
        value: t.guard && <code className="ak-key">{t.guard}</code>,
      },
      { label: "Then", wide: true, value: t.effect },
    ];
    links.push(
      ["From", t.fromStateIds],
      ["On", t.eventIds],
      ["To", t.toStateIds],
      ["Emitted by", t.emittedByIds],
      ["Handled by", t.handledByIds],
      ["Enforces", t.enforcesIds],
    );
  } else if (found.type === "check") {
    const c = found.row;
    const state = checkState(c);
    verdict = state === "failing" ? "Failing." : state === "passing" ? "Passing." : "Not run yet.";
    after = state !== "not run" && c.observed;
    text = c.method ?? undefined;
    facts = [
      { label: "Target", wide: true, value: c.targetBar },
      { label: "Kind", value: sentence(c.checkKind) },
      { label: "Graded by", value: sentence(fieldValues(x.fields, "graderKind")[0]) },
      { label: "Last run", value: day(c.latestRun) },
      { label: "Score", value: fieldValues(x.fields, "score")[0] },
      { label: "Measures", value: words(fieldValues(x.fields, "metric")[0]) },
    ];
    links.push(["Verifies", c.verifiesIds], ["Tests", c.subjectIds]);
  }
  const slug = (s: string) => s.toLowerCase().replace(/ /g, "-");
  const inbound = [...inboundOf(snap, id).entries()].filter(([label]) => !skip.has(label));
  return {
    text,
    verdict,
    after,
    facts,
    parts: [
      ...lead,
      ...links.flatMap(([label, list]) =>
        part(
          `out-${slug(label)}`,
          label,
          named(snap, list).map((r) => rowOf(snap, r)),
        ),
      ),
      ...inbound.flatMap(([label, rs]) =>
        part(
          `in-${slug(label)}`,
          label,
          rs.map((r) => rowOf(snap, r)),
        ),
      ),
      ...part(
        "risks",
        "Open risks",
        openRisksFor(snap, id).map((r) => riskRow(snap, r)),
      ),
    ],
  };
}

// ---- The request each kind of record offers an agent

export function recordPrompt(task: string, kind: string, r: Named, ask: string) {
  return `${task}: the ${kind.toLowerCase()} "${nameOf(r)}" (id ${idOf(r)}, in ${r.ref?.notePath ?? r.notePath ?? "the KB model"}). ${ask} Use the kb skill; cite the model records and sources you rely on.`;
}
const INVESTIGATE =
  "Check it against the evidence and the records it connects to. Say what is wrong or missing and propose model fixes.";
function taskOf(found: FoundRecord, kind: string, hasGaps: boolean): [string, string] {
  if (found.type === "rule")
    return [
      hasGaps ? "Close gaps" : "Investigate",
      "Check where it is enforced and tested against the evidence. Close the gaps the model shows, or record why they are not gaps.",
    ];
  if (found.type === "claim")
    return low(found.row.kind) === "decision"
      ? [
          "Review decision",
          "Check whether its reopening condition has been met and whether newer evidence contradicts it.",
        ]
      : [
          kind === "Risk" || kind === "Tension" ? "Plan approach" : "Investigate",
          "Say what the evidence settles, what is still open, and who should decide. Propose model updates.",
        ];
  if (found.type === "item" && found.row.kind === "workflow")
    return [
      "Review workflow",
      "Check each step's handlers, rule coverage, and open risks against the evidence. Say what is missing or wrong and propose model fixes.",
    ];
  if (found.type === "item" && found.row.kind === "component")
    return [
      "Investigate",
      "Check what it handles and enforces against the evidence, and whether its checks test its rules. Say what is wrong or missing and propose fixes.",
    ];
  return ["Investigate", INVESTIGATE];
}

const isComponentLike = (s: Snapshot, i: KbItemRow) =>
  i.kind === "component" ||
  ids(i.enforcesIds).length > 0 ||
  ids(i.dependsOnIds).length > 0 ||
  workflowsOf(s).some((w) => w.steps.some((st) => st.handledByIds.includes(idOf(i))));

type Body = Partial<Omit<Description, "facts" | "parts">> & Pick<Description, "facts" | "parts">;
export function describe(snap: Snapshot, record: Named, x: Extra): Description | undefined {
  const found = asFound(snap, record);
  if (!found) return undefined;
  const id = idOf(record);
  const kind = kindOfRecord(snap, record);
  const followUp = x.followUps?.find((f) => f.id === id);
  const step = found.type === "item" && found.row.kind === "step" ? stepById(snap, id) : undefined;
  const wf = found.type === "item" ? workflowsOf(snap).find((w) => w.id === id) : undefined;
  const body: Body = followUp
    ? followUpDescription(snap, followUp, x.today)
    : step
      ? stepDescription(snap, step.workflow, step.step)
      : wf
        ? workflowDescription(snap, wf)
        : found.type === "rule"
          ? ruleDescription(snap, found.row, x)
          : found.type === "claim"
            ? claimDescription(snap, found.row, x)
            : found.type === "item" && isComponentLike(snap, found.row)
              ? componentDescription(snap, found.row, x)
              : otherDescription(snap, found, x);
  const parents = parentChain(snap, found);
  const scope = wf ? [wf.id, ...wf.steps.map((s) => s.id)] : [id];
  const code = fieldValues(x.fields, "codeRefs");
  const [label, ask] = taskOf(
    found,
    kind,
    body.parts.some((p) => p.id === "gaps"),
  );
  // A decision's own objects and a follow-up's links already say what it bears on.
  const own = new Set([...body.parts.flatMap((p) => p.rows.map((r) => r.key))]);
  return {
    id,
    record,
    kind,
    mark: <RecordMark snap={snap} record={record} />,
    title: found.type === "claim" ? found.row.headline || nameOf(record) : nameOf(record),
    sentence: found.type === "claim" || found.type === "rule",
    ...body,
    facts: [
      {
        label: "Part of",
        value: !step && parents.length > 0 && listed([parents.map((p) => nameOf(p)).join(", ")]),
      },
      ...body.facts,
      {
        label: "Code",
        wide: true,
        value: code.length > 0 && <code className="ak-key">{code.join(", ")}</code>,
      },
    ],
    parts: [
      ...body.parts,
      ...shared(snap, record, x, scope, found.type !== "rule" && !followUp)
        .map((p) => ({ ...p, rows: p.rows.filter((r) => !own.has(r.key)) }))
        .filter((p) => p.rows.length),
    ],
    tasks: followUp
      ? [
          ...(isOpen(followUp)
            ? [
                { label: "Check if done", prompt: REQUESTS.close(followUp) },
                { label: "Draft reminder", prompt: REQUESTS.remind(followUp, x.today) },
              ]
            : []),
        ]
      : [{ label, prompt: recordPrompt(label, kind, record, ask) }],
  };
}

/** The record a page is about, and where it lands: a step opens its workflow at that step. */
export function pageRecord(
  snap: Snapshot,
  nodeId?: string,
): { record: Named; at?: string } | undefined {
  const found = findRecord(snap, nodeId);
  if (!found) return undefined;
  const step =
    found.type === "item" && found.row.kind === "step"
      ? stepById(snap, idOf(found.row))
      : undefined;
  return step
    ? { record: step.workflow.item, at: `steps:${step.step.id}` }
    : { record: found.row as Named };
}
