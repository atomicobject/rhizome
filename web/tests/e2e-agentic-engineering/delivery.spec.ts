import { expect, test, type Page } from "@playwright/test";
import {
  area,
  capture,
  colorSchemes,
  content,
  draftedRequest,
  home,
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

/** The Upkeep queue's story rows, in order. */
const queueRows = (page: Page) => content(page).locator(".aed-queue [data-story]");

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
      await expect(f.getByRole("heading", { name: "1 check needs a person" })).toBeVisible();
      await expect(f.getByText(check).first()).toBeVisible();
      await expect(f.getByRole("heading", { name: "2 stories in 1 spec" })).toBeVisible();
      await expect(f.getByRole("link", { name: "Review 1 ready" })).toBeVisible();
      await expect(f.getByRole("link", { name: "Review 1 draft" })).toBeVisible();
      await expect(f.getByRole("link", { name: /^5 specs/ })).toBeVisible();
      await expect(f.getByRole("link", { name: /^13 efforts/ })).toBeVisible();
      // The fixture repository is untrusted, so Git and history are not read; Home says so.
      await expect(
        f.getByText(
          "Using records on the default branch. Git history, active branches and pull requests were not read.",
        ),
      ).toBeVisible();
      // Find and About sit in the workspace header, so the page draws neither itself.
      await expect(page.getByRole("button", { name: "Find a spec or effort" })).toBeVisible();
      await expect(f.getByRole("button", { name: "About this view" })).toHaveCount(0);
      await page.getByRole("button", { name: "About this view" }).click();
      await expect(f.getByText(/^Story review counts the stories/)).toBeVisible();
      await expect(page.getByRole("button", { name: "Hide about this view" })).toBeVisible();
      await capture(page, info, "home");
    });

    test("each area opens with tabs that carry their counts", async ({ page }, info) => {
      const areas = [
        ["work", "Work", ["In flight", "Owed checks", "Shipped"]],
        ["specs", "Specs", ["Atlas", "Ledger", "Next"]],
        ["upkeep", "Upkeep", ["Settle", "Drift", "Unclosed", "Record gaps"]],
      ] as const;

      for (const [id, title, tabs] of areas) {
        await page.goto(area(id));
        const f = content(page);
        await expect(f.getByRole("heading", { name: title, level: 1 })).toBeVisible();
        await expect(f.getByRole("tablist", { name: title }).getByRole("tab")).toHaveCount(
          tabs.length,
        );

        for (const label of tabs) await expect(tab(f, label)).toBeVisible();
        await capture(page, info, `area-${id}`);
      }

      // Areas appears only when a FeatureArea exists; the fixture has none.
      await page.goto(area("specs"));
      await expect(tab(content(page), "Areas")).toHaveCount(0);
      // The fixture records no decision and no open question, so Decisions is one line, not tabs.
      await page.goto(area("decisions"));
      await expect(content(page).getByText(/^No decisions are recorded yet\./)).toBeVisible();
      await expect(content(page).getByRole("tablist")).toHaveCount(0);
    });
  });
}

test("a count opens exactly the records it counts", async ({ page }) => {
  await page.goto(home);
  const f = content(page);
  await f.getByRole("link", { name: "Review 1 ready" }).click();
  await expect(page).toHaveURL(/view=agentic-engineering\.upkeep.*cell=ready%3Adelivered/);
  await expect(f.getByRole("heading", { name: /^Ready stories\s*1$/ })).toBeVisible();
  await expect(queueRows(page)).toHaveCount(1);
  await page.goto(area("upkeep", { tab: "unclosed" }));
  await expect(tab(f, "Unclosed")).toHaveAttribute("aria-selected", "true");
  // Unclosed groups its efforts by reason; together the groups hold exactly the eleven counted.
  await expect(f.getByRole("main").getByRole("region").getByRole("listitem")).toHaveCount(11);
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
    await expect(f.getByRole("heading", { name: /^Landed, still open/ })).toHaveCount(0);
  }
});

test("owed checks on landed efforts are read and listed where they are counted", async ({
  page,
}) => {
  await page.goto(home);
  const f = content(page);
  await expect(f.getByText(check).first()).toBeVisible();
  await f.getByRole("link", { name: "See all 1" }).click();
  await expect(page).toHaveURL(/view=agentic-engineering\.work.*tab=owed/);
  await expect(tab(f, "Owed checks")).toHaveAccessibleName(/^Owed checks\s*1$/);
  await expect(f.locator(".aed-check", { hasText: check })).toBeVisible();
  await expect(f.getByText(/^Owed checks were not read/)).toHaveCount(0);
  await expect(f.getByText("Click-through", { exact: true })).toBeVisible();
});

test("a cold-opened spec focuses the story in its URL and shows whole criteria", async ({
  page,
}, info) => {
  // US3 is ready but no completed effort included it, so it opens in the contract, not as a review.
  await page.goto(record(specPath, { story: "SPEC-9001-US3" }));
  const f = content(page);
  await expect(f.getByRole("heading", { name: specTitle, level: 1 })).toBeVisible();
  const story = f.getByRole("article", { name: /^US3 - Recover a saved itinerary/ });
  await expect(story).toHaveClass(/aed-hit/);
  await expect(story.getByText(/harbor confirmation ends here\.$/)).toBeVisible();
  await expect(f.getByText("^ae-c-confirmation")).toHaveCount(0);
  await expect(f.getByRole("article", { name: /^US2 - / })).not.toHaveClass(/aed-hit/);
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
  const article = content(page).getByRole("article", { name: specTitle });
  await expect(article.getByRole("heading", { name: specTitle, level: 1 })).toBeVisible();
  const text = await draftedRequest(page, article, "Revise this spec");
  expect(text).toContain("specify");
  expect(text).toContain(specPath);
});

test("closing an effort runs as a preview and falls back to a request", async ({ page }, info) => {
  await page.goto(record(effort));
  const f = content(page);
  await expect(f.getByRole("heading", { name: "Active all checked", level: 1 })).toBeVisible();
  await expect(f.getByRole("list", { name: "Gate track" })).toContainText("Plan approval");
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
  await expect(f.getByRole("heading", { name: "1 check needs a person" })).toBeVisible();

  await page.goto(area("stage.planned"));
  await expect(f.getByRole("heading", { name: "Work", level: 1 })).toBeVisible();
  await expect(tab(f, "In flight")).toHaveAttribute("aria-selected", "true");

  await page.goto(area("stage.ready"));
  await expect(tab(f, "Next")).toHaveAttribute("aria-selected", "true");

  // The Review bookmark renders Settle; its links set params the alias must declare.
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(String(e)));
  await page.goto(area("stage", { stage: "review" }));
  await expect(tab(f, "Settle")).toHaveAttribute("aria-selected", "true");
  await f.getByRole("button", { name: "Next story" }).click();
  await expect(page).toHaveURL(/stage=review.*story=SPEC-9001-US2/);
  await f.getByRole("button", { name: "Back to Drift" }).click();
  await expect(tab(f, "Drift")).toHaveAttribute("aria-selected", "true");
  await f.getByRole("button", { name: "1 ready in a completed effort" }).click();
  await f.locator("label.rz-segment", { hasText: "List" }).click();
  await expect(page).toHaveURL(/stage=review.*show=list/);
  expect(errors).toEqual([]);
});

test("Shipped lists landed efforts before there are enough to chart", async ({ page }) => {
  await page.goto(area("work", { tab: "shipped" }));
  const f = content(page);
  await expect(f.getByText(/^2 efforts landed so far\. The chart draws when 3/)).toBeVisible();
  await expect(f.getByRole("link", { name: "Complete with unselected ready story" })).toBeVisible();
});

test("trace lists a spec's stories, criteria, and efforts", async ({ page }, info) => {
  await page.goto(area("trace", { path: specPath }));
  const f = content(page);
  await expect(f.getByRole("heading", { name: "Trace: SPEC-9001", level: 1 })).toBeVisible();
  await expect(f.getByRole("heading", { name: "Stories 4" })).toBeVisible();
  await expect(f.getByRole("heading", { name: "Criteria 8" })).toBeVisible();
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
    content(page).getByRole("article", { name: /^US3 - Recover a saved itinerary/ }),
  ).toHaveClass(/aed-hit/);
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

  for (const [url, heading] of [
    [home, "1 check needs a person"],
    [area("upkeep", { tab: "settle" }), "What still needs verification"],
    [area("work", { tab: "shipped" }), "Work"],
    [area("specs", { tab: "ledger" }), "Specs"],
    [area("upkeep", { tab: "drift" }), "Upkeep"],
    [record(specPath), specTitle],
    [record(effort), "Active all checked"],
    [record(workspace("explicit", "00")), "Harbor explicit workspace"],
    [area("trace", { path: specPath }), "Criteria 8"],
  ]) {
    await page.goto(url);
    await expect(content(page).getByRole("heading", { name: heading }).first()).toBeVisible();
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
  await expect(content(page).getByText(/^Could not load the portfolio:/)).toBeVisible({
    timeout: 20_000,
  });
  await expect(panel(page).getByText(/^Could not read the portfolio:/)).toBeVisible();
  await expect(content(page).getByText(/No specs or efforts yet/)).toHaveCount(0);
  await expect(content(page).getByRole("link", { name: /^\d+ specs?$/ })).toHaveCount(0);
});

async function narrow(page: Page, width: number) {
  await page.setViewportSize({ width, height: 900 });

  for (const url of [
    home,
    area("work"),
    area("specs", { tab: "ledger" }),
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

for (const width of [760, 640])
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
    await expect(f.getByRole("complementary", { name: "Selected story" })).toContainText(
      "Reserve a seat with an accessible confirmation",
    );
    await f.locator("label.rz-segment", { hasText: "List" }).click();
    await f.getByRole("button", { name: "Review these 1" }).click();
    await expect(tab(f, "Settle")).toHaveAttribute("aria-selected", "true");
    await expect(f.getByRole("heading", { name: /^Ready stories\s*1$/ })).toBeVisible();
    await expect(queueRows(page)).toHaveCount(1);
    await capture(page, info, "settle-from-drift");
    // Back to Drift keeps the set and the List mode it was read in.
    await f.getByRole("button", { name: "Back to Drift" }).click();
    await expect(page).toHaveURL(/cell=ready%3Adelivered/);
    await expect(page).toHaveURL(/show=list/);
    await expect(f.getByRole("radio", { name: "List" })).toBeChecked();

    // A Drift cell with nothing in it never widens to every story to settle.
    await page.goto(area("upkeep", { tab: "settle", cell: "draft:in-flight" }));
    await expect(f.getByRole("heading", { name: "Nothing to settle" })).toBeVisible();
    await expect(queueRows(page)).toHaveCount(0);
    await expect(f.getByText("What still needs verification")).toHaveCount(0);
    await f.getByRole("button", { name: "Clear filter" }).click();
    await expect(queueRows(page)).toHaveCount(2);
  });

  test("leaving a story moves on, writes nothing, and Back does not call it the last", async ({
    page,
  }) => {
    await page.goto(area("upkeep", { tab: "settle" }));
    const f = content(page);
    const side = f.getByRole("complementary", { name: "Story under review" });
    await expect(side.getByText("Reserve a seat with an accessible confirmation")).toBeVisible();
    await side.getByRole("button", { name: "Leave ready and continue" }).click();
    await expect(page).toHaveURL(/story=SPEC-9001-US2/);
    await expect(side.getByText("Left US1 as it was. Nothing was written.")).toBeVisible();
    await page.goBack();
    await expect(page).not.toHaveURL(/story=/);
    await expect(side.getByText("Reserve a seat with an accessible confirmation")).toBeVisible();
    await expect(side.getByText(/^Left US/)).toHaveCount(0);
    // The last story says so, and stays put.
    await f.getByRole("button", { name: "Next story" }).click();
    await side.getByRole("button", { name: "Leave draft and continue" }).click();
    await expect(
      side.getByText("Left US2 as it was. It is the last story in this set; nothing was written."),
    ).toBeVisible();
    await expect(page).toHaveURL(/story=SPEC-9001-US2/);

    // The last story of a Drift set is not the last once the filter is cleared.
    await page.goto(area("upkeep", { tab: "settle", cell: "ready:delivered" }));
    await side.getByRole("button", { name: "Leave ready and continue" }).click();
    await expect(side.getByText(/It is the last story in this set/)).toBeVisible();
    await f.getByRole("button", { name: "Clear filter" }).click();
    await expect(f.getByText("1 of 2")).toBeVisible();
    await expect(side.getByText(/It is the last story in this set/)).toHaveCount(0);
  });

  test("Criteria takes the note's header: Trace and the way back to the set", async ({ page }) => {
    await page.goto(area("upkeep", { tab: "settle", cell: "ready:delivered" }));
    const f = content(page);
    await f.getByText("Compare all 2 criteria", { exact: true }).click();
    await expect(f.getByRole("heading", { name: "Did US1 meet both criteria?" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Trace" })).toBeVisible();
    // The way back sits in the note's control row, not in the page.
    await expect(f.getByRole("link", { name: /^Back to 1 ready story/ })).toHaveCount(0);
    await page.getByRole("button", { name: "Back to 1 ready story" }).click();
    await expect(page).toHaveURL(/tab=settle/);
    await expect(page).toHaveURL(/cell=ready%3Adelivered/);
    await expect(page).toHaveURL(/story=SPEC-9001-US1/);
  });

  test("Criteria places the effort's exceptions on the story they name", async ({ page }, info) => {
    await page.goto(area("upkeep", { tab: "settle" }));
    const f = content(page);
    await f.getByText("Compare all 2 criteria", { exact: true }).click();
    await expect(f.getByRole("heading", { name: "Did US1 meet both criteria?" })).toBeVisible();
    // "SPEC-9001 US1-AC1" is a qualified id with a space; its verdict is worded from the lead.
    await expect(
      f.locator(".aed-criterion", { hasText: "A confirmation remains readable" }),
    ).toContainText("Deferred");
    await expect(
      f.locator(".aed-criterion", { hasText: "A cancellation preserves" }),
    ).toContainText("Reported");
    await capture(page, info, "criteria");

    // "SPEC-9002 US2-AC1" names another spec's US2; it is never an exception on this spec's US2.
    await page.goto(area("upkeep", { tab: "settle", story: "SPEC-9001-US2" }));
    const side = f.getByRole("complementary", { name: "Story under review" });
    await expect(side.getByText(/Its delivery notes do not name this story\./)).toBeVisible();
    await expect(side.getByText("Shared disruption copy")).toHaveCount(0);
    await page.goto(record(specPath, { story: "SPEC-9001-US2" }));
    await expect(f.locator(".aed-criterion").first()).toContainText("Not mentioned");
    await expect(f.getByText("Exception", { exact: true })).toHaveCount(0);
  });

  test("an effort report that fails to load is unknown, never unmentioned", async ({ page }) => {
    let fail = true;
    await page.route("**/api/v1/graphql", async (route) => {
      if (fail && route.request().postData()?.includes("AgenticEngineeringStoryEvidence"))
        return route.fulfill({ json: { errors: [{ message: "evidence read failed" }] } });

      return route.fallback();
    });
    await page.goto(area("upkeep", { tab: "settle" }));
    const f = content(page);
    const side = f.getByRole("complementary", { name: "Story under review" });
    await expect(side.getByText(/^Couldn't load the effort report/)).toBeVisible({
      timeout: 20_000,
    });
    await expect(side.getByText(/records nothing still to verify/)).toHaveCount(0);
    await expect(
      side.getByText("Its delivery notes could not be read.", { exact: false }),
    ).toBeVisible();

    await page.goto(record(specPath, { story: "SPEC-9001-US1" }));
    await expect(f.getByText(/^Couldn't load the effort report/).first()).toBeVisible({
      timeout: 20_000,
    });
    await expect(f.getByText("Not mentioned")).toHaveCount(0);
    await expect(f.getByText("Unknown").first()).toBeVisible();
    fail = false;
    await f.getByRole("button", { name: "Retry" }).first().click();
    await expect(
      f.locator(".aed-criterion", { hasText: "A confirmation remains readable" }),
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
    await page.goto(area("upkeep", { tab: "settle" }));
    const f = content(page);
    await f.getByRole("button", { name: "Compare with the default preview" }).click();
    await expect(
      f.getByRole("heading", { name: "Both lists show 2. Only 1 match." }),
    ).toBeVisible();
    await expect(tab(f, "Differences")).toHaveAccessibleName(/^Differences\s*2$/);
    await expect(tab(f, "In both")).toHaveAccessibleName(/^In both\s*1$/);
    await expect(tab(f, "All stories")).toHaveAccessibleName(/^All stories\s*3$/);
    // One spec differs both ways; the inspector explains each direction.
    await expect(f.getByRole("heading", { name: "Why 1 is missing from Settle" })).toBeVisible();
    await expect(
      f.getByRole("heading", { name: "Why 1 is missing from the preview" }),
    ).toBeVisible();
    await capture(page, info, "compare");

    refused = ["no effort on main matches EFF-X"];
    await f.getByRole("button", { name: "Compare again" }).first().click();
    await expect(f.getByRole("heading", { name: "The default preview refused" })).toBeVisible();
    await expect(f.getByText(/It refused: no effort on main matches EFF-X\./)).toBeVisible();
    await expect(tab(f, "Differences")).toHaveAccessibleName(/^Differences$/);

    // A failed run after a good one shows no counts from the earlier run.
    refused = undefined;
    await f.getByRole("button", { name: "Compare again" }).first().click();
    await expect(tab(f, "Differences")).toHaveAccessibleName(/^Differences\s*2$/);
    await page.unroute("**/api/v1/actions/agentic-engineering/settle");
    await page.route("**/api/v1/actions/agentic-engineering/settle", (route) =>
      route.fulfill({ status: 503, json: { error: "unavailable" } }),
    );
    await f.getByRole("button", { name: "Compare again" }).first().click();
    await expect(f.getByRole("heading", { name: "The default preview did not run" })).toBeVisible();
    await expect(tab(f, "Differences")).toHaveAccessibleName(/^Differences$/);
    await expect(tab(f, "In both")).toHaveAccessibleName(/^In both$/);
    await expect(tab(f, "All stories")).toHaveAccessibleName(/^All stories$/);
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
    await page.goto(area("upkeep", { tab: "compare", spec: "SPEC-9001" }));
    const f = content(page);
    const why = f.getByRole("complementary", { name: "Why the lists differ" });
    await expect(
      why.getByRole("heading", { name: "Why 2 are missing from the preview" }),
    ).toBeVisible();
    await expect(why.getByText(/US1 is mentioned only as plain text/)).toBeVisible();
    await expect(
      why.getByText(/US2 is in no completed effort the default preview found/),
    ).toBeVisible();
    await expect(why.getByText(/names a story range/)).toBeVisible();
    const skipped = f.locator(".aed-block", { hasText: "Why the preview skips 1 in" });
    await expect(skipped.getByRole("link", { name: /^US1 in / })).toHaveCount(2);
  });

  test("on a narrow page the evidence opens under the chosen row", async ({ page }, info) => {
    await page.setViewportSize({ width: 760, height: 900 });
    await page.goto(area("upkeep", { tab: "settle" }));
    const f = content(page);
    const row = f.locator('.aed-queue [data-story="SPEC-9001-US1"]');
    await expect(row.locator(".aed-inline")).toContainText("What still needs verification");
    await expect(f.getByRole("complementary", { name: "Story under review" })).toHaveCount(0);
    await capture(page, info, "settle-760");
    await noOverflow(page);
  });
});
