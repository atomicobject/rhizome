import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { queryKeys } from "../api/queryKeys";
import type {
  OntologyEditSessionResponse,
  OntologySummaryResponse,
  ViewCatalog,
  ViewCatalogEntry,
} from "../api/types";
import { deferredReply, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient } from "../test/renderWithQueryClient";
import { HomeTab } from "./HomeTab";
import { parseNotesLocation } from "./notesRoute";
import { viewSelectionKey } from "../views/useViewSelection";
import { viewSegment } from "../test/workspaceView";
import { preferenceServer } from "../viewPreferences/testServer";

const http = withFakeFetch();

const summary: OntologySummaryResponse = {
  schemaPresent: true,
  totalNotes: 0,
  typedNotes: 0,
  untypedNotes: 0,
  ambiguousNotes: 0,
  issueNotes: 0,
  types: [],
  interfaces: [],
};

const custom: ViewCatalogEntry = {
  id: "group.generic",
  name: "Dashboard",
  source: { kind: "custom", entry: "index.html" },
  mount: { kind: "group", group: "*", default: true },
  variants: {},
  defaults: {},
  definition: {
    variants: {},
    apiVersion: "rhizome.view.v1",
    id: "group.generic",
    name: "Dashboard",
    source: { kind: "custom", entry: "index.html" },
    mount: { kind: "group", group: "*", default: true },
  },
};

function registerReads() {
  http
    .json("GET", "/api/v1/ontology/summary", summary)
    .json("GET", "/api/v2/validate", { status: "never_ran", generation: 0 });
}

function renderAll() {
  const location = parseNotesLocation("/notes", "", "");

  return renderWithQueryClient(
    <HomeTab
      summary={summary}
      selection={location.selection}
      selectedType="__all__"
      location={location}
      editSession={{ session: null, replaceOps: async () => undefined, vaultKey: "vault" }}
      onOpenNote={vi.fn()}
      onSelectCollection={vi.fn()}
      onStageOps={async () => undefined}
    />,
  );
}

function groupTab(group: string) {
  const location = parseNotesLocation(`/notes/group/${encodeURIComponent(group)}`, "", "");

  return (
    <HomeTab
      summary={summary}
      selection={location.selection}
      selectedType={null}
      location={location}
      editSession={{ session: null, replaceOps: async () => undefined, vaultKey: "vault" }}
      onOpenNote={vi.fn()}
      onSelectCollection={vi.fn()}
      onStageOps={async () => undefined}
    />
  );
}

function renderGroup(group: string) {
  const location = parseNotesLocation(`/notes/group/${encodeURIComponent(group)}`, "", "");

  return renderWithQueryClient(
    <HomeTab
      summary={summary}
      selection={location.selection}
      selectedType={null}
      location={location}
      editSession={{ session: null, replaceOps: async () => undefined, vaultKey: "vault" }}
      onOpenNote={vi.fn()}
      onSelectCollection={vi.fn()}
      onStageOps={async () => undefined}
    />,
  );
}

describe("mounted collection defaults", () => {
  it("waits for the catalog and launches a generic group view with the concrete group", async () => {
    registerReads();
    const pending = deferredReply<ViewCatalog>();
    http.on("GET", "/api/v1/views", () => pending.promise);
    renderGroup("Delivery");
    expect(screen.getByRole("status")).toHaveTextContent("Loading views");
    expect(screen.queryByTitle("Dashboard")).toBeNull();
    expect(http.count("GET", "/api/v1/graphs/global")).toBe(0);
    await act(async () =>
      pending.resolve({
        views: [custom],
        targets: [
          {
            kind: "group",
            name: "Delivery",
            defaultChoiceId: "dashboard",
            panel: { kind: "none" },
            choices: [
              { id: "builtin:overview", name: "Overview", renderer: "overview" },
              { id: "dashboard", name: "Dashboard", renderer: "custom", viewId: custom.id },
            ],
          },
        ],
      }),
    );
    const frame = await screen.findByTitle("Dashboard");
    const params = new URL(frame.getAttribute("src")!, "http://localhost").searchParams;
    expect(JSON.parse(params.get("context")!)).toEqual({ kind: "group", group: "Delivery" });
    expect(http.count("GET", "/api/v1/graphs/global")).toBe(0);
    await waitFor(() => expect(viewSegment("Dashboard")).toHaveAttribute("aria-pressed", "true"));
  });

  it("keeps the last view on screen while the next group's views load", async () => {
    registerReads();

    const target = (name: string) => ({
      kind: "group",
      name,
      defaultChoiceId: "dashboard",
      choices: [{ id: "dashboard", name: "Dashboard", renderer: "custom", viewId: custom.id }],
    });

    http.json("GET", "/api/v1/views", {
      views: [custom],
      targets: [target("Delivery"), target("Knowledge")],
    });
    const knowledge = deferredReply<Response>();
    http.on("GET", "/api/v1/view-preferences", (request) => {
      const scope = JSON.parse(request.query.get("scope") ?? "{}");
      const row = jsonReply({ scope, revision: 0, values: {}, migrationClosed: true });

      return request.query.get("scope")?.includes("Knowledge") ? knowledge.promise : row;
    });
    const { rerender } = renderWithQueryClient(groupTab("Delivery"));
    const delivery = await screen.findByTitle("Dashboard");

    rerender(groupTab("Knowledge"));
    expect(screen.getByTitle("Dashboard")).toBe(delivery);
    expect(screen.queryByText("Loading views…")).toBeNull();

    await act(async () =>
      knowledge.resolve(jsonReply({ scope: {}, revision: 0, values: {}, migrationClosed: true })),
    );
    await waitFor(() =>
      expect(screen.getAllByTitle("Dashboard").at(-1)!.getAttribute("src")).toContain("Knowledge"),
    );
  });

  it("does not mount workspace Home for a type URL while its slug is unresolved", async () => {
    const pending = deferredReply<OntologySummaryResponse>();
    http.on("GET", "/api/v1/ontology/summary", () => pending.promise);
    http.json("GET", "/api/v2/validate", { status: "never_ran", generation: 0 });
    http.json("GET", "/api/v1/views", { views: [], targets: [] });
    const location = parseNotesLocation("/notes/concept", "?presentation=kb.concepts", "");

    const { queryClient } = renderWithQueryClient(
      <HomeTab
        summary={null}
        selection={location.selection}
        selectedType={null}
        location={location}
        editSession={{ session: null, replaceOps: async () => undefined, vaultKey: "vault" }}
        onOpenNote={vi.fn()}
        onSelectCollection={vi.fn()}
        onStageOps={async () => undefined}
      />,
    );

    await waitFor(() =>
      expect(queryClient.getQueryState(queryKeys.views.catalog())?.status).toBe("success"),
    );
    expect(screen.getByText("Loading views…")).toBeInTheDocument();
    expect(http.count("GET", "/api/v1/ontology/types/__all__")).toBe(0);
    expect(http.count("POST", "/api/v1/graphql")).toBe(0);
  });

  it("waits for the summary before migrating an interface's legacy preference", async () => {
    const preferences = preferenceServer(http);
    const pending = deferredReply<OntologySummaryResponse>();
    http.on("GET", "/api/v1/ontology/summary", () => pending.promise);
    http.json("GET", "/api/v2/validate", { status: "never_ran", generation: 0 });
    http.json("GET", "/api/v1/views", { views: [], targets: [] });
    http.json("GET", "/api/v1/ontology/types/Story", { count: 0, notes: [] });
    http.json("GET", "/api/v1/graphs/global", { nodes: [], edges: [], truncated: false });
    window.localStorage.setItem("rhizome:notes:viewModeByType", JSON.stringify({ Story: "home" }));
    const location = parseNotesLocation("/notes/story", "", "");
    renderWithQueryClient(
      <HomeTab
        summary={null}
        selection={location.selection}
        selectedType="Story"
        location={location}
        editSession={{ session: null, replaceOps: async () => undefined, vaultKey: "vault" }}
        onOpenNote={vi.fn()}
        onSelectCollection={vi.fn()}
        onStageOps={async () => undefined}
      />,
    );
    await waitFor(() => expect(http.count("GET", "/api/v1/views")).toBe(1));
    // Let the catalog response settle while the summary is still pending.
    await act(() => new Promise((resolve) => setTimeout(resolve, 0)));
    expect(window.localStorage.getItem("rhizome:notes:viewModeByType")).toBe('{"Story":"home"}');
    expect(http.count("POST", "/api/v1/view-preferences/import")).toBe(0);
    await act(async () =>
      pending.resolve({ ...summary, interfaces: [{ name: "Story", count: 0, implementors: [] }] }),
    );
    await waitFor(() =>
      expect(
        preferences.read({
          viewId: "$selection",
          context: { kind: "interface", interface: "Story" },
        }).values.choice,
      ).toBe("builtin:overview"),
    );
    expect(
      preferences.read({ viewId: "$selection", context: { kind: "type", type: "Story" } }).values,
    ).toEqual({});
    expect(
      window.localStorage.getItem(viewSelectionKey("vault", { kind: "type", name: "Story" })),
    ).toBeNull();
  });

  it("leaves a type's note and link counts to its Briefing", async () => {
    registerReads();

    const briefing: ViewCatalogEntry = {
      ...custom,
      id: "type.briefing",
      name: "Briefing",
      mount: { kind: "type", type: "*" },
      definition: { ...custom.definition, id: "type.briefing", mount: { kind: "type", type: "*" } },
    };

    http.json("GET", "/api/v1/views", {
      views: [briefing],
      targets: [
        {
          kind: "type",
          name: "Story",
          defaultChoiceId: "briefing",
          choices: [
            { id: "briefing", name: "Briefing", renderer: "custom", viewId: briefing.id },
            { id: "table", name: "Table", renderer: "table", viewId: "generated.type.Story" },
          ],
        },
      ],
    });
    http.json("GET", "/api/v1/ontology/types/Story", {
      count: 2,
      notes: [{ path: "a.md", title: "A", relationCount: 3 }],
    });
    const location = parseNotesLocation("/notes/story", "", "");
    renderWithQueryClient(
      <HomeTab
        summary={{ ...summary, types: [{ name: "Story", count: 2 }] }}
        selection={location.selection}
        selectedType="Story"
        location={location}
        editSession={{ session: null, replaceOps: async () => undefined, vaultKey: "vault" }}
        onOpenNote={vi.fn()}
        onSelectCollection={vi.fn()}
        onStageOps={async () => undefined}
      />,
    );
    await screen.findByTitle("Briefing");
    await waitFor(() =>
      expect(http.count("GET", "/api/v1/ontology/types/Story")).toBeGreaterThan(0),
    );
    expect(
      http
        .requests("GET", "/api/v1/ontology/types/Story")
        .every((req) => req.query.get("notes") === "none"),
    ).toBe(true);
    expect(screen.queryByText("avg links")).toBeNull();
    expect(screen.queryByText("notes")).toBeNull();
  });

  it("uses ?notes=none for non-overview headers with distinct staged keys and full Overview reads", async () => {
    window.localStorage.clear();
    registerReads();
    http.json("GET", "/api/v1/graphs/global", { nodes: [], edges: [], truncated: false });

    const briefing: ViewCatalogEntry = {
      ...custom,
      id: "type.briefing",
      name: "Briefing",
      mount: { kind: "type", type: "Story" },
      definition: {
        ...custom.definition,
        id: "type.briefing",
        mount: { kind: "type", type: "Story" },
      },
    };

    http.json("GET", "/api/v1/views", {
      views: [briefing],
      targets: [
        {
          kind: "type",
          name: "Story",
          defaultChoiceId: "briefing",
          choices: [
            { id: "briefing", name: "Briefing", renderer: "custom", viewId: briefing.id },
            { id: "builtin:overview", name: "Overview", renderer: "overview" },
          ],
        },
      ],
    });

    let metadataVersion = 1;
    http
      .on(
        "GET",
        "/api/v1/ontology/types/Story",
        () =>
          jsonReply({
            type: {
              name: "Story",
              label: "Story",
              pluralLabel: metadataVersion === 1 ? "Stories" : "Stories Updated",
              description: "User stories",
            },
            count: metadataVersion === 1 ? 2 : 3,
          }),
        { when: (req) => req.query.get("notes") === "none" },
      )
      .on(
        "POST",
        "/api/v1/ontology/types/Story",
        () =>
          jsonReply({
            type: {
              name: "Story",
              label: "Story",
              pluralLabel: "Stories Staged",
              description: "User stories",
            },
            count: 4,
          }),
        { when: (req) => req.query.get("notes") === "none" },
      )
      .on(
        "GET",
        "/api/v1/ontology/types/Story",
        () =>
          jsonReply({
            type: {
              name: "Story",
              label: "Story",
              pluralLabel: "Stories",
              description: "User stories",
            },
            count: 2,
            notes: [
              { path: "stories/a.md", title: "Story Alpha", relationCount: 4, hasIssues: false },
              { path: "stories/b.md", title: "Story Beta", relationCount: 2, hasIssues: false },
            ],
          }),
        { when: (req) => !req.query.has("notes") },
      );

    const location = parseNotesLocation("/notes/story", "", "");

    const renderTab = (session: OntologyEditSessionResponse | null) => (
      <HomeTab
        summary={{ ...summary, types: [{ name: "Story", count: 2 }] }}
        selection={location.selection}
        selectedType="Story"
        location={location}
        editSession={{ session, replaceOps: async () => undefined, vaultKey: "vault" }}
        onOpenNote={vi.fn()}
        onSelectCollection={vi.fn()}
        onStageOps={async () => undefined}
      />
    );

    const { rerender, queryClient } = renderWithQueryClient(renderTab(null));
    await screen.findByRole("heading", { name: "Stories" });

    // Non-overview collection view sends only ?notes=none, never full notes.
    expect(
      http.requests("GET", "/api/v1/ontology/types/Story").map((req) => req.query.get("notes")),
    ).toEqual(["none"]);

    // Staged edit session posts to ?notes=none under a distinct staged key.
    const stagedSession: OntologyEditSessionResponse = {
      sessionId: "story-session",
      revision: 1,
      status: "dirty",
      hasUncommittedChanges: true,
      createdAt: "2026-12-19T00:00:00Z",
      updatedAt: "2026-12-19T00:00:00Z",
      ops: [],
    };

    rerender(renderTab(stagedSession));
    await screen.findByRole("heading", { name: "Stories Staged" });
    expect(
      http.requests("POST", "/api/v1/ontology/types/Story").map((req) => req.query.get("notes")),
    ).toEqual(["none"]);

    // Return to committed state and switch to Overview: full read is fetched without cache collision.
    rerender(renderTab(null));
    await screen.findByRole("heading", { name: "Stories" });
    fireEvent.click(viewSegment("Overview"));
    expect(await screen.findByText("Story Alpha")).toBeVisible();
    expect(screen.getByText("avg links").closest(".view-header__fact")).toHaveTextContent(
      "3 avg links",
    );
    expect(
      http.requests("GET", "/api/v1/ontology/types/Story").filter((req) => !req.query.has("notes"))
        .length,
    ).toBe(1);

    // Prefix invalidation on queryKeys.ontology.type("Story") invalidates both metadata and full keys.
    const fullBefore = http
      .requests("GET", "/api/v1/ontology/types/Story")
      .filter((req) => !req.query.has("notes")).length;

    const metaBefore = http
      .requests("GET", "/api/v1/ontology/types/Story")
      .filter((req) => req.query.get("notes") === "none").length;

    metadataVersion = 2;
    await act(async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.ontology.type("Story") });
    });
    await waitFor(() =>
      expect(
        http
          .requests("GET", "/api/v1/ontology/types/Story")
          .filter((req) => !req.query.has("notes")).length,
      ).toBe(fullBefore + 1),
    );
    fireEvent.click(viewSegment("Briefing"));
    await screen.findByRole("heading", { name: "Stories Updated" });
    expect(
      http
        .requests("GET", "/api/v1/ontology/types/Story")
        .filter((req) => req.query.get("notes") === "none").length,
    ).toBe(metaBefore + 1);
  });

  it("explains a summary failure on a group overview and retries", async () => {
    http.json("GET", "/api/v1/ontology/summary", { error: "offline" }, 503);
    http.json("GET", "/api/v2/validate", { status: "never_ran", generation: 0 });
    http.json("GET", "/api/v1/views", { views: [], targets: [] });
    renderGroup("Empty");
    expect(await screen.findByText(/Check that the Rhizome server is reachable/)).toBeVisible();
    expect(screen.queryByText(/No types are in/)).toBeNull();
    const before = http.count("GET", "/api/v1/ontology/summary");
    act(() => screen.getByRole("button", { name: "Retry connection" }).click());
    await waitFor(() =>
      expect(http.count("GET", "/api/v1/ontology/summary")).toBeGreaterThan(before),
    );
  });

  it("says so when a group overview has no types", async () => {
    registerReads();
    http.json("GET", "/api/v1/views", { views: [], targets: [] });
    renderGroup("Empty");
    expect(await screen.findByText("No types are in Empty.")).toBeVisible();
  });

  it("lists a group's own views when it has no types", async () => {
    registerReads();
    const view = { ...custom, id: "action-items.open", name: "Action Items" };
    http.json("GET", "/api/v1/views", {
      views: [{ ...view, mount: { kind: "standalone", group: "Work" } }],
      targets: [],
    });
    renderGroup("Work");
    expect(await screen.findByRole("link", { name: "Action Items" })).toHaveAttribute(
      "href",
      "/notes?view=action-items.open",
    );
    expect(screen.queryByText(/No types are in/)).toBeNull();
  });

  it("opens All notes on the workspace target's default with a workspace context", async () => {
    registerReads();

    const briefing: ViewCatalogEntry = {
      ...custom,
      id: "workspace.briefing",
      name: "Briefing",
      mount: { kind: "workspace" },
      definition: { ...custom.definition, id: "workspace.briefing", mount: { kind: "workspace" } },
    };

    http.json("GET", "/api/v1/views", {
      views: [briefing],
      targets: [
        {
          kind: "workspace",
          name: "",
          defaultChoiceId: "briefing",
          choices: [
            { id: "briefing", name: "Briefing", renderer: "custom", viewId: briefing.id },
            { id: "overview", name: "Overview", renderer: "custom", viewId: "workspace.overview" },
          ],
        },
      ],
    });
    renderAll();

    const frame = await screen.findByTitle("Briefing");
    const params = new URL(frame.getAttribute("src")!, "http://localhost").searchParams;
    expect(JSON.parse(params.get("context")!)).toEqual({ kind: "workspace" });
    await waitFor(() => expect(viewSegment("Briefing")).toHaveAttribute("aria-pressed", "true"));
    expect(viewSegment("Overview")).toHaveAttribute("aria-pressed", "false");
    expect(http.count("GET", "/api/v1/graphs/global")).toBe(0);
    expect(http.count("GET", "/api/v1/ontology/types/__all__")).toBe(0);
  });

  it("keeps Home, not a graph, when All notes cannot load its views", async () => {
    registerReads();
    http.json("GET", "/api/v1/views", { error: "offline" }, 503);
    http.json("GET", "/api/v1/ontology/types/__all__", { count: 0, notes: [] });
    renderAll();

    expect(await screen.findByText(/Home remains available/)).toBeVisible();
    expect(screen.getByText("No notes yet")).toBeVisible();
    expect(http.count("GET", "/api/v1/graphs/global")).toBe(0);
  });

  it("labels a group's built-in fallback Types when the catalog cannot load", async () => {
    registerReads();
    http.json("GET", "/api/v1/views", { error: "offline" }, 503);
    renderGroup("Delivery");

    expect(await screen.findByText(/Types remains available/)).toBeVisible();
    expect(screen.getByText("No types are in Delivery.")).toBeVisible();
    expect(screen.queryByText(/Overview/)).toBeNull();
  });
});
