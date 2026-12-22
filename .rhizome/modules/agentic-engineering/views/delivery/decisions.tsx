// Decisions (SPEC-0143 US5): proposed decisions waiting on someone, the log of accepted and superseded
// ones with the decision records beside them, and the specs' open questions. Each opens inside the spec
// or effort that owns it, at that item.
import { useEffect, type ReactNode } from "react";
import {
  Ledger,
  Ask,
  Band,
  Empty,
  Leaf,
  LeafAction,
  Mark,
  Row,
  sectionStatus,
  useGraphQL,
  useMarkReady,
} from "@rhizome/kit";
import { ArrowUpRight } from "lucide-react";
import { retiredSpec } from "./lib/model.mjs";
import { recordDecision, request, settleDecision } from "./lib/requests.mjs";
import { useDelivery, type Context } from "./data.tsx";
import type { DecisionItem } from "./record-parts.tsx";
import {
  InlineText,
  Page,
  RECORD,
  RecordLink,
  day,
  plural,
  useHeaderLine,
  useOpenRecord,
  useTab,
  useOpenRow,
  noticeOf,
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
const WHY = `query AgenticEngineeringDecision($ref: String!) {
  node(ref: $ref) { ... on Decision { why supersedes } }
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

/** A question's first sentence, for its row and its leaf's title. */
export const questionTitle = (q: string) => /^.*?[?.](?=\s|$)/s.exec(q)?.[0] ?? q;

/** A decision's mark: solid while it waits, a check once accepted, dashed when another replaced it. */
export function DecisionMark({ status }: { status: string | null | undefined }) {
  return status === "proposed" ? (
    <Mark kind="decision" fill="solid" label="Waiting to be decided" />
  ) : status === "superseded" ? (
    <Mark kind="decision" fill="dashed" label="Superseded" />
  ) : (
    <Mark kind="decision" fill="ring" label="Accepted" />
  );
}

const STATUS: Record<string, string> = {
  proposed: "Waiting to be decided",
  superseded: "Superseded",
  accepted: "Accepted",
};

/** A decision: what was asked, what was chosen and why, who decided, and the record that owns it. */
export function DecisionLeaf({
  decision: d,
  owner,
  partial,
  onRetry,
}: {
  decision: {
    heading: string;
    title: string;
    status: string;
    path: string;
    decided?: string | null;
    question?: string | null;
    by?: string | null;
    why?: string | null;
    supersedes?: string | null;
  };
  /** The spec or effort that owns it, and where it opens; left out on that record's own page. */
  owner?: { label: string; id: string; kind: string | null; ref: string };
  partial?: ReactNode;
  onRetry?: () => void;
}) {
  const openRecord = useOpenRecord();
  const said = d.title.replace(/^\s*\*\*[^*]+\*\*\s*/, "").trim();
  const place = owner && {
    path: d.path,
    kind: owner.kind,
    params: owner.kind ? { decision: owner.ref } : undefined,
  };
  return (
    <Leaf
      kind={
        <>
          <DecisionMark status={d.status} /> Decision
        </>
      }
      aside={STATUS[d.status] ?? d.status}
      title={<InlineText text={d.heading} />}
      sentence
      lead={said && said !== d.heading && <InlineText text={said} />}
      partial={partial}
      onRetry={onRetry}
      facts={[
        { label: "Question", value: d.question && <InlineText text={d.question} /> },
        { label: "Why", value: d.why && <InlineText text={d.why} /> },
        {
          label: d.status === "proposed" ? "Waiting on" : "Decided by",
          value: d.by ?? (d.status === "proposed" ? "No one named" : "Not recorded"),
        },
        { label: "Date", value: d.decided && day(d.decided) },
        { label: "Replaces", value: d.supersedes && <InlineText text={d.supersedes} /> },
        { label: "Recorded in", value: place && <RecordLink {...place}>{owner.label}</RecordLink> },
      ]}
      actions={
        <>
          {place && (
            <LeafAction icon={<ArrowUpRight />} shortcut="Enter" {...openRecord(place)}>
              Open in {owner.id}
            </LeafAction>
          )}
          <Ask
            label={d.status === "proposed" ? "Decide it" : undefined}
            text={
              d.status === "proposed"
                ? settleDecision({ path: d.path }, d.heading)
                : request({
                    route: "status",
                    ask: `Explain the decision "${d.heading}": what it settled and what now depends on it.`,
                    records: [{ path: d.path }],
                  })
            }
          />
        </>
      }
    />
  );
}

/** A question a spec leaves open, with the request that records its answer. */
export function QuestionLeaf({
  question,
  spec,
  onSpec,
}: {
  question: string;
  spec: { id?: string; title?: string; path: string };
  onSpec?: boolean;
}) {
  const openRecord = useOpenRecord();
  const title = questionTitle(question);
  const rest = question.slice(title.length).trim();
  return (
    <Leaf
      kind={
        <>
          <Mark kind="decision" fill="solid" label="Open question" /> Open question
        </>
      }
      aside={onSpec ? undefined : <code>{spec.id}</code>}
      title={<InlineText text={title} />}
      sentence
      lead={rest && <InlineText text={rest} />}
      facts={[
        {
          label: "Asked in",
          value: !onSpec && <RecordLink path={spec.path}>{spec.title}</RecordLink>,
        },
        {
          label: "To close it",
          value:
            "Answer it in your words. An agent records the decision in the spec and takes the question off the list.",
        },
      ]}
      actions={
        <>
          {!onSpec && (
            <LeafAction
              icon={<ArrowUpRight />}
              shortcut="Enter"
              {...openRecord({ path: spec.path })}
            >
              Open spec
            </LeafAction>
          )}
          <Ask label="Record decision" shortcut="D" text={recordDecision(spec, question)} />
        </>
      }
    />
  );
}

/** The spec or effort a decision is written in. */
function ownerOf(ctx: Context, d: Decision) {
  const spec = ctx.portfolio.specs.find((s) => s.path === d.path);
  const effort = ctx.effortsByPath.get(d.path);
  return {
    label: spec?.title ?? effort?.name ?? d.path,
    id: spec?.id ?? effort?.id ?? "its note",
    kind: spec?.kind ?? effort?.form ?? null,
    ref: d.ref,
  };
}

const month = (iso: string) =>
  iso
    ? new Date(`${iso.slice(0, 7)}-01T00:00:00Z`).toLocaleDateString(undefined, {
        month: "long",
        year: "numeric",
        timeZone: "UTC",
      })
    : "No date recorded";

type Item =
  | { id: string; date: string; d: Decision; doc?: undefined }
  | { id: string; date: string; doc: RefDoc; d?: undefined };

/** The open decision, with the reason its note records: read only while it is open. */
function OpenDecision({ ctx, d }: { ctx: Context; d: Decision }) {
  const more = useGraphQL<{ node: Pick<DecisionItem, "why" | "supersedes"> | null }>(
    WHY,
    { ref: d.ref },
    { partial: true },
  );
  return (
    <DecisionLeaf
      decision={{ ...d, by: d.by?.name, ...more.data?.node }}
      owner={ownerOf(ctx, d)}
      partial={more.isError ? "The reason could not be read." : undefined}
      onRetry={() => void more.refetch()}
    />
  );
}

function DocLeaf({ doc }: { doc: RefDoc }) {
  const openRecord = useOpenRecord();
  return (
    <Leaf
      kind={
        <>
          <Mark kind="type" color="var(--type-9)" label="Decision record" /> Decision record
        </>
      }
      aside={doc.lastVerified ? `Verified ${day(doc.lastVerified)}` : undefined}
      title={doc.title}
      lead={doc.summary && <InlineText text={doc.summary} />}
      actions={
        <>
          <LeafAction
            icon={<ArrowUpRight />}
            shortcut="Enter"
            {...openRecord({ path: doc.ref.notePath })}
          >
            Open
          </LeafAction>
          <Ask
            text={request({
              route: "status",
              ask: "Explain this decision record: what it settled and what now depends on it.",
              records: [{ title: doc.title, path: doc.ref.notePath }],
            })}
          />
        </>
      }
    />
  );
}

export default function DecisionsArea() {
  const { ctx, query, notices, pending } = useDelivery({ live: false });
  const extra = useGraphQL<{ referenceDoc?: RefDoc[]; specLike?: SpecQuestions[] }>(
    EXTRA,
    undefined,
    { partial: true },
  );
  const markReady = useMarkReady();
  useEffect(() => {
    if (ctx && extra.data) markReady();
  }, [ctx, extra.data, markReady]);
  const openRecord = useOpenRecord();
  const decisions = ctx?.portfolio.decisions ?? [];
  const waiting: Item[] = decisions
    .filter((d) => d.status === "proposed")
    .map((d) => ({ id: d.ref, date: d.decided ?? "", d }));
  const records = (extra.data?.referenceDoc ?? []).filter((r) =>
    /(^|\/)decisions\//.test(r.ref.notePath),
  );
  const log: Item[] = [
    ...decisions
      .filter((d) => d.status !== "proposed")
      .map((d) => ({ id: d.ref, date: d.decided ?? "", d })),
    ...records.map((doc) => ({ id: doc.ref.notePath, date: doc.lastVerified ?? "", doc })),
  ].sort((a, b) => b.date.localeCompare(a.date));
  const questions = (extra.data?.specLike ?? [])
    .filter((s) => !retiredSpec({ status: s.specStatus ?? "" }))
    .map((s) => ({
      s,
      items: questionsOf(s.openQuestions?.content).map((q, i) => ({ id: `${s.id}?${i}`, q })),
    }))
    .filter((q) => q.items.length);
  const asked = questions.reduce((n, q) => n + q.items.length, 0);
  const tabs = [
    { value: "waiting", label: "Waiting", count: waiting.length },
    { value: "log", label: "Log", count: log.length },
    { value: "questions", label: "Open questions", count: asked },
  ];
  const tab = useTab(tabs);
  const none = ctx && extra.data && !decisions.length && !records.length && !questions.length;
  const line = useHeaderLine({ label: "Decisions", tabs: none ? [] : tabs, value: tab });
  const list = tab === "waiting" ? waiting : log;
  const selection = useOpenRow({
    ids:
      tab === "questions"
        ? questions.flatMap((q) => q.items.map((i) => i.id))
        : list.map((x) => x.id),
    param: RECORD,
  });
  const status = sectionStatus(query, extra);
  const partial = noticeOf(...notices);

  let leaf: ReactNode = null;
  if (tab === "questions") {
    const at = questions.find((q) => q.items.some((i) => i.id === selection.selected));
    const open = at?.items.find((i) => i.id === selection.selected);
    leaf = at && open && (
      <QuestionLeaf
        question={open.q}
        spec={{ id: at.s.id, title: at.s.title, path: at.s.ref.notePath }}
      />
    );
  } else {
    const open = list.find((x) => x.id === selection.selected);
    leaf =
      ctx && open ? (
        open.d ? (
          <OpenDecision ctx={ctx} d={open.d} />
        ) : (
          <DocLeaf doc={open.doc} />
        )
      ) : null;
  }

  if (tab === "questions")
    return (
      <Page title="Decisions" line={line} pending={pending}>
        <Ledger
          label="Open questions"
          what="open questions"
          columns={[
            {
              label: (
                <>
                  <b>{plural(asked, "question")}</b> in {plural(questions.length, "active spec")}
                </>
              ),
            },
          ]}
          status={status}
          partial={partial}
          selection={selection}
          leaf={leaf}
        >
          {questions.map(({ s, items }) => [
            <Band
              key={s.id}
              record
              title={s.title}
              count={items.length}
              mark={<Mark kind="type" color="var(--type-11)" label="Spec" />}
            />,
            ...items.map(({ id, q }) => (
              <Row
                key={id}
                id={id}
                wrap
                title={<InlineText text={questionTitle(q)} />}
                mark={<Mark kind="decision" fill="ring" label="Open question" />}
                {...openRecord({ path: s.ref.notePath })}
              />
            )),
          ])}
          {!questions.length && (
            <Empty title="No active spec has an open question">
              A question in a spec's Open Questions section shows here until its answer is recorded.
            </Empty>
          )}
        </Ledger>
      </Page>
    );

  let shown = "";
  return (
    <Page title="Decisions" line={line} pending={pending}>
      <Ledger
        label={tab === "waiting" ? "Decisions waiting" : "Decision log"}
        what="decisions"
        columns={[
          {
            label:
              tab === "waiting" ? (
                <>
                  <b>{plural(waiting.length, "decision")}</b> waiting for a person
                </>
              ) : (
                <>
                  <b>{plural(log.length, "decision")}</b>
                  {log.some((x) => x.d && !x.d.by) &&
                    `, ${log.filter((x) => x.d && !x.d.by).length} without a name`}
                </>
              ),
          },
          ...(list.length
            ? [
                { label: "Recorded in", width: "minmax(0, 0.45fr)", narrow: "hide" as const },
                {
                  label: tab === "waiting" ? "Waiting on" : "By",
                  width: "minmax(0, 0.22fr)",
                  narrow: "hide" as const,
                },
                { label: "Date", width: "64px", align: "end" as const },
              ]
            : []),
        ]}
        status={status}
        partial={partial}
        selection={selection}
        leaf={leaf}
      >
        {list.flatMap((x) => {
          const band = tab === "log" ? month(x.date) : "";
          const head =
            band && band !== shown ? (
              <Band
                key={band}
                title={band}
                count={log.filter((y) => month(y.date) === band).length}
              />
            ) : null;
          shown = band;
          const owner = x.d && ctx ? ownerOf(ctx, x.d) : null;
          return [
            head,
            <Row
              key={x.id}
              id={x.id}
              wrap={Boolean(x.d)}
              title={<InlineText text={x.d ? x.d.heading : x.doc.title} />}
              mark={
                x.d ? (
                  <DecisionMark status={x.d.status} />
                ) : (
                  <Mark kind="type" color="var(--type-9)" label="Decision record" />
                )
              }
              {...(x.d
                ? openRecord({
                    path: x.d.path,
                    kind: owner?.kind,
                    params: owner?.kind ? { decision: x.d.ref } : undefined,
                  })
                : openRecord({ path: x.doc.ref.notePath }))}
            >
              {owner ? owner.label : "Its own note"}
              {x.d?.by?.name ?? null}
              {x.date ? day(x.date) : null}
            </Row>,
          ];
        })}
        {!list.length && (
          <Empty
            title={
              none
                ? "No decision is recorded yet"
                : tab === "waiting"
                  ? "No decision is waiting"
                  : "No decision is accepted yet"
            }
          >
            {none
              ? "A decision is a list item under a spec's or an effort's Decisions heading, with who decided and why. An agent records one in your words."
              : tab === "waiting"
                ? `A proposed decision waits here until a person accepts it.${log[0]?.date ? ` The last one was settled on ${day(log[0].date)}.` : ""}`
                : "Accepted and replaced decisions are kept here, newest first."}
          </Empty>
        )}
      </Ledger>
    </Page>
  );
}
