// The spec page for all five spec types (SPEC-0143 US4). It reads its own record first, then
// places each story by evidence: authored and derived state side by side, full criteria, the
// efforts and pull requests that delivered it, the spec's decisions and open questions, and where
// the spec sits among all specs. `story` and `decision` params focus one item.
import { useEffect, useMemo, useState } from "react";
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
import {
  deliveredWith,
  driftGrid,
  ledgerRows,
  liveEntry,
  sharedStoryEfforts,
  storyEfforts,
  storyState,
} from "./lib/model.mjs";
import { openEffort, recordDecision, request, settleStories } from "./lib/requests.mjs";
import { useDelivery, type Context, type Effort } from "./data.tsx";
import { Locator, kindLabel } from "./atlas.tsx";
import {
  SPEC_QUERY,
  Unreadable,
  criterionText,
  unalias,
  useStoryEvidence,
  type Evidence,
  type StoryRead,
} from "./evidence.tsx";
import { questionsOf } from "./decisions.tsx";
import { StoryGuide } from "./guide.tsx";
import { DecisionItems, Fold, LinkSource, MarkdownBody, refArg } from "./record-parts.tsx";
import {
  EffortLink,
  InlineText,
  Notices,
  RecordLink,
  RowRequest,
  StateMark,
  VIEW,
  ViewLink,
  WritePreview,
  day,
  idInTitle,
  plural,
} from "./parts.tsx";

/** The effort reports beside a story's criteria: partial delivery and exceptions, as authored. */
function EffortReports({ evidence, ctx }: { evidence: Evidence; ctx: Context }) {
  if (evidence.pending) return <p className="aed-cap">Reading what the efforts report…</p>;
  return (
    <>
      {evidence.reports.map((r) => {
        const said = r.delivered.length + r.deviations.length;
        return (
          <section key={r.effort.path} className="aed-evidence" aria-label={r.effort.name}>
            <h4 className="aed-row-head">
              <RecordLink path={r.effort.path}>{r.effort.name}</RecordLink>
              <span className="aed-id">{r.effort.id}</span>
              <span className="aed-row-end aed-faint">
                {ctx.positions.get(r.effort.path)?.label.toLowerCase()}
              </span>
            </h4>
            {r.unavailable && <Unreadable evidence={evidence} />}
            {!said && !r.unavailable && (
              <p className="aed-cap">
                Its Actual Delivered and Deviations do not name this story; landing complete is the
                only evidence.
              </p>
            )}
            {r.delivered.length > 0 && (
              <div className="aed-evidence-part">
                <p className="aed-evidence-head">
                  {r.partial ? (
                    <span className="aed-tag">Partial delivery</span>
                  ) : (
                    <span className="aed-tag aed-tag-faint">Delivered</span>
                  )}{" "}
                  <span className="aed-muted">from Actual Delivered</span>
                </p>
                {r.delivered.map((text) => (
                  <MarkdownBody key={text} source={text} from={r.effort.path} />
                ))}
              </div>
            )}
            {r.deviations.length > 0 && (
              <div className="aed-evidence-part">
                <p className="aed-evidence-head">
                  <span className="aed-tag">{plural(r.deviations.length, "exception")}</span>{" "}
                  <span className="aed-muted">from Deviations</span>
                </p>
                <ul className="aed-rows">
                  {r.deviations.map((text) => (
                    <li key={text}>
                      <MarkdownBody source={text} from={r.effort.path} />
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </section>
        );
      })}
    </>
  );
}

/**
 * The decision on a story delivered but not settled. A person reads the criteria and the effort
 * reports, then leaves it as authored (no edit) or previews marking it satisfied; nothing is written
 * from the page. `cell` is the Drift selection the reader came from, kept so they can go back to it.
 */
function StoryDecision({
  ctx,
  story,
  specPath,
  evidence,
  cell,
}: {
  ctx: Context;
  story: StoryRead;
  specPath: string;
  evidence: Evidence;
  cell: string | null;
}) {
  const [left, setLeft] = useState(false);
  const exceptions = evidence.reports.reduce((n, r) => n + r.deviations.length, 0);
  const partial = evidence.reports.some((r) => r.partial);
  const unavailable = evidence.reports.some((r) => r.unavailable);
  const [row, col] = cell?.split(":") ?? [];
  const selected = row && col ? driftGrid(ctx).cells[row]?.[col] : undefined;
  return (
    <div className="aed-decide">
      <p className="aed-cap">
        {partial || exceptions
          ? `The effort reports ${[partial && "a partial delivery", exceptions && plural(exceptions, "exception")].filter(Boolean).join(" and ")}. Check whether later work covered ${exceptions === 1 ? "it" : "them"}; if the evidence is incomplete, leave it ${story.status}.`
          : unavailable
            ? `The effort report could not be read, so its exceptions are unknown. Check the criteria before marking it satisfied.`
            : `Its effort landed complete. Check the criteria before marking it satisfied.`}
      </p>
      <div className="aed-acts">
        <button
          type="button"
          className="aed-row-req aed-row-req-on"
          aria-pressed={left}
          onClick={() => setLeft(true)}
        >
          Leave {story.status}
        </button>
        <WritePreview
          action="settle"
          input={{ stories: [story.id] }}
          route="settle"
          label="Preview marking it satisfied"
          fallback={settleStories(
            [{ id: story.id, title: story.title, path: specPath }],
            story.id,
            evidence.reports
              .flatMap((r) => [...r.delivered, ...r.deviations.map((d) => `Deviation: ${d}`)])
              .join(" ") || undefined,
          )}
        />
        {selected && (
          <ViewLink view={VIEW.upkeep} params={{ tab: "settle", cell: cell ?? "" }}>
            Back to the {selected.length} selected
          </ViewLink>
        )}
      </div>
      {left && (
        <p className="aed-cap" role="status">
          Left {story.status}. Nothing was written.
        </p>
      )}
    </div>
  );
}

function Story({
  ctx,
  story,
  specPath,
  focused,
  shared,
  cell,
}: {
  ctx: Context | null;
  story: StoryRead;
  specPath: string;
  focused: boolean;
  /** The stories' efforts are named once above, so the row leaves them out. */
  shared: boolean;
  cell: string | null;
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
  const evidence = useStoryEvidence(ctx?.deliveredBy.get(story.id) ?? [], story.id);
  const reported = evidence.reports.some((r) => r.partial || r.deviations.length);
  const exceptions = evidence.reports.reduce((n, r) => n + r.deviations.length, 0);
  const deciding = derived?.key === "delivered";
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
      {(criteria.length > 0 || evidence.reports.length > 0) && (
        <details className="aed-fold" open={focused || (deciding && reported)}>
          <summary>
            Acceptance criteria <span className="aed-muted">{criteria.length}</span>
            {reported && (
              <span className="aed-muted">
                {" "}
                · effort reports{" "}
                {[
                  evidence.reports.some((r) => r.partial) && "partial delivery",
                  exceptions && plural(exceptions, "exception"),
                ]
                  .filter(Boolean)
                  .join(", ")}
              </span>
            )}
          </summary>
          <div className={evidence.reports.length || deciding ? "aed-two" : undefined}>
            <div>
              {criteria.length > 0 ? (
                <ol className="aed-criteria">
                  {criteria.map((c, i) => (
                    <li key={i}>
                      {c.content ? (
                        <MarkdownBody source={criterionText(c.content)} />
                      ) : (
                        <span className="aed-prose">{c.summary}</span>
                      )}
                      {c.verification && (
                        <span className="aed-sub">Verified by: {c.verification}</span>
                      )}
                    </li>
                  ))}
                </ol>
              ) : (
                <p className="aed-cap">This story lists no acceptance criteria.</p>
              )}
              {deciding && ctx && (
                <StoryDecision
                  ctx={ctx}
                  story={story}
                  specPath={specPath}
                  evidence={evidence}
                  cell={cell}
                />
              )}
            </div>
            {(evidence.reports.length > 0 || (ctx?.deliveredBy.get(story.id)?.length ?? 0) > 0) &&
              ctx && (
                <aside aria-label="What the effort reports">
                  <h4 className="aed-evidence-title">What the effort reports</h4>
                  <EffortReports evidence={evidence} ctx={ctx} />
                </aside>
              )}
          </div>
        </details>
      )}
    </article>
  );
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
      {row.efforts.map((e) => {
        const effort = ctx.effortsByPath.get(e.path);
        const entry = effort ? liveEntry(effort, ctx) : null;
        return (
          <li key={e.path} className="aed-row-head">
            <span className="aed-num aed-muted aed-lineage-day">{day(e.date)}</span>
            <EffortLink effort={effort ?? e} refName={entry?.ref.name} tip={entry?.ref.tip}>
              {e.name}
            </EffortLink>
            <span className="aed-faint">{ctx.positions.get(e.path)?.label}</span>
          </li>
        );
      })}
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
  const cell = typeof params.cell === "string" ? params.cell : null;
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
  // When every story has the same efforts and delivery evidence, they are named once above the stories.
  const sharedEfforts = ctx
    ? sharedStoryEfforts(
        ctx,
        stories.map((s) => s.id),
      )
    : null;
  const ready =
    ctx && !retired
      ? stories.filter(
          (s) => storyState({ ...s, specId: spec?.id ?? "", n: 0, path }, ctx).key === "ready",
        )
      : [];
  // A story a completed effort included that is still draft or ready opens as its review: criteria
  // beside the effort's report. Open spec clears the story and shows the whole contract.
  const guided = ctx && focusStory ? stories.find((s) => s.id === focusStory) : undefined;
  if (
    ctx &&
    guided &&
    storyState({ ...guided, specId: spec?.id ?? "", n: 0, path }, ctx).key === "delivered"
  )
    return (
      <main className="aed-page">
        <LinkSource.Provider value={path || undefined}>
          <Notices items={notices} />
          <StoryGuide ctx={ctx} story={guided} specPath={path} stories={stories} cell={cell} />
        </LinkSource.Provider>
      </main>
    );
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
                          cell={cell}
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
