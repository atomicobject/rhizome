import { expect, test, type Locator, type Page } from "./fixtures";

// Full window (SPEC-0145 US11): a custom view takes the whole window, minus
// the shell's notices, and returns on Esc or the same control.

const VIEW = "iframe.custom-view-frame:not([data-incoming])";

const box = async (locator: Locator) => {
  const rect = await locator.boundingBox();
  expect(rect).not.toBeNull();

  return rect!;
};

async function expectFullWindow(page: Page, frame = VIEW) {
  await expect(page).toHaveURL(/[?&]full=1(&|$)/);
  await expect(page.locator(".app-shell__nav")).toBeHidden();
  await expect(page.locator(".workbench-sidebar")).toBeHidden();
  await expect(page.locator(".notes-shell__tabs-row")).toBeHidden();

  // An experience frame follows its placeholder a frame after layout.
  const { width, height } = page.viewportSize()!;
  await expect
    .poll(async () => {
      const view = await box(page.locator(frame));
      const body = await box(page.locator(".app-shell__body"));

      return { ...view, fillsBody: view.y === body.y && view.height === body.height };
    })
    .toMatchObject({ x: 0, width, fillsBody: true });
  const view = await box(page.locator(frame));
  expect(view.y + view.height).toBe(height);
}

test("a custom view takes the whole window and gives it back", async ({ page }) => {
  await page.goto("/notes?view=e2e.views.params&tab=first");
  const params = page.frameLocator(VIEW);
  await expect(params.getByLabel("Params")).toHaveText("tab=first item=one");
  const started = await params.getByLabel("Mount").textContent();

  // In the normal window the view spans its pane, under the one header line.
  const pane = await box(page.locator(".notes-shell__panel.is-active"));
  const header = await box(page.locator(".notes-shell__panel.is-active .view-header"));
  const normal = await box(page.locator(VIEW));
  expect(header.y).toBe(pane.y);
  expect(header.height).toBe(50);
  expect(normal.y).toBe(header.y + header.height);
  expect(Math.abs(normal.width - pane.width)).toBeLessThanOrEqual(2);
  await expect(page.locator(".app-shell__nav")).toBeVisible();

  await page.getByRole("button", { name: "Full window", exact: true }).click();
  await expectFullWindow(page);
  // The view keeps its state.
  await expect(params.getByLabel("Mount")).toHaveText(started!);

  // Esc inside the view returns.
  await params.getByRole("heading", { name: "Params demo" }).click();
  await page.keyboard.press("Escape");
  await expect(page.locator(".app-shell__nav")).toBeVisible();
  await expect(page).not.toHaveURL(/[?&]full=1/);

  // The address reopens it, and the floating control returns.
  await page.goto("/notes?view=e2e.views.params&tab=first&full=1");
  await expectFullWindow(page);
  await page.getByRole("button", { name: "Exit full window" }).click();
  await expect(page.locator(".workbench-sidebar")).toBeVisible();
  await expect(page.getByRole("button", { name: "Full window", exact: true })).toBeVisible();
});

test("an experience page takes the whole window", async ({ page }) => {
  const shown = "iframe.experience-frame[data-shown]";
  await page.goto("/notes/group/E2E%20Experience");
  await expect(
    page.frameLocator(shown).getByRole("heading", { name: "Experience home" }),
  ).toBeVisible();

  await page.getByRole("button", { name: "Full window", exact: true }).click();
  await expectFullWindow(page, shown);
  await page.reload();
  await expect(
    page.frameLocator(shown).getByRole("heading", { name: "Experience home" }),
  ).toBeVisible();
  await expect(page.locator("iframe.panel-frame")).toHaveCount(0);
  await page.getByRole("button", { name: "Exit full window" }).click();
  await expect(page.locator(".app-shell__nav")).toBeVisible();
  await expect(
    page.frameLocator("iframe.panel-frame[data-shown]").getByLabel("Panel subject"),
  ).toBeVisible();
});

test("full window fills a phone screen", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/notes?view=e2e.views.params");
  await page.getByRole("button", { name: "Full window", exact: true }).click();
  await expectFullWindow(page);
  await expect(page.getByRole("button", { name: "Exit full window" })).toBeInViewport();
});

test("a built-in view has no full window control", async ({ page }) => {
  await page.goto("/notes/tv-guide");
  await expect(page.locator("tr.configured-view__row").first()).toBeVisible();
  await expect(page.getByRole("button", { name: "Full window", exact: true })).toBeHidden();
});
