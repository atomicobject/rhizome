import { expect, test, type Page } from "./fixtures";
import { feedbackScreenshot } from "./groupViewHelpers";

// The Notes sidebar's panel slots: the built-in Files panel docked at the
// bottom and a custom panel view above it, on the synthetic experience in
// fixtures/experience (SPEC-0136 R6, SPEC-0128).

const NOTE = "notes/decisions/backlink-decision.md";

async function openNote(page: Page, notePath = NOTE) {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`/notes?${new URLSearchParams({ note: notePath })}`);

  const panel = page
    .getByRole("complementary", { name: "Notes navigation" })
    .getByRole("region", { name: "Files panel" });

  // The card grows as the note's folders open, so its height is read once it holds.
  await expect(panel.locator('[aria-current="page"]')).toBeVisible();
  let last = 0;
  await expect
    .poll(async () => {
      const height = (await panel.boundingBox())?.height ?? 0;
      const held = height === last;
      last = height;

      return held;
    })
    .toBe(true);

  return panel;
}

test("Files reveals the open note, opens notes, and remembers its folders and minimised state", async ({
  page,
}) => {
  const panel = await openNote(page);
  const title = panel.getByRole("button", { name: "Files", exact: true });
  const tree = panel.getByRole("navigation", { name: "Files" });

  await expect(title).toHaveAttribute("aria-expanded", "true");
  const decisions = tree.getByRole("button", { name: /^decisions/ });
  await expect(decisions).toHaveAttribute("aria-expanded", "true");
  await expect(tree.locator('[aria-current="page"]')).toHaveText("backlink-decision");
  const siblings = tree.locator(".files-panel__row--note[title^='notes/decisions/']");
  await expect(siblings).toHaveCount(3);

  // A sibling opens in Notes, and the tree follows it without remounting.
  await tree.evaluate((element) => element.setAttribute("data-e2e-mounted", "yes"));
  const sibling = siblings.filter({ hasNot: page.locator('[aria-current="page"]') }).first();
  const siblingName = (await sibling.textContent()) ?? "";
  await sibling.click();
  await expect(page).toHaveURL(/note=notes%2Fdecisions%2F(?!backlink)/);
  await expect(tree.locator('[aria-current="page"]')).toHaveText(siblingName);
  await expect(tree).toHaveAttribute("data-e2e-mounted", "yes");

  // Folders collapse; the panel stays minimised across a reload, and the
  // open note's folders open again to reveal it.
  await decisions.click();
  await expect(decisions).toHaveAttribute("aria-expanded", "false");
  await expect(siblings).toHaveCount(0);
  await title.click();
  await expect(title).toHaveAttribute("aria-expanded", "false");
  await page.reload();
  await expect(title).toHaveAttribute("aria-expanded", "false");
  await title.click();
  await expect(decisions).toHaveAttribute("aria-expanded", "true");
  await expect(tree.locator('[aria-current="page"]')).toHaveText(siblingName);
});

test("the panel splits, covers, and minimises with keyboard-reachable controls", async ({
  page,
}) => {
  const panel = await openNote(page);
  const rail = page.getByRole("complementary", { name: "Notes navigation" });
  const collections = rail.getByRole("region", { name: "Collections" });
  const title = panel.getByRole("button", { name: "Files", exact: true });
  await expect(title).toHaveAttribute("aria-expanded", "true");

  // The divider resizes the split in 16px steps from the keyboard.
  const divider = panel.getByRole("separator", { name: "Resize Files panel" });
  const before = Number(await divider.getAttribute("aria-valuenow"));
  await divider.focus();
  await page.keyboard.press("ArrowUp");
  await expect(divider).toHaveAttribute("aria-valuenow", String(before + 16));
  await expect
    .poll(async () => Math.round((await panel.boundingBox())?.height ?? 0))
    .toBe(before + 16);

  // Cover hides the navigation; Escape gives it back.
  const cover = panel.getByRole("button", { name: "Fill the sidebar with Files" });
  await cover.click();
  await expect(cover).toHaveAttribute("aria-pressed", "true");
  await expect(collections).toBeHidden();
  await panel.locator('[aria-current="page"]').focus();
  await page.keyboard.press("Escape");
  await expect(cover).toHaveAttribute("aria-pressed", "false");
  await expect(collections).toBeVisible();

  // Minimising from inside the panel keeps focus on its title.
  await panel.locator('[aria-current="page"]').focus();
  await title.press("Enter");
  await expect(title).toHaveAttribute("aria-expanded", "false");
  await expect(title).toBeFocused();

  // The sidebar shortcut still works with focus in the panel.
  await page.keyboard.press("ControlOrMeta+Backslash");
  await expect(rail).toBeHidden();
  await page.keyboard.press("ControlOrMeta+Backslash");
  await expect(rail).toBeVisible();
});

test("the grip lies along the panel's top edge and resizes it with the pointer", async ({
  page,
}) => {
  const panel = await openNote(page);
  const title = panel.getByRole("button", { name: "Files", exact: true });
  await expect(title).toHaveAttribute("aria-expanded", "true");
  const divider = panel.getByRole("separator", { name: "Resize Files panel" });
  const before = Number(await divider.getAttribute("aria-valuenow"));
  const box = (await panel.boundingBox())!;

  await expect(divider).toHaveCSS("cursor", "row-resize");
  const handle = (await divider.boundingBox())!;
  expect(handle.width).toBeCloseTo(box.width, 0);
  expect(handle.y).toBeLessThanOrEqual(box.y);
  // Above the title row, so a drag never lands on its controls.
  expect(handle.y + handle.height).toBeLessThanOrEqual((await title.boundingBox())!.y + 1);

  const x = box.x + box.width / 2;
  await page.mouse.move(x, box.y + 4);
  await page.mouse.down();
  await page.mouse.move(x, box.y + 4 - 48, { steps: 4 });
  await page.mouse.up();
  await expect(divider).toHaveAttribute("aria-valuenow", String(before + 48));
  await expect
    .poll(async () => Math.round((await panel.boundingBox())?.height ?? 0))
    .toBe(before + 48);
});

test("a page without a note holds only Files", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/notes");
  const rail = page.getByRole("complementary", { name: "Notes navigation" });

  await expect(rail.getByRole("region", { name: "Collections" })).toBeVisible();
  await expect(rail.getByRole("region", { name: /panel$/ })).toHaveCount(1);
  await expect(rail.getByRole("region", { name: "Files panel" })).toBeVisible();
});

test("a custom panel keeps one frame and its state across subjects, covers, minimises, and gives way for a plain note", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/notes/group/E2E%20Experience");
  const rail = page.getByRole("complementary", { name: "Notes navigation" });
  const collections = rail.getByRole("region", { name: "Collections" });
  const slot = rail.getByRole("region", { name: "Claims panel" });
  const panelFrames = page.locator("iframe.panel-frame");
  const panel = page.frameLocator("iframe.panel-frame[data-shown]");
  const shownPage = page.frameLocator("iframe.experience-frame[data-shown]");
  const subject = panel.getByLabel("Panel subject");
  const marks = panel.getByRole("button", { name: /^Marked/ });

  const tab = (name: RegExp) =>
    page.getByRole("tablist", { name: "Open notes" }).getByRole("tab", { name });

  // The group's subject shows the experience's panel in its own frame.
  await expect(subject).toHaveText("E2E Experience");
  await expect(panelFrames).toHaveCount(1);
  expect(await panelFrames.getAttribute("src")).toMatch(/[?&]frame=experience(&|$)/);
  // The frame sits outside the region so it never moves; the region owns it.
  await expect(slot).toHaveAttribute("aria-owns", (await panelFrames.getAttribute("id")) ?? "");
  const start = await panel.getByLabel("Panel frame").textContent();
  await marks.click();
  await expect(marks).toHaveText("Marked 1");

  // A record of the experience moves the same page to its subject.
  await shownPage.getByRole("button", { name: "Open alpha" }).click();
  await expect(tab(/Claim alpha/i)).toHaveAttribute("aria-selected", "true");
  await expect(subject).toHaveText("alpha.md");
  await expect(marks).toHaveText("Marked 1");
  await expect(panel.getByLabel("Panel frame")).toHaveText(start ?? "");
  await expect(panelFrames).toHaveCount(1);
  await feedbackScreenshot(page, "experience-panel");

  // Cover fills the sidebar with the same frame.
  const cover = slot.getByRole("button", { name: "Fill the sidebar with Claims" });
  await cover.click();
  await expect(collections).toBeHidden();
  await expect(marks).toHaveText("Marked 1");
  await cover.click();
  await expect(collections).toBeVisible();

  // Minimised, the frame suspends out of sight and comes back as it was.
  const title = slot.getByRole("button", { name: "Claims", exact: true });
  await title.click();
  await expect(title).toHaveAttribute("aria-expanded", "false");
  await expect(page.locator("iframe.panel-frame[data-shown]")).toHaveCount(0);
  await title.click();
  await expect(marks).toHaveText("Marked 1");
  await expect(panel.getByLabel("Panel frame")).toHaveText(start ?? "");

  // The sidebar shortcut works with focus inside the panel's frame.
  await marks.focus();
  await page.keyboard.press("ControlOrMeta+Backslash");
  await expect(rail).toBeHidden();
  await page.keyboard.press("ControlOrMeta+Backslash");
  await expect(rail).toBeVisible();
  await expect(marks).toHaveText("Marked 1");

  // Another tab of the experience keeps the panel.
  await tab(/^Home$/).click();
  await expect(subject).toHaveText("E2E Experience");
  await expect(marks).toHaveText("Marked 1");

  // An untyped note gets no custom panel; its frame waits, suspended.
  await page.evaluate(() => {
    window.history.pushState({}, "", "/notes?note=notes%2Ftask-flow.md");
    window.dispatchEvent(new PopStateEvent("popstate"));
  });
  await expect(rail.getByRole("region", { name: "Files panel" })).toBeVisible();
  await expect(slot).toHaveCount(0);
  await expect(panelFrames).toHaveCount(1);
  await expect(page.locator("iframe.panel-frame[data-shown]")).toHaveCount(0);

  await tab(/Claim alpha/i).click();
  await expect(subject).toHaveText("alpha.md");
  await expect(marks).toHaveText("Marked 1");
  await expect(panel.getByLabel("Panel frame")).toHaveText(start ?? "");
});
