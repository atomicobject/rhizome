// Model records as rows: the record's own text, its useful fields, its claims, and a follow-up's
// quote. Shared by System's perspectives and the model record list pages.
import { useState } from "react";
import { NodeLink, Section, Segmented } from "@rhizome/kit";
import { isId, kindLabel, kindOrder, today, unsupported } from "./lib/lenses.ts";
import type { Lens, ModelRow } from "./lib/lenses.ts";
import { isOpenFollowUpStatus } from "./lib/model.ts";
import { plural } from "./site/data.tsx";
import "./areas.css";
import "./system.css";

const words = (id: string) =>
  id
    .replace(/[-_\s]+/g, " ")
    .trim()
    .toLowerCase();
/** `omit` drops facts by label, and "status" drops the status tag: what a list's heading or
 * every other row already says. */
export function Row({ row, omit }: { row: ModelRow; omit?: Set<string> }) {
  const lead = row.headline ?? row.title;
  const facts = omit ? row.facts.filter((f) => !omit.has(f.label)) : row.facts;
  // The identifier stays beside the words that replaced it, unless it only says them again: a
  // name written out from its key, or a follow-up's, which is its text cut short.
  const id = [row.id, row.title].find((v) => v && isId(v) && v !== lead);
  const showId = id && row.kind !== "follow-up" && words(id) !== words(lead);
  return (
    <li className="ak-mrow">
      <div className="ak-mrow-head">
        <NodeLink node={row.ref} className="link-title">
          {lead}
        </NodeLink>
        {showId && <code className="ak-mrow-id">{id}</code>}
        <span className="ak-mrow-tags">
          {row.horizon && <span className={`ak-tag ak-h-${row.horizon}`}>{row.horizon}</span>}
          {row.status && !omit?.has("status") && <span className="ak-tag">{row.status}</span>}
          {row.claims ? (
            <span className="ak-tag">{plural(row.claims, "claim")}</span>
          ) : unsupported(row) ? (
            <span className="ak-tag ak-tag-risk">no claims</span>
          ) : null}
        </span>
      </div>
      {facts.length > 0 && (
        <p className="ak-mrow-facts">
          {facts.map((f, i) => (
            <span key={i} className={f.tone === "risk" ? "ak-risk" : undefined}>
              {f.label && <span className="ak-mrow-label">{f.label} </span>}
              {f.value}
              {f.tone === "risk" && " (overdue)"}
            </span>
          ))}
        </p>
      )}
      {row.summary && <p className="ak-mrow-summary">{row.summary}</p>}
      {row.quote && (
        <p className="ak-mrow-quote">
          “{row.quote.text}”
          {(row.quote.by || row.quote.on) && (
            <span className="ak-mrow-label">
              {" "}
              {[row.quote.by, row.quote.on].filter(Boolean).join(", ")}
            </span>
          )}
        </p>
      )}
    </li>
  );
}

const FOLLOW_UP_GROUPS = [
  { value: "owner", label: "Owner" },
  { value: "when", label: "When" },
  { value: "status", label: "Status" },
];
const NOT_SET = "Not set";
const factOf = (r: ModelRow, label: string) => r.facts.find((f) => f.label === label)?.value;
const rowKey = (r: ModelRow) => `${r.ref.notePath}#${r.ref.fragment}`;
const isOverdue = (r: ModelRow) => r.facts.some((f) => f.tone === "risk");
const byDue = (a: ModelRow, b: ModelRow) =>
  (factOf(a, "due") ?? "9999").localeCompare(factOf(b, "due") ?? "9999") ||
  (a.headline ?? a.title).localeCompare(b.headline ?? b.title);

/** Follow-ups as a working list: what is overdue, what is due today, then the rest in groups.
 * The owner filter is the caller's when it passes `owner` and `onOwner` (to keep it in a link);
 * otherwise the list keeps it. */
export function FollowUps({
  rows,
  owner: fixed,
  onOwner,
}: {
  rows: ModelRow[];
  owner?: string;
  onOwner?: (owner: string) => void;
}) {
  const [group, setGroup] = useState("owner");
  const [own, setOwn] = useState("");
  const [late, setLate] = useState(false);
  const owner = fixed ?? own;
  const ownerOf = (r: ModelRow) => factOf(r, "owner") ?? NOT_SET;
  const owners = [...new Set(rows.map(ownerOf))].sort(
    (a, b) => Number(a === NOT_SET) - Number(b === NOT_SET) || a.localeCompare(b),
  );
  const mine = owner ? rows.filter((r) => ownerOf(r) === owner) : rows;
  const overdue = mine.filter(isOverdue).sort(byDue);
  const now = today();
  const dueToday = late
    ? []
    : mine
        .filter(
          (r) =>
            !isOverdue(r) &&
            factOf(r, "due") === now &&
            isOpenFollowUpStatus(r.status),
        )
        .sort(byDue);
  const lead = new Set([...overdue, ...dueToday]);
  const rest = late ? [] : mine.filter((r) => !lead.has(r));

  // A fact every row shares says nothing; nor does the one a group's heading already gives.
  const same = new Set<string>();
  if (mine.length > 1) {
    for (const label of new Set(mine.flatMap((r) => r.facts.map((f) => f.label))))
      if (new Set(mine.map((r) => factOf(r, label))).size === 1) same.add(label);
    if (new Set(mine.map((r) => r.status)).size === 1) same.add("status");
  }
  const inGroup = new Set([...same, ...(group === "status" ? ["status", "triage"] : [group])]);
  const keyOf = (r: ModelRow) =>
    (group === "status"
      ? [r.status, factOf(r, "triage")].filter(Boolean).join(" · ")
      : factOf(r, group)) || NOT_SET;
  const groups = [...new Set(rest.map(keyOf))].sort(
    (a, b) => Number(a === NOT_SET) - Number(b === NOT_SET) || a.localeCompare(b),
  );
  const list = (title: string, items: ModelRow[], omit: Set<string>, caption?: string) => (
    <Section key={title} title={title} count={items.length} caption={caption}>
      {() => (
        <ul className="ak-mlist">
          {items.map((r) => (
            <Row key={rowKey(r)} row={r} omit={omit} />
          ))}
        </ul>
      )}
    </Section>
  );
  return (
    <>
      <div className="ak-filters">
        <Segmented
          label="Group by"
          showLabel
          value={group}
          onChange={setGroup}
          options={FOLLOW_UP_GROUPS}
        />
        {owners.length > 1 && (
          <label className="ak-fu-owner">
            Owner
            <select value={owner} onChange={(e) => (onOwner ?? setOwn)(e.target.value)}>
              <option value="">Everyone ({rows.length})</option>
              {owners.map((o) => (
                <option key={o} value={o}>
                  {o} ({rows.filter((r) => ownerOf(r) === o).length})
                </option>
              ))}
            </select>
          </label>
        )}
        {(late || overdue.length > 0) && (
          <label className="ak-check ak-risk">
            <input type="checkbox" checked={late} onChange={(e) => setLate(e.target.checked)} />{" "}
            {overdue.length} overdue only
          </label>
        )}
      </div>
      {!mine.length && <p className="ak-empty">No follow-ups for this owner.</p>}
      {mine.length > 0 && late && !overdue.length && (
        <p className="ak-empty">No overdue follow-ups for this owner.</p>
      )}
      {overdue.length > 0 && list("Overdue", overdue, same, "Oldest due date first.")}
      {dueToday.length > 0 && list("Due today", dueToday, same)}
      {groups.map((g) => list(g, rest.filter((r) => keyOf(r) === g).sort(byDue), inGroup))}
    </>
  );
}

export function LensTab({ lens, rows }: { lens: Lens; rows: ModelRow[] }) {
  const kinds = [...new Set(rows.map((r) => r.kind))].sort((a, b) => kindOrder(lens, a, b));
  if (!kinds.length)
    return <p className="ak-empty">No {lens.label.toLowerCase()} records match.</p>;
  if (lens.id === "follow-ups") return <FollowUps rows={rows} />;
  return (
    <>
      {kinds.map((kind) => {
        const list = rows.filter((r) => r.kind === kind);
        return (
          <Section key={kind} title={kindLabel(kind)} count={list.length}>
            {() => (
              <ul className="ak-mlist">
                {list.map((r) => (
                  <Row key={`${r.ref.notePath}#${r.ref.fragment}`} row={r} />
                ))}
              </ul>
            )}
          </Section>
        );
      })}
    </>
  );
}
