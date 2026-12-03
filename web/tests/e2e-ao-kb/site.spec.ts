import { readFile, rename, writeFile } from "node:fs/promises";
import path from "node:path";
import { expect, test, type Page } from "@playwright/test";

import { area, consoleErrors, content as frame, list, record } from "./kb";

// The Knowledge site (SPEC-0135 R9) on the legacy fixture (testdata/ao-kb-legacy, AO schema 5),
// served by playwright.ao-kb.config.ts's second server. The topic map, the holdings matrix, and
// Sources by date are the Knowledge page's three tabs.

async function assertionsShown(page: Page) {
  const heading = frame(page).getByRole("region", { name: "Assertions", exact: true });
  await expect(heading).toBeVisible();

  return heading.locator("tbody tr");
}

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

for (const colorScheme of ["light", "dark"] as const) {
  test.describe(`${colorScheme} appearance`, () => {
    test.use({ colorScheme });

    test("Knowledge to concept to assertion to source, and Back", async ({ page }) => {
      const errors = consoleErrors(page);
      await page.goto(area("overview"));
      const f = frame(page);
      await expect(f.getByRole("heading", { name: "Knowledge", exact: true })).toBeVisible();
      await expect(f.getByText("What the KB holds:")).toBeVisible();
      await expect(f.getByRole("link", { name: "43 assertions", exact: true })).toHaveAttribute(
        "href",
        /presentation=ao-kb\.assertions/,
      );
      await expect(f.getByRole("tab")).toHaveText([
        "Topics",
        "Holdings by topic",
        "Sources by date",
      ]);
      await expect(f.getByRole("heading", { name: /^Topics and how they connect/ })).toBeVisible();
      await expect(
        f.getByText("42 of 43 assertions belong to at least one concept."),
      ).toBeVisible();

      // The map is one tab stop; its first mark is the concept with the most members.
      const map = f.getByRole("group", { name: /^Topic map, 4 concepts/ });
      await map.getByRole("link").first().focus();
      await expect(f.getByRole("tooltip")).toContainText("Timetable");
      await page.keyboard.press("ArrowRight");
      await expect(f.getByRole("tooltip")).toContainText("Tickets");
      await page.keyboard.press("ArrowLeft");
      await page.keyboard.press("Enter");
      await expect(page).toHaveURL(/note=concepts%2Ftimetable.md/);
      await expect(
        frame(page).getByRole("heading", { name: "Timetable", exact: true, level: 1 }),
      ).toBeVisible();
      await expect(
        frame(page).getByRole("heading", { name: /What the KB says about it/ }),
      ).toBeVisible();
      await expect(
        frame(page).getByRole("group", {
          name: "Where it sits on the topic map. Arrow keys move between concepts by member count; Enter opens one.",
        }),
      ).toBeVisible();

      await frame(page).getByRole("link", { name: "Body linked", exact: true }).click();
      await expect(
        frame(page).getByRole("heading", { name: "Body linked", exact: true, level: 1 }),
      ).toBeVisible();
      await expect(frame(page).getByText("fact · Statements")).toBeVisible();
      const sources = frame(page).getByRole("region", { name: "Sources", exact: true });
      await expect(sources.getByText("No passage locator recorded", { exact: true })).toBeVisible();
      await expect(sources.getByText("Recorded date", { exact: true })).toBeVisible();
      await sources.getByRole("link", { name: "Open in source", exact: true }).click();
      await expect(
        frame(page).getByRole("heading", { name: "ferry handbook", exact: true, level: 1 }),
      ).toBeVisible();

      await page.goBack();
      await expect(
        frame(page).getByRole("heading", { name: "Body linked", exact: true, level: 1 }),
      ).toBeVisible();
      await page.goBack();
      await expect(
        frame(page).getByRole("heading", { name: "Timetable", exact: true, level: 1 }),
      ).toBeVisible();
      expect(errors).toEqual([]);
    });
  });
}

test("a matrix cell, by keyboard, opens a list whose count is the cell's", async ({ page }) => {
  const errors = consoleErrors(page);
  await page.goto(area("overview", { tab: "holdings" }));
  const grid = frame(page).getByRole("grid");
  await grid.getByRole("rowheader").first().focus();

  // Row header, then fact, customer-voice, need, observation, tribal-knowledge, rule.
  for (let i = 0; i < 6; i++) await page.keyboard.press("ArrowRight");

  await expect(frame(page).getByRole("tooltip")).toContainText("Timetable · rule");
  await expect(frame(page).getByRole("tooltip")).toContainText("21 assertions");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/presentation=ao-kb.assertions/);
  await expect(page).toHaveURL(/assertionKind=rule/);
  await expect(page).toHaveURL(/concept=concepts%2Ftimetable.md/);
  await expect(await assertionsShown(page)).toHaveCount(21);
  expect(errors).toEqual([]);
});

test("the stored-confidence cell lists hypothesis and guess for its concept", async ({ page }) => {
  await page.goto(area("overview", { tab: "holdings" }));

  const row = frame(page)
    .getByRole("row")
    .filter({ has: frame(page).getByRole("rowheader", { name: "Timetable" }) });

  const cell = row.getByRole("gridcell").last();
  await expect(cell).toHaveAttribute(
    "aria-label",
    /Stored confidence: hypothesis or guess, 3 assertions/,
  );
  await cell.click();
  await expect(page).toHaveURL(/confidence=hypothesis%2Cguess/);
  await expect(await assertionsShown(page)).toHaveCount(3);
});

test("a concept's count on Concepts agrees with the Assertions list filtered by it", async ({
  page,
}) => {
  await page.goto(list("concept"));

  const link = frame(page)
    .getByRole("region", { name: "Concepts", exact: true })
    .getByRole("link", { name: /^Browse \d+ assertions for Timetable$/ });

  const name = await link.getAttribute("aria-label");
  const count = Number(/Browse (\d+)/.exec(name ?? "")![1]);
  expect(count).toBe(31);
  await link.click();
  await expect(await assertionsShown(page)).toHaveCount(count);
});

test("a breakdown count opens a list of that many, keeping the other filters", async ({ page }) => {
  await page.goto(list("assertion", { concept: "concepts/timetable.md" }));
  await expect(await assertionsShown(page)).toHaveCount(31);
  const breakdown = frame(page).locator(".ak-breakdown");
  await expect(breakdown).toContainText("Intent and rules 22");
  await breakdown.getByRole("link", { name: "decision 1", exact: true }).click();
  await expect(page).toHaveURL(/assertionKind=decision/);
  await expect(page).toHaveURL(/concept=concepts%2Ftimetable.md/);
  await expect(await assertionsShown(page)).toHaveCount(1);
});

test("a Curation gap opens its list, and suggestions keep their recorded statuses", async ({
  page,
}) => {
  const errors = consoleErrors(page);
  await page.goto(area("review"));
  const f = frame(page);
  await expect(f.getByRole("tab", { name: /^Gaps & drift/ })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await expect(f.getByText("Recorded values: high 1")).toBeVisible();
  await f.getByRole("link", { name: "Assertions in no concept", exact: true }).click();
  await expect(page).toHaveURL(/gap=assertion-no-concept/);
  await expect(await assertionsShown(page)).toHaveCount(1);
  await expect(frame(page).getByRole("link", { name: "Orphan claim", exact: true })).toBeVisible();
  await page.goBack();
  await frame(page).getByRole("link", { name: "Sources with no date at all", exact: true }).click();
  await expect(page).toHaveURL(/presentation=ao-kb.sources/);
  await expect(frame(page).getByRole("heading", { name: /^Sources/, level: 1 })).toContainText("2");
  await page.goto(area("review", { tab: "suggestions" }));
  await expect(frame(page).getByRole("heading", { name: /^Suggestions/ })).toContainText(
    "2 pending",
  );
  await expect(frame(page).getByRole("heading", { name: /^parked/ })).toBeVisible();
  await expect(frame(page).getByText(/Archived submissions .* are not listed/)).toBeVisible();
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
  await expect(page).toHaveURL(/presentation=ao-kb.source/);
});

for (const [slug, inline, landing] of [
  ["recorded-passage", "Recorded passage", "Recorded passage"],
  ["bad-locator", "Unresolved source/locator", "Nothing is highlighted"],
  ["not-body-linked", "No passage locator recorded", "This source does not link to the assertion."],
  ["body-linked", "No passage locator recorded", "This source links to the assertion here"],
] as const) {
  test(`Open in source: ${slug} passes the assertion and lands on its state`, async ({ page }) => {
    const assertion = `assertions/${slug}.md`;
    await page.goto(record(assertion));
    const sources = frame(page).getByRole("region", { name: "Sources", exact: true });
    await expect(sources.getByText(inline, { exact: true })).toBeVisible();
    await sources.getByRole("link", { name: "Open in source", exact: true }).click();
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
    await expect(marks).toContainText("This source links to the assertion here");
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
  const sources = frame(page).getByRole("region", { name: "Sources", exact: true });
  await expect(
    sources.getByText("The cited source does not resolve", { exact: true }),
  ).toBeVisible();
  await expect(sources.getByRole("link", { name: "Open in source" })).toHaveCount(0);
});

test("a filtered list survives a reload and a copied URL", async ({ page, context }) => {
  await page.goto(list("assertion", { concept: "concepts/timetable.md", assertionKind: "rule" }));
  await expect(await assertionsShown(page)).toHaveCount(21);
  await page.reload();
  await expect(await assertionsShown(page)).toHaveCount(21);
  const copy = await context.newPage();
  await copy.goto(page.url());
  await expect(await assertionsShown(copy)).toHaveCount(21);
  await copy.close();
});

test("a source's assertion param survives a reload and a copied URL", async ({ page, context }) => {
  const linked = (p: Page) =>
    frame(p).getByText("This source links to the assertion here", { exact: true });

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

  await page.setViewportSize({ width: 1280, height: 400 });
  await page.goto(
    `/notes?note=${note}&presentation=ao-kb.source&assertion=assertions/body-linked.md`,
  );
  const f = frame(page);
  const mark = f.locator(".rz-markdown-mark:visible");
  await expect(mark).toContainText("Boarding:");
  await expect(mark).toBeInViewport();
  const citing = f.getByRole("region", { name: "Assertions that cite it" });
  const nextAssertion = citing.getByRole("link", { name: "Handbook rule 01", exact: true });
  await expect(nextAssertion).toBeVisible();

  const offset = await mark.evaluate((el) => {
    const win = el.ownerDocument.defaultView!;
    win.scrollTo(0, Math.ceil(win.scrollY + el.getBoundingClientRect().bottom + 100));

    return win.scrollY;
  });

  await expect(mark).not.toBeInViewport();

  try {
    await writeFile(`${file}.tmp`, updated);
    await rename(`${file}.tmp`, file);
    await expect(mark).toContainText("Updated boarding:", { timeout: 15000 });
    await expect(mark.getByRole("link", { name: "the boarding claim" })).toBeVisible();
    expect(await mark.evaluate((el) => el.ownerDocument.defaultView!.scrollY)).toBe(offset);
    await expect(mark).not.toBeInViewport();

    await nextAssertion.click();
    await f
      .getByRole("region", { name: "Sources", exact: true })
      .getByRole("link", { name: "Open in source", exact: true })
      .click();
    await expect(page).toHaveURL(/[?&]assertion=assertions%2Fhandbook-rule-01\.md/);
    await expect(mark).toContainText("Fares:");
    await expect(mark).toBeInViewport();
  } finally {
    await writeFile(`${file}.tmp`, original);
    await rename(`${file}.tmp`, file);
  }
});

const tab = (page: Page, name: RegExp) =>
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

  const recordHeading = (name: string) =>
    frame(page).getByRole("heading", { name, exact: true, level: 1 });

  const landing = frame(page).getByRole("status").filter({ hasText: "Opened from" });

  const map = frame(page).getByRole("group", { name: /^Topic map, 4 concepts/ });

  await page.goto(area("overview"));
  await expect(frame(page).getByRole("heading", { name: "Knowledge", exact: true })).toBeVisible();
  const identity = await frameIdentity(page);

  // Each record opens in a tab of its own: Timetable from the Knowledge page, then an assertion
  // and its source.
  await map.getByRole("link").first().focus();
  await page.keyboard.press("Enter");
  await expect(recordHeading("Timetable")).toBeVisible();
  await frame(page).getByRole("link", { name: "Body linked", exact: true }).click();
  await frame(page)
    .getByRole("region", { name: "Sources", exact: true })
    .getByRole("link", { name: "Open in source", exact: true })
    .click();
  await expect(recordHeading("ferry handbook")).toBeVisible();
  await expect(landing).toContainText("This source links to the assertion here");

  // Two retained source pages each keep their own citation target and scroll position.
  await tab(page, /^Timetable/).click();
  await frame(page).getByRole("link", { name: "winter-schedule-thin", exact: true }).click();
  await expect(recordHeading("Winter schedule thin")).toBeVisible();
  await frame(page)
    .getByRole("region", { name: "Sources", exact: true })
    .getByRole("link", { name: "Open in source", exact: true })
    .click();
  await expect(recordHeading("schedule memo")).toBeVisible();
  const activeMark = frame(page).locator(".rz-markdown-mark:visible");
  await expect(activeMark).toHaveCount(1);
  await expect(
    activeMark.getByRole("link", { name: "Winter crossings", exact: true }),
  ).toBeVisible();
  await expect(activeMark).toBeInViewport();

  // From the Knowledge page again, Tickets.
  await tab(page, /^Knowledge$/).click();
  await map.getByRole("link").first().focus();
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("Enter");
  await expect(recordHeading("Tickets")).toBeVisible();
  await expect(tab(page, /Tickets/)).toHaveAttribute("aria-selected", "true");

  // Returning to a tab shows its record; the source keeps the assertion it was opened from.
  await tab(page, /ferry handbook/i).click();
  await expect(recordHeading("ferry handbook")).toBeVisible();
  await expect(landing).toContainText("This source links to the assertion here");
  await expect(activeMark).toHaveCount(1);
  await expect(
    activeMark.getByRole("link", { name: "the boarding claim", exact: true }),
  ).toBeVisible();
  await expect(activeMark).toBeInViewport();
  await tab(page, /schedule memo/i).click();
  await expect(
    activeMark.getByRole("link", { name: "Winter crossings", exact: true }),
  ).toBeVisible();
  await expect(activeMark).toBeInViewport();
  await tab(page, /^Timetable/).click();
  await expect(recordHeading("Timetable")).toBeVisible();
  await tab(page, /Tickets/).click();
  await expect(recordHeading("Tickets")).toBeVisible();

  await expect(page.locator("main iframe:not(.panel-frame)")).toHaveCount(1);
  expect(await frameIdentity(page)).toBe(identity);
  expect(errors).toEqual([]);
});

const scopedMap = (page: Page, path: string, view: string) =>
  page
    .goto(record(path, view))
    .then(() => frame(page).getByRole("region", { name: "Where it sits on the topic map" }));

test("a scoped map's caption names only what it draws", async ({ page }) => {
  const section = await scopedMap(page, "concepts/timetable.md", "concept");
  const map = section.locator("svg");
  await expect(map.locator("a.ak-mark")).toHaveCount(3);
  await expect(map.locator(".ak-node-faint")).toHaveCount(0);
  await expect(map.locator("line")).toHaveCount(2);
  const caption = section.locator(".rz-caption");
  await expect(caption).toContainText(
    "Lines are the Related Concepts people recorded between the concepts drawn.",
  );
  await expect(caption).toContainText("1 other concept of the KB lies outside this crop.");
  await expect(caption).not.toContainText("faint");
});

// Weather has no Related Concepts and sits apart; storm-briefing is cited by no assertion in a
// concept; fare-review's scope is one concept with nothing near it.
for (const [path, view, text] of [
  ["concepts/weather.md", "concept", "No other concept falls inside its crop"],
  ["artifacts/reviews/fare-review.md", "artifact", "No other concept falls inside its crop"],
  ["sources/meetings/storm-briefing.md", "source", "This record's scope holds no concept"],
] as const) {
  test(`${path} has nothing to draw on its scoped map, and says why`, async ({ page }) => {
    const section = await scopedMap(page, path, view);
    const note = section.getByRole("note");
    await expect(note).toContainText("Not enough to draw yet");
    await expect(note).toContainText(text);
    await expect(section.locator("svg")).toHaveCount(0);
    await note.getByRole("link", { name: /the KB's topic map/i }).click();
    await expect(page).toHaveURL(/view=ao-kb.overview/);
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
  await expect(frame(page).getByRole("alert")).toContainText(
    "submission read 5,000 records (capped)",
  );
  await expect(frame(page).getByRole("alert")).toContainText(
    "Counts below cover only what was read.",
  );
});

test("a topic row exposes the records behind its member count", async ({ page, request }) => {
  await page.goto(area("overview"));

  const topic = frame(page)
    .getByRole("table", { name: "Concepts with member and Related Concepts counts" })
    .getByRole("row")
    .filter({ hasText: "Timetable" });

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
