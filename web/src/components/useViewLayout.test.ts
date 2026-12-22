// @vitest-environment node

import { describe, expect, it } from "vitest";

import type { ViewTableRow } from "../api/types";
import { repeatedColumnFields } from "./useViewLayout";

const columns = ["title", "resolvedType", "status", "owner"].map((field) => ({
  field,
  label: field,
}));

function row(index: number, owner: string): ViewTableRow {
  return {
    ref: { notePath: `n${index}.md`, kind: "NOTE" },
    path: `n${index}.md`,
    title: `Note ${index}`,
    resolvedType: "EffortNote",
    fields: { status: "active", owner },
  };
}

function execution(rows: ViewTableRow[], kinds: number[], total = rows.length) {
  return {
    rows,
    stats: {
      total,
      issueCount: 0,
      staleCount: 0,
      kinds: kinds.map((count, index) => ({ value: `T${index}`, count })),
    },
  };
}

describe("repeatedColumnFields", () => {
  const rows = Array.from({ length: 20 }, (_, index) => row(index, index < 19 ? "Ann" : "Bo"));

  it("hides a column one value fills on more than 90% of rows, never the title or lifecycle", () => {
    expect(repeatedColumnFields(columns, execution(rows, [19, 1]), "status")).toEqual([
      "resolvedType",
      "owner",
    ]);
  });

  it("keeps columns with real variety, small sets, and rows not yet loaded", () => {
    expect(repeatedColumnFields(columns, execution(rows, [12, 8]), "status")).toEqual(["owner"]);
    expect(repeatedColumnFields(columns, execution(rows.slice(0, 5), [5]), "status")).toEqual([]);
    expect(repeatedColumnFields(columns, execution(rows, [10, 10], 40), "status")).toEqual([]);
  });

  it("counts a record once when list grouping repeats it", () => {
    // Ten records, half Ann and half Bo, each listed under two tag groups.
    const ten = Array.from({ length: 10 }, (_, index) => row(index, index < 5 ? "Ann" : "Bo"));

    expect(
      repeatedColumnFields(columns, execution([...ten, ...ten], [5, 5], 10), "status"),
    ).toEqual([]);
  });

  it("keeps a sparse column whose blanks fill most rows", () => {
    const sparse = Array.from({ length: 20 }, (_, index) => row(index, index < 2 ? "Ann" : ""));

    expect(repeatedColumnFields(columns, execution(sparse, [12, 8]), "status")).toEqual([]);
  });

  it("hides a link column fewer than one record in ten fills, by the server's own count", () => {
    const linked = (filled: number) => ({
      ...execution(rows.slice(0, 5), [50, 50], 100),
      // oxlint-disable-next-line anti-slop/no-shape-in-symbol-names -- TypeProfile.shape is the generated API contract field.
      profile: { shape: "workflow" as const, relationFields: ["owner"] },
      stats: {
        total: 100,
        issueCount: 0,
        staleCount: 0,
        fields: [{ field: "owner", filled }],
      },
    });

    expect(repeatedColumnFields(columns, linked(3), "status")).toEqual(["owner"]);
    expect(repeatedColumnFields(columns, linked(30), "status")).toEqual([]);
  });
});
