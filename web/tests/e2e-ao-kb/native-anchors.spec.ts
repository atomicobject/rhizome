import { expect, test } from "@playwright/test";

import { HOME, area, consoleErrors, content } from "./kb";

test("Native Home, Decisions, System, Curation, and Trace render unified YAML model records with reduced tab bloat", async ({
  page,
}) => {
  const errors = consoleErrors(page);

  // 1. Home: native standing, Next up, Open tensions (with altitude + sensitivity), and Areas.
  await page.goto(HOME);
  const view = content(page);

  await expect(view.getByText("Native graph", { exact: true })).toBeVisible();
  await expect(
    view.getByRole("link", {
      name: "Q3 cutover slips 3 weeks because ERP exports lack stable customer IDs",
    }),
  ).toBeVisible();
  await expect(view.getByText("team-only", { exact: true }).first()).toBeVisible();
  await expect(view.getByText("Project", { exact: true }).first()).toBeVisible();

  const areas = view.getByRole("region", { name: "Areas", exact: true });
  await expect(areas).toContainText(/open tension/);
  await expect(areas).toContainText(/decided approach/);
  await expect(areas).toContainText(/graph record/);

  // 2. Decisions: 2 lean tabs (no empty Open questions tab), Project risk + Local tension + Decision log.
  await page.goto(area("decisions"));

  const decisionTabs = view
    .getByRole("tablist", { name: "Decisions perspective" })
    .getByRole("tab");

  await expect(decisionTabs).toHaveCount(2);
  await expect(decisionTabs.nth(0)).toContainText("Tensions & conflicts");
  await expect(decisionTabs.nth(1)).toContainText("Decision log");

  await expect(
    view.getByText("Q3 cutover slips 3 weeks because ERP exports lack stable customer IDs").first(),
  ).toBeVisible();
  await expect(view.getByText("team-only", { exact: true }).first()).toBeVisible();
  await expect(view.getByText("Plan the approach")).toBeVisible();

  // Switch to Decision log: active decided approach appears with deciders & reopening condition,
  // superseded decision stays out of active list and sits inside the collapsed inactive fold.
  await decisionTabs.nth(1).click();
  await expect(page).toHaveURL(/tab=log/);
  await expect(decisionTabs.nth(1)).toContainText("1");
  await expect(
    view.getByText("Ship a Guided Increment intake form for ops review before automating retries"),
  ).toBeVisible();
  await expect(view.getByText("Drew Colthorp, Ops Lead")).toBeVisible();
  await expect(
    view.getByText("Manual review volume exceeds 20 failed intakes per week."),
  ).toBeVisible();
  await expect(view.getByText("Decision claims not yet logged")).toHaveCount(0);

  const inactiveFold = view.locator("details.ak-fold", {
    hasText: "Superseded & inactive decisions (1)",
  });

  await expect(inactiveFold).toBeVisible();
  await expect(
    view.getByText("Poll legacy cron every 60 seconds for failed intakes"),
  ).not.toBeVisible();
  await inactiveFold.locator("summary").click();
  await expect(
    inactiveFold.getByText("Poll legacy cron every 60 seconds for failed intakes"),
  ).toBeVisible();

  // 3. System: native model renders cleanly with 2 lean tabs (Map + Overview).
  await page.goto(area("system"));
  await expect(view.getByText("The product model has no records yet.")).toHaveCount(0);
  const systemTabs = view.getByRole("tablist", { name: "System perspective" }).getByRole("tab");
  await expect(systemTabs).toHaveCount(2);
  await expect(systemTabs.nth(0)).toHaveText("Map");
  await expect(systemTabs.nth(1)).toContainText("Overview");

  await expect(view.getByRole("link", { name: "Order MCP Server" })).toBeVisible();
  await expect(view.getByRole("link", { name: "Intake Web App" })).toBeVisible();

  await systemTabs.nth(1).click();
  await expect(page).toHaveURL(/tab=overview/);
  await expect(view.getByRole("region", { name: /^Model catalog/ })).toBeVisible();

  // 4. Curation: dead legacy tabs hidden in native mode; Computed checks surface in Gaps & drift.
  await page.goto(area("review"));
  const curationTabs = view.getByRole("tablist", { name: "Curation perspective" }).getByRole("tab");
  await expect(curationTabs).toHaveCount(3);
  await expect(curationTabs.nth(0)).toContainText("Inbox");
  await expect(curationTabs.nth(1)).toContainText("Gaps & drift");
  await expect(curationTabs.nth(2)).toContainText("Invariant coverage");

  await expect(view.getByRole("region", { name: /^Computed checks/ })).toBeVisible();
  await expect(view.getByText("UNRESOLVED_HIGH_TENSION")).toBeVisible();

  // 5. Trace: native Graph model records appear in picker and trace cleanly.
  await page.goto(area("trace"));
  const picker = view.getByLabel("Trace focus");
  await expect(picker).toBeVisible();
  await expect(picker.locator("optgroup[label='Graph model'] option")).not.toHaveCount(0);
  await expect(view.getByRole("region", { name: "Relationship navigation" })).toBeVisible();

  expect(errors).toEqual([]);
});
