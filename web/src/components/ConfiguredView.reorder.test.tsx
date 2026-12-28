import { createEvent, fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import type { ViewExecuteResponse, ViewTableRow } from "../api/types";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { ConfiguredViewBoard } from "./ConfiguredViewBoard";
import { ConfiguredViewCards } from "./ConfiguredViewCards";
import { ConfiguredViewTable } from "./ConfiguredViewTable";
import {
  configuredCardLayout,
  execution,
  inSheet,
  rendererProps,
  rowOf,
  rowTitle,
  rowTitles,
} from "./ConfiguredView.testFixtures";

function rankedRow(name: string, rank: number): ViewTableRow {
  return {
    ref: { notePath: `ideas/${name}.md`, kind: "NOTE" },
    path: `ideas/${name}.md`,
    title: name,
    fields: { rank, frontmatter: { "spec-status": "draft" } },
  };
}

const rows = [rankedRow("Alpha", 1), rankedRow("Bravo", 2), rankedRow("Charlie", 3)];

/** A view sorted by an editable real `rank`, as Drew's IP opportunities view is. */
function rankedExecution(overrides: Partial<ViewExecuteResponse> = {}): ViewExecuteResponse {
  const base = execution(rows);

  return {
    ...base,
    groups: [],
    // SAFETY: see `execution`; the generated state type admits no literal.
    state: {
      ...base.state,
      sort: [{ field: "rank", direction: "asc" }],
    } as ViewExecuteResponse["state"],
    capabilities: [
      ...(base.capabilities ?? []),
      {
        key: "rank",
        label: "Rank",
        sortable: true,
        indexedSortable: true,
        groupable: false,
        filterOps: ["eq"],
        valueKind: "real",
        edit: { kind: "number", operation: "setField", field: "rank", valueKind: "real" },
      },
    ],
    ...overrides,
  };
}

function props(result: ViewExecuteResponse, onStageOps = vi.fn(async () => {})) {
  return rendererProps({
    execution: result,
    rows: result.rows,
    capabilities: result.capabilities ?? [],
    onStageOps,
  });
}

function fakeDataTransfer() {
  return {
    effectAllowed: "none",
    dropEffect: "none",
    setData: vi.fn(),
    getData: vi.fn(),
    setDragImage: vi.fn(),
  };
}

/** Fires a drag event at a pointer position; jsdom drag events otherwise have none. */
function dragAt(
  type: "dragOver" | "drop",
  element: HTMLElement,
  dataTransfer: ReturnType<typeof fakeDataTransfer>,
  at = 1,
) {
  const event = createEvent[type](element, { dataTransfer });
  // jsdom targets have no size, so a negative offset is the leading half and a positive one the trailing half.
  Object.defineProperties(event, { clientX: { value: at }, clientY: { value: at } });
  fireEvent(element, event);
}

function stagedRank(value: string, path: string) {
  return expect.objectContaining({ kind: "setField", path, field: "rank", value });
}

/** A one-column board of the ranked rows. */
function draftBoard() {
  return rankedExecution({
    variant: "kanban",
    card: configuredCardLayout,
    board: {
      columnField: "frontmatter.spec-status",
      editable: true,
      columns: [{ key: "draft", value: "draft", label: "Draft", count: 3, rowStart: 0, rowEnd: 3 }],
    },
  });
}

describe("manual ordering", () => {
  it("keeps the dragged row's revision when its position is reused during a drag", () => {
    const onStageOps = vi.fn(async () => {});

    const table = (rowRevision: string) => {
      const result = rankedExecution({
        rows: rows.map((row) =>
          row.title === "Charlie"
            ? { ...row, ref: { ...row.ref, kind: "EMBEDDED", fragment: "item-1" }, rowRevision }
            : row,
        ),
      });

      return <ConfiguredViewTable {...props(result, onStageOps)} />;
    };

    const { rerender } = render(table("original"));
    const transfer = fakeDataTransfer();
    const handle = rowOf("Charlie").querySelector(".configured-view__drag-handle");

    if (!handle) throw new Error("Charlie has no drag handle");
    fireEvent.dragStart(handle, { dataTransfer: transfer });
    rerender(table("replacement"));
    dragAt("drop", rowOf("Bravo"), transfer, -1);

    expect(onStageOps).toHaveBeenCalledWith([
      expect.objectContaining({
        field: "rank",
        expected: expect.objectContaining({ rowRevision: "original" }),
      }),
    ]);
  });

  it("stages a midpoint rank when a table row is dropped between two others", async () => {
    const onStageOps = vi.fn(async () => {});
    const { container } = render(<ConfiguredViewTable {...props(rankedExecution(), onStageOps)} />);
    const handle = rowOf("Charlie").querySelector(".configured-view__drag-handle");

    if (!handle) throw new Error("Charlie has no drag handle");
    const transfer = fakeDataTransfer();

    expect(
      container.querySelectorAll(".configured-view__drag-handle[draggable=true]"),
    ).toHaveLength(3);
    fireEvent.dragStart(handle, { dataTransfer: transfer });
    dragAt("dragOver", rowOf("Bravo"), transfer, -1);
    expect(rowOf("Bravo")).toHaveClass("is-drop-before");
    dragAt("drop", rowOf("Bravo"), transfer, -1);

    await waitFor(() => expect(onStageOps).toHaveBeenCalledTimes(1));
    expect(onStageOps).toHaveBeenCalledWith([stagedRank("1.5", "ideas/Charlie.md")]);
  });

  it("moves a focused row with Alt+ArrowUp", async () => {
    const onStageOps = vi.fn(async () => {});
    render(<ConfiguredViewTable {...props(rankedExecution(), onStageOps)} />);

    fireEvent.keyDown(rowTitle("Bravo"), { key: "ArrowUp", altKey: true });

    await waitFor(() =>
      expect(onStageOps).toHaveBeenCalledWith([stagedRank("0", "ideas/Bravo.md")]),
    );
  });

  it("is read-only with an explanation while the result is truncated", () => {
    const onStageOps = vi.fn(async () => {});
    const truncated = rankedExecution();
    truncated.pageInfo = { ...truncated.pageInfo, total: 50, hasMore: true };
    const { container } = render(<ConfiguredViewTable {...props(truncated, onStageOps)} />);

    const handle = container.querySelector(".configured-view__drag-handle");
    expect(handle).toHaveAttribute("title", "Show all items to reorder");
    expect(handle).not.toHaveAttribute("draggable", "true");
    fireEvent.keyDown(rowTitle("Bravo"), { key: "ArrowUp", altKey: true });
    expect(onStageOps).not.toHaveBeenCalled();
  });

  it("shows no handle when the sort field cannot be edited", () => {
    const byTitle = rankedExecution();
    // SAFETY: see `execution`; the generated state type admits no literal.
    byTitle.state = {
      ...byTitle.state,
      sort: [{ field: "title", direction: "asc" }],
    } as ViewExecuteResponse["state"];
    const { container } = render(<ConfiguredViewTable {...props(byTitle)} />);

    expect(container.querySelector(".configured-view__drag-handle")).toBeNull();
  });

  it("reorders cards by dropping beside another card", async () => {
    const onStageOps = vi.fn(async () => {});
    render(
      <ConfiguredViewCards
        {...props(rankedExecution({ card: configuredCardLayout }), onStageOps)}
      />,
    );
    const transfer = fakeDataTransfer();

    expect(rowOf("Alpha")).toHaveAttribute("draggable", "true");
    fireEvent.dragStart(rowOf("Alpha"), { dataTransfer: transfer });
    dragAt("dragOver", rowOf("Charlie"), transfer);
    dragAt("drop", rowOf("Charlie"), transfer);

    await waitFor(() =>
      expect(onStageOps).toHaveBeenCalledWith([stagedRank("4", "ideas/Alpha.md")]),
    );
  });

  it("places a board card within its column", async () => {
    const onStageOps = vi.fn(async () => {});

    const board = rankedExecution({
      variant: "kanban",
      card: configuredCardLayout,
      board: {
        columnField: "frontmatter.spec-status",
        editable: true,
        columns: [
          { key: "draft", value: "draft", label: "Draft", count: 3, rowStart: 0, rowEnd: 3 },
        ],
      },
    });

    render(<ConfiguredViewBoard {...props(board, onStageOps)} />);
    const transfer = fakeDataTransfer();

    fireEvent.dragStart(rowOf("Charlie"), { dataTransfer: transfer });
    dragAt("dragOver", rowOf("Alpha"), transfer, -1);
    dragAt("drop", rowOf("Alpha"), transfer, -1);

    await waitFor(() =>
      expect(onStageOps).toHaveBeenCalledWith([stagedRank("0", "ideas/Charlie.md")]),
    );
  });

  it("moves a focused card with Alt+ArrowLeft without moving focus to its neighbor", async () => {
    const onStageOps = vi.fn(async () => {});
    render(
      <ConfiguredViewCards
        {...props(rankedExecution({ card: configuredCardLayout }), onStageOps)}
      />,
    );

    rowTitle("Bravo").focus();
    fireEvent.keyDown(rowTitle("Bravo"), { key: "ArrowLeft", altKey: true });

    expect(rowTitle("Bravo")).toHaveFocus();
    await waitFor(() =>
      expect(onStageOps).toHaveBeenCalledWith([stagedRank("0", "ideas/Bravo.md")]),
    );
  });

  it("stages nothing when a card is dropped back on itself", async () => {
    const onStageOps = vi.fn(async () => {});
    render(<ConfiguredViewBoard {...props(draftBoard(), onStageOps)} />);
    const transfer = fakeDataTransfer();

    fireEvent.dragStart(rowOf("Alpha"), { dataTransfer: transfer });

    for (const at of [-1, 1]) {
      dragAt("dragOver", rowOf("Alpha"), transfer, at);
      expect(rowOf("Alpha").className).not.toMatch(/is-drop/);
    }

    dragAt("drop", rowOf("Alpha"), transfer);
    fireEvent.dragEnd(rowOf("Alpha"), { dataTransfer: transfer });

    render(
      <ConfiguredViewCards
        {...props(rankedExecution({ card: configuredCardLayout }), onStageOps)}
      />,
    );
    const cards = screen.getAllByText("Bravo").map((node) => node.closest<HTMLElement>("article"));
    const card = cards.at(-1);

    if (!card) throw new Error("Bravo has no card");
    fireEvent.dragStart(card, { dataTransfer: transfer });
    dragAt("dragOver", card, transfer);
    dragAt("drop", card, transfer);

    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(onStageOps).not.toHaveBeenCalled();
  });

  it("places a card dropped on another column's background first in that column", async () => {
    const onStageOps = vi.fn(async () => {});
    const board = draftBoard();
    board.rows = [
      { ...rankedRow("Alpha", 5), fields: { rank: 5, frontmatter: { "spec-status": "active" } } },
      rankedRow("Bravo", 2),
      rankedRow("Charlie", 3),
    ];
    board.board = {
      columnField: "frontmatter.spec-status",
      editable: true,
      columns: [
        { key: "active", value: "active", label: "Active", count: 1, rowStart: 0, rowEnd: 1 },
        { key: "draft", value: "draft", label: "Draft", count: 2, rowStart: 1, rowEnd: 3 },
      ],
    };
    render(<ConfiguredViewBoard {...props(board, onStageOps)} />);
    const transfer = fakeDataTransfer();
    const draft = screen.getByLabelText("Draft column");

    fireEvent.dragStart(rowOf("Alpha"), { dataTransfer: transfer });
    fireEvent.dragEnter(draft, { dataTransfer: transfer });
    fireEvent.dragOver(draft, { dataTransfer: transfer });
    fireEvent.drop(draft, { dataTransfer: transfer });

    await waitFor(() => expect(onStageOps).toHaveBeenCalledTimes(1));
    expect(onStageOps).toHaveBeenCalledWith([
      expect.objectContaining({ path: "ideas/Alpha.md", field: "specStatus", value: "draft" }),
      stagedRank("1", "ideas/Alpha.md"),
    ]);
  });

  it("skips past equal enum values when moving by keyboard, and offers no drop among them", async () => {
    const onStageOps = vi.fn(async () => {});

    const status = (name: string, value: string): ViewTableRow => ({
      ...rankedRow(name, 0),
      fields: { frontmatter: { "spec-status": value } },
    });

    const byStatus = rankedExecution({
      rows: [status("Alpha", "active"), status("Bravo", "active"), status("Charlie", "draft")],
    });

    // SAFETY: see `execution`; the generated state type admits no literal.
    byStatus.state = {
      ...byStatus.state,
      sort: [{ field: "frontmatter.spec-status", direction: "asc" }],
    } as ViewExecuteResponse["state"];

    byStatus.capabilities = (byStatus.capabilities ?? []).map((capability) =>
      capability.key === "frontmatter.spec-status"
        ? { ...capability, indexedSortable: true, valueKind: "enum" }
        : capability,
    );
    render(<ConfiguredViewTable {...props(byStatus, onStageOps)} />);
    const handle = rowOf("Alpha").querySelector(".configured-view__drag-handle");

    if (!handle) throw new Error("Alpha has no drag handle");
    const transfer = fakeDataTransfer();
    fireEvent.dragStart(handle, { dataTransfer: transfer });
    dragAt("dragOver", rowOf("Bravo"), transfer, 1);
    expect(rowOf("Bravo").className).not.toMatch(/is-drop/);
    fireEvent.dragEnd(handle, { dataTransfer: transfer });

    fireEvent.keyDown(rowTitle("Alpha"), { key: "ArrowDown", altKey: true });

    await waitFor(() =>
      expect(onStageOps).toHaveBeenCalledWith([
        expect.objectContaining({ path: "ideas/Alpha.md", field: "specStatus", value: "draft" }),
      ]),
    );
  });

  it("shows a staged cross-group move in its new group", () => {
    const grouped = rankedExecution({
      rows: [
        { ...rankedRow("Alpha", 1), fields: { rank: 1, frontmatter: { "spec-status": "active" } } },
        // Bravo's staged value has moved it out of the Draft group the server returned.
        { ...rankedRow("Bravo", 2), fields: { rank: 2, frontmatter: { "spec-status": "active" } } },
        rankedRow("Charlie", 3),
      ],
    });

    grouped.groups = [
      {
        field: "frontmatter.spec-status",
        key: "active",
        label: "Active",
        value: "active",
        count: 1,
        depth: 0,
        rowStart: 0,
        rowEnd: 1,
      },
      {
        field: "frontmatter.spec-status",
        key: "draft",
        label: "Draft",
        value: "draft",
        count: 2,
        depth: 0,
        rowStart: 1,
        rowEnd: 3,
      },
    ];
    const { container } = render(<ConfiguredViewTable {...props(grouped)} showStagedEdits />);

    const draft = container.querySelector("[data-band=draft]")!;

    expect(rowTitles()).toEqual(["Alpha", "Bravo", "Charlie"]);
    expect(rowOf("Bravo").compareDocumentPosition(draft)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    expect(draft.compareDocumentPosition(rowOf("Charlie"))).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  });

  it("reorders a row within each group of a list field it appears in", async () => {
    // Grouped by a list of links, as IP ideas are by opportunity: Bravo is in both groups.
    const grouped = rankedExecution({
      rows: [
        rankedRow("Alpha", 1),
        rankedRow("Bravo", 2),
        rankedRow("Bravo", 2),
        rankedRow("Charlie", 3),
      ],
    });

    grouped.groups = ["One", "Two"].map((label, index) => ({
      field: "opportunities",
      key: label,
      label,
      value: label,
      count: 2,
      depth: 0,
      rowStart: index * 2,
      rowEnd: index * 2 + 2,
    }));
    const onStageOps = vi.fn(async () => {});
    render(<ConfiguredViewTable {...props(grouped, onStageOps)} />);
    const copies = inSheet().getAllByRole("link", { name: "Bravo" });
    const bravoTitle = copies[1];
    const bravoInTwo = bravoTitle.closest("[data-row]")!;
    const transfer = fakeDataTransfer();
    const handle = bravoInTwo.querySelector(".configured-view__drag-handle");

    if (!handle) throw new Error("Bravo has no drag handle");
    fireEvent.dragStart(handle, { dataTransfer: transfer });
    dragAt("drop", rowOf("Charlie"), transfer, 1);

    await waitFor(() =>
      expect(onStageOps).toHaveBeenCalledWith([stagedRank("4", "ideas/Bravo.md")]),
    );

    onStageOps.mockClear();
    bravoTitle.focus();
    fireEvent.keyDown(bravoTitle, { key: "ArrowDown", altKey: true });

    await waitFor(() =>
      expect(onStageOps).toHaveBeenCalledWith([stagedRank("4", "ideas/Bravo.md")]),
    );
    // Focus stays on the copy that moved, not the first copy in the other group.
    await new Promise((resolve) => window.requestAnimationFrame(resolve));
    expect(bravoTitle).toHaveFocus();
  });

  it("moves a board card within its column with Alt+ArrowDown", async () => {
    const onStageOps = vi.fn(async () => {});

    const board = rankedExecution({
      variant: "kanban",
      card: configuredCardLayout,
      board: {
        columnField: "frontmatter.spec-status",
        editable: true,
        columns: [
          { key: "draft", value: "draft", label: "Draft", count: 3, rowStart: 0, rowEnd: 3 },
        ],
      },
    });

    render(<ConfiguredViewBoard {...props(board, onStageOps)} />);
    fireEvent.keyDown(rowTitle("Alpha"), { key: "ArrowDown", altKey: true });

    await waitFor(() =>
      expect(onStageOps).toHaveBeenCalledWith([stagedRank("2.5", "ideas/Alpha.md")]),
    );
  });
});
