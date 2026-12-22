import { describe, expect, it } from "vitest";

import type { ViewTableRow } from "../api/types";
import {
  collectionEntries,
  openGroups,
  recordCount,
  recordId,
  titleWithoutId,
} from "./collectionRows";
import type { ConfiguredTableGroup } from "./ConfiguredViewTableModel";

const row = (notePath: string, fragment?: string): ViewTableRow => ({
  ref: { kind: fragment ? "EMBEDDED" : "NOTE", notePath, fragment },
  path: notePath,
  title: notePath,
});

const group = (
  key: string,
  rowStart: number,
  rowEnd: number,
  collapsedByDefault = false,
): ConfiguredTableGroup => ({
  field: "status",
  key,
  label: key,
  value: key,
  count: rowEnd - rowStart,
  depth: 0,
  rowStart,
  rowEnd,
  collapsedByDefault,
  children: [],
});

describe("collectionEntries", () => {
  it("names a record by its note and place, and each further copy of it apart", () => {
    const shared = row("a.md");

    const entries = collectionEntries([
      { id: "one", rows: [shared, row("b.md", "^US1")] },
      { id: "two", rows: [shared] },
    ]);

    expect(entries.map(({ id, groupId }) => [id, groupId])).toEqual([
      ["a.md", "one"],
      ["b.md#^US1", "one"],
      ["a.md~2", "two"],
    ]);
    expect(recordCount(entries.map((entry) => entry.row))).toBe(2);
  });

  it("keeps a record's name when its content hash changes", () => {
    const before = row("a.md", "item-10");
    const after = { ...before, ref: { ...before.ref, structuralFingerprint: "new" } };

    expect(recordId(after)).toBe(recordId(before));
  });
});

describe("openGroups", () => {
  const rows = Array.from({ length: 120 }, (_, index) => row(`${index}.md`));

  const groups = [
    group("active", 0, 3),
    group("complete", 3, 115, true),
    group("archived", 115, 120, true),
  ];

  it("opens the next closed group when the open ones leave the window part empty", () => {
    expect([...openGroups(groups, rows, 800)]).toEqual(["active", "complete"]);
  });

  it("leaves closed groups closed when the open rows fill the window, or it is not measured", () => {
    expect([...openGroups(groups, rows, 200)]).toEqual(["active"]);
    expect([...openGroups(groups, rows, 0)]).toEqual(["active"]);
  });

  it("opens the group that holds the record a link names", () => {
    expect([...openGroups(groups, rows, 200, { record: "117.md" })]).toEqual([
      "active",
      "archived",
    ]);
  });
});

describe("titleWithoutId", () => {
  it.each([
    ["US2 - Open a note", "US2", "Open a note"],
    ["US2 - Open a note", "SPEC-0118-US2", "Open a note"],
    ["D1: Keep one list", "D1", "Keep one list"],
    ["US20 - Another", "US2", "US20 - Another"],
    ["Use the shared list", "US", "Use the shared list"],
    ["Open a note", "", "Open a note"],
    ["US2", "US2", "US2"],
  ])("%s with id %s reads %s", (title, id, expected) => {
    expect(titleWithoutId(title, id)).toBe(expected);
  });
});
