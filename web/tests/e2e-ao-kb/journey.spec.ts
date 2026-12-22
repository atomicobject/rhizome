import { expect, test, type Page } from "@playwright/test";

import { area, content, leaf, list, overflows, record, row } from "./kb";

/** A claim's own page, once its parts are listed. */
async function assertion(page: Page, slug: string) {
  await page.goto(record(`assertions/${slug}.md`));
  await expect(content(page).getByRole("heading", { name: "The record itself 3" })).toBeVisible();
}

/** A claim's cited source, open beside its page. */
async function cited(page: Page, slug: string, source: string) {
  await assertion(page, slug);
  await row(page, source).first().getByRole("cell").nth(1).click();

  return leaf(page).getByRole("region", { name: /^The words it/ });
}

const h1 = (page: Page, name: string) =>
  content(page).getByRole("heading", { level: 1, name, exact: true });

/** The claim's words, above the parts of its record. */
const HASH = "Rhizome does not check the words against their recorded hash.";

test("find an assertion, read the recorded passage, and follow browser Back and Forward", async ({
  page,
}) => {
  await page.goto(list("assertion"));
  const f = content(page);
  const find = f.getByRole("searchbox", { name: "Find text" });
  await find.fill("Patients book");
  await expect(page).toHaveURL(/find=Patients\+book|find=Patients%20book/);
  await row(page, "Patients book their own slots").getByRole("link").click();
  await leaf(page).getByRole("link", { name: "Open", exact: true }).click();
  await expect(h1(page, "Patients book their own slots")).toBeVisible();

  // The first row is the source the claim names as its origin, with its words beside it.
  await expect(row(page, "Clinic operations sync")).toContainText("Lines 12 to 18");
  await expect(row(page, "Patient booking interview")).toHaveCount(2);
  const words = leaf(page).getByRole("region", { name: "The words it cites", exact: true });
  await expect(words.locator("blockquote")).toContainText("Patients can choose an available slot.");
  await expect(words).toContainText(HASH);
  await expect(f.getByText("Morgan, clinic operations", { exact: true })).toBeVisible();
  const file = words.getByRole("link", { name: "Open the file at line 12", exact: true });
  await expect(file).toHaveAttribute(
    "href",
    /file=sources%2F_raw%2Fmeetings%2Fclinic-operations-sync.txt&line=12/,
  );
  await file.click();
  await expect(page).toHaveURL(
    /\/explorer\?file=sources%2F_raw%2Fmeetings%2Fclinic-operations-sync.txt&line=12/,
  );
  await expect(page.locator('[data-line="12"][aria-current="location"]')).toHaveText(
    "Morgan, clinic operations: Patients can choose an available slot.",
  );
  await page.goBack();
  await expect(h1(page, "Patients book their own slots")).toBeVisible();
  await page.goBack();
  await expect(find).toHaveValue("Patients book");
  await page.goForward();
  await expect(h1(page, "Patients book their own slots")).toBeVisible();
});

test("keeps a product filter when the product registry cannot be read", async ({ page }) => {
  let registryAvailable = true;
  await page.route(
    (url) => url.searchParams.get("path")?.endsWith("/bindings/knowledge-manifest.json") ?? false,
    async (route) => {
      if (registryAvailable) {
        await route.fulfill({
          json: {
            content: JSON.stringify({
              context: {
                accountRoot: ".",
                product: null,
                productRoot: ".",
                products: ["booking", "referrals"],
              },
            }),
          },
        });
      } else {
        await route.fulfill({ status: 500, json: { error: "Could not read the manifest" } });
      }
    },
  );
  await page.goto(list("assertion"));
  const f = content(page);
  const product = f.getByRole("combobox", { name: "Product" });
  await product.selectOption("referrals");
  await expect(page).toHaveURL(/product=referrals/);
  await expect(f.getByText("No assertions match these filters")).toBeVisible();

  registryAvailable = false;
  await page.reload();
  await expect(f.getByText("No assertions match these filters")).toBeVisible();
  const kept = f.getByRole("button", { name: "Remove the product filter" });
  await expect(kept).toBeVisible();
  await expect(
    f.getByRole("alert").filter({ hasText: "The product registry could not be read" }),
  ).toBeVisible();
  await kept.click();
  await expect(
    f.getByRole("link", { name: "Patients book their own slots", exact: true }),
  ).toBeVisible();
});

test("document-only evidence opens the document without a substitute passage", async ({ page }) => {
  const words = await cited(page, "same-day-video-question", "Clinic operations sync");
  await expect(row(page, "Clinic operations sync")).toContainText("No passage recorded");
  await expect(words).toContainText(
    "No passage is recorded, so the claim cites the whole document.",
  );
  await expect(words.locator("blockquote")).toHaveCount(0);
  await expect(words).not.toContainText(HASH);
  await words.getByRole("link", { name: "Open in source", exact: true }).click();
  await expect(h1(page, "Clinic operations sync")).toBeVisible();
  await row(page, "The original text").getByRole("button").click();
  await expect(
    leaf(page).getByText("Clinic operations sync. Illustrative transcript.", { exact: true }),
  ).toBeVisible();
});

test("unresolved and malformed locators stay explicit without substitute excerpts", async ({
  page,
}) => {
  for (const [slug, source, state, why] of [
    [
      "minors-need-guardian",
      "missing-guardian-interview",
      "Source not found",
      "The source it names was not found, or its name matches several.",
    ],
    [
      "unresolved-passage-range",
      "Clinic operations sync",
      "Passage not found",
      "The place it records was not found: span not found. It records L120-L125.",
    ],
    [
      "malformed-passage-locator",
      "Clinic operations sync",
      "Passage not found",
      "The place it records cannot be read, so no words are shown in its stead. It records Lbanana.",
    ],
  ]) {
    const words = await cited(page, slug, source);
    await expect(row(page, source).first()).toContainText(state);
    await expect(words).toContainText(why);
    await expect(words.locator("blockquote")).toHaveCount(0);
    await expect(words).not.toContainText(HASH);
  }
});

test("timestamp evidence remains visible and unsupported inline", async ({ page }) => {
  const words = await cited(page, "timestamp-arrival-buffer", "Patient arrival recording");
  await expect(row(page, "Patient arrival recording")).toContainText("Passage not shown");
  await expect(words).toContainText(
    "It points at a time in a recording, which cannot be shown here. It records 01:10-01:30.",
  );
  await expect(words).not.toContainText(HASH);
});

test("source-note fallback opens its physical source line", async ({ page }) => {
  const words = await cited(page, "source-note-fallback", "Reception policy note");
  await expect(words).toContainText(
    "The claim records no origin, so its first source stands for it.",
  );
  await words.getByRole("link", { name: "Open the file at line 19", exact: true }).click();
  await expect(page).toHaveURL(/file=sources%2Freception-policy-note.md&line=19/);
  await expect(page.locator('[data-line="19"][aria-current="location"]')).toHaveText(
    "# Reception policy note",
  );
  await expect(page.locator('[data-line="21"]')).toHaveText(
    "Reception checks the referral before confirming a slot.",
  );
});

test("supersession history retains the whole three-claim chain and validity facts", async ({
  page,
}) => {
  await assertion(page, "reminders-forty-eight-hours");

  const f = content(page);
  await expect(h1(page, "Reminders arrive 48h before")).toBeVisible();
  await expect(
    f.getByText(
      "No longer the current position. Replaced by Reminders arrive 24h before from Oct 1. That was replaced in turn: Reminders arrive 2h before holds the position now.",
    ),
  ).toBeVisible();
  await expect(f.getByRole("heading", { name: "History 2" })).toBeVisible();
  const history = f.locator('[data-row^="history:"]:visible');
  await expect(history).toHaveCount(2);
  await expect(history.nth(0)).toContainText("Reminders arrive 2h before");
  await expect(history.nth(0)).toContainText("Holds the position now");
  await expect(history.nth(0)).toContainText("Oct 21");
  await expect(history.nth(1)).toContainText("Reminders arrive 24h before");
  await expect(history.nth(1)).toContainText("Oct 1");
});

test("conflict reader shows the recorded registry fields and both complete claims", async ({
  page,
}) => {
  await assertion(page, "same-day-cancellation-free");
  await expect(row(page, "Same-day cancellation has fee")).toContainText("Blocking");
  await row(page, "Same-day cancellation has fee").getByRole("link").click();
  const conflict = leaf(page).getByRole("region", { name: "cf-001", exact: true });
  await expect(
    conflict.getByText("Clinic lead must confirm the policy.", { exact: true }),
  ).toBeVisible();
  await expect(
    conflict.getByText("Keep both authored claims visible.", { exact: true }),
  ).toBeVisible();
  await expect(conflict.getByText("Open", { exact: true })).toBeVisible();
  await expect(
    conflict.getByRole("link", { name: "Same-day cancellation has fee", exact: true }),
  ).toBeVisible();
  await expect(
    conflict.getByRole("link", { name: "Same-day cancellation is free", exact: true }),
  ).toBeVisible();
  await expect(conflict.getByText(/Rhizome picks no winner/)).toBeVisible();
  await expect(conflict.getByRole("link", { name: "Open the entry" })).toHaveAttribute(
    "href",
    /note=.*_conflicts.md.*#/,
  );
  await expect(row(page, "Saved assessment")).toContainText("May be stale");
});

test("source passage margins lead to the claim, its concepts, and affected artifacts", async ({
  page,
}) => {
  await page.goto(record("sources/clinic-operations-sync.md"));
  const f = content(page);
  await row(page, "The original text").getByRole("button").click();
  const text = leaf(page).getByRole("group", { name: /^Text of / });
  await expect(text.getByRole("listitem").filter({ hasText: "Origin" })).toHaveCount(12);
  await expect(
    text.getByRole("link", { name: "Video visits are approved", exact: true }),
  ).toBeVisible();
  await text.getByRole("link", { name: "Patients book their own slots", exact: true }).click();
  await expect(h1(page, "Patients book their own slots")).toBeVisible();
  await f.getByRole("definition").getByRole("link", { name: "Self Service", exact: true }).click();
  await expect(page).toHaveURL(/note=concepts%2Fself-service.md/);
  await page.goBack();
  await row(page, "Booking product brief").getByRole("link").click();
  await leaf(page).getByRole("link", { name: "Open", exact: true }).click();
  await expect(page).toHaveURL(/note=artifacts%2Fbooking-prd.md/);
});

test("fresh links restore Assertions find, concept, and sort and Concepts filters", async ({
  page,
  context,
}) => {
  await page.goto(list("assertion"));
  const f = content(page);
  await f.getByRole("combobox", { name: "Topic" }).selectOption("concepts/self-service.md");
  await f.getByRole("searchbox", { name: "Find text" }).fill("Patients");
  await expect(page).toHaveURL(/find=Patients/);
  // Assertions list newest first; choosing Updated again turns it oldest first.
  await f.getByRole("button", { name: /^Updated/ }).click();
  await expect(page).toHaveURL(/sort=updatedAt-asc/);
  const copy = await context.newPage();
  await copy.goto(page.url());
  const find = content(copy).getByRole("searchbox", { name: "Find text" });
  await expect(find).toHaveValue("Patients");
  await expect(
    content(copy).getByRole("button", { name: "Remove the topic filter" }),
  ).toBeVisible();
  await expect(content(copy).getByRole("columnheader", { name: /Updated/ })).toHaveAttribute(
    "aria-sort",
    "ascending",
  );
  await expect(row(copy, "Patients book their own slots")).toBeVisible();
  await page.goto(list("concept", { find: "Self", concept: "concepts/self-service.md" }));
  await copy.goto(page.url());
  await expect(find).toHaveValue("Self");
  await expect(row(copy, "Self Service")).toBeVisible();
  await expect(row(copy, "Cancellation")).toHaveCount(0);
  await copy.close();
});

test("keyboard folds Attention's bands and opens a claim from the list", async ({ page }) => {
  await page.goto(area("attention"));
  const band = content(page).getByRole("button", { name: /^Links that lead nowhere/ });
  await expect(band).toHaveAttribute("aria-expanded", "true");
  await band.focus();
  await page.keyboard.press("Enter");
  await expect(band).toHaveAttribute("aria-expanded", "false");
  await page.keyboard.press("Space");
  await expect(band).toHaveAttribute("aria-expanded", "true");
  await page.goto(list("assertion"));
  // An arrow chooses the next row and shows it beside the list. Enter opens it on its own page.
  const titles = content(page).locator("[data-row]:visible").getByRole("link");
  await titles.first().focus();
  await page.keyboard.press("ArrowDown");
  await expect(titles.nth(1)).toBeFocused();
  await expect(leaf(page).getByRole("heading", { level: 2 }).first()).toHaveText(
    (await titles.nth(1).textContent())!,
  );
  await page.keyboard.press("Enter");
  await expect(h1(page, (await titles.nth(1).textContent())!)).toBeVisible();
});

test("Open in Trace preserves native focus and lands on its presentation", async ({ page }) => {
  await assertion(page, "clinic-patient-books-own-slot");
  await content(page).getByRole("link", { name: "Trace", exact: true }).first().click();
  await expect(page).toHaveURL(/view=ao-kb.trace/);
  await expect(page).toHaveURL(/focus=assertions%2Fclinic-patient-books-own-slot.md/);
  await expect(content(page).getByRole("combobox", { name: "Trace focus" })).toHaveValue(
    "assertions/clinic-patient-books-own-slot.md",
  );
  await expect(
    content(page)
      .getByRole("region", { name: "Focus and related" })
      .getByRole("link", { name: "Open record" }),
  ).toHaveAttribute("href", /note=assertions%2Fclinic-patient-books-own-slot.md/);
});

test("claim prose, registry links, review defaults, and incoming impact stay readable", async ({
  page,
}) => {
  await assertion(page, "same-day-cancellation-free");
  const f = content(page);
  const claim = f.locator(".ak-claim").first();
  await expect(claim.locator("> p")).toHaveCount(2);
  await expect(claim.getByRole("link", { name: "cancellation", exact: true })).toHaveAttribute(
    "href",
    /note=concepts%2Fcancellation.md/,
  );
  await expect(f.locator("body")).not.toContainText("[[");
  await row(page, "Same-day cancellation has fee").getByRole("link").click();
  const conflict = leaf(page).getByRole("region", { name: "cf-001", exact: true });

  const fact = (name: string) =>
    conflict.getByRole("definition").filter({
      has: page.locator(`xpath=self::dd[preceding-sibling::dt[1][normalize-space()="${name}"]]`),
    });

  await expect(fact("Assertions").getByRole("link")).toHaveCount(2);
  await expect(fact("Winner")).toContainText("Not recorded");
  await expect(conflict).not.toContainText("[[");
  await row(page, "Everything recorded").getByRole("button").click();
  await expect(leaf(page).getByText("Not yet", { exact: false }).first()).toBeVisible();

  // Both ends of the conflict record it, and it is still one row.
  await expect(f.getByRole("heading", { name: "What disputes it 1" })).toBeVisible();
  await expect(f.getByRole("heading", { name: "What relies on it 4" })).toBeVisible();
  const brief = row(page, "Booking product brief");
  await expect(brief).toContainText("Out of date");
  await expect(brief).toContainText("Oct 21");
  await expect(row(page, "Booking policy review")).not.toContainText("Synced");

  await assertion(page, "reminders-twenty-four-hours");

  const winner = async () => {
    await row(page, "Reminders arrive 48h before").getByRole("link").first().click();

    return leaf(page).getByRole("region", { name: "cf-002", exact: true });
  };

  await expect(
    (await winner()).getByRole("link", { name: "Reminders arrive 24h before" }).last(),
  ).toHaveAttribute("href", /note=assertions%2Freminders-twenty-four-hours.md/);

  await page.route("**/api/v1/graphql", async (route) => {
    const response = await route.fetch();

    const body = (await response.text()).replace(
      /"value":\s*"reminders-twenty-four-hours"/g,
      '"value":"[[reminders-twenty-four-hours|24-hour reminder]]"',
    );

    await route.fulfill({ response, body });
  });
  await assertion(page, "reminders-twenty-four-hours");
  const entry = await winner();
  await expect(entry.getByRole("link", { name: "24-hour reminder", exact: true })).toHaveAttribute(
    "href",
    /note=assertions%2Freminders-twenty-four-hours.md/,
  );
  await expect(entry).not.toContainText("[[");
  // A read still in flight when the test ends would throw into the next test from route.fetch.
  await page.unrouteAll({ behavior: "ignoreErrors" });
});

test("Check first shows the blocking conflict and three stale artifacts from the report", async ({
  page,
}) => {
  await page.goto(area("review", { tab: "check-first" }));
  const rows = content(page).locator("[data-row]:visible");

  await expect(rows).toHaveCount(4);
  await expect(rows.nth(0)).toContainText(
    "Same-day cancellation has fee against Same-day cancellation is free",
  );
  await expect(rows.nth(0)).toContainText("Open conflict, blocking");
  // The script's own line names a field, two timestamps and a slug.
  await expect(rows.nth(1)).toContainText(
    "Booking product briefSynced Oct 21, before “Same-day cancellation is free” changed on Nov 3",
  );
  await expect(rows.nth(2)).toContainText("Booking service outline");
  await expect(rows.nth(3)).toContainText("Reception booking runbook");
});

test("saved band counts exclude claims absent from the snapshot", async ({ page }) => {
  await page.goto(area("review", { tab: "check-first" }));
  const f = content(page);
  const toggle = f.getByRole("button", { name: /^Saved band for every claim/ });

  await expect(toggle).toContainText("21");
  await expect(toggle).toHaveAttribute("aria-expanded", "false");
  await toggle.click();
  await expect(f.getByRole("row", { name: /^Saved band for every claim/ })).toContainText(
    "1 claim not in it",
  );
  await expect(f.locator("[data-row]:visible")).toHaveCount(4 + 21);
  await expect(row(page, "Waitlist offers expire hourly")).toHaveCount(0);
});

test("coverage categories use distinct colors and singular labels", async ({ page }) => {
  // Between them these two topics hold every kind of citation.
  const swatches = content(page).locator(".ak-share-key [data-coverage]");

  for (const colorScheme of ["light", "dark"] satisfies ("light" | "dark")[]) {
    await page.emulateMedia({ colorScheme });
    const colors = new Map<string, string>();

    for (const topic of ["availability", "eligibility", "video-visits"]) {
      await page.goto(list("concept", { concept: `concepts/${topic}.md` }));
      await expect(swatches.first()).toBeVisible();

      for (const [kind, color] of await swatches.evaluateAll((elements) =>
        elements.map((e): [string, string] => [
          e.getAttribute("data-coverage") ?? "",
          getComputedStyle(e).backgroundColor,
        ]),
      ))
        colors.set(kind, color);
    }

    expect(colors.size).toBe(5);
    expect(new Set(colors.values()).size).toBe(5);
  }

  await page.goto(list("assertion"));
  await expect(content(page).getByTitle("1 source link", { exact: true }).first()).toBeVisible();
  await expect(content(page).getByTitle("1 source links")).toHaveCount(0);
});

test("assertion presentations use the pane width and reflow at 728px in both appearances", async ({
  page,
}) => {
  for (const colorScheme of ["light", "dark"] satisfies ("light" | "dark")[]) {
    await page.emulateMedia({ colorScheme });
    await page.setViewportSize({ width: 1280, height: 1000 });
    await assertion(page, "same-day-cancellation-free");

    for (const name of ["Hide sidebar", "Hide right pane"]) {
      const button = page.getByRole("button", { name, exact: true }).first();

      if (await button.count()) await button.click();
    }

    // Wide, the record sits beside its parts and the two fill the pane.
    const source = row(page, "Clinic operations sync");
    await expect(leaf(page)).toBeVisible();
    const [line, beside] = [await source.boundingBox(), await leaf(page).boundingBox()];
    expect(beside!.x).toBeGreaterThanOrEqual(line!.x + line!.width - 1);
    expect(beside!.x + beside!.width - line!.x).toBeGreaterThanOrEqual(1100);
    // Narrow, the record takes the page and offers the way back.
    await page.setViewportSize({ width: 728, height: 1000 });
    await expect(source).toBeVisible();
    await source.getByRole("cell").nth(1).click();
    await expect(leaf(page).getByRole("button", { name: /^Back/ })).toBeVisible();
    await expect(source).toBeHidden();
    expect(await overflows(page)).toBe(false);
  }
});

test("large AO KB Assertions list bounds initial DOM, expands with keyboard focus, and prints all rows", async ({
  page,
}) => {
  const bulk = Array.from({ length: 45 }, (_, idx) => {
    const padded = String(idx + 1).padStart(3, "0");
    const path = `assertions/bulk-ao-${padded}.md`;

    return {
      ref: {
        notePath: path,
        kind: "NOTE",
        fragment: null,
        nodeId: `note:${path}`,
        typeName: "Assertion",
        structuralFingerprint: null,
      },
      path,
      aoId: `a-bulk-${padded}`,
      title: `AO bulk claim ${padded}`,
      headline: `AO bulk claim ${padded}`,
      content: `AO bulk claim ${padded}.`,
      kind: "finding",
      confidence: "high",
      status: "active",
      attestation: null,
      validFrom: null,
      validUntil: null,
      products: [],
      reviewedBy: null,
      reviewedAt: null,
      updatedAt: `2026-01-${String(1 + (idx % 28)).padStart(2, "0")}`,
      priority: null,
      horizon: null,
      speaker: null,
      speakerRole: null,
      extractedBy: null,
      provenanceSource: null,
      provenanceLocator: null,
      provenanceSpeaker: null,
      provenanceSpeakerRole: null,
      provenanceExtractedBy: null,
      provenanceQuoteHash: null,
      contradictsRows: [],
      supportsRows: [],
      frontmatterSupports: [],
      frontmatterRefines: [],
      frontmatterDependsOn: [],
      frontmatterContradicts: [],
      frontmatterSupersedes: [],
      frontmatterResolves: [],
      frontmatterRelatesTo: [],
      frontmatterCorroboratedBy: [],
      frontmatterSupportedBy: [],
      frontmatterSupersededBy: [],
      frontmatterResolvedBy: [],
      workspace: { capabilities: { readOnlyReason: null } },
      sourcesSection: null,
      connectionsSection: null,
      concepts: [],
    };
  });

  await page.route("**/api/v1/graphql", async (route) => {
    const payload: { query?: string } | null = route.request().postDataJSON();

    if (!payload?.query?.includes("assertion(first: 5000)")) return route.continue();
    const response = await route.fetch();
    const json = await response.json();

    if (Array.isArray(json.data?.assertion))
      json.data.assertion = [...json.data.assertion, ...bulk];

    return route.fulfill({ response, json });
  });

  await page.goto(list("assertion"));
  const f = content(page);
  const rows = f.locator("[data-row]:visible");
  await expect(rows).toHaveCount(40);
  await expect(
    f.getByText("Showing 40 of 67 assertions. The rest load as you scroll."),
  ).toBeVisible();

  const showAll = f.getByRole("button", { name: "Show all 67" });
  await showAll.focus();
  await page.keyboard.press("Enter");
  await expect(rows).toHaveCount(67);
  await expect(rows.nth(39).getByRole("link").first()).toBeFocused();

  // A filter starts the list again from its first rows.
  await f.getByRole("combobox", { name: "Topic" }).selectOption("concepts/self-service.md");
  await expect(rows).toHaveCount(2);
  await expect(showAll).toHaveCount(0);
  await f.getByRole("button", { name: "Clear filters" }).first().click();
  await expect(rows).toHaveCount(40);

  await f.locator("body").evaluate(() => window.dispatchEvent(new Event("beforeprint")));
  await expect(rows).toHaveCount(67);
  await f.locator("body").evaluate(() => window.dispatchEvent(new Event("afterprint")));
  await expect(rows).toHaveCount(40);
});
