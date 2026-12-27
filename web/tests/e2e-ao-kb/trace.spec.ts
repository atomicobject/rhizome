import { expect, test, type Page } from "@playwright/test";

import { area, leaf, row, tab } from "./kb";

const CLAIM = "assertions/clinic-patient-books-own-slot.md";

const SOURCE = "sources/clinic-operations-sync.md";

const CLAIM_TITLE = "Patients book their own slots";

const SOURCE_TITLE = "Clinic operations sync";

const url = (params: Record<string, string> = {}) => area("trace", { focus: CLAIM, ...params });

// The Knowledge experience's one frame, on screen (SPEC-0136 R2).
const frame = (page: Page) => page.frameLocator("iframe.experience-frame[data-shown]");

async function openTrace(page: Page, params: Record<string, string> = {}) {
  await page.goto(url(params));
  await expect(
    frame(page).locator("[data-trace-card]:visible, [data-row]:visible").first(),
  ).toBeVisible();

  return frame(page);
}

/** What the trace holds in all, whatever the map or the list has room for. */
const counted = (page: Page, records: number, links: number) =>
  expect(
    frame(page).getByText(`${records} records, ${links} relationships`, { exact: true }),
  ).toBeVisible();

test("without a focus the page asks for one instead of picking a record", async ({ page }) => {
  await page.goto(area("trace"));
  await expect(
    frame(page).getByRole("columnheader", { name: "Choose a record to trace" }),
  ).toBeVisible();
  await frame(page).getByRole("searchbox", { name: "Find a record" }).fill("Patients book");
  await row(page, CLAIM_TITLE).getByRole("button").click();
  await expect(frame(page).getByLabel("Trace focus")).toHaveValue(CLAIM);
  await expect(page).toHaveURL(/focus=assertions%2Fclinic-patient-books-own-slot.md/);
});

test("bounded depths, authored arrows, and the counted relationship list agree", async ({
  page,
}) => {
  const view = await openTrace(page);
  // Six product-model rows rest on the focus claim; five declared structure edges join them.
  await counted(page, 18, 26);
  await expect(view.locator("[data-trace-line]")).toHaveCount(10);
  await expect(view.getByLabel("Line styles")).toContainText("Model structure");
  await expect(view.getByText(/Product model/)).toHaveCount(0);
  await expect(view.getByRole("radio")).toHaveCount(6);
  await expect(view.getByRole("button", { name: "All", exact: true })).toHaveCount(0);
  const downstream = view.getByRole("radiogroup", { name: "Downstream" });
  await downstream.locator('input[value="2"]').focus();
  await downstream.locator('input[value="2"]').press("ArrowRight");
  await expect(downstream.locator('input[value="3"]')).toBeChecked();
  await expect(page).toHaveURL(/down=3/);

  // Links lists every relationship: the counted ones by hop, then the claim's untraced ones.
  await tab(page, "Links").click();
  await expect(page).toHaveURL(/rows=true/);
  await counted(page, 18, 26);
  await expect(view.getByRole("table", { name: "Trace relationships" })).toBeVisible();
  await expect(view.getByRole("heading", { level: 2 })).toHaveText([
    "Related to the focus 3",
    "Upstream, hop 1 4",
    "Downstream, hop 1 10",
    "Second path 9",
    "Not counted in the trace 11",
    "Mentions",
  ]);
  await expect(view.locator("[data-row]:visible")).toHaveCount(26 + 11);
  await row(page, "Video visits are approved").getByRole("button").click();
  await expect(leaf(page)).toContainText("Not counted in the trace");

  // A relationship says where both of its ends wrote it down.
  await row(page, "Patient booking interview").getByRole("button").click();
  await expect(leaf(page).getByRole("link", { name: /Sources #1$/ })).toBeVisible();
  await expect(leaf(page).getByRole("link", { name: /Sources #3$/ })).toBeVisible();
  await row(page, SOURCE_TITLE).getByRole("button").click();
  await expect(leaf(page).getByRole("link", { name: /Sources #2 \(origin\)$/ })).toBeVisible();
  await expect(leaf(page).getByText("s-000000000001", { exact: true })).toBeVisible();
});

test("dense columns disclose hidden types and expand without changing the counted scope", async ({
  page,
}) => {
  const view = await openTrace(page, { focus: SOURCE, down: "3" });
  await counted(page, 26, 46);
  const column = view.locator('[data-column="d1"]');
  await expect(column.locator("[data-trace-card]")).toHaveCount(6);
  await expect(column.getByText("9 claims, 4 artifacts", { exact: true })).toBeVisible();
  const showMore = column.getByRole("button", { name: "Show 13 more", exact: true });
  await showMore.focus();
  await showMore.press("Enter");
  await expect(column.locator("[data-trace-card]")).toHaveCount(19);
  await expect(page).toHaveURL(/expand=d1/);
  await counted(page, 26, 46);
  await expect(column.getByRole("button", { name: "Show fewer" })).toBeVisible();
});

test("definition configuration lowers the real query budget independently of the display cap", async ({
  page,
}) => {
  await page.route("**/api/v1/views/ao-kb.trace/invocation?*", async (route) => {
    const response = await route.fetch();
    const body = (await response.text()).replace(/"queryBudget":200/g, '"queryBudget":12');
    await route.fulfill({ response, body });
  });
  const view = await openTrace(page, { focus: SOURCE, down: "3" });
  await expect(
    view.getByText(
      /Incomplete: the query stopped at its 12-record budget while reading downstream hop 1/,
    ),
  ).toBeVisible();
  await expect(view.getByText(/^12 records, /)).toBeVisible();
  await expect(view.locator('[data-column="d1"] [data-trace-card]')).toHaveCount(6);
});

test("refocus and record opens preserve browser Back and Forward", async ({ page }) => {
  let view = await openTrace(page);
  await view.getByRole("button", { name: /^Focus on Clinic operations sync\./ }).click();
  await expect(page).toHaveURL(/focus=sources%2Fclinic-operations-sync.md/);
  await expect(view.getByLabel("Trace focus")).toHaveValue(SOURCE);
  await page.goBack();
  await expect(view.getByLabel("Trace focus")).toHaveValue(CLAIM);
  await page.goForward();
  await expect(view.getByLabel("Trace focus")).toHaveValue(SOURCE);
  await view
    .locator(`[data-trace-card="${SOURCE}"]`)
    .getByRole("link", { name: "Open record" })
    .click();
  await expect(page).toHaveURL(/note=sources%2Fclinic-operations-sync.md/);
  await page.goBack();
  view = frame(page);
  await expect(view.getByLabel("Trace focus")).toHaveValue(SOURCE);
  await page.goForward();
  await expect(page).toHaveURL(/note=sources%2Fclinic-operations-sync.md/);
});

test("a fresh workspace link restores focus, depths, expansion, and relationship rows", async ({
  page,
  context,
}) => {
  const view = await openTrace(page, {
    focus: SOURCE,
    up: "1",
    down: "3",
    expand: "d1",
    rows: "true",
    mentions: "false",
  });

  const href = await view.getByRole("link", { name: "Link to this trace" }).getAttribute("href");
  expect(href).toBeTruthy();
  const fresh = await context.newPage();

  try {
    await fresh.goto(href ?? "");
    const restored = frame(fresh);
    await expect(restored.getByLabel("Trace focus")).toHaveValue(SOURCE);
    await expect(
      restored.getByRole("radiogroup", { name: "Upstream" }).locator('input[value="1"]'),
    ).toBeChecked();
    await expect(
      restored.getByRole("radiogroup", { name: "Downstream" }).locator('input[value="3"]'),
    ).toBeChecked();
    await expect(restored.getByLabel("Topic mentions")).not.toBeChecked();
    await expect(tab(fresh, "Links")).toHaveAttribute("aria-selected", "true");
    await expect(restored.locator("[data-row]:visible")).toHaveCount(46 + 14);
    await tab(fresh, "Map").click();
    await expect(restored.locator('[data-column="d1"] [data-trace-card]')).toHaveCount(19);
  } finally {
    await fresh.close();
  }
});

test("keyboard cards and list links work, source extraction is separate, and unknown focus is explicit", async ({
  page,
}) => {
  const view = await openTrace(page);
  const card = view.getByRole("button", { name: /^Focus on Clinic operations sync\./ });
  await card.focus();
  await expect(card).toBeFocused();
  await expect(card).toHaveCSS("outline-style", "solid");
  await expect(view.locator(".ao-trace-lines .is-active").first()).toBeAttached();
  await card.press("Enter");
  await expect(view.getByLabel("Trace focus")).toHaveValue(SOURCE);
  // Extraction never becomes another support edge, so Links lists it in a band of its own.
  await tab(page, "Links").click();
  await expect(view.getByRole("heading", { name: "Extraction history 14" })).toBeVisible();
  const history = view.locator('[data-row^="extracted:"]:visible');
  await expect(history.filter({ hasText: "Does not cite this source" })).toHaveCount(2);
  await expect(history.filter({ hasText: "Also cites this source" })).toHaveCount(12);

  const claim = view.locator("[data-row]:visible").filter({ hasText: CLAIM_TITLE }).first();
  const claimNote = /[?&]note=assertions%2Fclinic-patient-books-own-slot\.md(?:&|$)/;
  const open = leaf(page).getByRole("link", { name: "Open", exact: true });

  // On a narrow list Enter shows the leaf. On a wide list it opens the full record immediately.
  await page.setViewportSize({ width: 728, height: 1000 });
  await expect(leaf(page)).toBeHidden();
  await claim.getByRole("button").focus();
  await page.keyboard.press("Enter");
  await expect(open).toHaveAttribute("href", claimNote);
  await open.focus();
  await expect(open).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(claimNote);
  await expect(
    frame(page).getByRole("heading", { level: 1, name: CLAIM_TITLE, exact: true }),
  ).toBeVisible();
  await page.goto(url({ focus: "not-a-record.md" }));
  await expect(
    frame(page).getByText("No record named not-a-record.md here. Choose another below.", {
      exact: true,
    }),
  ).toBeVisible();
});

test("728px uses stacked sections with no drawn lines or page overflow in either appearance", async ({
  page,
}) => {
  await page.setViewportSize({ width: 728, height: 1000 });

  for (const colorScheme of ["light", "dark"] satisfies ("light" | "dark")[]) {
    await page.emulateMedia({ colorScheme });
    const view = await openTrace(page, { focus: SOURCE, down: "3" });
    await expect(view.locator(".ao-trace-lines")).toHaveCSS("display", "none");
    await expect(view.locator(".ao-trace-canvas")).toHaveCSS("display", "flex");
    await expect(view.locator('[data-column="d1"]')).toBeVisible();

    const overflow = await view
      .locator("body")
      .evaluate((body) => body.scrollWidth > body.clientWidth);

    expect(overflow).toBe(false);
  }
});

test("an exact focus lookup opens a record outside the bounded picker directory", async ({
  page,
}) => {
  await page.route("**/api/v1/graphql", async (route) => {
    if (!route.request().postData()?.includes("assertion(first: 201)")) {
      await route.continue();

      return;
    }

    const response = await route.fetch();
    const body: { data: { assertion: { path: string }[] } } = await response.json();
    body.data.assertion = body.data.assertion.filter((record) => record.path !== CLAIM);
    await route.fulfill({ response, json: body });
  });
  const view = await openTrace(page, { focus: CLAIM });
  await expect(view.getByLabel("Trace focus")).toHaveValue(CLAIM);
  await counted(page, 18, 26);
});

test("concept focus follows Related Concepts section links without reinterpreting incidental links", async ({
  page,
}) => {
  await openTrace(page, { focus: "concepts/self-service.md", rows: "true" });
  const related = row(page, /Related to the focus$/);

  await expect(related).toHaveCount(2);
  await expect(related.filter({ hasText: "Reminders" })).toHaveCount(1);
  await expect(related.filter({ hasText: "Eligibility" })).toHaveCount(1);
  // The topic's prose links to Cancellation, which is no relationship.
  await expect(row(page, "Cancellation")).toHaveCount(0);
});
