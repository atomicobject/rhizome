import { expect, test, type Page } from "@playwright/test";
import {
  area,
  capture,
  colorSchemes,
  content,
  draftedRequest,
  fact,
  home,
  leaf,
  noOverflow,
  panel,
  panelCard,
  record,
  specPath,
  specTitle,
  tab,
  workspace,
} from "./helpers";

const effort = "docs/efforts/2026-11-09-10-02-harbor.md";

const check = /Walk the harbor booking flow in the packaged app/;

/** The records a list holds: its rows, without its column heads and bands. */
const records = (page: Page) => content(page).locator(".rz-ledger .rz-row[data-row]");

/** A list row by the name of the record it opens. */
const row = (page: Page, name: string | RegExp) =>
  content(page).getByRole("row").filter({ hasText: name });

for (const colorScheme of colorSchemes) {
  test.describe(colorScheme, () => {
    test.use({ colorScheme, viewport: { width: 1280, height: 900 } });

    test("Home leads with checks and story review and says what it could not read", async ({
      page,
    }, info) => {
      await page.goto(home);
      const f = content(page);
      // The workspace header shows the group title; the page keeps its h1 for screen readers.
      await expect(f.getByRole("heading", { name: "Agentic Engineering", level: 1 })).toHaveCount(
        1,
      );
      await expect(f.getByText("1 check only a person can close")).toBeVisible();
      await expect(row(page, check)).toBeVisible();
      const settle = f.getByRole("link", { name: /^2 stories in completed efforts/ });
      await expect(row(page, /^2 stories in completed efforts/)).toContainText(
        "1 ready and 1 draft in 1 spec",
      );
      await expect(settle).toBeVisible();
      // The row opens beside the list, and each way on names the set it opens.
      await row(page, /^2 stories in completed efforts/).click({ position: { x: 8, y: 20 } });
      await expect(leaf(page).getByRole("link", { name: "Review 1 ready" })).toBeVisible();
      await expect(leaf(page).getByRole("link", { name: "Review 1 draft" })).toBeVisible();
      // The fixture repository is untrusted, so Git and history are not read; Home says so.
      await expect(
        f.getByText(/^1 effort and 1 action item could not be read whole and are left out\./),
      ).toContainText("Git was not read, so this shows the default branch");
      await f.getByRole("link", { name: "What was read" }).click();
      await expect(fact(page, "The index")).toContainText("5 specs, 7 stories, 13 efforts");
      await expect(fact(page, "Branches")).toContainText(/^Not read: .*not trusted/);
      await expect(fact(page, "Pull requests")).toContainText(/^Not read: .*not trusted/);
      await expect(fact(page, "Left out").first()).toContainText("1 effort.");
      // Find sits in the workspace header, so the page draws none itself.
      await expect(page.getByRole("button", { name: "Find a spec or effort" })).toBeVisible();
      await capture(page, info, "home");
    });

    test("each area opens with tabs that carry their counts", async ({ page }, info) => {
      const areas = [
        ["work", "Work", ["In flight", "Owed checks", "Shipped"]],
        ["specs", "Specs", ["All specs", "Atlas", "Ready stories"]],
        ["upkeep", "Upkeep", ["Settle", "Drift", "Unclosed", "Record gaps", "Compare"]],
      ] as const;

      for (const [id, title, tabs] of areas) {
        await page.goto(area(id));
        const f = content(page);
        await expect(f.getByRole("heading", { name: title, level: 1 })).toHaveCount(1);
        await expect(page.getByRole("tablist", { name: title }).getByRole("tab")).toHaveCount(
          tabs.length,
        );

        for (const label of tabs) await expect(tab(page, label)).toBeVisible();
        await capture(page, info, `area-${id}`);
      }

      // Areas appears only when a FeatureArea exists; the fixture has none.
      await page.goto(area("specs"));
      await expect(tab(page, "Areas")).toHaveCount(0);
      // The fixture records no decision and no open question, so Decisions is one line, not tabs.
      await page.goto(area("decisions"));
      await expect(content(page).getByText("No decision is recorded yet")).toBeVisible();
      await expect(page.getByRole("tablist", { name: "Decisions" })).toHaveCount(0);
    });
  });
}

test("a count opens exactly the records it counts", async ({ page }) => {
  await page.goto(area("home", { record: "stories-to-settle" }));
  await leaf(page).getByRole("link", { name: "Review 1 ready" }).click();
  await expect(page).toHaveURL(/view=agentic-engineering\.upkeep.*cell=ready%3Adelivered/);
  await expect(content(page).getByText("1 story ready in a completed effort.")).toBeVisible();
  await expect(records(page)).toHaveCount(1);
  await page.goto(area("upkeep", { tab: "unclosed" }));
  await expect(tab(page, "Unclosed")).toHaveAttribute("aria-selected", "true");
  // Unclosed groups its efforts by reason; together the groups hold exactly the eleven counted.
  await expect(tab(page, "Unclosed")).toHaveAccessibleName(/^Unclosed\s*11$/);
  await expect(records(page)).toHaveCount(11);
});

test("Home's quiet-branch and in-flight links open Work filtered to what they counted", async ({
  page,
}) => {
  // Branches are not read in the fixture, so both lists Home counted are empty; Work must not
  // fall back to the ten landed efforts it would show unfiltered.
  const f = content(page);

  for (const [param, label] of [
    ["quiet", "quiet branches"],
    ["changes", "branches and pull requests"],
  ] as const) {
    await page.goto(area("work", { tab: "inflight", [param]: "true" }));
    await expect(f.getByText(`Showing ${label} only.`)).toBeVisible();
    await expect(records(page)).toHaveCount(0);
    await f.getByRole("button", { name: "Show all 10" }).click();
    await expect(records(page)).toHaveCount(10);
  }
});

test("a planned effort is not told to close", async ({ page }) => {
  const planned = "docs/efforts/2026-11-09-10-01-harbor.md";
  await page.goto(area("work", { tab: "inflight", record: planned }));
  await expect(leaf(page).getByRole("heading", { name: "Plan harbor boarding" })).toBeVisible();
  await expect(leaf(page)).toContainText("Next: record the plan approval");
  await expect(leaf(page).getByRole("button", { name: "Start it" })).toBeVisible();
  await expect(leaf(page).getByRole("button", { name: "Close it" })).toHaveCount(0);
  // Its own page offers no closing either.
  await page.goto(record(planned));
  await expect(leaf(page).getByRole("button", { name: "Start it" })).toBeVisible();
  await expect(leaf(page).getByRole("button", { name: "Preview closing" })).toHaveCount(0);
});

test("owed checks on landed efforts are read and listed where they are counted", async ({
  page,
}) => {
  await page.goto(home);
  const f = content(page);
  await expect(row(page, check)).toBeVisible();
  await page.goto(area("work", { tab: "owed", who: "everyone" }));
  await expect(tab(page, "Owed checks")).toHaveAccessibleName(/^Owed checks\s*1$/);
  await expect(records(page)).toHaveCount(1);
  await expect(records(page).filter({ hasText: check })).toBeVisible();
  await expect(f.getByText(/owed checks not read/i)).toHaveCount(0);
  await expect(leaf(page)).toContainText("Walkthrough left by an effort");
  await expect(fact(page, "Due")).toContainText("Nov 20");
});

test("a cold-opened spec focuses the story in its URL and shows whole criteria", async ({
  page,
}, info) => {
  // US3 is ready but no completed effort included it, so it opens in the contract, not as a review.
  await page.goto(record(specPath, { story: "SPEC-9001-US3" }));
  const f = content(page);
  await expect(f.getByRole("heading", { name: specTitle, level: 1 })).toBeVisible();
  const story = leaf(page);
  await expect(
    story.getByRole("heading", { name: "Recover a saved itinerary across devices" }),
  ).toBeVisible();
  await expect(row(page, /Recover a saved itinerary/)).toHaveAttribute("data-selected", "true");
  await expect(story.getByText(/harbor confirmation ends here\.$/)).toBeVisible();
  await expect(f.getByText("^ae-c-confirmation")).toHaveCount(0);
  await expect(story.getByText(/still says/)).toHaveCount(0);
  await capture(page, info, "spec-story");
});

test("criteria links open the notes they name, resolved from the spec", async ({ page }) => {
  await page.goto(record(specPath));
  const f = content(page);
  await f.getByRole("link", { name: "Recorded departure contract", exact: true }).click();
  await expect(
    f.getByRole("heading", { name: "Harbor active contract 5", exact: true, level: 1 }),
  ).toBeVisible();

  await page.goBack();
  await f.getByRole("link", { name: "relative plan", exact: true }).click();

  const plan = page.frameLocator(
    'iframe[title="Interactive HTML note: docs/efforts/harbor-legacy/plan.html"]',
  );

  await expect(
    plan.getByText("Inspect selected sources before implementation.", { exact: true }),
  ).toBeVisible();
});

test("a spec request names its skill route and the spec", async ({ page }) => {
  await page.goto(record(specPath));
  await expect(content(page).getByRole("heading", { name: specTitle, level: 1 })).toBeVisible();
  await row(page, /^Goals$/)
    .getByRole("button", { name: "Goals" })
    .click();
  const text = await draftedRequest(page, leaf(page), "Revise");
  expect(text).toContain("specify");
  expect(text).toContain(specPath);
});

test("closing an effort runs as a preview and falls back to a request", async ({ page }, info) => {
  await page.goto(record(effort));
  const f = content(page);
  await expect(f.getByRole("heading", { name: "Active all checked", level: 1 })).toBeVisible();
  await expect(f.getByRole("list", { name: "Stages" })).toContainText("Closed");
  await expect(leaf(page).getByRole("heading", { name: "Close the effort" })).toBeVisible();
  await f.getByRole("button", { name: "Preview closing" }).click();
  const sheet = f.getByRole("dialog", { name: "Preview closing" });
  await expect(sheet.getByText(/action did not run: .*not trusted/)).toBeVisible();
  await expect(sheet.getByRole("button", { name: "More ways to use this request" })).toBeVisible();
  await capture(page, info, "effort-close-preview");
});

test("old stage bookmarks land on Home and stage ids open their tabs", async ({ page }) => {
  const f = content(page);
  // The previous release mounted each stage on the group. The host matches a group's
  // presentation only among its listed views, so such a bookmark opens the group's default, Home.
  await page.goto(`${home}?presentation=agentic-engineering.stage.planned`);
  await expect(f.getByText("1 check only a person can close")).toBeVisible();

  await page.goto(area("stage.planned"));
  await expect(f.getByRole("heading", { name: "Work", level: 1 })).toHaveCount(1);
  await expect(tab(page, "In flight")).toHaveAttribute("aria-selected", "true");

  await page.goto(area("stage.ready"));
  await expect(tab(page, "Ready stories")).toHaveAttribute("aria-selected", "true");

  // The Review bookmark renders Settle; its links set params the alias must declare.
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(String(e)));
  await page.goto(area("stage", { stage: "review" }));
  await expect(tab(page, "Settle")).toHaveAttribute("aria-selected", "true");
  await leaf(page).getByRole("button", { name: "Leave ready" }).click();
  await expect(page).toHaveURL(/stage=review.*story=SPEC-9001-US2/);
  await tab(page, "Drift").click();
  await expect(tab(page, "Drift")).toHaveAttribute("aria-selected", "true");
  await f.getByRole("button", { name: "1 ready in a completed effort" }).click();
  await expect(page).toHaveURL(/stage=review.*cell=ready%3Adelivered/);
  expect(errors).toEqual([]);
});

test("Shipped lists landed efforts before there are enough to chart", async ({ page }) => {
  await page.goto(area("work", { tab: "shipped" }));
  const f = content(page);
  await expect(f.getByText(/^2 efforts landed\. The chart draws when 3/)).toBeVisible();
  await expect(f.getByRole("link", { name: "Complete with unselected ready story" })).toBeVisible();
});

test("trace lists a spec's stories, criteria, and efforts", async ({ page }, info) => {
  await page.goto(area("trace", { path: specPath }));
  const f = content(page);
  await expect(f.getByRole("heading", { name: specTitle, level: 1 })).toBeVisible();
  await expect(f.getByText(/^4 stories, 8 criteria, 7 efforts/)).toBeVisible();
  await expect(f.getByRole("heading", { name: "Stories 4" })).toBeVisible();
  await expect(f.getByRole("heading", { name: "Efforts 7" })).toBeVisible();
  await capture(page, info, "trace");
});

test("the panel finds a story by id and opens its spec focused on it", async ({ page }) => {
  await page.goto(home);
  await panelCard(page).getByRole("button", { name: "Find a spec, story, or effort" }).click();
  const find = panel(page).getByRole("searchbox", { name: /Find a spec, story, or effort/ });
  await expect(find).toBeFocused();
  await find.fill("SPEC-9001-US3");
  await panel(page)
    .getByRole("region", { name: "Matches" })
    .getByRole("button", { name: /Recover a saved itinerary/ })
    .click();
  await expect(page).toHaveURL(/story=SPEC-9001-US3/);
  await expect(
    leaf(page).getByRole("heading", { name: "Recover a saved itinerary across devices" }),
  ).toBeVisible();
});

test("the panel lists what is in hand, and collapsed keeps the one number", async ({
  page,
}, info) => {
  await page.goto(area("specs", { tab: "specs" }));
  const flights = panel(page).getByRole("region", { name: "In flight" });
  await expect(flights).toBeVisible();
  // It names records, not the sidebar's pages, so the sidebar keeps the one highlight.
  await expect(panel(page).locator("[aria-current]")).toHaveCount(0);
  const count = (await flights.getByRole("heading").locator("> span").last().textContent()) ?? "";
  await capture(page, info, "panel");

  const title = panelCard(page).getByRole("button", { name: "In hand", exact: true });
  await title.click();
  await expect(title).toHaveAccessibleDescription(`${count} in flight`);
  await page.reload();
  await expect(title).toHaveAccessibleDescription(`${count} in flight`);
  await title.click();
  await expect(flights).toBeVisible();
});

test("a continuous visit logs no console errors", async ({ page }) => {
  const errors: string[] = [];
  page.on("console", (m) => m.type() === "error" && errors.push(m.text()));
  page.on("pageerror", (e) => errors.push(String(e)));

  for (const [url, text] of [
    [home, "1 check only a person can close"],
    [area("upkeep", { tab: "settle" }), "landed and not settled"],
    [area("work", { tab: "shipped" }), "2 efforts landed"],
    [area("specs", { tab: "ledger" }), specTitle],
    [area("specs", { tab: "atlas" }), specTitle],
    [area("upkeep", { tab: "drift" }), "The outlined counts are the ones to settle"],
    [record(specPath), specTitle],
    [record(effort), "Active all checked"],
    [record(workspace("explicit", "00")), "Harbor explicit workspace"],
    [area("trace", { path: specPath }), "8 criteria"],
  ]) {
    await page.goto(url);
    await expect(content(page).getByText(text).first()).toBeVisible();
  }

  expect(errors).toEqual([]);
});

test("scratch install indexes both effort forms without counting materials as efforts", async ({
  request,
}) => {
  const response = await request.post("/api/v1/graphql", {
    data: {
      query:
        "{ effort(first: 100) { id name status ... on EffortNote { path } ... on EffortWorkspace { path } } }",
    },
  });

  expect(response.ok()).toBe(true);
  const result = await response.json();
  expect(result.errors).toBeUndefined();
  expect(result.data.effort).toHaveLength(13);
  expect(result.data.effort).toEqual(
    expect.arrayContaining([
      expect.objectContaining({ name: "Active all checked", status: "active" }),
      expect.objectContaining({
        name: "Harbor explicit workspace",
        path: workspace("explicit", "00"),
      }),
    ]),
  );
});

test("a failed data transport remains an error rather than an empty portfolio", async ({
  page,
}) => {
  await page.route("**/api/v1/graphql", (route) => route.abort("failed"));
  await page.goto(home);
  // The kit retries a failed read with backoff (about 7 s) before it reports the error.
  await expect(content(page).getByText("Could not load the portfolio")).toBeVisible({
    timeout: 20_000,
  });
  await expect(content(page).getByRole("button", { name: "Retry" })).toBeVisible();
  await expect(panel(page).getByText(/^Could not read the portfolio:/)).toBeVisible();
  await expect(content(page).getByText(/No specs or efforts yet/)).toHaveCount(0);
  await expect(records(page)).toHaveCount(0);
});

async function narrow(page: Page, width: number) {
  await page.setViewportSize({ width, height: 900 });

  for (const url of [
    home,
    area("work"),
    area("specs"),
    area("specs", { tab: "atlas" }),
    area("decisions"),
    area("upkeep", { tab: "unclosed" }),
    area("upkeep", { tab: "settle" }),
    area("upkeep", { tab: "drift" }),
    record(specPath),
    record(effort),
    record(workspace("explicit", "00")),
  ]) {
    await page.goto(url);
    await expect(content(page).locator(".aed-page").first()).toBeVisible();
    await noOverflow(page);
  }
}

for (const width of [760, 640, 390])
  test(`pages fit ${width}px without horizontal scroll`, async ({ page }) => {
    await narrow(page, width);
  });

test.describe("story review", () => {
  test.use({ viewport: { width: 1280, height: 900 } });

  test("Drift carries exactly the chosen set into Settle, and an empty set stays empty", async ({
    page,
  }, info) => {
    await page.goto(area("upkeep", { tab: "drift" }));
    const f = content(page);
    await f.getByRole("button", { name: "1 ready in a completed effort" }).click();
    await expect(leaf(page)).toContainText("Reserve a seat with an accessible confirmation");
    await f.getByRole("button", { name: "Review it" }).click();
    await expect(tab(page, "Settle")).toHaveAttribute("aria-selected", "true");
    await expect(f.getByText("1 story ready in a completed effort.")).toBeVisible();
    await expect(records(page)).toHaveCount(1);
    await capture(page, info, "settle-from-drift");
    // Back to Drift keeps the set it was read from.
    await tab(page, "Drift").click();
    await expect(page).toHaveURL(/cell=ready%3Adelivered/);
    await expect(f.getByRole("button", { name: "1 ready in a completed effort" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );

    // A Drift cell with nothing in it never widens to every story to settle.
    await page.goto(area("upkeep", { tab: "settle", cell: "draft:in-flight" }));
    await expect(f.getByText("Nothing here is left to settle")).toBeVisible();
    await expect(records(page)).toHaveCount(0);
    await expect(leaf(page)).toHaveCount(0);
    await f.getByRole("button", { name: "Show all 2" }).click();
    await expect(records(page)).toHaveCount(2);
  });

  test("leaving a story moves on, writes nothing, and Back does not call it the last", async ({
    page,
  }) => {
    await page.goto(area("upkeep", { tab: "settle" }));
    const f = content(page);
    const title = (name: string) => leaf(page).getByRole("heading", { name });
    await expect(title("Reserve a seat with an accessible confirmation")).toBeVisible();
    await leaf(page).getByRole("button", { name: "Leave ready" }).click();
    await expect(page).toHaveURL(/story=SPEC-9001-US2/);
    await expect(leaf(page)).toContainText("US1 stays as it was. Nothing was written.");
    await row(page, /Reserve a seat/).click({ position: { x: 8, y: 16 } });
    await expect(title("Reserve a seat with an accessible confirmation")).toBeVisible();
    await expect(leaf(page).getByText(/as it was/)).toHaveCount(0);
    // Its key does the same, and the last story says so and stays put.
    await page.keyboard.press("l");
    await expect(title("Explain a service disruption before booking")).toBeVisible();
    await leaf(page).getByRole("button", { name: "Leave draft" }).click();
    await expect(leaf(page)).toContainText(
      "Left US2 as it was. It is the last story in this list; nothing was written.",
    );
    await expect(page).toHaveURL(/story=SPEC-9001-US2/);

    // The last story of a Drift set is not the last once the filter is cleared.
    await page.goto(area("upkeep", { tab: "settle", cell: "ready:delivered" }));
    await leaf(page).getByRole("button", { name: "Leave ready" }).click();
    await expect(leaf(page).getByText(/It is the last story in this list/)).toBeVisible();
    await f.getByRole("button", { name: "Show all 2" }).click();
    await expect(records(page)).toHaveCount(2);
    await expect(leaf(page).getByText(/It is the last story in this list/)).toHaveCount(0);
  });

  test("J and K move through the list, and Enter opens the record", async ({ page }) => {
    await page.goto(area("upkeep", { tab: "settle" }));
    const title = (name: string) => leaf(page).getByRole("heading", { name });
    await expect(title("Reserve a seat with an accessible confirmation")).toBeVisible();
    await page.keyboard.press("j");
    await expect(title("Explain a service disruption before booking")).toBeVisible();
    await page.keyboard.press("k");
    await expect(title("Reserve a seat with an accessible confirmation")).toBeVisible();
    await page.goto(area("work", { tab: "shipped" }));
    await expect(title("Complete with stories left to settle")).toBeVisible();
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/note=docs%2Fefforts%2F2026-11-09-10-05-harbor\.md/);
  });

  test("criteria place the effort's exceptions on the story they name", async ({ page }, info) => {
    await page.goto(area("upkeep", { tab: "settle" }));
    // "SPEC-9001 US1-AC1" is a qualified id with a space; its verdict is worded from the lead.

    const criterion = (text: string) =>
      leaf(page)
        .getByRole("region", { name: "Acceptance criteria" })
        .getByRole("listitem")
        .filter({ hasText: text })
        .first();

    await expect(criterion("A confirmation remains readable")).toContainText("Deferred");
    await expect(criterion("A cancellation preserves")).toContainText("Reported");
    await capture(page, info, "criteria");

    // "SPEC-9002 US2-AC1" names another spec's US2; it is never an exception on this spec's US2.
    for (const url of [
      area("upkeep", { tab: "settle", story: "SPEC-9001-US2" }),
      record(specPath, { story: "SPEC-9001-US2" }),
    ]) {
      await page.goto(url);
      await expect(fact(page, "To settle")).toContainText("the report does not name this story");
      await expect(criterion("B confirmation remains readable")).toContainText("Not mentioned");
      await expect(leaf(page).getByText("Shared disruption copy")).toHaveCount(0);
      await expect(leaf(page).getByText("Exception", { exact: true })).toHaveCount(0);
    }
  });

  test("an effort report that fails to load is unknown, never unmentioned", async ({ page }) => {
    let fail = true;
    await page.route("**/api/v1/graphql", async (route) => {
      if (fail && route.request().postData()?.includes("AgenticEngineeringStoryEvidence"))
        return route.fulfill({ json: { errors: [{ message: "evidence read failed" }] } });

      return route.fallback();
    });

    for (const url of [
      area("upkeep", { tab: "settle", story: "SPEC-9001-US1" }),
      record(specPath, { story: "SPEC-9001-US1" }),
    ]) {
      await page.goto(url);
      await expect(leaf(page).getByText("An effort's report could not be read.")).toBeVisible({
        timeout: 20_000,
      });
      await expect(fact(page, "To settle")).toContainText("the report could not be read");
      await expect(leaf(page).getByText("Not mentioned")).toHaveCount(0);
      await expect(leaf(page).getByText("Not read").first()).toBeVisible();
    }

    fail = false;
    await leaf(page).getByRole("button", { name: "Retry" }).click();
    await expect(
      leaf(page)
        .getByRole("listitem")
        .filter({ hasText: "A confirmation remains readable" })
        .first(),
    ).toContainText("Deferred");
  });

  test("Compare counts by id, keeps each direction, and never trusts a refused preview", async ({
    page,
  }, info) => {
    const settled = "docs/efforts/2026-11-09-10-05-harbor.md";
    let refused: string[] | undefined;

    const result = {
      dryRun: true,
      stories: [
        { story: "SPEC-9001-US1", evidence: "link", efforts: [{ path: settled }] },
        // Not on Settle's list: the preview alone has it.
        { story: "SPEC-9001-US3", evidence: "link", efforts: [{ id: "EFF-X", path: effort }] },
        // Text only, so on neither list.
        { story: "SPEC-9001-US4", evidence: "text", efforts: [{ path: settled }] },
      ],
    };

    await page.route("**/api/v1/actions/agentic-engineering/settle", (route) =>
      route.fulfill({ json: { status: "ok", result: { ...result, refused } } }),
    );
    await page.goto(area("upkeep", { tab: "compare" }));
    const f = content(page);
    const verdict = f.getByText("Settle and the preview both list 2 stories, but only 1 match.");
    const again = f.getByRole("button", { name: "Compare again" }).first();
    await expect(verdict).toBeVisible();
    // One spec differs both ways; its row says each, and the leaf explains each direction.
    await expect(row(page, "US2 only in Settle, US3 only in the preview")).toBeVisible();
    await expect(leaf(page)).toContainText("US3 is missing from Settle.");
    await expect(leaf(page)).toContainText("US2 is missing from the preview.");
    await expect(fact(page, "Not in Settle")).toContainText("does not place the story");
    await expect(fact(page, "Not in the preview")).toContainText("in no completed effort");
    await capture(page, info, "compare");

    refused = ["no effort on main matches EFF-X"];
    await again.click();
    await expect(f.getByText("The preview refused")).toBeVisible();
    await expect(f.getByText(/It refused: no effort on main matches EFF-X\./)).toBeVisible();
    await expect(verdict).toHaveCount(0);
    await expect(records(page)).toHaveCount(0);

    // A failed run after a good one shows no counts from the earlier run.
    refused = undefined;
    await again.click();
    await expect(verdict).toBeVisible();
    await page.unroute("**/api/v1/actions/agentic-engineering/settle");
    await page.route("**/api/v1/actions/agentic-engineering/settle", (route) =>
      route.fulfill({ status: 503, json: { error: "unavailable" } }),
    );
    await again.click();
    await expect(f.getByText("The preview did not run")).toBeVisible();
    await expect(verdict).toHaveCount(0);
    await expect(records(page)).toHaveCount(0);
  });

  test("Compare gives each kind of omission its own reason and links every effort", async ({
    page,
  }) => {
    const settled = "docs/efforts/2026-11-09-10-05-harbor.md";
    await page.route("**/api/v1/actions/agentic-engineering/settle", (route) =>
      route.fulfill({
        json: {
          status: "ok",
          result: {
            dryRun: true,
            stories: [
              // Named only as plain text, in two efforts.
              {
                story: "SPEC-9001-US1",
                evidence: "text",
                efforts: [{ path: effort }, { path: settled }],
              },
              { story: "SPEC-9001-US3", evidence: "link", efforts: [{ path: effort }] },
            ],
            // US2 is not a candidate at all; the preview's note says why.
            notes: ['Harbor names a story range, whose stories are not read: "US2-US3"; list them'],
          },
        },
      }),
    );
    await page.goto(area("upkeep", { tab: "compare", record: "SPEC-9001" }));
    const why = fact(page, "Not in the preview");
    await expect(why).toContainText("US1 is mentioned only as plain text");
    await expect(why).toContainText("US2 is in no completed effort the preview found");
    await expect(why).toContainText("names a story range");
    const behind = leaf(page).getByRole("region", { name: "The efforts" });
    await expect(behind.getByRole("link", { name: "Active all checked" })).toBeVisible();
    await expect(
      behind.getByRole("link", { name: "Complete with stories left to settle" }),
    ).toBeVisible();
  });

  test("on a phone a story opens as a page over the list, and goes back", async ({
    page,
  }, info) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(area("upkeep", { tab: "settle" }));

    const title = leaf(page).getByRole("heading", {
      name: "Reserve a seat with an accessible confirmation",
    });

    await expect(records(page)).toHaveCount(2);
    await expect(title).toHaveCount(0);
    await content(page)
      .getByRole("link", { name: /Reserve a seat/ })
      .click();
    await expect(title).toBeVisible();
    await expect(records(page).first()).toBeHidden();
    await capture(page, info, "settle-390");
    await noOverflow(page);
    await content(page).getByRole("button", { name: "Back to list" }).click();
    await expect(records(page).first()).toBeVisible();
  });
});
