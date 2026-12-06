import { expect, test } from "@playwright/test";

import { area, consoleErrors, content } from "./kb";

test("Curation shows Invariant coverage with dynamic surfaces, states, and harness-neutral remediation", async ({
  page,
  context,
}) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  const errors = consoleErrors(page);

  await page.goto(area("curation"));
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
  await expect(headers).toHaveText(["Rule", "MCP server", "Web UI", "Transitions", "Action"]);

  // 1. Covered rule: links for the enforcing components; behavior coverage as a transition count.
  const coveredRow = table.locator("tbody tr", {
    hasText: "Require idempotency key on submission",
  });

  await expect(
    coveredRow.locator("td").nth(0).getByRole("link", { name: "Order MCP Server" }),
  ).toBeVisible();
  await expect(
    coveredRow.locator("td").nth(1).getByRole("link", { name: "Intake Web App" }),
  ).toBeVisible();
  await expect(coveredRow.locator("td").nth(2)).toHaveText("1 transition");
  await expect(coveredRow.locator("td").nth(2)).toHaveAttribute("title", "Submit validated intake");
  await expect(coveredRow.locator("td").nth(3).locator(".kb-chat-action")).toHaveCount(0);

  // 2. Partial rule: severity in words, Missing on Web UI, and a harness-neutral coverage request.
  const partialRow = table.locator("tbody tr", {
    hasText: "Validate schema before persistence",
  });

  await expect(partialRow.locator("th[scope='row']")).toContainText("Critical");
  await expect(partialRow.locator("th[scope='row']")).toContainText("No passing check");
  await expect(
    partialRow.locator("td").nth(0).getByRole("link", { name: "Order MCP Server" }),
  ).toBeVisible();
  const missingCell = partialRow.locator("td").nth(1);
  await expect(missingCell).toHaveText("Missing");
  await expect(missingCell.locator(".ak-risk")).toHaveText("Missing");

  await partialRow.getByRole("button", { name: "More ways to add coverage" }).click();
  await view.getByRole("menuitem", { name: "Copy prompt" }).click();
  await expect(partialRow.getByRole("button", { name: "Copied" })).toBeVisible();
  const copiedRequest = await page.evaluate(() => navigator.clipboard.readText());
  expect(copiedRequest).toContain("Using the kb skill (references/challenge.md)");
  expect(copiedRequest).toContain("INV-PARTIAL");
  expect(copiedRequest).not.toContain("/ao-kb:");

  // 3. MCP-only rule: the Web UI cell says Not applicable to screen readers and offers no button.
  const mcpOnlyRow = table.locator("tbody tr", {
    hasText: "Bound MCP tool payload size",
  });

  const naCell = mcpOnlyRow.locator("td").nth(1);
  await expect(naCell.locator("span.sr-only")).toHaveText("Not applicable");
  await expect(naCell.locator("button")).toHaveCount(0);

  // 4. Violated rule: the violating claim is linked in the row header, not a surface cell.
  const violatedRow = table.locator("tbody tr", {
    hasText: "No silent drop of failed intakes",
  });

  const violatedHeader = violatedRow.locator("th[scope='row']");
  await expect(violatedHeader).toContainText("Violated by:");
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
    "Surfaces not declared, so all are assumed.",
  );

  // Clicking a covered NodeLink opens the record cleanly.
  await coveredRow.locator("td").nth(0).getByRole("link", { name: "Order MCP Server" }).click();
  await expect(
    page.getByRole("tablist", { name: "Open notes" }).getByRole("tab", { selected: true }),
  ).toContainText("Order MCP Server");

  expect(errors).toEqual([]);
});
