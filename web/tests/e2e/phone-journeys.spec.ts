import { expect, test } from "./fixtures";
import { lastValue, openRecord, recordFragments } from "./workspaceView";

test.use({
  hasTouch: true,
  isMobile: true,
  viewport: { width: 390, height: 664 },
});

test("Back dismisses note context before leaving a deep link", async ({ page }) => {
  await page.goto("/graphql");
  await page.goto("/notes?note=notes%2Fspecs%2Fsearch-rewrite.md");
  const title = page.getByRole("article").getByRole("heading", { name: "Search Rewrite" });
  await expect(title).toBeVisible();
  const note = page.url();
  const show = page.getByRole("button", { name: "Show right pane" });
  await show.tap();
  await expect(page.locator("#notes-right-pane")).toBeVisible();
  await page.goBack();
  await expect(page).toHaveURL(note);
  await expect(title).toBeVisible();
  await expect(show).toBeFocused();
  await page.goBack();
  await expect(page).toHaveURL(/\/graphql$/);
});

test("a deep-linked note gets the phone width through rotation", async ({ page }) => {
  await page.goto("/notes?note=notes%2Fspecs%2Fsearch-rewrite.md");
  const title = page.getByRole("article").getByRole("heading", { name: "Search Rewrite" });

  for (const [width, height] of [
    [320, 568],
    [844, 390],
    [430, 932],
  ]) {
    await page.setViewportSize({ width, height });
    await expect(title).toBeVisible();
    await expect
      .poll(() => page.locator(".notes-shell__frame").evaluate((el) => el.clientWidth))
      .toBeGreaterThan(width * 0.9);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
  }
});

test("pinning a collection stays inside navigation", async ({ page }) => {
  await page.goto("/notes");
  await page.getByRole("button", { name: "Show sidebar" }).tap();
  const drawer = page.getByRole("dialog", { name: "Navigation" });
  // Groups start closed on a page outside them.
  await drawer
    .getByRole("button", { name: /^Expand / })
    .first()
    .tap();
  const pin = drawer.getByRole("button", { name: /^Pin / }).first();
  await expect(pin).toHaveCSS("opacity", "1");
  const label = await pin.getAttribute("aria-label");
  await pin.tap();

  const undo = drawer
    .getByRole("button", { name: "Unpin " + label?.slice(4), exact: true })
    .first();

  await undo.tap();
  await expect(pin).toBeVisible();
});

test("a record opened from its note's list returns to that list on Back", async ({ page }) => {
  await page.goto("/graphql");
  const [fragment] = await recordFragments(page.request);
  await page.goto(`/notes?note=notes%2Fmeetings%2Fsprint-planning.md#${fragment}`);
  const title = page.locator(".record-page .rz-leaf-title");
  await page.locator(".record-page .rz-leaf-back").tap();
  const list = page.getByRole("table", { name: "Records in Sprint Planning" });
  await list.getByRole("button", { name: "Confirm launch notes" }).tap();
  await expect(title).toHaveText("Confirm launch notes");
  await expect(list).toBeHidden();

  await page.goBack();
  await expect(list).toBeVisible();
  await expect(title).toBeHidden();
  await page.goForward();
  await expect(title).toHaveText("Confirm launch notes");
  await expect(title).toBeVisible();
  await page.goBack();
  await page.goBack();
  await expect(page).toHaveURL(/\/graphql$/);
});

test("a table selection opens its record over the list, and Back returns", async ({ page }) => {
  await page.goto("/notes/tv-work-item");
  await page
    .getByRole("toolbar", { name: "Workspace view" })
    .getByRole("button", { name: "Table", exact: true })
    .tap();

  const row = page.locator(".configured-view__row").filter({ hasText: "Anchor chain inspection" });

  await lastValue(row).tap();
  const heading = openRecord(page).getByRole("heading", { name: "Anchor chain inspection" });
  await expect(heading).toBeVisible();
  await expect(row).toBeHidden();
  // The browser's Back and the page's own both return to the list.
  await page.goBack();
  await expect(row).toBeVisible();
  await lastValue(row).tap();
  await expect(heading).toBeVisible();
  await page.getByRole("button", { name: "Back to list" }).tap();
  await expect(row).toBeVisible();
});
