import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";

import {
  OPEN_COLLECTION_MESSAGE,
  OPEN_NODE_MESSAGE,
  OPEN_NOTE_MESSAGE,
} from "../../src/lib/customViewMessages";
import { jsonReply } from "../../src/test/fakeFetch";
import { NOW, PATHS, RECORDS_DATA, TYPE_DOCS } from "./__fixtures__/groups.ts";
import {
  groupRoutes,
  leaf,
  ledgerHeads,
  ledgerLines,
  ledgerRow,
  openRow,
  renderGroupView,
} from "./__fixtures__/harness.tsx";
import { isJsonObject, type JsonObject, type JsonValue, isString } from "./api.ts";

const loadTrace = () => import("./trace.tsx");

const rowsOf = (value: JsonValue | undefined) => (Array.isArray(value) ? value : []);

/** Fixture rows of one type with `change` applied to each. */
const changed = (type: string, change: (row: JsonObject) => JsonObject) =>
  rowsOf(RECORDS_DATA[type]).map((row) => (isJsonObject(row) ? change(row) : row));

const payments = { path: PATHS.payments, title: "Payments", resolvedType: "Area" };

/** Generated bugs in one stage, all in the Payments area. */
const bugs = (count: number, stage: string) =>
  Array.from({ length: count }, (_, index) => ({
    ref: { notePath: `work/bug-${index}.md`, kind: "NOTE", typeName: "Bug" },
    path: `work/bug-${index}.md`,
    title: `Bug ${String(index).padStart(2, "0")}`,
    updatedAt: new Date(NOW - index * 60_000).toISOString(),
    stage,
    area: payments,
  }));

const withData = (data: JsonObject) =>
  groupRoutes({ "POST /api/v1/graphql": () => jsonReply({ data }) });

const chooseRows = (label: string) =>
  fireEvent.click(screen.getByRole("radio", { name: new RegExp(`^${label}`) }));

/** The rows, without the bands. */
const rows = () => ledgerLines().filter((line) => !isString(line));

const titles = () => rows().map((row) => row[0]);

/** The bands, open and closed, with their coverage. */
const bands = () => ledgerLines().filter(isString);

const answer = () => document.querySelector<HTMLElement>(".rz-answer")!;

it("defaults to the hierarchical member, nests its rows, and rolls subtrees up", async () => {
  await renderGroupView(loadTrace);

  expect(screen.getAllByRole("radio").map((radio) => radio.parentElement?.textContent)).toEqual([
    "Areas 6 (default)",
    "Work items 6",
    "Releases 2",
    "Checklists 1",
  ]);
  expect(screen.getByRole("radio", { name: /^Areas/ })).toBeChecked();
  expect(ledgerHeads()).toEqual(["Areas", "Work items", "Releases", "Checklists", "Changed"]);

  // Most connected subtree first; the Loop A-B parent cycle still renders, once each.
  expect(titles()).toEqual(["Commerce", "Payments", "Wishlists", "Platform", "Loop A", "Loop B"]);
  expect(ledgerRow("Payments")).toHaveTextContent("Payments, under Commerce");
  expect(ledgerRow("Loop B")).toHaveTextContent("Loop B, under Loop A");

  // Commerce links nothing itself; its cells count what its subtree links.
  expect(rows()[0].slice(1, 4)).toEqual(["4 under it", "1 under it", "1 under it"]);
  expect(ledgerRow("Payments")).not.toHaveTextContent("under it");

  const toggle = screen.getByRole("button", { name: "Rows under Commerce" });
  expect(toggle).toHaveAttribute("aria-expanded", "true");

  fireEvent.click(toggle);
  await waitFor(() => expect(toggle).toHaveAttribute("aria-expanded", "false"));
  expect(titles()).toEqual(["Commerce 2 nested", "Platform", "Loop A", "Loop B"]);
  expect(rows()[0][1]).toBe("4 under it");

  fireEvent.click(toggle);
  await waitFor(() => expect(titles()).toHaveLength(6));
});

it("shows each row's links and how many rows have any", async () => {
  await renderGroupView(loadTrace);

  // The first link by name, the rest as a count, and all of them in the tooltip.
  expect(rows()[1]).toEqual([
    "Payments",
    "Checkout redesign+2",
    "Fall release",
    "Fall checklist",
    "21d",
  ]);
  expect(within(ledgerRow("Payments")).getByText("+2").parentElement).toHaveAttribute(
    "title",
    "Checkout redesign\nSaved carts\nTax rounding",
  );
  expect(ledgerRow("Payments")).toHaveTextContent("(indirect)");

  expect(answer()).toHaveTextContent(
    "3 of 6 areas have work items, 1 has releases and 1 has checklists.",
  );
});

it("lists the open row's links in full, saying which come through another record", async () => {
  await renderGroupView(loadTrace);
  openRow("Payments");

  const section = (name: string) =>
    within(within(leaf()).getByRole("region", { name }))
      .getAllByRole("listitem")
      .map((item) => item.textContent);

  expect(section("Work items")).toEqual([
    expect.stringContaining("Checkout redesign"),
    expect.stringContaining("Saved carts"),
    expect.stringContaining("Tax rounding"),
  ]);
  expect(section("Work items")[0]).toContain("Doing");
  expect(section("Releases")[0]).toMatch(/Fall release.*through another$/);
});

it("gives the records no row links with their own bands, folded until opened", async () => {
  await renderGroupView(loadTrace);

  expect(bands()).toEqual(["Work items linked with no area 1", "Releases linked with no area 1"]);
  expect(titles()).not.toContain("Gift cards");

  fireEvent.click(screen.getByRole("button", { name: "Work items linked with no area 1" }));
  await waitFor(() => expect(titles()).toContain("Gift cards"));
  openRow("Gift cards");
  expect(within(leaf()).getByRole("heading", { level: 2 })).toHaveTextContent("Gift cards");
});

it("switches rows, with links that leave the group in the last column", async () => {
  await renderGroupView(loadTrace);
  chooseRows("Checklists");
  await waitFor(() => expect(ledgerHeads()[0]).toBe("Checklists"));
  chooseRows("Work items");
  await waitFor(() => expect(ledgerHeads()[0]).toBe("Work items"));

  expect(screen.getByRole("radio", { name: /^Work items/ })).toBeChecked();
  // Three columns fit beside the leaf; the answer and the leaf have every one.
  expect(ledgerHeads()).toEqual(["Work items", "Areas", "Releases", "Checklists", "Changed"]);
  expect(answer()).toHaveTextContent(
    "5 of 6 work items have areas, 2 have releases, 2 have checklists, and 1 has owner.",
  );

  openRow("Checkout redesign");
  expect(within(leaf()).getByRole("region", { name: "Outside the group" })).toHaveTextContent(
    "Ada LovelaceOwner",
  );
});

it("bands rows by lifecycle, most advanced first and closed values last, with each band's coverage", async () => {
  const data = {
    ...RECORDS_DATA,
    Story: changed("Story", (story) =>
      story.path === PATHS.gifts ? { ...story, stage: null } : story,
    ),
  };

  await renderGroupView(loadTrace, { routes: withData(data) });
  chooseRows("Work items");
  await waitFor(() => expect(ledgerHeads()[0]).toBe("Work items"));

  expect(bands().slice(0, 4)).toEqual([
    "Blocked 11 of 11 of 11 of 1",
    "Doing 22 of 21 of 21 of 2",
    "Done 22 of 20 of 20 of 2",
    "No stage 10 of 10 of 10 of 1",
  ]);
  expect(titles()).toEqual([
    "Tax rounding",
    "Checkout redesign",
    "Saved carts",
    "Login loop",
    "Wishlist",
    "Gift cards",
  ]);
});

it("folds a large closed band until it is opened", async () => {
  const data = { ...RECORDS_DATA, Bug: [...rowsOf(RECORDS_DATA.Bug), ...bugs(4, "dropped")] };

  await renderGroupView(loadTrace, { routes: withData(data) });
  chooseRows("Work items");

  const dropped = await screen.findByRole("button", { name: "Dropped 4" });
  expect(dropped).toHaveAttribute("aria-expanded", "false");
  expect(titles()).not.toContain("Bug 00");

  // Done is closed too, but small enough to stay open.
  expect(screen.getByRole("button", { name: "Done 2" })).toHaveAttribute("aria-expanded", "true");

  fireEvent.click(dropped);
  await waitFor(() => expect(titles()).toContain("Bug 00"));
});

it("keeps a cell to one name and a leaf to a few lines however many links there are", async () => {
  const extra = 40;
  const data = { ...RECORDS_DATA, Bug: [...rowsOf(RECORDS_DATA.Bug), ...bugs(extra, "doing")] };

  await renderGroupView(loadTrace, { routes: withData(data) });

  // Payments now links three fixture records and every generated bug.
  const cell = within(ledgerRow("Payments")).getAllByRole("cell")[2];
  expect(within(cell).getAllByRole("button")).toHaveLength(1);
  expect(within(cell).getByText(`+${extra + 2}`)).toBeVisible();

  openRow("Payments");

  const items = () =>
    within(within(leaf()).getByRole("region", { name: "Work items" })).getAllByRole("listitem");

  expect(items()).toHaveLength(8);
  fireEvent.click(within(leaf()).getByRole("button", { name: `Show ${extra + 3 - 8} more` }));
  expect(items()).toHaveLength(extra + 3);
});

it("leaves out the columns no row fills and names them once", async () => {
  const data = {
    ...RECORDS_DATA,
    Checklist: [],
    Story: changed("Story", (story) => ({ ...story, owner: null })),
  };

  await renderGroupView(loadTrace, { routes: withData(data) });
  chooseRows("Work items");

  await waitFor(() =>
    expect(ledgerHeads()).toEqual(["Work items", "Areas", "Releases", "Changed"]),
  );
  expect(answer()).toHaveTextContent("No work item links with checklists or owner.");
});

it("lights every occurrence of a record while it is pointed at or focused", async () => {
  await renderGroupView(loadTrace);
  chooseRows("Work items");
  await waitFor(() => expect(ledgerHeads()[0]).toBe("Work items"));

  const occurrences = within(screen.getByRole("table"))
    .getAllByRole("button", { name: "Payments" })
    .filter((button) => !button.matches(".rz-row-title"));

  const platform = screen.getByRole("button", { name: "Platform" });

  expect(occurrences).toHaveLength(3);

  fireEvent.pointerEnter(occurrences[1]);

  for (const chip of occurrences) expect(chip).toHaveAttribute("data-highlighted", "true");
  expect(platform).not.toHaveAttribute("data-highlighted");

  fireEvent.pointerLeave(occurrences[1]);
  fireEvent.focus(platform);
  expect(platform).toHaveAttribute("data-highlighted", "true");
  expect(occurrences[0]).not.toHaveAttribute("data-highlighted");
});

it("lights a row for a record its cell only counts", async () => {
  await renderGroupView(loadTrace);

  // Payments shows Checkout redesign and counts Tax rounding; the leaf names both.
  openRow("Payments");
  const tax = within(leaf()).getByRole("button", { name: "Tax rounding" });
  expect(ledgerRow("Payments").querySelector("[data-highlighted]")).toBeNull();
  fireEvent.pointerEnter(tax);
  expect(ledgerRow("Payments").querySelector("[data-highlighted]")).not.toBeNull();
  expect(ledgerRow("Platform").querySelector("[data-highlighted]")).toBeNull();
});

it("names members the rows never reach", async () => {
  const release = {
    ...TYPE_DOCS.Release,
    fields: TYPE_DOCS.Release.fields.filter((field) => field.name !== "works"),
  };

  const routes = groupRoutes({
    "GET /api/v1/ontology/types/Area": () =>
      jsonReply({ type: { ...TYPE_DOCS.Area, parentField: undefined }, count: 0 }),
    "GET /api/v1/ontology/types/Release": () => jsonReply({ type: release, count: 0 }),
    "POST /api/v1/graphql": () =>
      jsonReply({
        data: {
          ...RECORDS_DATA,
          Story: changed("Story", (story) => ({ ...story, area: null })),
          Bug: changed("Bug", (bug) => ({ ...bug, area: null })),
        },
      }),
  });

  await renderGroupView(loadTrace, { routes });

  expect(screen.getByRole("radio", { name: /^Releases/ })).toBeChecked();
  expect(answer()).toHaveTextContent(/No release links with .*work items\./);
});

it("explains why a group without links has no Trace", async () => {
  await renderGroupView(loadTrace, { group: "Library" });

  expect(screen.getByText("Nothing to trace yet")).toBeVisible();
  expect(
    screen.getByText("Trace needs types that link with each other, and Library has none."),
  ).toBeVisible();
  expect(screen.queryByRole("article")).toBeNull();
});

it("opens records, outside notes, and lists through the workspace", async () => {
  const { posted } = await renderGroupView(loadTrace, { embedded: true });

  chooseRows("Work items");
  await waitFor(() => expect(ledgerHeads()[0]).toBe("Work items"));
  openRow("Checkout redesign");
  fireEvent.click(within(leaf()).getByRole("button", { name: "Open" }));
  // A name in a cell opens its own record, not the row's.
  fireEvent.click(within(ledgerRow("Checkout redesign")).getByRole("button", { name: "Payments" }));
  fireEvent.click(within(leaf()).getByRole("link", { name: "Ada Lovelace" }));
  fireEvent.click(screen.getByRole("button", { name: "Areas" }));

  expect(posted.filter((message) => message.type.startsWith("rhizome:open-"))).toEqual([
    {
      type: OPEN_NODE_MESSAGE,
      ref: { notePath: PATHS.checkout, kind: "NOTE", typeName: "Story" },
      beside: false,
    },
    { type: OPEN_NODE_MESSAGE, ref: { notePath: PATHS.payments, kind: "NOTE", typeName: "Area" } },
    { type: OPEN_NOTE_MESSAGE, path: PATHS.ada, beside: false },
    { type: OPEN_COLLECTION_MESSAGE, name: "Area" },
  ]);
});
