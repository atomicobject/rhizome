import { expect, test } from "@playwright/test";
import { HOME, area, content, overflows } from "./kb";

test("Home browses filed and unfiled topics without fetching the visual outline or decision details", async ({
  page,
}) => {
  const reads: string[] = [];
  page.on("request", (request) => {
    if (request.url().includes("/graphql") && request.method() === "POST")
      reads.push(request.postDataJSON().query);
  });
  await page.goto(HOME);
  const view = content(page);
  const sidebar = page.getByRole("navigation", { name: "Knowledge Base", exact: true });
  await expect(sidebar.getByRole("button").first()).toHaveAccessibleName("Explore");
  await expect(sidebar.getByText("Experimental")).toHaveCount(0);
  await expect(view.getByRole("heading", { name: "Orders", exact: true })).toBeVisible();
  await expect(view.getByRole("heading", { name: "Intake", exact: true })).toBeVisible();
  await expect(view.getByText("Intake pipeline across web UI and MCP server")).toBeVisible();
  expect(reads.some((q) => q.includes("area(first:"))).toBe(true);
  expect(reads.join(" ")).not.toMatch(/groupCounts|\bcontent\b|\bnodes\s*\(|\bkbItem\b/);
  const firstReads = reads.length;
  await view.getByRole("button", { name: "1 claim in Order Intake" }).click();
  await expect(view.getByText("Example claims", { exact: true })).toBeVisible();
  await expect(view.getByRole("link", { name: /Failed MCP retries/ })).toBeVisible();
  await view.getByRole("button", { name: /Other topics/ }).click();
  await expect(view.getByText("Billing account owning intake orders")).toBeVisible();
  await expect(view.getByRole("link", { name: "Open in Boards" })).toHaveCount(0);
  await view.getByRole("searchbox", { name: "Find a topic" }).fill("pipeline");
  await expect(view.getByRole("heading", { name: "Orders", exact: true })).toBeVisible();
  expect(reads.length).toBe(firstReads);
  expect(await overflows(page)).toBe(false);
  await view.getByRole("link", { name: "Open in Boards" }).click();
  await expect(view.getByRole("tab", { name: "Boards" })).toHaveAttribute("aria-selected", "true");
  await expect(page).toHaveURL(/board=a%3Aareas%2Forders.md/i);
  await view.getByRole("tab", { name: "Atlas" }).click();
  await expect(page).toHaveURL(/area=areas%2Forders.md/i);
  await expect(view.locator(".atlas-head")).toContainText("Orders");
  await page.goBack();
  await expect(view.getByRole("tab", { name: "Boards" })).toHaveAttribute("aria-selected", "true");
});

test("the four standalone canvas URLs still open", async ({ page }) => {
  for (const [id, selector] of Object.entries({
    boards: ".kbb-page",
    atlas: ".atlas",
    strata: ".st-page",
    structure: ".ks-page",
  })) {
    await page.goto(area(id));
    await expect(content(page).locator(selector)).toBeVisible();
  }
});
