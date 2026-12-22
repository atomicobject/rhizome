import { expect, type Page, test } from "./fixtures";
import {
  chooseView,
  lastValue,
  openFilterMenu,
  openRecord,
  recordTitle,
  tableRows as rows,
  workspaceView,
} from "./workspaceView";

// Synthetic Tv* types from tests/e2e/fixtures/type-views: one per SPEC-0112 shape.

const selectedView = (page: Page) => workspaceView(page).locator("[aria-pressed=true]");

/** The Filter popover's quick filters, which were the header facet line. */
async function facets(page: Page) {
  await openFilterMenu(page);

  return page.getByRole("group", { name: "Quick filters" });
}

const count = (page: Page) => page.locator(".view-header__count");

const bands = (page: Page) => page.locator(".configured-view__group-row");

test("string list columns open wikilinks as notes", async ({ page }) => {
  await page.goto("/notes/tv-guide");
  const row = rows(page).filter({ hasText: "Reading tide tables" });
  await expect(row.getByRole("link", { name: "Flags", exact: true })).toBeVisible();
  await expect(row.getByRole("link", { name: "Buoys", exact: true })).toBeVisible();
  await row.getByRole("link", { name: "Flags", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Signal flag reference", exact: true }),
  ).toBeVisible();
});

for (const reducedMotion of ["no-preference", "reduce"] as const) {
  test(`collection grouping and note hover respect motion preference: ${reducedMotion}`, async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion });
    await page.goto("/notes/tv-guide");
    const group = page.getByRole("button", { name: "Howto 2", exact: true });
    const caret = bands(page).filter({ hasText: "Howto" }).locator(".rz-chevron");
    await expect(group).toHaveAttribute("aria-expanded", "true");

    // A sidebar row's hover tint, on a row that is not the current one.
    const note = page
      .getByRole("complementary", { name: "Notes navigation" })
      .locator(".ontology-type-row-wrap")
      .filter({ has: page.getByRole("button", { name: /^All notes/ }) });

    await expect(note).toBeVisible();
    const transform = await caret.evaluate((element) => getComputedStyle(element).transform);
    const background = await note.evaluate((element) => getComputedStyle(element).backgroundColor);

    for (const target of [caret, note]) {
      const duration = await target.evaluate((element) => {
        element.addEventListener("transitionrun", (event) => {
          if (event instanceof TransitionEvent && event.target === element) {
            element.setAttribute("data-motion-transition", event.propertyName);
          }
        });

        return Math.max(
          ...getComputedStyle(element).transitionDuration.split(",").map(Number.parseFloat),
        );
      });

      if (reducedMotion === "reduce") {
        expect(duration).toBeLessThanOrEqual(0.001);
      } else {
        expect(duration).toBeGreaterThan(0.05);
      }
    }

    await expect(rows(page)).toHaveCount(5);
    await group.click();
    await expect(group).toHaveAttribute("aria-expanded", "false");
    await expect(rows(page)).toHaveCount(3);
    await expect
      .poll(() => caret.evaluate((element) => getComputedStyle(element).transform))
      .not.toBe(transform);
    await note.hover();
    await expect
      .poll(() => note.evaluate((element) => getComputedStyle(element).backgroundColor))
      .not.toBe(background);

    if (reducedMotion === "no-preference") {
      await expect(caret).toHaveAttribute("data-motion-transition", "transform");
      await expect(note).toHaveAttribute("data-motion-transition", "background-color");
    }
  });
}

test("each collection shape opens with its default layout", async ({ page }) => {
  // Workflow: open work spans several stages and stays small, so it opens as a Board.
  await page.goto("/notes/tv-work-item");
  await expect(selectedView(page)).toContainText("Board");
  await expect(count(page)).toHaveText("10");

  // Dated: a month-grouped log, newest first.
  await page.goto("/notes/tv-meeting");
  await expect(selectedView(page)).toContainText("Table");
  const months = bands(page);
  await expect(months).toHaveText([/Oct 2026\s*2/, /Sep 2026\s*3/, /Aug 2026\s*3/]);

  // Catalog: grouped by its category enum in declaration order.
  await page.goto("/notes/tv-guide");
  await expect(selectedView(page)).toContainText("Table");
  await expect(bands(page)).toHaveText([/Howto\s*2/, /Reference\s*2/, /Explanation\s*1/]);
});

test("quick filters filter the table and show as filter chips", async ({ page }) => {
  await page.goto("/notes/tv-work-item");
  await chooseView(page, "Table");
  await expect(rows(page)).not.toHaveCount(0);

  const gap = (await facets(page)).getByRole("button", { name: "Next step empty 5/10" });
  await expect(gap).toHaveAttribute("title", "Every open item names its next step.");
  await gap.click();
  // The counts now describe the filtered rows, so find the facet by its field.
  const applied = (await facets(page)).getByRole("button", { name: /^Next step empty/ });
  await expect(applied).toHaveAttribute("aria-pressed", "true");
  // One of the five is Cancelled. Its group starts closed only where the open ones fill the page.
  await expect(count(page)).toHaveText("5");
  await expect(rows(page)).toHaveCount(5);
  await expect(
    page.getByRole("button", { name: /Remove filter Next step is empty/ }),
  ).toBeVisible();

  await applied.click();
  await (await facets(page)).getByRole("button", { name: "Doing 3" }).click();
  await expect(count(page)).toHaveText("3");
  await expect(rows(page)).toHaveCount(3);
  await expect(
    page.getByRole("button", { name: /Remove filter Stage is any of Doing/ }),
  ).toBeVisible();
});

test("a selected row opens beside the list, and its full record in a tab", async ({ page }) => {
  await page.goto("/notes/tv-work-item");
  await chooseView(page, "Table");

  // A click beside the title selects the row; it does not open the note.
  const row = rows(page).filter({ hasText: "Anchor chain inspection" });
  await lastValue(row).click();
  await expect(recordTitle(row)).toHaveAttribute("aria-current", "true");

  const record = openRecord(page);
  await expect(record.getByRole("heading", { name: "Anchor chain inspection" })).toBeVisible();
  await expect(record).toContainText(
    "Inspect the anchor chain links before the storm season starts.",
  );
  await expect(record.getByRole("heading", { name: /^Review meetings/ })).toBeVisible();
  await expect(record.getByRole("link", { name: "Harbor review, August 4" })).toBeVisible();

  await record.getByRole("link", { name: /^Open/ }).click();
  await expect(
    page.getByRole("tablist", { name: "Open notes" }).getByRole("tab", { selected: true }),
  ).toContainText("Anchor chain inspection");
});

test("Back from a full record returns to the one that J reached, however fast", async ({
  page,
}) => {
  await page.goto("/notes/tv-work-item");
  await chooseView(page, "Table");
  await lastValue(rows(page).first()).click();

  // Faster than the page may write its URL.
  for (const key of ["j", "j", "Enter"]) await page.keyboard.press(key);
  await expect(page).toHaveURL(/[?&]note=/);
  await page.goBack();
  // The list still shows the right record without its URL; a reload has only the URL.
  await expect(recordTitle(rows(page).nth(2))).toBeVisible();
  await page.reload();
  await expect(recordTitle(rows(page).nth(2))).toHaveAttribute("aria-current", "true");
  await expect(openRecord(page)).toBeVisible();
});

test("a bulk edit adds a link to every selected row, stages, and saves", async ({ page }) => {
  // Wide enough that the Attendees relation column stays in the table beside
  // the open record (SPEC-0126 US4).
  await page.setViewportSize({ width: 1920, height: 900 });
  await page.goto("/notes/tv-meeting");
  await expect(rows(page)).toHaveCount(8);

  await page.getByRole("checkbox", { name: "Select Harbor review, September 1" }).check();
  await page.getByRole("checkbox", { name: "Select Lantern review, October 2" }).check();

  const bar = page.getByRole("toolbar", { name: "Edit selected rows" });
  await expect(bar).toContainText("2 selected");

  const attendees = bar.getByLabel("Add Attendees");
  await expect(attendees).toBeEnabled();
  const bob = await attendees.locator("option", { hasText: /bob/i }).getAttribute("value");
  await attendees.selectOption(bob ?? "");

  await expect(page.getByText("2 staged changes", { exact: true })).toBeVisible();

  const committed = page.waitForResponse(
    (response) =>
      response.url().includes("/api/v1/edit-sessions/") && response.url().endsWith("/commit"),
  );

  await page.getByRole("button", { name: "Save", exact: true }).click();
  expect((await committed).ok()).toBeTruthy();
  await expect(page.locator(".ontology-edit-bar")).toHaveCount(0);

  for (const title of ["Harbor review, September 1", "Lantern review, October 2"]) {
    await expect(rows(page).filter({ hasText: title })).toContainText(/bob/i);
  }
});

test("dismissing a bulk selection returns focus to a row at the reading position", async ({
  page,
}) => {
  await page.goto("/notes/tv-meeting");
  await expect(rows(page)).toHaveCount(8);
  const selectAll = page.getByRole("checkbox", { name: "Select all shown rows" });

  const clear = page
    .getByRole("toolbar", { name: "Edit selected rows" })
    .getByRole("button", { name: /^Clear/ });

  await selectAll.check();
  await clear.press("Escape");
  await expect(recordTitle(rows(page).first())).toBeFocused();
  await page.setViewportSize({ width: 1280, height: 300 });
  await selectAll.check();
  const wrap = page.locator(".configured-view:visible .rz-sheet");

  // Short of the end, where the bar leaving would move the last rows.
  const before = await wrap.evaluate((el) => {
    el.scrollTop = 100;

    return el.scrollTop;
  });

  expect(before).toBeGreaterThan(0);

  await clear.press("Escape");

  const focused = wrap.locator(".rz-row:focus-within");
  await expect(focused).toBeInViewport();
  expect(await wrap.evaluate((el) => el.scrollTop)).toBe(before);
  expect(
    await focused.evaluate((el) => {
      const r = el.getBoundingClientRect();
      const viewport = el.closest(".rz-sheet")!.getBoundingClientRect();
      const y = (Math.max(r.top, viewport.top) + Math.min(r.bottom, viewport.bottom)) / 2;

      return el.contains(document.elementFromPoint((viewport.left + viewport.right) / 2, y));
    }),
  ).toBe(true);
});

test("the type Briefing splits blanks by stage and opens its Table", async ({ page }) => {
  await page.goto("/notes/tv-work-item");
  await chooseView(page, "Briefing");
  const frame = page.frameLocator("iframe.experience-frame[data-shown]");
  await expect(frame.locator("script[src*='tailwind.js']")).toHaveCount(0);

  const row = (name: string | RegExp) => frame.getByRole("row", { name });
  const leaf = frame.getByRole("region", { name: "Open record" });

  // Five work items have no next step; the shipped and the cancelled one wait in a closed band.
  await expect(frame.locator(".rz-answer")).toContainText(
    "3 unfinished work items have no next step.",
  );
  await expect(
    frame.getByRole("heading", { name: "Unfinished, with no next step 3" }),
  ).toBeVisible();
  await expect(leaf).toContainText("Every open item names its next step.");
  const finished = frame.getByRole("button", { name: "Shipped or cancelled, with no next step 2" });
  await expect(finished).toHaveAttribute("aria-expanded", "false");
  await finished.click();
  await expect(finished).toHaveAttribute("aria-expanded", "true");
  await expect(row(/^Cancelled Jetty sign cleanup/)).toHaveCount(1);

  // Eight of ten work items have review meetings.
  await expect(row(/^2 work items have no linked review meeting/)).toBeVisible();
  await expect(row(/^Stages 2 backlog/)).toBeVisible();
  await expect(row(/Project On 9 of 10 work items/)).toBeVisible();
  await expect(row(/^7 other notes link to these work items/)).toContainText("7 review meetings");

  await frame.getByRole("button", { name: "Open these 3 in Table" }).click();
  await expect(selectedView(page)).toHaveText("Table");
  // The Table shows only those three records, for this visit.
  await expect(
    page.getByRole("status").filter({ hasText: "Showing only the 3 records you chose." }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Show all" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Showing only" })).toHaveCount(0);

  // A dated type charts its primary date by month.
  await page.goto("/notes/tv-meeting");
  await chooseView(page, "Briefing");
  await row(/^Date by month/).click();
  await expect(leaf.getByRole("img", { name: /^Date per month, Aug 2026 to / })).toBeVisible();
  await expect(frame.getByRole("heading", { name: /^Unfinished/ })).toHaveCount(0);
});

test("the type Briefing lists the records behind an optional check, and opens each one", async ({
  page,
}) => {
  await page.goto("/notes/tv-work-item");
  await chooseView(page, "Briefing");
  const frame = page.frameLocator("iframe.experience-frame[data-shown]");
  const leaf = frame.getByRole("region", { name: "Open record" });

  const row = frame.getByRole("row", { name: /^2 work items have no linked review meeting/ });
  await expect(row).toContainText("Gangway repaint and Jetty sign cleanup");
  await row.click();
  await expect(leaf.getByRole("button", { name: "Open these 2 in Table" })).toBeVisible();
  await expect(leaf.getByRole("link", { name: "Gangway repaint" })).toBeVisible();
  await leaf.getByRole("link", { name: "Jetty sign cleanup" }).click();

  const tabs = page.getByRole("tablist", { name: "Open notes" }).getByRole("tab");
  await expect(tabs.filter({ hasText: "Jetty sign cleanup" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
});

for (const width of [1100, 1440]) {
  test(`the open record sits beside the list at ${width}px, and a group folds and opens`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/notes/tv-work-item");
    await chooseView(page, "Table");

    const group = bands(page).locator("[aria-expanded=true]").last();
    await expect(group).toBeVisible();
    const before = await rows(page).count();
    await group.click();
    await expect.poll(() => rows(page).count()).toBeLessThan(before);
    await bands(page).locator("[aria-expanded=false]").last().click();
    await expect(rows(page)).toHaveCount(before);

    const record = openRecord(page);
    const row = rows(page).filter({ hasText: "Anchor chain inspection" });
    await lastValue(row).click();
    await expect(record.getByRole("heading", { name: "Anchor chain inspection" })).toBeVisible();

    // The page is wide enough for both at 1440. At 1100 the record covers the list.
    const back = page.getByRole("button", { name: "Back to list" });

    if (width === 1100) {
      await expect(row).toBeHidden();
      await back.click();
      await expect(row).toBeVisible();
      await expect(recordTitle(row)).toBeFocused();
      await page.getByRole("button", { name: "Find in view", exact: true }).click();
      await expect(page.getByRole("searchbox", { name: "Search view" })).toBeFocused();
      await page.keyboard.press("Escape");
      await page.keyboard.press("Meta+f");
      await expect(page.getByRole("searchbox", { name: "Search view" })).toBeFocused();
    } else {
      const [list, leaf] = [await row.boundingBox(), await record.boundingBox()];
      expect(leaf!.x).toBeGreaterThanOrEqual(list!.x + list!.width - 1);
      await expect(back).toBeHidden();
    }

    await expect(page.getByRole("button", { name: "Display options" })).toBeVisible();
  });
}

test("Action Items keep a long action within two lines", async ({ page }) => {
  await page.goto("/notes?view=action-items");

  const title = recordTitle(rows(page).first());

  await expect(title).toBeVisible();

  const layout = await title.evaluate((element) => {
    element.textContent =
      "Follow up on the harbor inspection before the next planning meeting. ".repeat(12);

    return {
      clamp: getComputedStyle(element).webkitLineClamp,
      height: element.getBoundingClientRect().height,
      lineHeight: Number.parseFloat(getComputedStyle(element).lineHeight),
    };
  });

  expect(layout.clamp).toBe("2");
  expect(layout.height).toBeCloseTo(layout.lineHeight * 2, 0);
});
