// The probe must load before react-dom.
import { renderCount, resetRenderCounts } from "../test/renderProbe";
import { fireEvent, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import type {
  OntologyEditSessionResponse,
  ViewCatalogEntry,
  ViewExecuteResponse,
  ViewFieldCapability,
  ViewTableRow,
} from "../api/types";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { rowOf, rowTitle, sheet } from "./ConfiguredView.testFixtures";
import { ConfiguredViewTable } from "./ConfiguredViewTable";
import { Row } from "./ledger";

const rows: ViewTableRow[] = Array.from({ length: 200 }, (_, index) => ({
  ref: { notePath: `notes/n${index}.md`, kind: "NOTE" },
  path: `notes/n${index}.md`,
  title: `Note ${index}`,
  fields: { status: "open" },
}));

const columns = [
  { field: "title", label: "Title" },
  { field: "status", label: "Status" },
];

const capabilities: ViewFieldCapability[] = columns.map(({ field, label }) => ({
  key: field,
  label,
  valueKind: "text",
  sortable: true,
  groupable: false,
  filterOps: ["contains"],
}));

const view: ViewCatalogEntry = {
  id: "notes.table",
  name: "Notes",
  source: { kind: "ontology_type", type: "Note" },
  mount: { kind: "type", type: "Note" },
  defaults: { variant: "table" },
  variants: { table: { columns } },
  definition: {
    apiVersion: "rhizome.view.v1",
    id: "notes.table",
    name: "Notes",
    source: { kind: "ontology_type", type: "Note" },
    mount: { kind: "type", type: "Note" },
    variants: { table: { columns } },
  },
};

const execution: ViewExecuteResponse = {
  view,
  variant: "table",
  // SAFETY: the generated intersection rejects valid request-shaped literals.
  state: {} as ViewExecuteResponse["state"],
  capabilities,
  columns,
  rows,
  groups: [],
  pageInfo: { total: rows.length, offset: 0, first: 200, returned: rows.length, hasMore: false },
  definitionFingerprint: "definition",
  sourceFingerprint: "source",
  executionFingerprint: "execution",
};

const staged: OntologyEditSessionResponse = {
  sessionId: "s1",
  status: "dirty",
  hasUncommittedChanges: true,
  createdAt: "2026-10-25T00:00:00Z",
  updatedAt: "2026-10-25T00:00:01Z",
  ops: [{ id: "op1", kind: "setField", path: "notes/n7.md", field: "status", value: "done" }],
};

const onOpenRow = vi.fn();

const onSort = vi.fn();

function table(editSession: OntologyEditSessionResponse | null) {
  return (
    <ConfiguredViewTable
      execution={execution}
      rows={rows}
      columns={columns}
      capabilities={capabilities}
      state={execution.state}
      viewID="notes.table"
      loading={false}
      editSession={editSession}
      onOpenRow={onOpenRow}
      onSort={onSort}
    />
  );
}

const rowRenders = () => renderCount(Row);

describe("ConfiguredViewTable render boundaries", () => {
  it("moves the selection without a row getting new props, and marks staged rows", () => {
    const view = render(table(staged));

    expect(rowRenders()).toBe(rows.length);
    expect(sheet().querySelectorAll(".configured-view__staged-dot")).toHaveLength(1);
    expect(within(rowOf("Note 7")).getByRole("img", { name: "Staged changes" })).toBeVisible();

    resetRenderCounts();
    fireEvent.click(rowTitle("Note 5"));
    const selectRenders = rowRenders();

    resetRenderCounts();
    view.rerender(table(staged));
    const parentRenders = rowRenders();

    console.info(
      `[render-count] 200-row table: select renders=${selectRenders} rows, parent re-render=${parentRenders} rows`,
    );

    // Each row reads for itself whether it is the open one.
    expect(selectRenders).toBe(0);
    expect(parentRenders).toBe(0);
    expect(rowOf("Note 5")).toHaveAttribute("data-selected", "true");
  });
});
