import { expect, test, type Page } from "@playwright/test";
import {
  area,
  capture,
  content,
  draftedRequest,
  home,
  noOverflow,
  panel,
  record,
  specPath,
  specTitle,
  tab,
  workspace,
} from "./helpers";

const effort = "docs/efforts/2026-11-09-10-02-harbor.md";

for (const colorScheme of ["light", "dark"] as const) {
  test.describe(colorScheme, () => {
    test.use({ colorScheme, viewport: { width: 1280, height: 900 } });

    test("Home places the portfolio and says what it could not read", async ({ page }, info) => {
      await page.goto(home);
      const f = content(page);
      // The workspace header shows the group title; the page keeps its h1 for screen readers.
      await expect(f.getByRole("heading", { name: "Agentic Engineering", level: 1 })).toHaveCount(
        1,
      );
      await expect(f.getByRole("link", { name: "5 specs", exact: true })).toBeVisible();
      await expect(f.getByRole("link", { name: "10 in flight", exact: true })).toBeVisible();
      // The fixture repository is untrusted, so Git and history are not read; Home says so.
      await expect(f.getByText(/^Showing the default branch only:/)).toBeVisible();
      await expect(f.getByText(/^Landing dates are authored, not read from Git:/)).toBeVisible();
      await expect(f.getByRole("link", { name: /In review, PR state not read/ })).toBeVisible();
      const needs = f.getByRole("region", { name: "Needs you" });
      await expect(needs.getByRole("heading", { name: "Needs you 2" })).toBeVisible();
      await expect(needs.getByRole("listitem")).toHaveCount(2);
      // Ten landed efforts still open roll up into one row that opens their list.
      await expect(needs.getByText("10 landed efforts still open")).toBeVisible();
      await expect(needs.getByRole("link", { name: "Open the landed efforts" })).toBeVisible();
      await expect(
        f.getByRole("region", { name: "Waiting on you" }).getByText(/^Branches were not read/),
      ).toBeVisible();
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
  await f.getByRole("link", { name: /^11 Unclosed efforts/ }).click();
  await expect(page).toHaveURL(/view=agentic-engineering\.upkeep&tab=unclosed/);
  await expect(tab(f, "Unclosed")).toHaveAttribute("aria-selected", "true");
  // Unclosed groups its efforts by reason; together the groups hold exactly the eleven counted.
  await expect(f.getByRole("main").getByRole("region").getByRole("listitem")).toHaveCount(11);
  await page.goto(home);
  await f.getByRole("link", { name: "10 in flight", exact: true }).click();
  await expect(page).toHaveURL(/view=agentic-engineering\.work&tab=inflight/);
  await expect(f.getByRole("heading", { name: "Landed, still open 10" })).toBeVisible();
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
  const check = /Walk the harbor booking flow in the packaged app/;
  await page.goto(home);
  const f = content(page);
  await expect(f.getByRole("link", { name: /^1 Owed checks, 1 overdue/ })).toBeVisible();
  await expect(f.getByRole("region", { name: "Needs you" }).getByText(check)).toBeVisible();
  await page.goto(area("work", { tab: "owed" }));
  await expect(tab(f, "Owed checks")).toHaveAccessibleName(/^Owed checks\s*1$/);
  await expect(f.getByText(check)).toBeVisible();
  await expect(f.getByText(/^Owed checks were not read/)).toHaveCount(0);
  await expect(f.getByText("Click-through", { exact: true })).toBeVisible();
});

test("a cold-opened spec focuses the story in its URL and shows whole criteria", async ({
  page,
}, info) => {
  await page.goto(record(specPath, { story: "SPEC-9001-US1" }));
  const f = content(page);
  await expect(f.getByRole("heading", { name: specTitle, level: 1 })).toBeVisible();
  const story = f.getByRole("article", { name: /^US1 - Reserve a seat/ });
  await expect(story).toHaveClass(/aed-hit/);
  await expect(story.getByText(/harbor confirmation ends here\.$/)).toBeVisible();
  await expect(f.getByText("^ae-a-confirmation")).toHaveCount(0);
  await expect(f.getByRole("article", { name: /^US2 - / })).not.toHaveClass(/aed-hit/);
  await capture(page, info, "spec-story");
});

test("criteria links open the notes they name, resolved from the spec", async ({ page }) => {
  await page.goto(record(specPath, { story: "SPEC-9001-US1" }));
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
  await expect(f.getByRole("region", { name: "Needs you" })).toBeVisible();

  await page.goto(area("stage.planned"));
  await expect(f.getByRole("heading", { name: "Work", level: 1 })).toBeVisible();
  await expect(tab(f, "In flight")).toHaveAttribute("aria-selected", "true");

  await page.goto(area("stage.ready"));
  await expect(tab(f, "Next")).toHaveAttribute("aria-selected", "true");

  await page.goto(area("stage", { stage: "review" }));
  await expect(tab(f, "Settle")).toHaveAttribute("aria-selected", "true");
});

test("Shipped lists landed efforts before there are enough to chart", async ({ page }) => {
  await page.goto(area("work", { tab: "shipped" }));
  const f = content(page);
  await expect(f.getByText(/^1 effort landed so far\. The chart draws when 3/)).toBeVisible();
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
  const find = panel(page).getByRole("searchbox", { name: /Find a spec, story, or effort/ });
  await find.fill("SPEC-9001-US2");
  await panel(page)
    .getByRole("region", { name: "Matches" })
    .getByRole("button", { name: /Explain a service disruption/ })
    .click();
  await expect(page).toHaveURL(/story=SPEC-9001-US2/);
  await expect(
    content(page).getByRole("article", { name: /^US2 - Explain a service disruption/ }),
  ).toHaveClass(/aed-hit/);
});

test("a continuous visit logs no console errors", async ({ page }) => {
  const errors: string[] = [];
  page.on("console", (m) => m.type() === "error" && errors.push(m.text()));
  page.on("pageerror", (e) => errors.push(String(e)));

  for (const [url, heading] of [
    [home, "Needs you 2"],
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
  expect(result.data.effort).toHaveLength(12);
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
