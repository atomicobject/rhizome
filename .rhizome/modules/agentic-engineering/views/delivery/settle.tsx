// Upkeep › Settle: the stories a completed effort included that are still draft or ready, one at a
// time. The queue keeps the set chosen in Drift; the right side shows exactly one proposed edit,
// with a preview apart from any change. Leaving a story as it is writes nothing.
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useGraphQL, usePageNavigation, useViewParams } from "@rhizome/kit";
import {
  ArrowRight,
  ArrowUpLeft,
  ArrowUpRight,
  ChevronDown,
  ChevronRight,
  CircleDashed,
  FileText,
  ListChecks,
  MessageSquareText,
} from "lucide-react";
import { leadOf, settleSet, upkeep } from "./lib/model.mjs";
import { reviewStory, settleStories } from "./lib/requests.mjs";
import type { Context } from "./data.tsx";
import {
  SPEC_QUERY,
  Unreadable,
  effortName,
  reported,
  unalias,
  useStoryEvidence,
} from "./evidence.tsx";
import { STATUS_LABEL, bySpec, cellName } from "./drift.tsx";
import { refArg } from "./record-parts.tsx";
import {
  ActLink,
  Block,
  Btn,
  ChatLink,
  Crumbs,
  Heading,
  Icon,
  Mark,
  Reading,
  RecordAct,
  Row,
  Sep,
  Split,
  StoryLink,
  WritePreview,
  noteRef,
  plural,
  shortId,
  storyTitle,
  useNarrow,
  words,
} from "./parts.tsx";

type Fix = ReturnType<typeof upkeep>["drift"][number];

const PER_SPEC = 4;

/** One spec's stories in the queue: the first few, then the rest behind a toggle. */
function SpecQueue({
  ctx,
  specId,
  ids,
  current,
  pick,
  inline,
}: {
  ctx: Context;
  specId: string;
  ids: string[];
  current: string | null;
  pick: (id: string) => void;
  /** The review opened under the current row on a narrow page. */
  inline: ReactNode;
}) {
  const [all, setAll] = useState(false);
  const at = current ? ids.indexOf(current) : -1;
  const shown = all || at >= PER_SPEC ? ids : ids.slice(0, PER_SPEC);
  return (
    <>
      <div className="aed-qlab">
        <span>{ctx.specsById.get(specId)?.title ?? specId}</span>
        <span className="aed-num">{ids.length}</span>
      </div>
      {shown.map((id) => {
        const story = ctx.storiesById.get(id);
        const picked = id === current;
        return (
          <div key={id} data-story={id}>
            <Row
              icon={FileText}
              size={picked ? undefined : "tight"}
              picked={picked}
              onClick={() => pick(id)}
              name={story ? storyTitle(story.title) : id}
              detail={
                <span className="aed-mono">
                  {shortId(id)}
                  {picked && (
                    <>
                      <Sep />
                      <span className="aed-plain">Reviewing</span>
                    </>
                  )}
                </span>
              }
              edge={picked ? <Icon of={ChevronRight} /> : undefined}
            />
            {picked && inline}
          </div>
        );
      })}
      {ids.length > shown.length && (
        <ActLink icon={ChevronDown} onClick={() => setAll(true)}>
          {ids.length - shown.length} more in this spec
        </ActLink>
      )}
    </>
  );
}

/** The one story under review: what its effort reports, and the single edit settling it would make. */
function Review({
  ctx,
  id,
  set,
  cell,
  left,
  last,
  leave,
}: {
  ctx: Context;
  id: string;
  set: string[];
  cell: string | null;
  /** The story last left as it was. */
  left: string | null;
  /** Whether this story is the last in the set as it is now. */
  last: boolean;
  leave: () => void;
}) {
  const story = ctx.storiesById.get(id);
  const spec = ctx.specsById.get(story?.specId ?? "");
  const efforts = ctx.deliveredBy.get(id) ?? [];
  const evidence = useStoryEvidence(efforts, id);
  const { exceptions, partial, unavailable } = reported(evidence);
  const specRead = useGraphQL<{ node: Record<string, unknown> | null }>(
    SPEC_QUERY,
    { ref: refArg(noteRef(spec?.path ?? "")) },
    { enabled: Boolean(spec?.path), partial: true },
  );
  const criteria = useMemo(
    () =>
      unalias(specRead.data?.node ?? null)?.userStories?.stories?.find((s) => s.id === id)
        ?.acceptanceCriteria?.criteria ?? null,
    [specRead.data, id],
  );
  if (!story) return null;
  const carry = cell ? { cell } : undefined;
  const effort = efforts[0];
  const by = efforts.length
    ? `${efforts.map((e) => effortName(e, ctx)).join(" and ")} included this story.`.replace(
        /^./,
        (c) => c.toUpperCase(),
      )
    : "";
  const notes = evidence.pending
    ? "Reading its delivery notes…"
    : unavailable
      ? "Its delivery notes could not be read."
      : exceptions.length
        ? `Its delivery notes describe ${words(exceptions.length)} ${exceptions.length === 1 ? "exception" : "exceptions"}.`
        : partial
          ? "Its delivery notes say it shipped in part."
          : evidence.reports.some((r) => r.delivered.length)
            ? "Its delivery notes report it delivered, with no exceptions."
            : "Its delivery notes do not name this story.";
  const others = set.length - 1;
  return (
    <>
      <Block>
        <Crumbs
          parts={[
            <span className="aed-mono">{shortId(id)}</span>,
            <span className="aed-mono">{story.specId}</span>,
          ]}
        />
        <Reading
          title={storyTitle(story.title)}
          actions={
            <>
              <StoryLink
                story={{ id, path: story.path }}
                specKind={spec?.kind}
                params={carry}
                className="aed-link"
              >
                {criteria?.length === 1
                  ? "Compare the criterion"
                  : criteria?.length
                    ? `Compare all ${criteria.length} criteria`
                    : "Compare with criteria"}
                <Icon of={ListChecks} size={14} />
              </StoryLink>
              {effort && (
                <RecordAct path={effort.path} icon={ArrowUpRight}>
                  Read effort
                </RecordAct>
              )}
            </>
          }
        >
          {by} {notes}
        </Reading>
      </Block>
      <Block>
        <Heading title="What still needs verification" />
        {exceptions.map((x) => {
          const { lead, rest } = leadOf(x.text);
          return (
            <Row
              key={x.text}
              icon={CircleDashed}
              size="lg"
              name={lead.replace(/[.\s]+$/, "")}
              detail={
                rest ? (
                  <span className="aed-clamp1" title={rest}>
                    {rest}
                  </span>
                ) : undefined
              }
            />
          );
        })}
        {partial &&
          !exceptions.length &&
          evidence.reports
            .flatMap((r) => r.delivered)
            .map((text) => {
              const { lead, rest } = leadOf(text);
              return (
                <Row
                  key={text}
                  icon={CircleDashed}
                  size="lg"
                  name={lead}
                  detail={
                    rest ? (
                      <span className="aed-clamp1" title={rest}>
                        {rest}
                      </span>
                    ) : undefined
                  }
                />
              );
            })}
        {unavailable && <Unreadable evidence={evidence} />}
        {!exceptions.length && !partial && !unavailable && (
          <p className="aed-subtle">
            {evidence.pending
              ? "Reading the effort reports…"
              : "The effort records nothing still to verify for this story. Check its criteria before changing its status."}
          </p>
        )}
      </Block>
      <Block>
        <Heading title="Proposed change" tail={<span className="aed-mono">1 story</span>} />
        <div className="aed-delta">
          <div>
            <span>Current</span>
            <Mark status={story.status}>{STATUS_LABEL[story.status] ?? story.status}</Mark>
          </div>
          <Icon of={ArrowRight} size={18} />
          <div>
            <span>Proposed</span>
            <Mark status="satisfied">Satisfied</Mark>
          </div>
        </div>
        <p className="aed-subtle">
          Only <span className="aed-mono">{id}</span> would change.
          {others === 1
            ? " The other story stays as it is."
            : others > 1 && ` The other ${others} stay as they are.`}{" "}
          <WritePreview
            action="settle"
            input={{ stories: [id] }}
            route="settle"
            label={`Preview settling ${shortId(id)}`}
            trigger="Preview this change"
            fallback={settleStories([{ id, title: story.title, path: story.path }], id)}
          />
        </p>
      </Block>
      <Block cut>
        <div className="aed-pair">
          <Btn focus icon={ArrowRight} onClick={leave}>
            Leave {story.status} and continue
          </Btn>
          <ChatLink
            icon={MessageSquareText}
            text={reviewStory(
              { id, title: story.title, path: story.path },
              efforts.map((e) => ({ id: e.id, title: e.name, path: e.path })),
              exceptions.length
                ? exceptions.map((x) => `Deviation: ${leadOf(x.text).lead}`).join(" ")
                : undefined,
            )}
          >
            Draft review request
          </ChatLink>
        </div>
        <p className="aed-subtle" role="status">
          {left === id && last
            ? `Left ${shortId(id)} as it was. It is the last story in this set; nothing was written.`
            : left && left !== id
              ? `Left ${shortId(left)} as it was. Nothing was written.`
              : "Drafting opens chat for review. It makes no file changes."}
        </p>
      </Block>
    </>
  );
}

export function SettleTab({ ctx, rows: every }: { ctx: Context; rows: Fix[] }) {
  const params = useViewParams();
  const nav = usePageNavigation();
  const narrow = useNarrow();
  const queue = useRef<HTMLDivElement>(null);
  const { selection, ids } = settleSet(
    ctx,
    every.map((r) => r.key),
    params.cell,
  );
  const groups = bySpec(ctx, ids);
  const order = groups.flatMap(([, list]) => list);
  const current =
    typeof params.story === "string" && order.includes(params.story)
      ? params.story
      : (order[0] ?? null);
  const at = current ? order.indexOf(current) : -1;
  const [left, setLeft] = useState<string | null>(null);
  const last = at + 1 >= order.length;
  const go = (id: string | undefined) => id && nav.setViewParams({ story: id });
  // Next story and Leave move the queue; keep the row under review in view, clear of the sticky
  // footer and, on a narrow page, with the start of its review below it (scroll-margin, review.css).
  useEffect(() => {
    queue.current
      ?.querySelector(`[data-story="${CSS.escape(current ?? "")}"] > button`)
      ?.scrollIntoView({ block: "nearest" });
  }, [current, narrow]);
  const clear = <ActLink onClick={() => nav.setViewParams({ cell: null })}>Clear filter</ActLink>;
  if (!order.length)
    return (
      <Block>
        <Reading title="Nothing to settle" actions={selection ? clear : undefined}>
          {selection
            ? `No story ${cellName(selection.row, selection.col).toLowerCase()} is left to settle. Clear the filter to review every story to settle.`
            : "No story a completed effort included still reads draft or ready."}
        </Reading>
      </Block>
    );
  const scope = selection
    ? `${cellName(selection.row, selection.col).toLowerCase()}, picked in Drift`
    : "every story to settle";
  const review = current ? (
    <Review
      key={current}
      ctx={ctx}
      id={current}
      set={order}
      cell={selection?.cell ?? null}
      left={left}
      last={last}
      leave={() => {
        setLeft(current);
        if (!last) go(order[at + 1]);
      }}
    />
  ) : null;
  return (
    <div className="aed-review">
      <Split
        className="aed-split-work"
        label="Story under review"
        main={
          <>
            <Heading
              title={selection ? `${STATUS_LABEL[selection.row]} stories` : "Stories to settle"}
              count={order.length}
              tail={selection ? clear : undefined}
            />
            <p className="aed-meta">
              {selection ? (
                <>
                  From Drift
                  <Sep />
                  {STATUS_LABEL[selection.row]} stories in completed efforts
                </>
              ) : (
                <>
                  Draft and ready stories in completed efforts
                  <Sep />
                  {plural(groups.length, "spec")}
                </>
              )}
            </p>
            <div className="aed-actions aed-queue-acts">
              <WritePreview
                action="settle"
                input={{ stories: order }}
                route="settle"
                label={`Preview settling all ${order.length}`}
                trigger={`Preview all ${order.length} as one change`}
                scope={scope}
                fallback={settleStories(
                  order.map((id) => ({ id, path: ctx.storiesById.get(id)?.path })),
                  scope,
                )}
              />
              <ActLink onClick={() => nav.setViewParams({ tab: "compare", list: null })}>
                Compare with the default preview
              </ActLink>
            </div>
            <div className="aed-queue" ref={queue}>
              {groups.map(([specId, list]) => (
                <SpecQueue
                  key={specId}
                  ctx={ctx}
                  specId={specId}
                  ids={list}
                  current={current}
                  inline={narrow ? <div className="aed-inline">{review}</div> : null}
                  pick={(id) => {
                    setLeft(null);
                    go(id);
                  }}
                />
              ))}
            </div>
            <div className="aed-queue-foot">
              <ActLink
                icon={ArrowUpLeft}
                onClick={() => nav.setViewParams({ tab: "drift", story: current })}
              >
                Back to Drift
              </ActLink>
              <span className="aed-subtle aed-num">
                {at + 1} of {order.length}
              </span>
              <Btn
                icon={ChevronRight}
                onClick={() => go(order[at + 1])}
                label={last ? "No next story" : undefined}
              >
                Next story
              </Btn>
            </div>
          </>
        }
        side={narrow ? null : review}
      />
    </div>
  );
}
