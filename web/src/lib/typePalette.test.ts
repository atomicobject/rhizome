import { expect, it } from "vitest";

import { typeColor } from "./typePalette";

const type = (name: string, count: number, role: "note" | "embedded" = "note") => ({
  name,
  label: name,
  count,
  role,
});

it("gives twelve types of note twelve colors, whatever is written inside them", () => {
  const notes = Array.from({ length: 12 }, (_, index) => type(`Note${index}`, 1));
  const inside = [type("Action", 90, "embedded"), type("Story", 500, "embedded")];
  const summary = { types: [type("Absent", 0), ...inside, ...notes], interfaces: [] };

  expect(new Set(notes.map(({ name }) => typeColor(summary, name))).size).toBe(12);

  // Neither items inside notes nor empty types move a note type's color.
  expect(typeColor(summary, "Note0")).toBe(typeColor({ types: notes, interfaces: [] }, "Note0"));
});
