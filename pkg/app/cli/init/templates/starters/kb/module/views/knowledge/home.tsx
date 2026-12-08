// Home: what needs you, and where to start. A status line, up to five items that need a person
// (each with the reason it surfaced), links to the full lists, then the workflows and key
// components to start from. Counts come from the functions the linked pages use, so they agree.
import { useEffect, useMemo } from "react";
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Section, SectionBody, openIssues, sectionStatus, useMarkReady } from "@rhizome/kit";
import { ListLink } from "./site/data.tsx";
import { useDecisions } from "./decisions.tsx";
import type { Data } from "./decisions.tsx";
import { tensionItems } from "./decisions-tensions.tsx";
import { fullNames, openQuestion, questionRows } from "./lib/decisions.ts";
import { ModelFreshness } from "./parts.tsx";
import { ChatAction, ChatTray, SelectBox } from "./chat-action.tsx";
import type { ChatItem } from "./chat-action.tsx";
import { plural, severity, surfaceLabel } from "./lib/labels.ts";
import { useNativeModelSnapshot } from "./lib/modeling.ts";
import type { KbClaimRow, KbRuleRow, NativeModelSnapshotResult } from "./lib/modeling.ts";
import {
  bySeverity,
  enforcersOf,
  idOf,
  ids,
  isOpenRisk,
  isSevere,
  nameOf,
  openRisksFor,
  ruleCheckCoverage,
  ruleGaps,
  workflowsOf,
} from "./lib/records.ts";
import {
  OrientRow,
  RecordLink,
  riskCount,
  WorkflowRow,
  componentFacts,
  stepCount,
} from "./home-parts.tsx";
import { Link, useFollowUps } from "./follow-ups.tsx";
import { byOwed, isOpen, orgShort, owedLabel, sidesOf } from "./lib/follow-ups.ts";
import "./knowledge.css";
import "./areas.css";
import "./home.css";

// ---- Status: when the notes were last checked and how many issues that found.
type Snapshot = { finishedAt?: number; issueCount?: number };
function useValidation() {
  return useQuery({
    queryKey: ["kb", "home-validation"],
    queryFn: async () => {
      const r = await fetch("/api/v2/validate");
      if (!r.ok) return null;
      return ((await r.json()) as { snapshot?: Snapshot }).snapshot ?? null;
    },
    refetchInterval: 60_000,
  });
}

function ago(ms: number) {
  const m = Math.round((Date.now() - ms) / 60_000);
  if (m < 1) return "just now";
  if (m < 60) return `${m}m ago`;
  if (m < 24 * 60) return `${Math.floor(m / 60)}h ago`;
  return `on ${new Date(ms).toLocaleDateString(undefined, { month: "short", day: "numeric" })}`;
}

function StatusLine() {
  const v = useValidation().data;
  const parts: ReactNode[] = [];
  if (v?.finishedAt)
    parts.push(
      <span key="t" className="kb-status-ok">
        Notes checked {ago(v.finishedAt * 1000)}
      </span>,
    );
  if (v?.issueCount)
    parts.push(
      <a
        key="i"
        href="#issues"
        className="ak-quiet-link"
        onClick={(e) => {
          e.preventDefault();
          openIssues();
        }}
      >
        {plural(v.issueCount, "note issue")}
      </a>,
    );
  return (
    <>
      <ModelFreshness className="ak-incomplete" />
      {parts.length > 0 && (
        <p className="kb-status" role="status">
          {parts.map((p, i) => (
            <span key={i}>
              {i > 0 && " · "}
              {p}
            </span>
          ))}
        </p>
      )}
    </>
  );
}

// ---- Needs you
type Need = {
  key: string;
  /** Lower is more pressing. */
  rank: number;
  severity?: string | null;
  kind: string;
  title: ReactNode;
  reason: ReactNode;
  chat: ChatItem;
  /** The rule a risk row names in its reason. */
  rule?: string;
};

const rankOf: Record<string, number> = {
  breaksFailing: 0,
  ruleFailing: 1,
  risk: 2,
  ruleNoCheck: 3,
};

function riskNeed(native: NativeModelSnapshotResult, c: KbClaimRow): Need | undefined {
  const id = idOf(c);
  const named = new Set([...ids(c.subjectIds), ...ids(c.objectIds)]);
  const rules = native.rules.filter((r) => named.has(idOf(r))).sort(bySeverity);
  const failing = rules.find((r) => ruleCheckCoverage(native, idOf(r)).state === "failing");
  const hit = workflowsOf(native)
    .flatMap((wf) => wf.steps.map((step, i) => ({ wf, step, n: step.order ?? i + 1 })))
    .find(({ step }) => named.has(step.id) || step.handledByIds.some((h) => named.has(h)));
  let rank: number;
  let reason: ReactNode;
  let rule: string | undefined;
  if (failing) {
    rule = idOf(failing);
    rank = rankOf.breaksFailing;
    reason = (
      <>
        Breaks a rule whose check is failing: <RecordLink record={failing}>{nameOf(failing)}</RecordLink>
      </>
    );
  } else if (rules[0]) {
    rule = idOf(rules[0]);
    rank = rankOf.risk;
    reason = (
      <>
        Puts at risk <RecordLink record={rules[0]}>{nameOf(rules[0])}</RecordLink>
      </>
    );
  } else if (hit) {
    rank = rankOf.risk;
    reason = (
      <>
        Affects step {hit.n} of <RecordLink record={hit.wf.item}>{hit.wf.name}</RecordLink>
      </>
    );
  } else return undefined;
  const title = c.headline || c.title || id;
  const kind = (c.subkind || c.kind || "risk").toLowerCase();
  return {
    key: id,
    rank,
    rule,
    severity: c.severity,
    kind,
    title: (
      <ListLink view="kb.decisions" params={{ item: id }} className="link-title">
        {title}
      </ListLink>
    ),
    reason,
    chat: {
      id,
      title,
      task: "Plan approach",
      prompt: `Using the kb skill (references/steer.md), plan an approach for the ${kind} "${title}" (${id}): weigh the evidence on each side, say who should decide, and recommend the cheapest effective next step. Write nothing until I confirm.`,
    },
  };
}

function ruleNeed(native: NativeModelSnapshotResult, r: KbRuleRow): Need | undefined {
  const id = idOf(r);
  const { checks, state } = ruleCheckCoverage(native, id);
  const level = (r.severity ?? "").toLowerCase();
  let rank: number;
  let reason: string;
  if (state === "failing" && isSevere(r.severity)) {
    rank = rankOf.ruleFailing;
    const failing = checks.find((c) => ["failing", "fail", "failed", "broken", "stale"].includes((c.evalStatus ?? "").toLowerCase()));
    reason = failing ? `Its check is failing: ${nameOf(failing)}` : "Its check is failing";
  } else if (state === "no check" && level === "critical") {
    rank = rankOf.ruleNoCheck;
    const { items, transitions } = enforcersOf(native, id);
    reason = items.length + transitions.length ? "No check recorded" : "No check, and no component records enforcing it";
  } else return undefined;
  const title = nameOf(r);
  return {
    key: id,
    rank,
    severity: r.severity,
    kind: "rule",
    title: <RecordLink record={r}>{title}</RecordLink>,
    reason,
    chat: {
      id,
      title,
      task: "Close gap",
      prompt: `Using the kb skill (references/challenge.md), close the gap on the rule "${title}" (${id}): ${reason.toLowerCase()}. Propose the enforcement or check to record in model/, from the evidence. Write nothing until I confirm.`,
    },
  };
}

const NEEDS_MAX = 5;

function NeedsYou({ native, d }: { native: NativeModelSnapshotResult; d?: Data }) {
  const needs = useMemo(() => {
    const all = [
      ...native.claims.filter((c) => isOpenRisk(c) && isSevere(c.severity)).map((c) => riskNeed(native, c)),
      ...native.rules.map((r) => ruleNeed(native, r)),
    ].filter((n): n is Need => !!n);
    // A rule a risk row already names does not get its own row.
    const named = new Set(all.flatMap((n) => (n.rule ? [n.rule] : [])));
    return all
      .filter((n) => n.kind !== "rule" || !named.has(n.key))
      .sort((a, b) => a.rank - b.rank || bySeverity(a, b))
      .slice(0, NEEDS_MAX);
  }, [native]);
  const counts = useMemo(() => {
    if (!d) return undefined;
    const expand = fullNames(d.claims);
    return {
      tensions: tensionItems(d, native).open.length,
      questions: questionRows(d.claims, d.questions, d.calls, expand).filter((r) => openQuestion(r.claim)).length,
    };
  }, [d, native]);
  const gaps = ruleGaps(native).length;
  const viewAll: ReactNode[] = [
    counts?.tensions ? (
      <ListLink key="t" view="kb.decisions">
        {plural(counts.tensions, "tension")}
      </ListLink>
    ) : null,
    counts?.questions ? (
      <ListLink key="q" view="kb.decisions" params={{ tab: "questions" }}>
        {plural(counts.questions, "open question")}
      </ListLink>
    ) : null,
    gaps ? (
      <ListLink key="g" view="kb.review" params={{ tab: "coverage" }}>
        {plural(gaps, "rule gap")}
      </ListLink>
    ) : null,
  ].filter(Boolean);
  if (!needs.length && !viewAll.length) return null;
  return (
    <Section title="Needs you" count={needs.length || undefined}>
      {() => (
        <>
          {needs.length > 0 && (
            <ul className="kb-needs">
              {needs.map((n) => {
                const s = severity(n.severity);
                return (
                  <li key={n.key} className="kb-need">
                    <SelectBox item={n.chat} />
                    <div className="kb-need-body">
                      <span className="kb-need-title">{n.title}</span>
                      <span className="kb-orow-meta">
                        {s.word && (
                          <span className="kb-sev" data-tone={s.tone} data-level={s.level}>
                            {s.word} {n.kind}
                          </span>
                        )}
                        {s.word && " · "}
                        {n.reason}
                      </span>
                    </div>
                    <ChatAction label={n.chat.task} prompt={n.chat.prompt} item={n.chat} variant="row" />
                  </li>
                );
              })}
            </ul>
          )}
          {viewAll.length > 0 && (
            <p className="kb-viewall">
              View all:{" "}
              {viewAll.map((v, i) => (
                <span key={i}>
                  {i > 0 && " · "}
                  {v}
                </span>
              ))}
            </p>
          )}
        </>
      )}
    </Section>
  );
}

// ---- Owed: open follow-ups by organization, each with its most pressing one.
function Owed() {
  const { list, today } = useFollowUps();
  const { open, sides } = useMemo(() => {
    const open = (list ?? []).filter(isOpen).sort(byOwed(today));
    const sides = sidesOf(open, today).map((s) => ({ ...s, next: open.find((f) => f.owners.some((o) => o.orgId === s.id)) }));
    return { open, sides };
  }, [list, today]);
  if (!open.length) return null;
  return (
    <Section title="Follow-ups owed" count={open.length}>
      {() => (
        <ul className="kb-owed">
          {sides.map((s) => {
            const next = s.next && owedLabel(s.next, today);
            return (
              <li key={s.id}>
                <ListLink view="kb.delivery" params={{ tab: "followups", owner: `org:${s.id}` }} className="kb-owed-org">
                  {orgShort(s.name)} owes {s.open}
                </ListLink>
                <span>
                  {s.overdue > 0 && <span className="ak-fu-risk">{s.overdue} overdue</span>}
                  {s.overdue > 0 && s.week > 0 && ", "}
                  {s.week > 0 && `${s.week} due this week`}
                  {!s.overdue && !s.week && "Nothing due this week"}
                  {s.next && next && (
                    <span className="kb-owed-next">
                      Next: <Link to={s.next.ref} className="ak-quiet-link">{s.next.headline}</Link>
                      <span className={next.risk ? "ak-fu-risk" : undefined}> · {next.text}</span>
                    </span>
                  )}
                </span>
              </li>
            );
          })}
        </ul>
      )}
    </Section>
  );
}

// ---- Start here
const KEY_COMPONENTS = 4;

function StartHere({ native }: { native: NativeModelSnapshotResult }) {
  const workflows = workflowsOf(native);
  const components = native.systemMap?.components ?? [];
  const key = useMemo(
    () =>
      components
        .map((c) => ({ c, steps: stepCount(native, c.id), risks: openRisksFor(native, c.id).length }))
        .filter((x) => x.steps + x.risks > 0)
        .sort((a, b) => b.steps + b.risks - (a.steps + a.risks) || a.c.name.localeCompare(b.c.name))
        .slice(0, KEY_COMPONENTS),
    [native, components],
  );
  if (!workflows.length && !key.length) return null;
  return (
    <Section title="Start here">
      {() => (
        <div className="kb-start">
          {workflows.length > 0 && (
            <div>
              <h3 className="kb-start-head">Workflows</h3>
              <ul className="kb-orows">
                {workflows.map((wf) => (
                  <WorkflowRow key={wf.id} snap={native} wf={wf} />
                ))}
              </ul>
            </div>
          )}
          {key.length > 0 && (
            <div>
              <h3 className="kb-start-head">Key components</h3>
              <ul className="kb-orows">
                {key.map(({ c, steps, risks }) => (
                  <OrientRow
                    key={c.id}
                    record={c.item}
                    title={c.name}
                    meta={[
                      surfaceLabel(c.surfaceKind || "unassigned"),
                      ...componentFacts(c.item),
                      steps ? `handles ${plural(steps, "step")}` : "",
                      riskCount(risks),
                    ]}
                  />
                ))}
              </ul>
              {components.length > key.length && (
                <p className="kb-viewall">
                  <ListLink view="kb.system">All {plural(components.length, "component")} in System</ListLink>
                </p>
              )}
            </div>
          )}
        </div>
      )}
    </Section>
  );
}

function Totals({ native }: { native: NativeModelSnapshotResult }) {
  const parts = [
    plural(native.items.length + native.rules.length + native.attributes.length + native.transitions.length + native.checks.length, "model record"),
    plural(native.claims.length, "claim"),
    plural(workflowsOf(native).length, "workflow"),
    plural(native.systemMap?.components.length ?? 0, "component"),
    plural(native.logicalDataModel?.entities.length ?? 0, "entity", "entities"),
    plural(native.rules.length, "rule"),
    plural(native.checks.length, "check"),
  ].filter((p) => !p.startsWith("0 "));
  return parts.length ? <p className="kb-totals">{parts.join(" · ")}</p> : null;
}

export default function Home() {
  const native = useNativeModelSnapshot(),
    decisions = useDecisions(),
    markReady = useMarkReady();
  // Ready as soon as the model read settles: Needs you and Start here draw from it alone.
  useEffect(() => {
    if (!native.loading) markReady();
  }, [native.loading, markReady]);
  return (
    <main className="ak-page ak-site kb-home">
      <StatusLine />
      <SectionBody status={sectionStatus(native.query)} what="the model">
        {() => (
          <>
            <NeedsYou native={native} d={decisions.data} />
            <Owed />
            <StartHere native={native} />
            <Totals native={native} />
          </>
        )}
      </SectionBody>
      <ChatTray />
    </main>
  );
}
