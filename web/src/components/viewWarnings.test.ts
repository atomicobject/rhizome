import { expect, it } from "vitest";

import { warningsInWords } from "./viewWarnings";

it("says what an internal error means and keeps its text as the detail", () => {
  const message = "ambiguous source span identity: structural fingerprint abc matched 2 nodes";

  expect(
    warningsInWords([
      { code: "view_relation_hydration_failed", message },
      { code: "view_relation_hydration_failed", message: "a second cause" },
    ]),
  ).toEqual([
    {
      text: "Some linked records could not be read, so a title or a status may be missing.",
      details: [message, "a second cause"],
    },
  ]);
});

it("leaves out a note about how the read ran, and keeps a message it does not know", () => {
  expect(
    warningsInWords([
      { code: "interface_partial_field_residual", message: "indexed for 2 of 5 implementors" },
      { code: "unknown_filter_preset", message: 'filter preset "mine" was not found' },
    ]),
  ).toEqual([{ text: 'filter preset "mine" was not found', details: [] }]);
});
