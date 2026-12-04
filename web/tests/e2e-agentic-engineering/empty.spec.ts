import { expect, test } from "@playwright/test";
import { area, capture, content, home, panel, requestText } from "./helpers";

for (const colorScheme of ["light", "dark"] as const) {
  test.describe(colorScheme, () => {
    test.use({ colorScheme });

    test("a new project starts from one request to write the first spec", async ({
      page,
      context,
    }, info) => {
      await context.grantPermissions(["clipboard-read", "clipboard-write"]);
      await page.goto(home);
      const start = content(page).getByRole("region", { name: "Start" });
      await expect(start.getByRole("heading", { name: "No specs or efforts yet" })).toBeVisible();
      await expect(start.getByText("Write the first spec")).toBeVisible();
      expect(await requestText(page, start)).toContain("specify");
      await expect(content(page).getByRole("region", { name: "Needs you" })).toHaveCount(0);
      await panel(page).getByText("Browse", { exact: true }).click();
      await expect(panel(page).getByRole("button", { name: /^Specs\s*0$/ })).toBeVisible();
      await capture(page, info, "empty-home");
    });

    test("each area says what it will hold instead of empty tabs", async ({ page }, info) => {
      for (const [id, text] of [
        ["work", /^No efforts yet\./],
        ["specs", /^No specs yet\./],
        ["decisions", /^No decisions are recorded yet\./],
        ["upkeep", /^No stories or efforts are recorded yet/],
      ] as const) {
        await page.goto(area(id));
        await expect(content(page).getByText(text)).toBeVisible();
        await expect(content(page).getByRole("tablist")).toHaveCount(0);
        await capture(page, info, `empty-${id}`);
      }
    });
  });
}
