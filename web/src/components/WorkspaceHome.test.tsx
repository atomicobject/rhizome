import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { queryKeys } from "../api/queryKeys";
import type { OntologySummaryResponse, ViewCatalog } from "../api/types";
import { deferredReply, graphQLRequestBody, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient } from "../test/renderWithQueryClient";
import { HomeTab } from "./HomeTab";
import { parseNotesLocation } from "./notesRoute";
import { PinButton, ReadingList } from "./WorkspaceHomeParts";
import { MAX_PINS } from "./workspaceHomeModel";
import { homeHref } from "./workspaceHomeRoute";

const http = withFakeFetch();

const mixed: OntologySummaryResponse = {
  schemaPresent: true,
  totalNotes: 9,
  typedNotes: 6,
  untypedNotes: 3,
  ambiguousNotes: 0,
  issueNotes: 0,
  types: [
    { name: "Spec", pluralLabel: "Specs", displayGroup: "Delivery", count: 4 },
    { name: "Decision", pluralLabel: "Decisions", displayGroup: "Delivery", count: 2 },
  ],
  interfaces: [],
};

const plain: OntologySummaryResponse = {
  ...mixed,
  typedNotes: 0,
  untypedNotes: 9,
  types: [],
};

const catalog: ViewCatalog = {
  views: [],
  targets: [
    {
      kind: "workspace",
      name: "",
      choices: [{ id: "builtin:home", name: "Home", renderer: "home" }],
      defaultChoiceId: "builtin:home",
      panel: { kind: "none" },
    },
    {
      kind: "group",
      name: "Delivery",
      label: "Delivery & planning",
      choices: [],
      defaultChoiceId: "",
      panel: { kind: "none" },
    },
  ],
};

const README = `---
title: Readme
---
# Field guide

Notes from field visits and the dispatch desk. Start with the questions below.

## Who handles dispatch?

The dispatch desk routes every call. It keeps a log.
`;

const now = Date.now() / 1000;

const opened = (path: string, title: string, type?: string) => ({
  type,
  kind: "note",
  path,
  title,
  score: 0,
  titleMatches: [],
  pathMatches: [],
});

const noNodes = () => jsonReply({ data: { nodes: { items: [] } } });

function registerReads(summary: OntologySummaryResponse, tree = ["README.md"]) {
  http
    .onGraphQL("HomeTitles", noNodes)
    .onGraphQL("HomeNotes", noNodes)
    .json("GET", "/api/v1/ontology/summary", summary)
    .json("GET", "/api/v2/validate", { status: "never_ran", generation: 0 })
    .json("GET", "/api/v1/views", catalog)
    .json("GET", "/api/v1/files/tree", {
      path: "",
      entries: tree.map((path) => ({ name: path, path, kind: "note", hasChildren: false })),
    })
    .json("GET", "/api/v1/files/view", { path: "README.md", content: README })
    .json("GET", "/api/v1/ontology/shape", {
      rebuilding: false,
      totalNotes: 9,
      typedNotes: 6,
      untypedNotes: 3,
      ambiguousNotes: 0,
      folders: {
        rows: [
          { folder: "journal", total: 3, untyped: 3, typed: {}, untypedLinksTo: {} },
          { folder: "specs", total: 4, untyped: 0, typed: { Spec: 4 }, untypedLinksTo: {} },
        ],
      },
    })
    .json("GET", "/api/v1/ontology/types/__all__", {
      count: 9,
      notes: [
        {
          ref: { notePath: "journal/monday.md", kind: "NOTE" },
          path: "journal/monday.md",
          title: "Monday standup",
          hasIssues: false,
          updatedAt: now - 60,
        },
      ],
    })
    .json("GET", "/api/v1/find", {
      items: [opened("specs/search.md", "Search spec"), opened("specs/index.md", "Spec index")],
    })
    .on("POST", "/api/v1/find/opens", () => new Response(null, { status: 204 }));
}

function renderHome(services: Partial<Parameters<typeof HomeTab>[0]> = {}) {
  const location = parseNotesLocation("/notes", "", "");

  const props = {
    onOpenNote: vi.fn(),
    onSelectCollection: vi.fn(),
    onSelectGroup: vi.fn(),
    onOpenSearch: vi.fn(),
    ...services,
  };

  const rendered = renderWithQueryClient(
    <HomeTab
      summary={null}
      selection={location.selection}
      selectedType="__all__"
      location={location}
      editSession={{ session: null, replaceOps: async () => undefined, vaultKey: "vault" }}
      onStageOps={async () => undefined}
      {...props}
    />,
  );

  act(() =>
    rendered.queryClient.setQueryData(queryKeys.status(), {
      vaultName: "/Users/someone/Field notes",
    }),
  );

  return { ...rendered, ...props };
}

const homeParam = () => new URLSearchParams(window.location.search).get("home");

beforeEach(() => {
  window.history.replaceState(null, "", "/notes");
  window.localStorage.clear();
  window.HTMLElement.prototype.scrollIntoView = vi.fn();
});

describe("All notes Home", () => {
  it("opens with the vault's name, its introduction and questions, and its groups", async () => {
    registerReads(mixed);
    const home = renderHome();

    expect(await screen.findByRole("heading", { name: "Field notes" })).toBeVisible();
    expect(await screen.findByText("9 notes")).toBeVisible();
    expect(await screen.findByRole("heading", { name: "Field guide" })).toBeVisible();
    expect(screen.getByText(/Notes from field visits and the dispatch desk/)).toBeVisible();

    fireEvent.click(screen.getByRole("button", { name: "Open introduction" }));
    expect(home.onOpenNote).toHaveBeenCalledWith("README.md", "activate");

    const questions = screen.getByRole("region", { name: "Start with a question" });
    expect(within(questions).getByText("The dispatch desk routes every call.")).toBeVisible();
    fireEvent.click(within(questions).getByRole("button", { name: "Who handles dispatch?" }));
    expect(home.onOpenNote).toHaveBeenCalledWith("README.md#Who handles dispatch?", "activate");

    const explore = screen.getByRole("region", { name: "Explore the vault" });
    expect(within(explore).getByText("4 specs and 2 decisions")).toBeVisible();
    fireEvent.click(within(explore).getByRole("button", { name: "Delivery & planning" }));
    expect(home.onSelectGroup).toHaveBeenCalledWith("Delivery");

    // A project's side column follows its largest group, then the reader, then the counts.
    const group = screen.getByRole("region", { name: "From Delivery & planning" });
    fireEvent.click(within(group).getByRole("button", { name: "2 decisions" }));
    expect(home.onSelectCollection).toHaveBeenCalledWith("Decision");
    expect(screen.getByRole("region", { name: "Available information" })).toHaveTextContent(
      "Counts come from the 9 notes Rhizome has indexed, 3 of them without a note type.",
    );
    expect(screen.queryByRole("region", { name: "Browse the vault" })).toBeNull();

    expect(screen.getByRole("region", { name: "Files and notes" })).toBeVisible();
    expect(screen.queryByRole("searchbox", { name: "Search notes" })).toBeNull();
  });

  it("lists folders, not groups, for a vault without types", async () => {
    registerReads(plain);
    const home = renderHome();

    const folders = await screen.findByRole("region", { name: "Folders" });
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "About this page" })).toHaveAccessibleDescription(
        "9 notes in 2 folders",
      ),
    );
    expect(screen.queryByRole("region", { name: "Explore the vault" })).toBeNull();
    fireEvent.click(await within(folders).findByRole("button", { name: "journal" }));
    expect(home.onOpenSearch).toHaveBeenCalledWith({ folder: "journal" });

    // The feed holds 1 of 9 notes, so it never claims to show them all.
    const recent = screen.getByRole("region", { name: "Recently changed" });
    expect(within(recent).getByRole("button", { name: "Newest 1" })).toBeVisible();
    expect(within(recent).queryByRole("button", { name: /View all/ })).toBeNull();
  });

  it("offers search in the body of a folder vault without an introduction", async () => {
    registerReads(plain, []);
    const home = renderHome();
    const search = await screen.findByRole("searchbox", { name: "Search notes" });

    expect(screen.getByRole("region", { name: "Make this your starting point" })).toBeVisible();
    fireEvent.change(search, { target: { value: " standup " } });
    fireEvent.submit(search);
    expect(home.onOpenSearch).toHaveBeenCalledWith({ query: "standup" });
  });

  it("keeps opened notes beside a full reading list, which the reader can edit", async () => {
    registerReads(mixed);

    const notes = ["a", "b", "c", "d", "e", "f"].map((name) =>
      opened(`specs/${name}.md`, `Spec ${name.toUpperCase()}`),
    );

    http.json("GET", "/api/v1/find", { items: notes });
    // The index knows each note's type, so a note added by hand gets a detail line.
    http.onGraphQL("HomeTitles", () =>
      jsonReply({
        data: {
          nodes: {
            items: notes.map((note) => ({
              requestedRef: note.path,
              node: {
                path: note.path,
                title: note.title,
                resolvedType: "Spec",
              },
            })),
          },
        },
      }),
    );
    const home = renderHome();
    const reading = await screen.findByRole("region", { name: "Continue reading" });

    fireEvent.click(await within(reading).findByRole("button", { name: "Spec A" }));
    expect(home.onOpenNote).toHaveBeenCalledWith("specs/a.md", "activate");

    const find = http.requests("GET", "/api/v1/find")[0];
    expect(Object.fromEntries(find.query)).toMatchObject({ q: "", kind: "note", opened: "true" });

    // Pin four notes; the next opens still get rows of their own, and a fifth pin works.
    for (const name of ["A", "B", "C", "D", "E"]) {
      fireEvent.click(await screen.findByRole("button", { name: `Pin Spec ${name}` }));
      await waitFor(() =>
        expect(
          within(screen.getByRole("region", { name: "Reading list" })).getByRole("button", {
            name: `Spec ${name}`,
          }),
        ).toBeVisible(),
      );
    }

    const list = screen.getByRole("region", { name: "Reading list" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(5);
    expect(
      within(screen.getByRole("region", { name: "Continue reading" })).getByRole("button", {
        name: "Spec F",
      }),
    ).toBeVisible();

    fireEvent.click(within(list).getByRole("button", { name: "Edit the reading list" }));
    fireEvent.click(
      within(list).getByRole("button", { name: "Remove Spec A from the reading list" }),
    );
    await waitFor(() => expect(within(list).queryByRole("button", { name: "Spec A" })).toBeNull());

    fireEvent.click(within(list).getByRole("button", { name: "Add a note" }));
    fireEvent.change(within(list).getByRole("searchbox"), { target: { value: "spec" } });
    const matches = await within(list).findByRole("list", { name: "Matching notes" });
    fireEvent.click(await within(matches).findByRole("button", { name: "Spec F" }));
    await waitFor(() =>
      expect(within(list).getAllByRole("button", { name: /^Spec [A-F]$/ })).toHaveLength(5),
    );
    expect(within(list).getAllByText("Spec")).toHaveLength(5);
  });

  it("shows a new open even when the initial reading history is still loading", async () => {
    registerReads(plain);
    const first = deferredReply<{ items: [] }>();
    let initial = true;
    http.on("GET", "/api/v1/find", () => {
      if (initial) {
        initial = false;

        return first.promise;
      }

      return jsonReply({ items: [opened("journal/monday.md", "Monday standup")] });
    });
    renderHome();
    const recent = await screen.findByRole("region", { name: "Recently changed" });
    await waitFor(() => expect(initial).toBe(false));
    fireEvent.click(await within(recent).findByRole("button", { name: "Monday standup" }), {
      metaKey: true,
    });
    await waitFor(() => expect(http.count("POST", "/api/v1/find/opens")).toBe(1));
    const reading = await screen.findByRole("region", { name: "Continue reading" });
    expect(await within(reading).findByRole("button", { name: "Monday standup" })).toBeVisible();
    first.resolve({ items: [] });
  });

  it("opens a recent change beside Home", async () => {
    registerReads(plain);
    const home = renderHome();
    const recent = await screen.findByRole("region", { name: "Recently changed" });

    fireEvent.click(await within(recent).findByRole("button", { name: "Monday standup" }), {
      metaKey: true,
    });
    expect(home.onOpenNote).toHaveBeenCalledWith("journal/monday.md", "beside");
  });

  it("maps the vault by group and folder, inspects a choice, and goes back", async () => {
    registerReads(mixed);
    const home = renderHome();

    fireEvent.click(await screen.findByRole("button", { name: "All groups" }));
    expect(homeParam()).toBe("map");
    const map = await screen.findByRole("region", { name: "Vault map" });
    expect(within(map).getByText("1 group. Choose a group to see what it holds.")).toBeVisible();

    fireEvent.click(within(map).getByRole("button", { name: "Delivery & planning" }));
    expect(new URLSearchParams(window.location.search).get("area")).toBe("Delivery");
    const inspector = screen.getByRole("complementary", { name: "Selected place" });
    expect(within(inspector).getByRole("heading", { name: "Delivery & planning" })).toBeVisible();
    fireEvent.click(within(inspector).getByRole("button", { name: "Specs" }));
    expect(home.onSelectCollection).toHaveBeenCalledWith("Spec");

    fireEvent.click(within(map).getByRole("button", { name: "Folders" }));
    fireEvent.click(await within(map).findByRole("button", { name: "journal" }));
    expect(within(inspector).getByText("Selected folder")).toBeVisible();
    // Stacked below the list (no sticky column here), the inspector is brought into view.
    await waitFor(() => expect(window.HTMLElement.prototype.scrollIntoView).toHaveBeenCalled());

    act(() => {
      window.history.replaceState(null, "", "/notes");
      window.dispatchEvent(new PopStateEvent("popstate"));
    });
    expect(await screen.findByRole("region", { name: "Start with a question" })).toBeVisible();
  });

  it("catches up from a personal marker that only the reader moves", async () => {
    registerReads(plain);
    renderHome();

    const recent = await screen.findByRole("region", { name: "Recently changed" });
    fireEvent.click(await within(recent).findByRole("button", { name: "Newest 1" }));
    expect(homeParam()).toBe("recent");

    const feed = await screen.findByRole("region", { name: "Recently changed" });
    expect(within(feed).getByText(/1 recent change, grouped by day and note type/)).toBeVisible();
    fireEvent.click(within(feed).getByRole("button", { name: "Mark caught up" }));

    const caught = await screen.findByRole("region", { name: "Since you caught up" });
    expect(within(caught).getByText("Nothing changed after your marker.")).toBeVisible();
    expect(within(caught).getByText(/Caught up to here/)).toBeVisible();

    // The feed is bounded, so it says so and points at a complete index.
    expect(within(caught).getByText(/These are the newest 1 of 9 notes\./)).toBeVisible();
    fireEvent.click(within(caught).getByRole("button", { name: "Every note by folder" }));
    expect(homeParam()).toBe("map");
    expect(new URLSearchParams(window.location.search).get("map")).toBe("folders");
  });

  it("says what to do in an empty vault", async () => {
    registerReads({ ...plain, totalNotes: 0, untypedNotes: 0 });
    renderHome();

    expect(await screen.findByRole("heading", { name: "No notes yet" })).toBeVisible();
  });
});

const areas: OntologySummaryResponse = {
  ...mixed,
  types: [{ name: "Area", pluralLabel: "Areas", displayGroup: "Map", count: 4 }, ...mixed.types!],
};

const areaNodes = [
  { path: "areas/riders.md", title: "Rider experience", frontmatter: {}, content: "" },
  {
    path: "areas/booking.md",
    title: "Trip booking",
    frontmatter: { parent: "[[areas/riders]]" },
    content: "",
  },
  { path: "areas/platform.md", title: "Platform", frontmatter: {}, content: "" },
  {
    path: "areas/api.md",
    title: "API",
    frontmatter: { parent: "[[areas/platform]]" },
    content: "",
  },
];

describe("All notes Home, regressions from review", () => {
  it("never reports a failed recent read as nothing changed, and keeps the marker still", async () => {
    registerReads(plain);
    http.json("GET", "/api/v1/ontology/types/__all__", { error: "boom" }, 500);
    window.history.replaceState(null, "", homeHref({ mode: "recent" }));
    renderHome();

    const feed = await screen.findByRole("region", { name: "Recently changed" });
    expect(await within(feed).findByText(/Recent changes could not be loaded/)).toBeVisible();
    expect(within(feed).queryByText(/Nothing changed after your marker/)).toBeNull();
    expect(within(feed).getByRole("button", { name: "Mark caught up" })).toBeDisabled();

    http.json("GET", "/api/v1/ontology/types/__all__", {
      count: 1,
      notes: [
        {
          ref: { notePath: "journal/monday.md", kind: "NOTE" },
          path: "journal/monday.md",
          title: "Monday standup",
          hasIssues: false,
          updatedAt: now - 60,
        },
      ],
    });
    fireEvent.click(within(feed).getByRole("button", { name: "Retry" }));
    await waitFor(() =>
      expect(within(feed).getByRole("button", { name: "Mark caught up" })).toBeEnabled(),
    );
  });

  it("resolves question links against the vault and opens a fragment in the introduction", async () => {
    registerReads(mixed);
    http
      .json("GET", "/api/v1/files/view", {
        path: "README.md",
        content: [
          "# Field guide",
          "",
          "Notes from field visits.",
          "",
          "## Context",
          "",
          "- [Where am I?](#context)",
          "- [[a-agent-reliable|Is an added agent reliable?]]",
        ].join("\n"),
        links: [
          {
            target: "assertions/a-agent-reliable.md",
            resolvedNotePath: "assertions/a-agent-reliable.md",
            text: "a-agent-reliable",
            kind: "wikilink",
          },
        ],
      })
      .onGraphQL("HomeNotes", () =>
        jsonReply({
          data: {
            nodes: {
              items: [
                {
                  requestedRef: "assertions/a-agent-reliable.md",
                  node: {
                    path: "assertions/a-agent-reliable.md",
                    title: "Is an added agent reliable?",
                    resolvedType: "Assertion",
                    format: "markdown",
                    frontmatter: { headline: "Is an added agent reliable?" },
                    content: "---\nid: a\n---\n\nThe team doubts an added agent. It needs evals.",
                  },
                },
              ],
            },
          },
        }),
      );
    const home = renderHome();
    const questions = await screen.findByRole("region", { name: "Start with a question" });

    expect(await within(questions).findByText("The team doubts an added agent.")).toBeVisible();
    fireEvent.click(within(questions).getByRole("button", { name: "Is an added agent reliable?" }));
    expect(home.onOpenNote).toHaveBeenCalledWith("assertions/a-agent-reliable.md", "activate");
    fireEvent.click(within(questions).getByRole("button", { name: "Where am I?" }));
    expect(home.onOpenNote).toHaveBeenCalledWith("README.md#context", "activate");
  });

  it("opens questions in a vault without a schema, before any lookup, and drops dead links", async () => {
    registerReads({ ...plain, schemaPresent: false });
    // The index lookup never answers (a schema-free vault rejects it); questions must not wait on it.
    const lookup = deferredReply<unknown>();
    http
      .onGraphQL("HomeNotes", () => lookup.promise)
      .json("GET", "/api/v1/files/view", {
        path: "README.md",
        content: [
          "# Field guide",
          "",
          "Notes from field visits.",
          "",
          "## Context",
          "",
          "- [Where am I?](#context)",
          "- [[first-snow-on-route-6|Which bus?]]",
          "- [[nowhere|Who wrote this?]]",
        ].join("\n"),
        links: [
          {
            target: "field-visits/first-snow-on-route-6.md",
            resolvedNotePath: "field-visits/first-snow-on-route-6.md",
            text: "first-snow-on-route-6",
            kind: "wikilink",
          },
          { target: "nowhere", text: "nowhere", kind: "wikilink" },
        ],
      });
    const home = renderHome();
    const questions = await screen.findByRole("region", { name: "Start with a question" });

    fireEvent.click(await within(questions).findByRole("button", { name: "Which bus?" }));
    expect(home.onOpenNote).toHaveBeenCalledWith(
      "field-visits/first-snow-on-route-6.md",
      "activate",
    );
    // The schema-free reader opens whole notes, so the heading is dropped rather than an error opened.
    fireEvent.click(within(questions).getByRole("button", { name: "Where am I?" }));
    expect(home.onOpenNote).toHaveBeenCalledWith("README.md", "activate");
    expect(within(questions).queryByRole("button", { name: "Who wrote this?" })).toBeNull();
    lookup.resolve({ data: { nodes: { items: [] } } });
  });

  it("withholds caught-up claims while a refresh runs or fails, and marks only what it showed", async () => {
    registerReads(plain);
    window.history.replaceState(null, "", homeHref({ mode: "recent" }));
    const { queryClient } = renderHome();

    const feed = await screen.findByRole("region", { name: "Recently changed" });
    const mark = await within(feed).findByRole("button", { name: "Mark caught up" });
    await waitFor(() => expect(mark).toBeEnabled());
    fireEvent.click(mark);
    const caught = await screen.findByRole("region", { name: "Since you caught up" });
    expect(within(caught).getByText("Nothing changed after your marker.")).toBeVisible();

    // A refresh is in flight: the cached list cannot vouch for what changed since.
    const refresh = deferredReply<unknown>();
    http.on("GET", "/api/v1/ontology/types/__all__", () => refresh.promise);
    void queryClient.invalidateQueries({ queryKey: queryKeys.ontology.recent(100) });
    expect(await within(caught).findByText("Checking for newer changes…")).toBeVisible();
    expect(within(caught).queryByText("Nothing changed after your marker.")).toBeNull();
    expect(within(caught).getByRole("button", { name: "Mark caught up" })).toBeDisabled();
    expect(within(caught).queryByRole("button", { name: "Move marker" })).toBeNull();

    refresh.resolve({ error: "boom" }, 500);
    expect(await within(caught).findByText(/Recent changes could not be loaded/)).toBeVisible();
    expect(within(caught).getByRole("button", { name: "Mark caught up" })).toBeDisabled();
    expect(within(caught).queryByText("Nothing changed after your marker.")).toBeNull();

    // The marker sits at the newest change shown, so an edit made after it but
    // before the click still counts as new.
    http.json("GET", "/api/v1/ontology/types/__all__", {
      count: 2,
      notes: [
        {
          ref: { notePath: "journal/tuesday.md", kind: "NOTE" },
          path: "journal/tuesday.md",
          title: "Tuesday standup",
          hasIssues: false,
          updatedAt: now - 30,
        },
        {
          ref: { notePath: "journal/monday.md", kind: "NOTE" },
          path: "journal/monday.md",
          title: "Monday standup",
          hasIssues: false,
          updatedAt: now - 60,
        },
      ],
    });
    fireEvent.click(within(caught).getByRole("button", { name: "Retry" }));
    expect(await within(caught).findByText(/1 note changed after your marker/)).toBeVisible();
    expect(within(caught).getByRole("button", { name: "Tuesday standup" })).toBeVisible();
  });

  it("says the reading list is full instead of dropping a pin", () => {
    const notes = Array.from({ length: MAX_PINS }, (_, index) => ({
      path: `n${index}.md`,
      title: `Note ${index}`,
    }));

    const onAdd = vi.fn();
    render(
      <ReadingList
        notes={notes}
        details={new Map()}
        onOpen={vi.fn()}
        onRemove={vi.fn()}
        onAdd={onAdd}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: "Edit the reading list" }));
    expect(screen.queryByRole("button", { name: "Add a note" })).toBeNull();
    expect(
      screen.getByText("The reading list holds 12 notes. Remove one to add another."),
    ).toBeVisible();

    cleanup();
    const onToggle = vi.fn();
    render(<PinButton pinned={false} title="Fresh" full onToggle={onToggle} />);
    const pin = screen.getByRole("button", { name: "Pin Fresh" });
    expect(pin).toHaveAttribute("aria-disabled", "true");
    fireEvent.click(pin);
    expect(onToggle).not.toHaveBeenCalled();
  });

  it("opens a group's named default view, not the reader's last layout there", async () => {
    registerReads(mixed);
    http.json("GET", "/api/v1/views", {
      ...catalog,
      targets: [
        catalog.targets[0],
        {
          ...catalog.targets[1],
          choices: [
            { id: 'view:["delivery.home","custom"]', name: "Home", renderer: "custom" },
            { id: 'view:["group.sections","custom"]', name: "Sections", renderer: "custom" },
          ],
          defaultChoiceId: 'view:["delivery.home","custom"]',
        },
      ],
    });

    const home = renderHome({ onOpenView: vi.fn() });
    const explore = await screen.findByRole("region", { name: "Explore the vault" });

    fireEvent.click(await within(explore).findByRole("button", { name: "Open Home" }));
    expect(home.onOpenView).toHaveBeenCalledWith('view:["delivery.home","custom"]', {
      kind: "group",
      group: "Delivery",
    });
    fireEvent.click(screen.getByRole("button", { name: "Delivery & planning home" }));
    expect(home.onOpenView).toHaveBeenCalledTimes(2);
    expect(home.onSelectGroup).not.toHaveBeenCalled();
  });

  it("reads every area, keeps a subarea's card selected, and says when the map is partial", async () => {
    registerReads(areas);
    let first = 0;
    http.onGraphQL("HomeAreas", (request) => {
      // SAFETY: the HomeAreas operation always sends its typed variables.
      first = (JSON.parse(request.body || "{}") as { variables: { first: number } }).variables
        .first;

      return jsonReply({ data: { notes: { nodes: areaNodes, pageInfo: { truncated: true } } } });
    });
    renderHome();

    fireEvent.click(await screen.findByRole("button", { name: "All 4 areas" }));
    expect(first).toBeGreaterThan(200);
    const map = await screen.findByRole("region", { name: "Vault map" });
    expect(await within(map).findByText(/The map shows the first 4 areas of 4/)).toBeVisible();

    fireEvent.click(within(map).getByRole("button", { name: "Rider experience" }));
    const inspector = screen.getByRole("complementary", { name: "Selected place" });
    fireEvent.click(within(inspector).getByRole("button", { name: "Trip booking" }));
    expect(new URLSearchParams(window.location.search).get("area")).toBe("areas/booking.md");
    expect(within(map).getByRole("button", { name: "Rider experience" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
  });

  it("lists folders in a vault without groups, with the folder selected in the inspector", async () => {
    registerReads(plain, ["journal/monday.md"]);
    renderHome();

    fireEvent.click(await screen.findByRole("button", { name: "Browse all notes" }));
    const map = await screen.findByRole("region", { name: "Vault map" });
    fireEvent.click(within(map).getByRole("button", { name: "List" }));

    expect(within(map).getByText("2 folders. Choose a folder to see what it holds.")).toBeVisible();
    const inspector = screen.getByRole("complementary", { name: "Selected place" });
    expect(await within(inspector).findByRole("heading", { name: "journal" })).toBeVisible();
    // The folder's notes go by their titles, not their file names.
    expect(await within(inspector).findByRole("button", { name: "Monday standup" })).toBeVisible();
  });

  it("keeps the folder sort in the URL, so Back returns to it", async () => {
    registerReads(plain);
    renderHome();
    const folders = await screen.findByRole("region", { name: "Folders" });

    fireEvent.click(within(folders).getByRole("button", { name: "Last changed" }));
    expect(new URLSearchParams(window.location.search).get("sort")).toBe("latest");
    const sorted = window.location.href;

    fireEvent.click(screen.getByRole("button", { name: "Browse all notes" }));
    expect(homeParam()).toBe("map");
    act(() => {
      window.history.replaceState(null, "", sorted);
      window.dispatchEvent(new PopStateEvent("popstate"));
    });
    expect(
      within(await screen.findByRole("region", { name: "Folders" })).getByRole("button", {
        name: "Last changed",
      }),
    ).toHaveAttribute("aria-pressed", "true");
  });

  it("dates the last vault check from its Unix seconds", async () => {
    registerReads(plain);
    // Ten days ago in seconds; read as milliseconds it would land in January 1970.
    const checked = new Date(Date.now() - 10 * 24 * 3600 * 1000);
    http
      .json("GET", "/api/v2/validate", {
        status: "current_clean",
        health: "current_clean",
        generation: 1,
        publishedGeneration: 1,
        snapshot: {
          vaultIdentity: "vault",
          generation: 1,
          scope: "default",
          selectedChecks: ["broken_links"],
          startedAt: checked.getTime() / 1000 - 5,
          finishedAt: checked.getTime() / 1000,
          durationMs: 4,
          completion: "complete",
          issueCount: 3,
          errorCount: 3,
          affectedFileCount: 2,
          affectedNoteCount: 2,
          repairActionCount: 0,
          checks: [{ check: "broken_links", outcome: "completed", issueCount: 3, durationMs: 4 }],
        },
      })
      .json("POST", "/api/v1/validation/groups", {
        generation: 1,
        groups: [
          { check: "broken_links", issueCount: 3, affectedFileCount: 2, applicableRepairCount: 0 },
        ],
      });
    window.history.replaceState(null, "", homeHref({ mode: "recent" }));
    renderHome();

    const checks = await screen.findByRole("region", { name: "Vault checks" });
    const day = checked.toLocaleString(undefined, { month: "short", day: "numeric" });
    expect(within(checks).getByText(/^Checked/)).toHaveTextContent(`Checked ${day}`);
  });

  it("suggests a note named for the vault, which the reader can clear", async () => {
    registerReads(areas, ["notes.md"]);
    http
      .json("GET", "/api/v1/find", {
        items: [opened("concepts/field-notes-overview.md", "Field notes overview", "Concept")],
      })
      .json("GET", "/api/v1/files/view", {
        path: "concepts/field-notes-overview.md",
        content: "# Field notes overview\n\nWhat the vault holds and how to read it.\n",
      });
    http.onGraphQL("HomeAreas", () =>
      jsonReply({ data: { notes: { nodes: areaNodes, pageInfo: { truncated: false } } } }),
    );
    renderHome();

    expect(await screen.findByRole("heading", { name: "Field notes overview" })).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Clear" }));
    expect(
      await screen.findByRole("region", { name: "Make this your starting point" }),
    ).toBeVisible();
    expect(screen.queryByRole("heading", { name: "Field notes overview" })).toBeNull();
  });

  it("uses server-hydrated recent titles without issuing HomeTitles for recent notes", async () => {
    registerReads(areas);
    const titleCalls: string[][] = [];
    http
      .json("GET", "/api/v1/find", {
        items: [opened("assertions/a-dec-guide-gaps.md", "a-dec-guide-gaps", "Spec")],
      })
      .json("GET", "/api/v1/ontology/types/__all__", {
        count: 1,
        notes: [
          {
            ref: { notePath: "assertions/a-dec-guide-gaps.md", kind: "NOTE" },
            path: "assertions/a-dec-guide-gaps.md",
            title: "Setup guide had gaps",
            resolvedType: "Spec",
            hasIssues: false,
            updatedAt: now - 60,
          },
        ],
      })
      .onGraphQL("HomeTitles", (request) => {
        const refs = graphQLRequestBody(request).variables?.refs;
        titleCalls.push(Array.isArray(refs) ? refs.map(String) : []);

        return noNodes();
      })
      .onGraphQL("HomeAreas", () =>
        jsonReply({ data: { notes: { nodes: areaNodes, pageInfo: { truncated: false } } } }),
      );
    renderHome();

    const recent = await screen.findByRole("region", { name: "Recently changed" });
    expect(
      await within(recent).findByRole("button", { name: "Setup guide had gaps" }),
    ).toBeVisible();
    const reading = await screen.findByRole("region", { name: "Continue reading" });
    expect(
      await within(reading).findByRole("button", { name: "Setup guide had gaps" }),
    ).toBeVisible();
    expect(titleCalls).toEqual([]);
  });

  it("reserves HomeTitles for opened and pinned notes outside recent, waits for recent, and updates on stale changes", async () => {
    registerReads(areas);
    const recentReply = deferredReply<unknown>();
    const titleCalls: string[][] = [];

    http
      .on("GET", "/api/v1/view-preferences", (request) =>
        jsonReply({
          scope: JSON.parse(request.query.get("scope") ?? "{}"),
          revision: 1,
          values: {
            "home.pins": {
              intro: null,
              notes: [{ path: "old/pinned.md", title: "pinned" }],
            },
          },
          migrationClosed: true,
        }),
      )
      .json("GET", "/api/v1/find", {
        items: [opened("recent/in-list.md", "in-list", "Spec"), opened("old/opened.md", "opened")],
      })
      .on("GET", "/api/v1/ontology/types/__all__", () => recentReply.promise)
      .onGraphQL("HomeTitles", (request) => {
        const refs = graphQLRequestBody(request).variables?.refs;
        titleCalls.push(Array.isArray(refs) ? refs.map(String) : []);

        return jsonReply({
          data: {
            nodes: {
              items: [
                {
                  requestedRef: "old/opened.md",
                  node: { path: "old/opened.md", title: "Old Opened Title", resolvedType: "Spec" },
                },
                {
                  requestedRef: "old/pinned.md",
                  node: {
                    path: "old/pinned.md",
                    title: "Old Pinned Title",
                    resolvedType: "Spec",
                  },
                },
              ],
            },
          },
        });
      })
      .onGraphQL("HomeAreas", () =>
        jsonReply({ data: { notes: { nodes: areaNodes, pageInfo: { truncated: false } } } }),
      );

    const { queryClient } = renderHome();

    // Opened notes and pins have arrived while recent is still pending: HomeTitles must wait so it
    // does not fire a premature lookup for recent/in-list.md.
    await screen.findByRole("region", { name: "Continue reading" });
    expect(titleCalls).toEqual([]);

    recentReply.resolve({
      count: 120,
      notes: [
        {
          ref: { notePath: "recent/in-list.md", kind: "NOTE" },
          path: "recent/in-list.md",
          title: "Recent Hydrated Title",
          resolvedType: "Spec",
          hasIssues: false,
          updatedAt: now - 60,
        },
      ],
    });

    const reading = await screen.findByRole("region", { name: "Continue reading" });
    expect(
      await within(reading).findByRole("button", { name: "Recent Hydrated Title" }),
    ).toBeVisible();
    expect(await within(reading).findByRole("button", { name: "Old Opened Title" })).toBeVisible();
    const list = await screen.findByRole("region", { name: "Reading list" });
    expect(await within(list).findByRole("button", { name: "Old Pinned Title" })).toBeVisible();
    expect(within(list).getByText("Spec")).toBeVisible();
    expect(titleCalls).toEqual([["old/opened.md", "old/pinned.md"]]);

    // When both notes change and enter the recent list, their fresh recent titles and types win
    // immediately without firing another HomeTitles call or leaking stale placeholderData.
    http.json("GET", "/api/v1/ontology/types/__all__", {
      count: 120,
      notes: [
        {
          ref: { notePath: "old/pinned.md", kind: "NOTE" },
          path: "old/pinned.md",
          title: "Fresh Pinned Title",
          resolvedType: "Decision",
          hasIssues: false,
          updatedAt: now - 10,
        },
        {
          ref: { notePath: "old/opened.md", kind: "NOTE" },
          path: "old/opened.md",
          title: "Fresh Opened Title",
          resolvedType: "Decision",
          hasIssues: false,
          updatedAt: now - 20,
        },
        {
          ref: { notePath: "recent/in-list.md", kind: "NOTE" },
          path: "recent/in-list.md",
          title: "Recent Hydrated Title",
          resolvedType: "Spec",
          hasIssues: false,
          updatedAt: now - 60,
        },
      ],
    });
    await act(async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.ontology.all() });
    });

    expect(await within(list).findByRole("button", { name: "Fresh Pinned Title" })).toBeVisible();
    expect(within(list).getByText(/^Decision/)).toBeVisible();
    expect(
      await within(reading).findByRole("button", { name: "Fresh Opened Title" }),
    ).toBeVisible();

    // Once both notes are in the recent list, subsequent refreshes issue no further HomeTitles calls.
    const callsAfterMove = titleCalls.length;
    await act(async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.ontology.all() });
    });
    expect(titleCalls).toHaveLength(callsAfterMove);
  });

  it("still resolves opened note titles via HomeTitles when recent fails, and skips HomeTitles without a schema", async () => {
    registerReads(areas);
    const titleCalls: string[][] = [];
    http
      .json("GET", "/api/v1/ontology/types/__all__", { error: "boom" }, 500)
      .json("GET", "/api/v1/find", { items: [opened("old/opened.md", "opened")] })
      .onGraphQL("HomeTitles", (request) => {
        const refs = graphQLRequestBody(request).variables?.refs;
        titleCalls.push(Array.isArray(refs) ? refs.map(String) : []);

        return jsonReply({
          data: {
            nodes: {
              items: [
                {
                  requestedRef: "old/opened.md",
                  node: { path: "old/opened.md", title: "Recovered Title", resolvedType: "Spec" },
                },
              ],
            },
          },
        });
      })
      .onGraphQL("HomeAreas", () =>
        jsonReply({ data: { notes: { nodes: areaNodes, pageInfo: { truncated: false } } } }),
      );

    renderHome();
    const reading = await screen.findByRole("region", { name: "Continue reading" });
    expect(await within(reading).findByRole("button", { name: "Recovered Title" })).toBeVisible();
    expect(titleCalls).toEqual([["old/opened.md"]]);

    cleanup();
    titleCalls.length = 0;
    const summaryReply = deferredReply<OntologySummaryResponse>();
    registerReads({ ...plain, schemaPresent: false });
    http
      .on("GET", "/api/v1/ontology/summary", () => summaryReply.promise)
      .json("GET", "/api/v1/find", { items: [opened("old/untyped.md", "Untyped Heading")] })
      .onGraphQL("HomeTitles", (request) => {
        const refs = graphQLRequestBody(request).variables?.refs;
        titleCalls.push(Array.isArray(refs) ? refs.map(String) : []);

        return jsonReply({ error: "ontology schema unavailable" }, 400);
      });

    renderHome();
    // Recent and opened have settled while summary is still in flight; HomeTitles must wait.
    const bareReading = await screen.findByRole("region", { name: "Continue reading" });
    expect(
      await within(bareReading).findByRole("button", { name: "Untyped Heading" }),
    ).toBeVisible();
    await screen.findByRole("region", { name: "Recently changed" });
    expect(titleCalls).toEqual([]);

    summaryReply.resolve({ ...plain, schemaPresent: false });
    await screen.findByRole("region", { name: "Folders" });
    expect(titleCalls).toEqual([]);
  });
});
