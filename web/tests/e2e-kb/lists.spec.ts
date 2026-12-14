import { expect, test } from "@playwright/test";
import { content, list } from "./kb";

test("lists show citation coverage without loading every claim body and still search prose", async ({
  page,
}) => {
  const reads: string[] = [];
  page.on("request", (request) => {
    if (request.url().includes("/graphql") && request.method() === "POST")
      reads.push(request.postDataJSON().query);
  });

  const view = content(page);
  await page.goto(list("concept", { concept: "concepts/order-intake.md" }));
  await expect(view.getByRole("img", { name: /1 Document only/ })).toBeVisible();
  await view
    .getByRole("link", { name: /Browse 1 assertion for Order Intake/ })
    .first()
    .click();
  const row = view.getByRole("row").filter({ hasText: "Failed MCP retries" });
  await expect(row).toContainText("Document only");
  await view.getByRole("button", { name: /Sources \/ citation state/ }).click();
  await expect(page).toHaveURL(/sort=sources-asc/);
  await expect(row).toContainText("1 source link");
  expect(reads.join(" ")).not.toMatch(/\bcontent\b|\bconflictRegistry\b/);

  await page.goto(list("assertion", { find: "silently dropped" }));
  await expect(row).toContainText("Document only");
  expect(reads.join(" ")).toMatch(/\bcontent\b/);
});
