// @vitest-environment node

import { describe, expect, it } from "vitest";

import type { JsonValue } from "./api.ts";
import { foldedCounts, issueLead, issueSections } from "./issue-sections.ts";
import {
  caseNotes,
  findingGroups,
  findingText,
  issueKind,
  parseFindings,
  type Finding,
} from "./issue-text.ts";
import type { IssueGroup } from "./workspace-activity.ts";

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

const found = (fields: Partial<Finding>): Finding => ({
  key: "1",
  check: "ontology",
  code: null,
  message: "",
  field: null,
  target: null,
  path: "work/a.md",
  line: null,
  nodes: [],
  ...fields,
});

const broken = (key: string, target: string, line: number, path = "work/a.md") =>
  found({ key, check: "broken_links", code: "broken_note_link", target, line, path });

describe("issue text", () => {
  it("explains a known code and falls back to the check for an unknown one", () => {
    expect(issueKind("links", "broken_note_link").advice(3)).toBe(
      "Check whether the target moved before fixing all 3 links.",
    );
    expect(issueKind("types", "type_ambiguous").title).toBe("Type ambiguous");
  });

  it("names a missing required field with its article", () => {
    const missing = found({ code: "missing_required_field", field: "severity" });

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

  it("reads a page of diagnostics as the server sends it", () => {
    const page: JsonValue = {
      diagnostics: [
        {
          issueKey: "issue:v1:a",
          check: "broken_links",
          code: "broken_note_link",
          message: "Missing note target [[plans/rollout]].",
          primaryPath: "work/a.md",
          target: "plans/rollout",
          location: { unit: "line", start: 89, end: 89 },
          affectedNodeIds: ["a"],
        },
        { issueKey: "issue:v1:b", check: "views" },
      ],
    };

    expect(parseFindings(page)).toEqual([
      found({
        key: "issue:v1:a",
        check: "broken_links",
        code: "broken_note_link",
        message: "Missing note target [[plans/rollout]].",
        target: "plans/rollout",
        line: 89,
        nodes: ["a"],
      }),
      found({ key: "issue:v1:b", check: "views", path: null }),
    ]);
    expect(parseFindings({})).toEqual([]);
  });

  it("says each kind of finding on a record once, with every place it was found", () => {
    const groups = findingGroups(
      [
        found({ code: "missing_required_field", field: "severity" }),
        broken("2", "plans/rollout", 12),
        broken("3", "plans/retro", 40),
      ],
      "Bug",
    );

    expect(groups).toEqual([
      {
        title: "Severity is missing",
        detail:
          "The schema requires a severity on every bug. Fill it in, or make the field optional in the schema.",
        places: [],
      },
      {
        title: "2 broken note links",
        detail:
          "A link points to a note Rhizome could not find. Check whether the target moved or needs a new note.",
        places: [
          { key: "2", text: "plans/rollout", line: 12 },
          { key: "3", text: "plans/retro", line: 40 },
        ],
      },
    ]);
    // One finding says where it is in its own sentence.
    expect(findingGroups([broken("2", "plans/rollout", 12)], "Bug")[0]).toMatchObject({
      title: "Broken note link",
      detail: expect.stringContaining("Line 12 links to “plans/rollout”, which does not exist."),
      places: [],
    });
    // A field missing from several entries keeps its name.
    expect(
      findingGroups(
        [1, 2].map((key) =>
          found({ key: `${key}`, code: "missing_required_field", field: "tasks.cost" }),
        ),
        "Audit",
      )[0].title,
    ).toBe("Cost is missing in 2 places");
  });

  it("lists each note behind a case once, with only what the case does not say", () => {
    const notes = caseNotes(
      [
        broken("1", "plans/rollout", 12),
        broken("2", "plans/rollout", 3, "work/b.md"),
        broken("3", "plans/rollout", 9, "work/b.md"),
      ],
      "plans/rollout",
    );

    expect(notes).toEqual([
      { path: "work/a.md", detail: null, line: 12, findings: 1 },
      { path: "work/b.md", detail: null, line: null, findings: 2 },
    ]);
    expect(
      caseNotes(
        [found({ code: "field_type_mismatch", message: "“paused” is not a status" })],
        null,
      ),
    ).toMatchObject([{ detail: "“paused” is not a status" }]);
    expect(caseNotes([found({ path: null })], null)).toEqual([]);
    // What every note repeats is the case, not something about one of them.
    expect(
      caseNotes(
        ["work/a.md", "work/b.md"].map((path) =>
          found({ path, code: "type_ambiguous", message: "matches Bug and Meeting" }),
        ),
        "matches",
      ).map(({ detail }) => detail),
    ).toEqual([null, null]);
  });
});
