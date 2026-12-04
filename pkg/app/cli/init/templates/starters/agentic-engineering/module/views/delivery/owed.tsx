// Owed checks: the open action items carried by effort notes, grouped by kind, overdue first.
// A kind comes from the item's bold prefix; one read from its wording is labelled inferred.
import { Segmented, useViewParams, usePageNavigation } from "@rhizome/kit";
import { owedChecks } from "./lib/model.mjs";
import { owedCheck } from "./lib/requests.mjs";
import type { Context, User } from "./data.tsx";
import { RecordLink, Request, day, plural } from "./parts.tsx";

export type OwedRow = ReturnType<typeof owedChecks>[number];

function OwedItem({ row }: { row: OwedRow }) {
  const { item, effort } = row;
  return (
    <li>
      <p>{row.text}</p>
      <div className="aed-row-meta">
        {row.inferred && <span className="aed-tag aed-tag-dashed">{row.kind}, inferred</span>}
        {row.overdue && <span className="aed-tag">overdue</span>}
        <span>
          From{" "}
          <RecordLink path={effort.path} className="aed-title">
            {effort.name}
          </RecordLink>
        </span>
        {row.pr && <span>{row.pr}</span>}
        <span>{item.assignee ? item.assignee.name : "No assignee"}</span>
        <span>
          {item.due
            ? `due ${day(item.due)}`
            : row.landedAt
              ? `landed ${day(row.landedAt)}`
              : "not landed"}
        </span>
        <Request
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

/** A short preview for Home: the oldest overdue checks first. */
export function OwedPreview({ rows, limit = 4 }: { rows: OwedRow[]; limit?: number }) {
  return (
    <ul className="aed-rows">
      {rows.slice(0, limit).map((r) => (
        <OwedItem key={r.item.ref} row={r} />
      ))}
    </ul>
  );
}

/** Work › Owed checks: grouped by kind, with a Mine/Everyone toggle when the current user resolves. */
export function OwedTab({ ctx, user }: { ctx: Context; user: User | null }) {
  const params = useViewParams();
  const nav = usePageNavigation();
  const who = user && params.who !== "everyone" ? "mine" : "everyone";
  const rows = owedChecks(ctx, { user: who === "mine" ? (user?.path ?? null) : null });
  const everyone = who === "mine" ? owedChecks(ctx).length : rows.length;
  const kinds = [...new Set(rows.map((r) => r.kind))].sort(
    (a, b) => rows.filter((r) => r.kind === b).length - rows.filter((r) => r.kind === a).length,
  );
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
              { value: "mine", label: "Mine", count: who === "mine" ? rows.length : undefined },
              { value: "everyone", label: "Everyone", count: everyone },
            ]}
          />
        )}
        <span>
          Overdue first: past the due date, or landed more than two weeks ago with no due date.
        </span>
      </div>
      {!ctx.reads.owed ? (
        <p className="aed-cap">
          Owed checks were not read, so none are listed: {ctx.reads.owedReason}.
        </p>
      ) : !rows.length ? (
        <p className="aed-cap">
          {who === "mine"
            ? `No open checks are assigned to ${user?.name}. Everyone together has ${plural(everyone, "open check")}.`
            : "No effort note carries an open action item."}
        </p>
      ) : (
        kinds.map((kind) => {
          const items = rows.filter((r) => r.kind === kind);
          return (
            <section key={kind} className="aed-group" aria-label={kind}>
              <h3 className="aed-group-head">
                {kind[0].toUpperCase() + kind.slice(1)}
                <span className="aed-muted">
                  {items.length}
                  {items.some((r) => r.overdue)
                    ? `, ${items.filter((r) => r.overdue).length} overdue`
                    : ""}
                </span>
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
