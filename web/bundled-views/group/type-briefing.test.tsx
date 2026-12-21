import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";

import {
  OPEN_ISSUES_MESSAGE,
  OPEN_NODE_MESSAGE,
  OPEN_NOTE_MESSAGE,
  OPEN_VIEW_MESSAGE,
} from "../../src/lib/customViewMessages";
import { isJsonObject } from "../../src/api/parse";
import { jsonReply } from "../../src/test/fakeFetch";
import { RECORD_CAP, type JsonObject } from "./api.ts";
import { COLLECTION_DATA } from "./__fixtures__/collections";
import { COLLECTION_DOCS } from "./__fixtures__/collections";
import { PLANNING_GUIDE } from "./__fixtures__/groups.ts";
import { VALIDATION_ENVELOPE } from "./__fixtures__/aggregate.ts";
import {
  answer,
  collectionRoutes,
  detail,
  leaf,
  listed,
  open,
  renderGroupView,
  row,
  under,
} from "./__fixtures__/harness.tsx";

const loadBriefing = () => import("./type-briefing.tsx");

const openType = (type: string, embedded = false) =>
  renderGroupView(loadBriefing, {
    context: { kind: "type", type },
    routes: collectionRoutes(),
    embedded,
  });

const openWork = (embedded = false) =>
  renderGroupView(loadBriefing, {
    context: { kind: "interface", interface: "Work" },
    routes: collectionRoutes(),
    embedded,
  });

/** Every band's rows as `[title, detail]`, by the band's heading without its count. */
const details = (heading: string) =>
  under(heading)?.map((title) => [title, detail(row(title, heading))]);

const items = () =>
  within(leaf())
    .getAllByRole("listitem")
    .map((item) => item.textContent);

it("briefs a declared-stage type: findings, blanks, flagged values, active work, connections, and guide", async () => {
  await openType("Story");

  expect(answer()).toBe("2 findings on 1 record. Gift cards has two validation issues.");
  expect(listed().map(([title]) => title)).toEqual([
    "Needs a look 1",
    "Unfinished, with no next step 2",
    "Degraded health 1",
    "Active 2",
    "Recently changed 1",
    "When you have time",
    "How they connect",
    "About stories",
    "What each one records 9",
  ]);
  expect(await within(leaf()).findByText("Notes is missing")).toBeVisible();

  // Every blank next step sits on unfinished work, so there is no finished band beside it.
  expect(details("Unfinished, with no next step")).toEqual([
    ["Saved carts", "Payments"],
    ["Gift cards", ""],
  ]);
  expect(open("Saved carts", "Unfinished, with no next step")).toHaveTextContent(
    "No next step“Name the next concrete step so the work can move.” Fill it in, and the record leaves this list.",
  );
  expect(under("When you have time")).toEqual(["1 story has no area"]);

  // Every record in an active stage stays listed; the quiet one says so in gold.
  expect(under("Active")).toEqual(["Checkout redesign", "Saved carts"]);
  expect(
    within(row("Saved carts", "Active")).getByTitle("unchanged for over 30 days"),
  ).toBeVisible();

  expect(details("Degraded health")).toEqual([["Checkout redesign", "Payments"]]);
  expect(open("Checkout redesign", "Degraded health")).toHaveTextContent("Health is degraded");
});

it("says how a type's records spread and connect, with what is behind each figure", async () => {
  await openType("Story");

  expect(details("About stories")).toEqual([
    ["Stages", "1 backlog, 2 doing and 1 done"],
    ["Health", "1 OK, 1 degraded and 2 blank"],
    ["Kind", "3 feature and 1 chore"],
    ["Planning guide", "How planning records fit together."],
    ["Triage · Table", "Stories nobody has sized."],
  ]);

  // Each people, relation, and reverse field: how many records fill it.
  expect(details("How they connect")).toEqual([
    ["Owner", "On 1 of 4 stories"],
    ["Area", "On 3 of 4 stories, most often Payments"],
    ["Blocked by", "On 1 of 4 stories"],
    ["Meetings", "Linked to 2 of 4 stories"],
    ["3 other notes link to these stories", "1 person, 1 area and 1 untyped note"],
  ]);
  open("Owner");
  expect(within(leaf()).getByRole("link", { name: "Ada Lovelace" })).toBeVisible();
  open("3 other notes link to these stories");
  expect(items()).toHaveLength(3);
});

it("splits blanks on finished work from unfinished work by lifecycle stage", async () => {
  await openWork();

  expect(under("Unfinished, with no next step")).toEqual(["Saved carts", "Gift cards"]);
  // Finished work waits in a closed band, so it never reads as something to do.
  expect(under("Done, with no next step")).toEqual([]);
  fireEvent.click(screen.getByRole("button", { name: /^Done, with no next step/ }));
  await waitFor(() => expect(under("Done, with no next step")).toEqual(["Login loop"]));

  expect(under("When you have time")).toContain("2 work items have no linked meeting");
  expect(details("About work items")?.[0]).toEqual(["Types", "4 stories and 2 bugs"]);
  expect(under("Blocked")).toEqual(["Tax rounding"]);
});

it("leads with a blank field when nothing has findings, and opens those records in Table", async () => {
  const { posted } = await openType("Area", true);

  expect(answer()).toContain("1 of 6 areas has no category. The other five have one.");
  expect(listed()[0]).toEqual(["No category 1", "Loop A"]);
  expect(details("About areas")?.[0]).toEqual(["Category", "4 product, 1 platform and 1 blank"]);

  // The Table opens at the records the lead lists, for this visit only.
  fireEvent.click(screen.getByRole("button", { name: "Open this one in Table" }));
  expect(posted.at(-1)).toMatchObject({
    type: OPEN_VIEW_MESSAGE,
    context: { kind: "type", type: "Area" },
    params: { records: expect.stringMatching(/\.md$/) },
  });
});

it("offers no Table for an embedded record, whose note path would match its neighbors", async () => {
  const areas = COLLECTION_DATA.Area;

  const data = {
    ...COLLECTION_DATA,
    Area: Array.isArray(areas)
      ? areas.map((row) =>
          isJsonObject(row) && row.title === "Loop A"
            ? {
                ...row,
                ref: { kind: "EMBEDDED", notePath: "areas.md", nodeId: "loop-a", typeName: "Area" },
                path: "areas.md",
              }
            : row,
        )
      : [],
  };

  await renderGroupView(loadBriefing, {
    context: { kind: "type", type: "Area" },
    routes: collectionRoutes({ "POST /api/v1/graphql": () => jsonReply({ data }) }),
    embedded: true,
  });

  expect(answer()).toContain("1 of 6 areas has no category.");
  expect(screen.queryByRole("button", { name: /in Table/ })).toBeNull();
});

it("says nothing needs attention for a clean type with a lifecycle but no active stage", async () => {
  await openType("Memo");

  await waitFor(() =>
    expect(answer()).toContain(
      "Nothing needs attention. 2 library memos checked 2 hours ago. 1 draft and 1 filed.",
    ),
  );
  // What changed leads, since nothing is flagged or active.
  expect(listed()[0]).toEqual(["Recently changed 2", "Style memo", "Naming memo"]);
  expect(under("About library memos")).toContain("Library memos are never listed as active");
});

it("charts a dated type's primary date by month and folds records saved together", async () => {
  await openType("Meeting");

  open("Date by month");
  expect(
    within(leaf()).getByRole("img", {
      name: "Date per month, Aug 2026 to Oct 2026: the most, 2, in Sep 2026",
    }),
  ).toBeVisible();
  expect(leaf()).toHaveTextContent("1 with no date");

  expect(details("Recently changed")).toEqual([
    ["4 notes saved together", "Planning, Retro and 2 more"],
  ]);
  open("4 notes saved together");
  expect(within(leaf()).getByRole("link", { name: "Planning" })).toBeVisible();

  expect(details("How they connect")?.[0]).toEqual([
    "Attendees",
    "On 4 of 5 meetings, most often Ada Lovelace",
  ]);
});

it("lists an optional check's records on the leaf, and opens the guide", async () => {
  const { posted } = await openWork(true);

  open("2 work items have no linked meeting");
  expect(items()).toEqual([
    expect.stringContaining("Gift cards"),
    expect.stringContaining("Wishlist"),
  ]);
  fireEvent.click(within(leaf()).getByRole("button", { name: /^Open these 2 in Table/ }));
  expect(posted.at(-1)).toMatchObject({
    type: OPEN_VIEW_MESSAGE,
    params: { records: expect.stringMatching(/gift-cards\.md/) },
  });

  open("Planning guide");
  fireEvent.click(within(leaf()).getByRole("button", { name: /^Open/ }));
  expect(posted.at(-1)).toMatchObject({ type: OPEN_NOTE_MESSAGE, path: PLANNING_GUIDE });
});

it("says what a type with no records is for, and claims nothing about it", async () => {
  await renderGroupView(loadBriefing, {
    context: { kind: "type", type: "Memo" },
    routes: collectionRoutes({
      "POST /api/v1/graphql": () => jsonReply({ data: { ...COLLECTION_DATA, Memo: [] } }),
    }),
  });

  expect(answer()).toContain("No library memos yet.");
  expect(document.querySelector("main")).not.toHaveTextContent(/needs attention|issues|checked/);
  expect(listed()).toEqual([["What each one records 3", "Summary", "Memo status", "Related"]]);
});

it("says which type it could not find", async () => {
  await openType("Gone");

  expect(await screen.findByText("No type or interface named Gone in navigation.")).toBeVisible();
});

it("opens the embedded identity from an unchanged record link", async () => {
  const ref = {
    kind: "EMBEDDED",
    notePath: "work/items.md",
    nodeId: "saved-carts",
    fragment: "^saved-carts",
    typeName: "Story",
  };

  const stories = COLLECTION_DATA.Story;

  const data = {
    ...COLLECTION_DATA,
    Story: Array.isArray(stories)
      ? stories.map((row) =>
          isJsonObject(row) && row.title === "Saved carts"
            ? { ...row, ref, path: ref.notePath }
            : row,
        )
      : [],
  };

  const { posted } = await renderGroupView(loadBriefing, {
    context: { kind: "type", type: "Story" },
    routes: collectionRoutes({ "POST /api/v1/graphql": () => jsonReply({ data }) }),
    embedded: true,
  });

  open("Saved carts", "Unfinished, with no next step");
  fireEvent.click(within(leaf()).getByRole("link", { name: "Saved carts" }));
  expect(posted.at(-1)).toMatchObject({ type: OPEN_NODE_MESSAGE, ref });
});

/** Memos whose `related` links are a key gap field, and whose `filed` stage is declared or not. */
function memoRoutes(declared: boolean, health = "current_clean") {
  const memo = structuredClone(COLLECTION_DOCS.Memo);

  if (memo.profile) memo.profile.gapFields = ["related"];

  for (const field of memo.fields)
    for (const value of field.enum?.values ?? [])
      if (value.name === "filed") value.stageDeclared = declared;

  return collectionRoutes({
    "GET /api/v1/ontology/types/Memo": () => jsonReply({ type: memo, count: 0 }),
    "GET /api/v2/validate": () => jsonReply({ ...VALIDATION_ENVELOPE, health }),
  });
}

it("never hides a blank on a record whose finished stage is only inferred", async () => {
  // Naming memo is filed, which the schema's tones only suggest is dropped.
  await renderGroupView(loadBriefing, {
    context: { kind: "type", type: "Memo" },
    routes: memoRoutes(false),
  });

  expect(answer()).toContain("1 of 2 library memos has no related.");
  expect(under("No related")).toEqual(["Naming memo"]);
  expect(listed().some(([title]) => title.startsWith("Unfinished"))).toBe(false);
});

it("does not say every record is filled when blanks remain on finished ones", async () => {
  await renderGroupView(loadBriefing, {
    context: { kind: "type", type: "Memo" },
    routes: memoRoutes(true),
  });

  expect(answer()).toContain("Nothing needs attention.");
  expect(answer()).not.toContain("No key field is blank");
  expect(under("When you have time")).toEqual(["1 library memo has no related"]);
});

it("says no key field is blank only when every record was read and fills them", async () => {
  await renderGroupView(loadBriefing, {
    context: { kind: "type", type: "Memo" },
    routes: { ...memoRoutes(true), ...filledMemos(2) },
  });

  expect(answer()).toContain("No key field is blank.");
});

it("never calls a type clean from a stale validation run", async () => {
  await renderGroupView(loadBriefing, {
    context: { kind: "type", type: "Memo" },
    routes: memoRoutes(true, "stale"),
  });

  expect(answer()).toContain("Validation is out of date.");
  expect(answer()).not.toContain("Nothing needs attention");
});

/** `count` memos that fill their key field, but the newest when it is `blank`. */
function filledMemos(count: number, blankNewest = false) {
  // SAFETY: the fixture's Memo list is an array of record objects with a ref object.
  const [memo] = COLLECTION_DATA.Memo as JsonObject[];
  // SAFETY: every fixture record carries a ref object.
  const ref = memo.ref as JsonObject;

  const memos: JsonObject[] = Array.from({ length: count }, (_, index) => ({
    ...memo,
    path: `memos/memo-${index}.md`,
    title: `Memo ${index}`,
    ref: { ...ref, notePath: `memos/memo-${index}.md` },
  }));

  if (blankNewest) memos[0].related = [];

  return {
    "POST /api/v1/graphql": () => jsonReply({ data: { ...COLLECTION_DATA, Memo: memos } }),
  };
}

/** Memo with more records than one read takes, and the type's whole issue count. */
const truncatedMemoRoutes = (typeIssues: number, blankNewest = false) => ({
  ...memoRoutes(!blankNewest),
  ...filledMemos(RECORD_CAP + 1, blankNewest),
  "POST /api/v1/validation/summaries": () =>
    jsonReply({
      generation: 3,
      summaries: [
        {
          scope: { kind: "type", key: "Memo" },
          issueCount: typeIssues,
          affectedFileCount: typeIssues,
          affectedNoteCount: typeIssues,
          repairActionCount: 0,
        },
      ],
    }),
});

it("says which records a truncated read checked, never that every one is filled", async () => {
  await renderGroupView(loadBriefing, {
    context: { kind: "type", type: "Memo" },
    routes: truncatedMemoRoutes(0),
  });

  await waitFor(() => expect(answer()).toContain("Nothing needs attention."));
  expect(answer()).toContain(`Most recently changed ${RECORD_CAP} library memos checked`);
  expect(answer()).not.toContain("No key field is blank");
  expect(document.querySelector("main")).toHaveTextContent(
    `Showing the ${RECORD_CAP} most recently changed records of each type; Library memos have more.`,
  );
});

it("takes a truncated type's issue count from validation, not from the records it read", async () => {
  const { posted } = await renderGroupView(loadBriefing, {
    context: { kind: "type", type: "Memo" },
    routes: truncatedMemoRoutes(2),
    embedded: true,
  });

  await waitFor(() => expect(answer()).toContain("2 validation issues on older library memos."));
  expect(answer()).not.toContain("Nothing needs attention");
  fireEvent.click(screen.getByRole("button", { name: "See all 2 in Problems" }));
  expect(posted.at(-1)).toEqual({
    type: OPEN_ISSUES_MESSAGE,
    scope: { kind: "type", key: "Memo" },
  });
});

it("counts a truncated type's blanks only among the records it read", async () => {
  await renderGroupView(loadBriefing, {
    context: { kind: "type", type: "Memo" },
    routes: truncatedMemoRoutes(0, true),
  });

  expect(answer()).toContain(`1 of the latest ${RECORD_CAP} library memos has no related.`);
  expect(answer()).toContain(
    `Only the ${RECORD_CAP} most recently changed library memos were read.`,
  );
});
