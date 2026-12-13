// A spec page opened on one story a completed effort included that is still draft or ready: the
// acceptance criteria beside what the effort reports against each, the effort's exceptions, and the
// two ways out. Leaving the story as written makes no edit; the status change is only previewed.
import { useState } from "react";
import { usePageNavigation, useViewHeader } from "@rhizome/kit";
import {
  ArrowUpLeft,
  ArrowUpRight,
  BookOpen,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  Circle,
  CircleCheck,
  CircleDashed,
  CornerUpLeft,
  FileText,
  ListTree,
  Search,
} from "lucide-react";
import { criteriaEvidence, criterionVerdict, driftGrid, leadOf } from "./lib/model.mjs";
import { settleStories } from "./lib/requests.mjs";
import type { Context } from "./data.tsx";
import {
  Unreadable,
  criterionText,
  deliveryPr,
  deliveryPrUrl,
  effortName,
  reported,
  useStoryEvidence,
  type StoryRead,
} from "./evidence.tsx";
import { STATUS_LABEL } from "./drift.tsx";
import { MarkdownBody } from "./record-parts.tsx";
import {
  ActLink,
  Block,
  Btn,
  Crumbs,
  Heading,
  Icon,
  Mark,
  Reading,
  RecordAct,
  Row,
  STANDALONE,
  Sep,
  Split,
  VIEW,
  ViewLink,
  WritePreview,
  day,
  plural,
  shortId,
  storyTitle,
  words,
} from "./parts.tsx";

const cap = (s: string) => s.replace(/^./, (c) => c.toUpperCase());
const trimEnd = (s: string) => s.replace(/[.\s]+$/, "");

/** A criterion as a short name: its first clause, without the list marker or Markdown. */
function criterionName(c: { summary: string; content?: string | null }) {
  const text = c.content ? criterionText(c.content) : c.summary;
  return trimEnd(leadOf(text).lead.split(/:\s/)[0]);
}

export function StoryGuide({
  ctx,
  story,
  specPath,
  stories,
  cell,
}: {
  ctx: Context;
  story: StoryRead;
  specPath: string;
  /** Every story in the spec, for its counts. */
  stories: StoryRead[];
  /** The Drift set the reader came from, kept for the way back. */
  cell: string | null;
}) {
  const nav = usePageNavigation();
  const [original, setOriginal] = useState(false);
  const [deviations, setDeviations] = useState(false);
  const [left, setLeft] = useState(false);
  const id = story.id;
  const short = shortId(id);
  const efforts = ctx.deliveredBy.get(id) ?? [];
  const evidence = useStoryEvidence(efforts, id);
  const { exceptions, partial, unavailable } = reported(evidence);
  const criteria = story.acceptanceCriteria?.criteria ?? [];
  const placed = criteriaEvidence(
    criteria.map((c) => (c.content ? criterionText(c.content, true) : c.summary)),
    {
      delivered: evidence.reports.flatMap((r) => r.delivered),
      deviations: exceptions.map((x) => x.text),
    },
    id,
  );
  const effort = efforts[0];
  const [row, col] = cell?.split(":") ?? [];
  const set = row && col ? driftGrid(ctx).cells[row]?.[col] : undefined;
  const status = STATUS_LABEL[story.status]?.toLowerCase() ?? story.status;
  const counts: Record<string, number> = {};
  for (const s of stories) counts[s.status] = (counts[s.status] ?? 0) + 1;
  const back = set ? `Back to ${plural(set.length, `${status} story`, `${status} stories`)}` : null;
  const toSettle = () =>
    nav.openView(VIEW.upkeep, STANDALONE, { tab: "settle", cell: cell ?? "", story: id });
  // The note's control row: the story count after the spec's type, Trace, and the way back.
  const header = useViewHeader({
    subtitle: plural(stories.length, "story", "stories"),
    actions: [
      {
        id: "trace",
        label: "Trace",
        icon: "network",
        onSelect: () => nav.openView(VIEW.trace, STANDALONE, { path: specPath }),
      },
      ...(back
        ? [
            {
              id: "back",
              label: back,
              icon: "arrow-up-left" as const,
              place: "tabs" as const,
              onSelect: toSettle,
            },
          ]
        : []),
    ],
  });
  const question =
    criteria.length === 1
      ? `Did ${short} meet its criterion?`
      : criteria.length === 2
        ? `Did ${short} meet both criteria?`
        : criteria.length
          ? `Did ${short} meet all ${words(criteria.length)} criteria?`
          : `Did ${short} deliver what it describes?`;
  const said = evidence.pending
    ? "Reading what the effort reports…"
    : unavailable
      ? "The effort's report could not be read, so it is not known what it says about this story. Check each criterion before marking this story satisfied."
      : [
          partial ? `The effort says it delivered ${short} in part.` : null,
          exceptions.length
            ? `${cap(words(exceptions.length))} ${exceptions.length === 1 ? "exception is" : "exceptions are"} recorded against it. Check ${exceptions.length === 1 ? "it" : exceptions.length === 2 ? "both" : "them"} before marking this story satisfied.`
            : partial
              ? "Check what is missing before marking this story satisfied."
              : evidence.reports.some((r) => r.delivered.length)
                ? "The effort reports it delivered, with no exceptions. Check each criterion before marking this story satisfied."
                : "The effort's report does not name this story. Check each criterion before marking this story satisfied.",
        ]
          .filter(Boolean)
          .join(" ");
  const delivered = evidence.reports.flatMap((r) => r.delivered);
  return (
    <div className="aed-guide">
      {back && !header.shown && (
        <div className="aed-backrow">
          <ViewLink
            view={VIEW.upkeep}
            params={{ tab: "settle", cell: cell ?? "", story: id }}
            className="aed-link"
          >
            {back}
            <Icon of={ArrowUpLeft} size={14} />
          </ViewLink>
        </div>
      )}
      <Split
        label="The story and what its effort reports"
        main={
          <>
            <p className="aed-meta">
              <span className="aed-mono">{id}</span>
              <Sep />
              <Mark status={story.status}>{STATUS_LABEL[story.status] ?? story.status}</Mark>
              {effort && (
                <>
                  <Sep />
                  In completed {effortName(effort, ctx)}
                </>
              )}
            </p>
            <Block>
              <Reading title={question}>{said}</Reading>
            </Block>
            <Block>
              <Heading
                title="Acceptance criteria"
                tail={
                  criteria.length ? (
                    <ActLink
                      icon={original ? ChevronUp : ChevronDown}
                      onClick={() => setOriginal(!original)}
                    >
                      {original ? "Hide original criteria" : "Read original criteria"}
                    </ActLink>
                  ) : undefined
                }
              />
              {!criteria.length && (
                <p className="aed-subtle">This story lists no acceptance criteria.</p>
              )}
              {unavailable && <Unreadable evidence={evidence} />}
              {criteria.map((c, i) => {
                const at = placed.criteria[i];
                const exception = at.exceptions[0];
                const said = at.reported[0];
                // With the report unread, a criterion is unknown, never "not mentioned".
                const verdict = unavailable || evidence.pending ? null : criterionVerdict(at);
                return (
                  <div key={i} className="aed-criterion">
                    <Row
                      size="lg"
                      icon={exception ? CircleDashed : said ? CircleCheck : Circle}
                      name={criterionName(c)}
                      detail={
                        <span className="aed-clamp2">
                          {exception
                            ? [leadOf(exception).lead, leadOf(exception).rest]
                                .filter(Boolean)
                                .map(trimEnd)
                                .join(". ") + "."
                            : said
                              ? `The effort reports ${said.replace(/^./, (ch) => ch.toLowerCase())}.`
                              : evidence.pending
                                ? "Reading the effort's report…"
                                : unavailable
                                  ? "Unknown until the effort's report loads."
                                  : "The effort's report does not mention this criterion."}
                        </span>
                      }
                      edge={
                        exception ? (
                          <span className="aed-warn">
                            {at.exceptions.length > 1
                              ? `${at.exceptions.length} exceptions`
                              : verdict}
                          </span>
                        ) : verdict ? (
                          <span className="aed-subtle">{verdict}</span>
                        ) : unavailable || evidence.pending ? (
                          <span className="aed-faint">Unknown</span>
                        ) : (
                          <span className="aed-faint">Not mentioned</span>
                        )
                      }
                    />
                    {original && c.content && (
                      <div className="aed-quote">
                        <MarkdownBody source={criterionText(c.content)} />
                      </div>
                    )}
                  </div>
                );
              })}
              {placed.loose.map((text) => (
                <Row
                  key={text}
                  size="lg"
                  icon={CircleDashed}
                  name={trimEnd(leadOf(text).lead)}
                  detail={<span className="aed-clamp2">{leadOf(text).rest}</span>}
                  edge={<span className="aed-warn">Exception</span>}
                />
              ))}
            </Block>
            <Block cut>
              <div className="aed-pair">
                <Btn focus icon={CornerUpLeft} onClick={() => setLeft(true)}>
                  Leave {status}
                </Btn>
                <WritePreview
                  action="settle"
                  input={{ stories: [id] }}
                  route="settle"
                  label={`Preview settling ${short}`}
                  trigger="See proposed status change"
                  fallback={settleStories(
                    [{ id, title: story.title, path: specPath }],
                    id,
                    exceptions.map((x) => `Deviation: ${leadOf(x.text).lead}`).join(" ") ||
                      undefined,
                  )}
                />
              </div>
              <p className="aed-subtle" role="status">
                {left
                  ? `Left ${short} ${status}. Nothing was written.`
                  : `Leaving this story ${status} makes no edit.`}
              </p>
            </Block>
          </>
        }
        side={
          <>
            <Block>
              <Crumbs parts={[<span className="aed-mono">{short}</span>, "Story"]} />
              <Reading
                title={storyTitle(story.title)}
                actions={
                  <>
                    <ActLink
                      icon={FileText}
                      onClick={() => nav.setViewParams({ story: null, cell: null })}
                    >
                      Open spec
                    </ActLink>
                    {effort && (
                      <RecordAct path={effort.path} icon={ArrowUpRight}>
                        Open effort
                      </RecordAct>
                    )}
                  </>
                }
              />
            </Block>
            <Block>
              <Heading
                title="What the effort reports"
                tail={
                  effort && deliveryPrUrl(effort, ctx) ? (
                    <a
                      className="aed-link"
                      href={deliveryPrUrl(effort, ctx)!}
                      target="_blank"
                      rel="noreferrer"
                    >
                      Open {deliveryPr(effort, ctx)}
                      <Icon of={ArrowUpRight} size={14} />
                    </a>
                  ) : undefined
                }
              />
              {effort && (partial || delivered.length > 0) && (
                <Row
                  icon={FileText}
                  name={partial ? "Partial delivery" : "Delivered"}
                  detail={
                    partial
                      ? `Actual Delivered says ${short} shipped in part.`
                      : `Actual Delivered names ${short}.`
                  }
                  edge={
                    effort.closedAt ? (
                      <span className={partial ? "aed-warn" : "aed-subtle"}>
                        {day(effort.closedAt)}
                      </span>
                    ) : undefined
                  }
                />
              )}
              {exceptions.length > 0 && (
                <>
                  <Row
                    icon={BookOpen}
                    name={plural(exceptions.length, "exception")}
                    detail="Read the original wording in Deviations."
                    onClick={() => setDeviations(!deviations)}
                    picked={false}
                    label={`${deviations ? "Hide" : "Show"} the ${plural(exceptions.length, "exception")}`}
                    edge={<Icon of={deviations ? ChevronDown : ChevronRight} />}
                  />
                  {deviations &&
                    exceptions.map((x) => (
                      <div key={x.text} className="aed-quote">
                        <MarkdownBody source={x.text} from={x.effort.path} />
                      </div>
                    ))}
                </>
              )}
              {unavailable && <Unreadable evidence={evidence} />}
              {!evidence.pending &&
                !unavailable &&
                !exceptions.length &&
                !partial &&
                !delivered.length && (
                  <p className="aed-subtle">
                    {efforts.length
                      ? "Its Actual Delivered and Deviations do not name this story."
                      : "No completed effort includes this story."}
                  </p>
                )}
              <Row
                icon={ListTree}
                name={`${plural(stories.length, "story", "stories")} in this spec`}
                detail={
                  Object.entries(counts)
                    .sort(([, a], [, b]) => b - a)
                    .map(([s, n]) => `${n} ${s === "satisfied" ? "marked satisfied" : s}`)
                    .join(", ") + "."
                }
                onClick={() => nav.setViewParams({ story: null, cell: null })}
                label="Open the spec"
                edge={<Icon of={ChevronRight} />}
              />
              {efforts.length > 1 && (
                <p className="aed-subtle">
                  Also included in{" "}
                  {efforts
                    .slice(1)
                    .map((e) => effortName(e, ctx))
                    .join(", ")}
                  .
                </p>
              )}
            </Block>
            <Block>
              <Heading title="Before changing the story" />
              <p className="aed-subtle aed-copy">
                {exceptions.length || partial
                  ? `Check whether later work covered the ${exceptions.length ? (exceptions.length === 1 ? "exception" : "exceptions") : "missing part"}. If the evidence is incomplete, leave ${short} ${status}.`
                  : `Check each criterion in the product. If the evidence is incomplete, leave ${short} ${status}.`}
              </p>
              <div className="aed-actions">
                <ActLink icon={Search} onClick={() => nav.openSearch({ query: id })}>
                  Find later work
                </ActLink>
              </div>
            </Block>
          </>
        }
      />
    </div>
  );
}
