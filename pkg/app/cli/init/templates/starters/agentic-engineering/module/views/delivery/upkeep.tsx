// Upkeep (SPEC-0143 US6): where the record disagrees with the evidence. Settle leads (stories
// delivered but unmarked, previewed before any request), then the drift grid of authored against
// derived story state, efforts left unclosed, and record gaps, each grouped by reason with one
// request per group and a quiet request per row.
import { useEffect } from "react";
import { Section, sectionStatus, useMarkReady, useViewParams } from "@rhizome/kit";
import { deliveredWith, driftGrid, liveEntry, retiredSpec, upkeep } from "./lib/model.mjs";
import { fixRecords, modelRequest, settleStories } from "./lib/requests.mjs";
import { useDelivery, type Context } from "./data.tsx";
import "./charts.css";
import {
  About,
  AreaHeader,
  AreaTabs,
  InlineText,
  Notices,
  Page,
  PrList,
  RecordLink,
  RowRequest,
  StateMark,
  StoryLink,
  VIEW,
  ViewLink,
  WritePreview,
  plural,
  useTab,
} from "./parts.tsx";

type Fix = ReturnType<typeof upkeep>["drift"][number];

/** The efforts that delivered a story and their pull requests, as settle cites them. */
function behind(ctx: Context, storyId: string) {
  return (ctx.deliveredBy.get(storyId) ?? []).map((e) => ({ effort: e, ...deliveredWith(e, ctx) }));
}

function By({ items, also }: { items: ReturnType<typeof behind>; also?: boolean }) {
  return (
    <>
      {also ? "also by" : "by"}{" "}
      {items.map((b, i) => (
        <span key={b.effort.path}>
          {i > 0 ? ", " : ""}
          <RecordLink path={b.effort.path}>{b.effort.name}</RecordLink>{" "}
          <PrList prs={b.pullRequests} prose={b.prSource === "actual-delivered"} />
        </span>
      ))}
    </>
  );
}

function SettleTab({ ctx, rows }: { ctx: Context; rows: Fix[] }) {
  if (!rows.length)
    return (
      <p className="aed-cap">
        Nothing to settle: no story frozen into a complete, landed effort still reads draft or
        ready.
      </p>
    );
  const bySpec = new Map<string, Fix[]>();
  for (const r of rows) {
    const specId = ctx.storiesById.get(r.key)?.specId ?? "";
    bySpec.set(specId, [...(bySpec.get(specId) ?? []), r]);
  }
  const all = rows.map((r) => r.key);
  return (
    <>
      <div className="aed-filters">
        <span>
          {plural(rows.length, "story", "stories")} in {plural(bySpec.size, "spec")} were frozen
          into efforts that landed complete, and still read draft or ready.
        </span>
        <WritePreview
          action="settle"
          input={{ stories: all }}
          route="settle"
          label={`Preview settling all ${rows.length}`}
          fallback={settleStories(
            rows.map((r) => ({ id: r.key, path: r.path })),
            "every delivered story",
          )}
        />
      </div>
      {[...bySpec].map(([specId, items]) => {
        const spec = ctx.specsById.get(specId);
        const by = items.map((r) => behind(ctx, r.key));
        // What every row shares is said once, in the head: its authored status and the efforts behind
        // every story; a row names only an effort the others do not share.
        const common = by[0].filter((b) =>
          by.every((row) => row.some((x) => x.effort === b.effort)),
        );
        const extra = by.map((row) =>
          row.filter((x) => !common.some((c) => c.effort === x.effort)),
        );
        const status = (id: string) => ctx.storiesById.get(id)?.status ?? "";
        const sharedStatus = items.every((r) => status(r.key) === status(items[0].key));
        return (
          <section key={specId} className="aed-group" aria-label={spec?.title ?? specId}>
            <h3 className="aed-group-head">
              {spec ? <RecordLink path={spec.path}>{spec.title}</RecordLink> : specId}
              <span className="aed-id">{specId}</span>
              {(common.length > 0 || sharedStatus) && (
                <span className="aed-muted aed-group-note">
                  {sharedStatus ? `authored ${status(items[0].key)}` : ""}
                  {sharedStatus && common.length ? " · " : ""}
                  {common.length ? <By items={common} /> : null}
                </span>
              )}
              <span className="aed-row-end">
                <WritePreview
                  action="settle"
                  input={{ stories: items.map((r) => r.key) }}
                  route="settle"
                  label={`Preview settling ${items.length}`}
                  fallback={settleStories(
                    items.map((r) => ({ id: r.key, title: r.title, path: r.path })),
                    specId,
                  )}
                />
              </span>
            </h3>
            <ul className="aed-rows">
              {items.map((r, i) => (
                <li key={r.key} className="aed-row-head">
                  <StateMark state="delivered" label="" />
                  <StoryLink
                    story={{ id: r.key, path: r.path }}
                    specKind={spec?.kind}
                    className="aed-title"
                  >
                    {r.title}
                  </StoryLink>
                  {!r.title.startsWith(r.key.replace(/^.*-(US\d+)$/, "$1")) && (
                    <span className="aed-id">{r.key.replace(`${specId}-`, "")}</span>
                  )}
                  {(!sharedStatus || extra[i].length > 0) && (
                    <span className="aed-faint">
                      {!sharedStatus ? `authored ${status(r.key)}` : ""}
                      {!sharedStatus && extra[i].length ? " · " : ""}
                      {extra[i].length ? <By items={extra[i]} also={common.length > 0} /> : null}
                    </span>
                  )}
                </li>
              ))}
            </ul>
          </section>
        );
      })}
    </>
  );
}

const ROW_LABEL: Record<string, string> = {
  draft: "Authored draft",
  ready: "Authored ready",
  satisfied: "Authored satisfied",
};
const COL_LABEL: Record<string, string> = {
  open: "In no effort",
  "in-flight": "In flight",
  delivered: "Delivered",
};

function DriftTab({ ctx }: { ctx: Context }) {
  const params = useViewParams();
  const grid = driftGrid(ctx);
  // With no cell chosen, the largest drift is open, so the page lists stories rather than ending at the grid.
  const largest = [...grid.drift].sort(
    ([r1, c1], [r2, c2]) => grid.cells[r2][c2].length - grid.cells[r1][c1].length,
  )[0];
  const [row, col] = typeof params.cell === "string" ? params.cell.split(":") : (largest ?? []);
  const selected = row && col ? (grid.cells[row]?.[col] ?? null) : null;
  // Only drift is shaded, so the healthy ready backlog never reads as the loudest cell.
  const max = Math.max(1, ...grid.drift.map(([r, c]) => grid.cells[r][c].length));
  const isDrift = (r: string, c: string) => grid.drift.some(([dr, dc]) => dr === r && dc === c);
  // Next leaves archived and superseded specs out of ready; the grid counts every story, so say so.
  const retired = grid.cells.ready.open.filter((id) =>
    retiredSpec(ctx.specsById.get(ctx.storiesById.get(id)?.specId ?? "")),
  ).length;
  return (
    <>
      <figure>
        <table className="aed-grid" aria-label="Authored story status by derived delivery">
          <thead>
            <tr>
              <td />
              {grid.cols.map((c) => (
                <th key={c} scope="col">
                  {COL_LABEL[c]}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {grid.rows.map((r) => (
              <tr key={r}>
                <th scope="row">{ROW_LABEL[r]}</th>
                {grid.cols.map((c) => {
                  const n = grid.cells[r][c].length;
                  const drift = isDrift(r, c) && n > 0;
                  const tint = drift ? 12 + Math.round((n / max) * 26) : 0;
                  return (
                    <td
                      key={c}
                      aria-selected={row === r && col === c ? true : undefined}
                      data-drift={drift ? "" : undefined}
                      style={
                        drift
                          ? {
                              background: `color-mix(in srgb, var(--aed-delivered) ${tint}%, var(--surface))`,
                            }
                          : undefined
                      }
                    >
                      {n ? (
                        <ViewLink
                          view={VIEW.upkeep}
                          params={{ tab: "drift", cell: `${r}:${c}` }}
                          className=""
                          label={`${n} ${ROW_LABEL[r].toLowerCase()}, ${COL_LABEL[c].toLowerCase()}`}
                        >
                          {n}
                        </ViewLink>
                      ) : (
                        <span className="aed-faint">0</span>
                      )}
                    </td>
                  );
                })}
              </tr>
            ))}
          </tbody>
        </table>
        <figcaption className="aed-cap">
          All {grid.total} stories, authored status against what their efforts show. Shaded cells
          are drift; select a count to list its stories.
          {retired > 0 &&
            ` Ready, in no effort includes ${retired} in archived or superseded specs, which Next leaves out.`}
          <About>
            Rows are the authored status; columns are what the efforts that froze each story show.
            Shading deepens with the count. Drift is a story delivered but still authored draft or
            ready, which Settle lists with previews. Authored satisfied with no effort reads as no
            effort recorded, which is not drift.
          </About>
        </figcaption>
      </figure>
      {selected ? (
        <Section
          title={`${ROW_LABEL[row]}, ${COL_LABEL[col].toLowerCase()}`}
          count={selected.length}
          caption={
            isDrift(row, col) ? (
              <>
                Drift: Settle lists these with a preview of each flip.{" "}
                <ViewLink view={VIEW.upkeep} params={{ tab: "settle" }}>
                  Open Settle
                </ViewLink>
              </>
            ) : undefined
          }
        >
          {[
            ...selected.reduce((bySpec, id) => {
              const specId = ctx.storiesById.get(id)?.specId ?? "";
              return bySpec.set(specId, [...(bySpec.get(specId) ?? []), id]);
            }, new Map<string, string[]>()),
          ].map(([specId, ids]) => {
            const spec = ctx.specsById.get(specId);
            return (
              <section key={specId} className="aed-group" aria-label={spec?.title ?? specId}>
                <h3 className="aed-group-head">
                  {spec ? <RecordLink path={spec.path}>{spec.title}</RecordLink> : specId}
                  <span className="aed-id">{specId}</span>
                  <span className="aed-muted">{ids.length}</span>
                </h3>
                <ul className="aed-rows">
                  {ids.map((id) => {
                    const story = ctx.storiesById.get(id);
                    return (
                      <li key={id} className="aed-row-head">
                        <StoryLink
                          story={{ id, path: story?.path ?? "" }}
                          specKind={spec?.kind}
                          className="aed-title"
                        >
                          {story?.title ?? id}
                        </StoryLink>
                        <span className="aed-id">{id.replace(`${specId}-`, "")}</span>
                      </li>
                    );
                  })}
                </ul>
              </section>
            );
          })}
        </Section>
      ) : null}
    </>
  );
}

/**
 * How each kind of finding reads as a group, and what its one request asks for every record in it.
 * `same` is the model's reason when it only restates the head, so it is never printed.
 */
const KINDS: Record<string, { head: string; ask: string; verb: string; same?: string }> = {
  "landed-open": {
    head: "Landed, still planned or active",
    verb: "Close",
    ask: "each is on the default branch with an authored status other than complete. Close it with the effort-close action, or tell me what remains.",
  },
  "closure-unchecked": {
    head: "Complete, with closure items unchecked",
    verb: "Finish",
    ask: "finish or carry forward the unchecked closure items in each.",
  },
  "no-frozen-scope": {
    head: "No governing spec or frozen stories",
    same: "No governing specs or frozen stories recorded.",
    verb: "Record scope for",
    ask: "record the frozen scope each delivered, labelled as retroactive.",
  },
  "scope-range": {
    head: "Frozen scope names a story range, so its stories are not read",
    verb: "List stories for",
    ask: "list each story in the frozen range as its own link, labelled as retroactive.",
  },
  "no-pull-request": {
    head: "Complete, with no pull request on record",
    same: "No pull request in the note or the commit that closed it.",
    verb: "Record PRs for",
    ask: "record the pull request that delivered each in pull-requests.",
  },
  "owed-no-assignee": {
    head: "Open checks with no assignee",
    verb: "Assign",
    ask: "name who owes each open check with assignee:: (ask me who).",
  },
};

const rank = (kind: string) => {
  const i = Object.keys(KINDS).indexOf(kind);
  return i < 0 ? Infinity : i;
};

/** Findings grouped by reason: the head says it once and carries one request for the group. */
function FixList({
  ctx,
  rows,
  note,
  empty,
}: {
  ctx: Context;
  rows: Fix[];
  note: string;
  empty: string;
}) {
  if (!rows.length) return <p className="aed-cap">{empty}</p>;
  const byKind = new Map<string, Fix[]>();
  for (const r of rows) byKind.set(r.kind, [...(byKind.get(r.kind) ?? []), r]);
  const at = (r: Fix) => {
    const effort = ctx.effortsByPath.get(r.path);
    return { effort, locator: { id: effort?.id, title: effort?.name ?? r.title, path: r.path } };
  };
  return (
    <>
      <p className="aed-cap">{note}</p>
      {[...byKind]
        .sort(([a], [b]) => rank(a) - rank(b))
        .map(([kind, items]) => {
          const k = KINDS[kind] ?? { head: kind, ask: items[0].reason, verb: "Fix" };
          // A reason every row shares is said once, under the head, unless the head already says it.
          const shared = items.every((r) => r.reason === items[0].reason);
          const said = (r: Fix) => r.reason === k.same;
          const records = [...new Map(items.map((r) => [r.path, at(r).locator])).values()];
          return (
            <section key={kind} className="aed-group" aria-label={k.head}>
              <h3 className="aed-group-head">
                {k.head}
                <span className="aed-muted">{items.length}</span>
                <RowRequest
                  shown
                  text={fixRecords(records, k.ask, items[0].fix.route)}
                  label={items.length > 1 ? `${k.verb} all ${items.length}` : `${k.verb} it`}
                />
              </h3>
              {shared && items.length > 1 && !said(items[0]) && (
                <p className="aed-cap">{items[0].reason}</p>
              )}
              <ul className="aed-rows">
                {items.map((r) => {
                  const { effort, locator } = at(r);
                  const ref = effort ? liveEntry(effort, ctx)?.ref.name : null;
                  const check = kind === "owed-no-assignee";
                  // The head names the reason; a closure row keeps only its count.
                  const unchecked =
                    kind === "closure-unchecked" ? /(\d+) closure item/.exec(r.reason)?.[1] : null;
                  return (
                    <li key={`${r.kind}:${r.key}`}>
                      <div className="aed-row-head">
                        <RecordLink path={r.path}>
                          <InlineText
                            text={
                              check ? r.title.replace(/^\s*\*\*[^*]+\*\*\s*:?\s*/, "") : r.title
                            }
                          />
                        </RecordLink>
                        {effort && !check && <span className="aed-id">{effort.id}</span>}
                        {ref && <span className="aed-id">also on {ref}</span>}
                        {unchecked && <span className="aed-muted">{unchecked} unchecked</span>}
                        <span className="aed-row-end">
                          <RowRequest label="Fix this one" text={modelRequest(r.fix, [locator])} />
                        </span>
                      </div>
                      {(!shared || items.length === 1) && !unchecked && !said(r) && (
                        <p className="aed-row-meta">
                          <span>
                            <InlineText text={r.reason} />
                          </span>
                        </p>
                      )}
                    </li>
                  );
                })}
              </ul>
            </section>
          );
        })}
    </>
  );
}

export default function UpkeepArea() {
  const { ctx, query, notices } = useDelivery({ live: true, history: true });
  const markReady = useMarkReady();
  useEffect(() => {
    if (ctx) markReady();
  }, [ctx, markReady]);
  const u = ctx ? upkeep(ctx) : { drift: [], unclosed: [], recordGaps: [] };
  const grid = ctx ? driftGrid(ctx) : null;
  const tabs = [
    { value: "settle", label: "Settle", count: u.drift.length },
    // Drift's shaded cells are Settle's stories, so the tab carries no second count.
    { value: "drift", label: "Drift" },
    { value: "unclosed", label: "Unclosed", count: u.unclosed.length },
    { value: "gaps", label: "Record gaps", count: u.recordGaps.length },
  ];
  const none = !grid?.total && !u.unclosed.length && !u.recordGaps.length;
  const tab = useTab(tabs);
  return (
    <Page>
      <AreaHeader title="Upkeep">
        {ctx && (
          <>
            <ViewLink view={VIEW.upkeep} params={{ tab: "settle" }}>
              {plural(u.drift.length, "story", "stories")} to settle
            </ViewLink>
            ,{" "}
            <ViewLink view={VIEW.upkeep} params={{ tab: "unclosed" }}>
              {plural(u.unclosed.length, "effort")} unclosed
            </ViewLink>
            , and{" "}
            <ViewLink view={VIEW.upkeep} params={{ tab: "gaps" }}>
              {plural(u.recordGaps.length, "record gap")}
            </ViewLink>
            .
          </>
        )}
      </AreaHeader>
      {!none && <AreaTabs label="Upkeep" tabs={tabs} value={tab} />}
      <Notices items={notices} />
      {!ctx ? (
        <Section title="Upkeep" status={sectionStatus(query)} what="the record">
          {() => null}
        </Section>
      ) : none ? (
        <p className="aed-cap">
          No stories or efforts are recorded yet, so there is nothing to settle, close, or fill in.
        </p>
      ) : tab === "settle" ? (
        <SettleTab ctx={ctx} rows={u.drift} />
      ) : tab === "drift" ? (
        <DriftTab ctx={ctx} />
      ) : tab === "unclosed" ? (
        <FixList
          ctx={ctx}
          rows={u.unclosed as Fix[]}
          note="Landed efforts still planned or active, and complete efforts with unchecked closure items."
          empty="Every landed effort is closed, with its closure checklist checked."
        />
      ) : (
        <FixList
          ctx={ctx}
          rows={u.recordGaps as Fix[]}
          note="Efforts with no governing spec or frozen scope, and complete efforts with no pull request on record."
          empty="Every effort names its scope, and every complete effort has a pull request on record."
        />
      )}
    </Page>
  );
}
