import { expect, test, type FrameLocator, type Page } from "@playwright/test";

import { area, consoleErrors, list } from "./kb";

// SPEC-0133 R7 / Batch 4: knowledge browsing reaches product-model records through their
// evidence, and each YAML row keeps its own identity in the list, the record, and Trace.

// The content's frame, not the sidebar panel's.
const frame = (page: Page) => page.frameLocator("iframe:not(.panel-frame)");

// The Knowledge experience's one frame, on screen (SPEC-0136 R2).
const traceFrame = (page: Page) => page.frameLocator("iframe.experience-frame[data-shown]");

const FEATURES = "artifacts/_assets/_model/features.yaml";

async function heading(f: FrameLocator, name: string) {
  await expect(f.getByRole("heading", { name, exact: true, level: 1 })).toBeVisible();
}

/** Browse Assertions to the claim, read its recorded passage, and open the feature resting on it. */
async function featureFromClaim(page: Page) {
  await page.goto(list("assertion", { find: "Patients book" }));
  const f = frame(page);
  await f.getByRole("link", { name: "Patients book their own slots", exact: true }).click();
  await heading(f, "Patients book their own slots");
  await expect(f.getByText("Recorded passage · L12-L18", { exact: true })).toBeVisible();
  const citers = f.getByRole("region", { name: "Cited by", exact: true });
  const feature = citers.getByRole("listitem").filter({ hasText: "Feature · FEAT-book" });
  await expect(feature).toContainText("knowledge updated since file synced (Oct 20, 2026)");
  await feature.getByRole("link", { name: "Book an appointment", exact: true }).click();
  await heading(f, "Book an appointment");

  return f;
}

/** The model record page's header: its kind, key, and file. */
const recordHead = (f: FrameLocator, title: string) =>
  f.getByRole("article", { name: title }).filter({ visible: true });

test("an assertion's exact evidence leads to the model record resting on it, and back", async ({
  page,
}) => {
  const f = await featureFromClaim(page);
  await expect(page).toHaveURL(/note=artifacts%2F_assets%2F_model%2Ffeatures.yaml/);
  expect(decodeURIComponent(new URL(page.url()).hash)).toMatch(/^#record:v1:[0-9a-f]+$/);
  await expect(recordHead(f, "Book an appointment")).toContainText("Feature");
  await expect(recordHead(f, "Book an appointment")).toContainText("FEAT-book in features.yaml");
  const connections = f.getByRole("region", { name: "Connections", exact: true });
  // The listed row, not the diagram above it, which shows once the frame is wide enough.
  await expect(
    connections
      .getByRole("listitem")
      .getByRole("link", { name: "Appointment booking", exact: true }),
  ).toBeVisible();
  // Each listed occurrence of its evidence stays a row, and an ID nothing resolves says so.
  const known = f.getByRole("region", { name: "What we know", exact: true });
  await expect(
    known.getByRole("link", { name: "Patients book their own slots", exact: true }),
  ).toHaveCount(2);
  await expect(known.getByText("No claim with this ID", { exact: true })).toBeVisible();
  await expect(known).toContainText("a-missing");
  await page.goBack();
  await heading(frame(page), "Patients book their own slots");
  await page.goForward();
  await heading(frame(page), "Book an appointment");
});

test("two rows of one YAML file open from their kind's list as distinct records with their own locators", async ({
  page,
}) => {
  await page.goto("/notes/aokb-model-feature-single");
  const f = frame(page);
  const rows = f.getByRole("listitem");
  await expect(rows).toHaveCount(2);
  await expect(rows.filter({ hasText: "FEAT-book" })).toContainText("3 claims");
  await f.getByRole("link", { name: "Cancel an appointment", exact: true }).click();
  await heading(f, "Cancel an appointment");
  // The frame keeps the list's page mounted, hidden.
  await expect(recordHead(f, "Cancel an appointment")).toContainText("FEAT-cancel");
  await expect(
    f.locator(".ak-r-meta").filter({ visible: true }).filter({ hasText: "Authored in" }),
  ).toContainText("features.yaml › /features/1");
  const cancel = page.url();
  expect(decodeURIComponent(new URL(cancel).hash)).toMatch(/^#record:v1:[0-9a-f]+$/);
  await page.goBack();
  await frame(page).getByRole("link", { name: "Book an appointment", exact: true }).click();
  await heading(frame(page), "Book an appointment");
  await expect(
    frame(page).locator(".ak-r-meta").filter({ visible: true }).filter({ hasText: "Authored in" }),
  ).toContainText("features.yaml › /features/0");
  expect(page.url()).not.toBe(cancel);
  await page.goBack();
  await page.goForward();
  await heading(frame(page), "Book an appointment");
});

test("a direct link and a Trace link restore the record and its Trace with Back and Forward", async ({
  page,
  context,
}) => {
  await featureFromClaim(page);
  const direct = page.url();
  let traceLink = "";
  const fresh = await context.newPage();

  try {
    await fresh.goto(direct);
    const f = frame(fresh);
    await heading(f, "Book an appointment");
    await expect(recordHead(f, "Book an appointment")).toContainText("FEAT-book");
    await f.getByRole("link", { name: "Open in Trace", exact: true }).click();
    await expect(fresh).toHaveURL(/view=ao-kb.trace/);
    await expect(fresh).toHaveURL(
      new RegExp(`focus=${encodeURIComponent(`${FEATURES}#record:v1:`)}`),
    );
    const trace = traceFrame(fresh);
    const focus = trace.locator(".ao-trace-focus");
    await expect(focus).toContainText("Feature");
    await expect(focus).toContainText("FEAT-book");
    // The graph names the same native identity the record and the list use.
    const key = await focus.getAttribute("data-trace-card");
    expect(key).toMatch(new RegExp(`^${FEATURES}#record:v1:[0-9a-f]+$`));
    expect(decodeURIComponent(new URL(direct).hash.slice(1))).toBe(key?.split("#")[1]);
    // Upstream: the claim it rests on; downstream: the use case it declares.
    await expect(
      trace
        .locator('[data-column="u1"]')
        .getByText("Patients book their own slots", { exact: true }),
    ).toBeVisible();
    await expect(trace.locator('[data-column="d1"]')).toContainText("Use case");
    await expect(trace.locator('[data-column="d1"]')).toContainText("Served by the focus");
    const downstream = trace.getByRole("radiogroup", { name: "Downstream" });
    await downstream.locator('input[value="2"]').focus();
    await downstream.locator('input[value="2"]').press("ArrowRight");
    await expect(fresh).toHaveURL(/down=3/);
    traceLink = fresh.url();
    await fresh.goBack();
    await expect(fresh).not.toHaveURL(/down=3/);
    await expect(
      traceFrame(fresh).getByRole("radiogroup", { name: "Downstream" }).locator('input[value="2"]'),
    ).toBeChecked();
    await fresh.goForward();
    await expect(
      traceFrame(fresh).getByRole("radiogroup", { name: "Downstream" }).locator('input[value="3"]'),
    ).toBeChecked();
    await fresh.goBack();
    await fresh.goBack();
    await heading(frame(fresh), "Book an appointment");
  } finally {
    await fresh.close();
  }

  const linked = await context.newPage();

  try {
    await linked.goto(traceLink);
    await expect(traceFrame(linked).locator(".ao-trace-focus")).toContainText("FEAT-book");
    await expect(
      traceFrame(linked)
        .getByRole("radiogroup", { name: "Downstream" })
        .locator('input[value="3"]'),
    ).toBeChecked();
  } finally {
    await linked.close();
  }
});

test("Attention groups model sync by file and opens each affected row as its own record", async ({
  page,
}) => {
  await page.goto(area("attention"));
  const f = frame(page);

  const file = f
    .locator(".ak-observation")
    .filter({ has: f.getByText("features.yaml", { exact: true }) })
    .first();

  await expect(file).toContainText("Model file");
  await expect(file).toContainText("synced Oct 20, 2026 · 1 row cites claims updated later");
  await expect(file).toContainText("FEAT-book cites Patients book their own slots");
  await expect(f.getByText("flows.yaml", { exact: true })).toHaveCount(0);
  await expect(f.getByText("Unresolved declared evidence", { exact: true })).toBeVisible();
  await file.getByRole("link", { name: "Book an appointment", exact: true }).click();
  await heading(f, "Book an appointment");
  await expect(recordHead(f, "Book an appointment")).toContainText("FEAT-book");
});

test("a component's code paths open only at their exact path", async ({ page }) => {
  await featureFromClaim(page);
  const f = frame(page);
  await page.goBack();
  const citers = f.getByRole("region", { name: "Cited by", exact: true });
  await citers
    .getByRole("listitem")
    .filter({ hasText: "Component · booking-form" })
    .getByRole("link", { name: "Booking form", exact: true })
    .click();
  await heading(f, "Booking form");
  // Both screens name the component in their regions.
  const connections = f.getByRole("region", { name: "Connections", exact: true });
  await expect(connections.getByRole("heading", { name: "Named by" })).toBeVisible();
  await expect(connections).toContainText("made of · Screen");
  await expect(connections.getByRole("listitem")).toHaveCount(2);
  const code = f.getByRole("region", { name: "Referenced code paths", exact: true });
  await expect(code.getByRole("link", { name: "src/booking.go", exact: true })).toHaveAttribute(
    "href",
    /file=src%2Fbooking.go/,
  );
  await expect(code.getByRole("link")).toHaveCount(1);
  await expect(code.getByText("src/not-implemented.go", { exact: true })).toBeVisible();
  await expect(code.getByText("Not available in this repository", { exact: true })).toBeVisible();
});

test("a keyed model record opens through direct node(ref:) instead of scanning its typed root", async ({
  page,
}) => {
  const errors = consoleErrors(page);
  const queries: string[] = [];
  page.on("request", (request) => {
    if (request.method() !== "POST" || !request.url().includes("/api/v1/graphql")) return;
    const body: { query?: string } | null = request.postDataJSON();

    if (body?.query) queries.push(body.query);
  });

  const f = await featureFromClaim(page);
  await expect(recordHead(f, "Book an appointment")).toContainText("FEAT-book in features.yaml");

  const modelRecordQueries = queries.filter((q) => q.includes("query ModelRecord($ref: String!)"));
  expect(modelRecordQueries.length).toBeGreaterThan(0);

  for (const query of modelRecordQueries) {
    expect(query).toContain("r: node(ref: $ref)");
    expect(query).toContain("... on AOKBModel_feature_single");
    expect(query).not.toContain('filters: [{field: "ref"');
  }

  expect(errors).toEqual([]);
});

test("missing or wrong-type keyed model records render empty state instead of a query error", async ({
  page,
  context,
}) => {
  await featureFromClaim(page);
  const direct = page.url();

  for (const reply of [
    { data: { r: null }, errors: [{ message: "record_locator_unresolved" }] },
    { data: { r: { __typename: "AOKBModel_screen_single" } } },
  ]) {
    const fresh = await context.newPage();

    try {
      const errors = consoleErrors(fresh);
      await fresh.route("**/api/v1/graphql", async (route) => {
        const body: { query?: string } | null = route.request().postDataJSON();

        if (body?.query?.includes("query ModelRecord($ref: String!)")) {
          return route.fulfill({
            status: 200,
            contentType: "application/json",
            body: JSON.stringify(reply),
          });
        }

        return route.continue();
      });
      await fresh.goto(direct);
      const f = frame(fresh);
      await expect(
        f.getByText(/No model record at artifacts\/_assets\/_model\/features\.yaml#record:v1:/),
      ).toBeVisible();
      await expect(f.getByRole("alert")).toHaveCount(0);
      expect(errors).toEqual([]);
    } finally {
      await fresh.close();
    }
  }
});
