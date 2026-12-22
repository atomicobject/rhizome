import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";

import {
  OPEN_COLLECTION_MESSAGE,
  OPEN_ISSUES_MESSAGE,
  OPEN_NODE_MESSAGE,
  OPEN_NOTE_MESSAGE,
} from "../../src/lib/customViewMessages";
import { deferredReply, jsonReply } from "../../src/test/fakeFetch";
import { isViewNodeRef } from "../../src/views/context";
import { DISPLAY_GROUPS, PATHS, RECORDS_DATA, TYPE_DOCS } from "./__fixtures__/groups.ts";
import {
  groupRoutes,
  leaf,
  leafFact,
  ledgerHeads,
  ledgerLines,
  ledgerRow,
  openRow,
  renderGroupView,
} from "./__fixtures__/harness.tsx";
import { RECORD_CAP, isString } from "./api.ts";
import { SECTION_ROWS } from "./sections.tsx";

const loadSections = () => import("./sections.tsx");

/** The lines under one band, up to the next. */
const linesUnder = (band: string) => {
  const lines = ledgerLines();
  const start = lines.findIndex((line) => isString(line) && line.startsWith(`${band} `));

  if (start < 0) throw new Error(`no band ${band}`);
  const rest = lines.slice(start + 1);
  const end = rest.findIndex((line) => isString(line) && !line.startsWith("Show "));

  return end < 0 ? rest : rest.slice(0, end);
};

const titlesUnder = (band: string) =>
  linesUnder(band).flatMap((line) => (isString(line) ? [] : [line[0]]));

const bandNames = () =>
  screen.getAllByRole("button", { expanded: true }).map((button) => button.textContent);

it("bands each member in Trace column order, most advanced first, with its statuses", async () => {
  await renderGroupView(loadSections);

  // Each band names the columns between.
  expect(ledgerHeads()).toEqual(["Note", "Changed"]);
  expect(bandNames()).toEqual(["Areas 6", "Work items 6", "Releases 2", "Checklists 1"]);

  // A band says which statuses its records hold and what its columns are.
  const lines = ledgerLines();
  expect(lines).toContain("Work items 62 problems, 1 backlog, 2 doing, 1 blocked, 2 doneTypeKind");
  expect(linesUnder("Work items")).toEqual([
    ["Tax rounding", "Bug", "—", "2h"],
    ["Checkout redesign", "Story", "Feature", "1h"],
    ["Saved carts", "Story", "Feature", "40d"],
    ["Gift cards", "Story", "Chore", "3d"],
    ["Login loop", "Bug", "—", "5d"],
    ["Wishlist", "Story", "Feature", "10d"],
  ]);
  // The mark before a title is its status.
  expect(ledgerRow("Tax rounding").querySelector(".rz-gutter-mark")).toHaveTextContent("Blocked");
});

it("answers with what the group holds and its problems, and links its guide", async () => {
  await renderGroupView(loadSections);
  const answer = document.querySelector<HTMLElement>(".rz-answer")!;

  expect(answer).toHaveTextContent(
    "6 areas, 6 work items, 2 releases, and 1 checklist, with 2 problems.",
  );
  expect(within(answer).getByRole("link", { name: "Planning guide" })).toBeVisible();
});

it("nests a hierarchical member's records and keeps a parent cycle finite", async () => {
  await renderGroupView(loadSections);

  expect(titlesUnder("Areas")).toEqual([
    "Platform",
    "Commerce",
    "Payments",
    "Wishlists",
    "Loop B",
    "Loop A",
  ]);
  // Nesting is read out, not only drawn.
  const nested = ["Payments", "Wishlists", "Loop A"].map((title) => ledgerRow(title).textContent);
  expect(nested[0]).toContain("Payments, under Commerce");
  expect(nested[1]).toContain("Wishlists, under Commerce");
  expect(nested[2]).toContain("Loop A, under Loop B");
  expect(ledgerRow("Commerce")).not.toHaveTextContent("under");
});

it("shows only the fields a member's rows fill, and the others in the leaf", async () => {
  await renderGroupView(loadSections);
  const lines = ledgerLines();

  // Two fields at most; Kind and Type leave Next step and Area to the leaf.
  expect(lines).toContain("Releases 21 planned, 1 at riskDateNotes");
  expect(lines).toContain("Checklists 1");
  expect(linesUnder("Checklists")).toEqual([["Fall checklist", "1d"]]);

  openRow("Checkout redesign");
  expect(leaf()).toHaveTextContent("Rebuild checkout around saved payment methods.");
  expect(leafFact("Status")).toBe("Doing");
  expect(leafFact("Next step")).toBe("Review the payment step");
});

it("leaves out a member without records, and drops the group's shared label prefix", async () => {
  const routes = groupRoutes({
    "POST /api/v1/graphql": () => jsonReply({ data: { ...RECORDS_DATA, Memo: [] } }),
    "GET /api/v1/display-groups": () =>
      jsonReply({
        groups: DISPLAY_GROUPS.groups.map((group) => ({
          ...group,
          members: group.members.map((member) =>
            member.name === "Memo" ? { ...member, count: 0 } : member,
          ),
        })),
      }),
  });

  await renderGroupView(loadSections, { group: "Library", routes });

  expect(bandNames()).toEqual(["Glossaries 3"]);
  expect(screen.queryByText(/Memos/)).toBeNull();
  await waitFor(() =>
    expect(document.querySelector(".rz-answer")).toHaveTextContent(
      "3 glossaries, and none has a problem.",
    ),
  );
});

it("says that a group holds nothing yet, and what it is for", async () => {
  const routes = groupRoutes({
    "POST /api/v1/graphql": () => jsonReply({ data: { Memo: [], Glossary: [] } }),
    "GET /api/v1/display-groups": () =>
      jsonReply({
        groups: DISPLAY_GROUPS.groups.map((group) => ({
          ...group,
          members: group.members.map((member) => ({ ...member, count: 0 })),
        })),
      }),
  });

  await renderGroupView(loadSections, { group: "Library", routes });

  expect(screen.getByText("No notes in Library yet")).toBeVisible();
  expect(document.querySelector(".rz-empty")).toHaveTextContent(
    "It holds memos and glossaries. Overview says what each one is for.",
  );
  expect(document.querySelector(".rz-answer")).toBeNull();
  expect(screen.queryByRole("article")).toBeNull();
});

it("shows the first records of each member and the rest in place", async () => {
  const bugs = Array.from({ length: SECTION_ROWS + 3 }, (_, index) => ({
    ref: { notePath: `lists/${index}.md`, kind: "NOTE", typeName: "Checklist" },
    path: `lists/${index}.md`,
    title: `List ${String(index).padStart(2, "0")}`,
    updatedAt: new Date(Date.UTC(2026, 8, 1 + index)).toISOString(),
  }));

  const routes = groupRoutes({
    "POST /api/v1/graphql": () => jsonReply({ data: { ...RECORDS_DATA, Checklist: bugs } }),
  });

  await renderGroupView(loadSections, { routes });

  // Without a lifecycle, newest first.
  expect(titlesUnder("Checklists")).toHaveLength(SECTION_ROWS);
  expect(titlesUnder("Checklists")[0]).toBe("List 10");

  fireEvent.click(screen.getByRole("button", { name: "Show 3 more" }));
  await waitFor(() => expect(titlesUnder("Checklists")).toHaveLength(SECTION_ROWS + 3));

  fireEvent.click(screen.getByRole("button", { name: "Show fewer" }));
  await waitFor(() => expect(titlesUnder("Checklists")).toHaveLength(SECTION_ROWS));
});

it("lists every record of a group with one member at once", async () => {
  const people = Array.from({ length: SECTION_ROWS + 3 }, (_, index) => ({
    path: `people/${index}.md`,
    title: `Person ${String(index).padStart(2, "0")}`,
    updatedAt: new Date(Date.UTC(2026, 8, 1 + index)).toISOString(),
  }));

  await renderGroupView(loadSections, {
    group: "People",
    routes: groupRoutes({ "POST /api/v1/graphql": () => jsonReply({ data: { Person: people } }) }),
  });

  expect(titlesUnder("People")).toHaveLength(SECTION_ROWS + 3);
  expect(screen.queryByRole("button", { name: /^Show/ })).toBeNull();
});

it("folds a member's records under its band", async () => {
  await renderGroupView(loadSections);

  fireEvent.click(screen.getByRole("button", { name: "Work items 6" }));
  await waitFor(() =>
    expect(screen.getByRole("button", { name: "Work items 6" })).toHaveAttribute(
      "aria-expanded",
      "false",
    ),
  );
  expect(titlesUnder("Work items")).toEqual([]);
  expect(titlesUnder("Releases")).toHaveLength(2);
});

it("opens records, lists, and scoped problems through the workspace", async () => {
  const { posted } = await renderGroupView(loadSections, { embedded: true });

  // A click opens the record beside the list; Enter, or its action, opens the note.
  openRow("Checkout redesign");
  expect(posted.filter((message) => message.type === OPEN_NODE_MESSAGE)).toEqual([]);
  fireEvent.click(within(leaf()).getByRole("button", { name: "Open" }));

  const areas = within(leaf()).getByRole("region", { name: "Areas" });
  fireEvent.click(within(areas).getByRole("button", { name: "Payments" }));
  const outside = within(leaf()).getByRole("region", { name: "Outside the group" });
  expect(
    within(outside)
      .getAllByRole("listitem")
      .map((item) => item.textContent),
  ).toEqual(["Ada LovelaceOwner", "Planning guideNo type", "KickoffNo type"]);
  fireEvent.click(within(outside).getByRole("link", { name: "Ada Lovelace" }));

  fireEvent.click(screen.getByRole("button", { name: "Open the list of work items" }));

  // The band's count is the member's; the leaf's is the one record's.
  const band = screen
    .getByRole("button", { name: "Work items 6" })
    .closest<HTMLElement>("[role=row]")!;

  fireEvent.click(within(band).getByRole("button", { name: "2 problems" }));
  openRow("Gift cards");
  fireEvent.click(within(leaf()).getByRole("button", { name: "2 problems" }));

  // The workspace's own guard accepts the ref the view posts.
  expect(isViewNodeRef(posted.find((message) => message.type === OPEN_NODE_MESSAGE)?.ref)).toBe(
    true,
  );
  expect(posted.filter((message) => message.type.startsWith("rhizome:open-"))).toEqual([
    {
      type: OPEN_NODE_MESSAGE,
      ref: { notePath: PATHS.checkout, kind: "NOTE", typeName: "Story" },
      beside: false,
    },
    { type: OPEN_NODE_MESSAGE, ref: { notePath: PATHS.payments, kind: "NOTE", typeName: "Area" } },
    { type: OPEN_NOTE_MESSAGE, path: PATHS.ada, beside: false },
    { type: OPEN_COLLECTION_MESSAGE, name: "Work" },
    { type: OPEN_ISSUES_MESSAGE, scope: { kind: "interface", key: "Work" } },
    { type: OPEN_ISSUES_MESSAGE, scope: { kind: "note", key: PATHS.gifts } },
  ]);
});

it("shows loading, then the group, and refetches once per vault change", async () => {
  const first = deferredReply<{ data: typeof RECORDS_DATA }>();
  let answer = () => first.promise;

  const view = await renderGroupView(loadSections, {
    group: "People",
    settle: false,
    routes: groupRoutes({ "POST /api/v1/graphql": () => answer() }),
  });

  expect(await screen.findByText("Loading the group…")).toBeVisible();
  first.resolve({ data: RECORDS_DATA });
  expect(await screen.findByRole("button", { name: "Ada Lovelace" })).toBeVisible();

  const graphqlCalls = view.http.requests("POST", "/api/v1/graphql").length;
  answer = async () =>
    jsonReply({
      data: {
        Person: [{ path: PATHS.ada, title: "Ada King", updatedAt: new Date().toISOString() }],
      },
    });

  await view.emit("node.changed");
  expect(await screen.findByRole("button", { name: "Ada King" })).toBeVisible();
  expect(view.http.requests("POST", "/api/v1/graphql").length).toBe(graphqlCalls + 1);
});

it("keeps the group on screen and says so when a refresh fails", async () => {
  let answer = async () => jsonReply({ data: RECORDS_DATA });

  const view = await renderGroupView(loadSections, {
    group: "People",
    routes: groupRoutes({ "POST /api/v1/graphql": () => answer() }),
  });

  expect(await screen.findByRole("button", { name: "Ada Lovelace" })).toBeVisible();
  expect(screen.queryByText(/Could not refresh/)).toBeNull();

  answer = async () => jsonReply({ errors: [{ message: "index offline" }] });
  await view.emit("node.changed");

  expect(await screen.findByText(/Could not refresh: index offline/)).toBeVisible();
  expect(screen.getByRole("button", { name: "Ada Lovelace" })).toBeVisible();

  answer = async () => jsonReply({ data: RECORDS_DATA });
  await view.emit("node.changed");
  await waitFor(() => expect(screen.queryByText(/Could not refresh/)).toBeNull());
});

it("loads without type labels when they fail", async () => {
  await renderGroupView(loadSections, {
    group: "People",
    routes: groupRoutes({ "GET /api/v1/ontology/types": () => jsonReply({}, 500) }),
  });

  expect(await screen.findByRole("button", { name: "Ada Lovelace" })).toBeVisible();
  expect(screen.queryByRole("alert")).toBeNull();
});

it("says that the group could not be loaded, and tries again", async () => {
  let fail = true;

  await renderGroupView(loadSections, {
    group: "People",
    routes: groupRoutes({
      "POST /api/v1/graphql": () =>
        fail
          ? jsonReply({ errors: [{ message: "index offline" }] })
          : jsonReply({ data: RECORDS_DATA }),
    }),
  });

  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent("Could not load the group");
  expect(alert).toHaveTextContent("index offline");

  fail = false;
  fireEvent.click(within(alert).getByRole("button", { name: "Retry" }));
  expect(await screen.findByRole("button", { name: "Ada Lovelace" })).toBeVisible();
});

it("shows the records a response returns beside errors, such as a missing required field", async () => {
  await renderGroupView(loadSections, {
    group: "People",
    routes: groupRoutes({
      "POST /api/v1/graphql": () =>
        jsonReply({
          data: RECORDS_DATA,
          errors: [
            { message: "required field displayName is missing", path: ["Person", "displayName"] },
          ],
        }),
    }),
  });

  expect(await screen.findByRole("button", { name: "Ada Lovelace" })).toBeVisible();
  expect(screen.queryByRole("alert")).toBeNull();
});

it("names a display group that does not exist", async () => {
  await renderGroupView(loadSections, { group: "Gone" });

  expect(await screen.findByText("No group named Gone")).toBeVisible();
});

it("says when a type has more records than were read, and opens the whole list", async () => {
  const people = Array.from({ length: RECORD_CAP + 1 }, (_, index) => ({
    path: `people/${index}.md`,
    title: `Person ${index}`,
  }));

  await renderGroupView(loadSections, {
    group: "People",
    routes: groupRoutes({ "POST /api/v1/graphql": () => jsonReply({ data: { Person: people } }) }),
  });

  expect(document.querySelector(".rz-partial")).toHaveTextContent(
    `Showing the ${RECORD_CAP} most recently changed records of each type; People has more.`,
  );
});

it("keeps showing the group while a type that joined it loads its documentation", async () => {
  const doc = deferredReply<{ type: typeof TYPE_DOCS.Glossary; count: number }>();
  let groups = DISPLAY_GROUPS;

  const view = await renderGroupView(loadSections, {
    group: "People",
    routes: groupRoutes({
      "GET /api/v1/display-groups": () => jsonReply(groups),
      "GET /api/v1/ontology/types/Glossary": () => doc.promise,
    }),
  });

  expect(ledgerRow("Ada Lovelace")).toBeVisible();

  const people = DISPLAY_GROUPS.groups.find((group) => group.name === "People");
  const glossary = DISPLAY_GROUPS.groups.find((group) => group.name === "Library")?.members[1];

  if (!people || !glossary) throw new Error("fixture groups missing");

  groups = {
    groups: DISPLAY_GROUPS.groups.map((group) =>
      group === people ? { ...group, members: [...group.members, glossary] } : group,
    ),
  };

  await view.emit("index.changed");
  await waitFor(() => expect(screen.getByRole("main")).toHaveAttribute("aria-busy", "true"));
  expect(ledgerRow("Ada Lovelace")).toBeVisible();
  expect(bandNames()).toEqual(["People 2"]);

  doc.resolve({ type: TYPE_DOCS.Glossary, count: 3 });
  await waitFor(() => expect(bandNames()).toEqual(["Library glossaries 3", "People 2"]));
});
