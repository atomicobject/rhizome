// A workflow's page: its steps as a ladder (who acts, which component handles each step), with
// per-step counts that expand into rule names, gaps, and risks. A step record opens this page with
// that step highlighted and expanded.
import { useEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import {
  idOf,
  isSevere,
  itemById,
  nameOf,
  openRisksFor,
  stepRisks,
  stepRuleCoverage,
  twinOf,
  workflowScope,
} from "./lib/records.ts";
import type { FoundRecord, Snapshot, StepRuleCoverage } from "./lib/records.ts";
import type { KbItemRow, WorkflowStepSummary, WorkflowSwimlane } from "./lib/modeling.ts";
import { Block, Gap, Icon, Links, RecLink, Shell, riskRow } from "./record-ui.tsx";
import { plural, sentence, words } from "./lib/labels.ts";
import type { AttentionRow, Field } from "./record-ui.tsx";

const stepNo = (st: WorkflowStepSummary, i: number) => st.order ?? i + 1;

/** One sentence per handler that leaves a step's rules uncovered. */
function gapSentences(gaps: StepRuleCoverage[]): { key: string; text: ReactNode; rules: StepRuleCoverage[] }[] {
  const byHandler = new Map<string, { handler: KbItemRow; rules: StepRuleCoverage[] }>();
  const orphan: StepRuleCoverage[] = [];
  for (const g of gaps) {
    if (!g.missing.length) orphan.push(g);
    for (const h of g.missing) {
      const e = byHandler.get(idOf(h)) ?? { handler: h, rules: [] };
      e.rules.push(g);
      byHandler.set(idOf(h), e);
    }
  }
  return [
    ...[...byHandler.values()].map(({ handler, rules }) => ({
      key: idOf(handler),
      rules,
      text: (
        <>
          <RecLink record={handler} /> records no enforcement of {rules.length === 1 ? "this rule" : plural(rules.length, "rule")}
        </>
      ),
    })),
    ...orphan.map((g) => ({
      key: idOf(g.rule),
      rules: [g],
      text: <>No handler of this step runs on {(g.rule.appliesToSurfaceKinds ?? []).map(words).join(" or ")}, where this rule applies</>,
    })),
  ];
}

function StepRow({
  snap,
  step,
  index,
  linked,
}: {
  snap: Snapshot;
  step: WorkflowStepSummary;
  index: number;
  linked: boolean;
}) {
  const [open, setOpen] = useState(linked);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (linked) ref.current?.scrollIntoView({ block: "center" });
  }, [linked]);
  const coverage = stepRuleCoverage(snap, step);
  const gaps = coverage.filter((c) => !c.covered);
  const risks = stepRisks(snap, step);
  const handlers = step.handledByIds.map((h) => itemById(snap, h) ?? { kbId: h });
  const counts = [
    coverage.length && plural(coverage.length, "rule"),
    gaps.length && plural(gaps.length, "gap"),
    risks.length && plural(risks.length, "open risk"),
  ].filter(Boolean);
  const human = step.laneKind === "human" || step.laneKind === "person" || step.laneKind === "role";
  return (
    <div ref={ref} className={`rp-step${linked ? " is-linked" : ""}${open ? " is-open" : ""}`} id={`step-${step.id}`}>
      <span className="rp-step-n">{stepNo(step, index)}</span>
      <div className="rp-step-body">
        {linked && (
          <span className="rp-arrived">
            <Icon name="link" />
            Linked step
          </span>
        )}
        <button type="button" className="rp-step-title" aria-expanded={open} onClick={() => setOpen(!open)}>
          {step.name}
          {step.status && step.status !== "active" && <span className="rp-state">{sentence(step.status)}</span>}
        </button>
        {step.item.summary && <p className={`rp-step-sum${open ? " is-full" : ""}`}>{step.item.summary}</p>}
        {!open && counts.length > 0 && (
          <button type="button" className="rp-step-counts" onClick={() => setOpen(true)}>
            {counts.map((c, i) => (
              <span key={i} className={i > 0 && String(c).includes("gap") ? "rp-gap-text" : String(c).includes("risk") ? "rp-risk-text" : undefined}>
                {i > 0 && " · "}
                {c}
              </span>
            ))}
          </button>
        )}
        {open && (
          <div className="rp-step-detail">
            {coverage.length > 0 && (
              <div className="rp-step-risks rp-small">
                <span>{plural(coverage.length, "rule")}</span>
                <ul>
                  {coverage.map((c) => (
                    <li key={idOf(c.rule)}>
                      <RecLink record={c.rule} />
                    </li>
                  ))}
                </ul>
              </div>
            )}
            {gapSentences(gaps).map((g) => (
              <div key={g.key} className="rp-small">
                <Gap>
                  {g.text}: <Links records={g.rules.map((r) => r.rule)} />
                </Gap>
              </div>
            ))}
            {risks.length > 0 && (
              <div className="rp-step-risks rp-small">
                <span className="rp-risk-text">{plural(risks.length, "open risk")}</span>
                <ul>
                  {risks.map((r) => (
                    <li key={idOf(r)}>
                      <RecLink record={r} />
                    </li>
                  ))}
                </ul>
              </div>
            )}
            {!linked && (
              <div className="rp-small">
                <RecLink record={step.item}>Open this step</RecLink>
              </div>
            )}
          </div>
        )}
      </div>
      <div className="rp-step-who">
        {step.actor && (
          <>
            {human && <Icon name="person" />}
            {step.actor}
          </>
        )}
      </div>
      <div className="rp-step-by">
        {handlers.map((h) => (
          <RecLink key={idOf(h)} record={h} />
        ))}
      </div>
    </div>
  );
}

function Handoff({ wf, step }: { wf: WorkflowSwimlane; step: WorkflowStepSummary }) {
  const h = wf.handoffs.find((x) => x.fromStepId === step.id);
  if (!h?.crossActor) return null;
  const text = `${h.fromActor || "Unassigned"} to ${h.toActor || "Unassigned"}`;
  return (
    <div className="rp-handoff" role="note">
      <span />
      <span className="rp-handoff-l">
        <Icon name="down" />
        Handoff: {text}
      </span>
    </div>
  );
}

/** Where a risk lands in the workflow: the steps it names directly or through a handler. */
function riskPlace(wf: WorkflowSwimlane, subjects: string[], snap: Snapshot) {
  const steps = wf.steps.filter((st) => subjects.includes(st.id) || st.handledByIds.some((h) => subjects.includes(h)));
  if (!steps.length) return undefined;
  const via = [...new Set(steps.flatMap((st) => st.handledByIds.filter((h) => subjects.includes(h))))].map((h) => nameOf(itemById(snap, h)));
  const nums = steps.map((st) => stepNo(st, wf.steps.indexOf(st)));
  return `On ${nums.length === 1 ? "step" : "steps"} ${nums.join(", ").replace(/, (\d+)$/, " and $1")}${via.length ? `, through ${via.join(", ")}` : ""}`;
}

export function WorkflowRecord({
  snap,
  wf,
  fields,
  linkedStepId,
}: {
  snap: Snapshot;
  wf: WorkflowSwimlane;
  fields?: Field[];
  linkedStepId?: string;
}) {
  const found: FoundRecord = { type: "item", row: wf.item };
  const twin = twinOf(snap, wf);
  const risks = openRisksFor(snap, workflowScope(wf));
  const attention: AttentionRow[] = [
    ...risks.filter((r) => isSevere(r.severity)).map((r) => riskRow(r, riskPlace(wf, r.subjectIds ?? [], snap))),
    ...wf.steps.flatMap((st, i) => {
      const gaps = stepRuleCoverage(snap, st).filter((c) => !c.covered);
      return gapSentences(gaps).map((g) => ({
        key: `${st.id}-${g.key}`,
        tally: "rule gap",
      label: <Gap>Rule gap</Gap>,
        what: <>Step {stepNo(st, i)}: {g.text}</>,
        meta: <Links records={g.rules.map((r) => r.rule)} />,
      }));
    }),
  ];
  const handoffs = wf.handoffs.filter((h) => h.crossActor).length;
  const mode = wf.item.mode;
  return (
    <Shell
      snap={snap}
      found={found}
      fields={fields}
      chip="Workflow"
      tone="workflow"
      title={wf.name}
      facts={[
        mode && <b key="m">{sentence(mode)}</b>,
        wf.status && sentence(wf.status),
        plural(wf.steps.length, "step"),
        handoffs > 0 && plural(handoffs, "handoff"),
        twin && (
          <span key="t">
            {sentence(twin.item.mode)} version: <RecLink record={twin.item} />
          </span>
        ),
      ]}
      summary={wf.item.summary}
      attention={attention}
      action={{ label: "Review workflow", ask: "Check each step's handlers, rule coverage, and open risks against the evidence. Say what is missing or wrong and propose model fixes." }}
      scope={[wf.id, ...wf.steps.map((s) => s.id)]}
    >
      {wf.steps.length > 0 && (
        <Block title="Steps" count={wf.steps.length} note="Who acts, and which component handles each step">
          <div className="rp-ladder">
            <div className="rp-ladder-h">
              <span>#</span>
              <span>Step</span>
              <span>Who acts</span>
              <span>Handled by</span>
            </div>
            {wf.steps.map((st, i) => (
              <div key={st.id} className="rp-ladder-group">
                <StepRow snap={snap} step={st} index={i} linked={st.id === linkedStepId} />
                {i < wf.steps.length - 1 && <Handoff wf={wf} step={st} />}
              </div>
            ))}
          </div>
        </Block>
      )}
    </Shell>
  );
}
