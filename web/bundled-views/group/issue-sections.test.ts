// @vitest-environment node

import { describe, expect, it } from "vitest";

import { foldedCounts, issueLead, issueSections, recentGroups } from "./issue-sections.ts";
import { findingText, issueKind } from "./issue-text.ts";
import type { IssueGroup, RecentNote } from "./workspace-activity.ts";

const group = (
  code: string,
  variant: string | null,
  issueCount: number,
  otherVariants = 0,
): IssueGroup => ({
  key: `${code}:${variant ?? ""}:${otherVariants}`,
  check: code.startsWith("broken") ? "links" : "types",
  code,
  variant,
  label: variant ?? code,
  issueCount,
  affectedFileCount: issueCount,
  otherVariants,
});

const names = (groups: readonly IssueGroup[]) => groups.map((entry) => entry.label);

describe("issueSections", () => {
  // One type name behind most findings, then a long tail.
  const groups = [
    group("unknown_declared_type", "field-log", 25),
    group("unknown_declared_type", "sketch-notes", 2),
    ...["a", "b", "c", "d", "e"].map((name) => group("unknown_declared_type", name, 1)),
    group("broken_note_link", "Plan", 3),
    ...["p", "q"].map((name) => group("broken_note_link", name, 2)),
  ];

  it("orders codes by findings and names variants while each holds more than the next", () => {
    const [types, links] = issueSections(groups);

    expect([types.code, types.issueCount, links.code, links.issueCount]).toEqual([
      "unknown_declared_type",
      32,
      "broken_note_link",
      7,
    ]);
    expect(names(types.leaders)).toEqual(["field-log", "sketch-notes"]);
    expect(names(types.folded)).toEqual(["a", "b", "c", "d", "e"]);
    expect(foldedCounts(types)).toEqual({ issues: 5, variants: 5, singles: true, perName: 1 });
    // Two or fewer left over stay rows of their own.
    expect(names(links.leaders)).toEqual(["Plan", "p", "q"]);
    expect(links.folded).toEqual([]);
  });

  it("caps the named variants and always folds a roll-up row", () => {
    const [section] = issueSections([
      ...[9, 8, 7, 6, 5].map((count, index) => group("broken_note_link", `t${index}`, count)),
      group("broken_note_link", null, 30, 26),
      group("broken_note_link", null, 4),
    ]);

    expect(names(section.leaders)).toEqual(["t0", "t1", "t2"]);
    expect(names(section.folded)).toEqual(["t3", "t4", "broken_note_link"]);
    expect(section.rest?.issueCount).toBe(4);
    // The roll-up's 30 findings over 26 names leave at most 5 on one, under t3's 6.
    expect(foldedCounts(section)).toEqual({ issues: 41, variants: 28, singles: false, perName: 6 });
  });

  it("never reads a roll-up's combined count as one name's", () => {
    const [section] = issueSections([
      ...Array.from({ length: 24 }, (_, index) => group("unknown_declared_type", `n${index}`, 1)),
      group("unknown_declared_type", null, 4, 4),
    ]);

    expect(foldedCounts(section)).toEqual({ issues: 28, variants: 28, singles: true, perName: 1 });
  });

  it("names the case worth reviewing first only when it holds a large share", () => {
    const sections = issueSections(groups);
    const lead = issueLead(sections, 39);

    expect([lead.share, lead.noun, lead.focus?.label]).toEqual([
      "Most of the findings",
      "type",
      "field-log",
    ]);
    expect(lead.advice).toBe("Check how one file is classified before changing all 25 files.");

    const even = issueSections([
      group("broken_note_link", "x", 1),
      group("broken_note_link", "y", 1),
      group("unknown_declared_type", "z", 1),
    ]);

    const spread = issueLead(even, 3);

    expect(spread.focus).toBeNull();
    expect(spread.summary).toBe("2 checks found issues: 2 broken note links and 1 unknown type.");
  });
});

describe("recentGroups", () => {
  const note = (title: string, type: string | null, minutes: number): RecentNote => ({
    ref: { notePath: `${title}.md`, kind: "NOTE" },
    path: `${title}.md`,
    title,
    type,
    updatedAt: 1_000_000 - minutes * 60_000,
    folder: "",
  });

  it("groups a type with three or more notes and folds the rest into one row, newest first", () => {
    const rows = recentGroups([
      note("t1", "Visit", 1),
      note("m1", "Meeting", 2),
      note("t2", "Visit", 3),
      note("u1", null, 4),
      note("t3", "Visit", 5),
    ]);

    expect(rows?.map((row) => [row.type, row.notes.map((entry) => entry.title)])).toEqual([
      ["Visit", ["t1", "t2", "t3"]],
      [null, ["m1", "u1"]],
    ]);
  });

  it("lists notes one by one when no type has three", () => {
    expect(recentGroups([note("a", "Meeting", 1), note("b", null, 2)])).toBeNull();
  });
});

describe("issue text", () => {
  it("explains a known code and falls back to the check for an unknown one", () => {
    expect(issueKind("links", "broken_note_link").advice(3)).toBe(
      "Check whether the target moved before fixing all 3 links.",
    );
    expect(issueKind("types", "type_ambiguous").title).toBe("Type ambiguous");
  });

  it("names a missing required field with its article", () => {
    const missing = {
      key: "1",
      check: "schema",
      code: "missing_required_field",
      field: "severity",
      message: "",
    };

    expect(findingText(missing, "Bug")).toEqual({
      title: "Severity is missing",
      detail: "The schema requires a severity on every bug.",
    });
    expect(findingText({ ...missing, field: "owner" }, "Area").detail).toBe(
      "The schema requires an owner on every area.",
    );
    // A nested path names a field of the embedded entries, not of the record.
    expect(findingText({ ...missing, field: "tasks.tasks.cost" }, "Audit report")).toEqual({
      title: "Cost is missing",
      detail: "The schema requires a cost on each entry in tasks.",
    });
  });
});
