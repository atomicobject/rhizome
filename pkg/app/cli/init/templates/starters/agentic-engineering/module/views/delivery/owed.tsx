// Owed checks: the open action items carried by effort notes, grouped by effort, overdue first.
// A kind comes from the item's bold prefix; one read from its wording is labelled inferred.
// Click-throughs and decisions are the checks only a person can do (review-and-approval policy).
import { Segmented, useViewParams, usePageNavigation } from "@rhizome/kit";
import { humanOnly, owedChecks } from "./lib/model.mjs";
import { owedCheck, owedChecksOn } from "./lib/requests.mjs";
import type { Context, User } from "./data.tsx";
import { InlineText, RecordLink, Request, RowRequest, day, plural } from "./parts.tsx";

export type OwedRow = ReturnType<typeof owedChecks>[number];

const kindLabel = (k: string) => k[0].toUpperCase() + k.slice(1);

/** One check; `from` names its effort when the list is not already grouped by effort. */
function OwedItem({ row, from }: { row: OwedRow; from?: boolean }) {
  const { item, effort } = row;
  return (
    <li>
      <p>
        <InlineText text={row.text} />
      </p>
      <div className="aed-row-meta">
        <span className={row.inferred ? "aed-tag aed-tag-dashed" : "aed-tag"}>
          {kindLabel(row.kind)}
          {row.inferred ? ", inferred" : ""}
        </span>
        {from && (
          <span>
            From{" "}
            <RecordLink path={effort.path} className="aed-title">
              {effort.name}
            </RecordLink>
          </span>
        )}
        <span>{item.assignee ? item.assignee.name : "No assignee"}</span>
        {item.due && (
          <span>
            {row.overdue ? "overdue, " : ""}due {day(item.due)}
          </span>
        )}
        <RowRequest
          label={humanOnly(row.kind) ? "Get the steps" : "Settle it"}
          text={owedCheck(
            { id: effort.id, title: effort.name, path: effort.path },
            row.text,
            row.kind,
          )}
        />
      </div>
    </li>
  );
}

/** A short list of checks, as on an effort page. */
export function OwedPreview({ rows, limit = 4 }: { rows: OwedRow[]; limit?: number }) {
  return (
    <ul className="aed-rows">
      {rows.slice(0, limit).map((r) => (
        <OwedItem key={r.item.ref} row={r} />
      ))}
    </ul>
  );
}

/** Work › Owed checks: grouped by effort, with Mine/Everyone and an only-you filter. */
export function OwedTab({ ctx, user }: { ctx: Context; user: User | null }) {
  const params = useViewParams();
  const nav = usePageNavigation();
  const who = user && params.who !== "everyone" ? "mine" : "everyone";
  const human = params.only === "you";
  const mine = owedChecks(ctx, { user: who === "mine" ? (user?.path ?? null) : null });
  const rows = human ? mine.filter((r) => humanOnly(r.kind)) : mine;
  const everyone = who === "mine" ? owedChecks(ctx).length : mine.length;
  const byEffort = new Map<string, OwedRow[]>();
  for (const r of rows) byEffort.set(r.effort.path, [...(byEffort.get(r.effort.path) ?? []), r]);
  return (
    <>
      <div className="aed-filters">
        {user && (
          <Segmented
            label="Whose checks"
            showLabel
            value={who}
            onChange={(value) =>
              nav.setViewParams({ who: value === "everyone" ? "everyone" : null })
            }
            options={[
              { value: "mine", label: "Mine", count: who === "mine" ? mine.length : undefined },
              { value: "everyone", label: "Everyone", count: everyone },
            ]}
          />
        )}
        <Segmented
          label="Kinds"
          value={human ? "human" : "all"}
          onChange={(value) => nav.setViewParams({ only: value === "human" ? "you" : null })}
          options={[
            { value: "all", label: "Every kind", count: mine.length },
            {
              value: "human",
              label: "Only you can do",
              count: mine.filter((r) => humanOnly(r.kind)).length,
            },
          ]}
        />
      </div>
      <p className="aed-cap">
        By effort, overdue first: past the due date, or landed more than two weeks ago with no due
        date. Click-throughs and decisions are the checks only a person can do.
      </p>
      {!ctx.reads.owed ? (
        <p className="aed-cap">
          Owed checks were not read, so none are listed: {ctx.reads.owedReason}.
        </p>
      ) : !rows.length ? (
        <p className="aed-cap">
          {human
            ? "No click-through or decision is owed."
            : who === "mine"
              ? `No open checks are assigned to ${user?.name}. Everyone together has ${plural(everyone, "open check")}.`
              : "No effort note carries an open action item."}
        </p>
      ) : (
        [...byEffort].map(([path, items]) => {
          const { effort, pr, landedAt } = items[0];
          const overdue = items.filter((r) => r.overdue).length;
          return (
            <section key={path} className="aed-group" aria-label={effort.name}>
              <h3 className="aed-group-head">
                <RecordLink path={path}>{effort.name}</RecordLink>
                <span className="aed-id">{effort.id}</span>
                <span className="aed-muted">
                  {plural(items.length, "check")}
                  {overdue ? `, ${overdue} overdue` : ""}
                  {landedAt
                    ? ` · landed ${day(landedAt)}`
                    : effort.onDefault
                      ? " · landed, date not read"
                      : " · not landed"}
                  {pr ? ` in ${pr}` : ""}
                </span>
                <Request
                  text={owedChecksOn(
                    { id: effort.id, title: effort.name, path },
                    items.map((r) => r.text),
                  )}
                  label={items.length > 1 ? `All ${items.length}` : undefined}
                />
              </h3>
              <ul className="aed-rows">
                {items.map((r) => (
                  <OwedItem key={r.item.ref} row={r} />
                ))}
              </ul>
            </section>
          );
        })
      )}
    </>
  );
}
