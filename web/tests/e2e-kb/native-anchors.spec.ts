import { expect, test } from "@playwright/test";

import {
  HOME,
  area,
  consoleErrors,
  content,
  copyRequest,
  leaf,
  list,
  overflows,
  record,
  row,
  tab,
} from "./kb";

const WIDE = { width: 1500, height: 900 };

test.use({ viewport: WIDE });

test("Standalone KB Home, Decisions, System, records, Curation, and Trace render the unified YAML model", async ({
  page,
  context,
}) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  const errors = consoleErrors(page);
  const view = content(page);

  const open = leaf(page);

  /** The open record's section, and a record page's own band of rows. */
  const section = (name: string) => open.getByRole("region", { name, exact: true });
  const band = (name: string) => view.getByRole("heading", { name, exact: true });

  /** Opens a record's page from the leaf beside a list. */
  const openPage = async (name: string) => {
    await open.getByRole("link", { name: "Open", exact: true }).click();
    await expect(view.getByRole("heading", { name, level: 1 })).toBeVisible();
  };

  // 1. Decision check keeps the risk and follow-up workflow next to Home.
  await page.goto(HOME);
  await expect(view.getByRole("searchbox", { name: "Find a topic" })).toBeVisible();
  await page.getByRole("button", { name: "Decision check", exact: true }).click();
  await expect(view.getByRole("searchbox", { name: "Find a decision by name" })).toBeVisible();
  await expect(view.getByText("2 severe rules need a look.")).toBeVisible();
  await view.getByRole("button", { name: "Why these 2?" }).click();
  await expect(view.getByText(/then critical rules with no check/)).toBeVisible();
  await expect(band("Severe risks 2")).toBeVisible();
  const partial = row(page, "Validate schema before persistence");
  await expect(partial).toContainText("Critical");
  await expect(partial).toContainText("No check recorded");
  await expect(band("Open questions and gaps 2")).toBeVisible();
  await expect(row(page, "Tensions")).toContainText("3 open");
  await expect(row(page, "Rule gaps")).toContainText("2 open");
  await expect(band("Start here 3")).toBeVisible();
  await expect(row(page, "Order Intake Flow")).toContainText("2 steps");
  await expect(row(page, "Order Intake Flow")).toContainText("1 open risk");
  await expect(row(page, "Order MCP Server")).toBeVisible();

  // Picking items fills the request bar, which hands them to chat as one request with a note.
  await partial.getByRole("link", { name: "Validate schema before persistence" }).click();
  await open.getByRole("button", { name: "Add to request" }).click();
  const violated = row(page, "No silent drop of failed intakes");
  await violated.hover();
  await violated.getByRole("button", { name: "Add to a request" }).click();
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
  await expect(tab(page, "Tensions & conflicts 3")).toHaveAttribute("aria-selected", "true");
  await expect(tab(page, "Decision log 1")).toBeVisible();
  await expect(view.getByText("1 of 3 open items is critical or high.")).toBeVisible();
  const erp = "Q3 cutover slips 3 weeks because ERP exports lack stable customer IDs";
  await expect(open.getByRole("heading", { name: erp })).toBeVisible();
  await expect(
    row(page, "Dead-letter queue ownership is split between MCP server and ops dashboard"),
  ).toBeVisible();
  await expect(
    row(page, "Batch dead-letter replay cuts manual ops triage time in half"),
  ).toBeVisible();
  await expect(open.getByRole("definition").filter({ hasText: "Team only" })).toBeVisible();

  const steerRequest = await copyRequest(page, open);
  expect(steerRequest).toContain("Using the kb skill (references/steer.md)");
  expect(steerRequest).not.toContain("/ao-kb:");

  // Decision log: the active decision with deciders and reopening condition; the superseded one
  // sits inside a closed band.
  await tab(page, "Decision log 1").click();
  await expect(page).toHaveURL(/tab=log/);
  await expect(
    row(page, "Ship a Guided Increment intake form for ops review before automating retries"),
  ).toBeVisible();
  await expect(open).toContainText("Decided Dec 5 by Drew Colthorp and Ops Lead.");
  await expect(open).toContainText("Manual review volume exceeds 20 failed intakes per week.");

  const inactive = view.getByRole("button", { name: "Superseded or withdrawn 1" });
  const superseded = row(page, "Poll legacy cron every 60 seconds for failed intakes");
  await expect(inactive).toHaveAttribute("aria-expanded", "false");
  await expect(superseded).toHaveCount(0);
  await inactive.click();
  await expect(superseded).toBeVisible();

  // 3. System orients: components grouped by surface, workflows, data, behaviors, and rules.
  await page.goto(area("system"));
  await expect(view.getByText("2 rules have a gap.")).toBeVisible();

  for (const name of [
    "Workflows 1",
    "Components 2",
    "MCP server 1",
    "Web UI 1",
    "Data 3",
    "Behaviors 1",
    "Rules 5",
  ])
    await expect(band(name)).toBeVisible();

  for (const name of [
    "Order Intake Flow",
    "Order MCP Server",
    "Intake Web App",
    "Account",
    "Customer",
    "Order",
    "Intake State Machine",
  ])
    await expect(
      view
        .getByRole("table", { name: "Parts of the system" })
        .getByRole("link", { name, exact: true }),
    ).toBeVisible();
  await expect(row(page, "Validate schema before persistence")).toContainText("No check");

  // Narrow System must not scroll sideways, and a record opens as a page of its own.
  await page.setViewportSize({ width: 728, height: 900 });
  await expect(band("Workflows 1")).toBeVisible();
  expect(await overflows(page)).toBe(false);
  await page.setViewportSize(WIDE);

  // 4. Record pages for model records: workflow, rule, entity, behavior, and a Concept entity.
  const system = view.getByRole("table", { name: "Parts of the system" });
  await system.getByRole("link", { name: "Order Intake Flow" }).click();
  await expect(section("Steps").getByRole("listitem")).toHaveCount(2);
  await openPage("Order Intake Flow");
  await expect(view.getByRole("definition").filter({ hasText: "As-is" })).toBeVisible();
  await expect(view.getByText("Work changes hands once.").filter({ visible: true })).toBeVisible();
  await expect(band("Steps 2")).toBeVisible();
  await expect(row(page, "Validate and persist order")).toContainText(
    "Intake Pipeline takes over from Ops Specialist",
  );
  await row(page, "Capture order intake").click();
  await expect(section("Handled by").getByRole("link", { name: "Intake Web App" })).toBeVisible();
  await row(page, "Validate and persist order").click();
  await expect(section("Handled by").getByRole("link", { name: "Order MCP Server" })).toBeVisible();

  // The answer's link leads to the rules that have a gap.
  await page.goto(area("system"));
  await view.getByRole("link", { name: "See the rules" }).click();
  await expect(tab(page, /^Invariant coverage/)).toHaveAttribute("aria-selected", "true");
  await row(page, "Validate schema before persistence").getByRole("button").first().click();
  await openPage("Validate schema before persistence");
  await expect(view.getByRole("definition").filter({ hasText: "Critical" })).toBeVisible();
  await expect(
    view.getByRole("definition").filter({ hasText: "web UI and MCP server" }),
  ).toBeVisible();
  await expect(view.getByText("Not enforced on web UI.").filter({ visible: true })).toBeVisible();
  await expect(row(page, "Order MCP Server")).toBeVisible();

  await page.goto(area("system"));
  await system.getByRole("link", { name: "Order", exact: true }).click();
  await openPage("Order");
  await expect(band("Attributes 4")).toBeVisible();
  await expect(row(page, "order_id")).toContainText("uuid");
  await expect(row(page, "order_id")).toContainText("Primary key");
  await expect(row(page, "customer_id")).toContainText("Reference to Customer");
  await expect(row(page, "account_id")).toContainText("Reference to Account");
  await row(page, "customer_id").click();
  await expect(section("References").getByRole("link", { name: "Customer" })).toBeVisible();

  await page.goto(area("system"));
  await system.getByRole("link", { name: "Intake State Machine" }).click();
  await openPage("Intake State Machine");

  for (const node of [
    "Draft",
    "Submitted",
    "IntakeSubmitted",
    "Archived",
    "Submit validated intake",
  ])
    await expect(
      view
        .getByRole("table", { name: "Intake State Machine" })
        .getByRole("link", { name: node, exact: true }),
    ).toBeVisible();

  await page.goto(area("system"));
  await system.getByRole("link", { name: "Account", exact: true }).click();
  await openPage("Account");
  await expect(band("Attributes 2")).toBeVisible();
  await expect(row(page, "account_id")).toContainText("uuid");
  await expect(row(page, "account_id")).toContainText("Primary key");
  // billing_tier names its owner by file stem (account); account_id by kbId (c-account).
  await expect(row(page, "billing_tier")).toBeVisible();

  // 5. Curation: computed checks in plain words, with the code kept out of the page text.
  await page.goto(area("curation"));

  const curation = page.locator("main").getByRole("tab", {
    name: /^(Inbox|Gaps & drift|Invariant coverage)/,
  });

  await expect(curation).toHaveCount(3);
  await expect(curation).toContainText(["Inbox", "Gaps & drift", "Invariant coverage"]);
  await expect(band("Risk still open 1")).toBeVisible();
  await expect(view.locator("body")).not.toContainText("UNRESOLVED_HIGH_TENSION");

  // One rule under two checks: each finding goes to the request on its own.
  const sameRule = row(page, "Validate schema before persistence");
  await expect(sameRule).toHaveCount(2);
  await sameRule.first().hover();
  await sameRule.first().getByRole("button", { name: "Add to a request" }).click();
  await expect(tray).toContainText("1 for chat");
  await expect(sameRule.nth(1).getByLabel("In the request")).toHaveCount(0);
  await expect(sameRule.first().getByLabel("In the request")).toHaveCount(1);
  await tray.getByRole("button", { name: "Clear the selection" }).click();

  // 6. Trace: with no focus it asks for a record, native graph model records among them.
  await page.goto(area("trace"));
  await expect(band("Graph model 34")).toBeVisible();
  await view.getByRole("searchbox", { name: "Find a record" }).fill("order intake flow");
  await view
    .getByRole("table", { name: "Records to trace" })
    .getByRole("button", { name: "Order Intake Flow" })
    .click();
  await expect(page).toHaveURL(/focus=/);
  await expect(view.locator(".ao-trace-focus")).toContainText("Order Intake Flow");

  // 7. Narrow Decisions shows the list alone and drills into an item.
  await page.setViewportSize({ width: 728, height: 900 });
  await page.goto(area("decisions"));
  await expect(row(page, erp)).toBeVisible();
  await expect(open).toHaveCount(0);
  expect(await overflows(page)).toBe(false);
  await row(page, erp).getByRole("button").first().click();
  await expect(view.getByRole("heading", { name: erp })).toBeVisible();

  expect(errors).toEqual([]);
});

test("Markdown evidence spine views integrate cleanly alongside model/ YAML", async ({ page }) => {
  const errors = consoleErrors(page);
  const view = content(page);

  // Knowledge overview lists seeded concepts and spine records.
  await page.goto(area("overview"));
  await expect(view.getByRole("heading", { name: "Knowledge", level: 1 })).toHaveCount(1);
  await expect(row(page, "Order Intake")).toBeVisible();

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
  await expect(view.getByRole("heading", { name: "Account", level: 1 })).toBeVisible();

  expect(errors).toEqual([]);
});

test("a deliverable two products are both missing is a request of its own for each", async ({
  page,
}) => {
  await page.route(
    (url) => url.searchParams.get("path") === ".kb/config/expected-artifacts.yaml",
    (route) =>
      route.fulfill({ json: { content: "expected_artifacts:\n  definition: [sample-brief]\n" } }),
  );
  const view = content(page);
  const missing = row(page, "Sample brief");
  const tray = view.getByRole("region", { name: "Selected for chat" });

  await page.goto(area("delivery", { tab: "deliverables", product: "alpha" }));
  await missing.hover();
  await missing.getByRole("button", { name: "Add to a request" }).click();
  await expect(tray).toContainText("1 for chat");

  await page.goto(area("delivery", { tab: "deliverables", product: "beta" }));
  await missing.hover();
  await missing.getByRole("button", { name: "Add to a request" }).click();
  await expect(tray).toContainText("2 for chat");
});
