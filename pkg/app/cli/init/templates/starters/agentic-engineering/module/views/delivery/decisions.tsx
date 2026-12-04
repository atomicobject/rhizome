// Decisions (SPEC-0143 US5): proposed decisions waiting on someone, the log of accepted and
// superseded ones with existing decision reference docs, and the specs' open questions. Each
// decision opens inside its owning spec or effort, at that item.
import { useEffect } from "react";
import { Section, sectionStatus, useGraphQL, useMarkReady } from "@rhizome/kit";
import { retiredSpec } from "./lib/model.mjs";
import { recordDecision, settleDecision } from "./lib/requests.mjs";
import { useDelivery, type Context } from "./data.tsx";
import {
  About,
  AreaHeader,
  AreaTabs,
  InlineText,
  Notices,
  Page,
  RecordLink,
  RowRequest,
  VIEW,
  ViewLink,
  day,
  plural,
  useTab,
} from "./parts.tsx";

type Decision = Context["portfolio"]["decisions"][number];
type RefDoc = {
  title: string;
  summary?: string | null;
  lastVerified?: string | null;
  ref: { notePath: string };
};
type SpecQuestions = {
  id: string;
  specStatus?: string | null;
  title: string;
  ref: { notePath: string };
  openQuestions?: { content?: string | null } | null;
};

const SPEC_TYPES = [
  "ProcessSpec",
  "ProductSpec",
  "TechnicalSpec",
  "ExperienceSpec",
  "OperationsSpec",
];
const EXTRA = `query AgenticEngineeringDecisionSources {
  referenceDoc(first: 2000) { title summary lastVerified ref { notePath } }
  specLike(first: 5000) { id specStatus ... on Node { title ref { notePath } } ${SPEC_TYPES.map((t) => `... on ${t} { openQuestions { content } }`).join(" ")} }
}`;

/** An item that records an answer rather than asking: "None.", "Resolved 2026-10-25: …", "Drew accepted …". */
const SETTLED =
  /^(\*\*|_)*(none|n\/a|nothing|no (open|blocking|product|discretionary)|resolved|decided|answered|settled|closed)\b|^\w+ (accepted|approved|decided|resolved|settled)\b/i;

/**
 * The questions still open in a spec's Open Questions section: its top-level list items that ask
 * something, or, when it is prose, the paragraphs that ask a question or carry a [TODO marker. A
 * section that says nothing is open counts for nothing.
 */
export function questionsOf(content: string | null | undefined) {
  const lines = String(content ?? "")
    .split("\n")
    .filter((l) => !/^#{1,6}\s/.test(l));
  const items = lines
    .filter((l) => /^([-*]|\d+\.)\s+\S/.test(l))
    .map((l) => l.replace(/^([-*]|\d+\.)\s+/, "").trim());
  if (items.length) return items.filter((t) => !SETTLED.test(t));
  return lines
    .join("\n")
    .split(/\n\s*\n/)
    .map((t) => t.trim())
    .filter((t) => t && !SETTLED.test(t) && /\?|\[TODO/i.test(t));
}

/** The decision's owner opens on its Delivery page with the decision focused. */
function Owner({ ctx, d }: { ctx: Context; d: Decision }) {
  const spec = ctx.portfolio.specs.find((s) => s.path === d.path);
  const effort = ctx.effortsByPath.get(d.path);
  const kind = spec?.kind ?? effort?.form ?? null;
  const label = spec ? `${spec.id} ${spec.title}` : effort ? `${effort.id} ${effort.name}` : d.path;
  return (
    <RecordLink path={d.path} kind={kind} params={kind ? { decision: d.ref } : undefined}>
      {label}
    </RecordLink>
  );
}

function DecisionRow({ ctx, d, request }: { ctx: Context; d: Decision; request?: string }) {
  return (
    <li>
      <div className="aed-row-head">
        <strong>{d.heading}</strong>
        {d.decided && <span className="aed-row-end aed-muted aed-num">{day(d.decided)}</span>}
      </div>
      {d.question && <p className="aed-sub">Question: {d.question}</p>}
      <div className="aed-row-meta">
        <span>
          In <Owner ctx={ctx} d={d} />
        </span>
        {d.by && <span>by {d.by.name}</span>}
        {d.status === "superseded" && <span className="aed-tag">superseded</span>}
        {request && <RowRequest shown label="Talk it through" text={request} />}
      </div>
    </li>
  );
}

export default function DecisionsArea() {
  const { ctx, query, notices } = useDelivery({ live: false });
  const extra = useGraphQL<{ referenceDoc?: RefDoc[]; specLike?: SpecQuestions[] }>(
    EXTRA,
    undefined,
    { partial: true },
  );
  const markReady = useMarkReady();
  useEffect(() => {
    if (ctx && extra.data) markReady();
  }, [ctx, extra.data, markReady]);
  const decisions = ctx?.portfolio.decisions ?? [];
  const waiting = decisions.filter((d) => d.status === "proposed");
  const records = (extra.data?.referenceDoc ?? []).filter((r) =>
    /(^|\/)decisions\//.test(r.ref.notePath),
  );
  const log = [
    ...decisions
      .filter((d) => d.status !== "proposed")
      .map((d) => ({ date: d.decided ?? "", d, doc: null as RefDoc | null })),
    ...records.map((doc) => ({ date: doc.lastVerified ?? "", d: null as Decision | null, doc })),
  ].sort((a, b) => b.date.localeCompare(a.date));
  const unattributed = log.filter((x) => x.d && !x.d.by).length;
  const questions = (extra.data?.specLike ?? [])
    .filter((s) => !retiredSpec({ status: s.specStatus ?? "" }))
    .map((s) => ({ s, items: questionsOf(s.openQuestions?.content) }))
    .filter((q) => q.items.length);
  const tabs = [
    { value: "waiting", label: "Waiting", count: waiting.length },
    { value: "log", label: "Log", count: log.length },
    {
      value: "questions",
      label: "Open questions",
      count: questions.reduce((n, q) => n + q.items.length, 0),
    },
  ];
  const none = !decisions.length && !records.length && !questions.length;
  const tab = useTab(tabs);
  return (
    <Page>
      <AreaHeader title="Decisions">
        {ctx && (
          <>
            {waiting.length ? (
              <ViewLink view={VIEW.decisions} params={{ tab: "waiting" }}>
                {waiting.length} proposed
              </ViewLink>
            ) : (
              "None proposed"
            )}
            ,{" "}
            <ViewLink view={VIEW.decisions} params={{ tab: "log" }}>
              {plural(log.length, "recorded decision")}
            </ViewLink>
            , and{" "}
            <ViewLink view={VIEW.decisions} params={{ tab: "questions" }}>
              {plural(
                questions.reduce((n, q) => n + q.items.length, 0),
                "open question",
              )}{" "}
              in {plural(questions.length, "spec")}
            </ViewLink>
            .
          </>
        )}
      </AreaHeader>
      {!none && <AreaTabs label="Decisions" tabs={tabs} value={tab} />}
      <Notices items={notices} />
      {!ctx ? (
        <Section title="Decisions" status={sectionStatus(query, extra)} what="decisions">
          {() => null}
        </Section>
      ) : none ? (
        <p className="aed-cap">
          No decisions are recorded yet. A decision is a list item under a spec's or effort's
          Decisions heading, with status, decided, by, question, and why; an agent records one in
          your words.
        </p>
      ) : tab === "waiting" ? (
        <>
          <p className="aed-cap">
            {waiting.length
              ? "Proposed decisions, in the record that owns them. Only a person accepts one."
              : "No decision is waiting. A decision with status proposed appears here until a person accepts it."}
          </p>
          <ul className="aed-rows">
            {waiting.map((d) => (
              <DecisionRow
                key={d.ref}
                ctx={ctx}
                d={d}
                request={settleDecision({ path: d.path }, d.heading)}
              />
            ))}
          </ul>
        </>
      ) : tab === "log" ? (
        <>
          <p className="aed-cap">
            {log.length
              ? `Accepted and superseded decisions, newest first.${unattributed ? ` ${unattributed} do not record who decided.` : ""}`
              : "No decision is accepted yet."}
            {log.length > 0 && (
              <About>
                Decision records under a decisions folder are listed beside them, dated by their
                last-verified date.
              </About>
            )}
          </p>
          <ul className="aed-rows">
            {log.map((x) =>
              x.d ? (
                <DecisionRow key={x.d.ref} ctx={ctx} d={x.d} />
              ) : (
                <li key={x.doc!.ref.notePath}>
                  <div className="aed-row-head">
                    <RecordLink path={x.doc!.ref.notePath}>{x.doc!.title}</RecordLink>
                    <span className="aed-tag">decision record</span>
                    {x.date && <span className="aed-row-end aed-muted aed-num">{day(x.date)}</span>}
                  </div>
                  {x.doc!.summary && <p className="aed-sub aed-clamp">{x.doc!.summary}</p>}
                </li>
              ),
            )}
          </ul>
        </>
      ) : (
        <>
          <p className="aed-cap">
            {questions.length
              ? "Questions still open in each active spec's Open Questions section. Items that record an answer (None, Resolved, accepted) are left out, as are archived and superseded specs."
              : "No active spec lists an open question."}
          </p>
          {questions.map(({ s, items }) => (
            <section key={s.id} className="aed-group aed-questions" aria-label={s.title}>
              <h3 className="aed-group-head">
                <RecordLink path={s.ref.notePath}>{s.title}</RecordLink>
                <span className="aed-id">{s.id}</span>
              </h3>
              <ul className="aed-rows">
                {items.map((q) => (
                  <li key={q} className="aed-row-head">
                    <span className="aed-prose">
                      <InlineText text={q} />
                    </span>
                    <span className="aed-row-end">
                      <RowRequest
                        label="Decide it"
                        text={recordDecision({ id: s.id, title: s.title, path: s.ref.notePath }, q)}
                      />
                    </span>
                  </li>
                ))}
              </ul>
            </section>
          ))}
        </>
      )}
    </Page>
  );
}
