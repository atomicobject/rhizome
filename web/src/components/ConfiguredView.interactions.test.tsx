import { fireEvent, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import type {
  OntologyEditSessionResponse,
  ViewCatalogEntry,
  ViewExecuteRequest,
  ViewExecuteResponse,
  ViewTableRow,
} from "../api/types";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { ConfiguredView } from "./ConfiguredView";
import { inSheet, rowTitle } from "./ConfiguredView.testFixtures";

const rows: ViewTableRow[] = [
  {
    ref: { notePath: "notes/alpha.md", kind: "NOTE" },
    path: "notes/alpha.md",
    title: "Alpha",
  },
  {
    ref: { notePath: "notes/bravo.md", kind: "NOTE" },
    path: "notes/bravo.md",
    title: "Bravo",
  },
];

const view: ViewCatalogEntry = {
  id: "work.items",
  name: "Work items",
  source: { kind: "ontology_type", type: "WorkItem" },
  mount: { kind: "type", type: "WorkItem" },
  defaults: { variant: "table" },
  variants: {
    table: { columns: [{ field: "title", label: "Title" }] },
    kanban: { columnField: "status" },
    card: { title: "title" },
  },
  availableVariants: ["table", "kanban", "card"],
  definition: {
    apiVersion: "rhizome.view.v1",
    id: "work.items",
    name: "Work items",
    source: { kind: "ontology_type", type: "WorkItem" },
    mount: { kind: "type", type: "WorkItem" },
    variants: {
      table: { columns: [{ field: "title", label: "Title" }] },
      kanban: { columnField: "status" },
      card: { title: "title" },
    },
    filterPresets: [
      { id: "active", label: "Active", filters: [{ field: "status", op: "eq", value: "active" }] },
    ],
  },
};

function response(overrides: Partial<ViewExecuteResponse> = {}): ViewExecuteResponse {
  return {
    view,
    variant: "table",
    // SAFETY: the generated intersection rejects valid request-shaped literals.
    state: {} as ViewExecuteResponse["state"],
    capabilities: [
      {
        key: "title",
        label: "Title",
        valueKind: "text",
        sortable: true,
        groupable: false,
        filterOps: ["contains"],
      },
    ],
    columns: [{ field: "title", label: "Title" }],
    rows,
    groups: [],
    pageInfo: { total: 2, offset: 0, first: 25, returned: 2, hasMore: false },
    definitionFingerprint: "definition",
    sourceFingerprint: "source",
    executionFingerprint: "execution",
    ...overrides,
  };
}

function renderConfiguredView({
  catalogView = view,
  state = {},
  onStateChange = vi.fn(),
  onOpenRow = vi.fn(),
  editSession,
  execution = response(),
}: {
  catalogView?: ViewCatalogEntry;
  state?: ViewExecuteRequest;
  onStateChange?: (state: ViewExecuteRequest) => void;
  onOpenRow?: (row: ViewTableRow) => void;
  editSession?: OntologyEditSessionResponse;
  execution?: ViewExecuteResponse;
} = {}) {
  return render(
    <ConfiguredView
      view={catalogView}
      execution={execution}
      loading={false}
      error={null}
      state={state}
      onStateChange={onStateChange}
      onRefresh={() => {}}
      onOpenRow={onOpenRow}
      editSession={editSession}
    />,
  );
}

afterEach(() => {
  window.localStorage.clear();
});

describe("ConfiguredView shell interactions", () => {
  it("brings an active preset's chip back when the last filter row is removed", () => {
    renderConfiguredView({ state: { filterPreset: "active" } });

    // An active preset counts toward the Filter button's label.
    fireEvent.click(screen.getByRole("button", { name: /^Filter/ }));
    fireEvent.click(screen.getByRole("button", { name: "Add filter" }));
    expect(screen.queryByRole("button", { name: "Remove preset Active" })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "Remove" }));

    expect(screen.getByRole("button", { name: "Remove preset Active" })).toBeVisible();
  });

  it("sets and clears a filter preset", () => {
    const onStateChange = vi.fn();
    const rendered = renderConfiguredView({ onStateChange });
    expect(screen.queryByRole("button", { name: "Active" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Filter" }));
    fireEvent.click(screen.getByRole("button", { name: "Active" }));
    expect(onStateChange).toHaveBeenLastCalledWith({ filterPreset: "active", page: { offset: 0 } });

    rendered.rerender(
      <ConfiguredView
        view={view}
        execution={response()}
        loading={false}
        error={null}
        state={{ filterPreset: "active" }}
        onStateChange={onStateChange}
        onRefresh={() => {}}
        onOpenRow={() => {}}
      />,
    );
    // The active preset shows as a removable chip under the header.
    fireEvent.click(screen.getByRole("button", { name: "Remove preset Active" }));
    expect(onStateChange).toHaveBeenLastCalledWith({ filterPreset: "", page: { offset: 0 } });
  });

  it("selects with a click, moves with the arrow keys, and opens with Enter or a double-click", () => {
    const onOpenRow = vi.fn();
    renderConfiguredView({ onOpenRow });

    fireEvent.click(rowTitle("Alpha"));
    expect(rowTitle("Alpha")).toHaveAttribute("aria-current", "true");
    expect(onOpenRow).not.toHaveBeenCalled();

    fireEvent.keyDown(rowTitle("Alpha"), { key: "Enter" });
    expect(onOpenRow).toHaveBeenCalledWith(rows[0], "activate");
    fireEvent.click(rowTitle("Alpha"), { metaKey: true });
    expect(onOpenRow).toHaveBeenLastCalledWith(rows[0], "beside");

    rowTitle("Alpha").focus();
    fireEvent.keyDown(rowTitle("Alpha"), { key: "ArrowDown" });
    expect(rowTitle("Bravo")).toHaveFocus();
    expect(rowTitle("Bravo")).toHaveAttribute("aria-current", "true");
    fireEvent.keyDown(rowTitle("Bravo"), { key: "Enter" });
    expect(onOpenRow).toHaveBeenLastCalledWith(rows[1], "activate");

    fireEvent.doubleClick(rowTitle("Alpha"));
    expect(onOpenRow).toHaveBeenLastCalledWith(rows[0]);
  });

  it("draws only the rows it moves between when the open record changes the address", () => {
    let draws = 0;

    const counted: ViewTableRow = {
      ref: { notePath: "notes/counted.md", kind: "NOTE" },
      path: "notes/counted.md",
      title: "Counted",
      fields: { area: "North" },
    };

    // A row reads this for its values' tooltips each time it is drawn.
    Object.defineProperty(counted, "readOnlyReason", { get: () => void draws++ });

    const execution = response({
      rows: [...rows, counted],
      columns: [
        { field: "title", label: "Title" },
        { field: "area", label: "Area" },
      ],
    });

    // As the page does: new handlers and a new address each time it is drawn.
    const page = (record: string) => (
      <ConfiguredView
        view={view}
        execution={execution}
        loading={false}
        error={null}
        state={{}}
        onStateChange={() => {}}
        onRefresh={() => {}}
        location={{ record, onRecordChange: () => {} }}
        onOpenRow={() => {}}
        onStageOps={async () => {}}
        onOpenIssues={() => {}}
      />
    );

    const { rerender } = render(page("notes/alpha.md"));
    expect(draws).toBeGreaterThan(0);
    draws = 0;
    rerender(page("notes/bravo.md"));
    expect(rowTitle("Bravo")).toHaveAttribute("aria-current", "true");
    expect(draws).toBe(0);
  });

  it("takes a click on a value as a click on its row", () => {
    const onOpenRow = vi.fn();

    renderConfiguredView({
      onOpenRow,
      execution: response({
        rows: rows.map((row) => ({ ...row, fields: { area: `${row.title} dock` } })),
        columns: [
          { field: "title", label: "Title" },
          { field: "area", label: "Area" },
        ],
      }),
    });

    const value = inSheet().getByText("Bravo dock");
    fireEvent.click(value);
    expect(rowTitle("Bravo")).toHaveAttribute("aria-current", "true");
    expect(onOpenRow).not.toHaveBeenCalled();

    fireEvent.click(value, { metaKey: true });
    expect(onOpenRow).toHaveBeenLastCalledWith(
      expect.objectContaining({ title: "Bravo" }),
      "beside",
    );

    fireEvent.click(inSheet().getByText("Alpha dock"), { shiftKey: true });
    expect(inSheet().getByRole("checkbox", { name: "Select Alpha" })).toBeChecked();

    fireEvent.doubleClick(value);
    expect(onOpenRow).toHaveBeenLastCalledWith(expect.objectContaining({ title: "Bravo" }));

    // On a phone the first tap covers the list, so a quick tap after Back is not a double-click.
    onOpenRow.mockClear();
    const width = vi.spyOn(Element.prototype, "clientWidth", "get").mockReturnValue(390);
    fireEvent.doubleClick(value);
    width.mockRestore();
    expect(onOpenRow).not.toHaveBeenCalled();
  });

  it("uses a semantic title column when an identifier comes first", () => {
    const onOpenRow = vi.fn();

    const titledRows = rows.map((row, index) => ({
      ...row,
      fields: { id: `WORK-${index + 1}`, name: `${row.title} work` },
    }));

    renderConfiguredView({
      onOpenRow,
      execution: response({
        rows: titledRows,
        columns: [
          { field: "id", label: "ID" },
          { field: "name", label: "Work item" },
        ],
        capabilities: [
          {
            key: "id",
            semanticRole: "identifier",
            sortable: true,
            groupable: false,
          },
          {
            key: "name",
            semanticRole: "title",
            sortable: true,
            groupable: false,
          },
        ],
      }),
    });

    expect(inSheet().queryByRole("link", { name: "WORK-1" })).toBeNull();
    fireEvent.click(inSheet().getByRole("button", { name: "Open Alpha work" }));
    expect(onOpenRow).toHaveBeenCalledWith(titledRows[0], "activate");
  });

  it("marks the active sort and rows with staged changes", () => {
    renderConfiguredView({
      state: { sort: [{ field: "title", direction: "desc" }] },
      editSession: {
        sessionId: "session",
        status: "dirty",
        hasUncommittedChanges: true,
        createdAt: "2026-09-19T00:00:00Z",
        updatedAt: "2026-09-19T00:00:01Z",
        ops: [{ kind: "setField", path: "notes/alpha.md", field: "title", value: "A" }],
      },
    });

    expect(screen.getByRole("columnheader", { name: "Work item" })).toHaveAttribute(
      "aria-sort",
      "descending",
    );
    expect(screen.getByLabelText("Staged changes")).toBeVisible();
    expect(screen.getByText("1 staged change")).toBeVisible();
  });
});
