import { expect, test } from "@playwright/test";

import { HOME, area, consoleErrors, content, list, overflows, record } from "./kb";

test("Standalone KB Home, Decisions, System, Curation, and Trace render unified YAML model and Concept-backed data model", async ({
  page,
  context,
}) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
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
  await expect(areas).toContainText("1 claim, 2 concepts, 1 source");
  await expect(areas).toContainText(/open tension/);
  await expect(areas).toContainText(/decided approach/);
  await expect(areas).toContainText(/graph record/);

  // 2. Decisions: 2 lean tabs (no empty Open questions tab), Project risk + Local tension + Opportunity + Decision log.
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
  await expect(
    view.getByText("Dead-letter queue ownership is split between MCP server and ops dashboard"),
  ).toBeVisible();
  await expect(
    view.getByText("Batch dead-letter replay cuts manual ops triage time in half"),
  ).toBeVisible();
  await expect(view.getByText("team-only", { exact: true }).first()).toBeVisible();

  // Verify harness-neutral kb skill request text on Decisions.
  const planRequest = view.locator(".ak-request").filter({ hasText: "Plan the approach" });
  await expect(planRequest).toBeVisible();
  await planRequest.getByRole("button", { name: "More ways to use this request" }).click();
  await view.getByRole("menuitemradio", { name: "Copy request" }).click();
  await expect(view.getByText("Copied.", { exact: true })).toBeVisible();
  const steerRequest = await page.evaluate(() => navigator.clipboard.readText());
  expect(steerRequest).toContain("Using the kb skill (references/steer.md)");
  expect(steerRequest).not.toContain("/ao-kb:");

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

  // 3. System: 2 lean tabs (Map + Overview), visual workflow swimlanes, components by surface,
  // behaviors & transitions, and logical data model (including Concept-backed entity card & FK links).
  await page.goto(area("system"));
  const systemTabs = view.getByRole("tablist", { name: "System perspective" }).getByRole("tab");
  await expect(systemTabs).toHaveCount(2);
  await expect(systemTabs.nth(0)).toHaveText("Map");
  await expect(systemTabs.nth(1)).toContainText("Overview");

  const workflowsSection = view.getByRole("region", { name: /^Workflows/ });
  await expect(workflowsSection).toBeVisible();
  const wfCard = workflowsSection.getByRole("article", { name: "Order Intake Flow" });
  await expect(wfCard).toBeVisible();
  await expect(wfCard.getByText("as-is", { exact: true }).first()).toBeVisible();
  await expect(wfCard.getByRole("link", { name: "Capture order intake" })).toBeVisible();
  await expect(wfCard.getByRole("link", { name: "Validate and persist order" })).toBeVisible();
  await expect(wfCard.getByText("Actor Ops Specialist", { exact: true })).toBeVisible();
  await expect(wfCard.getByText("Actor Intake Pipeline", { exact: true })).toBeVisible();
  await expect(
    wfCard.getByRole("link", { name: "Require idempotency key on submission" }),
  ).toBeVisible();
  await expect(
    wfCard.getByRole("link", { name: "Validate schema before persistence" }),
  ).toBeVisible();
  await expect(wfCard.getByText("Ungrounded", { exact: true })).toBeVisible();
  await expect(wfCard.getByRole("note", { name: /Handoff:/ })).toContainText(
    "Ops Specialist → Intake Pipeline",
  );
  await expect(wfCard.getByRole("note", { name: /Handoff:/ })).toContainText(
    "Intake Web App → Order MCP Server",
  );

  const componentsSection = view.getByRole("region", { name: /^Components by surface/ });
  await expect(componentsSection.getByRole("link", { name: "Order MCP Server" })).toBeVisible();
  await expect(componentsSection.getByRole("link", { name: "Intake Web App" })).toBeVisible();

  const behaviorsSection = view.getByRole("region", { name: /^Behaviors & transitions/ });
  await expect(behaviorsSection).toBeVisible();
  const behCard = behaviorsSection.getByRole("article", { name: "Intake State Machine" });
  await expect(behCard.getByRole("link", { name: "Submit validated intake" })).toBeVisible();
  await expect(behCard.getByRole("link", { name: "Draft", exact: true })).toBeVisible();
  await expect(behCard.getByRole("link", { name: "Submitted", exact: true })).toBeVisible();
  await expect(behCard.getByRole("link", { name: "IntakeSubmitted", exact: true })).toBeVisible();
  await expect(behCard).toContainText("idempotencyKey != null");
  await expect(behaviorsSection.getByRole("note", { name: "Orphan behavior nodes" })).toContainText(
    "Archived",
  );

  const dataModelSection = view.getByRole("region", { name: /^Logical data model/ });
  await expect(dataModelSection).toBeVisible();

  const orderCard = dataModelSection.getByRole("article", { name: "Order", exact: true });
  await expect(orderCard.getByText("PK", { exact: true })).toBeVisible();
  await expect(orderCard.getByText("FK", { exact: true }).first()).toBeVisible();
  await expect(orderCard.getByRole("link", { name: "Customer", exact: true })).toBeVisible();
  await expect(orderCard.getByRole("link", { name: "Account", exact: true })).toBeVisible();
  await expect(orderCard).toContainText("many_to_one");

  // Concept-backed entity card (c-account owned attributes)
  const accountCard = dataModelSection.getByRole("article", { name: "Account", exact: true });
  await expect(accountCard).toBeVisible();
  await expect(accountCard.getByRole("link", { name: "Account", exact: true })).toBeVisible();
  await expect(accountCard.getByText("PK", { exact: true })).toBeVisible();
  await expect(accountCard.getByRole("link", { name: "account_id", exact: true })).toBeVisible();
  await expect(accountCard.getByRole("link", { name: "billing_tier", exact: true })).toBeVisible();

  await systemTabs.nth(1).click();
  await expect(page).toHaveURL(/tab=overview/);
  await expect(view.getByRole("region", { name: /^Model catalog/ })).toBeVisible();

  // 4. Curation: lean native tabs; Computed checks surface in Gaps & drift.
  await page.goto(area("curation"));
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

  // 6. Narrow viewport on System Map must not scroll horizontally.
  await page.setViewportSize({ width: 728, height: 900 });
  await page.goto(area("system"));
  await expect(view.getByRole("region", { name: /^Workflows/ })).toBeVisible();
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
