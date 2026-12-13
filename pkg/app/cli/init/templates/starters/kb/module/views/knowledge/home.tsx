// Home: check a product decision, browse the evidence, and beside them the project risks (up to
// five, each with the reason it surfaced) and the open questions and gaps; then follow-ups, the
// workflows and key components to start from. Counts come from the functions the linked pages
// use, so they agree.
import { useEffect, useMemo, useRef, useState } from "react";
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Section,
  SectionBody,
  openIssues,
  sectionStatus,
  useMarkReady,
  usePageNavigation,
  useViewHeader,
} from "@rhizome/kit";
import { ListLink } from "./site/data.tsx";
import { useDecisions } from "./decisions.tsx";
import type { Data } from "./decisions.tsx";
import { tensionItems } from "./decisions-tensions.tsx";
import { fullNames, openQuestion, questionRows, productLabel } from "./lib/decisions.ts";
import { useProductLabels } from "./area-tabs.tsx";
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
import "./decision.css";
import { BrowseEvidence, DecisionCheck } from "./home-decisions.tsx";
import type { SearchHandle } from "./home-decisions.tsx";
import {
  ArrowRight,
  ChevronRight,
  Flag,
  GitFork,
  ListChecks,
  MessageCircleQuestion,
  TriangleAlert,
} from "lucide-react";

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
  return parts.length > 0 ? (
    <p className="kb-status" role="status">
      {parts.map((p, i) => (
        <span key={i}>
          {i > 0 && " · "}
          {p}
        </span>
      ))}
    </p>
  ) : null;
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
        Breaks a rule whose check is failing:{" "}
        <RecordLink record={failing}>{nameOf(failing)}</RecordLink>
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
    const failing = checks.find((c) =>
      ["failing", "fail", "failed", "broken", "stale"].includes((c.evalStatus ?? "").toLowerCase()),
    );
    reason = failing ? `Its check is failing: ${nameOf(failing)}` : "Its check is failing";
  } else if (state === "no check" && level === "critical") {
    rank = rankOf.ruleNoCheck;
    const { items, transitions } = enforcersOf(native, id);
    reason =
      items.length + transitions.length
        ? "No check recorded"
        : "No check, and no component records enforcing it";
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

/** One need as a row: the person can select it for chat or plan it, as before. */
function NeedRow({ n }: { n: Need }) {
  const s = severity(n.severity);
  return (
    <li className="kb-need">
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
}

const WORDS = ["no", "one", "two", "three", "four", "five"];
const spelled = (n: number) => WORDS[n] ?? String(n);
/** "1 critical risk and 2 high risks": the needs counted by severity and kind, most severe first. */
function tally(needs: Need[], words = false) {
  const counts = new Map<string, { n: number; one: string; many: string }>();
  for (const n of needs) {
    const word = severity(n.severity).word.toLocaleLowerCase();
    const key = `${word} ${n.kind}`.trim();
    const c = counts.get(key) ?? { n: 0, one: key, many: `${key}s` };
    c.n += 1;
    counts.set(key, c);
  }
  const parts = [...counts.values()].map((c) =>
    words ? `${spelled(c.n)} ${c.n === 1 ? c.one : c.many}` : plural(c.n, c.one, c.many),
  );
  return parts.length > 1
    ? `${parts.slice(0, -1).join(", ")} and ${parts.at(-1)}`
    : (parts[0] ?? "");
}

const WHY =
  "Up to five, most pressing first: risks that break a rule whose check is failing, then severe rules whose check is failing, then other severe open risks, then critical rules with no check. Each row says why it is here; the full lists are linked below.";

function RiskGroup({
  icon,
  title,
  needs,
  tone,
}: {
  icon: ReactNode;
  title: string;
  needs: Need[];
  tone?: string;
}) {
  const [open, setOpen] = useState(false);
  if (!needs.length) return null;
  return (
    <div className="kb-riskgroup">
      <div className="kb-listrow">
        <span className="kb-sym" data-tone={tone} aria-hidden>
          {icon}
        </span>
        <span className="kb-grow">
          <span className="kb-rowname">{title}</span>
          <span className="kb-detail">{tally(needs)}</span>
        </span>
        <button
          type="button"
          className="kb-act"
          aria-expanded={open}
          onClick={() => setOpen(!open)}
        >
          {open ? "Hide" : `Review ${needs.length}`}
        </button>
      </div>
      {open && (
        <ul className="kb-needs">
          {needs.map((n) => (
            <NeedRow key={n.key} n={n} />
          ))}
        </ul>
      )}
    </div>
  );
}

/** Project risks: the five most pressing items, grouped by whether a failing check backs them. */
function ProjectRisks({ native }: { native: NativeModelSnapshotResult }) {
  const [why, setWhy] = useState(false);
  const needs = useMemo(() => {
    const all = [
      ...native.claims
        .filter((c) => isOpenRisk(c) && isSevere(c.severity))
        .map((c) => riskNeed(native, c)),
      ...native.rules.map((r) => ruleNeed(native, r)),
    ].filter((n): n is Need => !!n);
    // A rule a risk row already names does not get its own row.
    const named = new Set(all.flatMap((n) => (n.rule ? [n.rule] : [])));
    return all
      .filter((n) => n.kind !== "rule" || !named.has(n.key))
      .sort((a, b) => a.rank - b.rank || bySeverity(a, b))
      .slice(0, NEEDS_MAX);
  }, [native]);
  if (!needs.length) return null;
  const failing = needs.filter((n) => n.rank <= rankOf.ruleFailing);
  const other = needs.filter((n) => n.rank > rankOf.ruleFailing);
  return (
    <section className="kb-block kb-projectrisks" aria-label="Project risks">
      <div className="kb-heading">
        <h2 className="kb-h2">Project risks</h2>
        <button type="button" className="kb-act" aria-expanded={why} onClick={() => setWhy(!why)}>
          Why {needs.length === 1 ? "this one" : `these ${needs.length}`}?
        </button>
      </div>
      <p className="kb-mild">
        The first {needs.length === 1 ? "item is" : `${spelled(needs.length)} items include`}{" "}
        {tally(needs, true)}.
        {failing.length > 0 &&
          ` ${failing.length === needs.length ? (needs.length === 1 ? "It relates" : "All relate") : `${spelled(failing.length).replace(/^./, (c) => c.toUpperCase())} of the ${spelled(needs.length)} ${failing.length === 1 ? "relates" : "relate"}`} to a failing check.`}
      </p>
      {why && <p className="kb-subtle kb-why">{WHY}</p>}
      <div className="kb-smallgap">
        <RiskGroup
          icon={<TriangleAlert size={16} />}
          tone="warn"
          title="Linked to failing checks"
          needs={failing}
        />
        <RiskGroup
          icon={<Flag size={16} />}
          title={failing.length ? "Other highlighted risks" : "Highlighted risks"}
          needs={other}
        />
      </div>
      <div className="kb-actions">
        <ListLink view="kb.decisions" className="kb-act">
          See full risk list
          <ArrowRight size={14} aria-hidden />
        </ListLink>
      </div>
    </section>
  );
}

/** Open questions, tensions and rule gaps, each counted by the list it opens. */
function OpenWork({ native, d }: { native: NativeModelSnapshotResult; d?: Data }) {
  const counts = useMemo(() => {
    if (!d) return undefined;
    const expand = fullNames(d.claims);
    return {
      tensions: tensionItems(d, native).open.length,
      questions: questionRows(d.claims, d.questions, d.calls, expand).filter((r) =>
        openQuestion(r.claim),
      ).length,
    };
  }, [d, native]);
  const gaps = ruleGaps(native).length;
  const rows = [
    counts?.questions
      ? {
          key: "q",
          icon: <MessageCircleQuestion size={16} />,
          title: "Open questions",
          detail: "What still needs an answer",
          n: counts.questions,
          view: "kb.decisions",
          params: { tab: "questions" },
        }
      : null,
    counts?.tensions
      ? {
          key: "t",
          icon: <GitFork size={16} />,
          title: "Tensions",
          detail: "Where claims may disagree",
          n: counts.tensions,
          view: "kb.decisions",
          params: undefined,
        }
      : null,
    gaps
      ? {
          key: "g",
          icon: <ListChecks size={16} />,
          title: "Rule gaps",
          detail: "Where coverage needs review",
          n: gaps,
          view: "kb.review",
          params: { tab: "coverage" },
        }
      : null,
  ].filter((r) => !!r);
  if (!rows.length) return null;
  return (
    <section className="kb-block kb-openwork" aria-label="Open questions and gaps">
      <div className="kb-heading">
        <h2 className="kb-h2">Open questions and gaps</h2>
      </div>
      <ul className="kb-rows">
        {rows.map((r) => (
          <li key={r.key}>
            <ListLink
              view={r.view}
              params={r.params}
              className="kb-listrow kb-linkrow"
              label={`${r.title}: ${r.n}`}
            >
              <span className="kb-sym" aria-hidden>
                {r.icon}
              </span>
              <span className="kb-grow">
                <span className="kb-rowname">{r.title}</span>
                <span className="kb-detail">{r.detail}</span>
              </span>
              <span className="kb-count">{r.n.toLocaleString("en-US")}</span>
              <ChevronRight size={16} className="kb-chev" aria-hidden />
            </ListLink>
          </li>
        ))}
      </ul>
    </section>
  );
}

// ---- Owed: open follow-ups by organization, each with its most pressing one.
function Owed() {
  const { list, today } = useFollowUps();
  const { open, sides } = useMemo(() => {
    const open = (list ?? []).filter(isOpen).sort(byOwed(today));
    const sides = sidesOf(open, today).map((s) => ({
      ...s,
      next: open.find((f) => f.owners.some((o) => o.orgId === s.id)),
    }));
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
                <ListLink
                  view="kb.delivery"
                  params={{ tab: "followups", owner: `org:${s.id}` }}
                  className="kb-owed-org"
                >
                  {orgShort(s.name)} owes {s.open}
                </ListLink>
                <span>
                  {s.overdue > 0 && <span className="ak-fu-risk">{s.overdue} overdue</span>}
                  {s.overdue > 0 && s.week > 0 && ", "}
                  {s.week > 0 && `${s.week} due this week`}
                  {!s.overdue && !s.week && "Nothing due this week"}
                  {s.next && next && (
                    <span className="kb-owed-next">
                      Next:{" "}
                      <Link to={s.next.ref} className="ak-quiet-link">
                        {s.next.headline}
                      </Link>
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
        .map((c) => ({
          c,
          steps: stepCount(native, c.id),
          risks: openRisksFor(native, c.id).length,
        }))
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
                  <ListLink view="kb.system">
                    All {plural(components.length, "component")} in System
                  </ListLink>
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
    plural(
      native.items.length +
        native.rules.length +
        native.attributes.length +
        native.transitions.length +
        native.checks.length,
      "model record",
    ),
    plural(native.claims.length, "claim"),
    plural(workflowsOf(native).length, "workflow"),
    plural(native.systemMap?.components.length ?? 0, "component"),
    plural(native.logicalDataModel?.entities.length ?? 0, "entity", "entities"),
    plural(native.rules.length, "rule"),
    plural(native.checks.length, "check"),
  ].filter((p) => !p.startsWith("0 "));
  return parts.length ? <p className="kb-totals">{parts.join(" · ")}</p> : null;
}

/** The group header's subtitle (the product a single-product KB covers), Search the KB, and the
 * way back to the vault's Home. */
function useHomeHeader() {
  const labels = useProductLabels();
  const { openView } = usePageNavigation();
  const searchRef = useRef<SearchHandle>(null);
  const [only] = labels?.size === 1 ? labels.keys() : [];
  useViewHeader({
    subtitle: only ? productLabel(labels, only) : undefined,
    actions: [
      {
        id: "search",
        label: "Search the KB",
        icon: "search",
        onSelect: () => searchRef.current?.focus(),
      },
      {
        id: "vault-home",
        label: "Back to vault Home",
        icon: "arrow-up-left",
        place: "tabs",
        onSelect: () => openView("builtin:home", { kind: "workspace" }),
      },
    ],
  });
  return searchRef;
}

export default function Home() {
  const native = useNativeModelSnapshot(),
    decisions = useDecisions(),
    markReady = useMarkReady(),
    searchRef = useHomeHeader();
  // Ready as soon as the model read settles: Needs you and Start here draw from it alone.
  useEffect(() => {
    if (!native.loading) markReady();
  }, [native.loading, markReady]);
  return (
    <main className="ak-page ak-site kb-home">
      <ModelFreshness className="ak-incomplete" />
      <div className="kb-grid kb-home-grid">
        <section className="kb-home-main">
          <DecisionCheck searchRef={searchRef} />
          <BrowseEvidence />
        </section>
        <aside className="kb-side kb-home-aside" aria-label="Risks and open work">
          <SectionBody status={sectionStatus(native.query)} what="the model">
            {() => (
              <>
                <ProjectRisks native={native} />
                <OpenWork native={native} d={decisions.data} />
              </>
            )}
          </SectionBody>
        </aside>
      </div>
      <SectionBody status={sectionStatus(native.query)} what="the model">
        {() => (
          <div className="kb-home-more">
            <Owed />
            <StartHere native={native} />
            <Totals native={native} />
          </div>
        )}
      </SectionBody>
      <StatusLine />
      <ChatTray />
    </main>
  );
}
