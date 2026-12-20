// @vitest-environment node

import { describe, expect, it } from "vitest";
import { diagnosticTarget, rowTarget } from "./nativeCitation";

describe("data attached to reading selections", () => {
  it("addresses the selected record and its resolved relationships independently of the row title", () => {
    const ref = { kind: "EMBEDDED", notePath: "pilot.md", fragment: "^review", nodeId: "review-1" };
    const owner = { kind: "NOTE", notePath: "people/Jo.md" };

    const pick = rowTarget({
      ref,
      title: "Review date",
      fields: { due: "Friday" },
      relationValues: {
        owner: [{ value: "Jo", ref: owner }],
        reviewer: [{ value: "Unresolved" }],
      },
    });

    expect(pick.inspection.primary).toEqual(ref);
    expect(pick.inspection.related).toEqual([{ role: "owner", ref: owner }]);
    expect(pick.inspection.coverage).toBe("partial");
    expect(pick.inspection.values.due).toBe("Friday");
    expect(pick.inspection.lookups[0].arguments.variables.ref).toBe("pilot.md#^review");
  });

  it("keeps a displayed relation count and provides a lookup for the members it could not capture", () => {
    const capability = {
      key: "workItems",
      sourceKind: "computed",
      semanticRole: "count",
      sortable: true,
      groupable: false,
    };

    const row = {
      ref: { kind: "NOTE", typeName: "TvProject", notePath: "harbor.md" },
      fields: { workItems: 6 },
    };

    const pick = rowTarget(row, [capability]);
    expect(pick.inspection.coverage).toBe("partial");
    expect(pick.inspection.values.workItems).toBe(6);
    expect(pick.inspection.lookups[1].arguments.query).toContain("workItems(first: 25)");
    expect(pick.inspection.lookups[1].arguments.variables.ref).toBe("harbor.md");
    expect(rowTarget({ ...row, fields: { workItems: 0 } }, [capability]).inspection.coverage).toBe(
      "complete",
    );
  });

  it("keeps a diagnostic's location and reports an oversized omitted field", () => {
    const pick = diagnosticTarget(
      {
        issueKey: "missing-target-1",
        check: "broken_links",
        code: "missing",
        primaryPath: "notes/Readout.md",
        affectedNotePaths: ["notes/Readout.md", "notes/Decisions.md"],
        location: { unit: "line", start: 7, end: 7 },
        evidence: { large: "a".repeat(3000) },
      },
      "Missing target",
    );

    expect(pick.inspection.subject).toBe("diagnostic");
    expect(pick.inspection.lookups[0].arguments.variables).toEqual({
      check: "broken_links",
      kind: "note",
      key: "notes/Readout.md",
    });
    expect(pick.inspection.lookups[0].arguments.query).toContain("issueKey");
    expect(pick.inspection.values.location).toEqual({ unit: "line", start: 7, end: 7 });
    expect(pick.inspection.omitted).toEqual(["evidence"]);
    expect(pick.inspection.primary?.notePath).toBe("notes/Readout.md");
    expect(pick.inspection.related).toEqual([
      { role: "affected note", ref: { kind: "NOTE", notePath: "notes/Decisions.md" } },
    ]);
  });
});
