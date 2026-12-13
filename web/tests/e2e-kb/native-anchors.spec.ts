import { expect, test } from "@playwright/test";

import { HOME, area, consoleErrors, content, list, overflows, record } from "./kb";

test("Standalone KB Home, Decisions, System, records, Curation, and Trace render the unified YAML model", async ({
  page,
  context,
}) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  const errors = consoleErrors(page);
  const view = content(page);

  // 1. Decision check keeps the risk and follow-up workflow next to Home.
  await page.goto(HOME);
  await expect(view.getByRole("searchbox", { name: "Find a topic" })).toBeVisible();
  await page.getByRole("button", { name: "Decision check", exact: true }).click();
  await expect(view.getByRole("heading", { name: "Check a product decision" })).toBeVisible();
  await expect(view.getByRole("heading", { name: "Browse the evidence" })).toBeVisible();
  await expect(view.getByLabel("Find a decision by name")).toBeVisible();
  const risks = view.getByRole("region", { name: "Project risks" });
  await expect(risks.getByRole("heading", { name: "Project risks" })).toBeVisible();
  await expect(risks).toContainText("The first two items include two critical rules.");
  await risks.getByRole("button", { name: "Review 2" }).click();
  await expect(risks.getByRole("listitem")).toHaveCount(2);
  await expect(
    risks.getByRole("listitem").filter({ hasText: "Validate schema before persistence" }),
  ).toContainText("Critical rule · No check recorded");
  const openWork = view.getByRole("region", { name: "Open questions and gaps" });
  await expect(openWork.getByRole("link", { name: "Tensions: 3" })).toBeVisible();
  await expect(openWork.getByRole("link", { name: "Rule gaps: 2" })).toBeVisible();
  const startHere = view.getByRole("region", { name: "Start here" });
  await expect(
    startHere.getByRole("listitem").filter({ hasText: "Order Intake Flow" }),
  ).toContainText("As-is · 2 steps · 1 open risk");
  await expect(startHere.getByRole("link", { name: "Order MCP Server" })).toBeVisible();

  // Selecting items fills the tray, which hands them to chat as one request with a note.
  await risks.getByRole("checkbox", { name: "Select Validate schema before persistence" }).check();
  await risks.getByRole("checkbox", { name: "Select No silent drop of failed intakes" }).check();
  const tray = view.getByRole("region", { name: "Selected for chat" });
  await expect(tray).toContainText("2 for chat");
  await tray
    .getByRole("textbox", { name: "Note for the agent" })
    .fill("Start with the MCP server.");
  await tray.getByRole("button", { name: "More ways to send" }).click();
  await view.getByRole("menuitem", { name: "Copy", exact: true }).click();
  const batch = await page.evaluate(() => navigator.clipboard.readText());
  expect(batch.startsWith("Start with the MCP server.")).toBe(true);
  // Each item keeps its own request, so the batch keeps the skill route and the confirm step.
  expect(batch).toContain(
    "1. Validate schema before persistence: Using the kb skill (references/challenge.md)",
  );
  expect(batch).toContain(
    "2. No silent drop of failed intakes: Using the kb skill (references/challenge.md)",
  );
  expect(batch.match(/Write nothing until I confirm\./g)).toHaveLength(2);
  await tray.getByRole("button", { name: "Clear the selection" }).click();
  await expect(tray).toHaveCount(0);
  await page
    .getByRole("toolbar", { name: "Workspace view" })
    .getByRole("button", { name: "Home", exact: true })
    .click();
  await expect(view.getByRole("searchbox", { name: "Find a topic" })).toBeVisible();

  // 2. Decisions: 2 tabs, a list beside the chosen item's detail, and harness-neutral requests.
  await page.goto(area("decisions"));

  const decisionTabs = view
    .getByRole("tablist", { name: "Decisions perspective" })
    .getByRole("tab");

  await expect(decisionTabs).toHaveCount(2);
  await expect(decisionTabs.nth(0)).toContainText("Tensions & conflicts");
  await expect(decisionTabs.nth(1)).toContainText("Decision log");
  await expect(view.getByText("1 decided approach", { exact: false })).toBeVisible();

  await expect(
    view.getByRole("heading", {
      name: "Q3 cutover slips 3 weeks because ERP exports lack stable customer IDs",
    }),
  ).toBeVisible();
  await expect(
    view.getByText("Dead-letter queue ownership is split between MCP server and ops dashboard"),
  ).toBeVisible();
  await expect(
    view.getByText("Batch dead-letter replay cuts manual ops triage time in half"),
  ).toBeVisible();
  await expect(view.getByText("Team only", { exact: true }).first()).toBeVisible();

  await view.getByRole("button", { name: "More ways to plan approach" }).click();
  await view.getByRole("menuitem", { name: "Copy prompt" }).click();
  await expect(view.getByRole("button", { name: "Copied" })).toBeVisible();
  const steerRequest = await page.evaluate(() => navigator.clipboard.readText());
  expect(steerRequest).toContain("Using the kb skill (references/steer.md)");
  expect(steerRequest).not.toContain("/ao-kb:");

  // Decision log: the active decision with deciders and reopening condition; the superseded one
  // sits inside the collapsed inactive fold.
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

  const inactiveFold = view.locator("details", {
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

  // 3. System orients: components grouped by surface, workflows, data, behaviors, and rules.
  await page.goto(area("system"));
  const components = view.getByRole("region", { name: "Components" });
  await expect(
    components
      .getByRole("region", { name: "MCP server" })
      .getByRole("link", { name: "Order MCP Server" }),
  ).toBeVisible();
  await expect(
    components
      .getByRole("region", { name: "Web UI" })
      .getByRole("link", { name: "Intake Web App" }),
  ).toBeVisible();
  await expect(view.getByRole("region", { name: "Workflows" })).toContainText(
    "As-is · 2 steps · 1 open risk",
  );
  const data = view.getByRole("region", { name: "Data" });

  for (const entity of ["Account", "Customer", "Order"])
    await expect(data.getByRole("link", { name: entity, exact: true })).toBeVisible();
  await expect(
    view
      .getByRole("region", { name: "Behaviors" })
      .getByRole("link", { name: "Intake State Machine" }),
  ).toBeVisible();
  await expect(
    view.getByRole("region", { name: "Rules" }).getByRole("link", { name: "2 with gaps" }),
  ).toBeVisible();

  // Narrow System must not scroll sideways.
  await page.setViewportSize({ width: 728, height: 900 });
  await expect(view.getByRole("region", { name: "Workflows" })).toBeVisible();
  expect(await overflows(page)).toBe(false);
  await page.setViewportSize({ width: 1280, height: 900 });

  // 4. Record pages for model records: workflow, rule, entity, behavior, and a Concept entity.
  await view
    .getByRole("region", { name: "Workflows" })
    .getByRole("link", { name: "Order Intake Flow" })
    .click();
  const workflow = view.getByRole("article", { name: "Order Intake Flow" });
  await expect(workflow).toContainText(/As-is\W*2 steps\W*1 handoff/);
  await expect(workflow.getByRole("button", { name: "Capture order intake" })).toBeVisible();
  await expect(workflow.getByRole("button", { name: "Validate and persist order" })).toBeVisible();
  await expect(workflow.getByRole("note")).toHaveText("Handoff: Ops Specialist to Intake Pipeline");
  await expect(workflow.getByRole("link", { name: "Intake Web App" })).toBeVisible();
  await expect(workflow.getByRole("link", { name: "Order MCP Server" })).toBeVisible();

  await page.goto(area("system"));
  await view
    .getByRole("region", { name: "Rules" })
    .getByRole("link", { name: "2 with gaps" })
    .click();
  await view.getByRole("link", { name: "Validate schema before persistence" }).first().click();
  const rule = view.getByRole("article", { name: "Validate schema before persistence" });
  await expect(rule).toContainText(/Critical\W*Applies to web UI and MCP server/);
  await expect(rule.getByText("No enforcer recorded")).toBeVisible();
  await expect(rule.getByRole("link", { name: "Order MCP Server" })).toBeVisible();

  await page.goto(area("system"));
  await data.getByRole("link", { name: "Order", exact: true }).click();
  const order = view.getByRole("article", { name: "Order" });
  await expect(order.getByRole("row", { name: /^order_id uuid Primary key/ })).toBeVisible();
  await expect(
    order
      .getByRole("row", { name: /^customer_id/ })
      .getByRole("link", { name: "Customer", exact: true }),
  ).toBeVisible();
  await expect(
    order
      .getByRole("row", { name: /^account_id/ })
      .getByRole("link", { name: "Account", exact: true }),
  ).toBeVisible();

  await page.goto(area("system"));
  await view.getByRole("link", { name: "Intake State Machine" }).click();
  const behavior = view.getByRole("article", { name: "Intake State Machine" });

  for (const node of [
    "Draft",
    "Submitted",
    "IntakeSubmitted",
    "Archived",
    "Submit validated intake",
  ])
    await expect(behavior.getByRole("link", { name: node, exact: true })).toBeVisible();

  await page.goto(area("system"));
  await data.getByRole("link", { name: "Account", exact: true }).click();
  const account = view.getByRole("article", { name: "Account" });
  await expect(account.getByRole("heading", { name: "Attributes 2" })).toBeVisible();
  await expect(account.getByRole("row", { name: /^account_id uuid Primary key/ })).toBeVisible();
  // billing_tier names its owner by file stem (account); account_id by kbId (c-account).
  await expect(account.getByRole("link", { name: "billing_tier", exact: true })).toBeVisible();

  // 5. Curation: computed checks in plain words, with the code kept out of the page text.
  await page.goto(area("curation"));
  const curationTabs = view.getByRole("tablist", { name: "Curation perspective" }).getByRole("tab");
  await expect(curationTabs).toHaveCount(3);
  await expect(curationTabs.nth(0)).toContainText("Inbox");
  await expect(curationTabs.nth(1)).toContainText("Gaps & drift");
  await expect(curationTabs.nth(2)).toContainText("Invariant coverage");

  const checks = view.getByRole("region", { name: /^Computed checks/ });
  await expect(checks).toBeVisible();
  await expect(checks.getByRole("heading", { name: "Risk still open 1" })).toBeVisible();
  await expect(checks).not.toContainText("UNRESOLVED_HIGH_TENSION");

  // One rule under two checks: each finding is selected on its own.
  const sameRule = checks.getByRole("checkbox", {
    name: "Select Validate schema before persistence",
  });

  await expect(sameRule).toHaveCount(2);
  await sameRule.first().check();
  await expect(sameRule.nth(1)).not.toBeChecked();
  await sameRule.first().uncheck();

  // 6. Trace: native graph model records appear in the picker and trace cleanly.
  await page.goto(area("trace"));
  const picker = view.getByLabel("Trace focus");
  await expect(picker).toBeVisible();
  await expect(picker.locator("optgroup[label='Graph model'] option")).not.toHaveCount(0);
  await expect(view.getByRole("region", { name: "Relationship navigation" })).toBeVisible();

  // 7. Narrow Decisions shows the list alone and drills into an item.
  await page.setViewportSize({ width: 728, height: 900 });
  await page.goto(area("decisions"));
  await expect(
    view.getByRole("heading", {
      name: "Q3 cutover slips 3 weeks because ERP exports lack stable customer IDs",
    }),
  ).toBeHidden();
  expect(await overflows(page)).toBe(false);

  expect(errors).toEqual([]);
});

test("Markdown evidence spine views integrate cleanly alongside model/ YAML", async ({ page }) => {
  const errors = consoleErrors(page);
  const view = content(page);

  // Knowledge overview lists seeded concepts and spine records.
  await page.goto(area("overview"));
  await expect(view.getByRole("heading", { name: "Knowledge", exact: true })).toBeVisible();

  // Type lists render all 4 Markdown spine types via kb.* presentations.
  await page.goto(list("concept"));
  await expect(view.getByRole("link", { name: "Account", exact: true }).first()).toBeVisible();
  await expect(view.getByRole("link", { name: "Order Intake", exact: true }).first()).toBeVisible();

  await page.goto(list("assertion"));
  await expect(
    view
      .getByRole("link", {
        name: "Failed MCP retries require a dead-letter queue for ops triage",
      })
      .first(),
  ).toBeVisible();

  await page.goto(list("source"));
  await expect(view.getByRole("link", { name: "Audit Notes" }).first()).toBeVisible();

  await page.goto(list("artifact"));
  await expect(view.getByRole("link", { name: "Order Intake Brief" }).first()).toBeVisible();

  // Record view opens the Concept-backed entity note cleanly.
  await page.goto(record("concepts/account.md"));
  await expect(view.getByRole("heading", { name: "Account", exact: true })).toBeVisible();

  expect(errors).toEqual([]);
});
