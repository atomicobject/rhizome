import { expect, test, type FrameLocator, type Page } from "@playwright/test";

import { area, consoleErrors, content, leaf, list, record, row } from "./kb";

// SPEC-0133 R7 / Batch 4: knowledge browsing reaches product-model records through their
// evidence, and each YAML row keeps its own identity in the list, the record, and Trace.

// The Knowledge experience's one frame, on screen (SPEC-0136 R2).
const traceFrame = (page: Page) => page.frameLocator("iframe.experience-frame[data-shown]");

const FEATURES = "artifacts/_assets/_model/features.yaml";

async function heading(f: FrameLocator, name: string) {
  await expect(f.getByRole("heading", { name, exact: true, level: 1 })).toBeVisible();
}

/** The page a leaf's record has of its own. */
const openLeaf = (page: Page) =>
  leaf(page).getByRole("link", { name: "Open", exact: true }).click();

/** Browse Assertions to the claim, read its recorded passage, and open the feature resting on it. */
async function featureFromClaim(page: Page) {
  await page.goto(list("assertion", { find: "Patients book" }));
  const f = content(page);
  await row(page, "Patients book their own slots")
    .getByRole("link", { name: "Patients book their own slots", exact: true })
    .click();
  await openLeaf(page);
  await heading(f, "Patients book their own slots");
  await expect(row(page, "Clinic operations sync")).toContainText("Lines 12 to 18");
  const feature = row(page, "Feature FEAT-book");
  await expect(feature).toContainText("Out of date");
  await expect(feature).toContainText("The claim was updated after this was synced Oct 20");
  await feature.getByRole("link", { name: "Book an appointment", exact: true }).click();
  await openLeaf(page);
  await heading(f, "Book an appointment");

  return f;
}

/** The model record page's header: its kind and key, over its parts. */
const recordHead = (f: FrameLocator, title: string) =>
  f
    .locator(".rz-masthead")
    .filter({ visible: true })
    .filter({ has: f.getByRole("heading", { name: title, exact: true, level: 1 }) });

test("an assertion's exact evidence leads to the model record resting on it, and back", async ({
  page,
}) => {
  const f = await featureFromClaim(page);
  await expect(page).toHaveURL(/note=artifacts%2F_assets%2F_model%2Ffeatures.yaml/);
  expect(decodeURIComponent(new URL(page.url()).hash)).toMatch(/^#record:v1:[0-9a-f]+$/);
  await expect(recordHead(f, "Book an appointment")).toContainText("Feature");
  await expect(recordHead(f, "Book an appointment")).toContainText("FEAT-book");
  await expect(row(page, "Everything recorded")).toContainText("As features.yaml has it");
  await expect(row(page, "Appointment booking")).toContainText("Serves");
  // Each listed occurrence of its evidence stays a row, and an id nothing resolves says so.
  await expect(f.getByRole("heading", { name: "What it rests on 3" })).toBeVisible();
  await expect(row(page, "Patients book their own slots")).toHaveCount(2);
  await expect(row(page, "a-missing")).toContainText("No claim has this id");
  await page.goBack();
  await heading(content(page), "Patients book their own slots");
  await page.goForward();
  await heading(content(page), "Book an appointment");
});

test("two rows of one YAML file open from their kind's list as distinct records with their own locators", async ({
  page,
}) => {
  await page.goto("/notes/aokb-model-feature-single");
  const f = content(page);
  await expect(row(page, "")).toHaveCount(2);

  // Each opens at its own place in the file.
  const open = async (title: string, id: string, place: string) => {
    await row(page, title).getByRole("link", { name: title, exact: true }).click();
    await openLeaf(page);
    await heading(f, title);
    await expect(recordHead(f, title)).toContainText(id);
    const { href } = new URL(page.url());
    await row(page, "Everything recorded").click();
    await expect(leaf(page).getByText(place, { exact: true })).toBeVisible();
    await expect(
      leaf(page).getByRole("link", { name: "artifacts/_assets/_model/features.yaml" }),
    ).toBeVisible();

    return href;
  };

  await expect(row(page, "Book an appointment")).toContainText("3");
  const cancel = await open("Cancel an appointment", "FEAT-cancel", "/features/1");
  expect(decodeURIComponent(new URL(cancel).hash)).toMatch(/^#record:v1:[0-9a-f]+$/);
  await page.goto("/notes/aokb-model-feature-single");
  const book = await open("Book an appointment", "FEAT-book", "/features/0");
  expect(book).not.toBe(cancel);
  await page.goBack();
  await page.goForward();
  await heading(content(page), "Book an appointment");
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
    const f = content(fresh);
    await heading(f, "Book an appointment");
    await expect(recordHead(f, "Book an appointment")).toContainText("FEAT-book");
    await f.getByRole("link", { name: "Trace", exact: true }).first().click();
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
    await heading(content(fresh), "Book an appointment");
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
  const f = content(page);
  const file = row(page, "features.yaml");

  await expect(file).toContainText("Model file");
  await expect(file).toContainText("1 record cites claims updated since");
  await file.getByRole("button", { name: "features.yaml" }).click();
  await expect(leaf(page)).toContainText("Oct 20, 2026");
  await expect(leaf(page).getByRole("region", { name: "Records in it" })).toContainText(
    "Cites Patients book their own slots, updated Oct 28, 2026",
  );
  await expect(row(page, "flows.yaml")).toHaveCount(0);
  await expect(f.getByRole("heading", { name: "Links that lead nowhere 3" })).toBeVisible();
  await leaf(page).getByRole("link", { name: "Book an appointment", exact: true }).click();
  await heading(f, "Book an appointment");
  await expect(recordHead(f, "Book an appointment")).toContainText("FEAT-book");
});

test("a component's code paths open only at their exact path", async ({ page }) => {
  await page.goto(record("assertions/clinic-patient-books-own-slot.md"));
  const f = content(page);
  await row(page, "Component booking-form")
    .getByRole("link", { name: "Booking form", exact: true })
    .click();
  await openLeaf(page);
  await heading(f, "Booking form");
  // Both screens name the component in their regions.
  await expect(row(page, /^Screen/)).toHaveCount(2);
  await expect(f.getByRole("heading", { name: "Code it names 2" })).toBeVisible();
  await expect(row(page, "src/not-implemented.go")).toContainText("Not here");
  await row(page, "src/not-implemented.go").click();
  await expect(leaf(page).getByRole("link")).toHaveCount(0);
  await expect(row(page, "src/booking.go")).toContainText("In this repository");
  await row(page, "src/booking.go").click();
  await expect(leaf(page).getByRole("link", { name: /src\/booking\.go/ })).toHaveAttribute(
    "href",
    /file=src%2Fbooking.go/,
  );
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
  await expect(recordHead(f, "Book an appointment")).toContainText("FEAT-book");

  const modelRecordQueries = queries.filter((q) => q.includes("query ModelRecord($ref: String!)"));
  // The page and the leaves beside it read one record each, whatever its kind.
  expect(modelRecordQueries.some((q) => q.includes("... on AOKBModel_feature_single"))).toBe(true);

  for (const query of modelRecordQueries) {
    expect(query).toContain("r: node(ref: $ref)");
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
      const f = content(fresh);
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
