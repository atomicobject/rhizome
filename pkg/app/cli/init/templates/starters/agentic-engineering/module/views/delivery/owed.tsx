// Owed checks: the open action items carried by landed effort notes, grouped by effort, overdue
// first. A kind comes from the item's bold prefix; one read from its wording has a dashed tag.
// Click-throughs and decisions are the checks only a person can do (review-and-approval policy).
import { useLayoutEffect, useRef, useState } from "react";
import { MoreToggle, Segmented, useViewParams, usePageNavigation } from "@rhizome/kit";
import { humanOnly, owedChecks } from "./lib/model.mjs";
import { owedCheck, owedChecksOn } from "./lib/requests.mjs";
import type { Context, User } from "./data.tsx";
import { About, InlineText, RecordLink, RowRequest, day, plural } from "./parts.tsx";

export type OwedRow = ReturnType<typeof owedChecks>[number];

const kindLabel = (k: string) => k[0].toUpperCase() + k.slice(1);

/**
 * One check, clamped to two lines with a "Show all" button when it runs longer. `from` names its
 * effort when the list is not grouped by effort; `assignee` is false when the group head already
 * names who owes it.
 */
function OwedItem({
  row,
  from,
  assignee = true,
}: {
  row: OwedRow;
  from?: boolean;
  assignee?: boolean;
}) {
  const { item, effort } = row;
  const [whole, setWhole] = useState(false);
  const words = useRef<HTMLParagraphElement>(null);
  const [long, setLong] = useState(false);
  // Measured, not guessed from length: whether two lines hold the check depends on the page width.
  useLayoutEffect(() => {
    const el = words.current;
    if (!el || whole) return;
    const measure = () => setLong(el.scrollHeight > el.clientHeight + 2);
    measure();
    const seen = new ResizeObserver(measure);
    seen.observe(el);
    return () => seen.disconnect();
  }, [whole]);
  // A plain check is the default kind, so only the other kinds carry a tag.
  const tagged = row.kind !== "check" || row.inferred;
  const shownAssignee = assignee;
  return (
    <li>
      <div className="aed-check">
        <div className="aed-check-text">
          <p ref={words} className={whole ? undefined : "aed-clamp"}>
            <InlineText text={row.text} />
          </p>
          {(long || whole) && (
            <button
              type="button"
              className="aed-about"
              aria-expanded={whole}
              onClick={() => setWhole(!whole)}
            >
              {whole ? "Show less" : "Show all"}
            </button>
          )}
        </div>
        <RowRequest
          label={humanOnly(row.kind) ? "Get the steps" : "Settle it"}
          text={owedCheck(
            { id: effort.id, title: effort.name, path: effort.path },
            row.text,
            row.kind,
          )}
        />
      </div>
      {(tagged || from || shownAssignee || item.due) && (
        <div className="aed-row-meta">
          {tagged && (
            <span
              className={row.inferred ? "aed-tag aed-tag-dashed" : "aed-tag"}
              title={row.inferred ? "Kind read from the wording" : undefined}
            >
              {kindLabel(row.kind)}
            </span>
          )}
          {from && (
            <span>
              From{" "}
              <RecordLink path={effort.path} className="aed-title">
                {effort.name}
              </RecordLink>
            </span>
          )}
          {shownAssignee && <span>{item.assignee ? item.assignee.name : "No assignee"}</span>}
          {item.due && (
            <span>
              {row.overdue ? "overdue, " : ""}due {day(item.due)}
            </span>
          )}
        </div>
      )}
    </li>
  );
}

/** A group's first three checks, with the rest behind a toggle. */
function OwedGroup({ items, assignee }: { items: OwedRow[]; assignee: boolean }) {
  const [all, setAll] = useState(false);
  const shown = all ? items : items.slice(0, 3);
  return (
    <>
      <ul className="aed-rows">
        {shown.map((r) => (
          <OwedItem key={r.item.ref} row={r} assignee={assignee} />
        ))}
      </ul>
      <MoreToggle hidden={items.length - shown.length} open={all} onToggle={() => setAll(!all)} />
    </>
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
        By effort, overdue first.
        <About>
          Checks on landed efforts only. A check is overdue past its due date, or, with no due date,
          once its effort landed more than two weeks ago. Click-throughs and decisions are the
          checks only a person can do; a dashed kind was read from the check's wording.
        </About>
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
          const names = new Set(items.map((r) => r.item.assignee?.name ?? ""));
          const shared = names.size === 1 ? [...names][0] : null;
          return (
            <section key={path} className="aed-group" aria-label={effort.name}>
              <h3 className="aed-group-head">
                <RecordLink path={path}>{effort.name}</RecordLink>
                <span className="aed-id">{effort.id}</span>
                <span className="aed-muted">
                  {plural(items.length, "check")}
                  {overdue ? `, ${overdue} overdue` : ""}
                  {landedAt ? ` · landed ${day(landedAt)}` : " · landed, date not read"}
                  {pr ? ` · ${pr}` : ""}
                  {shared !== null && shared !== user?.name ? ` · ${shared || "no assignee"}` : ""}
                </span>
                {/* A lone check carries its own request on its row. */}
                {items.length > 1 && (
                  <span className="aed-row-end">
                    <RowRequest
                      shown
                      text={owedChecksOn(
                        { id: effort.id, title: effort.name, path },
                        items.map((r) => r.text),
                      )}
                      label={`Settle these ${items.length}`}
                    />
                  </span>
                )}
              </h3>
              <OwedGroup items={items} assignee={shared === null} />
            </section>
          );
        })
      )}
    </>
  );
}
