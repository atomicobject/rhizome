import { fireEvent, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";

import { jsonReply } from "../../src/test/fakeFetch";
import { AGGREGATE_PARTS } from "./__fixtures__/aggregate.ts";
import {
  leaf,
  leafFact,
  ledgerLines,
  openRow,
  renderGroupView,
  scopeRoutes,
} from "./__fixtures__/harness.tsx";
import { isString, type JsonObject } from "./api.ts";

const loadOverview = () => import("./overview.tsx");

const WORKSPACE = { kind: "workspace" } as const;

/** The scope's routes with other folders. */
const withFolders = (rows: JsonObject[]) =>
  scopeRoutes({
    "GET /api/v1/ontology/shape": (request) => {
      const part = request.query.get("parts");

      return jsonReply(
        part === "folders"
          ? { ...AGGREGATE_PARTS.folders, folders: { rows } }
          : part === "members"
            ? AGGREGATE_PARTS.members
            : AGGREGATE_PARTS.links,
      );
    },
  });

const searches = (posted: readonly { type: string }[]) =>
  posted.filter((message) => message.type === "rhizome:open-search");

it("lists the notes without a type by folder, and searches a folder", async () => {
  const { posted } = await renderGroupView(loadOverview, {
    context: WORKSPACE,
    routes: scopeRoutes(),
    embedded: true,
  });

  const lines = ledgerLines();
  const start = lines.indexOf("No type, by folder 20");
  // Folders whose every note has a type are left out.
  expect(lines.slice(start + 1, start + 3)).toEqual([
    ["Notes", "12", "18 more have a type", ""],
    ["Inbox", "8", "", ""],
  ]);

  openRow("Notes");
  expect(within(leaf()).getByRole("heading", { level: 2 })).toHaveTextContent(
    "12 notes in Notes have no type",
  );
  expect(leafFact("Types here")).toBe("Meetings 5");
  expect(within(leaf()).getByRole("region", { name: "They link with" })).toHaveTextContent(
    "Meetings4 linksPeople2 linksStories1 link",
  );

  openRow("Inbox");
  expect(leaf()).toHaveTextContent("8 notes in Inbox have no typeNo note here has a type.");
  fireEvent.click(within(leaf()).getByRole("button", { name: "Search this folder" }));
  expect(searches(posted)).toEqual([{ type: "rhizome:open-search", folder: "Inbox" }]);
});

it("searches the vault root's own notes as folder /", async () => {
  const { posted } = await renderGroupView(loadOverview, {
    context: WORKSPACE,
    embedded: true,
    routes: withFolders([{ folder: "", total: 3, untyped: 2, typed: {}, untypedLinksTo: {} }]),
  });

  openRow("Top folder");
  expect(leaf()).toHaveTextContent("2 notes in the top folder have no type");
  fireEvent.click(within(leaf()).getByRole("button", { name: "Search this folder" }));

  expect(searches(posted)).toEqual([{ type: "rhizome:open-search", folder: "/" }]);
});

it("lists every folder, most notes without a type first", async () => {
  const rows = Array.from({ length: 11 }, (_, index) => ({
    folder: `F${index}`,
    total: 20,
    untyped: 9 + index,
    typed: {},
    untypedLinksTo: {},
  }));

  await renderGroupView(loadOverview, { context: WORKSPACE, routes: withFolders(rows) });

  await waitFor(() =>
    expect(
      ledgerLines().flatMap((line) => (!isString(line) && /^F\d/.test(line[0]) ? [line[0]] : [])),
    ).toEqual(rows.map((row) => row.folder).reverse()),
  );
});
