import { fireEvent, screen, within } from "@testing-library/react";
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
import { collectionRoutes, renderGroupView } from "./__fixtures__/harness.tsx";

const loadBriefing = () => import("./type-briefing.tsx");

const openType = (type: string, embedded = false) =>
  renderGroupView(loadBriefing, {
    context: { kind: "type", type },
    routes: collectionRoutes(),
    embedded,
  });

const region = (name: string) => screen.findByRole("region", { name });

/** The rows of a block, each as its title and detail. */
const rows = (block: HTMLElement) =>
  [...block.querySelectorAll<HTMLElement>(":scope > ul > .gv-row, :scope .gv-rows > .gv-row")].map(
    (row) => [
      (row.querySelector(".gv-row-name")?.textContent ?? "").replace(/\s+/g, " ").trim(),
      row.querySelector(".gv-row-detail")?.textContent ?? "",
    ],
  );

const titles = (block: HTMLElement) => rows(block).map(([title]) => title);

it("briefs a declared-stage type: findings, unfinished work, stages, flagged values, connections, links in, and guide", async () => {
  await openType("Story");

  expect(await screen.findByRole("heading", { name: "2 findings on 1 record" })).toBeVisible();
  const findings = await region("Findings by record");
  expect(await within(findings).findByText("Notes is missing")).toBeVisible();

  // Every blank next step sits on unfinished work, so nothing folds and the scope cannot change.
  const unfinished = await region("Unfinished work");
  expect(rows(unfinished)).toEqual([
    ["Saved carts", "Payments"],
    ["Gift cards", "Story"],
  ]);
  expect(within(unfinished).queryByRole("button", { name: "Change scope" })).toBeNull();
  expect(unfinished).toHaveTextContent("“Name the next concrete step so the work can move.”");

  expect(titles(await region("Other observations"))).toEqual([
    "1 active item last changed over 30 days ago",
    "1 story has no area",
  ]);
  expect(titles(await region("Recent changes"))[0]).toBe("Checkout redesign");

  const stages = await region("Stories by stage");
  expect(stages).toHaveTextContent("Backlog1Doing2Done1");

  // The other spreads fold below the comp's blocks; the stage bars stand in for the lifecycle.
  const composition = await region("Composition");
  expect(composition.querySelector(".gv-spread")).toBeNull();
  fireEvent.click(within(composition).getByRole("button", { name: "Show" }));
  expect(within(composition).getByRole("heading", { name: /^Health/ })).toBeVisible();
  expect(within(composition).queryByRole("heading", { name: /^Stage/ })).toBeNull();

  // Every record in an active stage stays listed, under the main blocks.
  expect(titles(await region("Active work"))).toEqual(["Checkout redesign", "Saved carts"]);

  const degraded = await region("Degraded health");
  expect(rows(degraded)).toEqual([["Checkout redesign", "Doing · Payments"]]);

  // Each people, relation, and reverse field: how many records fill it.
  const connections = await region("Connections");
  expect(connections).toHaveTextContent(
    "Owner assigned1 of 4Area linked3 of 4Blocked by linked1 of 4Meeting linked2 of 4",
  );
  fireEvent.click(within(connections).getByRole("button", { name: "See all" }));
  expect(connections).toHaveTextContent("Ada Lovelace");

  const linked = await region("Linked from outside");
  expect(
    [...linked.querySelectorAll(".gv-outside-totals > span > span")].map(
      (label) => label.textContent,
    ),
  ).toEqual(["Person", "Area", "Untyped note"]);

  const guide = await region("Guide");
  expect(within(guide).getByRole("button", { name: "Planning guide" })).toBeVisible();
  expect(within(guide).getByRole("button", { name: "Triage · Table" })).toBeVisible();
});

it("splits blanks on finished work from unfinished work by lifecycle stage", async () => {
  await renderGroupView(loadBriefing, {
    context: { kind: "interface", interface: "Work" },
    routes: collectionRoutes(),
  });

  const unfinished = await region("Unfinished work");
  expect(titles(unfinished)).toEqual(["Saved carts", "Gift cards", "Done 1"]);
  expect(within(unfinished).queryByRole("button", { name: "Login loop" })).toBeNull();

  fireEvent.click(within(unfinished).getByRole("button", { name: "Show 1" }));
  expect(within(unfinished).getByRole("button", { name: "Login loop" })).toBeVisible();

  fireEvent.click(within(unfinished).getByRole("button", { name: "Change scope" }));
  const all = await region("Blank next step");
  expect(titles(all)).toEqual(["Saved carts", "Gift cards", "Login loop"]);

  expect(titles(await region("Other observations"))).toContain(
    "2 work items have no linked meeting",
  );
  expect(await region("Work item types")).toHaveTextContent("Story 4 · Bug 2");
  expect(await region("Blocked work")).toHaveTextContent("Tax rounding");
});

it("leads with a blank field when nothing has findings, and keeps the spread without stages", async () => {
  const { posted } = await openType("Area", true);

  expect(
    await screen.findByRole("heading", { name: "1 of 6 areas has no category" }),
  ).toBeVisible();
  expect(document.querySelector(".gv-reading p")).toHaveTextContent("The other five have one.");
  expect(titles(await region("Blank category"))).toEqual(["Loop A"]);
  expect(
    within(await region("Composition")).getByRole("heading", { name: "Category category" }),
  ).toBeVisible();
  expect(screen.queryByRole("region", { name: "Unfinished work" })).toBeNull();

  // The Table opens at the records the lead lists, for this visit only.
  fireEvent.click(screen.getByRole("button", { name: "Open this one in Table" }));
  expect(posted.at(-1)).toMatchObject({
    type: OPEN_VIEW_MESSAGE,
    context: { kind: "type", type: "Area" },
    params: { records: expect.stringMatching(/\.md$/) },
  });
});

it("opens the whole Table when the lead lists an embedded record", async () => {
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

  const { posted } = await renderGroupView(loadBriefing, {
    context: { kind: "type", type: "Area" },
    routes: collectionRoutes({ "POST /api/v1/graphql": () => jsonReply({ data }) }),
    embedded: true,
  });

  // Its note path would also match the records embedded beside it.
  fireEvent.click(await screen.findByRole("button", { name: "Open areas in Table" }));
  expect(posted.at(-1)).toMatchObject({
    type: OPEN_VIEW_MESSAGE,
    context: { kind: "type", type: "Area" },
  });
  expect(posted.at(-1)).not.toHaveProperty("params.records");
});

it("says nothing needs attention for a clean type with a lifecycle but no active stage", async () => {
  await openType("Memo");

  expect(await screen.findByRole("heading", { name: "Nothing needs attention" })).toBeVisible();
  expect(await region("Library memos by stage")).toHaveTextContent("Draft1Filed1");
  expect(screen.queryByRole("region", { name: "Unfinished work" })).toBeNull();
  expect(screen.queryByText(/has no active stage/)).toBeNull();
});

it("charts a dated type's primary date by month and folds a burst of changes", async () => {
  await openType("Meeting");

  const spread = await region("Composition");

  expect(
    within(spread).getByRole("img", {
      name: "Date per month, Aug 2026 to Oct 2026: busiest Sep 2026 with 2",
    }),
  ).toBeVisible();
  expect(within(spread).getByText("1 undated")).toBeVisible();

  const changes = await region("Recent changes");
  expect(rows(changes)[0]).toEqual(["4 notes changed together", "4 meetings"]);
  fireEvent.click(within(changes).getByRole("button", { name: "Show the 4 notes" }));
  expect(within(changes).getByRole("button", { name: "Planning" })).toBeVisible();

  expect(await region("Connections")).toHaveTextContent("Attendees assigned4 of 5");
});

it("opens both records of a two-record observation, and notes from the guide", async () => {
  const { posted } = await renderGroupView(loadBriefing, {
    context: { kind: "interface", interface: "Work" },
    routes: collectionRoutes(),
    embedded: true,
  });

  const observations = await region("Other observations");

  const meetings = [...observations.querySelectorAll<HTMLElement>(".gv-row")].find((row) =>
    row.textContent?.includes("no linked meeting"),
  );

  if (!meetings) throw new Error("no linked-meeting row");
  fireEvent.click(within(meetings).getByRole("button", { name: "View both" }));
  // The first opens beside, so this frame stays to send the second, which takes focus.
  expect(
    posted
      .filter((message) => message.type === OPEN_NODE_MESSAGE)
      .map((message) => [isJsonObject(message.ref) && message.ref.notePath, message.beside]),
  ).toEqual([
    ["work/gift-cards.md", true],
    [expect.stringMatching(/wishlist/), undefined],
  ]);

  fireEvent.click(within(await region("Guide")).getByRole("button", { name: "Planning guide" }));
  expect(posted.at(-1)).toMatchObject({ type: OPEN_NOTE_MESSAGE, path: PLANNING_GUIDE });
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

  fireEvent.click(
    within(await region("Unfinished work")).getByRole("button", { name: "Saved carts" }),
  );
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

  expect(
    await screen.findByRole("heading", { name: "1 of 2 library memos has no related" }),
  ).toBeVisible();
  expect(titles(await region("Blank related"))).toEqual(["Naming memo"]);
  expect(screen.queryByRole("region", { name: "Unfinished work" })).toBeNull();
});

it("does not say every record is filled when blanks remain on finished ones", async () => {
  await renderGroupView(loadBriefing, {
    context: { kind: "type", type: "Memo" },
    routes: memoRoutes(true),
  });

  expect(await screen.findByRole("heading", { name: "Nothing needs attention" })).toBeVisible();
  expect(document.querySelector(".gv-reading p")).toHaveTextContent(
    "No validation issues. Every unfinished library memo fills its key fields; the blanks left on finished ones are listed below.",
  );
  expect(titles(await region("Other observations"))).toEqual(["1 library memo has no related"]);
});

it("never calls a type clean from a stale validation run", async () => {
  await renderGroupView(loadBriefing, {
    context: { kind: "type", type: "Memo" },
    routes: memoRoutes(true, "stale"),
  });

  expect(await screen.findByRole("heading", { name: "Validation out of date" })).toBeVisible();
  expect(screen.queryByText(/^No validation issues/)).toBeNull();
  expect(screen.queryByRole("heading", { name: "Nothing needs attention" })).toBeNull();
});

/** Memo with more records than one read takes, all filled, and the type's whole issue count. */
function truncatedMemoRoutes(typeIssues: number, blankNewest = false) {
  // SAFETY: the fixture's Memo list is an array of record objects with a ref object.
  const [memo] = COLLECTION_DATA.Memo as JsonObject[];
  // SAFETY: every fixture record carries a ref object.
  const ref = memo.ref as JsonObject;

  const memos: JsonObject[] = Array.from({ length: RECORD_CAP + 1 }, (_, index) => ({
    ...memo,
    path: `memos/memo-${index}.md`,
    title: `Memo ${index}`,
    ref: { ...ref, notePath: `memos/memo-${index}.md` },
  }));

  if (blankNewest) memos[0].related = [];

  return {
    ...(blankNewest ? memoRoutes(false) : collectionRoutes()),
    "POST /api/v1/graphql": () => jsonReply({ data: { ...COLLECTION_DATA, Memo: memos } }),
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
  };
}

it("says which records a truncated read checked, never that every one is filled", async () => {
  await renderGroupView(loadBriefing, {
    context: { kind: "type", type: "Memo" },
    routes: truncatedMemoRoutes(0),
  });

  expect(await screen.findByRole("heading", { name: "Nothing needs attention" })).toBeVisible();
  expect(document.querySelector(".gv-reading p")).toHaveTextContent(
    `No validation issues. Each of the ${RECORD_CAP} most recently changed library memos fills its key fields; older ones were not read.`,
  );
  expect(screen.queryByText(/Every library memo/)).toBeNull();
});

it("takes a truncated type's issue count from validation, not from the records it read", async () => {
  const { posted } = await renderGroupView(loadBriefing, {
    context: { kind: "type", type: "Memo" },
    routes: truncatedMemoRoutes(2),
    embedded: true,
  });

  expect(
    await screen.findByRole("heading", { name: "2 validation issues on older library memos" }),
  ).toBeVisible();
  expect(screen.queryByText("No validation issues")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Inspect all 2" }));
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

  expect(
    await screen.findByRole("heading", {
      name: `1 of the latest ${RECORD_CAP} library memos has no related`,
    }),
  ).toBeVisible();
  expect(document.querySelector(".gv-reading p")).toHaveTextContent(
    `Only the ${RECORD_CAP} most recently changed library memos were read.`,
  );
});
