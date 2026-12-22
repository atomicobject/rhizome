import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, onTestFinished, vi } from "vitest";

import type { ViewCatalogEntry, ViewExecuteResponse } from "../api/types";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { clearPreferenceStores } from "../viewPreferences/store";
import { ConfiguredView } from "./ConfiguredView";
import {
  addFilter,
  baseView,
  boardExecution,
  execution,
  executionWithMoreRows,
  filterFieldOptionLabels,
  firstRow,
  flushFilterDebounce,
  holdFilterDebounce,
  inSheet,
  openViewOptions,
  renderView,
  rowOf,
  rowTitle,
  rowTitles,
} from "./ConfiguredView.testFixtures";

describe("ConfiguredView states and controls", () => {
  it("keeps Find, Filter, and View in the header and the rest one click away", () => {
    const onRefresh = vi.fn();
    renderView({ onRefresh });

    expect(screen.getByRole("searchbox", { name: "Search view" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Filter" })).toBeVisible();
    expect(screen.queryByRole("button", { name: "Add filter" })).toBeNull();
    expect(screen.queryByRole("checkbox", { name: /Problems on this page/ })).toBeNull();

    for (const name of [/^Save view/, "Refresh view"]) {
      expect(screen.queryByRole("button", { name })).toBeNull();
    }

    fireEvent.click(screen.getByRole("button", { name: "Filter" }));
    expect(screen.getByRole("button", { name: "Add filter" })).toBeVisible();

    const options = screen.getByRole("button", { name: "Display options" });
    expect(options).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(options);
    expect(options).toHaveAttribute("aria-expanded", "true");
    const panel = screen.getByRole("group", { name: "Display options" });
    expect(within(panel).getByRole("combobox", { name: "Group by" })).toBeVisible();
    expect(within(panel).getByRole("group", { name: "Visible columns" })).toBeVisible();
    expect(within(panel).getByRole("button", { name: /^Save view/ })).toBeVisible();
    fireEvent.click(within(panel).getByRole("button", { name: "Refresh view" }));
    expect(onRefresh).toHaveBeenCalledOnce();

    // Escape closes the options and returns focus to their button.
    within(panel).getByRole("combobox", { name: "Group by" }).focus();
    fireEvent.keyDown(document.activeElement!, { key: "Escape" });
    expect(options).toHaveAttribute("aria-expanded", "false");
    expect(options).toHaveFocus();
    expect(screen.queryByRole("group", { name: "Visible columns" })).toBeNull();
  });

  it("focuses Find in view on ⌘F", () => {
    renderView();

    fireEvent.keyDown(window, { key: "f", metaKey: true });
    expect(screen.getByRole("searchbox", { name: "Search view" })).toHaveFocus();
  });

  it("shows a sort by a source key under its field's option", () => {
    const result = execution();
    result.capabilities = [
      ...(result.capabilities ?? []),
      {
        key: "priority",
        label: "Priority",
        sortable: true,
        groupable: true,
        filterOps: ["eq"],
        sourceKeys: ["frontmatter.priority"],
      },
    ];
    renderView({
      execution: result,
      state: { page: { offset: 0, first: 25 }, sort: [{ field: "frontmatter.priority" }] },
    });

    openViewOptions();
    expect(screen.getByLabelText("Sort by")).toHaveDisplayValue("Priority");
  });

  it("marks Display options when the shared view has unsaved changes", () => {
    renderView({ state: { sort: [{ field: "title", direction: "desc" }] } });

    expect(screen.getByRole("button", { name: "Display options, unsaved changes" })).toBeVisible();
  });

  it("renders loading, error, and empty states", () => {
    const onStateChange = vi.fn();

    const { rerender } = render(
      <ConfiguredView
        view={baseView}
        execution={null}
        loading={true}
        error={null}
        state={{}}
        onStateChange={() => {}}
        onRefresh={() => {}}
        onOpenRow={() => {}}
      />,
    );

    expect(screen.getByRole("status")).toHaveTextContent("Loading product spec records…");

    rerender(
      <ConfiguredView
        view={baseView}
        execution={execution()}
        loading={true}
        error={null}
        state={{}}
        onStateChange={() => {}}
        onRefresh={() => {}}
        onOpenRow={() => {}}
      />,
    );
    // A refresh keeps the rows on screen and marks the region busy.
    expect(screen.getByRole("region", { name: "Spec Table view" })).toHaveAttribute(
      "aria-busy",
      "true",
    );
    expect(rowTitles()).toEqual(["Alpha Spec", "Bravo Spec"]);

    rerender(
      <ConfiguredView
        view={baseView}
        execution={null}
        loading={false}
        error="View failed"
        state={{}}
        onStateChange={() => {}}
        onRefresh={() => {}}
        onOpenRow={() => {}}
      />,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("Could not load product spec records");
    expect(screen.getByRole("alert")).toHaveTextContent("View failed");

    rerender(
      <ConfiguredView
        view={baseView}
        execution={null}
        loading={false}
        error={{
          message: "View failed with details",
          status: 400,
          code: "invalid_request",
          details: { field: "done", op: "contains" },
        }}
        state={{}}
        onStateChange={() => {}}
        onRefresh={() => {}}
        onOpenRow={() => {}}
      />,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("View failed with details");
    expect(screen.queryByText(/ran into a problem/)).toBeNull();
    fireEvent.click(screen.getByText("Details"));
    expect(screen.getByText(/invalid_request/)).toBeVisible();
    expect(screen.getByText(/"field": "done"/)).toBeVisible();

    // A server fault says so in plain words, and keeps its own under Details.
    rerender(
      <ConfiguredView
        view={baseView}
        execution={null}
        loading={false}
        error={{ message: "ambiguous source span identity", status: 500, code: "INTERNAL" }}
        state={{}}
        onStateChange={() => {}}
        onRefresh={() => {}}
        onOpenRow={() => {}}
      />,
    );
    expect(screen.getByText(/ran into a problem/)).toBeVisible();
    expect(screen.getByText(/ambiguous source span identity/)).toHaveTextContent("Status: 500");

    rerender(
      <ConfiguredView
        view={baseView}
        execution={execution([])}
        loading={false}
        error={null}
        state={{ search: "nothing" }}
        onStateChange={onStateChange}
        onRefresh={() => {}}
        onOpenRow={() => {}}
      />,
    );
    // No match offers a way back; the count is announced.
    expect(screen.getByText("No product spec records match “nothing”")).toBeVisible();
    expect(screen.getAllByRole("status").map((status) => status.textContent)).toContain(
      "0 records",
    );
    fireEvent.click(screen.getByRole("button", { name: "Clear search and filters" }));
    expect(onStateChange).toHaveBeenLastCalledWith(
      expect.objectContaining({ search: "", filters: [], filterPreset: "" }),
    );
  });
  it("renders configured columns, group header rows, rows, and row identity", () => {
    const onOpenRow = vi.fn();
    renderView({ onOpenRow });

    expect(screen.getByRole("region", { name: "Spec Table view" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Active 1" })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    expect(screen.getByRole("button", { name: "Draft 1" })).toHaveAttribute(
      "aria-expanded",
      "true",
    );

    const headers = screen.getAllByRole("columnheader").map((header) => header.textContent?.trim());
    // The title's head says what the rows are.
    // The table groups by Status, so its column would only repeat the group.
    expect(headers).toEqual(["Product spec", "ID", "Updated"]);

    const firstTableRow = rowOf("Alpha Spec");
    expect(firstTableRow).toHaveTextContent("Alpha Spec");
    expect(firstTableRow).not.toHaveTextContent("active");
    expect(firstTableRow).toHaveTextContent("SPEC-0001");
    expect(firstTableRow).not.toHaveTextContent("docs/specs/alpha.md");

    fireEvent.keyDown(rowTitle("Alpha Spec"), { key: "Enter" });
    expect(onOpenRow).toHaveBeenCalledWith(firstRow, "activate");
  });
  it("does not expose a sort action for an explicitly unsortable column", () => {
    const result = execution();
    result.capabilities = result.capabilities?.map((capability) =>
      capability.key === "title" ? { ...capability, sortable: false } : capability,
    );

    renderView({ execution: result });

    expect(screen.getByRole("button", { name: /^Sort ID/ })).toBeVisible();
    expect(screen.queryByRole("button", { name: /^Sort Product spec/ })).toBeNull();
    expect(screen.getByRole("columnheader", { name: "Product spec" })).toHaveTextContent(
      "Product spec",
    );
  });
  it("shows execution warnings once in every presentation, including an unavailable board", () => {
    const variants = ["table", "card", "kanban"] as const;

    const variantsConfig = {
      table: baseView.variants.table,
      card: { title: "title" },
      kanban: { columnField: "frontmatter.spec-status" },
    };

    const view = {
      ...baseView,
      variants: variantsConfig,
      availableVariants: [...variants],
      definition: { ...baseView.definition, variants: variantsConfig },
    };

    for (const [index, variant] of [...variants, "kanban" as const].entries()) {
      const result = boardExecution();
      result.view = view;
      result.variant = variant;
      result.warnings = [{ code: "partial_results", message: "Some rows were omitted." }];

      if (index === 3) result.board = undefined;

      const rendered = renderView({
        view,
        execution: result,
        state: { variant, page: { offset: 0, first: 25 } },
      });

      expect(screen.getAllByText("Some rows were omitted.")).toHaveLength(1);
      rendered.unmount();
    }
  });
  it("collapses group rows and hides nested descendants", () => {
    renderView({
      execution: {
        ...execution(),
        groups: [
          {
            field: "frontmatter.spec-status",
            key: "frontmatter.spec-status=active",
            label: "Active",
            value: "active",
            count: 1,
            depth: 0,
            rowStart: 0,
            rowEnd: 1,
            children: [
              {
                field: "frontmatter.id",
                key: "frontmatter.spec-status=active/frontmatter.id=SPEC-0001",
                label: "SPEC-0001",
                value: "SPEC-0001",
                count: 1,
                depth: 1,
                rowStart: 0,
                rowEnd: 1,
              },
            ],
          },
          {
            field: "frontmatter.spec-status",
            key: "frontmatter.spec-status=draft",
            label: "Draft",
            value: "draft",
            count: 1,
            depth: 0,
            rowStart: 1,
            rowEnd: 2,
            collapsedByDefault: true,
            children: [
              {
                field: "frontmatter.id",
                key: "frontmatter.spec-status=draft/frontmatter.id=SPEC-0002",
                label: "SPEC-0002",
                value: "SPEC-0002",
                count: 1,
                depth: 1,
                rowStart: 1,
                rowEnd: 2,
              },
            ],
          },
        ],
      },
    });

    expect(screen.getByRole("button", { name: "Active 1" })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    expect(screen.getByRole("button", { name: "SPEC-0001 1" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Draft 1" })).toHaveAttribute(
      "aria-expanded",
      "false",
    );
    expect(screen.queryByRole("button", { name: "SPEC-0002 1" })).toBeNull();
    expect(inSheet().queryByRole("link", { name: "Bravo Spec" })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "Active 1" }));
    expect(screen.getByRole("button", { name: "Active 1" })).toHaveAttribute(
      "aria-expanded",
      "false",
    );
    expect(screen.queryByRole("button", { name: "SPEC-0001 1" })).toBeNull();
    expect(inSheet().queryByRole("link", { name: "Alpha Spec" })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "Draft 1" }));
    expect(screen.getByRole("button", { name: "Draft 1" })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    expect(screen.getByRole("button", { name: "SPEC-0002 1" })).toBeVisible();
    expect(rowTitle("Bravo Spec")).toBeVisible();
  });
  it("resets column visibility to the new view's columns when the view changes", () => {
    const viewFor = (id: string, fields: string[]): ViewCatalogEntry => ({
      ...baseView,
      id,
      name: id,
      variants: { table: { columns: fields.map((field) => ({ field, label: field })) } },
    });

    const executionFor = (view: ViewCatalogEntry): ViewExecuteResponse => ({
      ...execution([firstRow]),
      view,
      columns: view.variants.table?.columns ?? [],
    });
    // The views share one column: the old behaviour narrowed the new view down
    // to that intersection instead of showing its configured columns.

    const viewA = viewFor("view.a", ["title", "alpha"]);
    const viewB = viewFor("view.b", ["title", "charlie", "delta"]);

    const columnHeaderLabels = () =>
      screen.getAllByRole("columnheader").map((header) => header.textContent);

    const rendered = render(
      <ConfiguredView
        view={viewA}
        execution={executionFor(viewA)}
        loading={false}
        error={null}
        state={{ page: { offset: 0, first: 25 } }}
        onStateChange={() => {}}
        onRefresh={() => {}}
        onOpenRow={() => {}}
      />,
    );

    expect(columnHeaderLabels()).toEqual(["Product spec", "alpha"]);

    rendered.rerender(
      <ConfiguredView
        view={viewB}
        execution={executionFor(viewB)}
        loading={false}
        error={null}
        state={{ page: { offset: 0, first: 25 } }}
        onStateChange={() => {}}
        onRefresh={() => {}}
        onOpenRow={() => {}}
      />,
    );

    expect(columnHeaderLabels()).toEqual(["Product spec", "charlie", "delta"]);
  });
  it("orders all available columns by importance and keeps detail fields hidden by default", () => {
    const baseExecution = execution([
      { ...firstRow, fields: { ...firstRow.fields, detailNote: "More context" } },
    ]);

    const capabilities = (baseExecution.capabilities ?? []).map((capability) => ({
      ...capability,
      importance:
        capability.key === "title" || capability.key === "frontmatter.id"
          ? ("KEY" as const)
          : capability.key === "updatedAt"
            ? ("DETAIL" as const)
            : ("NORMAL" as const),
    }));

    capabilities.push({
      key: "detailNote",
      label: "Detail note",
      canonicalField: "detailNote",
      importance: "DETAIL",
      sortable: true,
      groupable: false,
    });

    renderView({ execution: { ...baseExecution, capabilities } });

    expect(screen.queryByRole("columnheader", { name: "Detail note" })).toBeNull();
    openViewOptions();
    openViewOptions();
    const columns = screen.getByRole("group", { name: "Visible columns" });
    expect(
      within(columns)
        .getAllByRole("checkbox")
        .map((checkbox) => checkbox.parentElement?.textContent),
    ).toEqual(["Title", "ID", "Status", "Updated", "Detail note"]);

    fireEvent.click(within(columns).getByLabelText("Detail note"));
    expect(screen.getByRole("columnheader", { name: "Detail note" })).toBeVisible();
    expect(inSheet().getByText("More context")).toBeVisible();
  });
  it("remembers the column choice for the view after a remount", async () => {
    onTestFinished(clearPreferenceStores);
    const rendered = renderView({ vaultKey: "vault" });
    await screen.findByRole("button", { name: /^Display options/ });
    openViewOptions();
    await screen.findByRole("button", { name: /^Display options/ });
    openViewOptions();
    fireEvent.click(
      within(screen.getByRole("group", { name: "Visible columns" })).getByLabelText("Status"),
    );
    expect(screen.queryByRole("columnheader", { name: "Status" })).toBeNull();

    rendered.unmount();
    renderView({ vaultKey: "vault" });

    await waitFor(() => expect(screen.queryByRole("columnheader", { name: "Status" })).toBeNull());
    expect(screen.getByRole("columnheader", { name: "Product spec" })).toBeVisible();
  });
  it("offers boolean fields as value-pick filters", () => {
    holdFilterDebounce();
    const onStateChange = vi.fn();
    renderView({
      execution: {
        ...executionWithMoreRows(),
        capabilities: [
          {
            key: "done",
            label: "Done",
            valueKind: "bool",
            sortable: false,
            groupable: true,
            filterOps: ["eq", "exists"],
            values: ["false", "true"],
          },
          ...(executionWithMoreRows().capabilities ?? []),
        ],
      },
      state: { page: { offset: 25, first: 25 } },
      onStateChange,
    });

    addFilter();
    fireEvent.change(screen.getByLabelText("Field"), {
      target: { value: "done" },
    });
    fireEvent.click(screen.getByRole("button", { name: "true" }));

    flushFilterDebounce();
    expect(onStateChange).toHaveBeenLastCalledWith({
      page: { offset: 0, first: 25 },
      filters: [{ field: "done", op: "eq", value: "true" }],
    });
  });
  it("offers schema enum values, by label, as filter options instead of observed values", () => {
    holdFilterDebounce();
    const onStateChange = vi.fn();
    renderView({
      execution: {
        ...executionWithMoreRows(),
        capabilities: [
          {
            key: "specStatus",
            label: "Spec Status",
            valueKind: "enum",
            sortable: true,
            groupable: true,
            filterOps: ["eq", "in", "exists"],
            values: ["active"],
            enumValues: [
              { value: "active", label: "Active" },
              { value: "archived", label: "Archived" },
            ],
          },
        ],
      },
      state: { page: { offset: 25, first: 25 } },
      onStateChange,
    });

    addFilter();
    fireEvent.click(screen.getByRole("button", { name: "Archived" }));

    flushFilterDebounce();
    expect(onStateChange).toHaveBeenLastCalledWith({
      page: { offset: 0, first: 25 },
      filters: [{ field: "specStatus", op: "in", values: ["archived"] }],
    });
  });
  it("uses typed date and number inputs for comparable filters", () => {
    renderView({
      execution: {
        ...executionWithMoreRows(),
        capabilities: [
          {
            key: "due",
            label: "Due",
            valueKind: "date",
            sortable: true,
            groupable: true,
            filterOps: ["eq", "gte", "lte"],
          },
          {
            key: "estimate",
            label: "Estimate",
            valueKind: "int",
            sortable: true,
            groupable: true,
            filterOps: ["eq", "gte", "lte"],
          },
        ],
      },
    });

    addFilter();
    expect(screen.getByLabelText("Value")).toHaveAttribute("type", "date");
    fireEvent.change(screen.getByLabelText("Field"), {
      target: { value: "estimate" },
    });
    expect(screen.getByLabelText("Value")).toHaveAttribute("type", "number");
  });
  it("updates search, grouping, filters, sorting, pagination, and visible columns", () => {
    holdFilterDebounce();
    const onStateChange = vi.fn();
    const onRefresh = vi.fn();
    renderView({
      execution: executionWithMoreRows(),
      state: { page: { offset: 25, first: 25 } },
      onStateChange,
      onRefresh,
    });

    fireEvent.change(screen.getByLabelText("Search view"), {
      target: { value: "ready" },
    });
    expect(onStateChange).toHaveBeenLastCalledWith({
      page: { offset: 0, first: 25 },
      search: "ready",
    });

    fireEvent.change(screen.getByLabelText("Group by"), {
      target: { value: "specStatus" },
    });
    expect(onStateChange).toHaveBeenLastCalledWith({
      page: { offset: 0, first: 25 },
      group: { field: "specStatus" },
    });

    addFilter();
    const fieldOptions = filterFieldOptionLabels();
    expect(fieldOptions.filter((option) => option === "Id")).toHaveLength(1);
    expect(fieldOptions).toContain("Spec status");
    expect(fieldOptions).not.toContain("SpecStatus");
    fireEvent.click(screen.getByRole("button", { name: "active" }));
    flushFilterDebounce();
    expect(onStateChange).toHaveBeenLastCalledWith({
      page: { offset: 0, first: 25 },
      filters: [
        {
          field: "specStatus",
          op: "in",
          values: ["active"],
        },
      ],
    });

    fireEvent.click(screen.getByRole("button", { name: "Sort Product spec ascending" }));
    expect(onStateChange).toHaveBeenLastCalledWith({
      page: { offset: 0, first: 25 },
      sort: [{ field: "title", direction: "asc" }],
    });

    openViewOptions();
    fireEvent.click(screen.getByRole("button", { name: "Refresh view" }));
    expect(onRefresh).toHaveBeenCalledTimes(1);

    openViewOptions();
    openViewOptions();
    const columns = screen.getByRole("group", { name: "Visible columns" });
    fireEvent.click(within(columns).getByLabelText("Status"));
    expect(screen.queryByRole("columnheader", { name: "Status" })).toBeNull();
  });
  it("counts a view's own filters, and keeps the rest when the reader removes one", () => {
    vi.useFakeTimers();
    onTestFinished(() => void vi.useRealTimers());
    const onStateChange = vi.fn();
    const own = { field: "frontmatter.spec-status", op: "eq", value: "active" };
    const mine = { field: "owner", op: "eq", valueFrom: "ontology.currentUser.resolvedRef" };

    renderView({
      view: { ...baseView, defaults: { ...baseView.defaults, filters: [own, mine] } },
      state: {},
      onStateChange,
    });

    const filter = screen.getByRole("button", { name: "Filter, 2 active" });
    // They are part of the view, so no line above the rows repeats them.
    expect(screen.queryByRole("button", { name: /^Remove filter/ })).toBeNull();
    act(() => vi.advanceTimersByTime(1000));
    expect(onStateChange).not.toHaveBeenCalled();

    fireEvent.click(filter);
    fireEvent.click(screen.getByRole("button", { name: "Edit filters (2)" }));
    fireEvent.click(screen.getAllByRole("button", { name: "Remove" })[0]);
    act(() => vi.advanceTimersByTime(1000));
    expect(onStateChange).toHaveBeenLastCalledWith(expect.objectContaining({ filters: [mine] }));
  });

  it("sends in filters and explicit empty state when defaults are cleared", () => {
    holdFilterDebounce();
    const onStateChange = vi.fn();

    const { rerender } = renderView({
      execution: executionWithMoreRows(),
      state: {
        page: { offset: 25, first: 25 },
        filters: [{ field: "frontmatter.spec-status", op: "eq", value: "active" }],
        group: { field: "frontmatter.spec-status" },
      },
      onStateChange,
    });

    addFilter();
    fireEvent.click(screen.getByRole("button", { name: "active" }));
    fireEvent.click(screen.getByRole("button", { name: "draft" }));
    flushFilterDebounce();
    expect(onStateChange).toHaveBeenLastCalledWith({
      page: { offset: 0, first: 25 },
      filters: [
        { field: "frontmatter.spec-status", op: "eq", value: "active" },
        {
          field: "specStatus",
          op: "in",
          values: ["active", "draft"],
        },
      ],
      group: { field: "frontmatter.spec-status" },
    });

    fireEvent.click(screen.getAllByRole("button", { name: "Remove" })[0]);
    fireEvent.click(screen.getAllByRole("button", { name: "Remove" })[0]);
    flushFilterDebounce();
    expect(onStateChange).toHaveBeenLastCalledWith({
      page: { offset: 0, first: 25 },
      filters: [],
      group: { field: "frontmatter.spec-status" },
    });

    fireEvent.change(screen.getByLabelText("Group by"), {
      target: { value: "" },
    });
    expect(onStateChange).toHaveBeenLastCalledWith({
      page: { offset: 0, first: 25 },
      filters: [{ field: "frontmatter.spec-status", op: "eq", value: "active" }],
      group: { field: "" },
    });

    openViewOptions();
    openViewOptions();
    const columns = screen.getByRole("group", { name: "Visible columns" });
    fireEvent.click(within(columns).getByLabelText("Status"));
    expect(screen.queryByRole("columnheader", { name: "Status" })).toBeNull();
    rerender(
      <ConfiguredView
        view={baseView}
        execution={executionWithMoreRows()}
        loading={false}
        error={null}
        state={{
          page: { offset: 25, first: 25 },
          filters: [{ field: "frontmatter.spec-status", op: "eq", value: "active" }],
        }}
        onStateChange={onStateChange}
        onRefresh={vi.fn()}
        onOpenRow={vi.fn()}
      />,
    );
    expect(screen.queryByRole("columnheader", { name: "Status" })).toBeNull();
  });
  it("fills a configured Issues column from validation counts, not the index flag", () => {
    const withIssues = execution([{ ...firstRow, hasIssues: false }]);
    withIssues.columns = [...(withIssues.columns ?? []), { field: "hasIssues", label: "Issues" }];

    renderView({
      execution: withIssues,
      issueCounts: new Map([["docs/specs/alpha.md", 2]]),
    });

    expect(
      screen.getByRole("button", { name: "Open 2 problems for docs/specs/alpha.md" }),
    ).toBeVisible();
    // The appended validation column would repeat it.
    expect(screen.getAllByRole("columnheader", { name: "Issues" })).toHaveLength(1);
  });
  it("labels boolean groups with the field name instead of true and false", () => {
    const grouped = execution();
    grouped.capabilities = [
      ...(grouped.capabilities ?? []),
      { key: "done", label: "Done", valueKind: "bool", sortable: true, groupable: true },
    ];
    grouped.groups = [
      {
        field: "done",
        key: "done=false",
        label: "false",
        value: "false",
        count: 1,
        depth: 0,
        rowStart: 0,
        rowEnd: 1,
      },
      {
        field: "done",
        key: "done=true",
        label: "true",
        value: "true",
        count: 1,
        depth: 0,
        rowStart: 1,
        rowEnd: 2,
      },
    ];

    renderView({ execution: grouped });

    expect(screen.getByRole("button", { name: "Open 1" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Done 1" })).toBeVisible();
  });
});
