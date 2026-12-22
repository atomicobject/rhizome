// The spec page for all five spec types (SPEC-0143 US4), contract first: how far its stories have come,
// each story by the evidence for it, the questions still open, the text of the contract, then its
// decisions and efforts. A spec without stories opens the section that holds text. `story` and
// `decision` params open one part.
import { useEffect, useMemo, type ReactNode } from "react";
import {
  Ask,
  Band,
  Empty,
  Leaf,
  LeafAction,
  Masthead,
  Mark,
  RecordLedger,
  Row,
  sectionStatus,
  useGraphQL,
  useMarkReady,
  usePageNavigation,
  useViewContext,
  useViewHeader,
  useViewParams,
} from "@rhizome/kit";
import { Ban, Check, CornerUpLeft, Target } from "lucide-react";
import { driftGrid, ledgerRows, storyState } from "./lib/model.mjs";
import { cap, groupsOf, itemCount, specAnswer, storyBands } from "./lib/answers.mjs";
import { openEffort, recordDecision, request } from "./lib/requests.mjs";
import { useDelivery, type Effort } from "./data.tsx";
import {
  DecisionLeaf,
  DecisionMark,
  QuestionLeaf,
  questionTitle,
  questionsOf,
} from "./decisions.tsx";
import { SPEC_QUERY, deliveryPr, unalias } from "./evidence.tsx";
import { effortState } from "./inflight.tsx";
import { EffortLeaf, RequestAction, StoryLeaf } from "./leaves.tsx";
import {
  JumpLinks,
  LinkSource,
  TextLeaf,
  recordColumns,
  refArg,
  useOpenPart,
  type JumpTo,
} from "./record-parts.tsx";
import { StoryEfforts, storyDate, useLeave } from "./stories.tsx";
import {
  BandLink,
  BandRequest,
  EffortMark,
  InlineText,
  RecordLink,
  SpecMark,
  StoryBar,
  StoryMark,
  StoryName,
  VIEW,
  day,
  kindLabel,
  plural,
  useOpenEffort,
  useOpenView,
  useLate,
  TitleWait,
  noticeOf,
} from "./parts.tsx";

const text = (value: unknown) => (typeof value === "string" ? value : undefined);
const RETIRED = ["archived", "superseded"];

export default function SpecPage() {
  const context = useViewContext();
  const params = useViewParams();
  const nav = usePageNavigation();
  const view = useOpenView();
  const openTo = useOpenEffort();
  const ref = context.kind === "node" ? context.ref : null;
  const own = useGraphQL<{ node: Record<string, unknown> | null }>(
    SPEC_QUERY,
    { ref: refArg(ref) },
    { enabled: ref !== null, partial: true },
  );
  const { ctx, query, notices, live, whole } = useDelivery({ live: true, history: true });
  const markReady = useMarkReady();
  const spec = useMemo(() => unalias(own.data?.node ?? null), [own.data]);
  useEffect(() => {
    if (own.data && (ctx || query.isError)) markReady();
  }, [own.data, ctx, query.isError, markReady]);

  const path = spec?.ref.notePath ?? ref?.notePath ?? "";
  const kind = spec?.ref.typeName ?? (context.kind === "node" ? context.type : "Spec");
  const id = spec?.id ?? "";
  const status = spec?.specStatus ?? "";
  const locator = { id, title: spec?.title, path };
  const stories = (spec?.userStories?.stories ?? []).map((s) => ({ ...s, path }));
  // Without the portfolio a story's written status is all there is to go by.
  const stateOf = (s: (typeof stories)[number]) =>
    ctx ? storyState({ ...s, specId: id, n: 0 }, ctx).key : s.status || "draft";
  const states = stories.map(stateOf);
  const bands = storyBands(stories, stateOf);
  const decisions = spec?.decisions?.decisions ?? [];
  const questions = questionsOf(spec?.openQuestions?.content).map((q, i) => ({
    id: `question-${i + 1}`,
    q,
  }));
  const goals = spec?.goals?.content;
  const nonGoals = spec?.nonGoals?.content;
  const rules = groupsOf(spec?.requirements?.content, "Requirements").map((g, i) => ({
    ...g,
    id: `requirements-${i + 1}`,
  }));
  const sections = [
    ...(goals || spec?.summary
      ? [
          {
            id: "goals",
            title: goals ? "Goals" : "Summary",
            body: goals,
            count: itemCount(goals),
            icon: <Target size={15} strokeWidth={1.75} />,
          },
        ]
      : []),
    ...(nonGoals
      ? [
          {
            id: "non-goals",
            title: "Non-goals",
            body: nonGoals,
            count: itemCount(nonGoals),
            icon: <Ban size={15} strokeWidth={1.75} />,
          },
        ]
      : []),
  ];
  const row = ctx ? ledgerRows(ctx).find((r) => r.id === id) : undefined;
  const efforts = (row?.efforts ?? [])
    .map((e) => ctx?.effortsByPath.get(e.path))
    .filter((e): e is Effort => Boolean(e))
    .reverse();
  const decisionId = (d: (typeof decisions)[number]) => d.ref.ref;

  const ids = [
    ...bands.flatMap((b) => b.stories.map((s) => s.id)),
    ...questions.map((q) => q.id),
    ...sections.map((s) => s.id),
    ...rules.map((r) => r.id),
    ...decisions.map(decisionId),
    ...efforts.map((e) => e.path),
  ];
  const late = useLate();
  const placed =
    query.isError || Boolean(ctx && (bands[0]?.key === "delivered" || late || !live.read.pending));
  const selection = useOpenPart(
    ids,
    stories.length ? undefined : (sections[0] ?? rules[0])?.id,
    {
      story: text(params.story),
      decision: text(params.decision),
    },
    placed,
  );
  const open = selection.selected;
  const settle = bands.find((b) => b.key === "delivered")?.stories ?? [];
  const leaving = useLeave(
    ctx,
    settle.map((s) => s.id),
    selection,
  );

  // The Drift cell the reader picked this story from, kept so they can go back to that set.
  const [writ, work] = text(params.cell)?.split(":") ?? [];
  const cell = ctx && writ && work ? driftGrid(ctx).cells[writ]?.[work] : undefined;

  useViewHeader({
    actions: spec
      ? [
          {
            id: "trace",
            label: "Trace",
            icon: "network",
            onSelect: () => void view(VIEW.trace, { path }).onOpen(),
          },
          ...(status === "superseded"
            ? []
            : [
                {
                  id: "supersede",
                  label: "Supersede",
                  quiet: true,
                  onSelect: () =>
                    void nav.sendToChat(
                      request({
                        route: "specify",
                        ask: "Draft a successor spec for this one and mark this one superseded once I approve.",
                        records: [locator],
                        write: true,
                      }),
                      { mode: "draft" },
                    ),
                },
              ]),
        ]
      : [],
  });

  const answer = spec
    ? specAnswer({
        states,
        questions: questions.length,
        efforts: whole ? row?.efforts : null,
        status,
        successor: spec.successor?.title ?? spec.successor?.id,
        contract: {
          goals: itemCount(goals),
          rules: rules.reduce((n, r) => n + r.count, 0),
          groups: rules.length,
        },
      })
    : null;
  const landed = efforts
    .map((e) => effortState(ctx!, e).landedAt)
    .filter(Boolean)
    .sort()
    .pop();

  const masthead = (
    <Masthead
      kind={
        <>
          <SpecMark spec={{ kind, status }} /> {kindLabel(kind)} spec <code>{id}</code>
        </>
      }
      title={spec?.title ?? (own.isPending ? <TitleWait /> : "Spec")}
      facts={[
        { label: "Status", value: status && cap(status) },
        { label: "Updated", value: spec?.lastUpdated && day(spec.lastUpdated) },
        {
          label: "Efforts",
          value:
            ctx &&
            (efforts.length
              ? `${efforts.length}${landed ? `, last ${day(landed)}` : ""}`
              : whole && "None yet"),
        },
        {
          label: "Questions",
          value: spec && (questions.length ? `${questions.length} open` : "None open"),
        },
        {
          label: "Replaced by",
          wide: true,
          value: spec?.successor && (
            <RecordLink path={spec.successor.ref?.notePath ?? ""}>
              {spec.successor.title ?? spec.successor.id}
            </RecordLink>
          ),
        },
      ]}
    >
      {answer && (
        <p>
          <b>{answer.verdict}</b> {answer.rest}
        </p>
      )}
      {states.length > 0 && ctx && <StoryBar states={states} legend />}
    </Masthead>
  );

  const revise = (what: string) =>
    request({
      route: "specify",
      ask: `Help me revise ${what} in this spec: ask what should change, then edit it on a branch.`,
      records: [locator],
      write: true,
    });

  const leafOf = (): ReactNode => {
    const story = stories.find((s) => s.id === open);
    if (story && ctx)
      return (
        <StoryLeaf
          ctx={ctx}
          story={story}
          read={story}
          spec={ctx.specsById.get(id)}
          onSpec
          {...leaving}
          back={
            cell?.includes(story.id) && (
              <LeafAction
                icon={<CornerUpLeft />}
                {...view(VIEW.upkeep, { tab: "settle", cell: `${writ}:${work}`, story: story.id })}
              >
                Back to the {cell.length} selected
              </LeafAction>
            )
          }
        />
      );
    const question = questions.find((q) => q.id === open);
    if (question) return <QuestionLeaf question={question.q} spec={locator} onSpec />;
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
    const effort = efforts.find((e) => e.path === open);
    if (effort && ctx) return <EffortLeaf ctx={ctx} effort={effort} />;
    const part = [...sections, ...rules].find((s) => s.id === open);
    if (!part) return null;
    const inRules = rules.some((r) => r.id === part.id);
    return (
      <TextLeaf
        kind={inRules && part.title !== "Requirements" ? "Requirements" : "The contract"}
        aside={part.count ? plural(part.count, inRules ? "rule" : "item") : undefined}
        title={part.title}
        sentence
        lead={part.id === "goals" && spec?.summary && <InlineText text={spec.summary} />}
        body={part.body}
        actions={
          <>
            <RequestAction shortcut="E" text={revise(`the ${part.title} section`)}>
              Revise
            </RequestAction>
            <RequestAction icon={<Check />} shortcut="D" text={recordDecision(locator, null)}>
              Record decision
            </RequestAction>
            <Ask
              text={request({
                route: "status",
                ask: `Explain ${part.title} in this spec: what it asks for and what already meets it.`,
                records: [locator],
              })}
            />
          </>
        }
      />
    );
  };

  const jumps: JumpTo[] = [
    { label: "Stories", count: stories.length, id: bands[0]?.stories[0]?.id },
    { label: "Open questions", count: questions.length, id: questions[0]?.id },
    { label: "The contract", id: sections[0]?.id },
    { label: "Requirements", count: rules.reduce((n, r) => n + r.count, 0), id: rules[0]?.id },
    { label: "Decisions", count: decisions.length, id: decisions[0] && decisionId(decisions[0]) },
    { label: "Efforts", count: efforts.length, id: efforts[0]?.path },
  ].filter((j) => j.id !== undefined);
  const parts = sectionStatus(own);
  const ready = bands.find((b) => b.key === "ready")?.stories ?? [];

  return (
    <main className="aed-page">
      <LinkSource.Provider value={path || undefined}>
        <RecordLedger
          masthead={masthead}
          label="Parts of this spec"
          what="this spec"
          status={
            parts?.status === "ready" && !ctx && !query.isError ? sectionStatus(query) : parts
          }
          partial={noticeOf(
            ...notices,
            ...(query.isError
              ? ["Efforts could not be read, so stories show only their written status."]
              : []),
          )}
          columns={recordColumns(<JumpLinks to={jumps} selection={selection} />)}
          selection={selection}
          leaf={leafOf()}
        >
          {bands.flatMap((b) => [
            <Band
              key={b.key}
              title={!ctx && b.key === "ready" ? "Ready" : b.title}
              count={b.stories.length}
            >
              {null}
              {b.key === "delivered" && b.stories.length > 1 ? (
                <BandLink view={VIEW.upkeep} params={{ tab: "settle", spec: id }}>
                  Review all
                </BandLink>
              ) : b.key === "ready" && !RETIRED.includes(status) ? (
                <BandRequest
                  text={openEffort(
                    ready.map((s) => ({ id: s.id, title: s.title, path })),
                    locator,
                  )}
                >
                  Open an effort
                </BandRequest>
              ) : null}
            </Band>,
            ...b.stories.map((s) => (
              <Row
                key={s.id}
                id={s.id}
                mark={<StoryMark state={b.key} />}
                title={<StoryName id={s.id} title={s.title} />}
              >
                {ctx && storyDate(ctx, s.id) && <StoryEfforts ctx={ctx} id={s.id} />}
                {ctx && (day(storyDate(ctx, s.id)) || null)}
              </Row>
            )),
          ])}
          {questions.length > 0 && (
            <Band key="questions" title="Open questions" count={questions.length} />
          )}
          {questions.map(({ id: at, q }) => (
            <Row
              key={at}
              id={at}
              wrap
              title={<InlineText text={questionTitle(q)} />}
              mark={<Mark kind="decision" fill="ring" label="Open question" />}
            />
          ))}
          {sections.length > 0 && <Band key="contract" title="The contract" />}
          {sections.map((s) => (
            <Row
              key={s.id}
              id={s.id}
              title={s.title}
              mark={
                <span className="aed-icon" aria-hidden="true">
                  {s.icon}
                </span>
              }
            >
              {null}
              {s.count || null}
            </Row>
          ))}
          {rules.length > 0 && (
            <Band
              key="requirements"
              title="Requirements"
              count={rules.reduce((n, r) => n + r.count, 0) || undefined}
            />
          )}
          {rules.map((r) => (
            <Row key={r.id} id={r.id} title={<InlineText text={r.title} />}>
              {null}
              {r.count || null}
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
          {efforts.length > 0 && <Band key="efforts" title="Efforts" count={efforts.length} />}
          {ctx &&
            efforts.map((e) => {
              const { entry, position, checks, landedAt } = effortState(ctx, e);
              const pr = entry?.ref.pr ? `#${entry.ref.pr.number}` : deliveryPr(e, ctx);
              return (
                <Row
                  key={e.path}
                  id={e.path}
                  title={e.name}
                  mark={<EffortMark position={position} />}
                  {...openTo({ effort: e, refName: entry?.ref.name, tip: entry?.ref.tip })}
                >
                  {[pr, checks.length && `${plural(checks.length, "check")} owed`]
                    .filter(Boolean)
                    .join(", ") || null}
                  {day(landedAt ?? entry?.ref.tipDate) || null}
                </Row>
              );
            })}
          {!ids.length && (
            <Empty title={spec ? "This spec has no contract yet" : "This spec could not be found"}>
              {spec
                ? "Its goals, stories and requirements show here as they are written."
                : "The note may have moved, or the index has not read it yet."}
            </Empty>
          )}
        </RecordLedger>
      </LinkSource.Provider>
    </main>
  );
}
