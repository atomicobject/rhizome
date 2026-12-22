import { expect, test, type Page } from "./fixtures";

// The shared shell on a phone (SPEC-0152 US1): a drawer for navigation, one
// row of 44px controls, full-screen overlays, and Back closing an overlay
// before it leaves the page.

test.use({ viewport: { width: 390, height: 664 }, hasTouch: true });

const drawer = (page: Page) => page.getByRole("dialog", { name: "Navigation" });

const openDrawer = (page: Page) => page.getByRole("button", { name: "Show sidebar" }).tap();

const NOTE = "/notes?note=notes%2Ftask-flow.md";

/** The note body's scroll offset, in whichever element of the active tab scrolls. */
const readingPosition = (page: Page) =>
  page.evaluate(() => {
    const panel = document.querySelector(".notes-shell__panel.is-active");

    return Math.max(
      0,
      ...[panel, ...(panel?.querySelectorAll("*") ?? [])].map((element) => element?.scrollTop ?? 0),
    );
  });

test("gives the content the whole width and opens navigation as a drawer", async ({ page }) => {
  await page.goto("/notes");
  const content = page.locator(".notes-shell__frame");
  await expect(content).toBeVisible();
  await expect(drawer(page)).toBeHidden();
  expect((await content.boundingBox())?.width).toBe(390);

  await openDrawer(page);
  await expect(drawer(page)).toBeVisible();
  await expect(drawer(page)).toBeFocused();

  // Expanding a group keeps the drawer; choosing a destination closes it.
  await drawer(page).getByRole("button", { name: "Expand E2E Contacts" }).tap();
  await expect(drawer(page)).toBeVisible();
  await drawer(page).getByRole("button", { name: "Recently changed" }).tap();
  await expect(drawer(page)).toBeHidden();
  await expect(page).toHaveURL(/home=recent/);
  await expect(page.getByRole("button", { name: "Show sidebar" })).toBeFocused();

  // The drawer's history entry went with it: one Back returns to Home.
  await page.goBack();
  await expect(page).toHaveURL(/\/notes$/);
});

test("keeps the page title readable with reduced motion", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto("/notes");
  const row = page.locator(".view-header__title-row");
  // The header measures itself for its layout, so a stale measurement would leave the title no room.
  await expect(row).toHaveAttribute("data-fit", "wrap");
  await expect(
    page.getByRole("table", { name: "Home" }).locator(".rz-row-title").first(),
  ).toBeVisible();
  const title = row.getByRole("heading", { level: 2 });
  expect(await title.evaluate((node) => node.clientWidth >= Math.min(node.scrollWidth, 100))).toBe(
    true,
  );
});

test("opens a row of Home over the list, and Back returns to the list", async ({ page }) => {
  await page.goto("/notes");
  const list = page.getByRole("table", { name: "Home" });
  const leaf = page.getByRole("region", { name: "Open record" });
  const row = list.locator(".rz-row-title").first();
  await expect(row).toBeVisible();
  // Until the reader picks a row, the list has the page.
  await expect(leaf).toBeHidden();

  await row.tap();
  await expect(leaf).toBeVisible();
  await expect(list).toBeHidden();
  const width = await page.evaluate(() => document.documentElement.scrollWidth);
  expect(width).toBeLessThanOrEqual(390);

  await page.goBack();
  await expect(list).toBeVisible();
  await expect(leaf).toBeHidden();
});

test("closes the drawer from its button, the scrim, Escape, and Back", async ({ page }) => {
  await page.goto(NOTE);
  await expect(page.getByRole("tab", { name: /Task Flow/ })).toBeVisible();
  const toggle = page.getByRole("button", { name: "Show sidebar" });

  await openDrawer(page);
  await drawer(page).getByRole("button", { name: "Close navigation" }).tap();
  await expect(drawer(page)).toBeHidden();
  await expect(toggle).toBeFocused();

  await openDrawer(page);
  await expect(drawer(page)).toBeVisible();
  // Beside the drawer, over the note: the tap must not reach the page.
  await page.touchscreen.tap(375, 400);
  await expect(drawer(page)).toBeHidden();
  await expect(page).toHaveURL(/task-flow/);

  await openDrawer(page);
  await expect(drawer(page)).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(drawer(page)).toBeHidden();

  await openDrawer(page);
  await expect(drawer(page)).toBeVisible();
  await page.goBack();
  await expect(drawer(page)).toBeHidden();
  await expect(page).toHaveURL(/task-flow/);
  await expect(page.getByRole("tab", { name: /Task Flow/ })).toHaveAttribute(
    "aria-selected",
    "true",
  );
});

test("Back closes the right pane first and keeps the note and its place", async ({ page }) => {
  await page.goto("/notes");
  await expect(page.locator(".notes-shell__frame")).toBeVisible();

  // Search from the top bar, and open a result.
  await page.getByRole("button", { name: "Search", exact: true }).tap();
  const finder = page.getByRole("dialog", { name: "Find a note or file" });
  await finder.getByRole("combobox").fill("mermaid");
  await finder.getByRole("option", { name: /mermaid-note/ }).tap();
  await expect(finder).toBeHidden();
  await expect(page).toHaveURL(/mermaid-note/);
  await expect(page.getByRole("heading", { name: "Sequence" })).toBeVisible();

  // The diagrams above the heading render late, so it starts on screen.
  await expect
    .poll(async () => {
      await page.getByRole("heading", { name: "Chart colors" }).scrollIntoViewIfNeeded();

      return readingPosition(page);
    })
    .toBeGreaterThan(0);
  const place = await readingPosition(page);

  await page.getByRole("button", { name: "Show right pane" }).tap();
  const pane = page.locator("#notes-right-pane");
  await expect(pane).toBeVisible();
  expect(await pane.boundingBox()).toEqual({ x: 0, y: 0, width: 390, height: 664 });

  await page.goBack();
  await expect(pane).toBeHidden();
  await expect(page).toHaveURL(/mermaid-note/);
  expect(await readingPosition(page)).toBe(place);

  // The pane's entry is gone, so the next Back leaves the note for Home.
  await page.goBack();
  await expect(page).toHaveURL(/\/notes$/);
});

test("a note opened from the drawer returns straight to its source on Back", async ({ page }) => {
  await page.goto(NOTE);
  await expect(page.getByRole("tab", { name: /Task Flow/ })).toBeVisible();

  await openDrawer(page);
  await drawer(page).getByRole("button", { name: "Recently changed" }).tap();
  await expect(page).toHaveURL(/home=recent/);
  await expect(drawer(page)).toBeHidden();

  await page.goBack();
  await expect(page).toHaveURL(/task-flow/);
  await expect(drawer(page)).toBeHidden();
});

test("dismisses the finder and searches all notes from it", async ({ page }) => {
  await page.goto(NOTE);
  await expect(page.getByRole("tab", { name: /Task Flow/ })).toBeVisible();
  const search = page.getByRole("button", { name: "Search", exact: true });
  const finder = page.getByRole("dialog", { name: "Find a note or file" });

  await search.tap();
  await expect(finder.getByRole("combobox")).toBeFocused();
  await finder.getByRole("button", { name: "Close" }).tap();
  await expect(finder).toBeHidden();
  await expect(page).toHaveURL(/task-flow/);

  await search.tap();
  await page.goBack();
  await expect(finder).toBeHidden();
  await expect(page).toHaveURL(/task-flow/);

  await search.tap();
  await finder.getByRole("combobox").fill("typed retrieval");
  await finder.getByRole("button", { name: /Search all notes for/ }).tap();
  await expect(page.getByRole("heading", { name: "Search results" })).toBeVisible();
  await page.goBack();
  await expect(page).toHaveURL(/task-flow/);
});

test("switches sections from the top bar's one menu", async ({ page }) => {
  await page.goto("/notes");
  const primary = page.getByRole("navigation", { name: "Primary" });
  await primary.getByRole("button", { name: "Notes" }).tap();
  await page.getByRole("menuitemradio", { name: "Explorer" }).tap();
  await expect(page).toHaveURL(/\/explorer/);
  await expect(primary.getByRole("button", { name: "Explorer" })).toBeVisible();

  // Every section's sidebar is the same drawer.
  await openDrawer(page);
  await expect(drawer(page).getByRole("complementary", { name: "Vault files" })).toBeVisible();
});

test("keeps the wide window's sidebar choice apart from the drawer", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto("/notes");
  const sidebar = page.locator(".workbench-sidebar");
  await page.getByRole("button", { name: "Hide sidebar" }).click();
  await expect(sidebar).toBeHidden();
  const stored = () => page.evaluate(() => localStorage.getItem("rhizome:workbench:sidebar:v1"));
  const choice = await stored();

  await page.setViewportSize({ width: 390, height: 664 });
  await expect(drawer(page)).toBeHidden();
  await openDrawer(page);
  await expect(drawer(page)).toBeVisible();
  expect(await stored()).toBe(choice);

  // Back at desktop width the drawer is gone and the stored choice holds.
  await page.setViewportSize({ width: 1280, height: 800 });
  await expect(sidebar).toBeHidden();
  await expect(page.locator(".workbench-sidebar__scrim")).toHaveCount(0);
  await page.getByRole("button", { name: "Show sidebar" }).click();
  await expect(sidebar).toBeVisible();

  await page.setViewportSize({ width: 390, height: 664 });
  await expect(drawer(page)).toBeHidden();
  await page.setViewportSize({ width: 1280, height: 800 });
  await expect(sidebar).toBeVisible();
});

for (const [name, viewport] of [
  ["a 320px phone", { width: 320, height: 568 }],
  ["a phone on its side", { width: 844, height: 390 }],
] as const) {
  test(`fits the top bar and drawer on ${name}`, async ({ page }) => {
    await page.setViewportSize(viewport);
    await page.goto(NOTE);
    await expect(page.getByRole("tab", { name: /Task Flow/ })).toBeVisible();

    const undersized = () =>
      page.evaluate(() =>
        [
          ...document.querySelectorAll(
            ".app-shell__nav button, .workbench-sidebar__header button, .notes-tab, .notes-tab__close",
          ),
        ].flatMap((element) => {
          const box = element.getBoundingClientRect();

          const fits =
            box.height >= 44 && box.width >= 40 && box.left >= 0 && box.right <= window.innerWidth;

          return !element.checkVisibility() || fits
            ? []
            : [element.getAttribute("aria-label") ?? element.textContent];
        }),
      );

    expect(await undersized()).toEqual([]);
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth),
    ).toBe(0);

    await openDrawer(page);
    await expect(drawer(page)).toBeVisible();
    expect(await undersized()).toEqual([]);
    const box = await drawer(page).boundingBox();
    // Room beside the drawer to tap the scrim.
    expect(viewport.width - (box?.width ?? 0)).toBeGreaterThanOrEqual(44);
  });
}
