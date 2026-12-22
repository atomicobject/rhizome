// Follow-ups across the KB views: the one read (owners with their organization, what each
// advances, the passages that close it), and the requests a person can hand an agent.
import { useMemo } from "react";
import { useGraphQL } from "@rhizome/kit";
import { bucketOf, localToday, meetingName, owedLabel, shapeFollowUps, shortDay } from "./lib/follow-ups.ts";
import type { FollowUp, FollowUpsRead, Linked, Owner } from "./lib/follow-ups.ts";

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

const ownerNames = (owners: Owner[]) => owners.map((o) => o.name).join(" and ");
/** A label mid-sentence: "due Dec 7 · 1 day late", keeping month names capitalized. */
const lower = (s: string) => s.charAt(0).toLowerCase() + s.slice(1);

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

/** A follow-up touches a record when it advances it or a passage it cites closes it. */
export const touches = (is: (l: Linked) => boolean) => (f: FollowUp) => f.advances.some(is) || f.closings.some(is);
