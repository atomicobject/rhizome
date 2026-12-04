// The spec page for all five spec types (SPEC-0143 US4). It reads its own record first, then
// places each story by evidence: authored and derived state side by side, full criteria, the
// efforts and pull requests that delivered it, the spec's decisions and open questions, and where
// the spec sits among all specs. `story` and `decision` params focus one item.
import { useEffect, useMemo } from "react";
import {
  Fact,
  Facts,
  RecordPage,
  Section,
  sectionStatus,
  useGraphQL,
  useMarkReady,
  useViewContext,
  useViewParams,
} from "@rhizome/kit";
import { deliveredWith, ledgerRows, liveEntry, storyState } from "./lib/model.mjs";
import { openEffort, recordDecision, request } from "./lib/requests.mjs";
import { useDelivery, type Context, type Effort } from "./data.tsx";
import { Locator, kindLabel } from "./atlas.tsx";
import { questionsOf } from "./decisions.tsx";
import {
  DecisionItems,
  Fold,
  LinkSource,
  MarkdownBody,
  refArg,
  type DecisionItem,
} from "./record-parts.tsx";
import {
  EffortLink,
  InlineText,
  Notices,
  RecordLink,
  RowRequest,
  StateMark,
  VIEW,
  ViewLink,
  day,
  idInTitle,
  plural,
} from "./parts.tsx";

const SPEC_TYPES = [
  "ProcessSpec",
  "ProductSpec",
  "TechnicalSpec",
  "ExperienceSpec",
  "OperationsSpec",
];
const STORY_TYPES = SPEC_TYPES.filter((t) => t !== "ProcessSpec");

type Criterion = { summary: string; content?: string | null; verification?: string | null };
type StoryRead = {
  id: string;
  title: string;
  summary?: string | null;
  status: string;
  acceptanceCriteria?: { criteria?: Criterion[] | null } | null;
};
type Body = { content?: string | null } | null;
type SpecRead = {
  title: string;
  ref: { notePath: string; typeName?: string | null };
  id?: string;
  summary?: string;
  specStatus?: string;
  lastUpdated?: string | null;
  successor?: { id: string; title?: string; ref?: { notePath: string } } | null;
  goals?: Body;
  nonGoals?: Body;
  requirements?: Body;
  openQuestions?: Body;
  decisions?: { decisions?: DecisionItem[] | null } | null;
  userStories?: { stories?: StoryRead[] | null } | null;
};

// A section can be required in one spec type and optional in another, and GraphQL rejects
// same-named fields of different nullability across fragments, so each type's fields are aliased
// `<Type>_<field>` and `unalias` folds them back.
const SECTIONS: Record<string, string> = {
  goals: "{ content }",
  nonGoals: "{ content }",
  requirements: "{ content }",
  openQuestions: "{ content }",
  decisions:
    "{ decisions { title status decided question why supersedes by { displayName } ref { ref } } }",
  userStories:
    "{ stories { id title summary status acceptanceCriteria { criteria { summary content verification } } } }",
};
const typed = (t: string) =>
  `... on ${t} { ${Object.entries(SECTIONS)
    .filter(([f]) => f !== "userStories" || STORY_TYPES.includes(t))
    .map(([f, sel]) => `${t}_${f}: ${f} ${sel}`)
    .join(" ")} }`;

const SPEC_QUERY = `query AgenticEngineeringSpec($ref: String!) {
  node(ref: $ref) {
    title ref { notePath typeName }
    ... on SpecLike { id summary specStatus lastUpdated successor { id ... on Node { title ref { notePath } } } }
    ${SPEC_TYPES.map(typed).join("\n    ")}
  }
}`;

const bareId = (id: string) => id.replace(/^\^/, "");

function unalias(node: Record<string, unknown> | null): SpecRead | null {
  if (!node) return null;
  const out: Record<string, unknown> = { ...node };
  for (const t of SPEC_TYPES)
    for (const f of Object.keys(SECTIONS))
      if (node[`${t}_${f}`] != null) out[f] = node[`${t}_${f}`];
  // Section items carry their block anchor (`^SPEC-1-US2`); the model keys stories by the bare id.
  const stories = (out.userStories as SpecRead["userStories"])?.stories;
  if (stories) out.userStories = { stories: stories.map((st) => ({ ...st, id: bareId(st.id) })) };
  return out as SpecRead;
}

/** A criterion's whole list item as Markdown: marker dropped, continuation lines dedented, and
 * the `verification::` hint and block anchors (`^id`) left out. The `summary` field is cut short. */
function criterionText(content: string) {
  const [first, ...rest] = content.split("\n");
  const indent = first.match(/^\s*[-*+]\s+/)?.[0].length ?? 0;
  return [first.slice(indent), ...rest.map((l) => l.replace(new RegExp(`^ {0,${indent}}`), ""))]
    .filter((l) => !/^\s*verification::/.test(l))
    .map((l) => l.replace(/\s+\^[\w-]+\s*$/, ""))
    .join("\n");
}

function Story({
  ctx,
  story,
  specPath,
  focused,
  shared,
}: {
  ctx: Context | null;
  story: StoryRead;
  specPath: string;
  focused: boolean;
  /** The stories' efforts are named once above, so the row leaves them out. */
  shared: boolean;
}) {
  const derived = ctx
    ? storyState(
        {
          id: story.id,
          specId: "",
          n: 0,
          title: story.title,
          status: story.status,
          path: specPath,
        },
        ctx,
      )
    : null;
  const efforts = shared || !ctx ? [] : storyEfforts(ctx, story.id);
  const criteria = story.acceptanceCriteria?.criteria ?? [];
  return (
    <article
      id={story.id}
      className={`aed-story${focused ? " aed-hit" : ""}`}
      aria-label={story.title}
    >
      <div className="aed-row-head">
        <h3 className="aed-move-title">{story.title}</h3>
        {!idInTitle(story.id, story.title) && <span className="aed-id">{story.id}</span>}
        <span className="aed-row-end">
          {derived ? <StateMark state={derived.key} label={derived.label} /> : null}
          <span className="aed-authored"> · authored {story.status}</span>
        </span>
      </div>
      {story.summary && <p className="aed-prose">{story.summary}</p>}
      {(efforts.length > 0 || derived?.key === "satisfied") && !shared && (
        <div className="aed-row-meta">
          {/* The efforts carry the evidence; with none, the reason says what was read. */}
          {!efforts.length && derived && <span>{derived.reason}</span>}
          {efforts.map((e) => (
            <EffortFact key={e.path} ctx={ctx!} effort={e} storyId={story.id} />
          ))}
        </div>
      )}
      {criteria.length > 0 && (
        <details className="aed-fold" open={focused}>
          <summary>
            Acceptance criteria <span className="aed-muted">{criteria.length}</span>
          </summary>
          <ol className="aed-criteria">
            {criteria.map((c, i) => (
              <li key={i}>
                {c.content ? (
                  <MarkdownBody source={criterionText(c.content)} />
                ) : (
                  <span className="aed-prose">{c.summary}</span>
                )}
                {c.verification && <span className="aed-sub">Verified by: {c.verification}</span>}
              </li>
            ))}
          </ol>
        </details>
      )}
    </article>
  );
}

/**
 * The efforts behind a story: those that delivered it on the default branch, as Settle and Upkeep
 * cite them, else those carrying it now.
 */
function storyEfforts(ctx: Context, storyId: string) {
  const delivered = ctx.deliveredBy.get(storyId) ?? [];
  return delivered.length ? delivered : (ctx.frozenBy.get(storyId) ?? []);
}

/**
 * An effort behind a story: its title, its pull request, and where it is. An effort that delivered
 * the story cites its delivery pull requests and opens its note; one in flight cites its open one.
 */
function EffortFact({ ctx, effort, storyId }: { ctx: Context; effort: Effort; storyId: string }) {
  const delivered = (ctx.deliveredBy.get(storyId) ?? []).includes(effort);
  const entry = delivered ? null : liveEntry(effort, ctx);
  const pr = entry?.ref.pr
    ? `#${entry.ref.pr.number}`
    : (deliveredWith(effort, ctx).pullRequests[0] ?? null);
  return (
    <span>
      <EffortLink effort={effort} refName={entry?.ref.name} tip={entry?.ref.tip}>
        {effort.name}
      </EffortLink>
      {pr ? ` ${pr}` : ""}
      <span className="aed-faint"> · {ctx.positions.get(effort.path)?.label.toLowerCase()}</span>
    </span>
  );
}

/** The efforts that froze this spec's stories, oldest first, on one compact list. */
function Lineage({ ctx, specId }: { ctx: Context; specId: string }) {
  const row = ledgerRows(ctx).find((r) => r.id === specId);
  if (!row?.efforts.length)
    return (
      <Section title="Efforts that touched it" count={0}>
        <p className="aed-cap">No effort has frozen a story from this spec.</p>
      </Section>
    );
  const dates = row.efforts
    .map((e) => e.date)
    .filter(Boolean)
    .sort();
  return (
    <Section
      title="Efforts that touched it"
      count={row.efforts.length}
      caption={
        dates.length > 1 ? `From ${day(dates[0])} to ${day(dates[dates.length - 1])}.` : undefined
      }
    >
      <LineageRows row={row} ctx={ctx} />
    </Section>
  );
}

function LineageRows({
  ctx,
  row,
}: {
  ctx: Context;
  row: { efforts: { path: string; name: string; date: string | null }[] };
}) {
  return (
    <ol className="aed-rows aed-lineage">
      {row.efforts.map((e) => (
        <li key={e.path} className="aed-row-head">
          <span className="aed-num aed-muted aed-lineage-day">{day(e.date)}</span>
          <RecordLink path={e.path}>{e.name}</RecordLink>
          <span className="aed-faint">{ctx.positions.get(e.path)?.label}</span>
        </li>
      ))}
    </ol>
  );
}

export default function SpecPage() {
  const context = useViewContext();
  const params = useViewParams();
  const ref = context.kind === "node" ? context.ref : null;
  const own = useGraphQL<{ node: Record<string, unknown> | null }>(
    SPEC_QUERY,
    { ref: refArg(ref) },
    { enabled: ref !== null, partial: true },
  );
  const { ctx, notices } = useDelivery({ live: true, history: true });
  const markReady = useMarkReady();
  const spec = useMemo(() => unalias(own.data?.node ?? null), [own.data]);
  useEffect(() => {
    if (own.data) markReady();
  }, [own.data, markReady]);
  const focusStory = typeof params.story === "string" ? params.story : null;
  const focusDecision = typeof params.decision === "string" ? params.decision : null;
  useEffect(() => {
    const id = focusStory ?? (focusDecision ? `decision-${focusDecision}` : null);
    if (spec && id) document.getElementById(id)?.scrollIntoView({ block: "start" });
  }, [spec, focusStory, focusDecision]);
  const path = spec?.ref.notePath ?? ref?.notePath ?? "";
  const stories = spec?.userStories?.stories ?? [];
  const decisions = spec?.decisions?.decisions ?? [];
  const questions = questionsOf(spec?.openQuestions?.content);
  const locator = { id: spec?.id, title: spec?.title, path };
  const retired = spec?.specStatus === "archived" || spec?.specStatus === "superseded";
  // When every story was frozen by the same efforts, they are named once above the stories.
  const frozen = stories.map((s) => (ctx ? storyEfforts(ctx, s.id) : []));
  const sharedEfforts =
    stories.length > 1 &&
    frozen[0].length > 0 &&
    frozen.every((f) => f.map((e) => e.path).join() === frozen[0].map((e) => e.path).join())
      ? frozen[0]
      : null;
  const ready =
    ctx && !retired
      ? stories.filter(
          (s) => storyState({ ...s, specId: spec?.id ?? "", n: 0, path }, ctx).key === "ready",
        )
      : [];
  return (
    <main className="aed-page">
      <LinkSource.Provider value={path || undefined}>
        <RecordPage
          title={spec?.title ?? "Spec"}
          wrapTitle
          status={sectionStatus(own)}
          what="this spec"
          facts={
            spec && (
              <Facts>
                <span className="rz-fact aed-id">{spec.id}</span>
                <span className="rz-fact">
                  {kindLabel(
                    spec.ref.typeName ?? (context.kind === "node" ? context.type : "Spec"),
                  )}{" "}
                  spec, <b>{spec.specStatus}</b>
                </span>
                <Fact value={stories.length}>{stories.length === 1 ? "story" : "stories"}</Fact>
                {spec.lastUpdated && (
                  <span className="rz-fact">
                    Updated <b>{day(spec.lastUpdated)}</b>
                  </span>
                )}
                {spec.successor && (
                  <span className="rz-fact">
                    succeeded by{" "}
                    <RecordLink path={spec.successor.ref?.notePath ?? ""} className="aed-pl">
                      {spec.successor.id}
                    </RecordLink>
                  </span>
                )}
              </Facts>
            )
          }
          actions={
            spec && (
              <>
                <ViewLink view={VIEW.trace} params={{ path }}>
                  Trace
                </ViewLink>
                <RowRequest
                  shown
                  label="Revise this spec"
                  text={request({
                    route: "specify",
                    ask: "Help me revise this spec: ask what should change, then edit stories, criteria, and requirements on a branch.",
                    records: [locator],
                    write: true,
                  })}
                />
              </>
            )
          }
        >
          {() =>
            spec && (
              <div className="aed-record">
                <Notices items={notices} />
                {spec.summary && <p className="aed-outcome">{spec.summary}</p>}
                {ctx && spec.id && <Lineage ctx={ctx} specId={spec.id} />}
                {ctx && spec.id && (
                  <Section title="Where it sits">
                    <Locator ctx={ctx} specId={spec.id} />
                  </Section>
                )}
                {stories.length > 0 && (
                  <Section
                    title="Stories"
                    caption={
                      sharedEfforts && ctx ? (
                        <>
                          All {stories.length}{" "}
                          {stories.every((s) => ctx.deliveredBy.get(s.id)?.length)
                            ? "delivered by"
                            : "frozen into"}{" "}
                          {sharedEfforts.map((e, i) => (
                            <span key={e.path}>
                              {i > 0 && ", "}
                              <EffortFact ctx={ctx} effort={e} storyId={stories[0].id} />
                            </span>
                          ))}
                          .
                        </>
                      ) : undefined
                    }
                    count={stories.length}
                    controls={
                      ready.length > 0 && (
                        <RowRequest
                          shown
                          text={openEffort(
                            ready.map((s) => ({ id: s.id, title: s.title, path })),
                            locator,
                          )}
                          label={
                            ready.length === 1
                              ? "Open an effort for the ready story"
                              : `Open an effort for the ${ready.length} ready`
                          }
                        />
                      )
                    }
                  >
                    <div className="aed-stories">
                      {stories.map((s) => (
                        <Story
                          key={s.id}
                          ctx={ctx}
                          story={s}
                          specPath={path}
                          focused={s.id === focusStory}
                          shared={Boolean(sharedEfforts)}
                        />
                      ))}
                    </div>
                  </Section>
                )}
                {decisions.length > 0 && (
                  <Section title="Decisions" count={decisions.length}>
                    <DecisionItems items={decisions} focus={focusDecision} />
                  </Section>
                )}
                {questions.length > 0 && (
                  <Section
                    title="Open questions"
                    count={questions.length}
                    controls={
                      <RowRequest
                        shown
                        label="Decide the first"
                        text={recordDecision(locator, questions[0])}
                      />
                    }
                  >
                    <ul className="aed-rows">
                      {questions.map((q) => (
                        <li key={q} className="aed-prose">
                          <InlineText text={q} />
                        </li>
                      ))}
                    </ul>
                  </Section>
                )}
                <Fold title="Goals" body={spec.goals?.content} />
                <Fold title="Non-goals" body={spec.nonGoals?.content} />
                <Fold title="Requirements" body={spec.requirements?.content} />
                <details className="aed-fold">
                  <summary>
                    Ask for a change{" "}
                    <span className="aed-muted">requests an agent drafts on a branch</span>
                  </summary>
                  <div className="aed-fold-body aed-acts">
                    <RowRequest
                      shown
                      label="Record a decision"
                      text={recordDecision(locator, null)}
                    />
                    {spec.specStatus !== "superseded" && (
                      <RowRequest
                        shown
                        label="Supersede this spec"
                        text={request({
                          route: "specify",
                          ask: "Draft a successor spec for this one and mark this one superseded once I approve.",
                          records: [locator],
                          write: true,
                        })}
                      />
                    )}
                  </div>
                </details>
                {!stories.length && (
                  <p className="aed-cap">
                    {plural(0, "story", "stories")}; this spec has no user stories section.
                  </p>
                )}
              </div>
            )
          }
        </RecordPage>
      </LinkSource.Provider>
    </main>
  );
}
