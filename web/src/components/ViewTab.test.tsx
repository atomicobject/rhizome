import { fireEvent, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { ViewCatalogEntry, ViewExecuteResponse, ViewTableRow } from "../api/types";
import { emptyValidationSummariesReply, withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient } from "../test/renderWithQueryClient";
import { holdRecordRead, inLeaf, rowTitle } from "./ConfiguredView.testFixtures";
import { ViewTab } from "./ViewTab";
import type { ViewTab as ViewTabModel } from "./useNoteTabs";

const http = withFakeFetch();

const backlog: ViewCatalogEntry = {
  id: "planning.backlog",
  name: "Planning backlog",
  source: { kind: "query_recipe" },
  mount: { kind: "standalone", group: "Planning", order: 1 },
  defaults: { variant: "table" },
  variants: { table: { columns: [{ field: "title", label: "Title" }] } },
  definition: {
    apiVersion: "rhizome.view.v1",
    id: "planning.backlog",
    name: "Planning backlog",
    source: { kind: "query_recipe" },
    mount: { kind: "standalone" },
    variants: { table: { columns: [{ field: "title", label: "Title" }] } },
  },
};

const row: ViewTableRow = {
  ref: { notePath: "planning/next.md", kind: "NOTE" },
  path: "planning/next.md",
  title: "Next planning item",
  updatedAt: 1_713_000_000,
  hasIssues: false,
  fields: {},
};

const executed: ViewExecuteResponse = {
  view: backlog,
  variant: "table",
  state: {},
  capabilities: [],
  columns: backlog.variants.table?.columns ?? [],
  rows: [row],
  pageInfo: { total: 1, offset: 0, first: 25, returned: 1, hasMore: false },
  definitionFingerprint: "definition",
  sourceFingerprint: "source",
  executionFingerprint: "execution",
};

function viewTab(viewId: string, title = viewId): ViewTabModel {
  return { id: `view:${viewId}`, kind: "view", viewId, title };
}

function renderTab(tab: ViewTabModel, onTitle = vi.fn(), onOpenNote = vi.fn()) {
  renderWithQueryClient(
    <ViewTab
      tab={tab}
      active
      editSession={{ session: null, vaultKey: "vault" }}
      onOpenNote={onOpenNote}
      onStageOps={async () => undefined}
      onOpenIssues={vi.fn()}
      onTitle={onTitle}
    />,
  );

  return onTitle;
}

describe("ViewTab", () => {
  beforeEach(() => {
    holdRecordRead(http);
  });

  it.each(["read-only", "editable", "card"])(
    "preserves the embedded target when opening a %s record",
    async (presentation) => {
      const target = "planning/next.md#struct:item-fingerprint";

      const embedded = {
        ...row,
        ref: { ...row.ref, kind: "EMBEDDED" as const, structuralFingerprint: "item-fingerprint" },
        fields: { summary: row.title },
      };

      const card = { title: { field: "summary" }, fields: [] };
      const variant = presentation === "card" ? "card" : "table";

      const view = {
        ...backlog,
        availableVariants: ["table", "card"],
        defaults: { variant },
        variants: { ...backlog.variants, card },
      };

      const onOpenNote = vi.fn();
      http
        .json("GET", "/api/v1/views", { views: [view] })
        .json("GET", "/api/v2/validate", { status: "never_ran", generation: 0 })
        .json("POST", "/api/v1/views/planning.backlog/execute", {
          ...executed,
          view,
          variant,
          card,
          columns: [{ field: "summary", label: "Summary" }],
          rows: [embedded],
          capabilities: [
            {
              key: "summary",
              label: "Summary",
              sortable: false,
              groupable: false,
              edit:
                presentation === "editable"
                  ? { kind: "scalar", operation: "setField", field: "summary" }
                  : undefined,
            },
          ],
        })
        .on("POST", "/api/v1/validation/summaries", emptyValidationSummariesReply);
      renderTab(viewTab("planning.backlog"), vi.fn(), onOpenNote);

      await screen.findByText("1 record");
      const title = rowTitle("Next planning item");

      fireEvent.click(title, { ctrlKey: true });
      expect(onOpenNote).toHaveBeenLastCalledWith(target, "beside");

      // A click only shows it beside the list; Enter and the leaf open it.
      fireEvent.click(title);
      expect(onOpenNote).toHaveBeenCalledTimes(1);
      fireEvent.keyDown(title, { key: "Enter" });
      expect(onOpenNote).toHaveBeenLastCalledWith(target, "activate");
      fireEvent.click(inLeaf().getByRole("link", { name: /^Open/ }));
      expect(onOpenNote).toHaveBeenCalledTimes(3);
      expect(onOpenNote).toHaveBeenLastCalledWith(target, "activate");
    },
  );

  it("renders the configured table for a resolved catalog entry and reports its title", async () => {
    http
      .json("GET", "/api/v1/views", { views: [backlog] })
      .json("GET", "/api/v2/validate", { status: "never_ran", generation: 0 })
      .json("POST", "/api/v1/views/planning.backlog/execute", executed)
      .on("POST", "/api/v1/validation/summaries", emptyValidationSummariesReply);

    const onTitle = renderTab(viewTab("planning.backlog"));

    expect(await screen.findByText("1 record")).toBeInTheDocument();
    expect(rowTitle("Next planning item")).toBeVisible();
    expect(onTitle).toHaveBeenCalledWith("view:planning.backlog", "Planning backlog");

    // One layout needs no tabs, yet the page has the header line every page has.
    const header = within(screen.getByRole("banner"));
    expect(header.getByRole("heading", { name: "Planning backlog" })).toBeVisible();
    expect(header.getByRole("button", { name: "Filter" })).toBeVisible();
    expect(header.getByRole("button", { name: "Display options" })).toBeVisible();
    expect(screen.queryByRole("toolbar", { name: "Workspace view" })).toBeNull();
  });

  it("opens a native row with its complete embedded node identity", async () => {
    const ref = {
      notePath: "planning/next.md",
      kind: "EMBEDDED",
      nodeId: "task-1",
      fragment: "node:task-1",
      structuralFingerprint: "fingerprint",
    };

    const onOpenNode = vi.fn();
    http
      .json("GET", "/api/v1/views", { views: [backlog], targets: [] })
      .json("GET", "/api/v2/validate", { status: "never_ran", generation: 0 })
      .json("POST", "/api/v1/views/planning.backlog/execute", {
        ...executed,
        rows: [{ ...row, ref }],
      })
      .on("POST", "/api/v1/validation/summaries", emptyValidationSummariesReply);
    renderWithQueryClient(
      <ViewTab
        tab={viewTab(backlog.id)}
        active
        editSession={{ session: null, vaultKey: "vault" }}
        onOpenNote={vi.fn()}
        onOpenNode={onOpenNode}
        onStageOps={async () => undefined}
        onOpenIssues={vi.fn()}
        onTitle={vi.fn()}
      />,
    );
    await screen.findByText("1 record");
    fireEvent.keyDown(rowTitle("Next planning item"), { key: "Enter" });
    expect(onOpenNode).toHaveBeenCalledWith(ref, { beside: false });
  });

  it("shows the layout asked for on a narrow page, not the record open over the last one", async () => {
    const view = { ...backlog, availableVariants: ["table", "card"] };
    const layout = { viewId: view.id };

    http
      .json("GET", "/api/v1/views", {
        views: [view],
        targets: [
          {
            kind: "standalone",
            name: view.id,
            defaultChoiceId: "table",
            panel: { kind: "none" },
            choices: [
              { ...layout, id: "table", name: "Table", renderer: "table", variant: "table" },
              { ...layout, id: "cards", name: "Cards", renderer: "card", variant: "card" },
            ],
          },
        ],
      })
      .json("GET", "/api/v2/validate", { status: "never_ran", generation: 0 })
      .json("POST", "/api/v1/views/planning.backlog/execute", { ...executed, view })
      .on("POST", "/api/v1/validation/summaries", emptyValidationSummariesReply);
    const record = () => new URLSearchParams(window.location.search).get("record");

    window.history.replaceState({}, "", "/notes?view=planning.backlog&record=planning%2Fnext.md");
    renderTab(viewTab("planning.backlog"));

    fireEvent.click(await screen.findByRole("button", { name: "Cards" }));
    expect(record()).toBe("planning/next.md");

    const width = vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(390);
    fireEvent.click(screen.getByRole("button", { name: "Table" }));
    expect(record()).toBeNull();
    width.mockRestore();
    window.history.replaceState({}, "", "/");
  });

  it("reports an unknown view id once the catalog has loaded", async () => {
    http
      .json("GET", "/api/v1/views", { views: [] })
      .json("GET", "/api/v1/views/planning.retired", { error: "view not found" }, 404)
      .json("GET", "/api/v2/validate", { status: "never_ran", generation: 0 })
      .on("POST", "/api/v1/validation/summaries", emptyValidationSummariesReply);

    renderTab(viewTab("planning.retired", "Retired view"));

    expect(await screen.findByText("This view is no longer available")).toBeVisible();
    expect(screen.getByRole("heading", { name: "Retired view" })).toBeVisible();
  });

  it("says a view could not be read, instead of gone, when the server fails", async () => {
    http
      .json("GET", "/api/v1/views", { views: [] })
      .json("GET", "/api/v1/views/planning.retired", { error: "index is locked" }, 500)
      .json("GET", "/api/v2/validate", { status: "never_ran", generation: 0 })
      .on("POST", "/api/v1/validation/summaries", emptyValidationSummariesReply);

    renderTab(viewTab("planning.retired", "Retired view"));

    expect(await screen.findByRole("alert")).toHaveTextContent("Could not load this view");
    expect(screen.getByRole("button", { name: "Retry" })).toBeVisible();
    expect(screen.queryByText("This view is no longer available")).toBeNull();
  });
});
