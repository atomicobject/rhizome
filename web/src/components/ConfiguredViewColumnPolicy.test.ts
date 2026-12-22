// @vitest-environment node

import { describe, expect, it } from "vitest";

import {
  allocateColumns,
  type ColumnKind,
  columnKind,
  contentWidth,
  type PolicyColumn,
} from "./ConfiguredViewColumnPolicy";

// The Effort notes table: Title, ID, Status, Governing spec, Created.
const effortColumns: PolicyColumn[] = [
  { field: "title", kind: "title", width: 0 },
  { field: "id", kind: "id", width: 176 },
  { field: "status", kind: "enum", width: 96 },
  { field: "governingSpec", kind: "relation", width: 220 },
  { field: "createdAt", kind: "date", width: 92 },
];

// List widths beside the open record, for each window width.
const AT_1440 = 720;

const AT_1920 = 1100;

describe("allocateColumns", () => {
  it("keeps every column when they fit, and when the list is not measured", () => {
    for (const width of [AT_1920, Number.POSITIVE_INFINITY]) {
      const allocation = allocateColumns(effortColumns, width);

      expect(allocation.shown).toEqual(effortColumns.map((column) => column.field));
      expect(allocation.moved).toEqual([]);
    }
  });

  it("moves relations first, then IDs, then dates", () => {
    expect(allocateColumns(effortColumns, 800).moved).toEqual(["governingSpec"]);
    expect(allocateColumns(effortColumns, 640).moved).toEqual(["id", "governingSpec"]);
    expect(allocateColumns(effortColumns, AT_1440).moved).toEqual(["governingSpec"]);
  });

  it("moves the rightmost column of a kind first", () => {
    const columns: PolicyColumn[] = [
      { field: "title", kind: "title", width: 0 },
      { field: "owner", kind: "relation", width: 220 },
      { field: "spec", kind: "relation", width: 220 },
    ];

    expect(allocateColumns(columns, 640).moved).toEqual(["spec"]);
  });

  it("then moves the last columns, and never the title", () => {
    const wide: PolicyColumn[] = [
      { field: "title", kind: "title", width: 0 },
      { field: "assignee", kind: "person", width: 200 },
      { field: "status", kind: "enum", width: 200 },
      { field: "kind", kind: "enum", width: 200 },
    ];

    expect(allocateColumns(wide, 640).shown).toEqual(["title", "assignee"]);
  });

  it("keeps one line under a phone's title, and the last column beside it", () => {
    expect(allocateColumns(effortColumns, 390)).toEqual({
      shown: ["title", "status", "createdAt"],
      moved: ["id", "governingSpec"],
    });
  });

  it("keeps a deadline on a phone, whatever comes after it", () => {
    const column = (field: string, kind: PolicyColumn["kind"]) => ({ field, kind, width: 90 });

    const items = [
      column("title", "title"),
      column("due", "deadline"),
      column("assignee", "person"),
      column("changed", "age"),
      column("note", "relation"),
    ];

    expect(allocateColumns(items, 390).shown).toEqual(["title", "assignee", "due"]);
  });

  it("counts the width a reader dragged a column to", () => {
    const dragged = effortColumns.map((column) =>
      column.field === "status" ? { ...column, width: 400 } : column,
    );

    expect(allocateColumns(dragged, 1100).moved).toEqual(["governingSpec"]);
    expect(allocateColumns(effortColumns, 960).moved).toEqual([]);
  });
});

describe("contentWidth", () => {
  it.each<Exclude<ColumnKind, "title">>([
    "number",
    "id",
    "enum",
    "date",
    "deadline",
    "age",
    "flag",
    "boolean",
    "relation",
    "person",
  ])("never cuts the heading of a %s column", (kind) => {
    for (const heading of ["Evidence", "Acceptance criteria", "Last verified by the author"])
      // Inter's widest common letters average under 7px at 13px.
      expect(contentWidth(kind, heading, [1, 2, 1])).toBeGreaterThanOrEqual(heading.length * 7);
  });

  it("fits what the column holds, and lets one long value be cut", () => {
    const short = contentWidth("enum", "Status", Array(20).fill(8));

    expect(short).toBe(8 * 7 + 21);
    expect(contentWidth("enum", "Status", [...Array(20).fill(8), 40])).toBe(short);
    // In a short list each value counts, so "Where to find" shows whole beside four short ones.
    expect(contentWidth("enum", "Kind", [4, 4, 4, 4, 13])).toBeGreaterThanOrEqual(13 * 7);
    expect(contentWidth("relation", "Spec", Array(20).fill(90))).toBe(240);
    expect(contentWidth("number", "No", [])).toBe(40);
  });
});

describe("columnKind", () => {
  it.each([
    ["configured-view__cell configured-view__cell--numeric", "number"],
    ["configured-view__cell configured-view__cell--identifier configured-view__cell--id", "id"],
    ["configured-view__cell configured-view__cell--date configured-view__cell--age", "age"],
    [
      "configured-view__cell configured-view__cell--date configured-view__cell--deadline",
      "deadline",
    ],
    ["configured-view__cell configured-view__cell--date", "date"],
    [
      "configured-view__cell configured-view__cell--relation configured-view__cell--person",
      "person",
    ],
    ["configured-view__cell configured-view__cell--relation", "relation"],
    ["configured-view__cell configured-view__cell--source", "relation"],
    ["configured-view__cell configured-view__cell--enum", "enum"],
    ["configured-view__cell", "enum"],
  ])("reads %s", (className, kind) => {
    expect(columnKind(className, false)).toBe(kind);
    expect(columnKind(className, true)).toBe("title");
  });
});
