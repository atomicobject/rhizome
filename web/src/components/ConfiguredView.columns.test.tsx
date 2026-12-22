import { fireEvent, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { ViewExecuteResponse, ViewFieldCapability, ViewTableRow } from "../api/types";
import { withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import {
  execution,
  firstRow,
  holdRecordRead,
  inSheet,
  renderView,
  rowOf,
  rowTitle,
  rowTitles,
} from "./ConfiguredView.testFixtures";
import { STATUS, typeExecution, typeView } from "./ConfiguredView.typeFixtures";
import { holdsProse } from "./ConfiguredViewColumnPolicy";
import { cellWords } from "./ConfiguredViewTableModel";

const http = withFakeFetch();

beforeEach(() => {
  holdRecordRead(http);
});

const capability = (
  over: Pick<ViewFieldCapability, "key"> & Partial<ViewFieldCapability>,
): ViewFieldCapability => ({
  label: over.key,
  valueKind: "text",
  sortable: true,
  groupable: true,
  ...over,
});

const textEdit = (field: string) => ({ kind: "text", operation: "set", field });

const record = (index: number, fields: Record<string, string>): ViewTableRow => ({
  ...firstRow,
  ref: { notePath: `docs/${index}.md`, kind: "NOTE" },
  path: `docs/${index}.md`,
  title: `Record ${index}`,
  fields,
});

function statusStats(filled: number): ViewExecuteResponse {
  const base = typeExecution({ groups: [] });

  return {
    ...base,
    stats: { ...base.stats!, total: 59, fields: [{ field: STATUS, filled }] },
  };
}

function focused() {
  const element = document.activeElement;

  if (!(element instanceof HTMLElement)) throw new Error("Nothing has focus");

  return element;
}

describe("a table's columns", () => {
  it("says how few records have a status, once most have none", () => {
    const { rerender } = render(typeView({ execution: statusStats(3) }));
    const head = () => screen.getAllByRole("columnheader")[0];

    expect(head()).toHaveTextContent("Status recorded on 3 of 59");
    rerender(typeView({ execution: statusStats(0) }));
    expect(head()).toHaveTextContent("No status recorded");
    rerender(typeView({ execution: statusStats(40) }));
    expect(head()).not.toHaveTextContent("recorded");
  });

  it("lets a title run over the blanks of a sparse column, but keeps a cell to fill in a full one", () => {
    const owner = capability({ key: "owner", label: "Owner", edit: textEdit("owner") });
    const team = capability({ key: "team", label: "Team", edit: textEdit("team") });

    renderView({
      execution: {
        ...execution([
          record(1, { owner: "Ann", team: "Core" }),
          record(2, { team: "Core" }),
          record(3, {}),
          record(4, { team: "Web" }),
        ]),
        groups: [],
        columns: [{ field: "title" }, { field: "owner" }, { field: "team" }],
        capabilities: [capability({ key: "title", label: "Title" }), owner, team],
      },
      onStageOps: vi.fn(),
    });

    const cell = (title: string, field: string) =>
      rowOf(title).querySelector(`[data-field="${field}"]`);

    expect(cell("Record 1", "owner")).toHaveTextContent("Ann");
    expect(cell("Record 3", "owner")).toBeNull();
    expect(cell("Record 3", "team")).not.toBeNull();
  });

  it("gives titles two lines where many of them are sentences", () => {
    const named = (titles: string[]) => titles.map((title, at) => ({ ...record(at, {}), title }));
    const sentence = "The export keeps every heading, link and table of the note it came from";

    const { container, rerender } = render(
      typeView({ execution: typeExecution({ groups: [] }, named([sentence, "Exports"])) }),
    );

    const wrapped = () => container.querySelectorAll(".rz-row-main[data-wrap]").length;

    expect(wrapped()).toBe(2);
    // One long name among short ones is cut, so the list keeps its rhythm.
    rerender(
      typeView({
        execution: typeExecution({ groups: [] }, named([sentence, "A", "B", "C", "D"])),
      }),
    );
    expect(wrapped()).toBe(0);
  });

  it("draws no band around records that all have the group's field blank", () => {
    const group = { field: STATUS, key: "none", value: "", label: "No status", depth: 0 };
    const rows = [record(1, {}), record(2, {})];

    renderView({
      execution: typeExecution(
        { groups: [{ ...group, count: 2, rowStart: 0, rowEnd: 2, collapsedByDefault: true }] },
        rows,
      ),
    });

    expect(inSheet().queryByText("No status")).toBeNull();
    expect(rowTitles()).toEqual(["Record 1", "Record 2"]);
  });

  it("moves up and down a column from one of its cells, and the open record follows", () => {
    renderView({
      execution: {
        ...execution([record(1, { team: "Core" }), record(2, { team: "Web" })]),
        columns: [{ field: "title" }, { field: "team" }],
        capabilities: [
          capability({ key: "title", label: "Title" }),
          capability({ key: "team", label: "Team", edit: textEdit("team") }),
        ],
      },
      onStageOps: vi.fn(),
    });

    fireEvent.keyDown(rowTitle("Record 1"), { key: "ArrowRight" });
    fireEvent.keyDown(focused(), { key: "ArrowDown" });
    expect(rowOf("Record 2")).toContainElement(focused());
    expect(focused()).not.toBe(rowTitle("Record 2"));
    expect(rowTitle("Record 2")).toHaveAttribute("aria-current", "true");

    // The last row keeps focus rather than letting it leave the column.
    fireEvent.keyDown(focused(), { key: "ArrowDown" });
    expect(rowOf("Record 2")).toContainElement(focused());
    fireEvent.keyDown(focused(), { key: "ArrowUp" });
    expect(rowTitle("Record 1")).toHaveAttribute("aria-current", "true");
  });
});

describe("cellWords", () => {
  const words = (value: string, over: Partial<ViewFieldCapability>) =>
    cellWords(record(1, { field: value }), "field", capability({ key: "field", ...over }));

  it("reads each value as the list shows it", () => {
    expect(words("2026-04-12", { valueKind: "date" })).toEqual(["Apr 12, 2026"]);
    expect(words("someday", { valueKind: "date" })).toEqual(["someday"]);
    expect(words("true", { valueKind: "boolean" })).toEqual(["Yes"]);
    expect(words("", {})).toEqual([]);
    expect(
      words("in_review", {
        valueKind: "enum",
        enumValues: [{ value: "in_review", label: "With reviewers" }],
      }),
    ).toEqual(["With reviewers"]);
    expect(words("[[people/ann|Ann]]", { valueKind: "relation" })).toEqual(["Ann"]);
  });

  it("names the source note by its title, or by its file where that was not read", () => {
    const row = { ...record(1, {}), ref: { notePath: "docs/api-plan.md", kind: "EMBEDDED" } };

    expect(cellWords(row, "notePath", undefined)).toEqual(["Api plan"]);
    expect(cellWords({ ...row, noteTitle: "API plan" }, "notePath", undefined)).toEqual([
      "API plan",
    ]);
  });
});

it("treats a column of long text as prose, and one of short text as a value", () => {
  expect(holdsProse("enum", [12, 9, 14])).toBe(false);
  expect(holdsProse("enum", [120, 90, 140])).toBe(true);
  expect(holdsProse("number", [120, 90, 140])).toBe(false);
});
