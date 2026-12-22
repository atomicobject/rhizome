// The open record beside every Delivery list: a story with its criteria beside what the efforts wrote,
// an effort with its stages, a spec with its stories, a check only a person can close, and a decision.
import type { ReactNode } from "react";
import {
  Ask,
  Flag,
  Leaf,
  LeafAction,
  LeafItem,
  Mark,
  Section,
  sectionStatus,
  type SectionStatus,
} from "@rhizome/kit";
import { ArrowUpRight, CornerUpLeft, MessageSquarePlus, Network, Undo2 } from "lucide-react";
import {
  criteriaEvidence,
  criterionVerdict,
  deliveredWith,
  humanOnly,
  isDecision,
  leadOf,
  ledgerRows,
  liveEntry,
  owedChecks,
  personMatches,
  storyEfforts,
  storyState,
} from "./lib/model.mjs";
import {
  ago,
  cap,
  inline,
  opening,
  reportItems,
  specAnswer,
  stageSummary,
  stages,
  storyBands,
} from "./lib/answers.mjs";
import {
  openEffort,
  owedCheck,
  recordDecision,
  request,
  reviewStory,
  settleStories,
} from "./lib/requests.mjs";
import type { Context, Effort, Spec, SpecRow, User } from "./data.tsx";
import {
  criterionText,
  deliveryPr,
  deliveryPrUrl,
  reported,
  useOpenRecordRead,
  useSpecStory,
  useStoryEvidence,
  type Criterion,
  type StoryRead,
} from "./evidence.tsx";
import { changeAction, effortLocator, effortState } from "./inflight.tsx";
import { MarkdownBody } from "./record-parts.tsx";
import {
  CheckMark,
  EffortLink,
  EffortMark,
  InlineText,
  RecordLink,
  SpecMark,
  StageTrack,
  StoryBar,
  StoryMark,
  VIEW,
  ViewLink,
  WriteAction,
  checkKind,
  day,
  kindLabel,
  plural,
  shortId,
  storyTitle,
  useDraft,
  useOpenEffort,
  useOpenRecord,
  useOpenView,
} from "./parts.tsx";

export type OwedRow = ReturnType<typeof owedChecks>[number];

/** Assigned to the reader by name; an unassigned check needs a person but is nobody's yet. */
export const assignedTo = (row: OwedRow, user: User | null) =>
  Boolean(user && row.item.assignee) && personMatches(row.item.assignee, user!.path);

const trimEnd = (s: string) => s.replace(/[.\s]+$/, "");

/** A request that names its verb, drafted in Rhizome chat, or copied where there is no chat. */
export function RequestAction({
  text,
  shortcut,
  icon = <MessageSquarePlus />,
  children,
}: {
  text: string;
  shortcut?: string;
  icon?: ReactNode;
  children: ReactNode;
}) {
  const { run, said } = useDraft(text);
  return (
    <LeafAction icon={icon} shortcut={shortcut} onClick={run}>
      <span aria-live="polite">{said ?? children}</span>
    </LeafAction>
  );
}

// ---- Efforts named in a leaf ----

/** An effort in a leaf's list: its mark, its name, its pull request and when it landed. */
export function EffortItem({
  ctx,
  effort,
  detail,
}: {
  ctx: Context;
  effort: Effort;
  detail?: ReactNode;
}) {
  const { entry, position, landedAt } = effortState(ctx, effort);
  const url = entry?.ref.pr?.url ?? deliveryPrUrl(effort, ctx);
  const pr = entry?.ref.pr ? `#${entry.ref.pr.number}` : deliveryPr(effort, ctx);
  const date = day(landedAt ?? entry?.ref.tipDate);
  return (
    <LeafItem
      mark={<EffortMark position={position} />}
      detail={detail}
      note={
        (pr || date) && (
          <>
            {pr &&
              (url ? (
                <a href={url} target="_blank" rel="noreferrer">
                  {pr}
                </a>
              ) : (
                pr
              ))}
            {pr && date && ", "}
            {date}
          </>
        )
      }
    >
      <EffortLink effort={effort} refName={entry?.ref.name} tip={entry?.ref.tip}>
        {effort.name}
      </EffortLink>
    </LeafItem>
  );
}

// ---- A story ----

type Placed = { exceptions: string[]; reported: string[] };

/**
 * One acceptance criterion with what the efforts wrote beside it, worded no stronger than the text. A
 * report that was not read is unknown, never "not mentioned".
 */
function CriterionItem({
  criterion,
  placed,
  known,
}: {
  criterion: Criterion;
  placed: Placed | null;
  /** False when a report could not be read, and null while it is read or where no effort has reported. */
  known: boolean | null;
}) {
  const verdict = known && placed ? criterionVerdict(placed) : null;
  const exception = placed?.exceptions[0];
  const wrote = exception
    ? [leadOf(exception).lead, leadOf(exception).rest].filter(Boolean).map(trimEnd).join(". ") + "."
    : placed?.reported[0]
      ? `${cap(placed.reported[0])}.`
      : null;
  const word = verdict === "Partial" ? "In part" : verdict;
  return (
    <LeafItem
      mark={
        <Mark
          fill={known === false ? "dashed" : exception ? "ring" : verdict ? "half" : "ring"}
          color={exception ? "var(--warning-ink)" : undefined}
          label={
            known === false
              ? "Report not read"
              : (word ?? (known === null ? "No report read yet" : "Not mentioned in the report"))
          }
        />
      }
      note={
        exception ? (
          <Flag tone="warning" label="the effort records an exception">
            {word}
          </Flag>
        ) : (
          (word ?? (known === null ? null : known ? "Not mentioned" : "Not read"))
        )
      }
      detail={
        (wrote || criterion.verification) && (
          <>
            {wrote && (
              <p className="aed-said">
                <InlineText text={wrote} />
              </p>
            )}
            {criterion.verification && <p>How to check: {criterion.verification}</p>}
          </>
        )
      }
    >
      {criterion.content ? (
        <MarkdownBody source={criterionText(criterion.content)} />
      ) : (
        <InlineText text={criterion.summary} />
      )}
    </LeafItem>
  );
}

export type OpenStory = { id: string; title: string; status: string; path: string };

/** What the efforts that landed a story say about it, in a sentence or two. */
function toSettle(story: OpenStory, evidence: ReturnType<typeof useStoryEvidence>, landed: number) {
  const { exceptions, partial, unavailable } = reported(evidence);
  const by = landed === 1 ? "One effort" : `${opening(landed)} efforts`;
  const head = `The note still says ${story.status || "draft"}. ${by} landed it`;
  if (evidence.pending) return `${head}; reading what ${landed === 1 ? "it" : "they"} reported.`;
  if (unavailable)
    return `${head}, but the report could not be read, so nothing is known about what it left open.`;
  if (exceptions.length)
    return `${head} and recorded ${inline(exceptions.length)} ${exceptions.length === 1 ? "exception" : "exceptions"}. Check whether later work covered ${exceptions.length === 1 ? "it" : "them"} before you mark the story satisfied.`;
  if (partial) return `${head} in part. Check what is missing before you mark it satisfied.`;
  if (evidence.reports.some((r) => r.delivered.length))
    return `${head} and reported no exceptions. Check each criterion before you mark it satisfied.`;
  return `${head}, but the report does not name this story. Check each criterion before you mark it satisfied.`;
}

/**
 * A story: what it asks for, what is left to settle, the efforts behind it, and each acceptance
 * criterion beside what those efforts wrote. Nothing is written from here: settling is previewed, and
 * leaving it as it is makes no edit.
 */
export function StoryLeaf({
  ctx,
  story,
  read,
  status,
  spec,
  onSpec,
  params,
  leave,
  note,
  back,
}: {
  ctx: Context;
  story: OpenStory;
  /** The story as its spec holds it, with its criteria; the list knows only its title and status. */
  read: StoryRead | null | undefined;
  /** The spec's read, when the leaf waits for it. */
  status?: SectionStatus;
  spec: Spec | undefined;
  /** On the spec's own page, which already names the spec. */
  onSpec?: boolean;
  /** More scope to carry to the spec's page, such as the Drift cell the story was picked from. */
  params?: Record<string, string>;
  /** Keeps the story as written and moves on; its label says to what. */
  leave?: { label: string; run: () => void };
  /** Said once under the title, such as "Left US3 as it was". */
  note?: ReactNode;
  back?: ReactNode;
}) {
  const openRecord = useOpenRecord();
  const openTo = useOpenEffort();
  const state = storyState({ ...story, specId: spec?.id ?? "", n: 0 }, ctx);
  const landed = ctx.deliveredBy.get(story.id) ?? [];
  const efforts = storyEfforts(ctx, story.id);
  const evidence = useStoryEvidence(landed, story.id);
  const { exceptions } = reported(evidence);
  const criteria = read?.acceptanceCriteria?.criteria ?? [];
  const placed = criteriaEvidence(
    criteria.map((c) => (c.content ? criterionText(c.content, true) : c.summary)),
    {
      delivered: evidence.reports.flatMap((r) => r.delivered),
      deviations: exceptions.map((x) => x.text),
    },
    story.id,
  );
  const known =
    !landed.length || evidence.pending ? null : !evidence.reports.some((r) => r.unavailable);
  const at = { id: story.id, title: storyTitle(story.title), path: story.path };
  const settling = state.key === "delivered";
  const first = efforts[0];
  const entry = first ? liveEntry(first, ctx) : null;
  const evidenceText = exceptions.map((x) => `Deviation: ${leadOf(x.text).lead}`).join(" ");
  const specLocator = spec ? { id: spec.id, title: spec.title, path: spec.path } : null;
  return (
    <Leaf
      kind={
        <>
          <StoryMark state={state.key} /> Story <code>{onSpec ? shortId(story.id) : story.id}</code>
        </>
      }
      aside={state.label === "Ready" ? "Ready, no effort yet" : state.label}
      title={<InlineText text={storyTitle(story.title)} />}
      sentence
      lead={read?.summary && <InlineText text={read.summary} />}
      status={status}
      what="the story"
      partial={
        evidence.reports.some((r) => r.unavailable)
          ? "An effort's report could not be read."
          : undefined
      }
      onRetry={evidence.retry}
      facts={[
        { label: "To settle", value: settling && toSettle(story, evidence, landed.length) },
        { label: "Left as it is", value: note },
        {
          label: "Spec",
          value: !onSpec && spec && (
            <RecordLink path={spec.path} kind={spec.kind} params={{ story: story.id }}>
              {spec.title}
            </RecordLink>
          ),
        },
        {
          label: landed.length ? "Landed by" : state.key === "satisfied" ? "Delivered by" : "In",
          value: efforts.length > 0 && (
            <ul>
              {efforts.map((e) => (
                <EffortItem key={e.path} ctx={ctx} effort={e} />
              ))}
            </ul>
          ),
        },
      ]}
      actions={
        <>
          {settling && (
            <WriteAction
              shortcut="S"
              action="settle"
              input={{ stories: [story.id] }}
              route="settle"
              label={`Preview settling ${shortId(story.id)}`}
              fallback={settleStories([at], story.id, evidenceText || undefined)}
            >
              Preview settling
            </WriteAction>
          )}
          {settling && leave && (
            <LeafAction icon={<Undo2 />} shortcut="L" onClick={leave.run}>
              {leave.label}
            </LeafAction>
          )}
          {!onSpec && !leave && spec && (
            <LeafAction
              icon={<ArrowUpRight />}
              shortcut="Enter"
              {...openRecord({
                path: spec.path,
                kind: spec.kind,
                params: { ...params, story: story.id },
              })}
            >
              Open
            </LeafAction>
          )}
          {onSpec && first && !settling && (
            <LeafAction
              icon={<ArrowUpRight />}
              shortcut="Enter"
              {...openTo({ effort: first, refName: entry?.ref.name, tip: entry?.ref.tip })}
            >
              Open effort
            </LeafAction>
          )}
          {back}
          {state.key === "ready" ? (
            <Ask label="Open an effort" text={openEffort([at], specLocator)} />
          ) : (
            <Ask
              text={
                settling
                  ? reviewStory(
                      at,
                      landed.map((e) => effortLocator(e)),
                      evidenceText || undefined,
                    )
                  : request({
                      route: state.key === "draft" ? "specify" : "status",
                      ask:
                        state.key === "draft"
                          ? "Help me finish this draft story: ask what it should let someone do, then write its acceptance criteria."
                          : "Tell me where this story stands and what is left on it.",
                      records: [at, ...efforts.map((e) => effortLocator(e))],
                      write: state.key === "draft",
                    })
              }
            />
          )}
        </>
      }
    >
      {placed.loose.length > 0 && (
        <Section title="Recorded against it" count={placed.loose.length}>
          <ul>
            {placed.loose.map((text) => {
              const { lead, rest } = leadOf(text);
              return (
                <LeafItem
                  key={text}
                  mark={<Mark fill="ring" color="var(--warning-ink)" label="Exception" />}
                  detail={rest && <InlineText text={rest} />}
                >
                  <InlineText text={trimEnd(lead)} />
                </LeafItem>
              );
            })}
          </ul>
        </Section>
      )}
      {read && (
        <Section title="Acceptance criteria" count={criteria.length || undefined}>
          {criteria.length ? (
            <ul className="aed-criteria">
              {criteria.map((c, i) => (
                <CriterionItem
                  key={i}
                  criterion={c}
                  placed={placed.criteria[i] ?? null}
                  known={known}
                />
              ))}
            </ul>
          ) : (
            <p className="aed-quiet">This story lists no acceptance criteria.</p>
          )}
        </Section>
      )}
    </Leaf>
  );
}

/** A story opened from a list, which reads the story's criteria from its spec. */
export function ListedStory({
  ctx,
  id,
  ...rest
}: { ctx: Context; id: string } & Pick<
  Parameters<typeof StoryLeaf>[0],
  "params" | "leave" | "note" | "back"
>) {
  const story = ctx.storiesById.get(id);
  const spec = ctx.specsById.get(story?.specId ?? "");
  const { read, story: found } = useSpecStory(spec?.path, id);
  if (!story) return null;
  return (
    <StoryLeaf
      ctx={ctx}
      story={story}
      read={found}
      spec={spec}
      status={found ? undefined : sectionStatus(read)}
      {...rest}
    />
  );
}

// ---- An effort ----

/** An effort in a list: its answer, its stages, what is on you, and what it delivered. */
export function EffortLeaf({
  ctx,
  effort,
  user,
  finding,
  missing,
}: {
  ctx: Context;
  effort: Effort;
  user?: User | null;
  /** What a landed effort's own record leaves out, in a few words. */
  missing?: string;
  /** What Upkeep found missing in its record, with the request for it and for every record like it. */
  finding?: { reason: ReactNode; one: string; all?: { count: number; text: string } };
}) {
  const state = effortState(ctx, effort);
  const openTo = useOpenEffort();
  const view = useOpenView();
  const { read, summary, delivered, deviations } = useOpenRecordRead(
    effort.onDefault ? effort.path : null,
  );
  const { entry, position, checks, answer } = state;
  const list = stages(state.gates);
  const summed = stageSummary(list);
  const at = effortLocator(effort, entry?.ref.name);
  const ask = changeAction(ctx, effort, position, at);
  const moving = ["in-review", "on-branch", "landed-open"].includes(position.key);
  const specs = effort.governingSpecs
    .map((id) => ctx.specsById.get(id))
    .filter((s) => s !== undefined);
  const items = reportItems(delivered);
  const left = reportItems(deviations);
  const pr = entry?.ref.pr;
  return (
    <Leaf
      kind={
        <>
          <EffortMark position={position} /> Effort <code>{effort.id}</code>
        </>
      }
      aside={
        effort.closedAt
          ? `Closed ${day(effort.closedAt)}`
          : effort.createdAt
            ? `Opened ${day(effort.createdAt)}`
            : undefined
      }
      title={effort.name}
      lead={
        ctx.lastRead ? (
          <p className="aed-quiet">Reading its branch and pull request…</p>
        ) : (
          <>
            <p>
              <b>{answer.verdict}</b> {answer.rest}
            </p>
            <div className="aed-lead-figure">
              <StageTrack gates={state.gates} />
              <p>
                {summed.text}
                {summed.next && (
                  <>
                    <span aria-hidden="true"> / </span>
                    <b>Next: {summed.next}</b>
                  </>
                )}
              </p>
            </div>
          </>
        )
      }
      partial={read.isError ? "What this effort delivered could not be read." : undefined}
      onRetry={() => void read.refetch()}
      facts={[
        { label: "To fix", value: finding?.reason },
        { label: "About", value: summary && <InlineText text={summary} /> },
        { label: "Not recorded", value: missing },
        { label: "Owner", value: effort.owner?.name },
        {
          label: "Pull request",
          value: pr && (
            <a href={pr.url} target="_blank" rel="noreferrer">
              #{pr.number}
            </a>
          ),
        },
        { label: "Branch", value: entry && <code>{entry.ref.name}</code> },
        {
          label: "Governed by",
          value: specs.length > 0 && (
            <ul>
              {specs.map((s) => (
                <LeafItem key={s.id} note={s.id}>
                  <RecordLink path={s.path}>{s.title}</RecordLink>
                </LeafItem>
              ))}
            </ul>
          ),
        },
      ]}
      actions={
        <>
          <LeafAction
            icon={<ArrowUpRight />}
            shortcut="Enter"
            {...openTo({ effort, refName: entry?.ref.name, tip: entry?.ref.tip })}
          >
            Open
          </LeafAction>
          {!finding && (
            <LeafAction
              icon={<Network />}
              shortcut="T"
              {...view(VIEW.trace, { path: effort.path })}
            >
              Trace
            </LeafAction>
          )}
          {finding?.all && (
            <RequestAction shortcut="G" text={finding.all.text}>
              Fix all {finding.all.count}
            </RequestAction>
          )}
          {finding ? (
            <Ask label="Fix this one" text={finding.one} />
          ) : ctx.lastRead ? null : moving ? (
            <Ask label={ask.label} text={ask.text} />
          ) : (
            <Ask
              text={request({
                route: "status",
                ask: "Tell me what this effort delivered and what is still owed on it.",
                records: [at],
              })}
            />
          )}
        </>
      }
    >
      {checks.length > 0 && (
        <Section title="Still owed" count={checks.length}>
          <ul>
            {checks.map((c) => (
              <LeafItem
                key={c.item.ref}
                mark={<CheckMark kind={c.kind} yours={assignedTo(c, user ?? null)} />}
              >
                <InlineText text={c.text} />
              </LeafItem>
            ))}
          </ul>
        </Section>
      )}
      <Report title="Delivered" items={items} />
      <Report title="Deviations" items={left} deviation />
      {state.settle.length > 0 && (
        <Section title="Stories to settle" count={state.settle.length}>
          <ul>
            {state.settle.map((s) => (
              <LeafItem key={s.id} mark={<StoryMark state="delivered" />} note={shortId(s.id)}>
                <InlineText text={storyTitle(s.title)} />
              </LeafItem>
            ))}
          </ul>
        </Section>
      )}
    </Leaf>
  );
}

/** Where an effort left its plan: a deviation is a fact, so its mark is the sign, not a warning. */
export const DeviationMark = () => (
  <span className="aed-icon" title="Left the plan">
    <svg viewBox="0 0 16 16" width="15" height="15" aria-hidden="true">
      <path d="M8 3v7M4.5 6.5h7M4.5 13h7" fill="none" stroke="currentColor" strokeWidth="1.5" />
    </svg>
    <span className="sr-only">Deviation</span>
  </span>
);

function Report({
  title,
  items,
  deviation,
}: {
  title: string;
  items: ReturnType<typeof reportItems>;
  deviation?: boolean;
}) {
  if (!items.length) return null;
  return (
    <Section title={title} count={items.length}>
      <ul>
        {items.map((item, i) => (
          <LeafItem
            key={i}
            mark={deviation ? <DeviationMark /> : <Mark fill="done" label="Delivered" />}
          >
            <InlineText text={item.lead} />
          </LeafItem>
        ))}
      </ul>
    </Section>
  );
}

// ---- A spec ----

const MARKED: Record<string, string> = {
  delivered: "To settle",
  "in-flight": "In flight",
  ready: "No effort yet",
  draft: "Drafts",
};

/** A spec in a list: how far its stories have come, what waits for you, and its efforts. */
export function SpecLeaf({ ctx, spec }: { ctx: Context; spec: Spec }) {
  const openRecord = useOpenRecord();
  const view = useOpenView();
  const { read, summary } = useOpenRecordRead(spec.path);
  const row = (ledgerRows(ctx) as SpecRow[]).find((r) => r.id === spec.id);
  const stories = row?.stories ?? [];
  const states = stories.map((s) => s.state.key);
  const answer = specAnswer({ states, efforts: row?.efforts, status: spec.status });
  const bands = storyBands(stories, (s) => s.state.key).filter((b) => b.key !== "satisfied");
  const settle = stories.filter((s) => s.state.key === "delivered");
  const at = { id: spec.id, title: spec.title, path: spec.path };
  const efforts = (row?.efforts ?? [])
    .map((e) => ctx.effortsByPath.get(e.path))
    .filter((e): e is Effort => Boolean(e))
    .reverse();
  return (
    <Leaf
      kind={
        <>
          <SpecMark spec={spec} /> {kindLabel(spec.kind)} spec <code>{spec.id}</code>
        </>
      }
      aside={spec.lastUpdated ? `Updated ${day(spec.lastUpdated)}` : undefined}
      title={spec.title}
      lead={
        <>
          {answer && (
            <p>
              <b>{answer.verdict}</b> {answer.rest}
            </p>
          )}
          {states.length > 0 && (
            <div className="aed-lead-figure">
              <StoryBar states={states} legend />
            </div>
          )}
        </>
      }
      partial={read.isError ? "This spec's summary could not be read." : undefined}
      onRetry={() => void read.refetch()}
      facts={[{ label: "About", value: summary && <InlineText text={summary} /> }]}
      actions={
        <>
          <LeafAction icon={<ArrowUpRight />} shortcut="Enter" {...openRecord({ path: spec.path })}>
            Open
          </LeafAction>
          {settle.length > 0 && (
            <LeafAction
              icon={<CornerUpLeft />}
              shortcut="S"
              {...view(VIEW.upkeep, { tab: "settle", spec: spec.id })}
            >
              Settle {settle.length}
            </LeafAction>
          )}
          <LeafAction shortcut="T" {...view(VIEW.trace, { path: spec.path })}>
            Trace
          </LeafAction>
          <Ask
            text={request({
              route: "status",
              ask: "Tell me where this spec stands: what has landed, what is left to settle, and which stories need an effort.",
              records: [at],
            })}
          />
        </>
      }
    >
      {bands.map((band) => (
        <Section key={band.key} title={MARKED[band.key]} count={band.stories.length}>
          <ul>
            {band.stories.map((s) => (
              <LeafItem key={s.id} mark={<StoryMark state={band.key} />} note={shortId(s.id)}>
                <RecordLink
                  className="aed-name"
                  path={spec.path}
                  kind={spec.kind}
                  params={{ story: s.id }}
                >
                  <InlineText text={storyTitle(s.title)} />
                </RecordLink>
              </LeafItem>
            ))}
          </ul>
        </Section>
      ))}
      {efforts.length > 0 && (
        <Section title="Efforts" count={efforts.length}>
          <ul>
            {efforts.map((e) => (
              <EffortItem key={e.path} ctx={ctx} effort={e} />
            ))}
          </ul>
        </Section>
      )}
    </Leaf>
  );
}

// ---- A check ----

/** Who owes a check, in words. */
export const owedBy = (row: OwedRow, user: User | null | undefined) =>
  assignedTo(row, user ?? null) ? "You" : (row.item.assignee?.name ?? "No one yet");

/** How long a check has been open, coloured once it is overdue. */
export function OpenSince({ row, now }: { row: OwedRow; now: Date }) {
  if (!row.since) return <>Not known; the landing date was not read</>;
  const age = ago(row.since, now);
  if (row.item.due)
    return row.overdue ? (
      <Flag tone="risk" label="past its due date">
        {day(row.item.due)}
      </Flag>
    ) : (
      <>{day(row.item.due)}</>
    );
  return (
    <>
      {day(row.since)}
      {age && age !== "today" && (
        <>
          ,{" "}
          {row.overdue ? (
            <Flag tone="warning" label="open for more than two weeks">
              {age}
            </Flag>
          ) : (
            age
          )}
        </>
      )}
    </>
  );
}

/** A check an effort left open: what it asks for, who owes it, and the effort it belongs to. */
export function CheckLeaf({
  ctx,
  row,
  user,
  onEffort,
  about,
}: {
  ctx: Context;
  row: OwedRow;
  user?: User | null;
  /** On the effort's own page, which already names the effort. */
  onEffort?: boolean;
  /** The effort in a sentence, where the page has read it. */
  about?: string | null;
}) {
  const { effort, item } = row;
  const openTo = useOpenEffort();
  const { summary } = useOpenRecordRead(onEffort ? null : effort.path);
  const at = effortLocator(effort);
  const decision = isDecision(row.kind);
  const { lead, rest } = leadOf(row.text);
  // A check that names more than its first sentence reads as a title with the rest under it.
  const title = cap(lead.length > 24 ? lead : row.text);
  const { pullRequests } = deliveredWith(effort, ctx);
  const url = deliveryPrUrl(effort, ctx);
  const specs = effort.governingSpecs
    .map((id) => ctx.specsById.get(id))
    .filter((s) => s !== undefined);
  const settle = (
    <Ask
      label={humanOnly(row.kind) ? "Get steps" : "Settle it"}
      text={owedCheck(at, row.text, row.kind)}
    />
  );
  return (
    <Leaf
      kind={
        <>
          <CheckMark kind={row.kind} yours={assignedTo(row, user ?? null)} /> {checkKind(row.kind)}{" "}
          left by {onEffort ? "this effort" : "an effort"}
        </>
      }
      aside={owedBy(row, user) === "You" ? "Yours" : (item.assignee?.name ?? "No owner")}
      title={<InlineText text={title} />}
      sentence
      lead={title === cap(lead) && rest && <InlineText text={rest} />}
      facts={[
        { label: item.due ? "Due" : "Open since", value: <OpenSince row={row} now={ctx.now} /> },
        {
          label: "Landed",
          value: row.landedAt && (
            <>
              {pullRequests.length > 0 &&
                (url ? (
                  <>
                    <a href={url} target="_blank" rel="noreferrer">
                      {deliveryPr(effort, ctx)}
                    </a>
                    ,{" "}
                  </>
                ) : (
                  `${deliveryPr(effort, ctx)}, `
                ))}
              {day(row.landedAt)}
            </>
          ),
        },
        {
          label: "The effort",
          value: onEffort ? (
            about && <InlineText text={about} />
          ) : (
            <>
              <RecordLink path={effort.path}>{effort.name}</RecordLink>
              {summary && (
                <p className="aed-after">
                  <InlineText text={summary} />
                </p>
              )}
            </>
          ),
        },
        {
          label: "Kind",
          value:
            row.inferred &&
            `${checkKind(row.kind)}, read from its wording; the note does not label it.`,
        },
        {
          label: "Governed by",
          value: !onEffort && specs.length > 0 && (
            <ul>
              {specs.map((s) => (
                <LeafItem key={s.id} note={s.id}>
                  <RecordLink path={s.path}>{s.title}</RecordLink>
                </LeafItem>
              ))}
            </ul>
          ),
        },
      ]}
      actions={
        <>
          {decision && (
            <RequestAction shortcut="D" text={recordDecision(at, row.text)}>
              Record decision
            </RequestAction>
          )}
          {!onEffort && (
            <LeafAction icon={<ArrowUpRight />} shortcut="Enter" {...openTo({ effort })}>
              Open
            </LeafAction>
          )}
          {settle}
        </>
      }
    />
  );
}
