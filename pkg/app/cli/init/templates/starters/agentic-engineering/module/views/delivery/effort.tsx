// The effort page for EffortNote and EffortWorkspace (SPEC-0143 US3). Its eight stages, plan to owed
// checks, run across the top; under them is what moves it on, what is still owed, what it delivered and
// where it left the plan, its stories, reviews and decisions, and the note's own text. The execution log
// is read only when opened. A `decision` param opens one decision.
import { useEffect, type ReactNode } from "react";
import {
  Ask,
  Band,
  Empty,
  Leaf,
  LeafAction,
  LeafItem,
  Mark,
  Masthead,
  RecordLedger,
  Row,
  Section,
  sectionStatus,
  useGraphQL,
  useMarkReady,
  useViewContext,
  useViewHeader,
  useViewParams,
} from "@rhizome/kit";
import { ArrowUpRight, GitPullRequest, MessagesSquare } from "lucide-react";
import {
  checklistItems,
  humanOnly,
  ledgerRows,
  liveEntry,
  reviewRounds,
  statusOnDefault,
  storyState,
} from "./lib/model.mjs";
import { cap, reportItems, stageSummary, stages } from "./lib/answers.mjs";
import { closeEffort, request } from "./lib/requests.mjs";
import { changeAction, effortLocator, effortState } from "./inflight.tsx";
import { RoundLine } from "./rounds.tsx";
import { useCurrentUser, useDelivery, type Context, type Effort, type Spec } from "./data.tsx";
import { DecisionLeaf, DecisionMark } from "./decisions.tsx";
import { deliveryPr, deliveryPrUrl } from "./evidence.tsx";
import {
  CheckLeaf,
  DeviationMark,
  EffortLeaf,
  ListedStory,
  SpecLeaf,
  assignedTo,
} from "./leaves.tsx";
import { checkTitle } from "./owed.tsx";
import {
  JumpLinks,
  LinkSource,
  TextLeaf,
  recordColumns,
  refArg,
  useOpenPart,
  type DecisionItem,
} from "./record-parts.tsx";
import { useLeave } from "./stories.tsx";
import {
  CheckMark,
  EffortMark,
  InlineText,
  RecordLink,
  SpecMark,
  StageTrack,
  StoryBar,
  StoryMark,
  StoryName,
  VIEW,
  WriteAction,
  checkKind,
  day,
  plural,
  shortId,
  storyTitle,
  useOpenRecord,
  useOpenView,
  useLate,
  TitleWait,
  noticeOf,
} from "./parts.tsx";

type Body = { content?: string | null } | null;
type Material = {
  title?: string | null;
  ref: { notePath: string };
  actualDelivered?: Body;
  deviations?: Body;
  closureChecklist?: Body;
  executionNotes?: Body;
};
type EffortRead = {
  title: string;
  ref: { notePath: string; typeName?: string | null };
  id?: string;
  name?: string;
  status?: string;
  summary?: string;
  createdAt?: string | null;
  closedAt?: string | null;
  planApprovedBy?: string | null;
  pullRequests?: string[] | null;
  owner?: { displayName?: string | null; ref?: { notePath: string } } | null;
  followsUp?: { id: string; name?: string; ref?: { notePath: string } } | null;
  governingSpecs?:
    | { id: string; title?: string; ref?: { notePath: string; typeName?: string } }[]
    | null;
  scope?: Body;
  actualDelivered?: Body;
  originalIntendedDelivery?: Body;
  deviations?: Body;
  plan?: Body;
  planApproval?: Body;
  specSetFrozen?: Body;
  storiesInScopeFrozen?: Body;
  closureChecklist?: Body;
  compoundingFollowUps?: Body;
  reviewLedger?: Body;
  statusSection?: Body;
  decisions?: { decisions?: DecisionItem[] | null } | null;
  implementationPlan?: Material | null;
  workLog?: Material | null;
  frozenScope?: Material | null;
  materials?: Material[] | null;
};

const NODE = "... on Node { title ref { notePath typeName } }";
const MATERIAL = `title ref { notePath } actualDelivered { content } deviations { content } closureChecklist { content }`;
const EFFORT_QUERY = `query AgenticEngineeringEffort($ref: String!) {
  node(ref: $ref) {
    title ref { notePath typeName }
    ... on Effort {
      id name status summary createdAt closedAt planApprovedBy pullRequests
      owner { displayName ${NODE} }
      followsUp { id name ${NODE} }
      governingSpecs { id ${NODE} }
    }
    ... on EffortNote {
      scope { content } actualDelivered { content } originalIntendedDelivery { content } deviations { content }
      plan { content } planApproval { content } specSetFrozen { content } storiesInScopeFrozen { content }
      closureChecklist { content } compoundingFollowUps { content } reviewLedger { content } statusSection { content }
      decisions { decisions { title status decided question why supersedes by { displayName } ref { ref } } }
    }
    ... on EffortWorkspace {
      implementationPlan { ${MATERIAL} } workLog { ${MATERIAL} } frozenScope { ${MATERIAL} } materials { title ref { notePath } }
    }
  }
}`;
const LOG_QUERY = `query AgenticEngineeringEffortLog($ref: String!) {
  node(ref: $ref) { ... on EffortNote { executionNotes { content } } ... on EffortWorkspace { workLog { executionNotes { content } } } }
}`;

const text = (value: unknown) => (typeof value === "string" ? value : undefined);

/** An answer with its pull request's number as a link. */
function LinkedAnswer({
  words,
  pr,
}: {
  words: string;
  pr: { number: number; url: string } | null;
}) {
  const [before, ...after] = pr ? words.split(`#${pr.number}`) : [words];
  return (
    <>
      {before}
      {pr && after.length > 0 && (
        <>
          <a href={pr.url} target="_blank" rel="noreferrer">
            #{pr.number}
          </a>
          {after.join(`#${pr.number}`)}
        </>
      )}
    </>
  );
}

/** Why a stage is the next one, and what it changes in the record. */
const WHY: Record<string, string> = {
  scope: "Nothing in the record says which stories it is meant to deliver yet.",
  approval: "The record does not say that anyone approved its plan.",
  closed:
    "Closing it writes down what it delivered, so the record is finished when the work lands.",
  pr: "The work is on a branch, and no pull request offers it for review.",
  checks: "The pull request's checks have not all passed.",
  review: "The pull request still needs its review settled.",
  landed: "The pull request carries the finished record, so merging it closes this effort.",
};

/** What moves an open effort on: its next stage, its pull request and branch, and closing it. */
function NextLeaf({
  ctx,
  effort,
  workspace,
  title,
  step,
  opened,
  missing,
  about,
}: {
  ctx: Context;
  effort: Effort;
  workspace: boolean;
  title: string;
  /** The stage that is next. */
  step: string | undefined;
  /** The effort is still planned or active, so it can be closed. */
  opened: boolean;
  /** What closing it still lacks. */
  missing: string[];
  about?: string | null;
}) {
  const { entry, position, review, gates, settle } = effortState(ctx, effort);
  const at = effortLocator(effort, entry?.ref.name);
  const ask = changeAction(ctx, effort, position, at);
  const pr = entry?.ref.pr;
  const gate = (key: string) => gates.find((g) => g.key === key)?.detail;
  const here = statusOnDefault(effort, ctx);
  const there = entry?.snapshot.status;
  const planned = position.key === "landed-open" && here === "planned";
  return (
    <Leaf
      kind={
        <>
          <span className="aed-icon">
            <GitPullRequest size={15} strokeWidth={1.75} aria-hidden="true" />
          </span>{" "}
          Next step
        </>
      }
      title={title}
      sentence
      lead={
        step === "closed" && planned
          ? "Its scope is frozen and its plan is approved, so work can begin."
          : step === "closed" && position.key === "landed-open"
            ? `Its work is on ${ctx.defaultBranch ?? "the default branch"}, but the note is still marked ${effort.status || "open"}. Closing it writes down what it delivered.`
            : WHY[step ?? ""]
      }
      facts={[
        {
          label: "Pull request",
          value: pr && (
            <a href={pr.url} target="_blank" rel="noreferrer">
              #{pr.number}
            </a>
          ),
        },
        { label: "Checks", value: pr && cap(gate("checks") ?? "") },
        { label: "Review", value: pr && cap(gate("review") ?? "") },
        {
          label: "Conflicts",
          value:
            pr &&
            (pr.mergeable === "CONFLICTING"
              ? "It has conflicts to resolve"
              : pr.mergeable === "MERGEABLE"
                ? "None"
                : "Not checked yet"),
        },
        {
          label: "In the way",
          value: review && review.blockers.length > 1 && cap(`${review.blockers.join(", ")}.`),
        },
        { label: "Branch", value: entry && <code>{entry.ref.name}</code> },
        { label: "Last commit", value: entry?.ref.tipDate && day(entry.ref.tipDate) },
        {
          label: "Changes here",
          value:
            here &&
            there &&
            here !== there &&
            `On ${ctx.defaultBranch ?? "the default branch"} this note still says ${here}. The branch marks it ${there}.`,
        },
        { label: "The effort", value: about && <InlineText text={about} /> },
      ]}
      actions={
        <>
          {pr && (
            <LeafAction icon={<ArrowUpRight />} shortcut="Enter" href={pr.url}>
              Open pull request
            </LeafAction>
          )}
          {/* A note previews its closing here; a workspace has no preview, so it asks. */}
          {opened && !planned && !workspace && there !== "complete" && (
            <WriteAction
              shortcut="S"
              action="effort-close"
              input={{ effort: effort.path }}
              route="close"
              label="Preview closing"
              fallback={closeEffort(at)}
            >
              Preview closing
            </WriteAction>
          )}
          <Ask label={ask.label} text={ask.text} />
        </>
      }
    >
      {step === "closed" && !planned && missing.length > 0 && (
        <Section title="Closing still needs" count={missing.length}>
          <ul>
            {missing.map((m) => (
              <LeafItem key={m} mark={<Mark kind="commitment" fill="ring" label="Not there yet" />}>
                <InlineText text={m} />
              </LeafItem>
            ))}
          </ul>
        </Section>
      )}
      {settle.length > 0 && (
        <Section title="Then settle" count={settle.length}>
          <ul>
            {settle.map((s) => (
              <LeafItem key={s.id} mark={<StoryMark state="delivered" />} note={shortId(s.id)}>
                <RecordLink
                  className="aed-name"
                  path={s.path}
                  kind={ctx.specsById.get(s.specId)?.kind}
                  params={{ story: s.id }}
                >
                  <InlineText text={storyTitle(s.title)} />
                </RecordLink>
              </LeafItem>
            ))}
          </ul>
        </Section>
      )}
    </Leaf>
  );
}

/** One reviewer's rounds: the score as a line where it was scored, then each round with what it found. */
function ReviewLeaf({ name, rounds }: { name: string; rounds: Rounds }) {
  const scored = rounds.filter((r) => r.score !== null);
  return (
    <Leaf
      kind={
        <>
          <ReviewIcon /> Review
        </>
      }
      aside={plural(rounds.length, "round")}
      title={name}
      sentence
      lead={scored.length > 1 && <RoundLine rounds={scored} />}
    >
      <Section title="Rounds" count={rounds.length}>
        <ul>
          {rounds.map((r, i) => (
            <LeafItem
              key={i}
              note={r.score === null ? r.head : `${r.score}${r.max ? `/${r.max}` : ""}`}
              detail={
                (r.findings || (r.score !== null && r.verdict)) && (
                  <InlineText
                    text={[r.score !== null && r.verdict, r.findings].filter(Boolean).join(". ")}
                  />
                )
              }
            >
              Round {r.round}
              {r.score === null && r.verdict && (
                <>
                  : <InlineText text={r.verdict} />
                </>
              )}
            </LeafItem>
          ))}
        </ul>
      </Section>
    </Leaf>
  );
}
type Rounds = ReturnType<typeof reviewRounds>["rounds"];
const ReviewIcon = () => (
  <span className="aed-icon" aria-hidden="true">
    <MessagesSquare size={15} strokeWidth={1.75} />
  </span>
);

/** The execution log, read only once it is open: it can be longer than the rest of the note. */
function LogLeaf({ refValue, from }: { refValue: string; from?: string }) {
  const log = useGraphQL<{
    node: { executionNotes?: Body; workLog?: { executionNotes?: Body } | null } | null;
  }>(LOG_QUERY, { ref: refValue }, { partial: true });
  const node = log.data?.node;
  return (
    <TextLeaf
      kind="The note"
      title="Execution log"
      sentence
      status={sectionStatus(log)}
      what="the log"
      body={node?.executionNotes?.content ?? node?.workLog?.executionNotes?.content}
      from={from}
      empty="This effort has no execution notes."
    />
  );
}

export default function EffortPage() {
  const context = useViewContext();
  const params = useViewParams();
  const view = useOpenView();
  const openRecord = useOpenRecord();
  const ref = context.kind === "node" ? context.ref : null;
  const refValue = refArg(ref);
  const own = useGraphQL<{ node: EffortRead | null }>(
    EFFORT_QUERY,
    { ref: refValue },
    { enabled: ref !== null, partial: true },
  );
  const { ctx, query, notices, live: branches } = useDelivery({ live: true, history: true });
  const user = useCurrentUser();
  const markReady = useMarkReady();
  const read = own.data?.node ?? null;
  useEffect(() => {
    if (own.data && (ctx || query.isError)) markReady();
  }, [own.data, ctx, query.isError, markReady]);

  const path = read?.ref.notePath ?? ref?.notePath ?? "";
  const effort = ctx?.effortsByPath.get(path) ?? null;
  const state = ctx && effort ? effortState(ctx, effort) : null;
  const workspace =
    (read?.ref.typeName ?? (context.kind === "node" ? context.type : "")) === "EffortWorkspace";
  const material = read?.workLog ?? read?.implementationPlan ?? null;
  // A workspace's sections live in its materials, and their links resolve from there.
  const section = (key: "actualDelivered" | "deviations" | "closureChecklist") => ({
    body: read?.[key]?.content ?? material?.[key]?.content ?? null,
    from: read?.[key]?.content ? undefined : material?.ref.notePath,
  });
  const report = section("actualDelivered");
  const strayed = section("deviations");
  const checklist = section("closureChecklist");
  const opened = read?.status === "planned" || read?.status === "active";
  const moving = ["in-review", "on-branch", "landed-open"].includes(state?.position.key ?? "");
  const list = state ? stages(state.gates) : [];
  const next = moving ? (stageSummary(list).next ?? "finish it") : null;
  const step = list.find((s) => s.state === "next")?.key;

  const checks = state?.checks ?? [];
  const human = checks.filter((c) => humanOnly(c.kind));
  const others = checks.filter((c) => !humanOnly(c.kind));
  const unchecked = reportItems(
    checklistItems(checklist.body)
      .filter((i) => !i.checked)
      .map((i) => i.line.trim())
      .join("\n"),
  ).map((item, i) => ({ ...item, id: `closure-${i + 1}` }));
  const delivered = reportItems(report.body).map((item, i) => ({
    ...item,
    id: `delivered-${i + 1}`,
  }));
  const deviations = reportItems(strayed.body).map((item, i) => ({
    ...item,
    id: `deviation-${i + 1}`,
  }));
  const stories = (state?.frozen ?? []).map((id) => ({ id, story: ctx?.storiesById.get(id) }));
  const keyOf = (s: (typeof stories)[number]) =>
    s.story && ctx ? storyState(s.story, ctx).key : "";
  const decisions = read?.decisions?.decisions ?? [];
  const decisionId = (d: DecisionItem) => d.ref.ref;
  const byReviewer = new Map<string, Rounds>();
  for (const r of reviewRounds(read?.reviewLedger?.content).rounds) {
    const name = r.reviewer || "Reviews";
    byReviewer.set(name, [...(byReviewer.get(name) ?? []), r]);
  }
  const reviews = [...byReviewer].map(([name, rounds]) => ({ id: `review-${name}`, name, rounds }));
  const specs = (read?.governingSpecs ?? []).map((s) => ({
    ...s,
    known: ctx?.specsById.get(s.id) as Spec | undefined,
  }));
  const specRows = ctx ? new Map(ledgerRows(ctx).map((r) => [r.id, r])) : new Map();
  const before =
    read?.followsUp && ctx ? ctx.effortsByPath.get(read.followsUp.ref?.notePath ?? "") : undefined;
  const note = [
    { id: "scope", title: "Scope", body: read?.scope?.content },
    { id: "plan", title: "Plan", body: read?.plan?.content },
    {
      id: "approval",
      title: "Plan approval",
      body: read?.planApproval?.content,
      note: read?.planApprovedBy ? `By ${read.planApprovedBy}` : undefined,
    },
    { id: "intended", title: "Intended delivery", body: read?.originalIntendedDelivery?.content },
    { id: "frozen-specs", title: "Frozen specs", body: read?.specSetFrozen?.content },
    { id: "frozen-stories", title: "Frozen stories", body: read?.storiesInScopeFrozen?.content },
    {
      id: "closure",
      title: "Closure checklist",
      ...checklist,
      note: state?.closure
        ? `${state.closure.checked} of ${state.closure.checked + state.closure.unchecked}`
        : undefined,
    },
    { id: "review-ledger", title: "Review ledger", body: read?.reviewLedger?.content },
    { id: "follow-ups", title: "Follow-ups", body: read?.compoundingFollowUps?.content },
    { id: "status", title: "Status", body: read?.statusSection?.content },
  ].filter((s): s is typeof s & { body: string } => Boolean(s.body));
  const materials = workspace
    ? [
        read?.implementationPlan,
        read?.workLog,
        read?.frozenScope,
        ...(read?.materials ?? []),
      ].filter(
        (m, i, all): m is Material =>
          Boolean(m) && all.findIndex((n) => n?.ref.notePath === m?.ref.notePath) === i,
      )
    : [];

  const ids = [
    ...(next ? ["next"] : []),
    ...human.map((c) => c.item.ref),
    ...others.map((c) => c.item.ref),
    ...unchecked.map((u) => u.id),
    ...delivered.map((d) => d.id),
    ...deviations.map((d) => d.id),
    ...stories.map((s) => s.id),
    ...decisions.map(decisionId),
    ...reviews.map((r) => r.id),
    ...specs.map((s) => s.id),
    ...(before ? [before.path] : []),
    ...note.map((n) => n.id),
    ...(read ? ["log"] : []),
    ...materials.map((m) => m.ref.notePath),
  ];
  const late = useLate();
  // An open effort's place depends on its branch and pull request, so it is not told from the note alone.
  const reading = opened && branches.read.pending && !late;
  const placed = query.isError || Boolean(ctx && !reading);
  const selection = useOpenPart(ids, undefined, { decision: text(params.decision) }, placed);
  const open = selection.selected;
  const leaving = useLeave(ctx, state?.settle.map((s) => s.id) ?? [], selection);

  useViewHeader({
    actions: read
      ? [
          {
            id: "trace",
            label: "Trace",
            icon: "network",
            onSelect: () => void view(VIEW.trace, { path }).onOpen(),
          },
        ]
      : [],
  });

  const count = (key: string) => stories.filter((s) => keyOf(s) === key).length;
  const settled = count("satisfied");
  const waiting = count("delivered");
  const closure = state?.closure;
  const live = state?.entry?.ref.pr ?? null;
  const landedPr = effort && ctx ? deliveryPr(effort, ctx) : null;
  const landedUrl = effort && ctx ? deliveryPrUrl(effort, ctx) : null;

  const masthead = (
    <Masthead
      kind={
        <>
          <EffortMark position={state?.position} /> Effort <code>{read?.id}</code>
        </>
      }
      title={read?.name ?? read?.title ?? (own.isPending ? <TitleWait /> : "Effort")}
      facts={[
        {
          label: "Status",
          value:
            state && moving && !reading ? state.position.label : read?.status && cap(read.status),
        },
        {
          label: read?.closedAt ? "Closed" : "Opened",
          value: (read?.closedAt ?? read?.createdAt) && day(read?.closedAt ?? read?.createdAt),
        },
        {
          label: "Stories",
          value:
            state &&
            (!stories.length
              ? "None in scope"
              : waiting
                ? `${settled} of ${stories.length} settled`
                : settled === stories.length
                  ? `${settled}, all satisfied`
                  : `${stories.length}${settled ? `, ${settled} satisfied` : ""}`),
        },
        {
          label: "Closure list",
          value: closure && `${closure.checked} of ${closure.checked + closure.unchecked}`,
        },
        { label: "Owner", value: read?.owner?.displayName },
        {
          label: "Landed in",
          value:
            !moving &&
            landedPr &&
            (landedUrl ? (
              <a href={landedUrl} target="_blank" rel="noreferrer">
                {landedPr}
              </a>
            ) : (
              landedPr
            )),
        },
      ]}
      figure={state && <StageTrack gates={state.gates} full reading={reading} />}
    >
      {reading ? (
        <p className="aed-quiet">Reading its branch and pull request…</p>
      ) : state ? (
        <p>
          <b>{state.answer.verdict}</b> <LinkedAnswer words={state.answer.rest} pr={live} />
        </p>
      ) : (
        read?.summary && (
          <p>
            <InlineText text={read.summary} />
          </p>
        )
      )}
    </Masthead>
  );

  const about = (what: string, title: string) =>
    request({
      route: "status",
      ask: `Explain this ${what} of the effort, and what followed from it: "${title}".`,
      records: [{ id: read?.id, title: read?.name, path }],
    });

  const leafOf = (): ReactNode => {
    if (open === "next" && reading)
      return <Leaf title="" status={{ status: "loading" }} what="its branch and pull request" />;
    if (open === "next" && ctx && effort)
      return (
        <NextLeaf
          ctx={ctx}
          effort={effort}
          workspace={workspace}
          title={nextTitle}
          step={step}
          opened={opened}
          missing={[
            ...(delivered.length ? [] : ["What it delivered, in the note"]),
            ...unchecked.map((u) => u.lead),
          ]}
          about={read?.summary}
        />
      );
    const check = checks.find((c) => c.item.ref === open);
    if (check && ctx)
      return <CheckLeaf ctx={ctx} row={check} user={user} onEffort about={read?.summary} />;
    const said = delivered.find((d) => d.id === open);
    const left = deviations.find((d) => d.id === open);
    const todo = unchecked.find((u) => u.id === open);
    const item = said ?? left ?? todo;
    if (item)
      return (
        <TextLeaf
          kind={
            said ? (
              <>
                <Mark fill="done" label="Delivered" /> Delivered
              </>
            ) : left ? (
              <>
                <DeviationMark /> Where it left the plan
              </>
            ) : (
              <>
                <Mark kind="commitment" fill="ring" label="Unchecked" /> On the closure list,
                unchecked
              </>
            )
          }
          title={<InlineText text={item.lead} />}
          sentence
          body={item.rest}
          from={(said ? report : left ? strayed : checklist).from}
          actions={
            <>
              {todo && read?.status === "active" && effort && !workspace && (
                <WriteAction
                  shortcut="S"
                  action="effort-close"
                  input={{ effort: path }}
                  route="close"
                  label="Preview closing"
                  fallback={closeEffort(effortLocator(effort))}
                >
                  Preview closing
                </WriteAction>
              )}
              <Ask
                text={
                  todo && effort && read?.status !== "planned"
                    ? closeEffort(
                        effortLocator(effort),
                        `Unchecked on its closure list: ${item.lead}`,
                      )
                    : about(
                        said ? "delivered item" : todo ? "closure item" : "deviation",
                        item.lead,
                      )
                }
              />
            </>
          }
        />
      );
    const story = stories.find((s) => s.id === open);
    if (story?.story && ctx) return <ListedStory ctx={ctx} id={story.id} {...leaving} />;
    if (story)
      return (
        <TextLeaf
          kind="Story"
          title={story.id}
          sentence
          body={null}
          empty="This effort froze a story the index does not hold. Its spec may have dropped or renamed it."
        />
      );
    const decision = decisions.find((d) => decisionId(d) === open);
    if (decision)
      return (
        <DecisionLeaf
          decision={{
            ...decision,
            heading: decision.question || decision.title,
            status: decision.status ?? "accepted",
            by: decision.by?.displayName,
            path,
          }}
        />
      );
    const review = reviews.find((r) => r.id === open);
    if (review) return <ReviewLeaf name={review.name} rounds={review.rounds} />;
    const spec = specs.find((s) => s.id === open);
    if (spec?.known && ctx) return <SpecLeaf ctx={ctx} spec={spec.known} />;
    if (before && before.path === open && ctx)
      return <EffortLeaf ctx={ctx} effort={before} user={user} />;
    const part = note.find((n) => n.id === open);
    if (part)
      return (
        <TextLeaf
          kind="The note"
          aside={part.note}
          title={part.title}
          sentence
          lead={part.id === "scope" && read?.summary && <InlineText text={read.summary} />}
          body={part.body}
          from={"from" in part ? part.from : undefined}
        />
      );
    if (open === "log")
      return (
        <LogLeaf refValue={refValue} from={workspace ? read?.workLog?.ref.notePath : undefined} />
      );
    const doc = materials.find((m) => m.ref.notePath === open);
    return (
      doc && (
        <TextLeaf
          kind="Workspace material"
          title={doc.title ?? doc.ref.notePath}
          facts={[{ label: "Path", value: <code>{doc.ref.notePath}</code> }]}
          body={null}
          actions={
            <LeafAction
              icon={<ArrowUpRight />}
              shortcut="Enter"
              {...openRecord({ path: doc.ref.notePath })}
            >
              Open
            </LeafAction>
          }
        />
      )
    );
  };

  // One owner for every check is in the leaf; a name on each row only tells several owners apart.
  const several = new Set(human.map((c) => c.item.assignee?.name)).size > 1;
  const nextTitle = reading
    ? "Reading its branch and pull request…"
    : next === "land it" && live
      ? `Merge pull request #${live.number}`
      : cap(next ?? "");
  const own_ = sectionStatus(own);
  const loading = own_?.status === "ready" && !ctx && !query.isError;
  const checkRow = (c: (typeof checks)[number]) => (
    <Row
      key={c.item.ref}
      id={c.item.ref}
      wrap
      title={<InlineText text={checkTitle(c.text)} />}
      mark={<CheckMark kind={c.kind} yours={assignedTo(c, user)} />}
    >
      {humanOnly(c.kind) ? (several && c.item.assignee?.name) || null : checkKind(c.kind)}
      {c.since ? day(c.since) : null}
    </Row>
  );
  // A state every story shares is said once beside the band; each row then keeps only its mark.
  const shared = stories.length > 1 && new Set(stories.map(keyOf)).size === 1;
  const word: Record<string, string> = {
    satisfied: "Satisfied",
    delivered: "To settle",
    "in-flight": "In flight",
    ready: "Ready",
    draft: "Draft",
    "": "Not in the index",
  };

  return (
    <main className="aed-page">
      <LinkSource.Provider value={path || undefined}>
        <RecordLedger
          masthead={masthead}
          label="Parts of this effort"
          what="this effort"
          status={loading ? sectionStatus(query) : own_}
          partial={noticeOf(
            ...notices,
            ...(query.isError ? ["Its stages and owed checks could not be read."] : []),
          )}
          columns={recordColumns(
            <JumpLinks
              selection={selection}
              to={[
                { label: "Next", id: next ? "next" : undefined },
                { label: "Owed", count: checks.length, id: (human[0] ?? others[0])?.item.ref },
                { label: "Unchecked", count: unchecked.length, id: unchecked[0]?.id },
                { label: "Delivered", count: delivered.length, id: delivered[0]?.id },
                { label: "Deviations", count: deviations.length, id: deviations[0]?.id },
                { label: "Stories", count: stories.length, id: stories[0]?.id },
                {
                  label: "Decisions",
                  count: decisions.length,
                  id: decisions[0] && decisionId(decisions[0]),
                },
                { label: "Reviews", count: reviews.length, id: reviews[0]?.id },
                { label: "Governed by", count: specs.length, id: specs[0]?.id },
                { label: "The note", id: note[0]?.id },
              ]}
            />,
          )}
          selection={selection}
          leaf={leafOf()}
        >
          {next && [
            <Band key="next-band" title="Next" />,
            <Row
              key="next"
              id="next"
              title={nextTitle}
              mark={
                <span className="aed-icon">
                  <GitPullRequest size={15} strokeWidth={1.75} aria-hidden="true" />
                </span>
              }
            >
              {null}
              {day(state?.entry?.ref.tipDate) || null}
            </Row>,
          ]}
          {human.length > 0 && [
            <Band key="human" title="Only you can close these" count={human.length} />,
            ...human.map(checkRow),
          ]}
          {others.length > 0 && [
            <Band
              key="others"
              title={human.length ? "An agent can close these" : "Still owed"}
              count={others.length}
            />,
            ...others.map(checkRow),
          ]}
          {unchecked.length > 0 && [
            <Band key="unchecked" title="Unchecked on the closure list" count={unchecked.length} />,
            ...unchecked.map((u) => (
              <Row
                key={u.id}
                id={u.id}
                wrap
                title={<InlineText text={u.lead} />}
                mark={<Mark kind="commitment" fill="ring" label="Unchecked" />}
              />
            )),
          ]}
          {read && (delivered.length > 0 || !opened) && (
            <Band
              key="delivered"
              title="Delivered"
              count={delivered.length || undefined}
              note={
                delivered.length
                  ? undefined
                  : "The note does not say, so closing cannot be checked against it."
              }
            />
          )}
          {delivered.map((d) => (
            <Row
              key={d.id}
              id={d.id}
              wrap
              title={<InlineText text={d.lead} />}
              mark={<Mark fill="done" label="Delivered" />}
            />
          ))}
          {deviations.length > 0 && (
            <Band
              key="deviations"
              title="Deviations"
              count={deviations.length}
              note="where it left the plan"
            />
          )}
          {deviations.map((d) => (
            <Row
              key={d.id}
              id={d.id}
              wrap
              title={<InlineText text={d.lead} />}
              mark={<DeviationMark />}
            />
          ))}
          {stories.length > 0 && (
            <Band
              key="stories"
              title="Stories"
              count={stories.length}
              note={shared ? `all ${word[keyOf(stories[0])].toLowerCase()}` : undefined}
            />
          )}
          {stories.map((s) => (
            <Row
              key={s.id}
              id={s.id}
              mark={<StoryMark state={keyOf(s)} />}
              title={s.story ? <StoryName id={s.id} title={s.story.title} /> : s.id}
              {...(s.story
                ? openRecord({
                    path: s.story.path,
                    kind: ctx?.specsById.get(s.story.specId)?.kind,
                    params: { story: s.id },
                  })
                : {})}
            >
              {null}
              {shared ? null : word[keyOf(s)]}
            </Row>
          ))}
          {decisions.length > 0 && (
            <Band key="decisions" title="Decisions" count={decisions.length} />
          )}
          {decisions.map((d) => (
            <Row
              key={decisionId(d)}
              id={decisionId(d)}
              wrap
              title={<InlineText text={d.question || d.title} />}
              mark={<DecisionMark status={d.status} />}
            >
              {d.by?.displayName ?? null}
              {d.decided ? day(d.decided) : null}
            </Row>
          ))}
          {reviews.length > 0 && <Band key="reviews" title="Reviews" count={reviews.length} />}
          {reviews.map((r) => (
            <Row key={r.id} id={r.id} title={r.name} mark={<ReviewIcon />}>
              {null}
              {plural(r.rounds.length, "round")}
            </Row>
          ))}
          {specs.length > 0 && <Band key="specs" title="Governed by" count={specs.length} />}
          {specs.map((s) => {
            const states = specRows
              .get(s.id)
              ?.stories.map((x: { state: { key: string } }) => x.state.key);
            return (
              <Row
                key={s.id}
                id={s.id}
                title={s.title ?? s.id}
                mark={
                  <SpecMark spec={s.known ?? { kind: s.ref?.typeName ?? "Spec", status: "" }} />
                }
                {...openRecord({ path: s.ref?.notePath ?? "" })}
              >
                {states?.length ? <StoryBar states={states} small /> : "No stories"}
                {s.known?.lastUpdated ? day(s.known.lastUpdated) : null}
              </Row>
            );
          })}
          {before && [
            <Band key="before" title="Follows up" />,
            <Row
              key={before.path}
              id={before.path}
              title={before.name}
              mark={<EffortMark position={ctx?.positions.get(before.path)} />}
              {...openRecord({ path: before.path })}
            />,
          ]}
          {read && <Band key="note" title="The note" />}
          {note.map((n) => (
            <Row key={n.id} id={n.id} title={n.title}>
              {null}
              {n.note?.startsWith("By ") ? "Approved" : (n.note ?? null)}
            </Row>
          ))}
          {read && (
            <Row key="log" id="log" title="Execution log">
              Read when opened
            </Row>
          )}
          {materials.length > 0 && (
            <Band key="materials" title="Workspace material" count={materials.length} />
          )}
          {materials.map((m) => (
            <Row
              key={m.ref.notePath}
              id={m.ref.notePath}
              title={m.title ?? m.ref.notePath}
              {...openRecord({ path: m.ref.notePath })}
            />
          ))}
          {!read && (
            <Empty title="This effort could not be found">
              The note may have moved, or the index has not read it yet.
            </Empty>
          )}
        </RecordLedger>
      </LinkSource.Provider>
    </main>
  );
}
