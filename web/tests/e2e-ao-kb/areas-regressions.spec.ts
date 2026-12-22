import { expect, test } from "@playwright/test";

import { HOME, area, content, list, overflows, record } from "./kb";

import { AREAS, fixture, h1, rail } from "./area-fixtures";

test(
  "Home and Curation disclose omitted inbox entries",
  { tag: "@booking-fixture" },
  async ({ page }) => {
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
  },
);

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
  test(name, { tag: "@booking-fixture" }, async ({ page }) => {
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

// Every Knowledge Base page plus a record page, checked at each width. Each width is its own
// test so the two passes do not share one test timeout.
const narrowPages = () => {
  const recordPage = record(fixture().claim.path);

  return {
    recordPage,
    pages: [HOME, ...AREAS.map((a) => area(a.view)), list("assertion"), recordPage],
  };
};

test("narrow frames do not scroll sideways in a narrow window", async ({ page }) => {
  const { pages } = narrowPages();

  await page.setViewportSize({ width: 728, height: 900 });

  for (const url of pages) {
    await page.goto(url);
    await expect(content(page).locator("main").first()).toBeVisible();
    expect(await overflows(page), url).toBe(false);
  }
});

test("narrow frames do not scroll sideways beside the chat pane, or in the panel", async ({
  page,
}) => {
  const { pages, recordPage } = narrowPages();

  await page.setViewportSize({ width: 1280, height: 900 });

  const openChat = async () => {
    const show = page.getByRole("button", { name: "Show right pane" });
    await expect(show.or(page.getByRole("tablist", { name: "Right pane" }))).toBeVisible();

    if (await show.isVisible()) await show.click();
    await page
      .getByRole("tablist", { name: "Right pane" })
      .getByRole("tab", { name: "Chat" })
      .click();
  };

  await page.goto(HOME);
  await openChat();

  for (const url of pages) {
    await page.goto(url);
    await expect(content(page).locator("main").first()).toBeVisible();

    // A note's view page starts with the pane closed and remembers that choice apart.
    if (url === recordPage) await openChat();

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

test.describe("booking only", { tag: "@booking-fixture" }, () => {
  test("the host tab and the page of a section read an assertion's headline", async ({ page }) => {
    await page.goto(record("assertions/same-day-cancellation-free.md"));
    await expect(h1(page, "Same-day cancellation is free")).toBeVisible();
    const tabs = page.getByRole("tablist", { name: "Open notes" });
    await expect(tabs.getByRole("tab", { selected: true })).toHaveText(
      /^Same-day cancellation is free/,
    );
    await content(page).getByRole("link", { name: "Authored Connections section" }).click();
    // The section opens as a record of its note, under the note's own title.
    const shown = page.locator(".record-page:visible");
    await expect(
      shown.getByRole("button", { name: "Same-day cancellation is free", exact: true }),
    ).toBeVisible();
    await expect(
      shown.getByRole("link", { name: "Same-day cancellation has fee", exact: true }).first(),
    ).toBeVisible();
    await expect(shown).not.toContainText("same-day-cancellation-free");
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
    await page.setViewportSize({ width: 420, height: 900 });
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

  test("Select for chat picks tension cards on Decisions from the top bar", async ({ page }) => {
    await page.goto(area("decisions"));
    const f = content(page);

    const tension = f
      .getByRole("navigation", { name: "Tensions and conflicts" })
      .getByRole("button")
      .first();

    await expect(tension).toBeVisible();

    // The toggle lives in the top bar, so it never covers the view.
    const toggle = page
      .locator(".app-shell__nav")
      .getByRole("button", { name: "Select for chat", exact: true });

    const iframe = page.locator("iframe.experience-frame[data-shown]");
    const iframeBox = await iframe.boundingBox();
    const toggleBox = await toggle.boundingBox();

    expect(toggleBox && iframeBox ? toggleBox.y + toggleBox.height : Infinity).toBeLessThanOrEqual(
      iframeBox?.y ?? 0,
    );

    await toggle.click();
    await tension.hover();
    await expect(page.locator(".cite-outline")).toBeVisible();
    await tension.click();
    const tray = page.getByRole("region", { name: "Select for chat" });
    await expect(tray).toContainText("1 selected");
    await tray.getByRole("button", { name: "Attach" }).click();
    await expect(tray).toBeHidden();
  });
});

test(
  "System includes an untagged gating question under its single product",
  { tag: "@booking-fixture" },
  async ({ page }) => {
    await page.goto(area("system", { tab: "overview", product: "booking" }));

    const gates = content(page).getByRole("region", {
      name: /^Questions holding up the most of the model/,
    });

    await expect(gates.getByRole("link", { name: "Check referral before booking?" })).toBeVisible();
  },
);

test(
  "System discloses when it cannot check what settled its questions",
  { tag: "@booking-fixture" },
  async ({ page }) => {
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
  },
);

test(
  "only current unanswered questions appear on the Decisions agenda",
  { tag: "@booking-fixture" },
  async ({ page }) => {
    await page.goto(area("decisions", { tab: "questions" }));
    const frame = content(page);
    const agenda = frame.getByRole("region", { name: /^Open questions/ });

    await expect(
      agenda.getByRole("link", { name: "Check referral before booking?" }),
    ).toBeVisible();
    await expect(agenda.getByRole("link", { name: "Eligibility rules?" })).toHaveCount(0);

    await frame.getByText(/Settled questions/).click();
    const settled = frame.locator("details[open]").filter({ hasText: "Settled questions" });

    await expect(settled.getByRole("link", { name: "Eligibility rules?" })).toBeVisible();
    await expect(settled.getByText("Withdrawn", { exact: true })).toBeVisible();
  },
);

test(
  "Definition & delivery keeps a feature in its owning product when tags disagree",
  { tag: "@product-fixture" },
  async ({ page }) => {
    await page.goto(area("delivery", { product: "alpha" }));
    const view = content(page);
    await expect(view.getByRole("link", { name: "Alpha feature", exact: true })).toBeVisible();

    await view
      .getByRole("radiogroup", { name: "Product" })
      .getByText("Beta", { exact: true })
      .click();
    await expect(page).toHaveURL(/product=beta/);
    await expect(view.getByRole("link", { name: "Alpha feature", exact: true })).toHaveCount(0);
  },
);

test(
  "a product link keeps untagged records in a single-product vault",
  { tag: "@booking-fixture" },
  async ({ page }) => {
    await page.goto(area("delivery", { product: "booking" }));
    const view = content(page);
    await expect(
      view.getByRole("link", { name: "Appointment booking", exact: true }),
    ).toBeVisible();
    await expect(
      view.getByRole("link", { name: "Book an appointment", exact: true }),
    ).toBeVisible();
  },
);

for (const { name, malformed } of [
  { name: "product registry", malformed: { products: "booking" } },
  { name: "selected product", malformed: { product: "", productRoot: "products/" } },
]) {
  test(
    `a malformed ${name} does not allow untagged scope records`,
    { tag: "@booking-fixture" },
    async ({ page }) => {
      await page.route(
        (url) =>
          url.searchParams.get("path")?.endsWith("/bindings/knowledge-manifest.json") ?? false,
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
      await expect(
        view.getByRole("link", { name: "Book an appointment", exact: true }),
      ).toHaveCount(0);
    },
  );
}

test(
  "single-product links keep untagged scope calls and scope records",
  { tag: "@booking-fixture" },
  async ({ page }) => {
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
  },
);

test(
  "the System scope count links to records including releases",
  { tag: "@product-fixture" },
  async ({ page }) => {
    await page.goto(area("system", { product: "alpha" }));
    await content(page)
      .getByRole("link", { name: "scope records in Definition & delivery" })
      .click();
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
  },
);
