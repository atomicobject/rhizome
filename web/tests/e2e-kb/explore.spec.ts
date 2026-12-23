import { expect, test, type Page } from "@playwright/test";
import { area, content, tab } from "./kb";

test.use({ viewport: { width: 1220, height: 950 }, reducedMotion: "reduce" });

/** The Boards canvas, with its frame and its board measured on screen after a scroll settles. */
const boards = (page: Page) => {
  const view = content(page);
  const stage = view.locator(".kbb-stage");
  const world = view.locator(".kbb-world");
  const box = async () => (await world.boundingBox())!;

  return {
    view,
    world,
    box,
    frame: async () => (await stage.boundingBox())!,
    scroll: async (deltaX: number, deltaY = 0) => {
      await stage.dispatchEvent("wheel", { deltaX, deltaY, cancelable: true });
      await stage.evaluate(
        () =>
          new Promise<void>((resolve) =>
            requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
          ),
      );

      return box();
    },
    /** How many columns the board has. */
    columns: () =>
      world
        .locator(".kbb-unit")
        .evaluateAll(
          (els) => new Set(els.map((el) => Math.round(el.getBoundingClientRect().x))).size,
        ),
  };
};

test("Boards keeps a board narrower than its frame centred, and scrolls a wider one sideways", async ({
  page,
}) => {
  await page.goto(area("explore"));
  const { view, world, box, frame: frameOf, scroll } = boards(page);
  await expect(world).toBeVisible();
  const frame = await frameOf();
  const centre = frame.x + frame.width / 2;

  const fit = await box();
  expect((await scroll(800)).x).toBeCloseTo(fit.x, 0);
  await view.getByRole("button", { name: "Zoom out" }).click();
  await expect.poll(async () => (await box()).width).toBeLessThan(fit.width);

  for (const dx of [1000, -1000]) {
    const at = await scroll(dx);
    expect(Math.abs(at.x + at.width / 2 - centre)).toBeLessThan(1);
  }

  await view.getByRole("button", { name: "Zoom in" }).dblclick();
  await expect.poll(async () => (await box()).width).toBeGreaterThan(frame.width);
  expect((await scroll(800)).x).toBeLessThan((await scroll(-800)).x);
});

test("Boards shows every column whole when the window changes width after a scroll", async ({
  page,
}) => {
  // Short enough that the board scrolls.
  await page.setViewportSize({ width: 1220, height: 520 });
  await page.goto(area("explore"));
  const { view, world, box, frame: frameOf, scroll, columns } = boards(page);
  await expect(world).toBeVisible();
  const top = (await box()).y;
  const before = await columns();
  expect((await scroll(0, 200)).y).toBeLessThan(top);

  await page.setViewportSize({ width: 1900, height: 520 });
  await expect.poll(columns).toBeGreaterThan(before);
  const frame = await frameOf();
  const wide = await box();
  expect(wide.x).toBeGreaterThanOrEqual(frame.x);
  expect(wide.x + wide.width).toBeLessThanOrEqual(frame.x + frame.width + 1);

  // Zoomed in, a wider window shows more of the same columns instead of adding one off screen.
  await page.setViewportSize({ width: 1220, height: 520 });
  await expect.poll(columns).toBe(before);
  await view.getByRole("button", { name: "Zoom in" }).dblclick();
  await expect.poll(async () => (await box()).width).toBeGreaterThan(frame.width);
  const zoomed = (await box()).width;
  await page.setViewportSize({ width: 1900, height: 520 });
  await expect.poll(async () => (await frameOf()).width).toBeCloseTo(frame.width, 0);
  expect(await columns()).toBe(before);
  expect((await box()).width).toBeCloseTo(zoomed, 0);

  // Fitting the board again lays it out for the window it is in.
  await view.getByRole("button", { name: /fit/i }).click();
  await expect.poll(columns).toBeGreaterThan(before);
  await expect.poll(async () => (await box()).width).toBeCloseTo(wide.width, 0);
});

test("Boards adds and drops columns with the window while zoomed out", async ({ page }) => {
  await page.setViewportSize({ width: 1220, height: 520 });
  await page.goto(area("explore"));
  const { view, world, box, frame: frameOf, columns } = boards(page);
  await expect(world).toBeVisible();
  const before = await columns();
  const fit = (await box()).width;
  await view.getByRole("button", { name: "Zoom out" }).click();
  await expect.poll(async () => (await box()).width).toBeLessThan(fit);
  const out = (await box()).width;

  await page.setViewportSize({ width: 1900, height: 520 });
  await expect.poll(columns).toBeGreaterThan(before);
  const frame = await frameOf();
  const wide = await box();
  expect(wide.width).toBeLessThan(frame.width * 0.9);
  expect(Math.abs(wide.x + wide.width / 2 - frame.x - frame.width / 2)).toBeLessThan(1);

  await page.setViewportSize({ width: 1220, height: 520 });
  await expect.poll(columns).toBe(before);
  await expect.poll(async () => (await box()).width).toBeCloseTo(out, 0);
});

test("Boards stays whole when a zoomed board comes to fit a wide window that then narrows", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1220, height: 520 });
  await page.goto(area("explore"));
  const { view, world, box, frame, columns } = boards(page);
  await expect(world).toBeVisible();
  const before = await columns();
  const narrow = (await frame()).width;
  await view.getByRole("button", { name: "Zoom in" }).click();
  await expect.poll(async () => (await box()).width).toBeGreaterThan(narrow);

  await page.setViewportSize({ width: 2000, height: 520 });
  await expect.poll(columns).toBeGreaterThan(before);
  await page.setViewportSize({ width: 1300, height: 520 });
  await expect.poll(async () => (await frame()).width).toBeLessThan(narrow + 100);
  await expect.poll(async () => (await box()).width).toBeLessThanOrEqual((await frame()).width);
});

test("Boards never zooms out on a zoom in after the window narrows", async ({ page }) => {
  await page.setViewportSize({ width: 1700, height: 520 });
  await page.goto(area("explore"));
  const { view, world, box, frame } = boards(page);
  await expect(world).toBeVisible();
  const wide = (await frame()).width;
  const zoomIn = view.getByRole("button", { name: "Zoom in" });

  for (let i = 0; i < 12 && (await zoomIn.isEnabled()); i++) await zoomIn.click();
  await page.setViewportSize({ width: 1000, height: 520 });
  await expect.poll(async () => (await frame()).width).toBeLessThan(wide);
  const before = (await box()).width;
  await view.locator(".kbb-stage").dispatchEvent("wheel", {
    deltaY: -1,
    ctrlKey: true,
    cancelable: true,
  });
  await expect.poll(async () => (await box()).width).toBeGreaterThanOrEqual(before - 1);
});

test("Boards opens at the fit after a phone's width, whatever width it returns to", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1400, height: 700 });
  await page.goto(area("explore"));
  const { view, world, box, frame } = boards(page);
  await expect(world).toBeVisible();

  for (const phone of [390, 620]) {
    await page.setViewportSize({ width: 1400, height: 700 });
    await view.getByRole("button", { name: "Zoom in" }).click();
    await expect.poll(async () => (await box()).width).toBeGreaterThan((await frame()).width);
    await page.setViewportSize({ width: phone, height: 700 });
    await expect(view.locator(".kbb-stage[data-native]")).toBeVisible();
    await page.setViewportSize({ width: 1000, height: 700 });
    await expect(view.locator(".kbb-stage[data-native]")).toHaveCount(0);
    await expect
      .poll(async () => Math.abs((await box()).width - ((await frame()).width - 24)))
      .toBeLessThan(2);
  }
});

test("Boards never enlarges its cards on a zoom out that changes its columns", async ({ page }) => {
  await page.setViewportSize({ width: 1400, height: 700 });
  await page.goto(area("explore"));
  const { view, world, columns } = boards(page);
  await expect(world).toBeVisible();
  const before = await columns();
  const card = async () => (await world.locator(".kbb-unit").first().boundingBox())!.width;
  await view.getByRole("button", { name: "Zoom in" }).click();
  await page.setViewportSize({ width: 1190, height: 700 });
  const zoomOut = view.getByRole("button", { name: "Zoom out" });
  await zoomOut.click();
  const last = await card();
  await zoomOut.click();
  await expect.poll(columns).toBeLessThan(before);
  expect(await card()).toBeCloseTo(last / 1.4, 0);
});

test("Boards keeps its zoom relative to the fit after a hold ends with the same columns", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1372, height: 700 });
  await page.goto(area("explore"));
  const { view, world, box, frame, columns } = boards(page);
  await expect(world).toBeVisible();
  const before = await columns();
  const relative = async () => (await box()).width / ((await frame()).width - 24);
  await view.getByRole("button", { name: "Zoom in" }).click();
  await page.setViewportSize({ width: 1592, height: 700 });
  await expect.poll(async () => (await frame()).width).toBeGreaterThan(1300);
  await view.getByRole("button", { name: "Zoom out" }).click();
  await expect.poll(relative).toBeLessThan(0.9);
  expect(await columns()).toBe(before);
  const zoom = await relative();
  await page.setViewportSize({ width: 1372, height: 700 });
  await expect.poll(async () => (await frame()).width).toBeLessThan(1200);
  await expect.poll(relative).toBeCloseTo(zoom, 2);
});

test("Boards starts at the top after a phone's column was scrolled", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 500 });
  await page.goto(area("explore"));
  const { view, world, box, frame } = boards(page);
  await expect(world).toBeVisible();
  const scroller = view.locator(".kbb-scroll");
  await scroller.evaluate((el) => el.scrollTo(0, 300));
  expect(await scroller.evaluate((el) => el.scrollTop)).toBeGreaterThan(0);
  await page.setViewportSize({ width: 1220, height: 500 });
  await expect(view.locator(".kbb-stage[data-native]")).toHaveCount(0);
  await expect.poll(async () => (await box()).y - (await frame()).y).toBeCloseTo(52, 0);
});

test("Boards finishes a zoom at once when the window's width changes under it", async ({
  page,
}) => {
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await page.goto(area("explore"));
  const { view, world, box, frame } = boards(page);
  await expect(world).toBeVisible();
  // No animation frame ever arrives, so the zoom stays in flight until something ends it.
  await view.locator("body").evaluate(() => {
    window.requestAnimationFrame = () => 1;
  });
  const fit = (await box()).width;
  await view.getByRole("button", { name: "Zoom out" }).click();
  expect((await box()).width).toBeCloseTo(fit, 0);
  await page.setViewportSize({ width: 1180, height: 950 });
  await expect
    .poll(async () => (await box()).width / ((await frame()).width - 24))
    .toBeCloseTo(1 / 1.4, 2);
});

test("Boards keeps its columns and scale when only the window's height changes", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1500, height: 520 });
  await page.goto(area("explore"));
  const { world, box, frame, columns } = boards(page);
  await expect(world).toBeVisible();
  const before = { columns: await columns(), width: (await box()).width };
  const short = (await frame()).height;

  await page.setViewportSize({ width: 1500, height: 1400 });
  await expect.poll(async () => (await frame()).height).toBeGreaterThan(short + 500);
  expect({ columns: await columns(), width: (await box()).width }).toEqual(before);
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
  const product = content(page).getByRole("combobox", { name: "Product" });
  await expect(product).toContainText("Order Matching");
  const boards = (await product.boundingBox())!;

  for (const name of ["Atlas", "Strata", "Structure"]) {
    await tab(page, name).click();
    await expect(tab(page, name)).toHaveAttribute("aria-selected", "true");
    await expect(product).toBeVisible();
    const position = (await product.boundingBox())!;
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
