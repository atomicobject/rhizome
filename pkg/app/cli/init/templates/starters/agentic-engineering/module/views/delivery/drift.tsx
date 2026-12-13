// Upkeep › Drift: every story by its written status against the work that included it. A cell is a
// set; picking one lists its specs, a spec row picks a story for the inspector, and Review these
// carries exactly that set into Settle.
import { useEffect, useRef, useState } from "react";
import { Segmented, usePageNavigation, useViewParams } from "@rhizome/kit";
import {
  ArrowRight,
  ArrowUpRight,
  ChevronDown,
  ChevronRight,
  FileText,
  Files,
  GitPullRequest,
  Info,
  ListChecks,
} from "lucide-react";
import { driftGrid, leadOf, pickedCell } from "./lib/model.mjs";
import type { Context, LiveRead } from "./data.tsx";
import { Unreadable, deliveryPr, reported, useStoryEvidence } from "./evidence.tsx";
import {
  ActLink,
  Block,
  Btn,
  Crumbs,
  Heading,
  Icon,
  Mark,
  Reading,
  Row,
  Sep,
  Split,
  StoryLink,
  plural,
  shortId,
  storyTitle,
  useNarrow,
  words,
} from "./parts.tsx";

export const STATUS_LABEL: Record<string, string> = {
  draft: "Draft",
  ready: "Ready",
  satisfied: "Satisfied",
};
const HISTORY_LABEL: Record<string, string> = {
  open: "No effort",
  "in-flight": "In flight",
  delivered: "Completed effort",
};

/** A cell's name in a sentence: "Ready in a completed effort", "Draft with no effort". */
export const cellName = (row: string, col: string) =>
  `${STATUS_LABEL[row] ?? row} ${col === "open" ? "with no effort" : col === "in-flight" ? "in flight" : "in a completed effort"}`;

export { pickedCell };

/** Stories grouped by spec, in the order their ids first appear. */
export function bySpec(ctx: Context, ids: string[]) {
  const out = new Map<string, string[]>();
  for (const id of ids) {
    const spec = ctx.storiesById.get(id)?.specId ?? "";
    out.set(spec, [...(out.get(spec) ?? []), id]);
  }
  return [...out];
}

function Matrix({ ctx, cell }: { ctx: Context; cell: string | null }) {
  const nav = usePageNavigation();
  const grid = driftGrid(ctx);
  const review = (r: string, c: string) => grid.drift.some(([dr, dc]) => dr === r && dc === c);
  return (
    <div className="aed-mx" role="group" aria-label="Stories by written status and effort history">
      <div className="aed-mxrow aed-mxlab" aria-hidden="true">
        <span>Story status</span>
        {grid.cols.map((c) => (
          <span key={c}>{HISTORY_LABEL[c]}</span>
        ))}
      </div>
      {grid.rows.map((r) => (
        <div key={r} className="aed-mxrow">
          <Mark status={r}>{STATUS_LABEL[r]}</Mark>
          {grid.cols.map((c) => {
            const n = grid.cells[r][c].length;
            return (
              <button
                key={c}
                type="button"
                className="aed-mxcell"
                data-review={review(r, c) && n ? "" : undefined}
                aria-pressed={cell === `${r}:${c}`}
                aria-label={`${n} ${cellName(r, c).toLowerCase()}`}
                disabled={!n}
                onClick={() => nav.setViewParams({ cell: `${r}:${c}`, story: null })}
              >
                {n}
              </button>
            );
          })}
        </div>
      ))}
    </div>
  );
}

/** The matrix as rows, for reading the counts in order. */
function MatrixList({ ctx, cell }: { ctx: Context; cell: string | null }) {
  const nav = usePageNavigation();
  const grid = driftGrid(ctx);
  return (
    <div className="aed-scope" role="group" aria-label="Stories by status and history">
      <div className="aed-scope-hd">
        <span>Story status</span>
        <span>Effort history</span>
        <span>Stories</span>
      </div>
      {grid.rows.flatMap((r) =>
        grid.cols
          .filter((c) => grid.cells[r][c].length)
          .map((c) => (
            <button
              key={`${r}:${c}`}
              type="button"
              aria-pressed={cell === `${r}:${c}`}
              onClick={() => nav.setViewParams({ cell: `${r}:${c}`, story: null })}
            >
              <span>
                <Mark status={r}>{STATUS_LABEL[r]}</Mark>
              </span>
              <span>{HISTORY_LABEL[c]}</span>
              <span>{grid.cells[r][c].length}</span>
            </button>
          )),
      )}
    </div>
  );
}

/** The inspector: one story, why it sits in its cell, and what its efforts report. */
function Inspector({
  ctx,
  id,
  cell,
  live,
}: {
  ctx: Context;
  id: string;
  cell: string | null;
  live: LiveRead;
}) {
  const [sources, setSources] = useState(false);
  const story = ctx.storiesById.get(id);
  const spec = ctx.specsById.get(story?.specId ?? "");
  const efforts = ctx.deliveredBy.get(id) ?? [];
  const evidence = useStoryEvidence(efforts, id);
  const { exceptions, partial, unavailable } = reported(evidence);
  if (!story) return null;
  const carry = cell ? { cell } : undefined;
  const why = efforts.length
    ? evidence.pending
      ? "Reading what its effort reports…"
      : unavailable
        ? "Its effort's report could not be read."
        : partial
          ? "The effort lists it as partly delivered."
          : exceptions.length
            ? `The effort records ${plural(exceptions.length, "exception")}.`
            : "Its effort landed complete."
    : (ctx.frozenBy.get(id) ?? []).length
      ? "An effort that includes it is still in flight."
      : "No effort includes it yet.";
  const read = [
    "the effort notes",
    ...(live.git ? [] : ["Git"]),
    ...(live.git || live.gh ? [] : ["pull request status"]),
  ];
  const unread = [
    ...(live.git ? ["Git"] : []),
    ...(live.git || live.gh ? ["pull request status"] : []),
  ];
  return (
    <>
      <Block>
        <Crumbs parts={["Selected story", <span className="aed-mono">{shortId(id)}</span>]} />
        <Reading
          title={storyTitle(story.title)}
          actions={
            <StoryLink
              story={{ id, path: story.path }}
              specKind={spec?.kind}
              params={carry}
              className="aed-link"
            >
              Open contract
              <Icon of={ArrowUpRight} size={14} />
            </StoryLink>
          }
        >
          The story is {story.status}. {why}
        </Reading>
      </Block>
      <Block>
        <Heading title="Evidence" />
        <Row
          name={`Story marked ${story.status}`}
          detail={<span className="aed-mono">{story.specId}</span>}
        />
        {efforts.map((e) => {
          const pr = deliveryPr(e, ctx);
          return (
            <Row
              key={e.path}
              icon={GitPullRequest}
              name={`Included in effort${pr ? ` ${pr}` : ""}`}
              detail={e.name}
            />
          );
        })}
        {efforts.length > 0 &&
          (evidence.pending ? (
            <Row icon={FileText} name="Reading what the effort reports…" />
          ) : unavailable ? (
            <Unreadable evidence={evidence} />
          ) : (
            <Row
              icon={FileText}
              name={
                exceptions.length
                  ? `${words(exceptions.length).replace(/^./, (c) => c.toUpperCase())} ${exceptions.length === 1 ? "exception" : "exceptions"} recorded`
                  : partial
                    ? "Reported as partly delivered"
                    : "No exceptions recorded"
              }
              detail={
                exceptions.length ? (
                  <span className="aed-clamp2">
                    {exceptions
                      .map((x) => `${leadOf(x.text).lead.replace(/[.\s]+$/, "")}.`)
                      .join(" ")}
                  </span>
                ) : undefined
              }
              edge={
                <StoryLink
                  story={{ id, path: story.path }}
                  specKind={spec?.kind}
                  params={carry}
                  className="aed-edge-go"
                >
                  <Icon of={ChevronRight} />
                  <span className="aed-sr">Read the exceptions beside the criteria</span>
                </StoryLink>
              }
            />
          ))}
        {efforts.length > 0 && (
          <div className="aed-actions">
            <StoryLink
              story={{ id, path: story.path }}
              specKind={spec?.kind}
              params={carry}
              className="aed-link"
            >
              Compare with criteria
              <Icon of={ListChecks} size={14} />
            </StoryLink>
          </div>
        )}
      </Block>
      <Block cut>
        <p className="aed-subtle">
          This view uses {read.join(", ").replace(/, ([^,]*)$/, " and $1")}.
          {unread.length > 0 &&
            ` ${unread.join(" and ").replace(/^./, (c) => c.toUpperCase())} ${unread.length > 1 ? "are" : "is"} unavailable.`}
        </p>
        <div className="aed-actions">
          <ActLink icon={Info} onClick={() => setSources(!sources)}>
            {sources ? "Hide data sources" : "View data sources"}
          </ActLink>
        </div>
        {sources && (
          <dl className="aed-sources">
            <div>
              <dt>Story status</dt>
              <dd>the spec note, as written</dd>
            </div>
            <div>
              <dt>Effort history</dt>
              <dd>frozen scope in the effort notes, placed by where each effort is</dd>
            </div>
            <div>
              <dt>Exceptions</dt>
              <dd>the effort's Actual Delivered and Deviations, where they name this story</dd>
            </div>
            <div>
              <dt>Branches and pull requests</dt>
              <dd className={unread.length ? "aed-muted" : undefined}>
                {live.pending
                  ? "reading…"
                  : unread.length
                    ? `not read: ${live.git ?? live.gh}`
                    : "read"}
              </dd>
            </div>
          </dl>
        )}
      </Block>
    </>
  );
}

export function DriftTab({ ctx, live }: { ctx: Context; live: LiveRead }) {
  const params = useViewParams();
  const nav = usePageNavigation();
  const grid = driftGrid(ctx);
  // With no cell chosen, the largest set to review is open, so the page lists stories rather than
  // ending at the matrix.
  const largest = [...grid.drift].sort(
    ([r1, c1], [r2, c2]) => grid.cells[r2][c2].length - grid.cells[r1][c1].length,
  )[0];
  const picked = pickedCell(ctx, params.cell ?? (largest ? largest.join(":") : null));
  const mode = params.show === "list" ? "list" : "matrix";
  const specs = picked ? bySpec(ctx, picked.ids) : [];
  const storyId =
    typeof params.story === "string" && picked?.ids.includes(params.story)
      ? params.story
      : (specs[0]?.[1][0] ?? null);
  const narrow = useNarrow();
  const map = useRef<HTMLDivElement>(null);
  const was = useRef(storyId);
  // On a narrow page choosing a story collapses the evidence open above it; bring the chosen row
  // back with the start of its own evidence (scroll-margin, review.css).
  useEffect(() => {
    if (was.current === storyId) return;
    was.current = storyId;
    if (narrow)
      map.current
        ?.querySelector(`[data-story="${CSS.escape(storyId ?? "")}"] > button`)
        ?.scrollIntoView({ block: "nearest" });
  }, [storyId, narrow]);
  // The spec holding the chosen story stays listed even past the first three.
  const shown =
    mode === "list"
      ? specs
      : specs.filter(([, ids], i) => i < 3 || (storyId != null && ids.includes(storyId)));
  const inspector = storyId ? (
    <Inspector ctx={ctx} id={storyId} cell={picked?.review ? picked.cell : null} live={live} />
  ) : null;
  // On a narrow page the evidence opens under the chosen row, so the list keeps its place.
  const inline = (id: string) =>
    narrow && id === storyId ? <div className="aed-inline">{inspector}</div> : null;
  return (
    <div className="aed-map" ref={map}>
      <Split
        label="Selected story"
        main={
          <>
            <Heading
              title="Story status and effort history"
              tail={
                <Segmented
                  label="Show as"
                  value={mode}
                  options={[
                    { value: "matrix", label: "Matrix" },
                    { value: "list", label: "List" },
                  ]}
                  onChange={(v) => nav.setViewParams({ show: v === "list" ? "list" : null })}
                />
              }
            />
            <p className="aed-subtle">
              {plural(grid.total, "story", "stories")} grouped by their written status and the work
              that included them.
            </p>
            {mode === "matrix" ? (
              <Matrix ctx={ctx} cell={picked?.cell ?? null} />
            ) : (
              <MatrixList ctx={ctx} cell={picked?.cell ?? null} />
            )}
            <p className="aed-subtle">
              A completed effort can include work that shipped partly or changed scope.
            </p>
            {picked && (
              <Block>
                <Heading
                  title={cellName(picked.row, picked.col)}
                  count={picked.ids.length}
                  tail={
                    picked.review && picked.ids.length ? (
                      <Btn
                        icon={ListChecks}
                        onClick={() =>
                          nav.setViewParams({ tab: "settle", cell: picked.cell, story: storyId })
                        }
                      >
                        Review these {picked.ids.length}
                      </Btn>
                    ) : undefined
                  }
                />
                {!picked.ids.length && (
                  <p className="aed-subtle">
                    No story is {cellName(picked.row, picked.col).toLowerCase()}.
                  </p>
                )}
                {shown.map(([specId, ids]) => {
                  const spec = ctx.specsById.get(specId);
                  const first = ctx.storiesById.get(ids[0]);
                  const open = storyId != null && ids.includes(storyId);
                  return (
                    <div key={specId} data-story={ids.length === 1 ? ids[0] : undefined}>
                      <Row
                        icon={Files}
                        size="lg"
                        picked={open && ids.length === 1}
                        onClick={() => nav.setViewParams({ story: ids[0] })}
                        name={spec?.title ?? specId}
                        detail={
                          <>
                            <span className="aed-mono">{specId}</span>
                            {ids.length === 1 && first && (
                              <>
                                <Sep />
                                {shortId(first.id)}, {storyTitle(first.title)}
                              </>
                            )}
                          </>
                        }
                        edge={
                          <span className="aed-edge-go">
                            {plural(ids.length, "story", "stories")}
                            <Icon of={open && ids.length > 1 ? ChevronDown : ChevronRight} />
                          </span>
                        }
                      />
                      {ids.length === 1 && inline(ids[0])}
                      {open && ids.length > 1 && (
                        <div
                          className="aed-substories"
                          role="group"
                          aria-label={`Stories in ${specId}`}
                        >
                          {ids.map((id) => {
                            const story = ctx.storiesById.get(id);
                            return (
                              <div key={id} data-story={id}>
                                <Row
                                  icon={FileText}
                                  size="tight"
                                  picked={id === storyId}
                                  onClick={() => nav.setViewParams({ story: id })}
                                  name={story ? storyTitle(story.title) : id}
                                  detail={<span className="aed-mono">{shortId(id)}</span>}
                                />
                                {inline(id)}
                              </div>
                            );
                          })}
                        </div>
                      )}
                    </div>
                  );
                })}
                <div className="aed-actions">
                  {mode === "matrix" && specs.length > shown.length && (
                    <ActLink icon={ArrowRight} onClick={() => nav.setViewParams({ show: "list" })}>
                      See all {plural(picked.ids.length, "story", "stories")}
                    </ActLink>
                  )}
                  <ActLink onClick={() => nav.setViewParams({ cell: "none", story: null })}>
                    Clear selection
                  </ActLink>
                </div>
              </Block>
            )}
          </>
        }
        side={
          narrow && storyId ? null : storyId ? (
            inspector
          ) : (
            <Block>
              <Reading title="No story selected">
                Pick a count in the matrix to list its stories.
              </Reading>
            </Block>
          )
        }
      />
    </div>
  );
}
