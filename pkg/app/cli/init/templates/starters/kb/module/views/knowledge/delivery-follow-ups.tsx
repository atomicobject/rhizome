// Delivery's Follow-ups tab: who owes what by when. Each organization's load first, then the open
// follow-ups by when they are owed (or by owner), closed ones folded away below. Overdue is
// computed from today's date; the view writes nothing.
import { useState } from "react";
import { Section, Segmented, usePageNavigation, useViewParams, useViewPreference } from "@rhizome/kit";
import type { ViewParamValue } from "@rhizome/kit";
import { BUCKETS, bucketOf, byOwed, isOpen, orgShort, sidesOf } from "./lib/follow-ups.ts";
import type { FollowUp, Owner, Side } from "./lib/follow-ups.ts";
import { FollowUpRow, REQUESTS } from "./follow-ups.tsx";
import { ChatAction } from "./chat-action.tsx";
import { ListLink } from "./site/data.tsx";

type Group = "date" | "owner";
const isGroup = (v: unknown): v is Group => v === "date" || v === "owner";
/** The `owner` param names an actor, or a whole organization as `org:<id>`. */
const ORG = "org:";

/** An organization's open count as a link that filters the tab to it; the picked one clears the
 * filter. Per-person counts live in the "Owed by" menu. */
function SideLine({ side, picked, params, onClear }: { side: Side; picked: boolean; params: Record<string, ViewParamValue>; onClear: () => void }) {
  const head = (
    <>
      <b>{side.open}</b>
      <span>owed by {orgShort(side.name)}</span>
    </>
  );
  return (
    <div className={picked ? "ak-fu-side-sum is-picked" : "ak-fu-side-sum"}>
      <dt>
        {picked ? (
          <button type="button" className="ak-fu-sidebtn" onClick={onClear} aria-pressed title="Show everyone">
            {head}
          </button>
        ) : (
          <ListLink view="kb.delivery" params={{ ...params, owner: `${ORG}${side.id}` }} className="ak-fu-sidebtn" label={`Show what ${side.name} owes`}>
            {head}
          </ListLink>
        )}
      </dt>
      <dd>
        {side.overdue > 0 ? <span className="ak-fu-risk">{side.overdue} overdue</span> : "none overdue"}
        {side.week > 0 && `, ${side.week} due this week`}
      </dd>
      {picked && <dd className="ak-fu-faint">Showing only these. Click again for everyone.</dd>}
    </div>
  );
}

function OwnerGroup({ owner, rows, today }: { owner: Owner; rows: FollowUp[]; today: string }) {
  const open = rows.filter(isOpen);
  return (
    <Section
      title={
        <span className="ak-fu-grouphead">
          {owner.name}
          <span className="ak-fu-org">{orgShort(owner.orgName)}</span>
        </span>
      }
      count={open.length}
      controls={
        open.length > 0 ? (
          <ChatAction label="Draft reminder" prompt={REQUESTS.remindOwner(owner, open, today)} />
        ) : undefined
      }
    >
      {() => (
        <ul className="ak-fu-list">
          {open.map((f) => (
            <FollowUpRow key={f.id} f={f} today={today} owner={f.owners.length > 1} />
          ))}
        </ul>
      )}
    </Section>
  );
}

export function FollowUpsTab({ list, today }: { list: FollowUp[]; today: string }) {
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const group = useViewPreference<Group>("followUpsGroup", { defaultValue: "date", validate: isGroup });
  const [showClosed, setShowClosed] = useState(false);
  const sides = sidesOf(list, today);
  const owns = (o: Owner, id: string) => (id.startsWith(ORG) ? o.orgId === id.slice(ORG.length) : o.id === id);
  const asked = typeof params.owner === "string" ? params.owner : "";
  // An owner left in the URL from another product owes nothing here, so it filters nothing.
  const who = asked && list.some((f) => f.owners.some((o) => owns(o, asked))) ? asked : "";
  const picked = (f: FollowUp) => !who || f.owners.some((o) => owns(o, who));
  const shown = list.filter(picked).sort(byOwed(today));
  const open = shown.filter(isOpen),
    closed = shown.filter((f) => !isOpen(f));
  if (!list.length) return <p className="ak-empty">No follow-ups are recorded for this product.</p>;
  const owners = new Map<string, { owner: Owner; rows: FollowUp[] }>();
  for (const f of open)
    for (const o of f.owners)
      if (!who || owns(o, who)) {
        const g = owners.get(o.id) ?? { owner: o, rows: [] };
        g.rows.push(f);
        owners.set(o.id, g);
      }
  return (
    <>
      <dl className="ak-fu-sides" aria-label="Open follow-ups by organization">
        {sides.map((s) => (
          <SideLine key={s.id} side={s} picked={who === `${ORG}${s.id}`} params={params} onClear={() => setViewParams({ owner: null })} />
        ))}
      </dl>
      <div className="ak-fu-controls">
        <label className="ak-fu-owner">
          Owed by
          <select value={who} onChange={(e) => setViewParams({ owner: e.target.value || null })}>
            <option value="">Everyone</option>
            {sides.map((s) => (
              <optgroup key={s.id} label={s.name}>
                <option value={`${ORG}${s.id}`}>All of {orgShort(s.name)}</option>
                {s.owners.map((o) => (
                  <option key={o.owner.id} value={o.owner.id}>
                    {o.owner.name}
                    {o.open ? ` (${o.open})` : ""}
                  </option>
                ))}
              </optgroup>
            ))}
          </select>
        </label>
        <Segmented
          label="Group"
          value={group.value}
          onChange={(v) => void group.set(v as Group).catch(() => undefined)}
          options={[
            { value: "date", label: "By when owed" },
            { value: "owner", label: "By owner" },
          ]}
        />
        {open.length > 0 && <ChatAction label="Check what is done" prompt={REQUESTS.sweep(open, today)} />}
      </div>
      {!open.length && <p className="ak-empty">Nothing open{who ? " for this owner" : ""}.</p>}
      {group.value === "owner"
        ? [...owners.values()]
            .sort((a, b) => b.rows.length - a.rows.length || a.owner.name.localeCompare(b.owner.name))
            .map((g) => <OwnerGroup key={g.owner.id} owner={g.owner} rows={g.rows} today={today} />)
        : BUCKETS.map((b) => {
            const rows = open.filter((f) => bucketOf(f, today) === b.id);
            return rows.length ? (
              <Section key={b.id} title={b.label} count={rows.length} caption={b.caption || undefined}>
                {() => (
                  <ul className="ak-fu-list">
                    {rows.map((f) => (
                      <FollowUpRow key={f.id} f={f} today={today} calm={b.id === "overdue"} />
                    ))}
                  </ul>
                )}
              </Section>
            ) : null;
          })}
      {closed.length > 0 && (
        <details className="ak-fu-closed" open={showClosed} onToggle={(e) => setShowClosed(e.currentTarget.open)}>
          <summary>
            Done and dropped <span className="ak-fu-count">{closed.length}</span>
          </summary>
          {showClosed && (
            <ul className="ak-fu-list">
              {closed.map((f) => (
                <FollowUpRow key={f.id} f={f} today={today} />
              ))}
            </ul>
          )}
        </details>
      )}
    </>
  );
}
