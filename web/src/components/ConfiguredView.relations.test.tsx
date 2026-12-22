import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { PropsWithChildren } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type {
  NodePreview,
  OntologyEditSessionResponse,
  ViewFieldCapability,
  ViewTableRow,
} from "../api/types";
import { withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient } from "../test/renderWithQueryClient";
import type { EditCandidate } from "./ConfiguredTableCellHelpers";
import { NodeEditableCell } from "./ConfiguredTableNodeEditor";
import { relationDisplayValue } from "./ConfiguredTableCellReadOnly";
import { ConfiguredViewBoard } from "./ConfiguredViewBoard";
import { ConfiguredViewTable } from "./ConfiguredViewTable";
import {
  actionItemRow,
  boardExecution,
  editInLeaf,
  execution,
  inLeaf,
  inSheet,
  rendererProps,
  renderView,
} from "./ConfiguredView.testFixtures";

const titleField: ViewFieldCapability = {
  key: "title",
  label: "Title",
  sortable: true,
  groupable: false,
  filterOps: ["contains"],
};

function actionItemTable(row: ViewTableRow, ...fields: ViewFieldCapability[]) {
  const capabilities = [titleField, ...fields];

  return {
    ...execution([row]),
    capabilities,
    columns: capabilities.map(({ key, label }) => ({ field: key, label })),
  };
}

const assigneeColumn: ViewFieldCapability = {
  key: "assignedTo",
  label: "Assigned To",
  sortable: true,
  groupable: true,
  filterOps: ["eq"],
};

const readOnlyAssignee: ViewFieldCapability = {
  ...assigneeColumn,
  valueKind: "relation",
  importance: "NORMAL",
};

const relationPreview: NodePreview = {
  ref: "people/alice.md",
  path: "people/alice.md",
  title: "Alice Example",
  format: "markdown",
  fragmentResolved: true,
  fields: [],
  hasIssues: false,
};

const linkedPreview: NodePreview = {
  ...relationPreview,
  fields: [
    {
      name: "related",
      label: "Related",
      kind: "link",
      importance: "NORMAL",
      values: [{ text: "Nested note", target: "notes/nested.md" }],
    },
  ],
};

const linkedRow: ViewTableRow = {
  ...actionItemRow,
  relationValues: {
    assignedTo: [
      {
        value: "[[people/alice.md]]",
        ref: { notePath: "people/alice.md", kind: "NOTE" },
        title: "Alice Example",
      },
    ],
  },
};

async function advancePreview(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

describe("Configured relation previews", () => {
  const http = withFakeFetch();

  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(0);
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("shares hover, focus, Tab, blur, Escape, and accessibility behavior", async () => {
    http.json("GET", "/api/v1/nodes/preview", relationPreview);
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });

    const result = { ...actionItemTable(linkedRow, readOnlyAssignee), groups: [] };

    function Wrapper({ children }: PropsWithChildren) {
      return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
    }

    render(<ConfiguredViewTable {...rendererProps({ execution: result })} />, {
      wrapper: Wrapper,
    });

    const link = inSheet().getByRole("link", { name: "Alice Example" });

    fireEvent.mouseEnter(link);
    await advancePreview(100);
    await advancePreview(200);

    let card = screen.getByRole("region", { name: "Preview of Alice Example" });
    expect(link).toHaveAttribute("aria-describedby", card.id);
    expect(http.requests("GET", "/api/v1/nodes/preview")[0]?.query.get("ref")).toBe(
      "people/alice.md",
    );
    expect(http.requests("GET", "/api/v1/nodes/preview")[0]?.query.get("from")).toBe(
      "meetings/planning.md",
    );

    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("region", { name: "Preview of Alice Example" })).toBeNull();

    act(() => link.focus());
    await advancePreview(100);
    await advancePreview(200);

    card = screen.getByRole("region", { name: "Preview of Alice Example" });
    fireEvent.keyDown(link, { key: "Tab" });
    expect(card).toHaveFocus();
    fireEvent.keyDown(card, { key: "Tab", shiftKey: true });
    expect(link).toHaveFocus();
    fireEvent.blur(link);
    await advancePreview(150);
    expect(screen.queryByRole("region", { name: "Preview of Alice Example" })).toBeNull();
  });

  /** The assignee's link in the list, with its preview open. */
  async function openPreview() {
    const trigger = inSheet().getByRole("link", { name: "Alice Example" });
    act(() => trigger.focus());
    await advancePreview(100);
    await advancePreview(200);

    return trigger;
  }

  it("keeps preview links outside table keyboard navigation and returns focus on Escape", async () => {
    http.json("GET", "/api/v1/nodes/preview", linkedPreview);
    const result = { ...actionItemTable(linkedRow, readOnlyAssignee), groups: [] };
    renderWithQueryClient(<ConfiguredViewTable {...rendererProps({ execution: result })} />);

    const trigger = await openPreview();
    const link = screen.getByRole("link", { name: "Nested note" });
    act(() => link.focus());

    fireEvent.keyDown(link, { key: "ArrowLeft" });
    expect(link).toHaveFocus();
    fireEvent.keyDown(link, { key: "Escape" });
    expect(screen.queryByRole("region", { name: "Preview of Alice Example" })).toBeNull();
    expect(trigger).toHaveFocus();
  });

  it("lets a preview link drag without dragging its owning board card", async () => {
    http.json("GET", "/api/v1/nodes/preview", linkedPreview);
    const board = boardExecution();
    const capabilities = [...(board.capabilities ?? []), readOnlyAssignee];

    const { container } = renderWithQueryClient(
      <ConfiguredViewBoard
        {...rendererProps({
          execution: {
            ...board,
            rows: [
              {
                ...board.rows[0],
                fields: { ...board.rows[0].fields, assignedTo: "[[people/alice.md]]" },
                relationValues: linkedRow.relationValues,
              },
              board.rows[1],
            ],
            capabilities,
            card: { title: { field: "title" }, fields: [{ field: "assignedTo" }] },
          },
          onStageOps: vi.fn(async () => {}),
        })}
      />,
    );

    const dataTransfer = { setData: vi.fn(), setDragImage: vi.fn() };
    await openPreview();
    fireEvent.dragStart(screen.getByRole("link", { name: "Nested note" }), { dataTransfer });
    expect(container.querySelector(".is-dragging")).toBeNull();

    // The card itself still drags.
    fireEvent.dragStart(container.querySelector("article")!, { dataTransfer });
    expect(container.querySelector(".is-dragging")).not.toBeNull();
  });
});

describe("relationDisplayValue", () => {
  it("keeps commas inside complete wikilinks while using aliases and basenames", () => {
    expect(relationDisplayValue("[[people/jane.md|Doe, Jane]], [[people/john-smith.md]]")).toBe(
      "Doe, Jane, john-smith.md",
    );
  });
});

const doneField: ViewFieldCapability = {
  key: "done",
  label: "Done",
  sortable: true,
  groupable: true,
  filterOps: ["eq"],
  edit: {
    kind: "boolean",
    operation: "setField",
    field: "done",
    options: ["false", "true"],
  },
};

const aliceCandidate: EditCandidate = {
  ref: { notePath: "people/alice.md", kind: "NOTE" },
  value: "[[Alice]]",
  label: "Alice",
  path: "people/alice.md",
};

const bobCandidate: EditCandidate = {
  ref: { notePath: "people/bob.md", kind: "NOTE" },
  value: "[[Bob]]",
  label: "Bob",
  path: "people/bob.md",
};

const assigneeEdit = {
  kind: "node",
  operation: "setLinkField",
  field: "assignedTo",
  targetType: "Person",
};

function assigneeField(candidates?: EditCandidate[]): ViewFieldCapability {
  return { ...assigneeColumn, edit: { ...assigneeEdit, candidates } };
}

describe("ConfiguredView boolean and relation editing", () => {
  it("opens each linked record without opening or selecting its source row", () => {
    const onOpenRow = vi.fn();

    const row = {
      ...actionItemRow,
      fields: { ...actionItemRow.fields, assignedTo: "[[Alice]], [[Bob]]" },
      relationValues: {
        assignedTo: [
          {
            value: "[[people/alice.md|Aliased Alice]]",
            ref: { notePath: "people/alice.md", kind: "NOTE" as const },
            title: "Alice Example",
          },
          {
            value: "[[people/bob.md]]",
            ref: {
              notePath: "people/bob.md",
              kind: "EMBEDDED" as const,
              structuralFingerprint: "bob-structural",
            },
            title: "Bob Example",
          },
        ],
      },
    };

    renderView({
      execution: { ...actionItemTable(row, readOnlyAssignee), groups: [] },
      onOpenRow,
    });

    // The row names the first and counts the rest; the open record lists them all.
    const alice = inSheet().getByRole("link", { name: "Alice Example" });
    const bob = inLeaf().getByRole("link", { name: "Bob Example" });
    expect(alice.closest("[data-more]")).toHaveAttribute("data-more", "+1");

    expect(decodeURIComponent(bob.getAttribute("href") || "")).toContain("#struct:bob-structural");
    act(() => alice.focus());
    fireEvent.click(alice);
    expect(onOpenRow).toHaveBeenCalledTimes(1);
    expect(onOpenRow).toHaveBeenCalledWith(
      expect.objectContaining({
        path: "people/alice.md",
        ref: expect.objectContaining({ notePath: "people/alice.md" }),
      }),
      "activate",
    );
    fireEvent.click(bob);
    expect(onOpenRow).toHaveBeenLastCalledWith(
      expect.objectContaining({
        path: "people/bob.md#struct:bob-structural",
        ref: expect.objectContaining({ structuralFingerprint: "bob-structural" }),
      }),
      "activate",
    );
  });

  it("stages false distinctly from an unset boolean", () => {
    const onStageOps = vi.fn().mockResolvedValue(undefined);
    renderView({
      execution: actionItemTable(
        { ...actionItemRow, fields: { ...actionItemRow.fields, done: true } },
        { ...doneField, valueKind: "bool" },
      ),
      onStageOps,
    });

    fireEvent.click(inSheet().getByLabelText("Edit Done"));

    expect(onStageOps).toHaveBeenCalledWith([
      expect.objectContaining({
        value: "false",
        fieldValue: { kind: "scalar", scalar: "false" },
        expected: { field: { kind: "scalar", scalar: "true" } },
      }),
    ]);
  });

  it("treats a numeric zero as a set boolean without rendering its text", () => {
    renderView({
      execution: actionItemTable(
        { ...actionItemRow, fields: { ...actionItemRow.fields, done: 0 } },
        { ...doneField, valueKind: "bool" },
      ),
      onStageOps: vi.fn().mockResolvedValue(undefined),
    });

    expect(inSheet().queryByText("0")).toBeNull();
    expect(inSheet().getByLabelText("Edit Done")).not.toBeChecked();
    // A present value keeps the ghost clear affordance in the DOM.
    expect(inSheet().getByRole("button", { name: "Clear Done" })).toBeInTheDocument();
  });

  it("rolls back optimistic boolean edits when staging fails", async () => {
    const onStageOps = vi.fn().mockRejectedValue(new Error("stage failed"));
    renderView({
      execution: actionItemTable(actionItemRow, doneField),
      onStageOps,
    });

    const checkbox = inSheet().getByLabelText("Edit Done");
    fireEvent.click(checkbox);

    expect(checkbox).toBeChecked();
    await waitFor(() => expect(checkbox).not.toBeChecked());
  });

  it("stages relation edits from filterable node candidates", () => {
    const onStageOps = vi.fn().mockResolvedValue(undefined);
    renderView({
      execution: actionItemTable(actionItemRow, assigneeField([aliceCandidate, bobCandidate])),
      onStageOps,
    });

    fireEvent.click(inSheet().getByRole("button", { name: "Edit Assigned To" }));
    expect(inSheet().getByRole("combobox", { name: "Edit Assigned To" })).toBeInTheDocument();
    fireEvent.change(inSheet().getByLabelText("Edit Assigned To"), {
      target: { value: "[[Bob]]" },
    });

    expect(onStageOps).toHaveBeenCalledWith([
      {
        id: "field:meetings%2Fplanning.md%23%5EAI-1:AI-1:assignedTo",
        kind: "setLinkField",
        path: "meetings/planning.md#^AI-1",
        nodeId: "AI-1",
        structuralFingerprint: "fp-1",
        field: "assignedTo",
        values: ["[[Bob]]"],
        fieldValue: { kind: "list", items: ["[[Bob]]"] },
        expected: { field: { kind: "list", items: ["people/alice.md"] } },
      },
    ]);
  });

  it("does not auto-select the first relation candidate", () => {
    renderView({
      execution: actionItemTable(
        { ...actionItemRow, fields: {} },
        assigneeField([aliceCandidate, bobCandidate]),
      ),
      onStageOps: vi.fn().mockResolvedValue(undefined),
    });

    editInLeaf("Assigned To");
    expect(inLeaf().getByLabelText("Edit Assigned To")).toHaveValue("");
  });

  it("stages clearing a scalar relation as an explicit unset", () => {
    const onStageOps = vi.fn().mockResolvedValue(undefined);
    renderView({
      execution: actionItemTable(actionItemRow, assigneeField([aliceCandidate, bobCandidate])),
      onStageOps,
    });

    fireEvent.click(inSheet().getByRole("button", { name: "Edit Assigned To" }));
    const relation = inSheet().getByRole("combobox", { name: "Edit Assigned To" });
    fireEvent.change(relation, { target: { value: "" } });

    expect(onStageOps).toHaveBeenLastCalledWith([
      expect.objectContaining({
        kind: "setLinkField",
        values: [],
        fieldValue: { kind: "unset" },
        expected: { field: { kind: "list", items: ["people/alice.md"] } },
      }),
    ]);
  });

  it("adds and removes list relation values without replacing the rest", () => {
    const onStageOps = vi.fn().mockResolvedValue(undefined);
    renderView({
      execution: actionItemTable(
        {
          ...actionItemRow,
          fields: {
            ...actionItemRow.fields,
            assignedTo: ["people/bob.md", "people/alice.md"],
          },
        },
        assigneeField([
          aliceCandidate,
          bobCandidate,
          {
            ref: { notePath: "people/carol.md", kind: "NOTE" },
            value: "[[Carol]]",
            label: "Carol",
            path: "people/carol.md",
          },
        ]),
      ),
      onStageOps,
    });

    fireEvent.click(inSheet().getByRole("button", { name: "Edit Assigned To" }));
    fireEvent.change(inSheet().getByRole("combobox", { name: "Add Assigned To" }), {
      target: { value: "[[Carol]]" },
    });

    expect(onStageOps).toHaveBeenLastCalledWith([
      expect.objectContaining({
        values: ["[[Bob]]", "[[Alice]]", "[[Carol]]"],
        fieldValue: { kind: "list", items: ["[[Bob]]", "[[Alice]]", "[[Carol]]"] },
        expected: {
          field: { kind: "list", items: ["people/bob.md", "people/alice.md"] },
        },
      }),
    ]);

    // The row has not refetched yet, so the removal builds on the staged add.
    fireEvent.click(inSheet().getByRole("button", { name: "Remove Bob" }));

    expect(onStageOps).toHaveBeenLastCalledWith([
      expect.objectContaining({
        values: ["[[Alice]]", "[[Carol]]"],
        fieldValue: { kind: "list", items: ["[[Alice]]", "[[Carol]]"] },
      }),
    ]);
  });

  it("keeps relation candidates usable while a staged edit refetches them", async () => {
    let calls = 0;

    vi.stubGlobal(
      "fetch",
      vi.fn(() => {
        calls += 1;

        if (calls > 1) return new Promise(() => {});

        return Promise.resolve({
          ok: true,
          headers: { get: () => "application/json" },
          json: async () => ({
            field: "assignedTo",
            candidates: [{ value: "[[Bob]]", label: "Bob", path: "people/bob.md" }],
          }),
        });
      }),
    );

    const session = (revision: number): OntologyEditSessionResponse => ({
      sessionId: "s1",
      status: "dirty",
      revision,
      hasUncommittedChanges: true,
      createdAt: "2026-09-23T00:00:00Z",
      updatedAt: "2026-09-23T00:00:01Z",
    });

    const cell = (revision: number) => (
      <NodeEditableCell
        viewID="specs.default"
        field="assignedTo"
        capability={undefined}
        edit={assigneeEdit}
        value=""
        list={false}
        dirty={false}
        editSession={session(revision)}
        onStage={vi.fn()}
      />
    );

    const { rerender } = renderWithQueryClient(cell(1));
    fireEvent.click(screen.getByRole("button"));
    expect(await screen.findByRole("option", { name: "Bob" })).toBeInTheDocument();

    rerender(cell(2));
    await waitFor(() => expect(calls).toBe(2));
    expect(screen.getByRole("option", { name: "Bob" })).toBeInTheDocument();
    expect(screen.getByRole("combobox")).toBeEnabled();
    expect(screen.queryByRole("option", { name: "Loading…" })).toBeNull();
  });

  it("loads relation edit candidates when they are not embedded", async () => {
    const onStageOps = vi.fn().mockResolvedValue(undefined);

    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      headers: { get: () => "application/json" },
      json: async () => ({
        field: "assignedTo",
        targetType: "Person",
        candidates: [bobCandidate],
      }),
    });

    vi.stubGlobal("fetch", fetchMock);

    renderView({
      execution: actionItemTable(actionItemRow, assigneeField()),
      onStageOps,
    });

    fireEvent.click(inSheet().getByRole("button", { name: "Edit Assigned To" }));
    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        "/api/v1/views/specs.default/field-candidates?field=assignedTo&limit=50",
        expect.objectContaining({ signal: expect.any(AbortSignal) }),
      );
    });
    await waitFor(() => {
      expect(
        within(inSheet().getByLabelText("Edit Assigned To")).getByRole("option", {
          name: "Bob",
        }),
      ).toBeInTheDocument();
    });

    fireEvent.change(inSheet().getByLabelText("Edit Assigned To"), {
      target: { value: "[[Bob]]" },
    });

    expect(onStageOps).toHaveBeenCalledWith([
      {
        id: "field:meetings%2Fplanning.md%23%5EAI-1:AI-1:assignedTo",
        kind: "setLinkField",
        path: "meetings/planning.md#^AI-1",
        nodeId: "AI-1",
        structuralFingerprint: "fp-1",
        field: "assignedTo",
        values: ["[[Bob]]"],
        fieldValue: { kind: "list", items: ["[[Bob]]"] },
        expected: { field: { kind: "list", items: ["people/alice.md"] } },
      },
    ]);
  });

  it("titles an unresolved relation from its edit candidates", () => {
    renderView({
      execution: actionItemTable(actionItemRow, assigneeField([aliceCandidate])),
      onStageOps: vi.fn().mockResolvedValue(undefined),
    });

    // The row stores a path and carries no resolved relation values.
    expect(inSheet().getByRole("link", { name: "Alice" })).toBeInTheDocument();
    expect(screen.queryByText("people/alice.md")).toBeNull();
  });

  it("selects the current relation candidate from a title wikilink", () => {
    renderView({
      execution: actionItemTable(
        { ...actionItemRow, fields: { ...actionItemRow.fields, assignedTo: "[[Alice]]" } },
        assigneeField([aliceCandidate, bobCandidate]),
      ),
      onStageOps: vi.fn().mockResolvedValue(undefined),
    });

    fireEvent.click(inSheet().getByRole("button", { name: "Edit Assigned To" }));
    expect(inSheet().getByLabelText("Edit Assigned To")).toHaveValue("[[Alice]]");
  });

  it("disambiguates duplicate relation candidate labels", () => {
    const onStageOps = vi.fn().mockResolvedValue(undefined);
    renderView({
      execution: actionItemTable(
        actionItemRow,
        assigneeField([
          { ...aliceCandidate, value: "[[people/alice.md|Alex]]", label: "Alex" },
          {
            ref: { notePath: "people/alex.md", kind: "NOTE" },
            value: "[[people/alex.md|Alex]]",
            label: "Alex",
            path: "people/alex.md",
          },
        ]),
      ),
      onStageOps,
    });

    fireEvent.click(inSheet().getByRole("button", { name: "Edit Assigned To" }));
    fireEvent.change(inSheet().getByLabelText("Edit Assigned To"), {
      target: { value: "[[people/alex.md|Alex]]" },
    });

    expect(onStageOps).toHaveBeenCalledWith([
      {
        id: "field:meetings%2Fplanning.md%23%5EAI-1:AI-1:assignedTo",
        kind: "setLinkField",
        path: "meetings/planning.md#^AI-1",
        nodeId: "AI-1",
        structuralFingerprint: "fp-1",
        field: "assignedTo",
        values: ["[[people/alex.md|Alex]]"],
        fieldValue: { kind: "list", items: ["[[people/alex.md|Alex]]"] },
        expected: { field: { kind: "list", items: ["people/alice.md"] } },
      },
    ]);
  });
});
