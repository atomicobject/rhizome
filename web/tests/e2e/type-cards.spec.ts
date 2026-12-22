import { expect, test } from "./fixtures";
import { chooseView, expectViewSettled, openViewOptions, recordTitle } from "./workspaceView";

test("cards keep their top gap while a background refresh is pending", async ({ page }) => {
  await page.goto("/notes/tv-work-item");
  await chooseView(page, "Cards");
  await expectViewSettled(page);
  await openViewOptions(page);
  await page.getByRole("combobox", { name: "Group by" }).selectOption("");
  await expectViewSettled(page);

  // From the page header to the first card.
  const topGap = async () => {
    const header = await page.locator(".view-header:visible").boundingBox();
    const card = await page.locator(".configured-card").first().boundingBox();

    return Math.round(card!.y - header!.y - header!.height);
  };

  const gap = await topGap();
  expect(gap).toBeGreaterThan(8);

  let release = () => {};

  const pending = new Promise<void>((resolve) => {
    release = resolve;
  });

  await page.route("**/api/v1/views/*/execute", async (route) => {
    await pending;
    await route.continue();
  });

  try {
    await openViewOptions(page);
    await page.getByRole("button", { name: "Refresh view", exact: true }).click();
    await expect(page.locator(".configured-view:visible")).toHaveAttribute("aria-busy", "true");
    expect(await topGap()).toBe(gap);
  } finally {
    release();
  }

  await expectViewSettled(page);
  expect(await topGap()).toBe(gap);
});

test("cards wrap their titles whole, clamp a long summary, and line up in rows", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/notes/tv-work-item");
  await chooseView(page, "Cards");
  await expectViewSettled(page);
  const cards = page.locator(".configured-card");

  const long = cards.filter({ hasText: "Crane rail alignment along the northern harbor" });
  await expect(long).toBeVisible();

  const title = await recordTitle(long).evaluate((element) => ({
    whole: element.scrollHeight <= element.clientHeight + 1,
    lines: Math.round(
      element.getBoundingClientRect().height /
        Number.parseFloat(getComputedStyle(element).lineHeight),
    ),
  }));

  expect(title.whole).toBe(true);
  expect(title.lines).toBeGreaterThan(1);

  // The title and its summary share one budget of lines, so neither pushes the foot down.
  const text = await long.locator(".configured-card__text").evaluate((element) => {
    const summary = element.querySelector("p");

    if (!summary) throw new Error("Missing summary");
    const before = element.getBoundingClientRect().height;
    summary.textContent = "Inspect every chain and rail before the storm starts. ".repeat(12);

    return {
      before,
      after: element.getBoundingClientRect().height,
      clamp: Number(getComputedStyle(element).webkitLineClamp),
      overflows: element.scrollHeight > element.clientHeight,
    };
  });

  expect(text.clamp).toBeGreaterThan(1);
  expect(text.overflows).toBe(true);
  expect(text.after).toBe(text.before);

  // Cards that start level end level, whatever each one holds.
  const boxes = await cards.evaluateAll((all) =>
    all.map((card) => {
      const { top, height } = card.getBoundingClientRect();

      return { top: Math.round(top), height: Math.round(height) };
    }),
  );

  const heightsAt = new Map<number, number[]>();

  for (const { top, height } of boxes) heightsAt.set(top, [...(heightsAt.get(top) ?? []), height]);

  expect([...heightsAt.values()].some((row) => row.length > 1)).toBe(true);

  for (const row of heightsAt.values()) expect(new Set(row).size).toBe(1);

  if (process.env.RHIZOME_CARDS_SCREENSHOT) {
    await page.screenshot({ path: process.env.RHIZOME_CARDS_SCREENSHOT, fullPage: true });
  }
});
