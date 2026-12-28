import { fireEvent, screen } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";

import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { ConfiguredTableCellContent } from "./ConfiguredTableCell";
import { editOpForCell } from "./ConfiguredTableCellHelpers";
import { actionItemRow } from "./ConfiguredView.testFixtures";
import {
  clearPersistedEditorDraft,
  readPersistedEditorDraftRecord,
  writePersistedEditorDraft,
} from "./editing/draftStorage";
import { remainingEdits, saveBoundary } from "./editing/editRecovery";
import {
  consolidateSourceOperations,
  rebaseCommittedFieldWitnesses,
} from "./editing/editSessionState";

const row = { ...actionItemRow, fields: { summary: "Same" }, rowRevision: "original" };

const target = "field:meetings%2Fplanning.md%23%5EAI-1:AI-1:summary";

beforeEach(() => clearPersistedEditorDraft("/vault", target));

function cell(
  rowRevision: string | undefined,
  onStageOps: () => Promise<void>,
  summary: string | string[] = "Same",
) {
  return (
    <ConfiguredTableCellContent
      row={{ ...row, rowRevision, fields: { summary } }}
      field="summary"
      columnIndex={1}
      vaultKey="/vault"
      capability={{
        key: "summary",
        label: "Summary",
        valueKind: "string",
        sortable: true,
        groupable: true,
        filterOps: ["eq"],
        edit: { kind: "scalar", operation: "setField", field: "summary", list: false },
      }}
      onStageOps={onStageOps}
    />
  );
}

it("closes an unchanged scalar editor when the record has extra values", () => {
  const stage = vi.fn(async () => {});
  render(cell(undefined, stage, ["First", "Second"]));
  fireEvent.click(screen.getByRole("button", { name: "Edit Summary" }));
  const input = screen.getByRole("textbox", { name: "Edit Summary" });
  expect(input).toHaveValue("First");
  fireEvent.blur(input);
  expect(screen.getByRole("button", { name: "Edit Summary" })).toBeVisible();
  expect(stage).not.toHaveBeenCalled();
});

it("uses the revision at editor open even when a refresh precedes the first keystroke", () => {
  const stage = vi.fn(async () => {});
  const { rerender } = render(cell("original", stage));
  fireEvent.click(screen.getByRole("button", { name: "Edit Summary" }));
  rerender(cell("replacement", stage));
  const input = screen.getByRole("textbox", { name: "Edit Summary" });
  fireEvent.change(input, { target: { value: "Changed" } });
  expect(readPersistedEditorDraftRecord("/vault", target)?.expected?.rowRevision).toBe("original");
  fireEvent.blur(input);

  expect(stage).toHaveBeenCalledWith([
    expect.objectContaining({
      value: "Changed",
      expected: { rowRevision: "original", field: { kind: "scalar", scalar: "Same" } },
    }),
  ]);
});

it.each(["original", undefined])("recovers the draft's revision (%s) and source", (rowRevision) => {
  const stage = vi.fn(async () => {});

  const expected = {
    field: { kind: "scalar" as const, scalar: "Before" },
    rowRevision,
    sourceHash: "hash",
    sourceContent: "- Before",
  };

  writePersistedEditorDraft("/vault", target, "Draft", expected);
  render(cell("replacement", stage));
  fireEvent.click(screen.getByRole("button", { name: "Edit Summary" }));
  const input = screen.getByRole("textbox", { name: "Edit Summary" });
  expect(input).toHaveValue("Draft");
  fireEvent.blur(input);

  expect(stage).toHaveBeenCalledWith([expect.objectContaining({ value: "Draft", expected })]);
});

it.each([undefined, { field: { kind: "scalar" as const, scalar: "Before" } }])(
  "requires a new edit before staging a draft without row or source evidence (%j)",
  (expected) => {
    const stage = vi.fn(async () => {});
    writePersistedEditorDraft("/vault", target, "Unverified", expected);
    render(cell("replacement", stage));
    fireEvent.click(screen.getByRole("button", { name: "Edit Summary" }));
    const input = screen.getByRole("textbox", { name: "Edit Summary" });
    expect(input).toHaveValue("Unverified");
    fireEvent.blur(input);
    expect(stage).not.toHaveBeenCalled();
    expect(readPersistedEditorDraftRecord("/vault", target)?.value).toBe("Unverified");

    fireEvent.change(input, { target: { value: "Revised" } });
    fireEvent.blur(input);
    expect(stage).toHaveBeenCalledWith([
      expect.objectContaining({
        value: "Revised",
        expected: { rowRevision: "replacement", field: { kind: "scalar", scalar: "Same" } },
      }),
    ]);
  },
);

it("keeps a field-only draft's original expectation on an unversioned row", () => {
  const stage = vi.fn(async () => {});
  const expected = { field: { kind: "scalar" as const, scalar: "Before" } };
  writePersistedEditorDraft("/vault", target, "Draft", expected);
  render(cell(undefined, stage));
  fireEvent.click(screen.getByRole("button", { name: "Edit Summary" }));
  fireEvent.blur(screen.getByRole("textbox", { name: "Edit Summary" }));
  expect(stage).toHaveBeenCalledWith([expect.objectContaining({ value: "Draft", expected })]);
});

it("keeps the displayed field value when a saved sibling had the same address", () => {
  const saved = editOpForCell(row, "summary", "summary", "setField", "Moved")!;
  const after = { ...row, rowRevision: "preview", fields: { summary: "Same" } };
  const click = editOpForCell(after, "summary", "summary", "setField", "Changed")!;
  expect(rebaseCommittedFieldWitnesses([click], [saved])).toEqual([click]);
});

it("recovers a click during Save at the displayed address even if a sibling moved from it", () => {
  const original = { ...row.ref, fragment: "item-100", nodeId: "item-100" };
  const preview = { ...original, fragment: "item-130", nodeId: "item-130" };
  const saved = editOpForCell({ ...row, ref: original }, "summary", "summary", "setField", "Hi")!;

  const click = editOpForCell(
    { ...row, ref: original, rowRevision: "preview", fields: { done: false } },
    "done",
    "done",
    "setField",
    "true",
  )!;

  const recovered = remainingEdits(
    [saved, click],
    new Map([[click.id!, 2]]),
    {
      requestId: "save",
      expectedRevision: 1,
      snapshot: { sessionId: "session", revision: 1, ops: [saved] },
      boundaryOps: [saved],
      boundaryRevisions: { [saved.id!]: 1 },
    },
    {
      sessionId: "session",
      status: "clean",
      hasUncommittedChanges: false,
      createdAt: "2026-12-27T00:00:00Z",
      updatedAt: "2026-12-27T00:00:01Z",
      refLineage: [{ original, preview }],
    },
  );

  expect(recovered).toEqual([click]);
});

it("does not give an old edit the witness of a newer edit at the same address", () => {
  const current = editOpForCell(
    { ...row, rowRevision: "replacement" },
    "summary",
    "summary",
    "setField",
    "New",
  )!;

  const stale = editOpForCell(row, "summary", "summary", "setField", "Old")!;
  const { incoming } = consolidateSourceOperations([current], [stale], []);

  expect(incoming[0]?.expected?.rowRevision).toBe("original");
  expect(incoming[0]?.id).not.toBe(current.id);

  const boundary = new Map([[stale.id!, 1]]);
  const revisions = new Map([[current.id!, 2]]);
  expect(saveBoundary([stale], boundary, [current], revisions)).toEqual([stale]);
});
