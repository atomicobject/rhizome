import { expect, test } from "./fixtures";
import { chooseView } from "./workspaceView";

test("Briefing, Table and Cards stay readable on wide and narrow screens", async ({ page }) => {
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
    ["Table", ".configured-view__list"],
    ["Cards", ".configured-view__cards"],
  ]) {
    await chooseView(page, view);
    const content = page.locator(selector);
    await expect(content).toBeVisible();

    // The list starts under the page's title, and its record ends under the header's tools.
    const geometry = await content.evaluate((element) => {
      const box = (part: Element | null) => part!.getBoundingClientRect();
      const header = document.querySelector(".view-header")!;
      const left = box(element.querySelector(".rz-card, .rz-row .rz-gutter-mark")).left;
      const right = box(element.querySelector(".collection-leaf .rz-leaf-title")).right;

      return {
        width: right - left,
        before: Math.abs(left - box(header.querySelector("h2")).left),
        after: Math.abs(right - box(header.querySelector(".view-header__end")).right),
      };
    });

    expect(geometry.width).toBeLessThanOrEqual(1360);
    expect(geometry.width).toBeGreaterThan(1200);
    expect(geometry.before).toBeLessThanOrEqual(4);
    expect(geometry.after).toBeLessThanOrEqual(16);
  }
});
