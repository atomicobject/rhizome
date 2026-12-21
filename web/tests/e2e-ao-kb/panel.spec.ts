import { expect, test, type Page } from "@playwright/test";

import { HOME } from "./kb";

// The Knowledge panel (SPEC-0135 US7, R6) in the Notes sidebar, on the legacy fixture
// (testdata/ao-kb-legacy) served by playwright.ao-kb.config.ts's second server.
//
// The panel's frame lives in a layer over the slot, outside the "Knowledge Base panel" region
// (which owns it through aria-owns), so moving between panels never reloads it.

const record = (notePath: string) => `/notes?${new URLSearchParams({ note: notePath })}`;

const rail = (page: Page) => page.getByRole("complementary", { name: "Notes navigation" });

const knowledgePanel = (page: Page) =>
  rail(page).getByRole("region", { name: "Knowledge Base panel" });

const panelFrame = (page: Page) => rail(page).locator("iframe.panel-frame[data-shown]");

const panel = (page: Page) => panelFrame(page).contentFrame();

const recent = (page: Page) => panel(page).getByRole("region", { name: "Recent" });

// Each Recent row names its record and, aside, the record's type.
const recentNames = (page: Page) => recent(page).locator(".rz-panel-text");

// The panel's lists sit under one Browse disclosure.
async function browse(page: Page, ...lists: string[]) {
  await panel(page).getByText("Browse", { exact: true }).click();

  for (const name of lists) await panel(page).getByText(name, { exact: true }).click();
}

// Tags the panel frame's document, so a later check can tell the same frame from a new one.
const tagFrame = (page: Page) =>
  panelFrame(page).evaluate((frame: HTMLIFrameElement) =>
    frame.contentDocument?.documentElement.setAttribute("data-e2e-tag", "kept"),
  );

const frameTag = (page: Page) =>
  panelFrame(page).evaluate((frame: HTMLIFrameElement) =>
    frame.contentDocument?.documentElement.getAttribute("data-e2e-tag"),
  );

async function openRecord(page: Page, notePath: string, title: string) {
  await page.goto(record(notePath));
  await expect(
    page
      .frameLocator("main iframe:not(.panel-frame)")
      .first()
      .getByRole("heading", { name: title, level: 1 }),
  ).toBeVisible();
  // The panel follows, and leaves the page's highlight to the sidebar.
  await expect(
    panel(page)
      .getByRole("region", { name: "Connects to" })
      .or(panel(page).getByText("This record connects to no concepts.")),
  ).toBeVisible();
  await expect(panel(page).locator("[aria-current]")).toHaveCount(0);
}

test.beforeEach(async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
});

test("the server gives Knowledge records and the group the Knowledge panel, and an untyped note Folder", async ({
  page,
}) => {
  const catalog = await (await page.request.get("/api/v1/views")).json();

  const panelOf = (kind: string, name: string) =>
    catalog.targets.find((t: { kind: string; name: string }) => t.kind === kind && t.name === name)
      ?.panel;

  for (const [kind, name] of [
    ["group", "Knowledge Base"],
    ["node", "Concept"],
    ["node", "Assertion"],
    ["node", "Source"],
    ["node", "Artifact"],
  ])
    expect(panelOf(kind, name)).toMatchObject({ kind: "view", viewId: "ao-kb.panel" });

  // The group uses the Knowledge Base identity directly, matching the experience title.
  const groupTarget = catalog.targets.find(
    (t: { kind: string; name: string }) => t.kind === "group" && t.name === "Knowledge Base",
  );

  expect(groupTarget).toBeDefined();
  expect(groupTarget?.label).toBeUndefined();
  expect(catalog.issues ?? []).toEqual([]);
});

test("an untyped note outside the experience shows Files only, not the Knowledge panel", async ({
  page,
}) => {
  await page.goto(record("notes/untyped.md"));
  await expect(rail(page).getByRole("region", { name: "Files panel" })).toBeVisible();
  await expect(knowledgePanel(page)).toHaveCount(0);
});

test("inside the experience: title, counted lists, nothing connected off a record, and the area pages", async ({
  page,
}) => {
  await page.goto(HOME);
  const p = panel(page);
  await expect(p.getByRole("heading", { name: "Harbor Ferry", level: 1 })).toBeVisible();
  // Off a record there is nothing to locate.
  await expect(p.getByRole("region", { name: "Connects to" })).toHaveCount(0);

  await browse(page, "Concepts");
  await expect(p.getByRole("link", { name: /^Timetable\s*31$/ })).toBeVisible();
  await p.getByText("Source folders", { exact: true }).click();
  await p.getByRole("link", { name: "sources/documents, 3 sources" }).click();
  await expect(page).toHaveURL(/presentation=ao-kb\.sources.*recordFolder=sources%2Fdocuments/);
  await p.getByText("Assertion kinds", { exact: true }).click();
  await p.getByRole("link", { name: /^rule\s*21$/ }).click();
  await expect(page).toHaveURL(/presentation=ao-kb\.assertions.*assertionKind=rule/);

  // The area pages are the group's own entries in the sidebar.
  await rail(page)
    .getByRole("navigation", { name: "Knowledge Base" })
    .getByRole("button", { name: "Curation", exact: true })
    .click();
  await expect(page).toHaveURL(/view=ao-kb\.review/);
  await expect(knowledgePanel(page)).toBeVisible();
});

test("Find by title matches aliases, Enter opens the first match, and Search all text searches the vault", async ({
  page,
}) => {
  await page.goto(HOME);
  const find = panel(page).getByRole("searchbox", { name: "Find by title" });
  await find.fill("step-free");
  await expect(panel(page).getByRole("region", { name: "Matches" })).toContainText("Accessibility");
  await find.press("Enter");
  await expect(page).toHaveURL(/note=concepts%2Faccessibility\.md/);
  // The panel stayed mounted, so its find text is still there.
  await expect(find).toHaveValue("step-free");

  await find.fill("gangway");
  await panel(page)
    .getByRole("button", { name: /^Search all text/ })
    .click();
  await expect(page).toHaveURL(/search=gangway/);
  await expect(page).not.toHaveURL(/folder=/);
});

test("on a record page the map highlights its scope and the list names what it connects to", async ({
  page,
}) => {
  await openRecord(page, "concepts/timetable.md", "Timetable");
  const p = panel(page);
  await expect(
    p.getByRole("img", { name: /^Topic map with \d+ of 4 concepts highlighted$/ }),
  ).toBeVisible();
  const scope = p.getByRole("region", { name: "Connects to" });
  await expect(scope.getByRole("link", { name: "Tickets" })).toBeVisible();
  await expect(scope.getByRole("link", { name: "Timetable" })).toHaveCount(0);
  await tagFrame(page);
  await scope.getByRole("link", { name: "Tickets" }).click();
  await expect(page).toHaveURL(/note=concepts%2Ftickets\.md/);
  // A new subject rebinds the same frame; the component is not remounted.
  expect(await frameTag(page)).toBe("kept");
});

test("a long row truncates instead of widening the panel past the sidebar", async ({ page }) => {
  await openRecord(page, "concepts/timetable.md", "Timetable");
  const p = panel(page);
  await p.getByRole("searchbox", { name: "Find by title" }).fill("a long query ".repeat(20));
  await expect(p.getByRole("button", { name: /^Search all text for/ })).toBeVisible();

  const overflow = await panelFrame(page).evaluate((frame: HTMLIFrameElement) => {
    const root = frame.contentDocument!.documentElement;

    return root.scrollWidth - root.clientWidth;
  });

  expect(overflow).toBe(0);
});

test("Recent survives the panel frame being evicted and recreated", async ({ page }) => {
  await openRecord(page, "concepts/timetable.md", "Timetable");
  await openRecord(page, "concepts/tickets.md", "Tickets");
  await expect(recentNames(page)).toHaveText(["Timetable"]);
  await panel(page).getByRole("searchbox", { name: "Find by title" }).fill("draft");
  await tagFrame(page);

  // Leave the experience for an untyped note, and reload: every frame is created anew.
  await page.goto(record("notes/untyped.md"));
  await expect(rail(page).getByRole("region", { name: "Files panel" })).toBeVisible();
  await page.reload();
  await openRecord(page, "concepts/accessibility.md", "Accessibility");

  expect(await frameTag(page)).toBeNull();
  await expect(recentNames(page)).toHaveText(["Tickets", "Timetable"]);
  // Find text starts fresh in a new frame.
  await expect(panel(page).getByRole("searchbox", { name: "Find by title" })).toHaveValue("");
});

test("two windows keep separate Recent lists", async ({ page, context }) => {
  await openRecord(page, "concepts/timetable.md", "Timetable");
  const other = await context.newPage();
  await other.setViewportSize({ width: 1440, height: 900 });
  await openRecord(other, "concepts/tickets.md", "Tickets");

  await openRecord(other, "concepts/accessibility.md", "Accessibility");
  await expect(recentNames(other)).toHaveText(["Tickets"]);
  await page.bringToFront();
  await openRecord(page, "concepts/weather.md", "Weather");
  await expect(recentNames(page)).toHaveText(["Timetable"]);
  // A concept with no links says so.
  await expect(panel(page).getByText("This record connects to no concepts.")).toBeVisible();
  await other.close();
});

test("the panel fits its content up to 40% of the sidebar, and a dragged height wins until a double-click", async ({
  page,
}) => {
  // Tall enough that the panel's first content fits under the cap.
  await page.setViewportSize({ width: 1440, height: 1400 });
  await page.goto(HOME);
  const p = panel(page);
  await expect(p.getByRole("heading", { name: "Harbor Ferry", level: 1 })).toBeVisible();

  const region = knowledgePanel(page);
  const divider = region.getByRole("separator", { name: "Resize Knowledge Base panel" });

  const height = () =>
    region.evaluate((element) => Math.round(element.getBoundingClientRect().height));

  const slot = await rail(page)
    .locator(".sidebar-panel-slot")
    .first()
    .evaluate((element) => element.getBoundingClientRect().height);

  const cap = Math.floor(slot * 0.4);

  // The fitted height, from the content the frame holds now: its grip and title row add 39px.
  const fitted = () =>
    panelFrame(page).evaluate((frame: HTMLIFrameElement, max) => {
      const content = Math.ceil(
        frame.contentDocument!.documentElement.getBoundingClientRect().height,
      );

      return Math.min(Math.max(content + 39, 120), max);
    }, cap);

  await expect.poll(async () => (await height()) - (await fitted())).toBe(0);
  expect(await height()).toBeLessThan(cap);

  // Opening the lists grows the content past the cap: the panel stops there and scrolls.
  await browse(page, "Concepts", "Source folders", "Assertion kinds");
  await expect.poll(height).toBe(cap);
  expect(
    await panelFrame(page).evaluate(({ contentDocument }: HTMLIFrameElement) => {
      const root = contentDocument!.documentElement;

      return root.scrollHeight > root.clientHeight;
    }),
  ).toBe(true);

  // Dragging the divider up sets a height that stays through a reload.
  const savedHeight = (height: number | null) =>
    page.waitForResponse((response) => {
      const request = response.request();

      if (
        !response.ok() ||
        request.method() !== "PATCH" ||
        !response.url().endsWith("/api/v1/view-preferences")
      )
        return false;
      const patch = request.postDataJSON();

      return (
        patch.scope?.slot === "rhizome-panel" &&
        (height === null ? patch.unset?.includes("height") : patch.set?.height === height)
      );
    });

  const box = (await divider.boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2 - 80, { steps: 4 });
  await Promise.all([savedHeight(cap + 80), page.mouse.up()]);
  await expect.poll(height).toBe(cap + 80);
  await page.reload();
  await expect.poll(height).toBe(cap + 80);

  // A double-click returns it to the content's height.
  await Promise.all([savedHeight(null), divider.dblclick()]);
  await expect.poll(async () => (await height()) - (await fitted())).toBe(0);
});
