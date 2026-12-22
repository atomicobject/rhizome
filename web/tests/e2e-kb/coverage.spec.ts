import { expect, test } from "@playwright/test";

import { area, consoleErrors, content, copyRequest, leaf, row, tab } from "./kb";

// Wide enough for a column per surface beside the open rule.
test.use({ viewport: { width: 1500, height: 950 } });

test("Curation shows Invariant coverage with dynamic surfaces, states, and harness-neutral remediation", async ({
  page,
  context,
}) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  const errors = consoleErrors(page);

  await page.goto(area("curation"));
  const view = content(page);

  await tab(page, /^Invariant coverage/).click();
  await expect(page).toHaveURL(/tab=coverage/);
  await expect(view.getByText("3 of 5 rules are enforced everywhere they apply.")).toBeVisible();

  const table = view.getByRole("table", { name: "Invariant coverage" });
  await expect(table.getByRole("columnheader")).toHaveText([
    "Rule",
    "MCP server",
    "Web UI",
    "Transitions",
    "To do",
  ]);

  const open = leaf(page);

  // 1. Covered rule: a mark per surface, and the enforcing records in the open rule.
  const covered = row(page, "Require idempotency key on submission");

  for (const surface of ["MCP server", "Web UI", "Transitions"])
    await expect(covered.getByText(`Enforced on ${surface}`)).toHaveCount(1);
  await covered.getByRole("button", { name: "Require idempotency key on submission" }).click();
  const holds = open.getByRole("region", { name: "Where it holds" });
  await expect(holds.getByRole("link", { name: "Order MCP Server" })).toBeVisible();
  await expect(holds.getByRole("link", { name: "Intake Web App" })).toBeVisible();
  await expect(holds.getByRole("listitem").filter({ hasText: "Transitions" })).toContainText(
    "Submit validated intake",
  );
  await expect(open.getByRole("button", { name: "Add coverage" })).toHaveCount(0);

  // 2. Partial rule: severity in words, Missing on Web UI, and a harness-neutral coverage request.
  const partial = row(page, "Validate schema before persistence");
  await expect(partial).toContainText("Critical, No passing check");
  await expect(partial).toContainText("1 missing");
  await expect(partial.getByText("Enforced on MCP server")).toHaveCount(1);
  await expect(partial.getByText("Missing on Web UI")).toHaveCount(1);
  await partial.getByRole("button", { name: "Validate schema before persistence" }).click();
  await expect(holds.getByRole("listitem").filter({ hasText: "Web UI" })).toContainText("Missing");

  const copiedRequest = await copyRequest(page, open);
  expect(copiedRequest).toContain("Using the kb skill (references/challenge.md)");
  expect(copiedRequest).toContain("INV-PARTIAL");
  expect(copiedRequest).not.toContain("/ao-kb:");

  // 3. MCP-only rule: the Web UI cell says so to screen readers and offers no button.
  const mcpOnly = row(page, "Bound MCP tool payload size");
  await expect(mcpOnly.getByText("Does not apply to Web UI")).toHaveCount(1);
  await expect(mcpOnly.getByRole("button")).toHaveCount(1);

  // 4. Violated rule: the open rule names the claim that breaks it, apart from its surfaces.
  const violated = row(page, "No silent drop of failed intakes");
  await expect(violated).toContainText("Broken");
  await violated.getByRole("button", { name: "No silent drop of failed intakes" }).click();
  await expect(
    open
      .getByRole("region", { name: "Broken by" })
      .getByRole("link", { name: "Retry path drops malformed payloads" }),
  ).toBeVisible();
  await expect(
    holds.getByRole("link", { name: "Retry path drops malformed payloads" }),
  ).toHaveCount(0);

  // 5. A rule that names no surfaces says that all of them are assumed.
  await row(page, "Record audit timestamp on mutation")
    .getByRole("button", { name: "Record audit timestamp on mutation" })
    .click();
  await expect(open).toContainText("Surfaces not declared, so all are assumed.");

  // A component named in the open rule opens its own record.
  await holds.getByRole("link", { name: "Order MCP Server" }).click();
  await expect(
    page.getByRole("tablist", { name: "Open notes" }).getByRole("tab", { selected: true }),
  ).toContainText("Order MCP Server");

  expect(errors).toEqual([]);
});

test("on a phone, a band whose name is cut short keeps the whole of its count", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(area("curation", { tab: "gaps" }));
  const bands = content(page).locator(".rz-band:visible");

  // Without this, a page that drew no count at all would pass.
  await expect(
    bands.filter({ hasText: "Rule never checked" }).locator(".rz-band-count"),
  ).toHaveText("2");

  const cut = await bands.evaluateAll((all) =>
    all
      .filter((band) => {
        band
          .querySelector(".rz-band-title")!
          .append(" with a name far longer than a phone is wide");
        const count = band.querySelector(".rz-band-count")?.getBoundingClientRect();
        const main = band.querySelector(".rz-band-main")!.getBoundingClientRect();

        return count && count.right > main.right + 0.5;
      })
      .map((band) => band.textContent),
  );

  expect(cut).toEqual([]);
});

test("on a phone, the open page's tab is in view", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(area("curation", { tab: "coverage" }));

  await expect(page.getByRole("tab", { name: "Invariant coverage" })).toBeInViewport({ ratio: 1 });
});
