// Upkeep (SPEC-0143 US6): where the record disagrees with the evidence. Settle leads (stories
// delivered but unmarked, previewed before any request), then the drift grid of authored against
// derived story state, efforts left unclosed, and record gaps; every row carries a fix request.
import { useEffect } from "react";
import { Section, sectionStatus, useMarkReady, useViewParams } from "@rhizome/kit";
import { driftGrid, liveEntry, upkeep } from "./lib/model.mjs";
import { modelRequest, settleStories } from "./lib/requests.mjs";
import { useDelivery, type Context } from "./data.tsx";
import "./charts.css";
import {
  AreaHeader,
  AreaTabs,
  Notices,
  Page,
  RecordLink,
  Request,
  StateMark,
  StoryLink,
  VIEW,
  ViewLink,
  WritePreview,
  plural,
  useTab,
} from "./parts.tsx";

type Fix = ReturnType<typeof upkeep>["drift"][number];

/** The landed effort and pull request behind a delivered story. */
function behind(ctx: Context, storyId: string) {
  const efforts = (ctx.frozenBy.get(storyId) ?? []).filter(
    (e) => e.onDefault && e.status === "complete",
  );
  return efforts.map((e) => {
    const landing = ctx.history?.efforts?.[e.path];
    return { effort: e, pr: landing?.pr ? `#${landing.pr}` : (e.pullRequests[0] ?? null) };
  });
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
        return (
          <section key={specId} className="aed-group" aria-label={spec?.title ?? specId}>
            <h3 className="aed-group-head">
              {spec ? <RecordLink path={spec.path}>{spec.title}</RecordLink> : specId}
              <span className="aed-id">{specId}</span>
              <span className="aed-row-end">
                <WritePreview
                  action="settle"
                  input={{ stories: items.map((r) => r.key) }}
                  route="settle"
                  label={`Preview ${plural(items.length, "flip")}`}
                  fallback={settleStories(
                    items.map((r) => ({ id: r.key, title: r.title, path: r.path })),
                    specId,
                  )}
                />
              </span>
            </h3>
            <ul className="aed-rows">
              {items.map((r) => (
                <li key={r.key}>
                  <div className="aed-row-head">
                    <StoryLink
                      story={{ id: r.key, path: r.path }}
                      specKind={spec?.kind}
                      className="aed-title"
                    >
                      {r.title}
                    </StoryLink>
                    <span className="aed-id">{r.key}</span>
                  </div>
                  <div className="aed-row-meta">
                    <StateMark
                      state="delivered"
                      label={`authored ${ctx.storiesById.get(r.key)?.status}`}
                    />
                    {behind(ctx, r.key).map((b) => (
                      <span key={b.effort.path}>
                        by{" "}
                        <RecordLink path={b.effort.path} className="aed-pl">
                          {b.effort.id}
                        </RecordLink>
                        {b.pr ? ` (${b.pr})` : ""}
                      </span>
                    ))}
                  </div>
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
  const [row, col] = typeof params.cell === "string" ? params.cell.split(":") : [];
  const selected = row && col ? (grid.cells[row]?.[col] ?? null) : null;
  const max = Math.max(
    1,
    ...grid.rows.flatMap((r) => grid.cols.map((c) => grid.cells[r][c].length)),
  );
  const isDrift = (r: string, c: string) => grid.drift.some(([dr, dc]) => dr === r && dc === c);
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
                  const tint = n ? 6 + Math.round((n / max) * 22) : 0;
                  return (
                    <td
                      key={c}
                      aria-selected={row === r && col === c ? true : undefined}
                      data-drift={isDrift(r, c) && n ? "" : undefined}
                      style={{
                        background: n
                          ? `color-mix(in srgb, var(--text) ${tint}%, var(--surface))`
                          : "var(--surface-sunk)",
                      }}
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
          Every story, {grid.total} in all, by its authored status (rows) and what the efforts that
          froze it show (columns). Shade grows with the count; cells underlined in orange are drift:
          delivered but still authored draft or ready. Authored satisfied with no effort reads as no
          effort recorded, which is not drift. Each count opens its stories below.
        </figcaption>
      </figure>
      {selected && (
        <Section
          title={`${ROW_LABEL[row]}, ${COL_LABEL[col].toLowerCase()}`}
          count={selected.length}
        >
          <ul className="aed-rows">
            {selected.map((id) => {
              const story = ctx.storiesById.get(id);
              const spec = story ? ctx.specsById.get(story.specId) : null;
              return (
                <li key={id} className="aed-row-head">
                  <StoryLink
                    story={{ id, path: story?.path ?? "" }}
                    specKind={spec?.kind}
                    className="aed-title"
                  >
                    {story?.title ?? id}
                  </StoryLink>
                  <span className="aed-id">{id}</span>
                </li>
              );
            })}
          </ul>
        </Section>
      )}
    </>
  );
}

/** One row per effort; an effort with several findings lists each with its own request. */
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
  const byPath = new Map<string, Fix[]>();
  for (const r of rows) byPath.set(r.path, [...(byPath.get(r.path) ?? []), r]);
  return (
    <>
      <p className="aed-cap">{note}</p>
      <ul className="aed-rows">
        {[...byPath].map(([path, fixes]) => {
          const effort = ctx.effortsByPath.get(path);
          const ref = effort ? liveEntry(effort, ctx)?.ref.name : null;
          return (
            <li key={path}>
              <div className="aed-row-head">
                <RecordLink path={path}>{fixes[0].title}</RecordLink>
                {effort && <span className="aed-id">{effort.id}</span>}
                {ref && <span className="aed-id">also on {ref}</span>}
              </div>
              {fixes.map((r) => (
                <div key={`${r.kind}:${r.key}`} className="aed-row-meta">
                  <span>{r.reason}</span>
                  <Request
                    text={modelRequest(r.fix, [{ id: effort?.id, title: r.title, path: r.path }])}
                  />
                </div>
              ))}
            </li>
          );
        })}
      </ul>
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
  const drifting = grid ? grid.drift.reduce((n, [r, c]) => n + grid.cells[r][c].length, 0) : 0;
  const tabs = [
    { value: "settle", label: "Settle", count: u.drift.length },
    { value: "drift", label: "Drift", count: drifting },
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
