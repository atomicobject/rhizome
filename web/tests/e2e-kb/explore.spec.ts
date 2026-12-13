import { expect, test } from "@playwright/test";
import { area, content } from "./kb";

test.use({ viewport: { width: 1220, height: 950 }, reducedMotion: "reduce" });

test("Boards locks horizontal pan at fit and keeps a smaller board inside the frame", async ({
  page,
}) => {
  await page.goto(area("explore"));
  const view = content(page);
  const stage = view.locator(".kbb-stage");
  const world = view.locator(".kbb-world");
  await expect(world).toBeVisible();
  const frame = (await stage.boundingBox())!;

  const pan = async (deltaX: number) => {
    await stage.dispatchEvent("wheel", { deltaX, cancelable: true });
    await stage.evaluate(
      () =>
        new Promise<void>((resolve) =>
          requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
        ),
    );

    return (await world.boundingBox())!;
  };

  const fit = (await world.boundingBox())!;
  expect((await pan(800)).x).toBeCloseTo(fit.x, 0);
  await view.getByRole("button", { name: "Zoom out" }).click();
  await expect.poll(async () => (await world.boundingBox())!.width).toBeLessThan(fit.width);
  const left = await pan(1000);
  const right = await pan(-1000);
  expect(left.x).toBeGreaterThanOrEqual(frame.x);
  expect(right.x).toBeGreaterThan(left.x);
  expect(right.x + right.width).toBeLessThanOrEqual(frame.x + frame.width + 1);
  await view.getByRole("button", { name: "Zoom in" }).dblclick();
  await expect.poll(async () => (await world.boundingBox())!.width).toBeGreaterThan(frame.width);
  expect((await pan(800)).x).toBeLessThan((await pan(-800)).x);
});

test("Product stays in place across Explore tabs with long product names", async ({ page }) => {
  await page.route("**/api/v1/graphql", async (route) => {
    if (!route.request().postDataJSON().query.includes("area(first:")) return route.continue();
    const response = await route.fetch();
    const json = await response.json();

    for (const topic of json.data.concept)
      topic.products = [
        "*",
        "Operations Review",
        "Reporting Assistant",
        "Reporting Platform",
        "Order Matching",
      ];
    await route.fulfill({ response, json });
  });
  await page.goto(area("explore"));
  const view = content(page);
  const option = view.getByText("Order Matching", { exact: true });
  await expect(option).toBeVisible();
  const boards = (await option.boundingBox())!;

  for (const name of ["Atlas", "Strata", "Structure"]) {
    const tab = view.getByRole("tab", { name });
    await tab.click();
    await expect(tab).toHaveAttribute("aria-selected", "true");
    await expect(option).toBeVisible();
    const position = (await option.boundingBox())!;
    expect(position.y, name).toBeCloseTo(boards.y, 0);
    expect(position.x, name).toBeCloseTo(boards.x, 0);
  }
});

for (const { scenario, pinches, covered } of [
  { scenario: "Region after two Zoom in presses", pinches: 0, covered: false },
  { scenario: "regional browsing", pinches: 1, covered: false },
  { scenario: "a close city", pinches: 2, covered: false },
  { scenario: "a city behind the card", pinches: 2, covered: true },
]) {
  test(`the first Atlas card preserves zoom for ${scenario}`, async ({ page }) => {
    await page.goto(area("explore", { mode: "atlas" }));
    const view = content(page);
    const city = view.locator('.atlas-city[data-sel="city:concepts/account.md"] > circle').first();
    await expect(city).toBeVisible();

    const map = view.locator(".atlas-map");
    const frame = (await map.boundingBox())!;

    if (!pinches) {
      const initial = (await city.boundingBox())!;
      await map.dispatchEvent("wheel", {
        deltaX: initial.x + initial.width / 2 - (frame.x + frame.width / 2),
        cancelable: true,
      });
      const zoom = view.getByRole("button", { name: "Zoom in" });
      await zoom.click();
      await zoom.click();
      await expect(view.getByText("Region", { exact: true })).toBeVisible();
    }

    for (let i = 0; i < pinches; i++) {
      await city.evaluate((el) => {
        const r = el.getBoundingClientRect();
        el.dispatchEvent(
          new WheelEvent("wheel", {
            clientX: r.x + r.width / 2,
            clientY: r.y + r.height / 2,
            ctrlKey: true,
            deltaY: -160,
            bubbles: true,
            cancelable: true,
          }),
        );
      });
    }

    const zoomed = (await city.boundingBox())!;
    const targetX = frame.x + frame.width * (covered ? 0.8 : 0.3);
    await map.dispatchEvent("wheel", {
      deltaX: zoomed.x + zoomed.width / 2 - targetX,
      cancelable: true,
    });
    await expect
      .poll(async () => {
        const box = (await city.boundingBox())!;

        return box.x + box.width / 2;
      })
      .toBeCloseTo(targetX, 0);
    const close = (await city.boundingBox())!;

    if (pinches) expect(close.width).toBeGreaterThan(50);
    await page.mouse.click(close.x + close.width / 2, close.y + close.height / 2);
    await expect(view.locator(".atlas-head")).toContainText(/Account/i);
    const selected = (await city.boundingBox())!;
    expect(selected.width).toBeCloseTo(close.width, 0);
    const panel = (await view.locator(".atlas-panel").boundingBox())!;

    if (covered) {
      expect(close.x + close.width / 2).toBeGreaterThan(panel.x);
      expect(selected.x + selected.width / 2).toBeLessThan(panel.x);
    } else {
      expect(selected.x).toBeCloseTo(close.x, 0);
    }

    expect(selected.y).toBeCloseTo(close.y, 0);
  });
}

test("an Atlas city opens closer from the overview", async ({ page }) => {
  await page.goto(area("explore", { mode: "atlas" }));
  const view = content(page);
  const city = view.locator('.atlas-city[data-sel="city:concepts/account.md"] > circle').first();
  await expect(city).toBeVisible();
  const overview = (await city.boundingBox())!;
  await page.mouse.click(overview.x + overview.width / 2, overview.y + overview.height / 2);
  await expect(view.locator(".atlas-head")).toContainText(/Account/i);
  await expect.poll(async () => (await city.boundingBox())!.width).toBeGreaterThan(overview.width);
});

test("expanding the narrow Field guide reveals the selected city without zooming out", async ({
  page,
}) => {
  await page.setViewportSize({ width: 920, height: 950 });
  await page.goto(area("explore", { mode: "atlas" }));
  const view = content(page);
  const city = view.locator('.atlas-city[data-sel="city:concepts/account.md"] > circle').first();
  await expect(city).toBeVisible();
  const marker = (await city.boundingBox())!;
  await page.mouse.click(marker.x + marker.width / 2, marker.y + marker.height / 2);
  const handle = view.locator(".atlas-sheet-handle");
  await expect(handle).toContainText(/Account/i);
  await expect.poll(async () => (await city.boundingBox())!.width).toBeGreaterThan(marker.width);
  const before = (await city.boundingBox())!;
  await handle.click();
  await expect(handle).toHaveAttribute("aria-expanded", "true");
  const top = (await handle.boundingBox())!.y;
  expect(before.y + before.height / 2).toBeGreaterThan(top);
  await expect
    .poll(async () => {
      const after = (await city.boundingBox())!;

      return after.y + after.height / 2;
    })
    .toBeLessThan(top);
  expect((await city.boundingBox())!.width).toBeCloseTo(before.width, 0);
});
