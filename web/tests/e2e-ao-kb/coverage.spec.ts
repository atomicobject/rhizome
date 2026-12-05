import { expect, test } from "@playwright/test";

import { area, consoleErrors, content } from "./kb";

test("Curation shows Invariant coverage on native vaults with dynamic surfaces, states, and remediation", async ({
  page,
}) => {
  const errors = consoleErrors(page);

  await page.goto(area("review"));
  const view = content(page);

  const coverageTab = view.getByRole("tab", { name: /^Invariant coverage/ });
  await expect(coverageTab).toBeVisible();
  await coverageTab.click();
  await expect(page).toHaveURL(/tab=coverage/);

  await expect(
    view.getByText("Computed from authored rules, components, transitions and checks.", {
      exact: true,
    }),
  ).toBeVisible();

  const table = view.locator("table.sm-table");
  await expect(table).toBeVisible();

  const headers = table.locator("thead th");
  await expect(headers).toHaveText([
    "Rule",
    "MCP server",
    "Web UI",
    "Behavior (transitions)",
    "Action",
  ]);

  // 1. Covered rule: clickable NodeLinks for enforcing components and transition.
  const coveredRow = table.locator("tbody tr", {
    hasText: "Require idempotency key on submission",
  });

  await expect(
    coveredRow.locator("td").nth(0).getByRole("link", { name: "Order MCP Server" }),
  ).toBeVisible();
  await expect(
    coveredRow.locator("td").nth(1).getByRole("link", { name: "Intake Web App" }),
  ).toBeVisible();
  await expect(
    coveredRow.locator("td").nth(2).getByRole("link", { name: "Submit validated intake" }),
  ).toBeVisible();
  await expect(coveredRow.locator("td").nth(3).locator(".ak-request")).toHaveCount(0);

  // 2. Partial rule with uncovered Web UI surface + No passing check + Request coverage.
  const partialRow = table.locator("tbody tr", {
    hasText: "Validate schema before persistence",
  });

  await expect(partialRow.locator("th[scope='row']")).toContainText("No passing check");
  await expect(
    partialRow.locator("td").nth(0).getByRole("link", { name: "Order MCP Server" }),
  ).toBeVisible();
  await expect(partialRow.locator("td").nth(1)).toHaveText("Uncovered");
  await expect(partialRow.locator("td").nth(3).locator(".ak-request")).toContainText(
    "Request coverage",
  );

  // 3. MCP-only rule: Web UI cell is unboxed N/A with sr-only text and not a button.
  const mcpOnlyRow = table.locator("tbody tr", {
    hasText: "Bound MCP tool payload size",
  });

  const naCell = mcpOnlyRow.locator("td").nth(1);
  await expect(naCell.locator("span.sr-only")).toHaveText("Not applicable");
  await expect(naCell).toContainText("—");
  await expect(naCell.locator("button")).toHaveCount(0);

  // 4. Violated rule: Violated badge and violating claim NodeLink in the row header, not a surface cell.
  const violatedRow = table.locator("tbody tr", {
    hasText: "No silent drop of failed intakes",
  });

  const violatedHeader = violatedRow.locator("th[scope='row']");
  await expect(violatedHeader).toContainText("Violated");
  await expect(
    violatedHeader.getByRole("link", { name: "Retry path drops malformed payloads" }),
  ).toBeVisible();
  await expect(
    violatedRow.locator("td").getByRole("link", { name: "Retry path drops malformed payloads" }),
  ).toHaveCount(0);

  // 5. Rule without appliesToSurfaceKinds shows explicit row note.
  const assumedRow = table.locator("tbody tr", {
    hasText: "Record audit timestamp on mutation",
  });

  await expect(assumedRow.locator("th[scope='row']")).toContainText(
    "Surfaces not declared — all assumed.",
  );

  // Clicking a covered NodeLink opens the record cleanly.
  await coveredRow.locator("td").nth(0).getByRole("link", { name: "Order MCP Server" }).click();
  await expect(
    page.getByRole("tablist", { name: "Open notes" }).getByRole("tab", { selected: true }),
  ).toContainText("Order MCP Server");

  expect(errors).toEqual([]);
});
