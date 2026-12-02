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

    expect(pick.inspection.values.location).toEqual({ unit: "line", start: 7, end: 7 });
    expect(pick.inspection.omitted).toEqual(["evidence"]);
    expect(pick.inspection.primary?.notePath).toBe("notes/Readout.md");
    expect(pick.inspection.related).toEqual([
      { role: "affected note", ref: { kind: "NOTE", notePath: "notes/Decisions.md" } },
    ]);
  });
});
