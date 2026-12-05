import { expect, test } from "@playwright/test";

import { HOME, area, consoleErrors, content, overflows } from "./kb";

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

  // 3. System: native model renders cleanly with 2 lean tabs (Map + Overview),
  // visual workflow swimlanes, behaviors & transitions, and logical data model.
  await page.goto(area("system"));
  await expect(view.getByText("The product model has no records yet.")).toHaveCount(0);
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
  await expect(orderCard.getByText("FK", { exact: true })).toBeVisible();
  await expect(orderCard.getByRole("link", { name: "Customer", exact: true })).toBeVisible();
  await expect(orderCard).toContainText("many_to_one");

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

  // 6. Narrow viewport on System Map must not scroll horizontally.
  await page.setViewportSize({ width: 728, height: 900 });
  await page.goto(area("system"));
  await expect(view.getByRole("region", { name: /^Workflows/ })).toBeVisible();
  expect(await overflows(page)).toBe(false);

  expect(errors).toEqual([]);
});

test("Hybrid vault with legacy follow-ups and native model/ shows NativeSystemBody on System and model/ counts on Home", async ({
  page,
}) => {
  const errors = consoleErrors(page);

  // Simulate a hybrid vault (like salesbridge-kb): .kb/config/vault.md + phase-state.md exist
  // (putting resolveIsNativeMode into toolkit/hybrid mode), and artifacts/_assets/_model/ has
  // legacy follow-ups.yaml rows but zero legacy System rows.
  await page.route(
    (url) => url.searchParams.get("path") === ".kb/config/vault.md",
    (route) => route.fulfill({ json: { content: "---\nschemaVersion: 8\n---\n" } }),
  );
  await page.route(
    (url) => url.searchParams.get("path") === ".kb/config/phase-state.md",
    (route) =>
      route.fulfill({
        json: {
          content:
            "**phase**: 01_define\n**entered**: 2026-11-01\n**iterations_completed**: 3\n**last_ingestion**: 2026-12-01 — Imported ops notes\n",
        },
      }),
  );
  await page.route("**/api/v1/graphql", async (route) => {
    const body = route.request().postDataJSON();
    const q = String(body?.query ?? "");

    if (q.includes('__type(name: "AOKBModelRecord")')) {
      return route.fulfill({
        json: {
          data: {
            __type: {
              possibleTypes: [
                {
                  name: "AOKBModel_follow_2d_up_single",
                  fields: [
                    { name: "title" },
                    { name: "aoKey" },
                    { name: "aoValue" },
                    { name: "v_status" },
                    { name: "v_due" },
                  ],
                },
              ],
            },
          },
        },
      });
    }

    if (q.includes("aOKBModel_follow_2d_up_single")) {
      if (q.includes("workspace { source }")) {
        return route.fulfill({
          json: {
            data: {
              t0: [{ workspace: { source: { address: "/follow-ups/0" } } }],
            },
          },
        });
      }

      return route.fulfill({
        json: {
          data: {
            aOKBModel_follow_2d_up_single: [
              {
                title: "Confirm ERP customer ID format",
                aoKey: "FU-001",
                aoValue: "FU-001",
                ref: {
                  notePath: "artifacts/_assets/_model/follow-ups.yaml",
                  fragment: "FU-001",
                  kind: "record",
                  typeName: "AOKBModel_follow_2d_up_single",
                },
                v_status: "open",
                v_due: "2027-01-15",
                workspace: { parentRef: null },
              },
            ],
          },
        },
      });
    }

    return route.continue();
  });

  // 1. System: must render NativeSystemBody (workflows, components, behaviors, data model)
  // instead of an empty legacy SystemBody caused by follow-ups.yaml rows.
  await page.goto(area("system"));
  const view = content(page);

  await expect(view.getByRole("region", { name: /^Workflows/ })).toBeVisible();
  await expect(view.getByRole("link", { name: "Order Intake Flow" })).toBeVisible();
  await expect(
    view
      .getByRole("region", { name: /^Components by surface/ })
      .getByRole("link", { name: "Order MCP Server" }),
  ).toBeVisible();
  await expect(view.getByRole("region", { name: /^Behaviors & transitions/ })).toBeVisible();
  await expect(view.getByRole("region", { name: /^Logical data model/ })).toBeVisible();
  await expect(view.getByText("Nothing in the model for this map and filter yet.")).toHaveCount(0);

  // 2. Home: must surface native model/ counts (workflows, components, rules, checks, tensions)
  // alongside the legacy follow-ups instead of showing 0 records.
  await page.goto(HOME);
  await expect(view.locator(".ak-standing-strip")).toContainText(/in model\//);
  const areas = view.getByRole("region", { name: "Areas", exact: true });
  await expect(areas).toContainText(/graph record/);
  await expect(areas).toContainText(/1 workflow/);
  await expect(areas).toContainText(/2 components/);
  await expect(areas).toContainText(/5 rules/);
  await expect(areas).toContainText(/2 checks/);
  await expect(areas).toContainText(/open tension/);
  await expect(areas).toContainText(/1 open follow-up/);

  expect(errors).toEqual([]);
});
