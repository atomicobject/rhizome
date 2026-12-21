import { expect, type Page, test } from "./fixtures";
import { chooseView, openFilterMenu, workspaceView } from "./workspaceView";

// Synthetic Tv* types from tests/e2e/fixtures/type-views: one per SPEC-0112 shape.

const selectedView = (page: Page) => workspaceView(page).locator("[aria-pressed=true]");

/** The Filter popover's quick filters, which were the header facet line. */
async function facets(page: Page) {
  await openFilterMenu(page);

  return page.getByRole("group", { name: "Quick filters" });
}

const count = (page: Page) => page.locator(".view-header__count");

const rows = (page: Page) => page.locator("tr.configured-view__row");

const footer = (page: Page) => page.locator(".configured-view__footer-status");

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
    const caret = group.locator(".configured-view__disclosure-icon");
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
  const months = page.locator(".configured-view__group-row");
  await expect(months).toHaveText([/Oct 2026\s*2/, /Sep 2026\s*3/, /Aug 2026\s*3/]);

  // Catalog: grouped by its category enum in declaration order.
  await page.goto("/notes/tv-guide");
  await expect(selectedView(page)).toContainText("Table");
  await expect(page.locator(".configured-view__group-row")).toHaveText([
    /Howto\s*2/,
    /Reference\s*2/,
    /Explanation\s*1/,
  ]);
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
  // One of the five is Cancelled, a dropped stage whose group starts collapsed.
  await expect(footer(page)).toContainText("5 rows");
  await expect(rows(page)).toHaveCount(4);
  await expect(
    page.getByRole("button", { name: /Remove filter Next step is empty/ }),
  ).toBeVisible();

  await applied.click();
  await (await facets(page)).getByRole("button", { name: "Doing 3" }).click();
  await expect(footer(page)).toContainText("3 rows");
  await expect(rows(page)).toHaveCount(3);
  await expect(
    page.getByRole("button", { name: /Remove filter Stage is any of Doing/ }),
  ).toBeVisible();
});

test("a selected row shows as a record in the right rail and opens in a tab", async ({ page }) => {
  await page.goto("/notes/tv-work-item");
  await chooseView(page, "Table");

  // A click beside the title selects the row; it does not open the note.
  const row = rows(page).filter({ hasText: "Anchor chain inspection" });
  await row.locator("td").last().click();

  const record = page.getByRole("article", { name: "Selected record Anchor chain inspection" });
  await expect(record).toBeVisible();
  await expect(record).toContainText(
    "Inspect the anchor chain links before the storm season starts.",
  );
  await expect(record.getByRole("region", { name: "Review meetings" })).toContainText(
    "Harbor review, August 4",
  );

  await record.getByRole("button", { name: "Open Anchor chain inspection" }).click();
  await expect(
    page.getByRole("tablist", { name: "Open notes" }).getByRole("tab", { selected: true }),
  ).toContainText("Anchor chain inspection");
});

test("a bulk edit adds a link to every selected row, stages, and saves", async ({ page }) => {
  // Wide enough that the Attendees relation column stays in the table rather
  // than moving to the Record pane (SPEC-0126 US4).
  await page.setViewportSize({ width: 1680, height: 900 });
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
  await expect(rows(page).first()).toBeFocused();
  await page.addStyleTag({ content: ".configured-view__table-wrap { max-height: 175px }" });
  await selectAll.check();
  const table = rows(page).first().locator("xpath=ancestor::table");
  const wrap = table.locator("..");

  const before = await wrap.evaluate((el) => {
    el.scrollTop = el.scrollHeight;

    return el.scrollTop;
  });

  expect(before).toBeGreaterThan(0);

  await clear.press("Escape");

  const focused = table.locator("tr:focus");
  await expect(focused).toBeInViewport();
  expect(await wrap.evaluate((el) => el.scrollTop)).toBe(before);
  expect(
    await focused.evaluate((el) => {
      const r = el.getBoundingClientRect();
      const viewport = el.closest(".configured-view__table-wrap")!.getBoundingClientRect();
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
  test(`Record stays docked at ${width}px and footer expands named groups`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/notes/tv-work-item");
    await chooseView(page, "Table");

    const expand = footer(page)
      .getByRole("button", { name: /^Expand / })
      .first();

    await expect(expand).toBeVisible();

    const before = await rows(page).count();

    await expand.click();
    await expect.poll(() => rows(page).count()).toBeGreaterThan(before);
    await rows(page).filter({ hasText: "Anchor chain inspection" }).locator("td").last().click();

    const pane = page.locator("#notes-right-pane");

    if (width === 1100) await page.getByRole("button", { name: "Show right pane" }).click();

    await expect(pane).toBeVisible();

    if (width === 1100) {
      await page.getByRole("button", { name: "Find in view", exact: true }).click();
      await expect(page.getByRole("searchbox", { name: "Search view" })).toBeFocused();
      await page.keyboard.press("Escape");
      await page.keyboard.press("Meta+f");
      await expect(page.getByRole("searchbox", { name: "Search view" })).toBeFocused();
      await page.keyboard.press("Escape");
    }

    const layout = await pane.evaluate((element) => ({
      position: getComputedStyle(element).position,
      shadow: getComputedStyle(element).boxShadow,
      top: element.getBoundingClientRect().top,
      frameTop: element.closest(".notes-shell__frame")?.getBoundingClientRect().top,
    }));

    expect(layout.position).toBe("relative");
    expect(layout.shadow).toBe("none");
    expect(layout.top).toBe(layout.frameTop);
    await expect(page.getByRole("button", { name: "Display options" })).toBeVisible();
  });
}

test("Action Items keep long action and source text within two lines", async ({ page }) => {
  await page.goto("/notes?view=action-items");

  const row = page.locator(".configured-view__row--action").first();

  await expect(row).toBeVisible();

  const layout = await row.evaluate((element) => {
    const action = element.querySelector(".configured-view__scalar-cell");
    const source = element.querySelector(".configured-view__source-link a");

    if (!action || !source) throw new Error("Missing action or source");
    action.textContent =
      "Follow up on the harbor inspection before the next planning meeting. ".repeat(12);
    source.textContent =
      "Harbor planning decisions and inspection notes for the winter season".repeat(3);

    return [action, source].map((cell) => ({
      clamp: getComputedStyle(cell).webkitLineClamp,
      height: cell.getBoundingClientRect().height,
      lineHeight: Number.parseFloat(getComputedStyle(cell).lineHeight),
    }));
  });

  for (const cell of layout) {
    expect(cell.clamp).toBe("2");
    expect(cell.height).toBeCloseTo(cell.lineHeight * 2, 0);
  }
});
