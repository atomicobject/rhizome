// @vitest-environment node

import { afterEach, describe, expect, it } from "vitest";

import { appQueryClient } from "../api/queryClient";
import { queryKeys } from "../api/queryKeys";
import { typeAccentColor } from "./typeAccent";

function setSummary(types: { name: string; count: number }[], interfaces: string[] = []) {
  appQueryClient.setQueryData(queryKeys.ontology.summary(), {
    types,
    interfaces: interfaces.map((name) => ({ name, implementors: [] })),
  });
}

describe("typeAccent", () => {
  afterEach(() => appQueryClient.removeQueries({ queryKey: queryKeys.ontology.summary() }));

  it("gives twelve types twelve different hues and never the neutral", () => {
    const names = Array.from({ length: 12 }, (_, i) => `Type${String(i).padStart(2, "0")}`);
    setSummary(names.map((name) => ({ name, count: 1 })));
    const colors = names.map(typeAccentColor);

    expect(new Set(colors).size).toBe(12);
    expect(colors).not.toContain("var(--type-8)");
  });

  it("puts types with records first and keeps the thirteenth off the first type's hue", () => {
    const names = Array.from({ length: 13 }, (_, i) => `T${String(i).padStart(2, "0")}`);
    setSummary([{ name: "AAEmpty", count: 0 }, ...names.map((name) => ({ name, count: 3 }))]);

    expect(typeAccentColor("T00")).not.toBe(typeAccentColor("T12"));
    expect(typeAccentColor("T01")).not.toBe(typeAccentColor("T00"));
  });

  it("shares an interface colour with its most represented implementor", () => {
    appQueryClient.setQueryData(queryKeys.ontology.summary(), {
      types: [
        { name: "EffortNote", count: 20 },
        { name: "EffortWorkspace", count: 2 },
      ],
      interfaces: [{ name: "Effort", implementors: ["EffortWorkspace", "EffortNote"] }],
    });
    expect(typeAccentColor("Effort")).toBe(typeAccentColor("EffortNote"));
  });

  it("uses vivid colours for interfaces and falls back to a hash for unknown names", () => {
    setSummary([{ name: "Spec", count: 2 }], ["SpecLike"]);

    expect(typeAccentColor("SpecLike")).not.toBe("var(--type-8)");
    expect(typeAccentColor("Unlisted")).toMatch(/^var\(--type-(?:[1-79]|1[0-3])\)$/);
  });
});
