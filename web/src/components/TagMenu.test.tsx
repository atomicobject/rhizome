import { render, screen } from "@testing-library/react";
import { expect, it } from "vitest";

import type { ViewTableRow } from "../api/types";
import { firstRow } from "./ConfiguredView.testFixtures";
import { typeExecution } from "./ConfiguredView.typeFixtures";
import { TagMenu } from "./TagMenu";
import { lifecycleTag } from "./viewProfile";

function renderTag(row: ViewTableRow) {
  const { profile, capabilities = [] } = typeExecution();
  const tag = lifecycleTag(row, profile, capabilities);

  if (!tag) throw new Error("fixture has no status");
  render(<TagMenu row={row} tag={tag} onStageOps={async () => {}} />);
}

it("edits a card's status in place", () => {
  renderTag(firstRow);
  expect(screen.getByRole("button", { name: "Edit Status" })).toBeVisible();
});

it("offers no tag editor on an owned or read-only row", () => {
  renderTag({ ...firstRow, readOnlyReason: "Managed by AO KB." });
  expect(screen.queryByRole("button", { name: "Edit Status" })).toBeNull();
  expect(screen.getByText("Active")).toBeVisible();
});
