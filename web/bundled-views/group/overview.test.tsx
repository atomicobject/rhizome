import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeAll, expect, it } from "vitest";

import {
  OPEN_COLLECTION_MESSAGE,
  OPEN_ISSUES_MESSAGE,
  OPEN_NOTE_MESSAGE,
  OPEN_SEARCH_MESSAGE,
  OPEN_VIEW_MESSAGE,
} from "../../src/lib/customViewMessages";
import { jsonReply } from "../../src/test/fakeFetch";
import { isJsonObject, isString } from "./api.ts";
import {
  AGGREGATE_MEMBERS,
  AGGREGATE_PARTS,
  SCOPE_GROUPS,
  VALIDATION_ENVELOPE,
} from "./__fixtures__/aggregate.ts";
import { PATHS, PLANNING_GUIDE } from "./__fixtures__/groups.ts";
import {
  fixtureModel,
  leaf,
  leafFact,
  ledgerLines,
  ledgerRow,
  openRow,
  renderGroupView,
  scopeRoutes,
} from "./__fixtures__/harness.tsx";

const loadOverview = () => import("./overview.tsx");

// WHY: the first import transforms the overview's whole module graph, which
// under parallel load costs the first test up to a second of its 5 s limit;
// later tests only re-evaluate it. Transforming it here keeps that out of the
// tests (renderGroupView resets modules, but Vite's transforms persist).
beforeAll(async () => {
  await loadOverview();
});

const WORKSPACE = { kind: "workspace" } as const;

const map = () => screen.getByRole("group", { name: /map$/ });

const table = () => screen.getByRole("table", { name: /by type$/ });

const node = (id: string) => {
  const found = map().querySelector<SVGGElement>(`[data-node='${id}']`);

  if (!found) throw new Error(`no node ${id}`);

  return found;
};

/** Every node in keyboard order, the group's own after the types outside it. */
const nodeNames = () =>
  [...map().querySelectorAll<SVGGElement>("g[tabindex='0']")].map((each) =>
    each.getAttribute("aria-label"),
  );

const opened = (posted: readonly { type: string }[]) =>
  posted.filter((message) => message.type.startsWith("rhizome:open-"));

it("lists a group's types once each, an interface's under its band, and says how the group is", async () => {
  const { posted } = await renderGroupView(loadOverview, { routes: scopeRoutes(), embedded: true });

  expect(ledgerLines()).toEqual([
    "Work items 6",
    ["Stories", "4", "2 problems, 2 doing, 1 backlog +1", "4h"],
    ["Bugs", "2", "1 blocked, 1 doing", "2h"],
    "Other types 9",
    ["Areas", "6", "", "6h"],
    ["Releases", "2", "1 planned, 1 shipping", "2h"],
    ["Checklists", "1", "", "1h"],
    "Outside the group",
    ["No type", "3 links", ""],
    ["People", "2 links", ""],
  ]);
  const answer = screen.getByText("15 notes of 5 types,").closest<HTMLElement>(".rz-answer")!;
  expect(answer).toHaveTextContent("15 notes of 5 types, with 2 problems.");

  // One type has them all, so its problems open alone.
  fireEvent.click(within(answer).getByRole("button", { name: "2 problems" }));
  expect(opened(posted)).toEqual([
    { type: OPEN_ISSUES_MESSAGE, scope: { kind: "type", key: "Story" } },
  ]);
});

it("opens the first type in the leaf, with its statuses, links, relations, and guide", async () => {
  const { posted } = await renderGroupView(loadOverview, { routes: scopeRoutes(), embedded: true });

  expect(ledgerRow("Stories")).toHaveAttribute("data-selected", "true");
  expect(within(leaf()).getByRole("heading", { level: 2 })).toHaveTextContent("4 stories");
  await waitFor(() =>
    expect(within(leaf()).getByRole("link", { name: "Planning guide" })).toBeVisible(),
  );
  expect(within(leaf()).getByRole("region", { name: "Newest changes" })).toHaveTextContent(
    "Checkout redesign1h",
  );
  // Every status its notes hold, in lifecycle order.
  expect(leafFact("Status")).toBe("Backlog1Doing2Done1");
  expect(leafFact("Linked")).toBe("Every one links with another type");
  expect(leafFact("Relations")).toBe("Area 4, Owner 2, Blocked by 2");
  expect(leafFact("Left empty")).toBe("Area on 2 of 4, Next step on 1 of 4");
  expect(leafFact("Listed in")).toBe("Work items");

  const links = within(leaf()).getByRole("region", { name: "Links" });

  expect(
    within(links)
      .getAllByRole("listitem")
      .map((item) => item.textContent),
  ).toEqual(["Areas5 links", "No type3 links", "Bugs2 links", "People2 links"]);
  expect(within(links).getByRole("button", { name: /Areas/ })).toHaveAttribute(
    "title",
    "Area 4, In the text 1",
  );

  fireEvent.click(within(leaf()).getByRole("button", { name: "2 problems" }));
  fireEvent.click(within(leaf()).getByRole("button", { name: "Work items" }));
  fireEvent.click(within(leaf()).getByRole("link", { name: "Planning guide" }));
  fireEvent.click(within(leaf()).getByRole("button", { name: "Open the list" }));
  fireEvent.click(within(leaf()).getByRole("button", { name: "Trace" }));

  expect(opened(posted)).toEqual([
    { type: OPEN_ISSUES_MESSAGE, scope: { kind: "type", key: "Story" } },
    { type: OPEN_COLLECTION_MESSAGE, name: "Work" },
    { type: OPEN_NOTE_MESSAGE, path: PLANNING_GUIDE, beside: false },
    { type: OPEN_COLLECTION_MESSAGE, name: "Story" },
    { type: OPEN_VIEW_MESSAGE, id: "group.trace", context: { kind: "group", group: "Planning" } },
  ]);
});

it("names the relations a type declares and no note uses, and the links among its own notes", async () => {
  await renderGroupView(loadOverview, { routes: scopeRoutes() });

  openRow("Releases");
  await waitFor(() =>
    expect(leafFact("Relations")).toBe("Works 1, Checklist 1. Not used yet: area"),
  );

  openRow("Areas");
  await waitFor(() => expect(leaf()).toHaveTextContent("A product or platform area."));
  // One line of the description; the rest is its tooltip.
  expect(leaf()).not.toHaveTextContent("Areas nest.");
  expect(within(leaf()).getByRole("region", { name: "Links" })).toHaveTextContent(
    "2 more links among themselves",
  );
});

it("moves between types with the arrow keys and opens a type's list with Enter", async () => {
  const { posted } = await renderGroupView(loadOverview, { routes: scopeRoutes(), embedded: true });

  fireEvent.keyDown(document.body, { key: "j" });
  await waitFor(() => expect(ledgerRow("Bugs")).toHaveAttribute("data-selected", "true"));
  fireEvent.keyDown(document.body, { key: "Enter" });
  expect(opened(posted)).toEqual([{ type: OPEN_COLLECTION_MESSAGE, name: "Bug" }]);
});

it("draws the types over the leaf, most notes first, with keyboard focus in that order", async () => {
  await renderGroupView(loadOverview, { routes: scopeRoutes() });

  expect(leaf()).toContainElement(map());
  expect(nodeNames()).toEqual([
    "No type, outside the group, 3 links",
    "People, outside the group, 2 links",
    "Areas, 6 notes, 6 links",
    "Stories, 4 notes, 7 links",
    "Bugs, 2 notes, 4 links",
    "Releases, 2 notes, 2 links",
    "Checklists, 1 note, 1 link",
  ]);
  expect(map()).toHaveTextContent("Stories 4");
  expect(leaf()).toHaveTextContent("Sized by notesrelationsin the text");
});

it("lays the map out the same way on every load", async () => {
  const positions = () =>
    [...map().querySelectorAll("circle")].map((circle) => [
      circle.getAttribute("cx"),
      circle.getAttribute("cy"),
    ]);

  const first = await renderGroupView(loadOverview, { routes: scopeRoutes() });
  const drawn = positions();
  first.unmount();

  await renderGroupView(loadOverview, { routes: scopeRoutes() });

  expect(positions()).toEqual(drawn);
});

it("lights the open type's links, and a focused node's instead", async () => {
  await renderGroupView(loadOverview, { routes: scopeRoutes() });
  const lit = () => map().querySelectorAll(".ov-line[data-lit]").length;

  // Stories link with areas and bugs, and outside with people and untyped notes.
  expect(node("Story")).toHaveAttribute("aria-pressed", "true");
  expect(lit()).toBe(4);
  expect(node("Checklist")).toHaveAttribute("data-quiet", "true");

  fireEvent.focus(node("Checklist"));
  expect(lit()).toBe(1);
  expect(node("Checklist")).not.toHaveAttribute("data-quiet");
  expect(node("Area")).toHaveAttribute("data-quiet", "true");
});

it("opens a type's row from its node, keeping focus on the map, and Trace from a relation line", async () => {
  const { posted } = await renderGroupView(loadOverview, { routes: scopeRoutes(), embedded: true });

  node("Area").focus();
  fireEvent.keyDown(node("Area"), { key: "Enter" });
  await waitFor(() => expect(ledgerRow("Areas")).toHaveAttribute("data-selected", "true"));
  expect(within(leaf()).getByRole("heading", { level: 2 })).toHaveTextContent("6 areas");
  await waitFor(() => expect(node("Area")).toHaveFocus());
  expect(opened(posted)).toEqual([]);

  // Every line says what it counts when it is pointed at.
  const targets = [...map().querySelectorAll(".ov-line-target[data-action='trace']")];

  const tips = targets.map((line) => {
    fireEvent.mouseEnter(line);

    return screen.getByRole("tooltip").textContent;
  });

  expect(tips).toContain("Areas and Stories5 linksStory: Area 4In the text 1Click to open Trace");
  fireEvent.click(targets[0]);
  expect(opened(posted)).toEqual([
    { type: OPEN_VIEW_MESSAGE, id: "group.trace", context: { kind: "group", group: "Planning" } },
  ]);
});

it("switches to the Matrix, with links among a type's own notes and an Outside column", async () => {
  await renderGroupView(loadOverview, { routes: scopeRoutes() });
  fireEvent.click(within(leaf()).getByRole("radio", { name: "Matrix" }));
  const matrix = await within(leaf()).findByRole("table");

  expect(
    within(matrix)
      .getAllByRole("columnheader")
      .map((header) => header.textContent),
  ).toEqual(["Areas", "Stories", "Bugs", "Releases", "Checklists", "Outside"]);

  const cells = (name: string) =>
    [
      ...(within(matrix).getByRole("rowheader", { name }).closest("tr")?.querySelectorAll("td") ??
        []),
    ].map((cell) => [cell.getAttribute("data-kind"), cell.textContent]);

  expect(cells("Areas")).toEqual([
    ["own", "2 among themselves"],
    ["relation", "5 (4 relations, 1 in the text)"],
    ["relation", "1 (1 relation, 0 in the text)"],
    [null, ""],
    [null, ""],
    ["plain", ""],
  ]);
  expect(cells("Stories").at(-1)).toEqual(["plain", "5"]);

  fireEvent.click(within(matrix).getByRole("button", { name: "Releases" }));
  await waitFor(() => expect(ledgerRow("Releases")).toHaveAttribute("data-selected", "true"));
  // The Matrix stays over the next type.
  expect(within(leaf()).getByRole("radio", { name: "Matrix" })).toBeChecked();
});

it("folds an interface's types into one node, and opens them from it", async () => {
  await renderGroupView(loadOverview, { routes: scopeRoutes() });

  fireEvent.click(within(table()).getByRole("button", { name: "Work items 6" }));
  await waitFor(() =>
    expect(within(table()).queryByRole("button", { name: "Stories" })).toBeNull(),
  );
  expect(within(table()).getByRole("button", { name: "Work items 6" })).toHaveAttribute(
    "aria-expanded",
    "false",
  );
  expect(nodeNames()).toContain("Work items, 6 notes, 7 links, closed group of 2 types");
  expect(node("interface:Work").querySelectorAll(".ov-arc")).toHaveLength(2);

  fireEvent.click(node("interface:Work"));
  await waitFor(() => expect(ledgerRow("Stories")).toHaveAttribute("data-selected", "true"));
  expect(node("Story")).toBeVisible();
});

it("lists the notes a type outside the group links through, from a bounded read", async () => {
  const view = await renderGroupView(loadOverview, { routes: scopeRoutes(), embedded: true });

  // Nothing is read about them until such a row is open.
  const outsideReads = () =>
    view.http
      .requests("POST", "/api/v1/graphql")
      .filter((request) => request.body?.includes("neighborhood"));

  expect(outsideReads()).toEqual([]);

  openRow("People");
  expect(within(leaf()).getByRole("heading", { level: 2 })).toHaveTextContent(
    "2 links with people",
  );
  const linked = within(leaf()).getByRole("region", { name: "Linked most" });
  expect(await within(linked).findByText("Ada Lovelace")).toBeVisible();
  expect(
    within(linked)
      .getAllByRole("listitem")
      .map((item) => item.textContent),
  ).toEqual(["Ada Lovelace2 notes"]);

  // At most 200 neighbors per member: 20 records with 10 neighbors each, the
  // Work interface's records shared by Story and Bug.
  const [read] = outsideReads();
  expect(read.body).toContain("neighborhood(direction: BOTH, first: 10)");
  expect(read.body).toContain("area(first: 21,");
  expect(read.body).toContain("story(first: 11,");

  openRow("No type");
  const untyped = within(leaf()).getByRole("region", { name: "Linked most" });
  fireEvent.click(await within(untyped).findByRole("link", { name: "Kickoff" }));
  expect(opened(view.posted)).toEqual([
    { type: OPEN_NOTE_MESSAGE, path: PATHS.kickoff, beside: false },
  ]);
});

it("draws no map where nothing links, such as a group with one type", async () => {
  const library = await renderGroupView(loadOverview, { group: "Library", routes: scopeRoutes() });

  expect(ledgerLines()).toEqual([
    ["Glossaries", "3", "", "3h"],
    ["Memos", "2", "2 draft", "2h"],
    "Outside the group",
    ["No type", "2 links", ""],
  ]);
  expect(screen.queryByRole("group", { name: /map$/ })).toBeNull();
  expect(screen.queryByRole("radio", { name: "Matrix" })).toBeNull();
  library.unmount();

  await renderGroupView(loadOverview, { group: "People", routes: scopeRoutes() });

  expect(screen.getByText("2 people,").parentElement).toHaveTextContent(
    "2 people, and none has a problem.",
  );
  expect(screen.queryByRole("group", { name: /map$/ })).toBeNull();
  // Its links are still in the leaf.
  expect(within(leaf()).getByRole("region", { name: "Links" })).toHaveTextContent(
    "Meetings4 linksStories2 links",
  );
});

it("says what a group holds when no note has one of its types", async () => {
  await renderGroupView(loadOverview, {
    routes: scopeRoutes({
      "GET /api/v1/ontology/shape": (request) =>
        jsonReply(
          request.query.get("parts") === "members"
            ? {
                ...AGGREGATE_PARTS.members,
                members: { ...AGGREGATE_MEMBERS, types: [], interfaces: [] },
              }
            : { ...AGGREGATE_PARTS.links, links: { pairs: [] } },
        ),
    }),
  });

  expect(screen.getByText("Nothing here yet.")).toBeVisible();
  expect(ledgerLines()[0]).toBe("No notes yet");
  expect(within(leaf()).getByRole("heading", { level: 2 })).toHaveTextContent(/^No .+ yet$/);
});

it("names a display group that no longer exists", async () => {
  await renderGroupView(loadOverview, { group: "Gone", routes: scopeRoutes() });

  expect(screen.getByText("No group named Gone")).toBeVisible();
  expect(screen.queryByRole("article")).toBeNull();
});

it("lists All notes by group, the ungrouped types, the folders, and the types inside notes", async () => {
  const { posted } = await renderGroupView(loadOverview, {
    context: WORKSPACE,
    routes: scopeRoutes(),
    embedded: true,
  });

  const answer = screen
    .getByText("29 of 49 notes have a type,")
    .closest<HTMLElement>(".rz-answer")!;

  await waitFor(() => expect(answer).toHaveTextContent("with 5 problems."));
  expect(answer).toHaveTextContent("3 more match two types and count as neither. Show them");
  expect(ledgerLines().filter(isString)).toEqual([
    "Library 5",
    "People 2",
    "Planning 15",
    "No group 5",
    "No type, by folder 20",
    "Written inside other notes",
    "No notes yet",
  ]);
  // Every type with links, and not the one without any.
  expect(nodeNames()).toHaveLength(9);
  expect(nodeNames()[0]).toBe("No type, 20 notes, 11 links");

  fireEvent.click(within(answer).getByRole("button", { name: "Show them" }));
  fireEvent.click(within(answer).getByRole("button", { name: "5 problems" }));
  expect(opened(posted)).toEqual([{ type: OPEN_ISSUES_MESSAGE }, { type: OPEN_ISSUES_MESSAGE }]);

  // The node of the notes without a type opens the first folder that holds some.
  fireEvent.click(node("__untyped__"));
  await waitFor(() => expect(ledgerRow("Notes")).toHaveAttribute("data-selected", "true"));

  openRow("Tasks");
  expect(leaf()).toHaveTextContent("Written inside other notes7 tasks");
  openRow("Notices");
  expect(leaf()).toHaveTextContent("No notices yet");
  // A type in no group says so, and offers no Trace.
  expect(leaf()).toHaveTextContent("Type");
  expect(within(leaf()).queryByRole("button", { name: "Trace" })).toBeNull();
});

it("folds a group into one node on the map and out of the table, and opens it again", async () => {
  await renderGroupView(loadOverview, { context: WORKSPACE, routes: scopeRoutes() });

  fireEvent.click(within(table()).getByRole("button", { name: "Planning 15" }));
  await waitFor(() => expect(within(table()).queryByRole("button", { name: "Areas" })).toBeNull());
  expect(nodeNames()).toContain("Planning, 15 notes, 5 links, closed group of 5 types");

  fireEvent.keyDown(node("group:Planning"), { key: " " });
  await waitFor(() => expect(ledgerRow("Areas")).toHaveAttribute("data-selected", "true"));
  expect(node("Area")).toBeVisible();
});

it("shows the types before the links arrive", async () => {
  let release = () => {};

  const held = new Promise<void>((resolve) => {
    release = resolve;
  });

  await renderGroupView(loadOverview, {
    context: WORKSPACE,
    settle: false,
    routes: scopeRoutes({
      "GET /api/v1/ontology/shape": async (request) => {
        const part = request.query.get("parts");

        if (part === "links") await held;

        return jsonReply(
          part === "members"
            ? AGGREGATE_PARTS.members
            : part === "links"
              ? AGGREGATE_PARTS.links
              : AGGREGATE_PARTS.folders,
        );
      },
    }),
  });

  await waitFor(() => expect(ledgerRow("Areas")).toBeVisible());
  expect(await within(leaf()).findByText("Loading the links…")).toBeInTheDocument();
  expect(screen.queryByRole("group", { name: /map$/ })).toBeNull();

  release();

  await waitFor(() => expect(map()).toBeVisible());
});

it("fails one read without the others and retries it", async () => {
  let fail = true;

  await renderGroupView(loadOverview, {
    context: WORKSPACE,
    settle: false,
    routes: scopeRoutes({
      "GET /api/v1/ontology/shape": (request) => {
        const part = request.query.get("parts");

        if (part !== "members" && fail) return jsonReply({ error: "down" }, 500);

        return jsonReply(
          part === "members"
            ? AGGREGATE_PARTS.members
            : part === "links"
              ? AGGREGATE_PARTS.links
              : AGGREGATE_PARTS.folders,
        );
      },
    }),
  });

  await waitFor(() => expect(ledgerRow("Areas")).toBeVisible());
  const notice = await screen.findByText(/Could not read the links or the folders\./);
  // The page does not say that there are no links or folders.
  expect(within(leaf()).getByRole("alert")).toHaveTextContent("Could not load the links");
  expect(screen.queryByText("No type, by folder")).toBeNull();

  fail = false;
  fireEvent.click(
    within(notice.closest<HTMLElement>("[role=status]")!).getByRole("button", { name: "Retry" }),
  );

  await waitFor(() => expect(map()).toBeVisible());
  await waitFor(() => expect(ledgerRow("Inbox")).toBeVisible());
  expect(screen.queryByText(/Could not read/)).toBeNull();
});

it("says that the types could not be read, and tries again", async () => {
  let fail = true;

  await renderGroupView(loadOverview, {
    settle: false,
    routes: scopeRoutes({
      "GET /api/v1/display-groups": () =>
        fail ? jsonReply({ error: "down" }, 500) : jsonReply(SCOPE_GROUPS),
    }),
  });

  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent("Could not load the types");
  expect(screen.queryByText("Nothing here yet.")).toBeNull();

  fail = false;
  fireEvent.click(within(alert).getByRole("button", { name: "Retry" }));
  await waitFor(() => expect(ledgerRow("Areas")).toBeVisible());
});

it("says the index is rebuilding instead of listing empty counts", async () => {
  await renderGroupView(loadOverview, {
    context: WORKSPACE,
    routes: scopeRoutes({
      "GET /api/v1/ontology/shape": (request) =>
        jsonReply({
          ...(request.query.get("parts") === "members"
            ? AGGREGATE_PARTS.members
            : request.query.get("parts") === "links"
              ? AGGREGATE_PARTS.links
              : AGGREGATE_PARTS.folders),
          rebuilding: true,
          members: { ...AGGREGATE_MEMBERS, types: [] },
        }),
    }),
  });

  expect(screen.getByText("The index is rebuilding")).toBeVisible();
  expect(ledgerLines()).toHaveLength(1);
  expect(document.querySelector(".rz-answer")).toBeNull();
});

it("rereads problem counts when validation publishes a new generation", async () => {
  let generation = 3;
  let storyIssues = 2;

  const members = () => ({
    ...AGGREGATE_PARTS.members,
    members: {
      ...AGGREGATE_MEMBERS,
      types: (Array.isArray(AGGREGATE_MEMBERS.types) ? AGGREGATE_MEMBERS.types : []).map((entry) =>
        isJsonObject(entry) && entry.name === "Story"
          ? { ...entry, issueCount: storyIssues }
          : entry,
      ),
    },
  });

  const view = await renderGroupView(loadOverview, {
    routes: scopeRoutes({
      "GET /api/v1/ontology/shape": (request) =>
        request.query.get("parts") === "members"
          ? jsonReply(members())
          : jsonReply(AGGREGATE_PARTS.links),
      "GET /api/v2/validate": () =>
        jsonReply({ ...VALIDATION_ENVELOPE, generation, snapshot: { generation } }),
    }),
  });

  expect(ledgerRow("Stories")).toHaveTextContent("2 problems");
  generation = 4;
  storyIssues = 5;
  await view.emit("validation.invalidated");

  await waitFor(() => expect(ledgerRow("Stories")).toHaveTextContent("5 problems"));
});

it("reads the members part once, with the published validation generation", async () => {
  const view = await renderGroupView(loadOverview, { routes: scopeRoutes() });

  const members = view.http
    .requests("GET", "/api/v1/ontology/shape")
    .filter((request) => request.query.get("parts") === "members");

  expect(members).toHaveLength(1);
});

it("draws only the open row's group type by type when All notes holds many types", async () => {
  const many = Array.from({ length: 26 }, (_, index) => `Kind${index}`);
  const types = Array.isArray(AGGREGATE_MEMBERS.types) ? AGGREGATE_MEMBERS.types : [];

  await renderGroupView(loadOverview, {
    context: WORKSPACE,
    routes: scopeRoutes({
      "GET /api/v1/ontology/shape": (request) => {
        const part = request.query.get("parts");

        return jsonReply(
          part === "members"
            ? {
                ...AGGREGATE_PARTS.members,
                members: {
                  ...AGGREGATE_MEMBERS,
                  types: [...types, ...many.map((name) => ({ name, kind: "type", count: 1 }))],
                },
              }
            : part === "links"
              ? AGGREGATE_PARTS.links
              : AGGREGATE_PARTS.folders,
        );
      },
    }),
  });

  // The first row is a Library type, so Planning is one node.
  expect(nodeNames()).toContain("Planning, 15 notes, 5 links, closed group of 5 types");
  openRow("Areas");
  await waitFor(() => expect(node("Area")).toHaveAttribute("aria-pressed", "true"));
  expect(map().querySelector("[data-node='group:Planning']")).toBeNull();
});

it("keeps tiny ring segments at least four pixels long while filling the circle", async () => {
  const { compositionArcs } = await import("./overview-map-parts.tsx");

  const types = ["A", "B", "C", "D", "None"].map((name, index) => ({
    name,
    count: name === "None" ? 0 : index ? 1 : 10_000,
  }));

  const radius = 30;
  const circumference = 2 * Math.PI * (radius - (radius * 0.32) / 2);
  const arcs = compositionArcs(types, (name) => name, radius);

  expect(arcs.map((arc) => arc.name)).toEqual(["A", "B", "C", "D"]);
  expect(arcs.reduce((sum, arc) => sum + arc.share, 0)).toBeCloseTo(1);

  for (const arc of arcs) expect(arc.share * circumference).toBeGreaterThanOrEqual(4 - 1e-9);
  expect(arcs[0].share).toBeGreaterThan(arcs[1].share);
});

it("reveals exactly the advertised outside notes and exposes incomplete reads", async () => {
  const model = fixtureModel("Planning");

  const notes = Array.from({ length: 21 }, (_, index) => ({
    key: `outside-${index}`,
    path: `outside-${index}.md`,
    title: `Outside ${index}`,
    type: null,
    touches: ["record"],
  }));

  const { posted } = await renderGroupView(
    async () => {
      const { OutsideNotes } = await import("./briefing-activity.tsx");

      return {
        default: () => (
          <OutsideNotes
            model={model}
            outside={{ notes, byType: [], incomplete: true }}
            title="Outside the group"
            info="Linked notes"
            empty="None"
            limit={3}
          />
        ),
      };
    },
    { embedded: true },
  );

  const outside = screen.getByRole("region", { name: "Outside the group" });
  expect(outside.querySelectorAll("li")).toHaveLength(3);
  fireEvent.click(within(outside).getByRole("button", { name: "Show 18 more" }));
  expect(outside.querySelectorAll("li")).toHaveLength(21);
  expect(outside).toHaveTextContent("More notes may link to this group than are listed.");
  fireEvent.click(within(outside).getByRole("button", { name: "Search all notes" }));
  expect(posted).toContainEqual({ type: OPEN_SEARCH_MESSAGE, folder: "" });
});
