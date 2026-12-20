import { expect, test } from "@playwright/test";

import { HOME, area, consoleErrors, content, list, record } from "./kb";

import { AREAS, fixture, h1, panel, rail } from "./area-fixtures";

test("the group lists its area pages; each opens with the panel and no browser errors", async ({
  page,
}) => {
  const errors = consoleErrors(page);
  await page.goto(HOME);
  await expect(h1(page, fixture().title)).toBeVisible();
  const pages = rail(page).getByRole("navigation", { name: "Knowledge Base" });
  await expect(pages.getByRole("button", { name: /^(?!Pin )/ })).toHaveText(
    AREAS.map((a) => a.name),
  );

  for (const { name, view, tabs } of AREAS) {
    await pages.getByRole("button", { name, exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`view=ao-kb\\.${view}`));
    await expect(h1(page, name)).toBeVisible();
    await expect(
      panel(page).getByRole("heading", { name: fixture().title, level: 1 }),
    ).toBeVisible();

    for (const tab of tabs)
      await expect(content(page).getByRole("tab", { name: new RegExp(`^${tab}`) })).toBeVisible();
  }

  expect(errors).toEqual([]);
});

test("Home's areas open the pages that hold their counts", async ({ page }) => {
  await page.goto(HOME);
  const f = content(page);
  const areas = f.getByRole("region", { name: "Areas", exact: true });

  for (const { name, view } of AREAS)
    await expect(areas.getByRole("link", { name, exact: true })).toHaveAttribute(
      "href",
      new RegExp(`view=ao-kb\\.${view}`),
    );

  await expect(areas).toContainText(fixture().areas);
  // Both fixtures project a single product, even when the account offers other filters.
  await expect(f.getByRole("region", { name: "Products", exact: true })).toHaveCount(0);
  await areas.getByRole("link", { name: "Decisions", exact: true }).click();
  await expect(h1(page, "Decisions")).toBeVisible();
});

test("Knowledge's tabs switch in the URL, and a product narrows every tab", async ({ page }) => {
  await page.goto(area("overview"));
  const f = content(page);

  for (const holds of fixture().holds)
    await expect(f.getByRole("link", { name: holds, exact: true })).toBeVisible();

  await f.getByRole("tab", { name: "Holdings by topic" }).click();
  await expect(page).toHaveURL(/tab=holdings/);
  await expect(f.getByRole("heading", { name: /^What the KB holds on each topic/ })).toBeVisible();
  await f.getByRole("tab", { name: "Sources by date" }).click();
  await expect(page).toHaveURL(/tab=sources/);
  await expect(f.getByRole("heading", { name: /^Sources by date/ })).toBeVisible();
  await page.goBack();
  await expect(f.getByRole("tab", { name: "Holdings by topic" })).toHaveAttribute(
    "aria-selected",
    "true",
  );

  const product = f.getByRole("radiogroup", { name: "Product" });

  if (!fixture().products.length) {
    await expect(product).toHaveCount(0);

    return;
  }

  await expect(product.getByRole("radio")).toHaveCount(fixture().products.length);
  // The choices are labelled radios, chosen by their labels.
  await product.getByText("Alpha", { exact: true }).click();
  await expect(product.getByRole("radio", { name: "Alpha" })).toBeChecked();
  await expect(page).toHaveURL(/product=alpha/);
  await f.getByRole("tab", { name: "Topics" }).click();
  await expect(page).toHaveURL(/product=alpha/);
  await expect(f.getByText(/Alpha's claims fall in \d+/)).toBeVisible();
});

test("record pages for a claim, a concept, a source, and an artifact", async ({ page }) => {
  const errors = consoleErrors(page);
  const { claim, concept, source, artifact } = fixture();

  for (const [path, title] of [
    [claim.path, claim.headline],
    [concept.path, concept.title],
    [source.path, source.title],
    [artifact.path, artifact.title],
  ]) {
    await page.goto(record(path));
    await expect(h1(page, title)).toBeVisible();
    await expect(
      page.getByRole("tablist", { name: "Open notes" }).getByRole("tab", { selected: true }),
    ).toHaveText(new RegExp(`^${title}`));
  }

  expect(errors).toEqual([]);
});

test("a kind's list opens a model record, and the record joins the claims it rests on", async ({
  page,
}) => {
  const errors = consoleErrors(page);
  const { feature } = fixture();
  await page.goto(feature.list);
  const f = content(page);
  await expect(f.getByRole("listitem").getByRole("link")).toHaveText(feature.rows);
  await f.getByRole("link", { name: feature.title, exact: true }).click();
  await expect(h1(page, feature.title)).toBeVisible();
  await expect(f.getByRole("article", { name: feature.title })).toContainText(feature.key);
  const known = f.getByRole("region", { name: "What we know", exact: true });
  await expect(known.getByRole("listitem").getByRole("link")).toHaveText(feature.claims);

  if (test.info().project.name === "booking") {
    const questions = f.getByRole("region", { name: /^Open questions/ });

    await expect(questions.getByRole("listitem")).toHaveCount(1);
    await expect(
      questions.getByRole("link", { name: "Check referral before booking?" }),
    ).toBeVisible();
  }

  for (const id of feature.unresolved)
    await expect(
      known
        .getByRole("listitem")
        .filter({ hasText: "No claim with this ID" })
        .filter({
          has: f.getByText(id, { exact: true }),
        }),
    ).toHaveCount(1);

  // A claim the record rests on opens the claim, which lists the record among what cites it.
  await known.getByRole("link", { name: feature.claims[0], exact: true }).first().click();
  await expect(h1(page, feature.claims[0])).toBeVisible();
  await expect(f.getByRole("region", { name: "Cited by", exact: true })).toContainText(feature.key);
  expect(errors).toEqual([]);
});

test("the model records page shows only the perspectives its kinds fill", async ({ page }) => {
  await page.goto("/notes/aokb-model-record");
  const tabs = content(page).getByRole("tablist", { name: "Model record perspective" });
  await expect(tabs.getByRole("tab")).toHaveCount(test.info().project.name === "booking" ? 2 : 1);
  await expect(content(page).getByRole("region", { name: "Feature", exact: true })).toHaveCount(
    test.info().project.name === "booking" ? 0 : 1,
  );
  await page.goto(area("system"));
  await expect(content(page).getByRole("tab")).toHaveText(fixture().systemTabs);
});

test(
  "model lists, the System map, and Delivery disclose partial results",
  { tag: "@booking-fixture" },
  async ({ page }) => {
    let delivery = false;
    await page.route("**/api/v1/graphql", async (route) => {
      const body = route.request().postDataJSON();

      // Ask the real runtime for one row so its coverage reports what was left out.
      const root = body.query.includes("workspace { fields { name links")
        ? "aOKBModel_screen_single"
        : "aOKBModel_feature_single";

      const query =
        !delivery || body.query.includes("fields { name links { value resolved")
          ? body.query.replace(`${root}(first: 1000`, `${root}(first: 1`)
          : body.query;

      await route.continue(query === body.query ? {} : { postData: { ...body, query } });
    });

    await page.goto(fixture().feature.list);
    await expect(content(page).getByRole("alert")).toContainText(
      "aOKBModel_feature_single read 1 record (capped)",
    );

    await page.goto(area("system", { map: "people" }));
    await expect(
      content(page).getByRole("alert").filter({ hasText: "aOKBModel_screen_single" }),
    ).toContainText("aOKBModel_screen_single read 1 record (capped)");

    delivery = true;
    await page.goto(area("delivery"));
    await expect(content(page).getByRole("alert")).toContainText(
      "aOKBModel_feature_single read 1 record (capped)",
    );
  },
);

test(
  "Home and Decisions disclose partial scope-call results",
  { tag: "@booking-fixture" },
  async ({ page }) => {
    await page.route("**/api/v1/graphql", async (route) => {
      const body = route.request().postDataJSON();

      const query = body.query.includes("title content ref")
        ? body.query.replace(
            "aOKBModel_scope_2d_question_single(first: 1000)",
            "aOKBModel_scope_2d_question_single(first: 1)",
          )
        : body.query;

      await route.continue(query === body.query ? {} : { postData: { ...body, query } });
    });

    for (const url of [HOME, area("decisions", { tab: "scope" })]) {
      await page.goto(url);
      await expect(content(page).getByRole("alert")).toContainText(
        "aOKBModel_scope_2d_question_single read 1 record (capped)",
      );
    }
  },
);

test(
  "model summaries disclose a stale binding generation",
  { tag: "@booking-fixture" },
  async ({ page }) => {
    await page.route(
      (url) => url.searchParams.get("path")?.endsWith("/bindings/manifest.json") ?? false,
      (route) => route.fulfill({ json: { content: JSON.stringify({ status: "stale" }) } }),
    );

    for (const url of [HOME, area("decisions"), area("delivery")]) {
      await page.goto(url);
      await expect(content(page).getByText(/^Product model bindings are stale/)).toBeVisible();
    }
  },
);

test(
  "capped artifacts leave unread deliverables unverified",
  { tag: "@booking-fixture" },
  async ({ page }) => {
    await page.route(
      (url) => url.searchParams.get("path") === ".kb/config/expected-artifacts.yaml",
      (route) =>
        route.fulfill({
          json: { content: "expected_artifacts:\n  definition: [synthetic-deliverable]\n" },
        }),
    );
    await page.route("**/api/v1/graphql", async (route) => {
      const body = route.request().postDataJSON();
      const query = body.query.replace("artifact(first: 1000)", "artifact(first: 1)");

      await route.continue(query === body.query ? {} : { postData: { ...body, query } });
    });

    await page.goto(area("delivery", { tab: "deliverables" }));
    const view = content(page);
    const row = view.getByRole("row", { name: /Synthetic deliverable/ });

    await expect(view.getByRole("alert")).toContainText("artifact read 1 record (capped)");
    await expect(row).toContainText("not verified");
    await expect(row.getByRole("button", { name: "Generate" })).toHaveCount(0);

    await page.goto(HOME);
    await expect(view.getByRole("link", { name: "Deliverable coverage incomplete" })).toBeVisible();
  },
);

test(
  "Decisions reads the selected product's log and recognizes its logged claims",
  { tag: "@product-fixture" },
  async ({ page }) => {
    await page.goto(area("decisions", { tab: "log", product: "alpha" }));
    const view = content(page);
    const log = view.getByRole("region", { name: "Logged decisions" });

    await expect(log.getByText("alpha decision entry", { exact: true })).toBeVisible();
    await expect(
      log.getByRole("link", { name: "products/alpha/decisions.md" }).first(),
    ).toBeVisible();
    await expect(log.getByText("beta decision entry", { exact: true })).toHaveCount(0);
    const unlogged = view.getByRole("region", { name: "Decision claims not yet logged" });
    await expect(unlogged.getByRole("link", { name: "Synthetic alpha/selected.md" })).toBeVisible();
    await expect(
      unlogged.getByRole("link", { name: "Synthetic selected.md", exact: true }),
    ).toHaveCount(0);

    await page.goto(area("decisions", { tab: "log", product: "beta" }));
    await expect(log.getByText("beta decision entry", { exact: true })).toBeVisible();
    await expect(log.getByText("alpha decision entry", { exact: true })).toHaveCount(0);

    await page.goto(HOME);
    await expect(
      content(page).getByText("1 decision claim not in the log", { exact: true }),
    ).toBeVisible();
  },
);

test(
  "product assertion links include untagged shared claims",
  { tag: "@product-fixture" },
  async ({ page }) => {
    await page.goto(list("assertion", { product: "alpha" }));
    await expect(
      content(page).getByRole("link", { name: "Synthetic untagged.md", exact: true }),
    ).toBeVisible();
  },
);

test(
  "a conflict keeps both claims when their file stems match",
  { tag: "@product-fixture" },
  async ({ page, context }) => {
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    await page.goto(area("decisions", { item: "cf-002" }));
    const view = content(page);

    await expect(
      view.getByRole("heading", { name: "Synthetic selected.md vs Synthetic alpha/selected.md" }),
    ).toBeVisible();
    const request = view.locator(".ak-request").filter({ hasText: "Record the resolution" });

    await request.getByRole("button", { name: "More ways to use this request" }).click();
    await view.getByRole("menuitemradio", { name: "Copy request" }).click();
    await expect
      .poll(() => page.evaluate(() => navigator.clipboard.readText()))
      .toContain("assertions/selected.md");
    expect(await page.evaluate(() => navigator.clipboard.readText())).toContain(
      "assertions/alpha/selected.md",
    );
  },
);

test(
  "the first product decision points to its own log",
  { tag: "@product-fixture" },
  async ({ page, context }) => {
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    const logPath = "products/alpha/decisions.md";

    await page.route(
      (url) => url.searchParams.get("path") === logPath,
      (route) => route.fulfill({ status: 404, json: { error: "File not found" } }),
    );
    await page.goto(area("decisions", { tab: "log", product: "alpha" }));
    const view = content(page);

    await view
      .getByRole("row", { name: /^Synthetic selected\.md/ })
      .getByRole("button", { name: "Draft log entry" })
      .click();

    for (const label of ["Draft this entry", "Append this entry"]) {
      const request = view.locator(".ak-request").filter({ hasText: label });

      await request.getByRole("button", { name: "More ways to use this request" }).click();
      await view.getByRole("menuitemradio", { name: "Copy request" }).click();
      await expect
        .poll(() => page.evaluate(() => navigator.clipboard.readText()))
        .toContain(logPath);
    }
  },
);

test(
  "an untagged source belongs to its product folder",
  { tag: "@product-fixture" },
  async ({ page }) => {
    const view = content(page);

    await page.goto(area("overview", { tab: "sources", product: "alpha" }));
    await expect(view.getByText(/1 with no date/)).toBeVisible();
    await page.goto(area("overview", { tab: "sources", product: "beta" }));
    await expect(view.getByText(/none with no date/)).toBeVisible();
  },
);

test(
  "Briefings uses the selected product's artifacts and deliverable count",
  { tag: "@product-fixture" },
  async ({ page }) => {
    await page.route(
      (url) => url.searchParams.get("path") === ".kb/config/expected-artifacts.yaml",
      (route) =>
        route.fulfill({
          json: { content: "expected_artifacts:\n  definition: [definition-briefing-beta]\n" },
        }),
    );
    // The product fixture indexes Alpha. Add the row a shared account would also return.
    await page.route("**/api/v1/graphql", async (route) => {
      const { query } = route.request().postDataJSON();

      if (
        !query.includes("artifact(first: 1000)") ||
        !query.includes("additionalAssertionReferencesCount")
      ) {
        return route.continue();
      }

      const response = await route.fetch();
      const result = await response.json();

      result.data.artifact.push({
        path: "artifacts/01_define/beta/definition-briefing-beta.md",
        name: "Definition briefing for beta",
        artifactType: "definition-briefing",
        products: ["beta"],
      });
      await route.fulfill({ response, json: result });
    });
    await page.goto(area("delivery", { tab: "briefings", product: "alpha" }));
    const row = content(page).getByRole("row", { name: /^Definition briefing/ });

    await expect(row.getByRole("link", { name: "Definition briefing for alpha" })).toBeVisible();
    await expect(row.getByRole("link", { name: /definition[- ]briefing.*beta/i })).toHaveCount(0);
    await expect(row).toContainText("1 deliverable not written");
  },
);
