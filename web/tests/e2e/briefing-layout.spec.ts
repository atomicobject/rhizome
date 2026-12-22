import { expect, test } from "./fixtures";
import { chooseView } from "./workspaceView";

test("Briefing stays readable on wide and narrow screens while Table and Cards fill the workspace", async ({
  page,
}) => {
  await page.setViewportSize({ width: 2400, height: 1000 });
  await page.goto("/notes/tv-guide");
  await chooseView(page, "Briefing");
  const frame = page.frameLocator("iframe.experience-frame[data-shown]");
  const list = frame.getByRole("table", { name: "Field guides briefing" });
  const leaf = frame.getByRole("region", { name: "Open record" });
  await expect(list).toBeVisible();

  const scrolls = () =>
    frame.locator("html").evaluate((html) => html.scrollWidth > html.clientWidth);

  // Wide: the open record sits beside the list, its text at a reading measure.
  await expect(leaf).toBeVisible();
  const [listBox, leafBox] = [await list.boundingBox(), await leaf.boundingBox()];
  expect(leafBox!.x).toBeGreaterThanOrEqual(listBox!.x + listBox!.width - 1);
  const finding = await leaf.getByText(/does not exist\./).boundingBox();
  expect(finding!.width).toBeLessThan(760);
  expect(await scrolls()).toBe(false);

  // Narrow: the list has the window until a row opens, and Back returns to it.
  await page.setViewportSize({ width: 800, height: 1000 });
  await expect(leaf).toBeHidden();
  expect(await scrolls()).toBe(false);
  await list.getByRole("link", { name: "Mooring knots" }).click();
  await expect(leaf.getByRole("heading", { name: "Mooring knots" })).toBeVisible();
  await expect(list).toBeHidden();
  expect(await scrolls()).toBe(false);
  await frame.getByRole("button", { name: "Back to list" }).click();
  await expect(list).toBeVisible();

  await page.setViewportSize({ width: 2400, height: 1000 });

  for (const [view, selector] of [
    ["Table", ".configured-view__table-wrap"],
    ["Cards", ".configured-view__cards"],
  ]) {
    await chooseView(page, view);
    const content = page.locator(selector);
    await expect(content).toBeVisible();

    const geometry = await content.evaluate((element) => ({
      width: element.getBoundingClientRect().width,
      available: element.closest(".configured-view")!.getBoundingClientRect().width,
    }));

    expect(geometry.width).toBeGreaterThan(1400);
    expect(geometry.width).toBeCloseTo(geometry.available, 0);
  }
});
