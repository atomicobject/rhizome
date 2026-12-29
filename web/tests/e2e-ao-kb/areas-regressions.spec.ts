import { expect, test } from "@playwright/test";

import { HOME, area, content, copyRequest, leaf, list, overflows, record, row, tab } from "./kb";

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
      await expect(content(page).getByText(/At least 2 entries were omitted\./)).toBeVisible();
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
    await expect(
      content(page)
        .getByText(/Synthetic read failure/)
        .first(),
    ).toBeVisible({
      timeout: 15_000,
    });
    await expect(content(page).getByRole("button", { name: "Retry" }).first()).toBeVisible();
  });
}

test("a request button is the kit's chat button, and copies its request", async ({
  page,
  context,
}) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await page.goto(area("review", { tab: "drift" }));
  const f = content(page);
  const band = f.getByRole("row", { name: /^Older than what they cite/ });
  await expect(band.getByRole("button", { name: "Write all back" })).toBeVisible();
  await band.getByRole("button", { name: "More ways to use this request" }).click();
  await expect(f.getByRole("menuitemradio")).toHaveText(["Draft in Rhizome chat", "Copy request"]);
  await page.keyboard.press("Escape");
  expect(await copyRequest(page, band)).toMatch(/^\/ao-kb:/);
});

const STALE_BOOKING_ARTIFACTS = [
  "artifacts/booking-prd.md",
  "artifacts/booking-service-outline.md",
  "artifacts/reception-runbook.md",
];

const STALE_BOOKING_MODELS = [
  "artifacts/_assets/_model/capabilities.yaml",
  "artifacts/_assets/_model/components.yaml",
  "artifacts/_assets/_model/features.yaml",
  "artifacts/_assets/_model/requirements.yaml",
  "artifacts/_assets/_model/screens.yaml",
];

test(
  "drift group actions stay gated until model reads finish while independent actions stay usable",
  { tag: "@booking-fixture" },
  async ({ page, context }) => {
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    let releaseModel!: () => void;

    const modelHeld = new Promise<void>((resolve) => {
      releaseModel = resolve;
    });

    let modelRequested!: () => void;

    const sawModelRequest = new Promise<void>((resolve) => {
      modelRequested = resolve;
    });

    await page.route("**/api/v1/graphql", async (route) => {
      const { query } = route.request().postDataJSON();

      if (query.includes("aOKBModelFile(")) {
        modelRequested();
        await modelHeld;
      }

      await route.continue();
    });

    await page.goto(area("review", { tab: "drift" }));
    const f = content(page);
    const updatedBand = f.getByRole("row", { name: /^Older than what they cite/ });
    const writeAll = updatedBand.getByRole("button", { name: "Write all back" });

    const writeAllMenu = updatedBand.getByRole("button", {
      name: "More ways to use this request",
    });

    await sawModelRequest;
    // Knowledge artifacts render first while the product model is still loading.
    const danglingBand = f.getByRole("row", { name: /^Links that lead nowhere/ });
    const fixAll = danglingBand.getByRole("button", { name: "Fix them all" });
    await expect(row(page, "Booking product brief")).toBeVisible();
    await expect(f.getByText(/Still comparing the product model\./)).toBeVisible();
    await expect(writeAll).toBeDisabled();
    await expect(writeAllMenu).toBeDisabled();
    await expect(fixAll).toBeDisabled();

    // Independent actions stay usable while the model read is pending:
    // 1) A single artifact's own Write back action in its leaf.
    await row(page, "Booking product brief").click();
    const leafWriteBack = leaf(page).getByRole("button", { name: "Write back" });
    await expect(leafWriteBack).toBeEnabled();
    const singleCopied = await copyRequest(page, leaf(page));
    expect(singleCopied).toContain("artifacts/booking-prd.md");
    expect(singleCopied).not.toContain("artifacts/_assets/_model/features.yaml");

    // 2) An independent knowledge-only group action in Gaps & drift.
    const independentBand = f.getByRole("row", { name: /^Sources with no recorded date/ });
    await expect(independentBand.getByRole("button", { name: /^Fix all / })).toBeEnabled();
    expect(await copyRequest(page, independentBand)).toContain("sourceDate");

    // Once the delayed model read resolves, all stale model YAMLs appear and group actions enable.
    releaseModel();
    await expect(row(page, "features.yaml")).toBeVisible();
    await expect(writeAll).toBeEnabled();
    await expect(writeAllMenu).toBeEnabled();
    await expect(fixAll).toBeEnabled();

    // First click copies the complete set (artifacts + model YAMLs) and keeps Copied.
    const copied = await copyRequest(page, updatedBand);

    for (const path of [...STALE_BOOKING_ARTIFACTS, ...STALE_BOOKING_MODELS]) {
      expect(copied).toContain(path);
    }

    expect(copied).not.toContain("artifacts/_assets/_model/flows.yaml");
    await expect(updatedBand.getByText("Copied.", { exact: true })).toBeVisible();

    const danglingCopied = await copyRequest(page, danglingBand);
    expect(danglingCopied).toContain("a-missing");

    // Dispatching to Rhizome chat on the group button sends the same complete request.
    await updatedBand.getByRole("button", { name: "More ways to use this request" }).click();
    await f.getByRole("menuitemradio", { name: "Draft in Rhizome chat" }).click();
    const chatPanel = page.getByRole("tabpanel", { name: "Chat" });
    await expect(chatPanel).toBeVisible();
    const composer = chatPanel.getByRole("textbox").first();

    for (const path of [...STALE_BOOKING_ARTIFACTS, ...STALE_BOOKING_MODELS]) {
      await expect(composer).toContainText(path);
    }

    await expect(composer).not.toContainText("artifacts/_assets/_model/flows.yaml");
  },
);

test(
  "drift model and bindings errors stay honest, keep group actions gated, and recover on retry",
  { tag: "@booking-fixture" },
  async ({ page, context }) => {
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);

    for (const scenario of [
      {
        label: "model index",
        matches: (q: string) => q.includes("aOKBModelFile("),
        message: "Synthetic model drift failure",
      },
      {
        label: "model bindings",
        matches: (q: string) => q.includes('__type(name: "AOKBModelRecord")'),
        message: "Synthetic bindings drift failure",
      },
    ]) {
      let fail = true;
      await page.unroute("**/api/v1/graphql");
      await page.route("**/api/v1/graphql", (route) => {
        const { query } = route.request().postDataJSON();

        return fail && scenario.matches(query)
          ? route.fulfill({ json: { errors: [{ message: scenario.message }] } })
          : route.continue();
      });

      await page.goto(area("review", { tab: "drift" }));
      const f = content(page);
      const updatedBand = f.getByRole("row", { name: /^Older than what they cite/ });

      await expect(
        f.getByText(new RegExp(`The product model could not be compared: ${scenario.message}`)),
      ).toBeVisible({ timeout: 15_000 });
      await expect(f.getByText(/Still comparing the product model\./)).toHaveCount(0);
      await expect(updatedBand.getByRole("button", { name: "Write all back" })).toBeDisabled();
      await expect(
        updatedBand.getByRole("button", { name: "More ways to use this request" }),
      ).toBeDisabled();

      // Independent artifact action remains usable even when the model read failed.
      await row(page, "Booking product brief").click();
      await expect(leaf(page).getByRole("button", { name: "Write back" })).toBeEnabled();

      // Retrying after the failure clears loads the model files and unlocks the full request.
      fail = false;
      await f.getByRole("button", { name: "Retry" }).click();
      await expect(row(page, "features.yaml")).toBeVisible();
      await expect(updatedBand.getByRole("button", { name: "Write all back" })).toBeEnabled();
      const copied = await copyRequest(page, updatedBand);

      for (const path of [...STALE_BOOKING_ARTIFACTS, ...STALE_BOOKING_MODELS]) {
        expect(copied, scenario.label).toContain(path);
      }
    }
  },
);

test(
  "drift group actions stay gated while bindings load and enable when no model exists",
  { tag: "@booking-fixture" },
  async ({ page, context }) => {
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    let releaseBindings!: () => void;

    const bindingsHeld = new Promise<void>((resolve) => {
      releaseBindings = resolve;
    });

    let bindingsRequested!: () => void;

    const sawBindingsRequest = new Promise<void>((resolve) => {
      bindingsRequested = resolve;
    });

    await page.route("**/api/v1/graphql", async (route) => {
      const { query } = route.request().postDataJSON();

      if (query.includes('__type(name: "AOKBModelRecord")')) {
        bindingsRequested();
        await bindingsHeld;

        return route.fulfill({ json: { data: { __type: null } } });
      }

      return route.continue();
    });

    await page.goto(area("review", { tab: "drift" }));
    const f = content(page);
    const updatedBand = f.getByRole("row", { name: /^Older than what they cite/ });
    const writeAll = updatedBand.getByRole("button", { name: "Write all back" });

    await sawBindingsRequest;
    await expect(row(page, "Booking product brief")).toBeVisible();
    await expect(f.getByText(/Still comparing the product model\./)).toBeVisible();
    await expect(writeAll).toBeDisabled();

    releaseBindings();
    await expect(writeAll).toBeEnabled();
    await expect(
      f.getByText("The product model's bindings are not ready, so its files are not compared."),
    ).toBeVisible();
    const copied = await copyRequest(page, updatedBand);

    for (const path of STALE_BOOKING_ARTIFACTS) {
      expect(copied).toContain(path);
    }

    expect(copied).not.toContain("features.yaml");
  },
);

test(
  "a failed model refetch keeps loaded model rows and leaf actions while gating group actions",
  { tag: "@booking-fixture" },
  async ({ page }) => {
    let fail = false;

    await page.route("**/api/v1/graphql", (route) => {
      const { query } = route.request().postDataJSON();

      return fail && query.includes("aOKBModelFile(")
        ? route.fulfill({ json: { errors: [{ message: "Synthetic model refetch failure" }] } })
        : route.continue();
    });

    await page.goto(area("review", { tab: "drift" }));
    const f = content(page);
    const updatedBand = f.getByRole("row", { name: /^Older than what they cite/ });
    const writeAll = updatedBand.getByRole("button", { name: "Write all back" });

    await expect(row(page, "features.yaml")).toBeVisible();
    await expect(writeAll).toBeEnabled();
    await row(page, "features.yaml").click();
    await expect(leaf(page).getByRole("heading", { name: "features.yaml" })).toBeVisible();

    fail = true;
    await page.evaluate(() => {
      const frame = document.querySelector<HTMLIFrameElement>(
        "iframe.experience-frame[data-shown]",
      );

      frame?.contentWindow?.postMessage(
        { type: "rhizome:event", event: "stream.reconnected" },
        window.location.origin,
      );
    });

    await expect(
      f.getByText(/The product model could not be compared: Synthetic model refetch failure/),
    ).toBeVisible({ timeout: 15_000 });
    await expect(writeAll).toBeDisabled();
    await expect(row(page, "features.yaml")).toBeVisible();
    await expect(leaf(page).getByRole("button", { name: "Write back" })).toBeEnabled();

    fail = false;
    await f.getByRole("button", { name: "Retry" }).click();
    await expect(writeAll).toBeEnabled();
  },
);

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
    await row(page, "Everything recorded").click();
    await leaf(page).getByRole("link", { name: "As its author wrote them" }).click();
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

  test("record titles stay ink, the row under the pointer shows, and nothing offers to show zero more", async ({
    page,
  }) => {
    await page.goto(area("delivery"));
    const f = content(page);
    const feature = row(page, "Cancel an appointment").getByRole("link");

    const ink = await f
      .getByRole("heading", { name: /^No horizon/ })
      .evaluate((e) => getComputedStyle(e).color);

    // The capability's row is the one open beside the list, so another row takes the pointer.
    const line = row(page, "Cancel an appointment");
    const rest = await line.evaluate((e) => getComputedStyle(e).backgroundColor);
    await expect(feature).toHaveCSS("color", ink);
    await feature.hover();
    await expect(feature).toHaveCSS("color", ink);
    await expect(line).not.toHaveCSS("background-color", rest);
    await expect(f.getByRole("button", { name: /^Show 0/ })).toHaveCount(0);
    await expect(f.getByText("The one capability is not in scope now.")).toBeVisible();
  });

  test("a long model-record title wraps instead of truncating", async ({ page }) => {
    await page.setViewportSize({ width: 420, height: 900 });
    await page.goto("/notes/aokb-model-requirement-single");
    const title = "The patient shall see the cancellation policy.";
    await content(page).getByRole("link", { name: title, exact: true }).click();
    await leaf(page).getByRole("link", { name: "Open", exact: true }).click();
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
    const choice = f.getByRole("radiogroup", { name: "Map" });
    // With nothing to draw as systems or events, the page opens on the map that has records.
    await expect(choice.getByRole("radio", { name: "People" })).toBeChecked();
    await choice.getByText("Systems", { exact: true }).click();
    await expect(page).toHaveURL(/map=architecture/);
    await expect(f.getByText("Nothing in the model for this map and filter yet.")).toBeVisible();
    await choice.getByText("People", { exact: true }).click();
    await expect(page).toHaveURL(/map=people/);
    await f.getByRole("figure").getByRole("link", { name: "Book an appointment" }).click();
    await expect(leaf(page)).toContainText("SCR-BOOK");
    await leaf(page).getByRole("link", { name: "Open", exact: true }).click();
    await expect(h1(page, "Book an appointment")).toBeVisible();
  });

  test("Decisions opens a conflict's brief and the claims on each side", async ({ page }) => {
    await page.goto(area("decisions"));
    const f = content(page);
    await expect(tab(page, /^Tensions & conflicts/)).toHaveText("Tensions & conflicts 1");
    await expect(
      f.getByRole("heading", {
        name: "Same-day cancellation has fee vs Same-day cancellation is free",
      }),
    ).toBeVisible();
    await expect(
      leaf(page).getByRole("region", { name: "The two sides" }).getByRole("link"),
    ).toHaveText(["Same-day cancellation has fee", "Same-day cancellation is free"]);
    await tab(page, /^Decision log/).click();
    await expect(page).toHaveURL(/tab=log/);
  });

  test("Select for chat picks tension cards on Decisions from the top bar", async ({ page }) => {
    await page.goto(area("decisions"));
    const tension = row(page, "Same-day cancellation has fee").first();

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

    await expect(
      content(page).getByRole("heading", { name: "Questions holding up the model 1" }),
    ).toBeVisible();
    await expect(row(page, "Check the referral")).toBeVisible();
    await expect(
      leaf(page).getByRole("link", { name: "Check referral before booking?" }),
    ).toBeVisible();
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

    await expect(frame.getByText(/assertion read 1 record \(capped\)/)).toBeVisible();
    await expect(frame.getByText(/no open question holds up/i)).toHaveCount(0);

    // With no record left to list, the page still does not say the model waits on nothing.
    await page.goto(area("system", { tab: "overview", horizon: "none-set" }));
    await expect(frame.getByText("Nothing found in what was read")).toBeVisible();
    await expect(frame.getByText("Nothing holds the model up")).toHaveCount(0);
  },
);

test(
  "only current unanswered questions appear on the Decisions agenda",
  { tag: "@booking-fixture" },
  async ({ page }) => {
    await page.goto(area("decisions", { tab: "questions" }));
    const frame = content(page);

    await expect(row(page, "Check referral before booking?")).toBeVisible();
    await expect(row(page, "Eligibility rules?")).toHaveCount(0);

    await frame.getByRole("button", { name: /^Settled/ }).click();
    await expect(row(page, "Eligibility rules?")).toContainText("Superseded");
  },
);

test(
  "Definition & delivery keeps a feature in its owning product when tags disagree",
  { tag: "@product-fixture" },
  async ({ page }) => {
    await page.goto(area("delivery", { product: "alpha" }));
    const view = content(page);
    await expect(view.getByRole("link", { name: "Alpha feature", exact: true })).toBeVisible();

    await view.getByRole("button", { name: "Remove the product filter" }).click();
    await view.getByRole("combobox", { name: "Product" }).selectOption("Beta");
    await expect(page).toHaveURL(/product=beta/);
    await expect(view.getByRole("link", { name: "Alpha feature", exact: true })).toHaveCount(0);
  },
);

test(
  "a product link keeps untagged records in a single-product vault",
  { tag: "@booking-fixture" },
  async ({ page }) => {
    await page.goto(area("delivery", { product: "booking" }));
    await expect(row(page, /^Capability/)).toBeVisible();
    await expect(row(page, "Book an appointment")).toBeVisible();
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
      await page.goto(area("delivery", { product: "booking", tab: "scope" }));

      const view = content(page);

      await expect(view.getByText("No capability is modelled yet.")).toBeVisible();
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

    await expect(row(page, "Keep booking as it is?")).toBeVisible();
    await page.goto(area("delivery", { product: "booking" }));
    // One call is open and one is decided, so each has its own band.
    await expect(view.getByRole("heading", { name: "Open scope calls 1" })).toBeVisible();
    await expect(row(page, /^Open.*Keep booking as it is\?/)).toBeVisible();
    await expect(row(page, /^Scope question.*Keep the plan\?/)).toBeVisible();
  },
);

test(
  "the System scope count links to records including releases",
  { tag: "@product-fixture" },
  async ({ page }) => {
    await page.goto(area("system", { product: "alpha" }));
    await content(page)
      .getByRole("link", { name: /scope records in Definition & delivery$/ })
      .click();
    await expect(page).toHaveURL(/product=alpha/);
    const view = content(page);
    await expect(view.getByRole("heading", { name: "Open scope calls 1" })).toBeVisible();
    await expect(row(page, "Open Alpha question")).toHaveCount(1);
    await expect(row(page, /^Scope question.*Decided Alpha question/)).toBeVisible();
    await row(page, "Alpha release").click();
    await leaf(page).getByRole("link", { name: "Open", exact: true }).click();
    await expect(h1(page, "Alpha release")).toBeVisible();
  },
);
