import { readFile, rename, writeFile } from "node:fs/promises";
import path from "node:path";
import { expect, test, type Page } from "@playwright/test";

import { h1, openLeaf } from "./area-fixtures";
import { area, consoleErrors, content as frame, leaf, list, record, row, tab } from "./kb";

// The Knowledge site (SPEC-0135 R9) on the legacy fixture (testdata/ao-kb-legacy, AO schema 5),
// served by playwright.ao-kb.config.ts's second server. The topic map, the holdings matrix, and
// Sources by date are three of the Knowledge page's tabs.

/** A list says how many it holds; it draws the first 40. */
const listed = (page: Page, count: string) =>
  expect(frame(page).getByRole("status").filter({ hasText: count })).toHaveText(count);

for (const source of ["artifacts/plans/service-plan.md", "sources/documents/schedule-memo.md"]) {
  test(`an HTML link from ${source} opens the boarding section`, async ({ page }) => {
    await page.goto(record(source));
    const link = frame(page).getByRole("link", { name: "Boarding instructions" });
    await link.click();
    await expect(page).toHaveURL(
      /note=sources%2Fdocuments%2Fferry-handbook%23appendix\.html[^#]*#r%C3%A9sum%C3%A9$/,
    );

    const document = page.frameLocator(
      'iframe[title="Interactive HTML note: sources/documents/ferry-handbook#appendix.html"]',
    );

    await expect(document.getByRole("heading", { name: "Boarding instructions" })).toBeInViewport();
    await page.reload();
    await expect(document.getByRole("heading", { name: "Boarding instructions" })).toBeInViewport();
  });
}

test("Knowledge to concept to assertion to source, and Back", async ({ page }) => {
  const errors = consoleErrors(page);
  await page.goto(area("overview"));
  const f = frame(page);
  await expect(h1(page, "Knowledge")).toBeVisible();
  await expect(
    f.getByText("1 of 43 claims is in no topic. 4 topics, with 2 recorded links between them."),
  ).toBeVisible();
  await expect(f.getByRole("link", { name: "All 43 claims", exact: true })).toHaveAttribute(
    "href",
    /presentation=ao-kb\.assertions/,
  );
  await expect(tab(page, /^(Topics|Map|Holdings|Sources)/)).toHaveCount(4);

  // The map is one tab stop; its first mark is the topic with the most claims.
  await tab(page, "Map").click();
  const map = f.getByRole("group", { name: /^Topic map, 4 topics/ });
  await map.getByRole("link").first().focus();
  await expect(f.getByRole("tooltip")).toContainText("Timetable");
  await page.keyboard.press("ArrowRight");
  await expect(f.getByRole("tooltip")).toContainText("Tickets");
  await page.keyboard.press("ArrowLeft");
  await page.keyboard.press("Enter");
  await expect(
    leaf(page).getByRole("heading", { name: "Timetable", exact: true, level: 2 }),
  ).toBeVisible();
  await openLeaf(page);
  await expect(page).toHaveURL(/note=concepts%2Ftimetable.md/);
  await expect(h1(page, "Timetable")).toBeVisible();
  await expect(f.getByRole("heading", { name: "Statements 7", level: 2 })).toBeVisible();
  await row(page, "Where it sits").getByRole("button").click();
  await expect(
    leaf(page).getByRole("group", {
      name: "Where it sits on the topic map. Arrow keys move between topics by number of claims; Enter opens one.",
    }),
  ).toBeVisible();

  await row(page, /^FactBody linked/)
    .getByRole("link")
    .click();
  await openLeaf(page);
  await expect(h1(page, "Body linked")).toBeVisible();
  const source = row(page, "ferry handbook");
  await expect(source).toContainText("No passage recorded");
  await expect(source).toContainText("Nov 20");
  await leaf(page).getByRole("link", { name: "Open in source", exact: true }).click();
  await expect(h1(page, "ferry handbook")).toBeVisible();

  await page.goBack();
  await expect(h1(page, "Body linked")).toBeVisible();
  await page.goBack();
  await expect(h1(page, "Timetable")).toBeVisible();
  expect(errors).toEqual([]);
});

test("a matrix cell, by keyboard, opens a list whose count is the cell's", async ({ page }) => {
  const errors = consoleErrors(page);
  await page.goto(area("overview", { tab: "holdings" }));
  const grid = frame(page).getByRole("grid");
  await grid.getByRole("rowheader").first().focus();

  // Row header, then fact, customer-voice, need, observation, tribal-knowledge, rule.
  for (let i = 0; i < 6; i++) await page.keyboard.press("ArrowRight");

  await expect(frame(page).getByRole("tooltip")).toContainText("Timetable · rule");
  await expect(frame(page).getByRole("tooltip")).toContainText("21 claims");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/presentation=ao-kb.assertions/);
  await expect(page).toHaveURL(/assertionKind=rule/);
  await expect(page).toHaveURL(/concept=concepts%2Ftimetable.md/);
  await listed(page, "21 assertions");
  expect(errors).toEqual([]);
});

test("the stored-confidence cell lists hypothesis and guess for its concept", async ({ page }) => {
  await page.goto(area("overview", { tab: "holdings" }));

  const timetable = frame(page)
    .getByRole("row")
    .filter({ has: frame(page).getByRole("rowheader", { name: "Timetable" }) });

  const cell = timetable.getByRole("gridcell").last();
  await expect(cell).toHaveAttribute(
    "aria-label",
    /Stored confidence: hypothesis or guess, 3 claims/,
  );
  await cell.click();
  await expect(page).toHaveURL(/confidence=hypothesis%2Cguess/);
  await listed(page, "3 assertions");
});

test("a concept's count on Concepts agrees with the Assertions list filtered by it", async ({
  page,
}) => {
  await page.goto(list("concept"));
  await expect(row(page, "Timetable")).toContainText("31");
  await row(page, "Timetable").getByRole("link").click();
  await leaf(page).getByRole("link", { name: "31 claims", exact: true }).click();
  await listed(page, "31 assertions");
});

test("a kind in the menu lists as many as it counts, keeping the other filters", async ({
  page,
}) => {
  await page.goto(list("assertion", { concept: "concepts/timetable.md" }));
  await listed(page, "31 assertions");
  const kind = frame(page).getByRole("combobox", { name: "Kind" });
  await expect(kind.locator("optgroup", { hasText: "Rule" })).toHaveAttribute(
    "label",
    /Intent and rules/,
  );
  await expect(kind.getByRole("option", { name: "Decision (1)" })).toBeAttached();
  await kind.selectOption("decision");
  await expect(page).toHaveURL(/assertionKind=decision/);
  await expect(page).toHaveURL(/concept=concepts%2Ftimetable.md/);
  await listed(page, "1 assertion");
});

test("a Curation gap opens its list, and suggestions keep their recorded statuses", async ({
  page,
}) => {
  const errors = consoleErrors(page);
  await page.goto(area("review"));
  const f = frame(page);
  await expect(tab(page, /^Gaps/)).toHaveAttribute("aria-selected", "true");

  const band = (name: string) =>
    f.getByRole("row").filter({ has: f.getByRole("heading", { name, exact: true, level: 2 }) });

  await expect(row(page, "Fare is flat").last()).toBeVisible();
  await band("Claims in no topic 1").getByRole("link", { name: "Claims" }).click();
  await expect(page).toHaveURL(/gap=assertion-no-concept/);
  await listed(page, "1 assertion");
  await expect(row(page, "Orphan claim")).toBeVisible();
  await page.goBack();
  await f.getByRole("link", { name: "Sources", exact: true }).last().click();
  await expect(page).toHaveURL(/presentation=ao-kb.sources/);
  await page.goto(area("review", { tab: "suggestions" }));
  await expect(f.getByText("2 suggestions wait on a review.")).toBeVisible();
  await expect(band("Pending suggestions 2")).toBeVisible();
  await expect(band("Parked suggestions 1")).toBeVisible();
  await expect(f.getByText(/Archived suggestions.* are not listed/)).toBeVisible();
  expect(errors).toEqual([]);
});

test("Sources by date is one tab stop; arrows move by date and Enter opens a source", async ({
  page,
}) => {
  await page.goto(area("overview", { tab: "sources" }));
  const chart = frame(page).getByRole("group", { name: /^Sources by date, 5 dated sources/ });
  await chart.getByRole("link").first().focus();
  await page.keyboard.press("Home");
  await expect(frame(page).getByRole("tooltip")).toContainText("ferry handbook");
  await expect(frame(page).getByRole("tooltip")).toContainText("Recorded date");
  await page.keyboard.press("End");
  await page.keyboard.press("Enter");
  await expect(leaf(page).getByRole("heading", { name: "storm briefing", level: 2 })).toBeVisible();
  await openLeaf(page);
  await expect(page).toHaveURL(/presentation=ao-kb.source/);
});

for (const [slug, inline, landing] of [
  ["recorded-passage", "Lines", "It cites these words:"],
  ["bad-locator", "Passage not found", "Passage not found, so nothing is marked."],
  [
    "not-body-linked",
    "No passage recorded",
    "This source does not link to the claim, and no passage is recorded.",
  ],
  ["body-linked", "No passage recorded", "The place the note links to it is marked below."],
] as const) {
  test(`Open in source: ${slug} passes the assertion and lands on its state`, async ({ page }) => {
    const assertion = `assertions/${slug}.md`;
    await page.goto(record(assertion));
    await expect(frame(page).locator('[data-row^="citation:"]:visible')).toContainText(inline);
    await leaf(page).getByRole("link", { name: "Open in source", exact: true }).click();
    await expect(page).toHaveURL(/presentation=ao-kb\.source/);
    expect(new URL(page.url()).searchParams.get("assertion")).toBe(assertion);
    await expect(frame(page).getByRole("status").filter({ hasText: "Opened from" })).toContainText(
      landing,
    );
    const marks = frame(page).locator(".rz-markdown-mark");
    await expect(marks).toHaveCount(slug === "body-linked" ? 1 : 0);

    if (slug !== "body-linked") return;
    // The first authored link sits in a loose list item's paragraph, as a reference-style link
    // after a fence that only mentions the assertion. Exactly that paragraph is marked.
    await expect(marks).toHaveJSProperty("tagName", "P");
    await expect(marks.locator("xpath=..")).toHaveJSProperty("tagName", "LI");
    await expect(
      marks.getByRole("link", { name: "the boarding claim", exact: true }),
    ).toHaveAttribute("href", /note=assertions%2Fbody-linked\.md/);
    await expect(marks).toBeInViewport();
    await expect(frame(page).locator(".ak-body pre code")).toContainText("[[body-linked]]");
    await expect(frame(page).locator(".ak-body pre a")).toHaveCount(0);
    await expect(frame(page).locator(".ak-body ul")).toHaveCSS("list-style-type", "disc");
    await expect(frame(page).locator(".ak-body ol")).toHaveCSS("list-style-type", "decimal");
    const external = frame(page).getByRole("link", { name: "crew reference", exact: true });
    await expect(external).toHaveCSS("text-decoration-line", "underline");
    expect(await external.evaluate((el) => getComputedStyle(el).color)).toBe(
      await marks.getByRole("link").evaluate((el) => getComputedStyle(el).color),
    );
  });
}

test("a cited source that does not resolve offers no Open in source", async ({ page }) => {
  await page.goto(record("assertions/missing-source.md"));
  await expect(row(page, "no-such-source")).toContainText("Source not found");
  await expect(leaf(page)).toContainText("The source it names was not found");
  await expect(leaf(page).getByRole("link", { name: "Open in source" })).toHaveCount(0);
});

test("a filtered list survives a reload and a copied URL", async ({ page, context }) => {
  await page.goto(list("assertion", { concept: "concepts/timetable.md", assertionKind: "rule" }));
  await listed(page, "21 assertions");
  await page.reload();
  await listed(page, "21 assertions");
  const copy = await context.newPage();
  await copy.goto(page.url());
  await listed(copy, "21 assertions");
  await copy.close();
});

test("a source's assertion param survives a reload and a copied URL", async ({ page, context }) => {
  const linked = (p: Page) => leaf(p).getByText("The place the note links to it is marked below.");

  await page.goto(
    record("sources/documents/ferry-handbook.md", "source", {
      assertion: "assertions/body-linked.md",
    }),
  );
  await expect(linked(page)).toBeVisible();
  await page.reload();
  await expect(linked(page)).toBeVisible();
  const copy = await context.newPage();
  await copy.goto(page.url());
  await expect(linked(copy)).toBeVisible();
  await copy.close();
});

test("a source keeps its scroll position when an edit shifts the citation highlight", async ({
  page,
  request,
}) => {
  const note = "sources/documents/ferry-handbook.md";
  const { vaultPath } = await (await request.get("/api/v1/status")).json();
  const file = path.join(vaultPath, note);
  const original = await readFile(file, "utf8");
  // Blank lines move the source offset without adding height above the citation.
  const updated = original.replace("\n- Boarding:", `${"\n".repeat(100)}- Updated boarding:`);
  expect(updated).not.toBe(original);

  await page.setViewportSize({ width: 1280, height: 320 });
  await page.goto(
    `/notes?note=${note}&presentation=ao-kb.source&assertion=assertions/body-linked.md`,
  );
  const f = frame(page);
  const mark = f.locator(".rz-markdown-mark:visible");
  await expect(mark).toContainText("Boarding:");
  await expect(mark).toBeInViewport();
  const nextAssertion = row(page, "Handbook rule 01").getByRole("link");
  await expect(nextAssertion).toBeAttached();

  // The note scrolls in its own surface beside the list.
  const scroller = f.locator(".rz-leaf-scroll:visible");

  const offset = await mark.evaluate((el) => {
    const surface = el.closest(".rz-leaf-scroll")!;
    const below = el.getBoundingClientRect().bottom - surface.getBoundingClientRect().top;
    surface.scrollTop += Math.ceil(below + 100);

    return surface.scrollTop;
  });

  await expect(mark).not.toBeInViewport();

  try {
    await writeFile(`${file}.tmp`, updated);
    await rename(`${file}.tmp`, file);
    await expect(mark).toContainText("Updated boarding:", { timeout: 15000 });
    await expect(mark.getByRole("link", { name: "the boarding claim" })).toBeVisible();
    // The note is briefly shorter until its citation is read again.
    await expect.poll(() => scroller.evaluate((el) => el.scrollTop)).toBe(offset);
    await expect(mark).not.toBeInViewport();

    // The rest only follows links, so it gets a window tall enough to show them.
    await page.setViewportSize({ width: 1280, height: 800 });
    await nextAssertion.click();
    await openLeaf(page);
    await expect(h1(page, "Handbook rule 01")).toBeVisible();
    await leaf(page).getByRole("link", { name: "Open in source", exact: true }).click();
    await expect(page).toHaveURL(/[?&]assertion=assertions%2Fhandbook-rule-01\.md/);
    await expect(mark).toContainText("Fares:");
    await expect(mark).toBeInViewport();
  } finally {
    await writeFile(`${file}.tmp`, original);
    await rename(`${file}.tmp`, file);
  }
});

const noteTab = (page: Page, name: RegExp) =>
  page.getByRole("tablist", { name: "Open notes" }).getByRole("tab", { name });

// A marker set in the experience frame's window on the first call; a new frame would not have it.
async function frameIdentity(page: Page) {
  const iframe = await page.locator("main iframe.experience-frame").elementHandle();

  return (await iframe!.contentFrame())!.evaluate(() => {
    const w: Window & { kbFrame?: number } = window;
    w.kbFrame ??= Math.random();

    return w.kbFrame;
  });
}

test("records opened in new tabs share one experience frame, and each tab returns to its record", async ({
  page,
}) => {
  const errors = consoleErrors(page);

  const landing = frame(page).getByRole("status").filter({ hasText: "Opened from" });

  const map = frame(page).getByRole("group", { name: /^Topic map, 4 topics/ });

  await page.goto(area("overview", { tab: "map" }));
  await expect(h1(page, "Knowledge")).toBeVisible();
  const identity = await frameIdentity(page);

  // Each record opens in a tab of its own: Timetable from the Knowledge page, then an assertion
  // and its source.
  await map.getByRole("link").first().focus();
  await page.keyboard.press("Enter");
  await openLeaf(page);
  await expect(h1(page, "Timetable")).toBeVisible();
  await row(page, /^FactBody linked/)
    .getByRole("link")
    .click();
  await openLeaf(page);
  await expect(h1(page, "Body linked")).toBeVisible();
  await leaf(page).getByRole("link", { name: "Open in source", exact: true }).click();
  await expect(h1(page, "ferry handbook")).toBeVisible();
  await expect(landing).toContainText("The place the note links to it is marked below.");

  // Two retained source pages each keep their own citation target and scroll position.
  await noteTab(page, /^Timetable/).click();
  await row(page, "Winter schedule thin").getByRole("link").click();
  await openLeaf(page);
  await expect(h1(page, "Winter schedule thin")).toBeVisible();
  await leaf(page).getByRole("link", { name: "Open in source", exact: true }).click();
  await expect(h1(page, "schedule memo")).toBeVisible();
  const activeMark = frame(page).locator(".rz-markdown-mark:visible");
  await expect(activeMark).toHaveCount(1);
  await expect(
    activeMark.getByRole("link", { name: "Winter crossings", exact: true }),
  ).toBeVisible();
  await expect(activeMark).toBeInViewport();

  // From the Knowledge page again, Tickets.
  await noteTab(page, /^Knowledge$/).click();
  await map.getByRole("link").first().focus();
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("Enter");
  await expect(leaf(page).getByRole("heading", { name: "Tickets", level: 2 })).toBeVisible();
  await openLeaf(page);
  await expect(h1(page, "Tickets")).toBeVisible();
  await expect(noteTab(page, /Tickets/)).toHaveAttribute("aria-selected", "true");

  // Returning to a tab shows its record; the source keeps the assertion it was opened from.
  await noteTab(page, /ferry handbook/i).click();
  await expect(h1(page, "ferry handbook")).toBeVisible();
  await expect(landing).toContainText("The place the note links to it is marked below.");
  await expect(activeMark).toHaveCount(1);
  await expect(
    activeMark.getByRole("link", { name: "the boarding claim", exact: true }),
  ).toBeVisible();
  await expect(activeMark).toBeInViewport();
  await noteTab(page, /schedule memo/i).click();
  await expect(
    activeMark.getByRole("link", { name: "Winter crossings", exact: true }),
  ).toBeVisible();
  await expect(activeMark).toBeInViewport();
  await noteTab(page, /^Timetable/).click();
  await expect(h1(page, "Timetable")).toBeVisible();
  await noteTab(page, /Tickets/).click();
  await expect(h1(page, "Tickets")).toBeVisible();

  await expect(page.locator("main iframe:not(.panel-frame)")).toHaveCount(1);
  expect(await frameIdentity(page)).toBe(identity);
  expect(errors).toEqual([]);
});

const scopedMap = async (page: Page, path: string, view: string) => {
  await page.goto(record(path, view));
  await row(page, "Where it sits").getByRole("button").click();

  return leaf(page).getByRole("region", { name: "Where it sits on the topic map" });
};

test("a scoped map's caption names only what it draws", async ({ page }) => {
  const section = await scopedMap(page, "concepts/timetable.md", "concept");
  const map = section.locator("svg");
  await expect(map.locator("a.ak-mark")).toHaveCount(3);
  await expect(map.locator(".ak-node-faint")).toHaveCount(0);
  await expect(map.locator("line")).toHaveCount(2);
  const caption = section.locator(".rz-caption");
  await expect(caption).toContainText("Lines join the topics recorded as related.");
  await expect(caption).toContainText("1 other topic of the KB lies outside this crop.");
  await expect(caption).not.toContainText("faint");
});

// Weather has no Related Concepts and sits apart; storm-briefing is cited by no assertion in a
// concept; fare-review's scope is one concept with nothing near it.
for (const [path, view, text] of [
  ["concepts/weather.md", "concept", "No other topic falls inside its crop"],
  ["artifacts/reviews/fare-review.md", "artifact", "No other topic falls inside its crop"],
  ["sources/meetings/storm-briefing.md", "source", "This record's scope holds no topic"],
] as const) {
  test(`${path} has nothing to draw on its scoped map, and says why`, async ({ page }) => {
    const section = await scopedMap(page, path, view);
    const note = section.getByRole("note");
    await expect(note).toContainText("Not enough to draw yet");
    await expect(note).toContainText(text);
    await expect(section.locator("svg")).toHaveCount(0);

    // The two with no dated source say so too, in place of an axis with nothing marked on it.
    if (view !== "source")
      await expect(
        leaf(page).getByRole("region", { name: "When its sources are dated" }).getByRole("note"),
      ).toContainText("This record's scope holds no dated source to mark among the 5");
    await note.getByRole("link", { name: /the KB's topic map/i }).click();
    await expect(page).toHaveURL(/view=ao-kb.overview&tab=map/);
  });
}

test("Curation discloses incomplete document counts", async ({ page }) => {
  await page.route("**/api/v1/graphql", async (route) => {
    const response = await route.fetch();
    const body = await response.json();

    if (body.data?.submission && body.extensions?.typedRoots?.submission) {
      body.extensions.typedRoots.submission = {
        ...body.extensions.typedRoots.submission,
        returnedCount: 5000,
        hasMore: true,
        nextOffset: 5000,
        status: "capped",
      };
    }

    await route.fulfill({ response, json: body });
  });
  await page.goto(area("review", { tab: "suggestions" }));
  await expect(frame(page).getByRole("status").filter({ hasText: "Incomplete" })).toHaveText(
    "Incomplete: submission read 5,000 records (capped). Counts here cover only what was read.",
  );
});

test("a topic row exposes the records behind its member count", async ({ page, request }) => {
  await page.goto(area("overview"));

  const topic = row(page, "Timetable");

  await expect(topic).toBeVisible();
  const descriptor = await topic.getAttribute("data-rhizome-cite");
  expect(descriptor).toBeTruthy();
  const { inspection } = JSON.parse(descriptor!);
  expect(inspection.primary.notePath).toContain("concept");
  const lookup = inspection.lookups[0];
  const response = await request.post("/api/v1/graphql", { data: lookup.arguments });
  expect(response.ok()).toBe(true);
  const result = await response.json();
  expect(result.errors).toBeUndefined();
  const concept = result.data.node;

  const memberPaths = new Set(
    [...concept.linkedAssertions, ...concept.linkingAssertions].map(
      (record: { path: string }) => record.path,
    ),
  );

  expect(memberPaths.size).toBe(inspection.values.members);

  for (const entry of inspection.related) {
    if (entry.role === "member assertion") expect(memberPaths.has(entry.ref.notePath)).toBe(true);
  }

  await page.getByRole("button", { name: "Select for chat", exact: true }).click();
  await topic.click();
  await page
    .getByRole("region", { name: "Select for chat" })
    .getByRole("button", { name: "Attach" })
    .click();
  await page.getByRole("button", { name: "Citation 1: Timetable", exact: true }).click();
  await page.getByRole("button", { name: "Open source" }).click();
  await expect(topic).toHaveAttribute("data-cited-source", "");
});

test("drift group actions stay usable in a knowledge-only vault without a product model", async ({
  page,
}) => {
  await page.goto(area("review", { tab: "drift" }));
  const f = frame(page);
  const band = f.getByRole("row", { name: /^No sync date to compare/ });
  const addDates = band.getByRole("button", { name: "Add all the dates" });

  await expect(addDates).toBeEnabled();
  await expect(
    f.getByText("The product model's bindings are not ready, so its files are not compared."),
  ).toBeVisible();
  await addDates.click();

  const chatPanel = page.getByRole("tabpanel", { name: "Chat" });
  await expect(chatPanel).toBeVisible();
  const composer = chatPanel.getByRole("textbox").first();
  await expect(composer).toContainText("artifacts/plans/service-plan.md");
  await expect(composer).toContainText("artifacts/reviews/fare-review.md");
});
