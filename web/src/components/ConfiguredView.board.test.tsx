import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import type { OntologyEditSessionResponse } from "../api/types";

import { renderWithQueryClient } from "../test/renderWithQueryClient";
import { ConfiguredViewBoard } from "./ConfiguredViewBoard";
import {
  baseView,
  boardExecution,
  configuredCardLayout,
  inLeaf,
  openViewOptions,
  rendererProps,
  renderView,
} from "./ConfiguredView.testFixtures";

describe("ConfiguredViewBoard", () => {
  it("renders ordered columns, an empty strip, and remaining count, every value expanded", () => {
    const { container } = render(
      <ConfiguredViewBoard {...rendererProps({ onStageOps: vi.fn(async () => {}) })} />,
    );

    const heads = [...container.querySelectorAll(".configured-view__board-column-header")];
    expect(heads.map((head) => head.textContent)).toEqual(["Planned3", "(empty)0", "Active1"]);
    // A value with no records stays as a narrow strip that still takes drops.
    expect(screen.getByLabelText("(empty) column")).toHaveClass("is-empty");
    expect(heads[1]).toHaveClass("is-empty");
    expect(screen.getByText("2 more below")).toBeVisible();

    // A value the view collapses by default still starts open on a board.
    expect(screen.getByLabelText("Active column")).toBeVisible();
    expect(screen.queryByRole("button", { name: "Card details" })).toBeNull();
    expect(
      screen
        .getAllByRole("article")
        .every((card) => !card.classList.contains("configured-card--compact")),
    ).toBe(true);
  });

  it("has no chosen card until the reader picks one, and none again once it is closed", () => {
    renderWithQueryClient(<ConfiguredViewBoard {...rendererProps()} />);

    const press = (key: string) =>
      fireEvent.keyDown(document.activeElement ?? document.body, { key });

    const chosen = () => screen.queryByRole("link", { current: true, name: /Spec$/ });
    const leaf = () => screen.queryByRole("region", { name: "Open record" });

    expect(chosen()).toBeNull();
    expect(leaf()).toBeNull();
    // Enter then chooses the card in focus, as a click does, so every card can take focus.
    expect(plannedTitle().tabIndex).toBe(0);

    press("j");
    expect(chosen()).toBe(plannedTitle());
    expect(leaf()).toHaveTextContent("Alpha Spec");

    screen.getByRole("button", { name: "Close the record" }).focus();
    press("Escape");
    expect(chosen()).toBeNull();
    expect(leaf()).toBeNull();
    expect(plannedTitle()).toHaveFocus();
    press("j");
    expect(leaf()).toHaveTextContent("Bravo Spec");
  });

  it("moves only focus with the arrows on a narrow page", () => {
    const width = vi.spyOn(Element.prototype, "clientWidth", "get").mockReturnValue(390);
    render(<ConfiguredViewBoard {...rendererProps()} />);
    plannedTitle().focus();
    fireEvent.keyDown(plannedTitle(), { key: "ArrowRight" });
    expect(screen.getByRole("link", { name: "Bravo Spec" })).toHaveFocus();
    expect(screen.queryByRole("region", { name: "Open record" })).toBeNull();
    width.mockRestore();
  });

  it("switches all cards together without hiding records", () => {
    const props = rendererProps();
    const { rerender } = render(<ConfiguredViewBoard {...props} boardDensity="compact" />);
    expect(
      screen
        .getAllByRole("article")
        .every((card) => card.classList.contains("configured-card--compact")),
    ).toBe(true);
    // A compact note is its title and its age, once each, with no first or last line.
    const [compact] = screen.getAllByRole("article");
    expect(compact.querySelector(".configured-card__top, .configured-card__foot")).toBeNull();
    expect(compact.querySelectorAll("time").length).toBeLessThan(2);
    rerender(<ConfiguredViewBoard {...props} boardDensity="full" />);
    expect(
      screen
        .getAllByRole("article")
        .every((card) => !card.classList.contains("configured-card--compact")),
    ).toBe(true);
    expect(within(screen.getByLabelText("Planned column")).getByRole("article")).toBeVisible();
  });

  it("defaults the whole board to compact when any column exceeds 24 cards", () => {
    const result = boardExecution();
    result.board!.columns[0]!.count = 25;
    render(<ConfiguredViewBoard {...rendererProps({ execution: result })} />);
    expect(
      screen
        .getAllByRole("article")
        .every((card) => card.classList.contains("configured-card--compact")),
    ).toBe(true);
  });

  it("stages one setField operation when dropped on another column", async () => {
    const onStageOps = vi.fn(async () => {});
    render(<ConfiguredViewBoard {...rendererProps({ onStageOps })} />);
    const card = within(screen.getByLabelText("Planned column")).getByRole("article");
    const dataTransfer = dragDataTransfer();

    fireEvent.dragStart(card, { dataTransfer });
    fireEvent.dragEnter(screen.getByLabelText("(empty) column"), { dataTransfer });
    fireEvent.drop(screen.getByLabelText("(empty) column"), { dataTransfer });

    await waitFor(() => expect(onStageOps).toHaveBeenCalledTimes(1));
    expect(onStageOps).toHaveBeenCalledWith([
      expect.objectContaining({
        kind: "setField",
        path: "docs/specs/alpha.md",
        field: "specStatus",
        value: "",
        fieldValue: { kind: "unset" },
      }),
    ]);
  });

  it("closes the Move menu when another revision takes the card's place", () => {
    const onStageOps = vi.fn(async () => {});

    const board = (rowRevision: string) => {
      const execution = boardExecution();
      const first = execution.rows[0]!;
      execution.rows[0] = {
        ...first,
        ref: { ...first.ref, kind: "EMBEDDED", fragment: "item-1" },
        rowRevision,
      };

      return <ConfiguredViewBoard {...rendererProps({ execution, onStageOps })} />;
    };

    const { rerender } = renderWithQueryClient(board("original"));
    const open = () => fireEvent.click(screen.getByRole("button", { name: "Move Alpha Spec" }));
    open();
    expect(screen.getByRole("menu", { name: "Move to column" })).toBeVisible();
    rerender(board("replacement"));
    expect(screen.queryByRole("menu", { name: "Move to column" })).toBeNull();
    open();
    fireEvent.click(screen.getByRole("menuitem", { name: "Active" }));
    expect(onStageOps).toHaveBeenCalledWith([
      expect.objectContaining({
        expected: expect.objectContaining({ rowRevision: "replacement" }),
      }),
    ]);
  });

  it("shows a staged move in the target column while the view re-executes", () => {
    const editSession: OntologyEditSessionResponse = {
      sessionId: "edit-1",
      status: "dirty",
      hasUncommittedChanges: true,
      createdAt: "2026-09-23T00:00:00Z",
      updatedAt: "2026-09-23T00:00:01Z",
      ops: [
        {
          kind: "setField",
          path: "docs/specs/alpha.md",
          field: "specStatus",
          value: "",
          fieldValue: { kind: "unset" },
        },
      ],
    };

    const { rerender } = render(
      <ConfiguredViewBoard {...rendererProps({ editSession, loading: true })} />,
    );

    expect(within(screen.getByLabelText("(empty) column")).getByRole("article")).toBeVisible();
    expect(within(screen.getByLabelText("Planned column")).queryByRole("article")).toBeNull();
    expect(screen.getByLabelText("Planned column")).toHaveTextContent("2 more below");

    // Once the refetch lands, the server's columns are canonical again.
    rerender(<ConfiguredViewBoard {...rendererProps({ editSession, loading: false })} />);
    expect(within(screen.getByLabelText("Planned column")).getByRole("article")).toBeVisible();
  });

  it("slots a staged move where the view's sort will put it", () => {
    const result = boardExecution();
    Object.assign(result.state, { sort: [{ field: "title", direction: "desc" }] });

    const editSession: OntologyEditSessionResponse = {
      sessionId: "edit-1",
      status: "dirty",
      hasUncommittedChanges: true,
      createdAt: "2026-09-23T00:00:00Z",
      updatedAt: "2026-09-23T00:00:01Z",
      ops: [
        {
          kind: "setField",
          path: "docs/specs/alpha.md",
          field: "specStatus",
          value: "active",
          fieldValue: { kind: "scalar", scalar: "active" },
        },
      ],
    };

    render(
      <ConfiguredViewBoard {...rendererProps({ execution: result, editSession, loading: true })} />,
    );

    const titles = within(screen.getByLabelText("Active column"))
      .getAllByRole("article")
      .map((card) => card.textContent);

    expect(titles).toEqual([
      expect.stringContaining("Bravo Spec"),
      expect.stringContaining("Alpha Spec"),
    ]);
  });

  it("does not stage a same-column drop", () => {
    const onStageOps = vi.fn(async () => {});
    render(<ConfiguredViewBoard {...rendererProps({ onStageOps })} />);
    const card = within(screen.getByLabelText("Planned column")).getByRole("article");
    const dataTransfer = dragDataTransfer();

    fireEvent.dragStart(card, { dataTransfer });
    fireEvent.drop(screen.getByLabelText("Planned column"), { dataTransfer });

    expect(onStageOps).not.toHaveBeenCalled();
  });

  it("opens the keyboard move menu and stages the target value", async () => {
    const onStageOps = vi.fn(async () => {});
    render(<ConfiguredViewBoard {...rendererProps({ onStageOps })} />);

    plannedTitle().focus();
    fireEvent.keyDown(plannedTitle(), { key: "m" });
    fireEvent.click(screen.getByRole("menuitem", { name: "Active" }));

    await waitFor(() => expect(onStageOps).toHaveBeenCalledTimes(1));
    expect(onStageOps).toHaveBeenCalledWith([
      expect.objectContaining({
        kind: "setField",
        path: "docs/specs/alpha.md",
        field: "specStatus",
        value: "active",
      }),
    ]);
  });

  it("addresses a note row by path, not the fingerprint of its staged preview", async () => {
    const onStageOps = vi.fn(async () => {});
    const result = boardExecution();

    const rows = result.rows.map((row) => ({
      ...row,
      ref: { ...row.ref, structuralFingerprint: "staged-preview" },
    }));

    render(
      <ConfiguredViewBoard {...rendererProps({ onStageOps, execution: { ...result, rows } })} />,
    );

    plannedTitle().focus();
    fireEvent.keyDown(plannedTitle(), { key: "m" });
    fireEvent.click(screen.getByRole("menuitem", { name: "Active" }));

    await waitFor(() => expect(onStageOps).toHaveBeenCalledTimes(1));
    expect(onStageOps).toHaveBeenCalledWith([
      expect.objectContaining({ path: "docs/specs/alpha.md", structuralFingerprint: undefined }),
    ]);
  });

  it("reports a failed move instead of leaving a silent rejection", async () => {
    const onStageOps = vi.fn(async () => {
      throw new Error("edit session conflict");
    });

    render(<ConfiguredViewBoard {...rendererProps({ onStageOps })} />);
    const card = within(screen.getByLabelText("Planned column")).getByRole("article");

    plannedTitle().focus();
    fireEvent.keyDown(plannedTitle(), { key: "m" });
    fireEvent.click(screen.getByRole("menuitem", { name: "Active" }));

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(/Could not move .+ to Active: edit session conflict/);
    // The Ledger shows the message first and brings its cards up to date just after.
    await waitFor(() => expect(card).not.toHaveAttribute("aria-busy"));
  });

  it("has no move control when the board is read-only", () => {
    const result = boardExecution();
    const onStageOps = vi.fn(async () => {});

    const { rerender } = render(
      <ConfiguredViewBoard {...rendererProps({ execution: result, onStageOps })} />,
    );

    const card = within(screen.getByLabelText("Planned column")).getByRole("article");
    expect(card).toHaveAttribute("draggable", "true");
    expect(screen.getAllByRole("button", { name: /^Move / })[0]).toBeVisible();

    if (result.board) result.board.editable = false;
    rerender(<ConfiguredViewBoard {...rendererProps({ execution: result, onStageOps })} />);
    expect(
      within(screen.getByLabelText("Planned column")).getByRole("article"),
    ).not.toHaveAttribute("draggable");
    expect(screen.queryByRole("button", { name: /^Move / })).not.toBeInTheDocument();
    fireEvent.keyDown(plannedTitle(), { key: "m" });
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(onStageOps).not.toHaveBeenCalled();
  });

  it("shows the unavailable message when board layout is absent", () => {
    const result = boardExecution();
    result.board = undefined;
    render(<ConfiguredViewBoard {...rendererProps({ execution: result })} />);

    expect(screen.getByText("This view has no field to lay a board out by.")).toBeVisible();
  });

  it("replaces grouping with column and lane pickers in the board shell", () => {
    const view = {
      ...baseView,
      availableVariants: ["table", "kanban", "card"],
      variants: {
        ...baseView.variants,
        card: { title: "title" },
        kanban: { columnField: "frontmatter.spec-status" },
      },
    };

    const result = boardExecution();
    result.view = view;
    renderView({
      view,
      execution: result,
      state: { variant: "kanban", page: { offset: 0, first: 25 } },
      onStageOps: vi.fn(async () => {}),
    });

    expect(screen.queryByLabelText("Group by")).not.toBeInTheDocument();
    expect(screen.getByLabelText("Board columns")).toHaveValue("frontmatter.spec-status");
    expect(screen.getByLabelText("Board lanes")).toHaveValue("none");
    openViewOptions();
    expect(screen.queryByRole("button", { name: "Columns" })).not.toBeInTheDocument();
  });

  it("lists an authored card's inline field in the open record, which no column offers", () => {
    const result = boardExecution();
    const field = "inline.estimate";
    result.card = { ...configuredCardLayout, fields: [{ field, label: "Estimate" }] };
    result.capabilities?.push({
      key: field,
      label: "Estimate",
      sortable: false,
      groupable: false,
    });

    for (const row of result.rows) row.fields = { ...row.fields, inline: { estimate: "5 days" } };
    result.view = {
      ...baseView,
      availableVariants: ["table", "kanban"],
      variants: { ...baseView.variants, kanban: { columnField: "frontmatter.spec-status" } },
    };
    renderView({ view: result.view, execution: result, state: { variant: "kanban" } });

    fireEvent.click(plannedTitle());
    expect(inLeaf().getByText("5 days")).toBeVisible();
  });
});

/** The title of the only card in the first column, which holds the card's keys. */
const plannedTitle = () =>
  within(screen.getByLabelText("Planned column")).getByRole("link", { name: "Alpha Spec" });

function dragDataTransfer() {
  return {
    effectAllowed: "none",
    dropEffect: "none",
    setData: vi.fn(),
    getData: vi.fn(),
  };
}
