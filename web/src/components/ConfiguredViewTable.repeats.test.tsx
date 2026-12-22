import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { ConfiguredViewTable } from "./ConfiguredViewTable";
import { execution, firstRow, inSheet, rendererProps, sheet } from "./ConfiguredView.testFixtures";

function table(
  sorted: boolean,
  {
    totalCount = 5,
    status = "active",
    groupField = "done",
    secondDue = "2000-01-01",
    fourthDue = "",
    fifthDue = "",
  } = {},
) {
  const dues = ["2000-01-01", secondDue, "", fourthDue, fifthDue];

  const rows = ["a", "b", "c", "d", "e"].map((id, index) => ({
    ...firstRow,
    ref: { notePath: `${id}.md`, kind: "NOTE" },
    path: `${id}.md`,
    title: id,
    fields: {
      due: dues[index],
      done: false,
      status: index === 0 ? status : "active",
    },
  }));

  const result = {
    ...execution(rows),
    columns: [
      { field: "title", label: "Title" },
      { field: "due", label: "Due" },
      { field: "tags", label: "Tags" },
    ],
    capabilities: [
      { key: "due", valueKind: "date", sortable: true, groupable: false, filterOps: [] },
      {
        key: "tags",
        valueKind: "enum",
        sortable: false,
        groupable: true,
        filterOps: [],
        edit: { kind: "enum", operation: "setField", field: "tags", list: true },
      },
      {
        key: "status",
        valueKind: "enum",
        sortable: true,
        groupable: true,
        filterOps: [],
        enumValues: [
          { value: "active", stage: "active" as const },
          { value: "complete", stage: "done" as const },
        ],
      },
    ],
    groups: [
      {
        field: groupField,
        key: "open",
        value: "false",
        label: "Open",
        count: totalCount,
        depth: 0,
        rowStart: 0,
        rowEnd: 5,
      },
    ],
  };

  return (
    <ConfiguredViewTable
      {...rendererProps({
        execution: result,
        state: { sort: sorted ? [{ field: "due", direction: "asc" }] : [] },
      })}
    />
  );
}

const flags = () => [...sheet().querySelectorAll<HTMLElement>(".rz-flag[data-tone=risk]")];

const repeats = () => [...sheet().querySelectorAll<HTMLElement>("[data-field=due].is-repeat")];

describe("sorted table repetitions", () => {
  it("dims a repeated sorted value and still says each one is overdue", () => {
    render(table(true, { fourthDue: "2099-01-01", fifthDue: "2099-02-01" }));

    expect(repeats()).toHaveLength(1);
    expect(repeats()[0]).toHaveTextContent("Jan 1, 2000, Overdue");
    expect(screen.getByRole("button", { name: "Open 5" })).toBeVisible();
    expect(screen.getByText("2 overdue")).toBeVisible();
    expect(flags()).toHaveLength(2);
    expect(flags()[0].closest(".is-repeat")).toBeNull();
    expect(flags()[1].closest(".is-repeat")).toBe(repeats()[0]);
  });

  it("keeps different dates at normal emphasis, each one overdue", () => {
    render(
      table(true, { secondDue: "2000-01-02", fourthDue: "2099-01-01", fifthDue: "2099-02-01" }),
    );
    expect(flags()).toHaveLength(2);
    expect(repeats()).toHaveLength(0);
  });

  it("colours none when most dates have passed, and counts them in the column's head", () => {
    render(table(true, { secondDue: "2000-01-02" }));

    expect(flags()).toHaveLength(0);
    expect(screen.getByRole("columnheader", { name: "Due" })).toHaveTextContent("Due2 past");
    expect(screen.getByRole("button", { name: "Open 5" })).toBeVisible();
    expect(screen.getByText("2 overdue")).toBeVisible();
  });

  it("leaves the overdue count off a group whose rows are not all loaded", () => {
    render(table(true, { totalCount: 40 }));
    expect(screen.getByRole("button", { name: "Open 40" })).toBeVisible();
    expect(screen.queryByText(/overdue$/)).toBeNull();
  });

  it("does not mark a past due date overdue once the record's lifecycle is done", () => {
    render(table(true, { status: "complete", fourthDue: "2099-01-01", fifthDue: "2099-02-01" }));
    expect(screen.getByText("1 overdue")).toBeVisible();
    expect(flags()).toHaveLength(1);
  });

  it("keeps a grouped date column, since a month group holds different days", () => {
    render(table(true, { groupField: "due" }));
    expect(screen.getByRole("columnheader", { name: /Due/ })).toBeVisible();
  });

  it("keeps a grouped list column, since a row holds members beyond its group", () => {
    render(table(true, { groupField: "tags" }));
    expect(screen.getByRole("columnheader", { name: /Tags/ })).toBeVisible();
  });

  it("keeps equal values at normal emphasis when their column is not sorted", () => {
    render(table(false));
    expect(inSheet().getAllByText("Jan 1, 2000")).toHaveLength(2);
    expect(repeats()).toHaveLength(0);
  });
});
