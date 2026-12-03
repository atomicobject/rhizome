import { expect, test, type Page } from "@playwright/test";

import { HOME, area, consoleErrors, content, list, overflows, record } from "./kb";

// The Knowledge Base experience across AO KB shapes: playwright.ao-kb.config.ts runs this file on
// the booking fixture (one product, a full product model) and on the product fixture (an account
// with product alpha selected, holding only features). What differs by fixture is in FIXTURES; a kind
// a KB lacks leaves its sections out, with no error in the browser.

type Fixture = {
  /** The KB's title: its map of content, else the vault's folder. */
  title: string;
  holds: string[];
  /** Home's line for Knowledge. */
  areas: string;
  /** Product filter choices; none when every claim belongs to one product. */
  products: string[];
  claim: { path: string; headline: string };
  concept: { path: string; title: string };
  source: { path: string; title: string };
  artifact: { path: string; title: string };
  /** A feature, opened from its kind's list, and the claims its supported_by resolves to. */
  feature: {
    list: string;
    /** The list's rows: its own type's records, one origin at a time. */
    rows: string[];
    title: string;
    key: string;
    claims: string[];
    unresolved: string[];
  };
  /** System's perspective tabs: Map and Overview, then one per lens the model fills. */
  systemTabs: string[];
};

const FIXTURES = {
  booking: {
    title: "booking",
    holds: ["22 assertions", "7 concepts", "9 sources"],
    areas: "22 claims, 7 concepts, 9 sources",
    products: [],
    claim: {
      path: "assertions/clinic-patient-books-own-slot.md",
      headline: "Patients book their own slots",
    },
    concept: { path: "concepts/self-service.md", title: "Self Service" },
    source: { path: "sources/clinic-operations-sync.md", title: "Clinic operations sync" },
    artifact: { path: "artifacts/booking-prd.md", title: "Booking product brief" },
    feature: {
      list: "/notes/aokb-model-feature-single",
      rows: ["Cancel an appointment", "Book an appointment"],
      title: "Book an appointment",
      key: "FEAT-book",
      claims: ["Patients book their own slots", "Patients book their own slots"],
      unresolved: ["a-missing"],
    },
    systemTabs: ["Map", "Overview", "People & screens5"],
  },
  product: {
    title: "Account",
    holds: ["8 assertions", "1 concept", "1 source"],
    areas: "8 claims, 1 concept, 1 source",
    products: ["All", "Alpha", "Beta"],
    claim: { path: "assertions/shared.md", headline: "Synthetic shared.md" },
    concept: { path: "concepts/alpha/record.md", title: "Synthetic alpha" },
    source: { path: "sources/alpha/record.md", title: "Synthetic alpha" },
    artifact: { path: "artifacts/01_define/alpha/record.md", title: "Synthetic alpha" },
    feature: {
      list: "/notes/aokb-model-feature-product",
      // The account's own features are on the account origin's page.
      rows: ["Alpha feature"],
      title: "Alpha feature",
      key: "FEAT-collision",
      // Exact AO ids and selected file stems resolve; a repeated stem, another product's claim,
      // and path or case variants do not.
      claims: [
        "Synthetic shared.md",
        "Synthetic alpha/claim.md",
        "Synthetic alpha/collision.md",
        "Synthetic alpha/claim.md",
        "Synthetic alpha/collision.md",
        "Synthetic untagged.md",
      ],
      unresolved: [
        "a-missing",
        "a-ambiguous",
        "selected",
        "beta-only",
        "claim.md",
        "assertions/shared",
        "Shared",
      ],
    },
    systemTabs: ["Map", "Overview"],
  },
} satisfies Record<string, Fixture>;

const AREAS = [
  { name: "Knowledge", view: "overview", tabs: ["Topics", "Holdings by topic", "Sources by date"] },
  { name: "Decisions", view: "decisions", tabs: ["Tensions & conflicts", "Open questions"] },
  { name: "System", view: "system", tabs: ["Map", "Overview"] },
  {
    name: "Definition & delivery",
    view: "delivery",
    tabs: ["Scope & horizons", "Readiness", "Deliverables", "Briefings"],
  },
  { name: "Curation", view: "review", tabs: ["Inbox", "Check first", "Gaps & drift"] },
] as const;

// The project names its fixture: booking or product.
const fixture = () =>
  test.info().project.name === "product" ? FIXTURES.product : FIXTURES.booking;

const rail = (page: Page) => page.getByRole("complementary", { name: "Notes navigation" });

const panel = (page: Page) => rail(page).locator("iframe.panel-frame[data-shown]").contentFrame();

const h1 = (page: Page, name: string) =>
  content(page).getByRole("heading", { name, exact: true, level: 1 });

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

test("model lists, the System map, and Delivery disclose partial results", async ({ page }) => {
  test.skip(test.info().project.name !== "booking");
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
});

test("Home and Decisions disclose partial scope-call results", async ({ page }) => {
  test.skip(test.info().project.name !== "booking");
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
});

test("model summaries disclose a stale binding generation", async ({ page }) => {
  test.skip(test.info().project.name !== "booking");
  await page.route(
    (url) => url.searchParams.get("path")?.endsWith("/bindings/manifest.json") ?? false,
    (route) => route.fulfill({ json: { content: JSON.stringify({ status: "stale" }) } }),
  );

  for (const url of [HOME, area("decisions"), area("delivery")]) {
    await page.goto(url);
    await expect(content(page).getByText(/^Product model bindings are stale/)).toBeVisible();
  }
});

test("capped artifacts leave unread deliverables unverified", async ({ page }) => {
  test.skip(test.info().project.name !== "booking");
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
});

test("Decisions reads the selected product's log and recognizes its logged claims", async ({
  page,
}) => {
  test.skip(test.info().project.name !== "product");
  await page.goto(area("decisions", { tab: "log", product: "alpha" }));
  const view = content(page);
  const log = view.getByRole("region", { name: "Logged decisions" });

  await expect(log.getByText("alpha decision entry", { exact: true })).toBeVisible();
  await expect(
    log.getByRole("link", { name: "products/alpha/decisions.md" }).first(),
  ).toBeVisible();
  await expect(log.getByText("beta decision entry", { exact: true })).toHaveCount(0);
  await expect(view.getByRole("region", { name: "Decision claims not yet logged" })).toContainText(
    "Every decision claim for this product is in the log.",
  );

  await page.goto(area("decisions", { tab: "log", product: "beta" }));
  await expect(log.getByText("beta decision entry", { exact: true })).toBeVisible();
  await expect(log.getByText("alpha decision entry", { exact: true })).toHaveCount(0);
});

test("product assertion links include untagged shared claims", async ({ page }) => {
  test.skip(test.info().project.name !== "product");
  await page.goto(list("assertion", { product: "alpha" }));
  await expect(
    content(page).getByRole("link", { name: "Synthetic untagged.md", exact: true }),
  ).toBeVisible();
});

test("a conflict keeps both claims when their file stems match", async ({ page, context }) => {
  test.skip(test.info().project.name !== "product");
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
});

test("the first product decision points to its own log", async ({ page, context }) => {
  test.skip(test.info().project.name !== "product");
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  const logPath = "products/alpha/decisions.md";

  await page.route(
    (url) => url.searchParams.get("path") === logPath,
    (route) => route.fulfill({ status: 404, json: { error: "File not found" } }),
  );
  await page.goto(area("decisions", { tab: "log", product: "alpha" }));
  const view = content(page);

  await view.getByRole("button", { name: "Draft log entry" }).click();

  for (const label of ["Draft this entry", "Append this entry"]) {
    const request = view.locator(".ak-request").filter({ hasText: label });

    await request.getByRole("button", { name: "More ways to use this request" }).click();
    await view.getByRole("menuitemradio", { name: "Copy request" }).click();
    await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toContain(logPath);
  }
});

test("an untagged source belongs to its product folder", async ({ page }) => {
  test.skip(test.info().project.name !== "product");
  const view = content(page);

  await page.goto(area("overview", { tab: "sources", product: "alpha" }));
  await expect(view.getByText(/1 with no date/)).toBeVisible();
  await page.goto(area("overview", { tab: "sources", product: "beta" }));
  await expect(view.getByText(/none with no date/)).toBeVisible();
});

test("Briefings uses the selected product's artifacts and deliverable count", async ({ page }) => {
  test.skip(test.info().project.name !== "product");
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
});

test("Home and Curation disclose omitted inbox entries", async ({ page }) => {
  test.skip(test.info().project.name !== "booking");
  await page.route(
    (url) => url.pathname.endsWith("/files/tree") && url.searchParams.get("path") === "_inbox",
    (route) =>
      route.fulfill({
        json: {
          path: "_inbox",
          entries: [{ name: "sample.md", path: "_inbox/sample.md", kind: "note" }],
          truncated: true,
          omitted: 2,
        },
      }),
  );

  for (const url of [HOME, area("review", { tab: "inbox" })]) {
    await page.goto(url);
    await expect(content(page).getByRole("alert")).toContainText(
      "At least 2 entries were omitted.",
    );
  }
});

const isModelRead = (query: string) =>
  query.includes("aOKBModel_flow_single(first: 1000)") && query.includes("parentRef");

const failedReads = [
  {
    name: "Home reports a failed model read",
    url: HOME,
    matches: isModelRead,
  },
  {
    name: "Delivery reports a failed model read",
    url: area("delivery", { tab: "followups" }),
    matches: isModelRead,
  },
  {
    name: "System reports a failed question read",
    url: area("system", { tab: "overview" }),
    matches: (query: string) =>
      query.includes("aOKBModel_question_single(first: 1000) { title content ref"),
  },
];

for (const { name, url, matches } of failedReads) {
  test(name, async ({ page }) => {
    test.skip(test.info().project.name !== "booking");
    await page.route("**/api/v1/graphql", (route) => {
      const { query } = route.request().postDataJSON();

      return matches(query)
        ? route.fulfill({ json: { errors: [{ message: "Synthetic read failure" }] } })
        : route.continue();
    });

    await page.goto(url);
    // The view's query client retries failed reads before showing the error.
    await expect(content(page).getByRole("alert")).toContainText("Synthetic read failure", {
      timeout: 15_000,
    });
  });
}

test("a request button is the kit's chat button, and copies its request", async ({
  page,
  context,
}) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await page.goto(area("review"));
  const f = content(page);
  const section = f.getByRole("region", { name: /^Dangling declared references/ });
  await expect(section.getByRole("button", { name: "Send to Rhizome chat" })).toBeVisible();
  await section.getByRole("button", { name: "More ways to use this request" }).click();
  await expect(f.getByRole("menuitemradio")).toHaveText(["Send to Rhizome chat", "Copy request"]);
  await f.getByRole("menuitemradio", { name: /^Copy request/ }).click();
  await expect(f.getByText("Copied.", { exact: true })).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toMatch(/^\/ao-kb:/);
});

test("narrow frames do not scroll sideways: a narrow window, the chat pane, and the panel", async ({
  page,
}) => {
  const pages = [
    HOME,
    ...AREAS.map((a) => area(a.view)),
    list("assertion"),
    record(fixture().claim.path),
  ];

  await page.setViewportSize({ width: 728, height: 900 });

  for (const url of pages) {
    await page.goto(url);
    await expect(content(page).locator("main").first()).toBeVisible();
    expect(await overflows(page), url).toBe(false);
  }

  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(HOME);
  const show = page.getByRole("button", { name: "Show right pane" });
  await expect(show.or(page.getByRole("tablist", { name: "Right pane" }))).toBeVisible();

  if (await show.isVisible()) await show.click();
  await page
    .getByRole("tablist", { name: "Right pane" })
    .getByRole("tab", { name: "Chat" })
    .click();

  for (const url of pages) {
    await page.goto(url);
    await expect(content(page).locator("main").first()).toBeVisible();
    await expect(page.getByRole("tabpanel", { name: "Chat" })).toBeVisible();
    expect(await overflows(page), url).toBe(false);
    expect(
      await rail(page)
        .locator("iframe.panel-frame[data-shown]")
        .evaluate((frame: HTMLIFrameElement) => {
          const root = frame.contentDocument!.documentElement;

          return root.scrollWidth - root.clientWidth;
        }),
      url,
    ).toBe(0);
  }
});

test.describe("booking only", () => {
  test.skip(() => test.info().project.name !== "booking", "the booking fixture's records");

  test("the host tab, the Info rail, and section crumbs read an assertion's headline", async ({
    page,
  }) => {
    await page.goto(record("assertions/same-day-cancellation-free.md"));
    await expect(h1(page, "Same-day cancellation is free")).toBeVisible();
    const tabs = page.getByRole("tablist", { name: "Open notes" });
    await expect(tabs.getByRole("tab", { selected: true })).toHaveText(
      /^Same-day cancellation is free/,
    );
    await content(page).getByRole("link", { name: "Authored Connections section" }).click();
    const crumbs = page.getByRole("navigation", { name: "Node path" });
    await expect(crumbs.getByRole("button").first()).toHaveText("Same-day cancellation is free");
    await expect(crumbs).not.toContainText("same-day-cancellation-free");
    const info = page.getByRole("tabpanel", { name: "Info" });
    await expect(
      info.getByRole("button", { name: "Same-day cancellation has fee", exact: true }),
    ).toBeVisible();
  });

  test("record titles are ink with a teal hover, and nothing offers to show zero more", async ({
    page,
  }) => {
    await page.goto(area("delivery"));
    const f = content(page);
    const capability = f.getByRole("link", { name: "Appointment booking", exact: true });
    const ink = await f.locator("h1").evaluate((e) => getComputedStyle(e).color);
    await expect(capability).toHaveCSS("color", ink);
    await capability.hover();
    await expect(capability).not.toHaveCSS("color", ink);
    await expect(f.getByRole("button", { name: "Show 0 more" })).toHaveCount(0);
    await expect(f.locator(".rz-fact").filter({ hasText: "capability" })).toHaveText(
      "1 capability",
    );
  });

  test("a long model-record title wraps instead of truncating", async ({ page }) => {
    await page.setViewportSize({ width: 728, height: 900 });
    await page.goto("/notes/aokb-model-requirement-single");
    const title = "The patient shall see the cancellation policy.";
    await content(page).getByRole("link", { name: title, exact: true }).click();
    const heading = h1(page, title);

    await expect(heading).toBeVisible();

    const lines = await heading.evaluate(
      (e) => e.getBoundingClientRect().height / parseFloat(getComputedStyle(e).lineHeight),
    );

    expect(lines).toBeGreaterThan(1.5);
    expect(await heading.evaluate((e) => e.scrollWidth <= e.clientWidth)).toBe(true);
  });

  test("System's map draws untagged screens for the single product", async ({ page }) => {
    await page.goto(area("system", { product: "booking" }));
    const f = content(page);
    const map = f.getByRole("region", { name: /^System map/ });
    await expect(map).toContainText("Nothing in the model for this map and filter yet.");
    await map
      .getByRole("radiogroup", { name: "Map" })
      .getByText("People & screens", { exact: true })
      .click();
    await expect(page).toHaveURL(/map=people/);
    await map.getByRole("link", { name: "Book an appointment", exact: true }).click();
    await expect(h1(page, "Book an appointment")).toBeVisible();
    await expect(f.getByRole("article", { name: "Book an appointment" })).toContainText("SCR-BOOK");
  });

  test("Decisions opens a conflict's brief and the claims on each side", async ({ page }) => {
    await page.goto(area("decisions"));
    const f = content(page);
    await expect(f.getByRole("tab", { name: /^Tensions & conflicts/ })).toHaveText(
      "Tensions & conflicts1",
    );
    await expect(
      f.getByRole("heading", {
        name: "Same-day cancellation has fee vs Same-day cancellation is free",
      }),
    ).toBeVisible();
    await f.getByRole("tab", { name: /^Decision log/ }).click();
    await expect(page).toHaveURL(/tab=log/);
  });
});

test("System includes an untagged gating question under its single product", async ({ page }) => {
  test.skip(test.info().project.name !== "booking");
  await page.goto(area("system", { tab: "overview", product: "booking" }));

  const gates = content(page).getByRole("region", {
    name: /^Questions holding up the most of the model/,
  });

  await expect(gates.getByRole("link", { name: "Check referral before booking?" })).toBeVisible();
});

test("System discloses when it cannot check what settled its questions", async ({ page }) => {
  test.skip(test.info().project.name !== "booking");
  await page.route("**/api/v1/graphql", async (route) => {
    const body = route.request().postDataJSON();

    const readsSettlement =
      body.query.includes("status") &&
      body.query.includes("connectionsSection { workspace { fields { name values } } }");

    const query = readsSettlement
      ? body.query.replace("assertion(first: 5000)", "assertion(first: 1)")
      : body.query;

    await route.continue(query === body.query ? {} : { postData: { ...body, query } });
  });
  await page.goto(area("system", { tab: "overview" }));
  const frame = content(page);

  await expect(frame.getByRole("alert")).toContainText("assertion read 1 record (capped)");
  await expect(frame.getByText("No open question holds up a model record.")).toHaveCount(0);
});

test("only current unanswered questions appear on the Decisions agenda", async ({ page }) => {
  test.skip(test.info().project.name !== "booking");
  await page.goto(area("decisions", { tab: "questions" }));
  const frame = content(page);
  const agenda = frame.getByRole("region", { name: /^Open questions/ });

  await expect(agenda.getByRole("link", { name: "Check referral before booking?" })).toBeVisible();
  await expect(agenda.getByRole("link", { name: "Eligibility rules?" })).toHaveCount(0);

  await frame.getByText(/Settled questions/).click();
  const settled = frame.locator("details[open]").filter({ hasText: "Settled questions" });

  await expect(settled.getByRole("link", { name: "Eligibility rules?" })).toBeVisible();
  await expect(settled.getByText("Withdrawn", { exact: true })).toBeVisible();
});

test("Definition & delivery keeps a feature in its owning product when tags disagree", async ({
  page,
}) => {
  test.skip(test.info().project.name !== "product", "requires the product fixture");
  await page.goto(area("delivery", { product: "alpha" }));
  const view = content(page);
  await expect(view.getByRole("link", { name: "Alpha feature", exact: true })).toBeVisible();

  await view
    .getByRole("radiogroup", { name: "Product" })
    .getByText("Beta", { exact: true })
    .click();
  await expect(page).toHaveURL(/product=beta/);
  await expect(view.getByRole("link", { name: "Alpha feature", exact: true })).toHaveCount(0);
});

test("a product link keeps untagged records in a single-product vault", async ({ page }) => {
  test.skip(test.info().project.name !== "booking", "requires the single-product fixture");
  await page.goto(area("delivery", { product: "booking" }));
  const view = content(page);
  await expect(view.getByRole("link", { name: "Appointment booking", exact: true })).toBeVisible();
  await expect(view.getByRole("link", { name: "Book an appointment", exact: true })).toBeVisible();
});

for (const { name, malformed } of [
  { name: "product registry", malformed: { products: "booking" } },
  { name: "selected product", malformed: { product: "", productRoot: "products/" } },
]) {
  test(`a malformed ${name} does not allow untagged scope records`, async ({ page }) => {
    test.skip(test.info().project.name !== "booking");
    await page.route(
      (url) => url.searchParams.get("path")?.endsWith("/bindings/knowledge-manifest.json") ?? false,
      async (route) => {
        const response = await route.fetch();
        const file = await response.json();
        const manifest = JSON.parse(file.content);

        Object.assign(manifest.context, malformed);
        file.content = JSON.stringify(manifest);
        await route.fulfill({ response, json: file });
      },
    );
    await page.goto(area("delivery", { product: "booking" }));

    const view = content(page);

    await expect(
      view.getByText(/No capabilities or features are modelled for booking yet/),
    ).toBeVisible();
    await expect(view.getByRole("link", { name: "Book an appointment", exact: true })).toHaveCount(
      0,
    );
  });
}

test("single-product links keep untagged scope calls and scope records", async ({ page }) => {
  test.skip(test.info().project.name !== "booking");
  await page.goto(area("decisions", { product: "booking", tab: "scope" }));
  const view = content(page);
  const calls = view.getByRole("region", { name: /^Scope calls/ });

  await expect(calls).toContainText("Keep booking as it is?");
  await page.goto(area("delivery", { product: "booking" }));
  await expect(view.getByRole("region", { name: /^Open scope calls/ })).toContainText(
    "Keep booking as it is?",
  );
  await expect(
    view
      .getByRole("region", { name: /^Other scope records/ })
      .getByRole("link", { name: "Keep the plan?" }),
  ).toBeVisible();
});

test("the System scope count links to records including releases", async ({ page }) => {
  test.skip(test.info().project.name !== "product", "requires the product fixture");
  await page.goto(area("system", { product: "alpha" }));
  await content(page).getByRole("link", { name: "scope records in Definition & delivery" }).click();
  await expect(page).toHaveURL(/product=alpha/);
  const view = content(page);
  const openCalls = view.getByRole("region", { name: "Open scope calls" });
  const other = view.getByRole("region", { name: "Other scope records" });
  await expect(openCalls.getByRole("link", { name: "Open Alpha question" })).toBeVisible();
  await expect(other.getByRole("link", { name: "Decided Alpha question" })).toBeVisible();
  await expect(other.getByRole("link", { name: "Open Alpha question" })).toHaveCount(0);
  const release = other.getByRole("link", { name: "Alpha release", exact: true });
  await expect(release).toBeVisible();
  await release.click();
  await expect(h1(page, "Alpha release")).toBeVisible();
});
