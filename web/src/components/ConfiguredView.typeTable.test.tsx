import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { useState } from "react";

import type {
  OntologyEditOp,
  ViewExecuteResponse,
  ViewFieldCapability,
  ViewTableRow,
} from "../api/types";
import { withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { nativePreferenceScope } from "../viewPreferences/native";
import { getPreferenceStore } from "../viewPreferences/store";
import {
  baseView,
  inLeaf,
  inSheet,
  leaf,
  openViewOptions,
  rowOf,
  rowTitle,
  secondRow,
} from "./ConfiguredView.testFixtures";
import {
  executedWith,
  STATUS,
  typeExecution,
  typeView as view,
} from "./ConfiguredView.typeFixtures";

function stats(filled: Record<string, number>): ViewExecuteResponse["stats"] {
  return {
    total: 2,
    issueCount: 0,
    staleCount: 0,
    fields: Object.entries(filled).map(([field, count]) => ({ field, filled: count })),
  };
}

describe("type collection table columns", () => {
  it("keeps the column of a field the reader filters on, though no matching row fills it", () => {
    render(
      view({
        execution: typeExecution({ stats: stats({ "frontmatter.id": 0 }) }),
        state: { filters: [{ field: "frontmatter.id", op: "missing" }] },
      }),
    );

    expect(screen.getByRole("columnheader", { name: "ID" })).toBeVisible();
  });

  it("re-shows one empty column without freezing whether the others hide", () => {
    const { rerender } = render(
      view({
        execution: typeExecution({ stats: stats({ "frontmatter.id": 0, updatedAt: 0 }) }),
        vaultKey: "vault",
      }),
    );

    expect(screen.queryByRole("columnheader", { name: "Updated" })).toBeNull();
    openViewOptions();
    openViewOptions();
    const menu = screen.getByRole("group", { name: "Visible columns" });
    fireEvent.click(within(menu).getByLabelText(/^ID/));
    expect(screen.getByRole("columnheader", { name: "ID" })).toBeVisible();
    expect(screen.queryByRole("columnheader", { name: "Updated" })).toBeNull();

    // Updated is still a default column, so it shows as soon as rows fill it.
    rerender(
      view({
        execution: typeExecution({ stats: stats({ "frontmatter.id": 0, updatedAt: 2 }) }),
        vaultKey: "vault",
      }),
    );
    expect(screen.getByRole("columnheader", { name: "Updated" })).toBeVisible();
    expect(screen.getByRole("columnheader", { name: "ID" })).toBeVisible();

    // Hiding the re-shown column returns it to the hidden-empty list.
    fireEvent.click(within(menu).getByLabelText(/^ID/));
    expect(screen.queryByRole("columnheader", { name: "ID" })).toBeNull();
    openViewOptions();
    expect(screen.getByRole("group", { name: "Visible columns" })).toHaveTextContent(
      "1 hidden empty",
    );
  });
});

describe("type collection table rows", () => {
  it("opens a record on a double-click of its title, not of a control in its row", () => {
    const onOpenRow = vi.fn();
    render(view({ onOpenRow, onStageOps: vi.fn(), execution: typeExecution({ groups: [] }) }));

    fireEvent.doubleClick(within(rowOf("Alpha Spec")).getByRole("button", { name: "Edit Status" }));
    expect(onOpenRow).not.toHaveBeenCalled();
    // The title covers its row, so a double-click between the controls is on it too.
    fireEvent.doubleClick(rowTitle("Alpha Spec"));
    expect(onOpenRow).toHaveBeenCalledWith(expect.objectContaining({ title: "Alpha Spec" }));
  });

  it("reads Changed in the same steps as board cards: hours under one day, days under two months", () => {
    const now = Math.floor(Date.now() / 1000);

    const rows = [
      { ...specRow("alpha", "active"), updatedAt: now - 30 * 3600 },
      { ...specRow("bravo", "active"), updatedAt: now - 45 * 86_400 },
      { ...specRow("charlie", "active"), updatedAt: now - 400 * 86_400 },
    ];

    render(view({ execution: typeExecution({ groups: [] }, rows) }));

    expect(
      inSheet()
        .getAllByRole("time")
        .map((time) => time.textContent),
    ).toEqual(["1d", "45d", "13mo"]);
  });

  it("shows a record beside the list on a click, and opens it from the leaf, a key, or its row", () => {
    const onOpenRow = vi.fn();
    render(view({ onOpenRow }));
    const bravo = expect.objectContaining({ title: "Bravo Spec" });

    expect(inLeaf().getByRole("heading", { name: "Alpha Spec" })).toBeVisible();
    fireEvent.click(rowTitle("Bravo Spec"));
    expect(inLeaf().getByRole("heading", { name: "Bravo Spec" })).toBeVisible();
    expect(leaf()).toHaveAttribute("data-cite-record-path", "docs/specs/bravo.md");
    expect(onOpenRow).not.toHaveBeenCalled();

    fireEvent.click(inLeaf().getByRole("link", { name: /^Open/ }));
    expect(onOpenRow).toHaveBeenLastCalledWith(bravo, "activate");
    fireEvent.click(within(rowOf("Bravo Spec")).getByRole("button", { name: "Open Bravo Spec" }));
    expect(onOpenRow).toHaveBeenCalledTimes(2);

    // Cmd-click opens beside, and Enter opens too.
    fireEvent.click(rowTitle("Bravo Spec"), { metaKey: true });
    expect(onOpenRow).toHaveBeenLastCalledWith(bravo, "beside");
    fireEvent.keyDown(rowTitle("Bravo Spec"), { key: "Enter" });
    expect(onOpenRow).toHaveBeenLastCalledWith(bravo, "activate");
    expect(onOpenRow).toHaveBeenCalledTimes(4);
  });
});

function specRow(name: string, status: string): ViewTableRow {
  return {
    ...secondRow,
    ref: { notePath: `docs/specs/${name}.md`, kind: "NOTE" },
    path: `docs/specs/${name}.md`,
    title: `${name} spec`,
    fields: { frontmatter: { id: name, "spec-status": status } },
  };
}

function statusGroup(value: string, rowStart: number, rowEnd: number, collapsed = false) {
  return {
    field: STATUS,
    key: `${STATUS}:${value}`,
    value,
    label: value,
    count: rowEnd - rowStart,
    depth: 0,
    rowStart,
    rowEnd,
    collapsedByDefault: collapsed,
  };
}

const bar = () => screen.getByRole("toolbar", { name: "Edit selected rows" });

describe("type collection table selection", () => {
  it("selects a shift-range over the rendered rows only, skipping collapsed groups", () => {
    const rows = [
      specRow("alpha", "active"),
      specRow("bravo", "active"),
      specRow("charlie", "archived"),
      specRow("delta", "archived"),
      specRow("echo", "draft"),
    ];

    const groups = [
      statusGroup("active", 0, 2),
      statusGroup("archived", 2, 4, true),
      statusGroup("draft", 4, 5),
    ];

    render(view({ execution: typeExecution({ groups }, rows), onStageOps: vi.fn() }));

    fireEvent.click(screen.getByRole("checkbox", { name: "Select alpha spec" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Select echo spec" }), { shiftKey: true });
    expect(bar()).toHaveTextContent("3 selected");

    fireEvent.click(screen.getByRole("checkbox", { name: "Select all shown rows" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Select all shown rows" }));
    expect(bar()).toHaveTextContent("3 selected");
  });

  it("unchecks checked rows that a filter hides", () => {
    const rows = [
      specRow("alpha", "active"),
      specRow("bravo", "active"),
      specRow("charlie", "draft"),
    ];

    const props = { onStageOps: vi.fn() };
    const { rerender } = render(view({ ...props, execution: typeExecution({ groups: [] }, rows) }));

    fireEvent.click(screen.getByRole("checkbox", { name: "Select alpha spec" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Select charlie spec" }));
    expect(bar()).toHaveTextContent("2 selected");

    rerender(view({ ...props, execution: typeExecution({ groups: [] }, rows.slice(0, 2)) }));
    expect(bar()).toHaveTextContent("1 selected");

    // Clearing the filter does not bring the hidden row's check back.
    rerender(view({ ...props, execution: typeExecution({ groups: [] }, rows) }));
    expect(bar()).toHaveTextContent("1 selected");
  });
});

describe("type collection bulk edits", () => {
  it("unchecks a replaced embedded row and stages the other row with its own revision", () => {
    const onStageOps = vi.fn(async () => {});

    const table = (revision: string) =>
      view({
        execution: typeExecution(
          { groups: [] },
          ["alpha", "bravo"].map((name) => ({
            ...specRow(name, "active"),
            ref: { notePath: `docs/specs/${name}.md`, fragment: "item-1", kind: "EMBEDDED" },
            rowRevision: name === "alpha" ? revision : "unchanged",
          })),
        ),
        onStageOps,
      });

    const { rerender } = render(table("original"));
    fireEvent.click(screen.getByRole("checkbox", { name: "Select all shown rows" }));
    rerender(table("replacement"));
    expect(bar()).toHaveTextContent("1 selected");
    fireEvent.change(within(bar()).getByLabelText("Set Status"), { target: { value: "archived" } });

    expect(onStageOps).toHaveBeenCalledWith([
      expect.objectContaining({
        path: "docs/specs/bravo.md#item-1",
        expected: expect.objectContaining({ rowRevision: "unchanged" }),
      }),
    ]);
  });

  it("clears the checked rows on Escape from the bulk bar", () => {
    render(view({ execution: typeExecution({ groups: [] }), onStageOps: vi.fn() }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Select all shown rows" }));

    // Checked rows are announced by their checkboxes, apart from the record that is open.
    expect(rowTitle("Bravo Spec")).not.toHaveAttribute("aria-current");

    const set = within(bar()).getByLabelText("Set Status");
    set.focus();
    fireEvent.keyDown(set, { key: "Escape" });
    expect(screen.queryByRole("toolbar", { name: "Edit selected rows" })).toBeNull();
    expect(screen.getByRole("checkbox", { name: "Select all shown rows" })).not.toBeChecked();
  });

  it("says why a bulk edit could not stage", async () => {
    const onStageOps = vi.fn().mockRejectedValue(new Error("the edit session is conflicted"));
    render(view({ execution: typeExecution({ groups: [] }), onStageOps }));

    fireEvent.click(screen.getByRole("checkbox", { name: "Select all shown rows" }));
    fireEvent.change(within(bar()).getByLabelText("Set Status"), { target: { value: "archived" } });

    expect(await within(bar()).findByRole("alert")).toHaveTextContent(
      "Could not set Status on 2 rows: the edit session is conflicted",
    );
  });
});

function StagingHarness({
  rows,
  onStaged,
  refreshing = false,
}: {
  rows: ViewTableRow[];
  refreshing?: boolean;
  onStaged: (ops: OntologyEditOp[]) => void;
}) {
  const [ops, setOps] = useState<OntologyEditOp[]>([]);

  const owners: ViewFieldCapability = {
    key: "owners",
    label: "Owners",
    sortable: false,
    groupable: false,
    filterOps: [],
    edit: {
      kind: "node",
      operation: "setLinkField",
      field: "owners",
      list: true,
      candidates: ["Alice", "Bob"].map((name) => ({
        ref: { notePath: `people/${name.toLowerCase()}.md`, kind: "NOTE" },
        value: `[[${name}]]`,
        label: name,
        path: `people/${name.toLowerCase()}.md`,
      })),
    },
  };

  const base = typeExecution({ groups: [] }, rows);

  return view({
    execution: {
      ...base,
      capabilities: [...(base.capabilities ?? []), owners],
      profile: { ...base.profile!, relationFields: ["owners"] },
    },
    stagedEditsPending: refreshing,
    editSession: {
      sessionId: "session-1",
      status: "dirty",
      hasUncommittedChanges: ops.length > 0,
      createdAt: "2026-05-06T00:00:00Z",
      updatedAt: "2026-05-06T00:00:01Z",
      ops: refreshing ? ops.map((op) => ({ ...op, expected: { field: op.expected?.field } })) : ops,
    },
    // Same-target edits replace the earlier op, as the edit session does.
    onStageOps: async (staged) => {
      onStaged(staged);
      setOps((current) => [
        ...current.filter((op) => !staged.some((next) => next.id === op.id)),
        ...staged,
      ]);
    },
  });
}

describe("type collection bulk link edits", () => {
  it.each(["[[Alice]]", "[[Bob]]"])(
    "adds %s without using the previous occupant's staged links",
    async (value) => {
      const onStaged = vi.fn();
      const base = specRow("alpha", "active");
      const ref = { ...base.ref, kind: "EMBEDDED", fragment: "item-100" };

      const table = (rowRevision: string, owners: string[]) => (
        <StagingHarness
          rows={[{ ...base, ref, rowRevision, fields: { ...base.fields, owners } }]}
          onStaged={onStaged}
        />
      );

      const { rerender } = render(table("original", []));
      const select = () => screen.getByRole("checkbox", { name: "Select all shown rows" });
      const add = () => within(bar()).getByLabelText("Add Owners");
      fireEvent.click(select());
      fireEvent.change(add(), { target: { value: "[[Alice]]" } });
      await waitFor(() => expect(onStaged).toHaveBeenCalledTimes(1));

      rerender(table("replacement", ["[[Drew]]"]));
      fireEvent.click(select());
      fireEvent.change(add(), { target: { value } });
      expect(onStaged).toHaveBeenLastCalledWith([
        expect.objectContaining({
          path: "docs/specs/alpha.md#item-100",
          values: ["[[Drew]]", value],
          expected: { rowRevision: "replacement", field: { kind: "list", items: ["[[Drew]]"] } },
        }),
      ]);
    },
  );

  it("waits for the accepted links before appending to a versioned row", async () => {
    const onStaged = vi.fn();
    const base = specRow("alpha", "active");
    const ref = { ...base.ref, kind: "EMBEDDED", fragment: "^one" };
    const select = () => screen.getByRole("checkbox", { name: "Select all shown rows" });
    const add = () => within(bar()).getByLabelText("Add Owners");

    const table = (rowRevision: string, owners: string[], refreshing = false) => (
      <StagingHarness
        rows={[{ ...base, ref, rowRevision, fields: { ...base.fields, owners } }]}
        refreshing={refreshing}
        onStaged={onStaged}
      />
    );

    const { rerender } = render(table("original", []));
    fireEvent.click(select());
    fireEvent.change(add(), { target: { value: "[[Alice]]" } });
    await waitFor(() => expect(onStaged).toHaveBeenCalledTimes(1));
    rerender(table("original", [], true));
    expect(add()).toBeDisabled();
    rerender(table("accepted", ["[[Alice]]"]));
    fireEvent.click(select());
    expect(add()).toBeEnabled();
    fireEvent.change(add(), { target: { value: "[[Bob]]" } });
    expect(onStaged).toHaveBeenLastCalledWith([
      expect.objectContaining({ field: "owners", values: ["[[Alice]]", "[[Bob]]"] }),
    ]);
  });

  it("keeps an earlier staged link when another is added before the rows refresh", async () => {
    const onStaged = vi.fn();
    render(<StagingHarness rows={[specRow("alpha", "active")]} onStaged={onStaged} />);
    const add = () => within(bar()).getByLabelText("Add Owners");

    fireEvent.click(screen.getByRole("checkbox", { name: "Select all shown rows" }));
    fireEvent.change(add(), { target: { value: "[[Alice]]" } });
    await waitFor(() => expect(onStaged).toHaveBeenCalledTimes(1));
    fireEvent.change(add(), { target: { value: "[[Bob]]" } });
    await waitFor(() => expect(onStaged).toHaveBeenCalledTimes(2));

    expect(onStaged.mock.calls[1][0]).toEqual([
      expect.objectContaining({ field: "owners", values: ["[[Alice]]", "[[Bob]]"] }),
    ]);
  });
});

describe("type collection table sorting", () => {
  it("marks the sort the view ran with until the reader picks one, and adds to it", () => {
    const onStateChange = vi.fn();
    const changed = { field: "updatedAt", direction: "desc" as const };
    render(view({ onStateChange, execution: executedWith({ sort: [changed] }) }));

    expect(screen.getByRole("columnheader", { name: "Updated" })).toHaveAttribute(
      "aria-sort",
      "descending",
    );
    fireEvent.click(screen.getByRole("button", { name: "Sort Product spec ascending" }), {
      shiftKey: true,
    });
    expect(onStateChange).toHaveBeenLastCalledWith(
      expect.objectContaining({ sort: [changed, { field: "title", direction: "asc" }] }),
    );
  });
});

describe("type collection column resizing", () => {
  withFakeFetch();

  const storedWidths = () => {
    const values = getPreferenceStore(nativePreferenceScope(baseView), "vault").getSnapshot()
      .values;

    return Object.hasOwn(values, "native.widths") ? JSON.stringify(values["native.widths"]) : null;
  };

  /** The Status column's own track; jsdom lays nothing out, so its head says 120px. */
  function statusColumn() {
    const head = screen.getByRole("columnheader", { name: "Status" });
    Object.defineProperty(head, "offsetWidth", { configurable: true, value: 120 });

    const columns = document
      .querySelector<HTMLElement>(".rz-ledger")!
      .style.getPropertyValue("--columns");

    // The mark and the title come first.
    return columns.replace("minmax(0, 1fr)", "1fr").split(" ")[2];
  }

  function drag(handle: Element, to: number) {
    fireEvent.pointerDown(handle, { clientX: 100 });
    act(() => {
      window.dispatchEvent(new MouseEvent("pointermove", { clientX: to }));
    });
  }

  it("sizes the column while dragging and keeps the width on release", () => {
    // Ungrouped, so the Status column shows.
    render(view({ vaultKey: "vault", execution: typeExecution({ groups: [] }) }));
    statusColumn();

    // The handle is on the column's left edge, so a drag to the left widens it.
    drag(screen.getByRole("separator", { name: "Resize Status" }), 40);
    expect(statusColumn()).toBe("180px");
    expect(storedWidths()).toBeNull();

    act(() => {
      window.dispatchEvent(new MouseEvent("pointerup"));
    });
    expect(statusColumn()).toBe("180px");
    expect(JSON.parse(storedWidths() ?? "{}")).toEqual({ "frontmatter.spec-status": 180 });
  });

  it("puts the width back when the pointer is canceled", () => {
    // Ungrouped, so the Status column shows.
    render(view({ vaultKey: "vault", execution: typeExecution({ groups: [] }) }));
    const before = statusColumn();

    drag(screen.getByRole("separator", { name: "Resize Status" }), 40);
    expect(statusColumn()).toBe("180px");
    act(() => {
      window.dispatchEvent(new MouseEvent("pointercancel"));
      window.dispatchEvent(new MouseEvent("pointermove", { clientX: 220 }));
    });

    expect(statusColumn()).toBe(before);
    expect(storedWidths()).toBeNull();
  });

  it("resizes from the keyboard with the arrow keys on the focused handle", () => {
    // Ungrouped, so the Status column shows.
    render(view({ vaultKey: "vault", execution: typeExecution({ groups: [] }) }));
    const width = Number.parseInt(statusColumn(), 10);
    const handle = screen.getByRole("separator", { name: "Resize Status" });

    handle.focus();
    fireEvent.keyDown(handle, { key: "ArrowRight" });
    expect(statusColumn()).toBe(`${width + 16}px`);
    expect(handle).toHaveAttribute("aria-valuenow", String(width + 16));
  });
});
