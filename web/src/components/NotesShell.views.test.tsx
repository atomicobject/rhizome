import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { ViewCatalogEntry } from "../api/types";
import { graphQLRequestBody, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { inLeaf, inSheet } from "./ConfiguredView.testFixtures";
import { NotesShell } from "./NotesShell";
import { viewSegment } from "../test/workspaceView";
import {
  OPEN_SEARCH_MESSAGE,
  OPEN_VIEW_MESSAGE,
  type ViewMessage,
} from "../lib/customViewMessages";

import {
  emptyGraph,
  productType,
  interfaceSummary,
  summary,
  typeResponse,
  noteRow,
  viewEntry,
  capability,
  execution,
  editSession,
} from "./NotesShell.views.fixtures";

const http = withFakeFetch();

function registerReads(catalog: ViewCatalogEntry[], summaryResponse = summary()) {
  http
    .json("GET", "/api/v1/ontology/summary", summaryResponse)
    .json("GET", "/api/v1/ontology/types/__all__", typeResponse("All"))
    .json("POST", "/api/v1/ontology/types/__all__", typeResponse("All"))
    .json("GET", "/api/v1/ontology/types/ProductSpec", typeResponse())
    .json("POST", "/api/v1/ontology/types/ProductSpec", typeResponse())
    .onGraphQL("PublicNodeDetail", (request) => {
      const path = "specs/alpha.md";
      expect(graphQLRequestBody(request).variables?.ref).toBe(path);

      return jsonReply({
        data: {
          node: {
            ref: { ref: path, notePath: path, path, kind: "NOTE" },
            nodeId: `note:${path}`,
            nodeKind: "NOTE",
            path,
            title: "Alpha Spec",
            locator: { sourceLocator: path, status: "linkable", exists: true, requiresFix: false },
          },
        },
      });
    })
    .json("GET", "/api/v1/graphs/global", emptyGraph)
    // Editing focuses the row and loads its record context, including after save.
    .onGraphQL("PublicNodeDetail", () =>
      jsonReply({
        data: {
          node: {
            ref: {
              ref: "specs/alpha.md",
              kind: "NOTE",
              notePath: "specs/alpha.md",
              path: "specs/alpha.md",
            },
            nodeId: "note:specs/alpha.md",
            nodeKind: "NOTE",
            path: "specs/alpha.md",
            title: "Alpha Spec",
            locator: {
              sourceLocator: "specs/alpha.md",
              status: "linkable",
              exists: true,
              requiresFix: false,
            },
            content: "# Alpha Spec",
            localGraph: emptyGraph,
          },
        },
      }),
    )
    .json("GET", "/api/v1/views", {
      views: catalog,
      targets: catalog.map((view) => ({
        kind: view.mount.kind,
        name: view.mount.type ?? view.mount.interface ?? view.id,
        defaultChoiceId: "table:" + view.id,
        choices: [
          { id: "builtin:overview", name: "Overview", renderer: "overview" },
          {
            id: "table:" + view.id,
            name: "Table",
            renderer: "table",
            variant: "table",
            viewId: view.id,
          },
        ],
      })),
    })
    .json("GET", "/api/v2/validate", { status: "never_ran", generation: 0 });
}

describe("NotesShell configured views", () => {
  beforeEach(() => {
    window.history.replaceState({}, "", "/notes");
    window.localStorage.clear();
    window.sessionStorage.clear();
    // All notes Home reads display titles for the notes it lists, and the open one's fields and text.
    http
      .onGraphQL("HomeTitles", () => jsonReply({ data: { nodes: { items: [] } } }))
      .json("GET", "/api/v1/nodes/preview", { error: "not found" }, 404)
      .json("GET", "/api/v1/files/view", { path: "", content: "" });
    // The sidebar's Files panel reads the folder graph.
    http.json("GET", "/api/v1/graphs/folders", {
      files: [],
      links: [],
      nestedTypes: [],
      truncated: false,
    });
  });

  it("opens a standalone configured view in place of Home", async () => {
    const backlog = viewEntry("planning.backlog", "Planning backlog", {
      kind: "standalone",
      group: "Planning",
      order: 1,
    });

    registerReads([backlog]);
    http.json(
      "POST",
      "/api/v1/views/planning.backlog/execute",
      execution(backlog, [noteRow("planning/next.md", "Next planning item")]),
    );

    render(<NotesShell />);
    fireEvent.click(await screen.findByRole("button", { name: "Planning" }));
    const railRow = screen.getByRole("button", { name: "Planning backlog" });
    fireEvent.click(railRow);

    await waitFor(() => expect(window.location.search).toBe("?view=planning.backlog"));
    const tab = screen.getByRole("tab", { name: "Planning backlog", hidden: true });
    expect(tab).toHaveAttribute("aria-selected", "true");

    const panel = screen.getByRole("tabpanel", { name: "Planning backlog" });
    expect(panel).toHaveAttribute("id", "panel-view:planning.backlog");
    expect(await within(panel).findByRole("link", { name: "Next planning item" })).toBeVisible();
    expect(http.count("POST", "/api/v1/views/planning.backlog/execute")).toBe(1);

    // The rail follows the active tab: the view row is selected, no collection is.
    expect(railRow.className).toContain("is-selected");
    expect(screen.getByRole("button", { name: /^All notes/ }).className).not.toContain(
      "is-selected",
    );
  });

  it("shows interface implementors and opens the configured default in the type workspace", async () => {
    const productTable = viewEntry("products.default", "Product table", {
      kind: "type",
      type: "ProductSpec",
      default: true,
    });

    registerReads(
      [productTable],
      summary({ types: [productType], interfaces: [interfaceSummary] }),
    );
    http.json(
      "POST",
      "/api/v1/views/products.default/execute",
      execution(productTable, [noteRow("specs/alpha.md")]),
    );

    render(<NotesShell />);
    fireEvent.click(await screen.findByRole("button", { name: "Expand Other" }));
    fireEvent.click(await screen.findByRole("button", { name: "Expand SpecLike" }));
    expect(await screen.findByRole("button", { name: "ProductSpec (1)" })).toBeVisible();

    fireEvent.click(screen.getByRole("button", { name: "ProductSpec (1)" }));
    await waitFor(() => expect(window.location.pathname).toBe("/notes/product-spec"));
    expect(window.location.search).toBe("");
    const panel = screen.getByRole("tabpanel", { name: "Home" });
    await waitFor(() =>
      expect(viewSegment("Table", within(panel))).toHaveAttribute("aria-pressed", "true"),
    );
    expect(await within(panel).findByRole("link", { name: "Alpha Spec" })).toBeVisible();
  });

  it("limits the type workspace's Table to the records its URL names", async () => {
    const productTable = viewEntry("products.default", "Product table", {
      kind: "type",
      type: "ProductSpec",
      default: true,
    });

    registerReads([productTable], summary({ types: [productType] }));
    const filters: unknown[] = [];
    http.on("POST", "/api/v1/views/products.default/execute", (request) => {
      filters.push(JSON.parse(request.body || "null")?.filters);

      return jsonReply(execution(productTable, [noteRow("specs/alpha.md")]));
    });
    window.history.replaceState({}, "", "/notes/product-spec?records=specs%2Falpha.md");

    render(<NotesShell />);
    const panel = screen.getByRole("tabpanel", { name: "Home" });
    expect(await within(panel).findByText("Showing only the record you chose.")).toBeVisible();
    expect(filters.at(-1)).toEqual([{ field: "path", op: "in", values: ["specs/alpha.md"] }]);
  });

  it("keeps the open record when the layout changes, except where it would cover the new one", async () => {
    const productTable = viewEntry("products.default", "Product table", {
      kind: "type",
      type: "ProductSpec",
      default: true,
    });

    registerReads([productTable], summary({ types: [productType] }));
    const layout = { viewId: productTable.id };

    http
      .json("GET", "/api/v1/views", {
        views: [productTable],
        targets: [
          {
            kind: "type",
            name: "ProductSpec",
            defaultChoiceId: "table",
            panel: { kind: "none" },
            choices: [
              { ...layout, id: "table", name: "Table", renderer: "table", variant: "table" },
              { ...layout, id: "cards", name: "Cards", renderer: "card", variant: "card" },
              { id: "builtin:overview", name: "Overview", renderer: "overview" },
            ],
          },
        ],
      })
      .json(
        "POST",
        "/api/v1/views/products.default/execute",
        execution(productTable, [noteRow("specs/alpha.md")]),
      );
    window.history.replaceState({}, "", "/notes/product-spec?record=note%3Aspecs%2Falpha.md");
    const record = () => new URLSearchParams(window.location.search).get("record");

    render(<NotesShell />);
    const panel = screen.getByRole("tabpanel", { name: "Home" });
    await waitFor(() =>
      expect(inLeaf().getByRole("heading", { name: "Alpha Spec" })).toBeVisible(),
    );

    fireEvent.click(viewSegment("Cards", within(panel)));
    await waitFor(() =>
      expect(viewSegment("Cards", within(panel))).toHaveAttribute("aria-pressed", "true"),
    );
    expect(record()).toBe("note:specs/alpha.md");

    // A narrow page shows the record over the list, so a new layout starts without it.
    const width = vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(390);
    fireEvent.click(viewSegment("Table", within(panel)));
    await waitFor(() => expect(record()).toBeNull());
    width.mockRestore();

    // Only a collection reads `record` as its open one.
    window.history.replaceState({}, "", "/notes/product-spec?record=note%3Aspecs%2Falpha.md");
    fireEvent.click(viewSegment("Overview", within(panel)));
    await waitFor(() => expect(record()).toBeNull());
  });

  it("shows a staged edit and keeps the table on screen while the view refetches", async () => {
    const editable = viewEntry(
      "editable.notes",
      "Editable notes",
      { kind: "standalone", group: "Planning", order: 1 },
      "status",
    );

    const statusCapability = capability("status", {
      kind: "enum",
      operation: "setField",
      field: "status",
      options: ["draft", "published"],
    });

    const row = { ...noteRow("specs/alpha.md"), fields: { status: "draft" } };
    let releaseRefetch = () => {};

    const refetchGate = new Promise<void>((resolve) => (releaseRefetch = resolve));
    let executions = 0;
    registerReads([editable]);
    http.on("POST", "/api/v1/views/editable.notes/execute", async () => {
      executions += 1;

      if (executions === 1) return jsonReply(execution(editable, [row], [statusCapability]));
      await refetchGate;

      return jsonReply(
        execution(editable, [{ ...row, fields: { status: "published" } }], [statusCapability]),
      );
    });
    http.on("POST", "/api/v1/edit-sessions", (request) => {
      const body = JSON.parse(request.body || "null");

      return jsonReply({ ...editSession("dirty", true), ops: body.ops || [] });
    });

    window.history.replaceState({}, "", "/notes?view=editable.notes");
    render(<NotesShell />);
    const view = await screen.findByRole("region", { name: "Editable notes view" });
    await screen.findByText("1 record");
    fireEvent.click(inSheet().getByRole("button", { name: "Edit Status" }));
    await waitFor(() => expect(http.count("POST", "/api/v1/graphql")).toBeGreaterThan(0));
    fireEvent.change(inSheet().getByRole("combobox", { name: "Edit Status" }), {
      target: { value: "published" },
    });

    await waitFor(() => expect(executions).toBe(2));
    expect(view).toHaveAttribute("aria-busy", "true");
    expect(within(view).queryByText(/^Loading/)).toBeNull();
    expect(inSheet().getByRole("button", { name: "Edit Status" })).toHaveTextContent("Published");
    expect(inSheet().getByRole("img", { name: "Staged changes" })).toBeVisible();

    releaseRefetch();
    await waitFor(() => expect(view).toHaveAttribute("aria-busy", "false"));
    expect(inSheet().getByRole("button", { name: "Edit Status" })).toHaveTextContent("Published");
  });

  it("refreshes the active configured view after saving an edit session", async () => {
    const editable = viewEntry(
      "editable.notes",
      "Editable notes",
      {
        kind: "standalone",
        group: "Planning",
        order: 1,
      },
      "status",
    );

    const statusCapability = capability("status", {
      kind: "enum",
      operation: "setField",
      field: "status",
      options: ["draft", "published"],
    });

    const initialRow = { ...noteRow("specs/alpha.md"), fields: { status: "draft" } };
    const savedRow = { ...initialRow, fields: { status: "published" } };
    let committed = false;
    registerReads([editable]);
    http.on("POST", "/api/v1/views/editable.notes/execute", () =>
      jsonReply(execution(editable, [committed ? savedRow : initialRow], [statusCapability])),
    );
    http.json("POST", "/api/v1/edit-sessions", editSession("dirty", true));
    http.on("POST", "/api/v1/edit-sessions/edit-1/stage", (request) => {
      const body = JSON.parse(request.body || "null");

      return jsonReply({ ...editSession("dirty", true), ops: body.ops || [], revision: 2 });
    });
    http.on("POST", "/api/v1/edit-sessions/edit-1/commit", () => {
      committed = true;

      return jsonReply(editSession("clean", false));
    });

    window.history.replaceState({}, "", "/notes?view=editable.notes");
    render(<NotesShell />);
    await screen.findByText("1 record");
    fireEvent.click(inSheet().getByRole("button", { name: "Edit Status" }));
    const statusEditor = inSheet().getByRole("combobox", { name: "Edit Status" });
    await waitFor(() => expect(http.count("POST", "/api/v1/graphql")).toBeGreaterThan(0));
    fireEvent.change(statusEditor, { target: { value: "published" } });
    await waitFor(() => expect(screen.getByRole("button", { name: "Save" })).not.toBeDisabled());

    expect(await inLeaf().findByText("No other note links to this one yet.")).toBeVisible();

    const executionsBeforeSave = http.count("POST", "/api/v1/views/editable.notes/execute");
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(inSheet().getByRole("button", { name: "Edit Status" })).toHaveTextContent("Published"),
    );
    expect(http.count("POST", "/api/v1/edit-sessions/edit-1/commit")).toBe(1);
    expect(http.count("POST", "/api/v1/views/editable.notes/execute")).toBeGreaterThan(
      executionsBeforeSave,
    );
  });

  it("routes a framed view's workspace view and folder search requests", async () => {
    const custom = (id: string, name: string): ViewCatalogEntry => ({
      id,
      name,
      source: { kind: "custom", entry: "overview.tsx" },
      mount: { kind: "workspace" },
      defaults: {},
      variants: {},
      definition: {
        apiVersion: "rhizome.view.v1",
        id,
        name,
        source: { kind: "custom", entry: "overview.tsx" },
        mount: { kind: "workspace" },
        variants: {},
      },
    });

    registerReads([]);
    http.json("GET", "/api/v1/views", {
      views: [custom("workspace.briefing", "Briefing"), custom("workspace.overview", "Overview")],
      targets: [
        {
          kind: "workspace",
          name: "",
          defaultChoiceId: "briefing",
          choices: [
            { id: "briefing", name: "Briefing", renderer: "custom", viewId: "workspace.briefing" },
            { id: "overview", name: "Overview", renderer: "custom", viewId: "workspace.overview" },
          ],
        },
      ],
    });
    http.json("GET", "/api/v1/search", { matches: [], total: 0 });
    // The folder list opens on its first note.
    http.json("GET", "/api/v1/nodes/preview", {
      ref: "Notes/plan.md",
      path: "Notes/plan.md",
      title: "Plan",
      format: "markdown",
      fragmentResolved: true,
      fields: [],
      hasIssues: false,
    });

    const frame = (title: string) =>
      document.querySelector<HTMLIFrameElement>(`iframe[title="${title}"]`);

    const post = (title: string, data: ViewMessage) =>
      window.dispatchEvent(
        new MessageEvent("message", {
          source: frame(title)!.contentWindow,
          origin: window.location.origin,
          data,
        }),
      );

    render(<NotesShell />);
    await waitFor(() => expect(frame("Briefing")).not.toBeNull());
    post("Briefing", {
      type: OPEN_VIEW_MESSAGE,
      id: "workspace.overview",
      context: { kind: "workspace" },
    });
    await waitFor(() => expect(window.location.pathname).toBe("/notes"));
    expect(window.location.search).toBe("?presentation=workspace.overview");
    await waitFor(() => expect(frame("Overview")).not.toBeNull());

    post("Overview", { type: OPEN_SEARCH_MESSAGE, folder: "Notes", query: "plan" });
    await waitFor(() =>
      expect(new URLSearchParams(window.location.search).get("folder")).toBe("Notes"),
    );
    expect(new URLSearchParams(window.location.search).get("search")).toBe("plan");
    expect(screen.getByRole("tab", { name: /plan/, hidden: true })).toHaveAttribute(
      "aria-selected",
      "true",
    );

    fireEvent.click(screen.getByRole("button", { name: /^All notes/ }));
    await waitFor(() => expect(frame("Briefing")).not.toBeNull());
    post("Briefing", { type: OPEN_SEARCH_MESSAGE, folder: "notes" });
    await waitFor(() =>
      expect(screen.getByRole("tab", { name: /notes\//, hidden: true })).toHaveAttribute(
        "aria-selected",
        "true",
      ),
    );
    const params = new URLSearchParams(window.location.search);
    expect(params.get("search")).toBe("");
    expect(params.get("folder")).toBe("notes");
    expect(await screen.findByRole("heading", { name: "Notes in notes/" })).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Alpha Spec" })).toBeInTheDocument();

    // The vault root's own notes sit in no folder; "/" names the root.
    fireEvent.click(screen.getByRole("button", { name: /^All notes/ }));
    await waitFor(() => expect(frame("Briefing")).not.toBeNull());
    post("Briefing", { type: OPEN_SEARCH_MESSAGE, folder: "/" });
    expect(await screen.findByRole("heading", { name: "Notes in /" })).toBeInTheDocument();
    expect(new URLSearchParams(window.location.search).get("folder")).toBe("/");
    expect(await screen.findByText("No notes in /")).toBeInTheDocument();
  });

  it("opens a hidden view another view asks for, with its params", async () => {
    const custom = (id: string, name: string, hidden?: boolean): ViewCatalogEntry => {
      const mount: ViewCatalogEntry["mount"] = { kind: "standalone", ...(hidden && { hidden }) };
      const source: ViewCatalogEntry["source"] = { kind: "custom", entry: `${id}.tsx` };
      const params = [{ name: "item", kind: "string" as const, identity: true }];

      return {
        id,
        name,
        source,
        mount,
        defaults: {},
        variants: {},
        definition: {
          apiVersion: "rhizome.view.v1",
          id,
          name,
          source,
          mount,
          variants: {},
          params,
        },
      };
    };

    // The catalog leaves the hidden item view out; it is served by id.
    registerReads([]);
    http.json("GET", "/api/v1/views", { views: [custom("ws", "Workspace")], targets: [] });
    http.json("GET", "/api/v1/views/ws.item", custom("ws.item", "Item", true));
    window.history.replaceState({}, "", "/notes?view=ws");

    const frame = (title: string) =>
      document.querySelector<HTMLIFrameElement>(`iframe[title="${title}"]`);

    render(<NotesShell />);
    await waitFor(() => expect(frame("Workspace")).not.toBeNull());
    window.dispatchEvent(
      new MessageEvent("message", {
        source: frame("Workspace")!.contentWindow,
        origin: window.location.origin,
        data: {
          type: OPEN_VIEW_MESSAGE,
          id: "ws.item",
          context: { kind: "standalone" },
          params: { item: "proposal:k-1" },
        },
      }),
    );

    await waitFor(() => expect(window.location.search).toBe("?view=ws.item&item=proposal%3Ak-1"));
    expect(await screen.findByRole("tab", { name: "Item", hidden: true })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await waitFor(() => expect(frame("Item")).not.toBeNull());
  });
});
