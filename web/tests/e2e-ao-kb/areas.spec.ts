import { expect, test } from "@playwright/test";

import {
  HOME,
  area,
  consoleErrors,
  content,
  copyRequest,
  leaf,
  list,
  record,
  row,
  tab,
} from "./kb";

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

    for (const name of tabs) await expect(tab(page, new RegExp(`^${name}`))).toBeVisible();
  }

  expect(errors).toEqual([]);
});

test("Home's pages open what holds their counts", async ({ page }) => {
  await page.goto(HOME);

  for (const { name, view } of AREAS) {
    await row(page, name).getByRole("button", { name, exact: true }).click();
    await expect(leaf(page).getByRole("link", { name: `Open ${name}` })).toHaveAttribute(
      "href",
      new RegExp(`view=ao-kb\\.${view}`),
    );
  }

  await expect(row(page, "Knowledge").first()).toContainText(fixture().knowledge);
  // Both fixtures project a single product, even when the account offers other filters.
  await expect(content(page).getByRole("heading", { name: /^Products/ })).toHaveCount(0);
  await row(page, "Decisions").getByRole("button", { name: "Decisions", exact: true }).click();
  await leaf(page).getByRole("link", { name: "Open Decisions" }).click();
  await expect(h1(page, "Decisions")).toBeVisible();
});

test("Knowledge's tabs switch in the URL, and a product narrows every tab", async ({ page }) => {
  await page.goto(area("overview"));
  const f = content(page);

  for (const holds of fixture().holds)
    await expect(f.getByRole("link", { name: holds, exact: true })).toBeVisible();

  await tab(page, "Holdings by topic").click();
  await expect(page).toHaveURL(/tab=holdings/);
  // The product fixture files no claim under its one topic.
  await expect(
    fixture().products.length
      ? f.getByText("No topic holds a claim yet")
      : f.getByRole("grid", { name: /^Topics by claim kind/ }),
  ).toBeVisible();
  await tab(page, "Sources by date").click();
  await expect(page).toHaveURL(/tab=sources/);
  await expect(f.getByRole("table", { name: "Sources" })).toBeVisible();
  await page.goBack();
  await expect(tab(page, "Holdings by topic")).toHaveAttribute("aria-selected", "true");

  const product = f.getByRole("combobox", { name: "Product" });

  if (!fixture().products.length) {
    await expect(product).toHaveCount(0);

    return;
  }

  await expect(product.getByRole("option")).toHaveText(fixture().products);
  await product.selectOption("Alpha");
  await expect(page).toHaveURL(/product=alpha/);
  await tab(page, "Topics").click();
  await expect(page).toHaveURL(/product=alpha/);
  await expect(f.getByText(/^Alpha's claims, and those tagged for every product\./)).toBeVisible();
  await expect(f.getByText("No topic has a claim for this product")).toBeVisible();
  await f.getByRole("button", { name: "Remove the product filter" }).click();
  await expect(page).not.toHaveURL(/product=/);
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
  await expect(row(page, "").getByRole("link")).toHaveText(feature.rows);

  // The row opens the record beside the list, with the claims it rests on as links.
  await row(page, feature.title).click({ position: { x: 4, y: 4 } });
  const known = leaf(page).getByRole("region", { name: "What it rests on" });
  await expect(known.getByRole("link").filter({ hasNotText: /^and \d+ more$/ })).toHaveText(
    feature.claims,
  );
  await leaf(page).getByRole("link", { name: "Open", exact: true }).click();
  await expect(h1(page, feature.title)).toBeVisible();
  await expect(f.getByText(feature.key, { exact: true }).filter({ visible: true })).toBeVisible();
  const claims = f.locator('[data-row]:visible a[href*="note=assertions"]');
  await expect(claims).toHaveText(feature.claims);

  if (test.info().project.name === "booking") {
    await expect(f.getByRole("heading", { name: "Open questions 1" })).toBeVisible();
    await expect(row(page, "Check the referral")).toHaveCount(1);
  }

  for (const id of feature.unresolved)
    await expect(
      row(page, "No claim has this id").filter({ has: f.getByText(id, { exact: true }) }),
    ).toHaveCount(1);

  // A claim the record rests on opens the claim, which lists the record among what relies on it.
  await claims.first().click();
  await leaf(page).getByRole("link", { name: "Open", exact: true }).click();
  await expect(h1(page, feature.claims[0])).toBeVisible();
  await expect(f.getByRole("heading", { name: /^What relies on it/ })).toBeVisible();
  await expect(row(page, feature.title).first()).toBeVisible();
  expect(errors).toEqual([]);
});

test("the model records page shows only the perspectives its kinds fill", async ({ page }) => {
  await page.goto("/notes/aokb-model-record");
  const f = content(page);
  await expect(f.getByRole("heading", { name: /^Feature/ })).toHaveCount(
    test.info().project.name === "booking" ? 0 : 1,
  );
  // A choice of one perspective is no choice, so its picker is left out.
  await expect(
    page.locator("main").getByRole("radiogroup", { name: "Model record perspective" }),
  ).toHaveCount(test.info().project.name === "booking" ? 1 : 0);
  await page.goto(area("system"));
  await expect(
    page.locator("main").getByRole("tablist", { name: "System perspective" }).getByRole("tab"),
  ).toHaveText(fixture().systemTabs);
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
    const f = content(page);
    await expect(f.getByText(/aOKBModel_feature_single read 1 record \(capped\)/)).toBeVisible();

    await page.goto(area("system", { map: "people" }));
    await expect(f.getByText(/aOKBModel_screen_single read 1 record \(capped\)/)).toBeVisible();

    delivery = true;
    await page.goto(area("delivery"));
    await expect(f.getByText(/aOKBModel_feature_single read 1 record \(capped\)/)).toBeVisible();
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
      await expect(
        content(page).getByText(/aOKBModel_scope_2d_question_single read 1 record \(capped\)/),
      ).toBeVisible();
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
    const deliverable = row(page, "Synthetic deliverable");

    await expect(view.getByText(/artifact read 1 record \(capped\)/)).toBeVisible();
    await expect(deliverable).toContainText(/not verified/i);
    // Nothing offers to write a deliverable that may exist among the unread artifacts.
    await deliverable.click();
    await expect(leaf(page).getByRole("button", { name: "Write it" })).toHaveCount(0);

    await page.goto(HOME);
    await expect(row(page, "Definition & delivery")).toContainText(
      /deliverables could not all be read/,
    );
  },
);

test(
  "Decisions reads the selected product's log and recognizes its logged claims",
  { tag: "@product-fixture" },
  async ({ page }) => {
    await page.goto(area("decisions", { tab: "log", product: "alpha" }));
    const view = content(page);

    const entry = (product: string) =>
      row(page, `${product} decision entry`).getByRole("button", {
        name: `${product} decision entry`,
      });

    await expect(entry("alpha")).toBeVisible();
    await expect(
      view.getByRole("link", { name: "products/alpha/decisions.md" }).first(),
    ).toBeVisible();
    await expect(entry("beta")).toHaveCount(0);
    await view.getByRole("button", { name: "Not in the log yet 1" }).click();
    await expect(row(page, /^Not in the log yet/)).toHaveCount(1);
    await expect(row(page, "Synthetic alpha/selected.md")).toBeVisible();

    await page.goto(area("decisions", { tab: "log", product: "beta" }));
    await expect(entry("beta")).toBeVisible();
    await expect(entry("alpha")).toHaveCount(0);

    await page.goto(HOME);
    await expect(row(page, "1 decision not in the log")).toBeVisible();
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

    const request = await copyRequest(
      page,
      leaf(page).getByRole("region", { name: "Also ask an agent to" }),
    );

    expect(request).toContain("assertions/selected.md");
    expect(request).toContain("assertions/alpha/selected.md");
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
    await row(page, "Synthetic selected.md").first().click();
    await expect(leaf(page).getByRole("button", { name: "Draft entry" })).toBeVisible();
    await expect(leaf(page).getByRole("region", { name: "The entry it would make" })).toContainText(
      logPath,
    );
    const also = leaf(page).getByRole("region", { name: "Also ask an agent to" });

    await expect(also.getByRole("button", { name: "Append entry" })).toBeVisible();
    expect(await copyRequest(page, also)).toContain(logPath);
    // The leaf's own request, last in its foot.
    expect(await copyRequest(page, leaf(page))).toContain(logPath);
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
    await expect(view.getByText("0 sources")).toBeVisible();
    await expect(view.getByText(/with no date/)).toHaveCount(0);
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
    await row(page, "Definition briefing").click();

    await expect(
      leaf(page).getByRole("link", { name: "Definition briefing for alpha" }),
    ).toBeVisible();
    await expect(
      leaf(page).getByRole("link", { name: /definition[- ]briefing.*beta/i }),
    ).toHaveCount(0);
    await expect(leaf(page)).toContainText("1 deliverable not written");
  },
);
