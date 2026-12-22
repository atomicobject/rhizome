import { expect, test, type Locator, type Page } from "./fixtures";
import { chooseView, expectView, workspaceView } from "./workspaceView";

// The View demo efforts collection (fixtures/unified-views) has five custom
// choices. Its own Table and Cards take the plain names, so the generated two
// always wait under More. Its standard Briefing renders as custom.
const tabChoices = ["Demo dashboard", "Diagram demo", "Table", "Cards", "Board", "Briefing"];

const moreChoices = ["Standard table", "Standard cards"];

async function openEfforts(page: Page) {
  await page.goto("/notes");
  const collections = page.getByRole("region", { name: "Collections" });
  const expand = collections.getByRole("button", { name: "Expand E2E Views", exact: true });

  await expect(collections.getByRole("button", { name: "E2E Views", exact: true })).toBeVisible();

  if (await expand.count()) await expand.click();
  await collections.getByRole("button", { name: "View demo efforts (2)", exact: true }).click();
  await expectView(page, "Demo dashboard");
}

const labels = (page: Page) => workspaceView(page).getByRole("button").allInnerTexts();

const screenshot = (page: Page, name: string) =>
  process.env.RHIZOME_FEEDBACK_DIR
    ? page.screenshot({ path: `${process.env.RHIZOME_FEEDBACK_DIR}/view-switcher-${name}.png` })
    : undefined;

test("the switcher shows custom views first and moves what does not fit into More", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1600, height: 900 });
  await openEfforts(page);
  await expect.poll(() => labels(page)).toEqual([...tabChoices, "More"]);
  await screenshot(page, "wide");

  await page.setViewportSize({ width: 900, height: 900 });

  const more = workspaceView(page).getByRole("button", { name: "More", exact: true });

  await expect.poll(async () => (await labels(page)).length).toBeLessThan(tabChoices.length + 1);

  const shown = await labels(page);

  expect(shown.at(-1)).toBe("More");
  expect(shown.slice(0, -1)).toEqual(tabChoices.slice(0, shown.length - 1));

  // Inline choices and the trigger stay inside the tab row.
  const row = await page.locator(".view-header__tabs").boundingBox();
  const trigger = await more.boundingBox();

  expect(trigger!.x + trigger!.width).toBeLessThanOrEqual(row!.x + row!.width);
  await screenshot(page, "narrow");

  await more.click();
  await expect(page.getByRole("menuitemradio")).toHaveText(
    [...tabChoices, ...moreChoices].slice(shown.length - 1),
  );
  await page.getByRole("menuitemradio", { name: "Standard table", exact: true }).click();
  await expect(page.locator(".configured-view__row")).toHaveCount(2);

  // The selected view stays visible: named on the trigger.
  await expectView(page, "Standard table");
  await expect(workspaceView(page).locator("[aria-haspopup=menu]")).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  await screenshot(page, "narrow-selected");

  await page.setViewportSize({ width: 1600, height: 900 });
  await expect.poll(() => labels(page)).toEqual([...tabChoices, "Standard table"]);
  await expectView(page, "Standard table");
});

test("the header line gives way by its own width: tools to icons, then tabs to a second line", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/notes/tv-guide");
  await chooseView(page, "Table");

  const header = page.locator(".view-header:visible");
  const title = header.getByRole("heading", { level: 2 });
  const filter = header.getByRole("button", { name: "Filter", exact: true });
  // An icon keeps its label for assistive technology, clipped to a pixel.
  const labelWidth = async () => (await filter.getByText("Filter").boundingBox())!.width;
  const top = async (locator: Locator) => (await locator.boundingBox())!.y;

  await expect.poll(labelWidth).toBeGreaterThan(20);
  expect((await header.boundingBox())!.height).toBe(50);

  // The sidebar holds its width, so the header loses what the window loses.
  await page.setViewportSize({ width: 960, height: 900 });
  await expect.poll(labelWidth).toBeLessThanOrEqual(1);
  await expect(filter).toBeVisible();
  expect((await header.boundingBox())!.height).toBe(50);

  await page.setViewportSize({ width: 390, height: 844 });
  await expect(filter).toBeVisible();
  await expect
    .poll(async () => (await top(workspaceView(page))) - (await top(title)))
    .toBeGreaterThan(30);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);

  // Growing back restores the whole line, so no step is one way.
  await page.setViewportSize({ width: 1440, height: 900 });
  await expect.poll(labelWidth).toBeGreaterThan(20);
});

// The Other view demo note (fixtures/unified-views) has three custom node views.
const noteChoices = [
  "Evidence map",
  "Review checklist",
  "Delivery timeline",
  "Structure",
  "Markdown",
];

test("the note bar keeps one line and moves the views that do not fit into More", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1600, height: 900 });
  await page.goto(`/notes?note=${encodeURIComponent("notes/view-demo/other.md")}`);

  const bar = page.locator(".ontology-pane__controls:visible");

  await expect.poll(() => labels(page)).toEqual(noteChoices);
  await screenshot(page, "note-wide");

  await page.setViewportSize({ width: 860, height: 900 });

  const more = workspaceView(page).locator("[aria-haspopup=menu]");

  await expect(more).toBeVisible();

  const shown = await labels(page);

  expect(shown.slice(0, -1)).toEqual(noteChoices.slice(0, shown.length - 1));

  // One line: the switcher shares the header line with the open notes and Edit.
  const row = (await bar.boundingBox())!;
  const switcher = (await workspaceView(page).boundingBox())!;
  const edit = (await page.getByRole("button", { name: "Edit", exact: true }).boundingBox())!;

  expect(row.height).toBeLessThanOrEqual(50);
  expect(Math.abs(switcher.y + switcher.height / 2 - (edit.y + edit.height / 2))).toBeLessThan(2);
  expect(switcher.x + switcher.width).toBeLessThanOrEqual(edit.x);
  await screenshot(page, "note-narrow");

  await more.click();
  // Structure is the note's default, so its menu item also says "Default".
  await expect(page.getByRole("menuitemradio")).toHaveText(
    noteChoices.slice(shown.length - 1).map((name) => new RegExp(`^${name}`)),
  );
  await page.getByRole("menuitemradio", { name: "Markdown", exact: true }).click();
  await expectView(page, "Markdown");
  await screenshot(page, "note-narrow-selected");
});
