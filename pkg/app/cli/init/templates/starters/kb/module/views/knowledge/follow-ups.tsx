// Follow-ups across the KB views: the one read (owners with their organization, what each
// advances, the passages that close it), a follow-up as a list row, the compact list record pages
// show for the follow-ups touching them, and the requests a person can hand an agent.
import { useMemo } from "react";
import type { ReactNode } from "react";
import { NodeLink, useGraphQL } from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { bucketOf, byOwed, isOpen, localToday, meetingName, orgShort, owedLabel, shapeFollowUps, shortDay } from "./lib/follow-ups.ts";
import type { FollowUp, FollowUpsRead, Linked, Owner, Ref } from "./lib/follow-ups.ts";
import { ChatAction } from "./chat-action.tsx";
import "./follow-ups.css";

/** Every follow-up, the relations that close them, and the sources they cite, in one read. */
export function useFollowUps() {
  const query = useGraphQL<FollowUpsRead>(`{
  followUps: kbClaim(first: 2000, filters: [{ field: "kind", op: in, values: ["follow-up"] }]) {
    ref { notePath kind fragment nodeId typeName }
    kbId headline statement status due when closedOn ticket legacyIds validFrom products
    provenanceSource passageLocator provenanceSpeaker provenanceSpeakerRole evidenceIds
    owner { kbId name subkind tags ref { notePath kind fragment nodeId typeName } organization { kbId name tags } }
    subjects {
      kbId __typename
      ... on Assertion { headline kind status ref { notePath kind fragment nodeId typeName } }
      ... on KbClaim { headline kind subkind status ref { notePath kind fragment nodeId typeName } }
      ... on KbItem { name kind status ref { notePath kind fragment nodeId typeName } }
    }
  }
  closings: kbClaim(first: 2000, filters: [{ field: "predicate", op: in, values: ["resolves"] }]) {
    kbId headline objectIds
    subjects {
      kbId __typename
      ... on Assertion { headline kind provenanceSource provenanceLocator ref { notePath kind fragment nodeId typeName } }
      ... on KbClaim { headline kind provenanceSource passageLocator provenanceSpeaker ref { notePath kind fragment nodeId typeName } }
    }
  }
  source(first: 5000) { kbId title recordedDate path sourcePaths ref { notePath kind fragment nodeId typeName } }
}`);
  const list = useMemo(() => (query.data ? shapeFollowUps(query.data) : undefined), [query.data]);
  return { query, list, today: localToday() };
}

/** A record or note as a link, or its text when it has no node. */
export function Link({ to, children, className = "link-title" }: { to?: Ref; children: ReactNode; className?: string }) {
  if (!to?.notePath || !to.kind) return <span>{children}</span>;
  return (
    <NodeLink node={to as ViewNodeRef} className={className}>
      {children}
    </NodeLink>
  );
}

const ownerNames = (owners: Owner[]) => owners.map((o) => o.name).join(" and ");
/** Owners with their organization: "Sam Lee, Northwind". */
const ownersWithOrg = (owners: Owner[]) => owners.map((o) => `${o.name}, ${orgShort(o.orgName)}`).join(" and ");
/** A label mid-sentence: "due Dec 7 · 1 day late", keeping month names capitalized. */
const lower = (s: string) => s.charAt(0).toLowerCase() + s.slice(1);

/** Where it was promised: "Weekly Check-in, Dec 7". */
export function From({ f }: { f: FollowUp }) {
  if (!f.meeting) return f.promisedOn ? <span>{shortDay(f.promisedOn)}</span> : null;
  return (
    <span>
      <Link to={f.meeting.ref} className="ak-quiet-link">
        {meetingName(f.meeting)}
      </Link>
      {(f.meeting.date || f.promisedOn) && `, ${shortDay(f.meeting.date ?? f.promisedOn)}`}
    </span>
  );
}

// ---- Requests: the view writes nothing; an agent closes a follow-up only on evidence.
const where = (f: FollowUp) =>
  `the follow-up "${f.headline}" (id ${f.id}, in ${f.ref?.notePath ?? "model/delivery/follow-ups.yaml"})`;
const promised = (f: FollowUp) =>
  [f.meeting ? `${meetingName(f.meeting)}${f.meeting.date ? ` on ${shortDay(f.meeting.date)}` : ""}` : f.provenanceSource, f.locator]
    .filter(Boolean)
    .join(", ");

export const REQUESTS = {
  sweep: (open: FollowUp[], today: string) =>
    `Using the kb skill (references/curate.md, "Close Follow-ups on Evidence"), go through the ${open.length} open follow-ups` +
    (open.some((f) => bucketOf(f, today) === "overdue")
      ? `, starting with the overdue ones (${open.filter((f) => bucketOf(f, today) === "overdue").map((f) => f.id).join(", ")})`
      : "") +
    ". For each, look in later Sources for the passage that shows it done or dropped, and close the ones that have one the way that section says. List the rest as still open.",
  close: (f: FollowUp) =>
    `Using the kb skill (references/curate.md, "Close Follow-ups on Evidence"), check whether ${where(f)} is done. ` +
    `It was promised in ${promised(f)}. Look in Sources dated on or after ${f.promisedOn ?? "the day it was promised"} for the passage that shows it done or dropped; on the same day, it must come after the promise. ` +
    "If one does, write the evidence assertion if it is missing, link it with a resolves relation, and then re-send the whole follow-up through kb-graph.mjs apply with its new status and closedOn. " +
    "If none does, say so and leave it open.",
  remind: (f: FollowUp, today: string) =>
    `Draft a short, friendly reminder to ${ownerNames(f.owners)} about ${where(f)}: ${f.statement ?? f.headline} ` +
    `It was promised in ${promised(f)} and is ${lower(owedLabel(f, today).text)}. ` +
    "Quote the promise from the cited lines. Using the kb skill (references/inquire.md §6), first check later Sources for evidence it is already done. Do not send anything.",
  remindOwner: (owner: Owner, list: FollowUp[], today: string) =>
    `Draft a short message to ${owner.name} listing their ${list.length} open follow-up${list.length === 1 ? "" : "s"}, overdue first, each with when it is owed and the meeting it came from: ` +
    list.map((f) => `"${f.headline}" (${f.id}, ${lower(owedLabel(f, today).text)})`).join("; ") +
    ". Using the kb skill (references/inquire.md §6), leave out any a later Source shows done, and say which. Do not send anything.",
};

/** One follow-up: what is owed, who owes it, where it was promised, what it advances, and when it
 * is owed today. A page that already says one of these leaves it out: `owner: false` in a list
 * grouped by owner, `meeting: false` on the meeting's page, `here` for the record being viewed.
 * `calm` drops the red from the owed label where a group heading already says it is overdue. */
export function FollowUpRow({
  f,
  today,
  owner = true,
  meeting = true,
  here,
  calm = false,
}: {
  f: FollowUp;
  today: string;
  owner?: boolean;
  meeting?: boolean;
  here?: (l: Linked) => boolean;
  calm?: boolean;
}) {
  const owed = owedLabel(f, today);
  const [first, ...rest] = here ? f.advances.filter((a) => !here(a)) : f.advances;
  return (
    <li className={`ak-fu-row${isOpen(f) ? "" : " is-closed"}`}>
      <div className="ak-fu-main">
        <Link to={f.ref}>{f.headline}</Link>
        <div className="ak-fu-meta">
          {owner && <span className="ak-fu-who">{ownersWithOrg(f.owners)}</span>}
          {meeting && <From f={f} />}
          {first && (
            <span className="ak-fu-adv">
              Advances{" "}
              <Link to={first.ref} className="ak-quiet-link">
                {first.title}
              </Link>
              {rest.length > 0 && <span className="ak-fu-faint"> and {rest.length} more</span>}
            </span>
          )}
        </div>
      </div>
      <div className="ak-fu-side">
        <span className={owed.risk && !calm ? "ak-fu-when is-risk" : "ak-fu-when"}>{owed.text}</span>
        {isOpen(f) && (
          <ChatAction
            variant="row"
            label="Draft reminder"
            prompt={REQUESTS.remind(f, today)}
            item={{ id: f.id, title: f.headline, task: "Draft reminder", prompt: REQUESTS.remind(f, today) }}
          />
        )}
      </div>
    </li>
  );
}

/** A follow-up touches a record when it advances it or a passage it cites closes it. */
export const touches = (is: (l: Linked) => boolean) => (f: FollowUp) => f.advances.some(is) || f.closings.some(is);

/** The follow-ups touching a record, open first: a compact block for record and note pages.
 * `here` picks out the record being viewed; a meeting's page passes `match` instead. Renders
 * nothing while loading or when none touch it. */
export function RelatedFollowUps({
  here,
  match,
  title = "Follow-ups",
}: {
  here?: (l: Linked) => boolean;
  match?: (f: FollowUp) => boolean;
  title?: string;
}) {
  const { list, today } = useFollowUps();
  const keep = match ?? (here ? touches(here) : () => false);
  const rows = (list ?? []).filter(keep).sort(byOwed(today));
  if (!rows.length) return null;
  const open = rows.filter(isOpen);
  const overdue = open.filter((f) => bucketOf(f, today) === "overdue").length;
  const closed = rows.length - open.length;
  return (
    <section className="ak-fu-related">
      <h2 className="ak-fu-related-h">
        {title}
        <span className="ak-fu-count">{open.length} open</span>
        <span className="ak-fu-related-note">
          {overdue > 0 && <span className="ak-fu-risk">{overdue} overdue</span>}
          {overdue > 0 && closed > 0 && " · "}
          {closed > 0 && `${closed} done or dropped`}
        </span>
      </h2>
      <ul className="ak-fu-list">
        {rows.map((f) => (
          <FollowUpRow key={f.id} f={f} today={today} here={here} meeting={!match} />
        ))}
      </ul>
    </section>
  );
}
