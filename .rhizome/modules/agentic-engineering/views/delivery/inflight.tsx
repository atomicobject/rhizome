// Work in flight: efforts on a branch, in review, or landed and still open, each with its derived
// position, the evidence for it, and its gate track. Shared by Home and Work › In flight.
import { changeRequest, effortPosition, gateTrack, liveEntry, reviewState } from "./lib/model.mjs";
import { closeEffort, modelRequest, resumeEffort, reviewChange } from "./lib/requests.mjs";
import type { Context, Effort } from "./data.tsx";
import { EffortLink, GateTrack, RowRequest, ViewLink, VIEW, plural } from "./parts.tsx";

export const FLIGHT = [
  { key: "in-review", label: "In review" },
  { key: "on-branch", label: "On a branch" },
  { key: "landed-open", label: "Landed, still open" },
] as const;

export type FlightRow = {
  effort: Effort;
  position: { key: string; label: string; reason: string };
  refName: string | null;
  tip: string | null;
  pr: { number: number; url: string; isDraft: boolean } | null;
};

/** Efforts in flight, in position order, oldest branch tip last. */
export function flightRows(ctx: Context): FlightRow[] {
  const order = FLIGHT.map((f) => f.key as string);
  return ctx.efforts
    .map((effort) => {
      const position = ctx.positions.get(effort.path) ?? effortPosition(effort, ctx);
      const entry = liveEntry(effort, ctx);
      return {
        effort,
        position,
        refName: entry?.ref.name ?? null,
        tip: entry?.ref.tip ?? null,
        pr: entry?.ref.pr ?? null,
      };
    })
    .filter((r) => order.includes(r.position.key))
    .sort((a, b) => order.indexOf(a.position.key) - order.indexOf(b.position.key));
}

export const effortLocator = (r: FlightRow) => ({
  id: r.effort.id,
  title: r.effort.name,
  path: r.effort.path,
  ref: r.effort.onDefault ? null : r.refName,
});

const cap = (s: string) => s[0].toUpperCase() + s.slice(1);

/** A change's state in words, said alike on Home and In flight: what blocks its pull request, or its position. */
export function changeState(ctx: Context, r: FlightRow) {
  const read = reviewState(r.effort, ctx);
  if (read?.blockers.length) return cap(read.blockers.join(", "));
  if (read) return `Ready to merge${read.pr.checks === "none" ? ", no checks reported" : ""}`;
  return r.position.label;
}

/**
 * A change's request and the action that names it, alike on Home, In flight, and the effort pages:
 * the pull request's request when one was read, else close a landed effort or resume a branch.
 */
export function changeAction(
  ctx: Context,
  effort: Effort,
  position: { key: string; reason: string } | null | undefined,
  at: Parameters<typeof closeEffort>[0],
  entry?: Parameters<typeof changeRequest>[2],
) {
  const pr = changeRequest(effort, ctx, entry ?? liveEntry(effort, ctx));
  if (pr) return { label: pr.ask, text: modelRequest(pr, [pr.record ?? at]), draft: pr.blocked };
  if (position?.key === "in-review")
    return {
      label: "Check it is ready to merge",
      text: reviewChange(at, null, position.reason),
      draft: false,
    };
  if (position?.key === "archived")
    return { label: "Review it", text: reviewChange(at, null, position.reason), draft: false };
  if (position?.key === "landed-open")
    return { label: "Close it", text: closeEffort(at, position.reason), draft: true };
  return { label: "Resume it", text: resumeEffort(at, position?.reason), draft: true };
}

export function FlightItem({ ctx, row }: { ctx: Context; row: FlightRow }) {
  const { effort, position, refName, tip, pr } = row;
  return (
    <li>
      <div className="aed-row-head">
        <EffortLink effort={effort} refName={refName} tip={tip}>
          {effort.name}
        </EffortLink>
        <span className="aed-id">{effort.id}</span>
        <span className="aed-row-end">
          <GateTrack gates={gateTrack(effort, ctx)} next />
        </span>
      </div>
      <p className="aed-row-meta">
        {position.key === "on-branch" && position.label !== "On a branch" && (
          <span className="aed-tag">{position.label.replace(/^On a branch, /, "")}</span>
        )}
        {refName && <span className="aed-id">{refName}</span>}
        {pr && (
          <a className="aed-pl" href={pr.url} target="_blank" rel="noreferrer">
            #{pr.number}
            {pr.isDraft ? " (draft)" : ""}
          </a>
        )}
        <span>{position.key === "in-review" ? changeState(ctx, row) : position.reason}</span>
        <RowRequest shown {...changeAction(ctx, effort, position, effortLocator(row))} />
      </p>
    </li>
  );
}

/** Rows grouped by position; `only` narrows to one position, `limit` caps each group. */
export function FlightList({
  ctx,
  rows,
  limit,
}: {
  ctx: Context;
  rows: FlightRow[];
  limit?: number;
}) {
  return (
    <>
      {FLIGHT.map((group) => {
        const items = rows.filter((r) => r.position.key === group.key);
        if (!items.length) return null;
        const shown = limit ? items.slice(0, limit) : items;
        return (
          <section key={group.key} className="aed-group" aria-label={group.label}>
            <h3 className="aed-group-head">
              {group.label} <span className="aed-muted">{items.length}</span>
            </h3>
            <ul className="aed-rows">
              {shown.map((r) => (
                <FlightItem key={r.effort.path} ctx={ctx} row={r} />
              ))}
            </ul>
            {shown.length < items.length && (
              <p className="aed-cap">
                <ViewLink view={VIEW.work} params={{ tab: "inflight", position: group.key }}>
                  All {plural(items.length, "effort")} {group.label.toLowerCase()}
                </ViewLink>
              </p>
            )}
          </section>
        );
      })}
    </>
  );
}
