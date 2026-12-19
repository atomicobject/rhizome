import { expect, test, type Page } from "@playwright/test";
import { consoleErrors, content, list } from "./kb";

type BulkOptions = {
  count: number;
  withReplacement?: boolean;
  shouldFailReadNodes?: () => boolean;
  omitCitations?: () => boolean;
};

function makeBulkAssertions(count: number, withReplacement = false) {
  const kinds = ["finding", "decision", "question", "rule"];
  const confidences = ["high", "medium", "low"];

  return Array.from({ length: count }, (_, idx) => {
    const n = idx + 1;
    const padded = String(n).padStart(3, "0");
    const path = `assertions/bulk-${padded}.md`;
    const kbId = `a-bulk-${padded}`;
    const hasSources = n % 5 !== 0;
    const day = String(1 + (n % 28)).padStart(2, "0");
    const month = String(1 + Math.floor(n / 29)).padStart(2, "0");
    const updatedAt = `2026-${month}-${day}`;

    const ref = {
      notePath: path,
      kind: "NOTE",
      fragment: null,
      nodeId: `note:${path}`,
      typeName: "Assertion",
      structuralFingerprint: null,
    };

    return {
      ref,
      path,
      kbId,
      title: `Bulk claim ${padded}`,
      headline: `Bulk claim ${padded}`,
      kind: kinds[idx % kinds.length],
      legacyKind: null,
      confidence: confidences[idx % confidences.length],
      status: "active",
      updatedAt,
      priority: null,
      horizon: null,
      products: [],
      validFrom: withReplacement && n <= 2 ? (n === 1 ? "2026-01-01" : "2026-06-01") : null,
      validUntil: null,
      frontmatterSupersedes: withReplacement && n === 2 ? ["a-bulk-001"] : [],
      frontmatterSupersededBy: withReplacement && n === 1 ? ["a-bulk-002"] : [],
      hasConnections: null,
      hasSources: hasSources ? { notePath: path } : null,
      provenanceSource: null,
      provenanceLocator: null,
      provenanceQuoteHash: null,
      concepts: [],
      content: `Body for bulk claim ${padded}.`,
    };
  });
}

async function routeBulkAssertions(page: Page, options: BulkOptions) {
  const bulk = makeBulkAssertions(options.count, options.withReplacement);
  const byPath = new Map(bulk.map((item) => [item.path, item]));
  const readNodeBatches: string[][] = [];

  await page.route("**/api/v1/graphql", async (route) => {
    const payload: { query?: string; variables?: { refs?: string[] } } | null = route
      .request()
      .postDataJSON();

    const query = payload?.query ?? "";

    if (query.includes("query ReadNodes") && Array.isArray(payload?.variables?.refs)) {
      const refs = payload.variables.refs;
      readNodeBatches.push([...refs]);

      if (options.shouldFailReadNodes?.()) {
        return route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            data: null,
            errors: [{ message: "Simulated citation read outage" }],
          }),
        });
      }

      const bulkRefs = refs.filter((ref) => byPath.has(ref));

      if (bulkRefs.length > 0) {
        const realRefs = refs.filter((ref) => !byPath.has(ref));
        let realItems: unknown[] = [];
        let extensions: unknown = undefined;

        if (realRefs.length > 0) {
          const response = await route.fetch({
            postData: JSON.stringify({
              ...payload,
              variables: { ...payload.variables, refs: realRefs, first: realRefs.length },
            }),
          });

          const json = await response.json();
          realItems = json.data?.nodes?.items ?? [];
          extensions = json.extensions;
        }

        const items = [
          ...realItems,
          ...bulkRefs.map((ref) => {
            const row = byPath.get(ref)!;

            return {
              requestedRef: ref,
              ref: { notePath: row.path, kind: "NOTE", fragment: null, nodeId: row.ref.nodeId },
              node: {
                path: row.path,
                content: row.content,
                sourcesSection:
                  row.hasSources && !options.omitCitations?.()
                    ? {
                        citations: [
                          {
                            recordedLink: "[[sources/audit-notes.md]]",
                            sources: [{ path: "sources/audit-notes.md" }],
                          },
                        ],
                      }
                    : null,
              },
              error: null,
            };
          }),
        ];

        const nodes = { items, pageInfo: { truncated: false } };

        const body =
          extensions !== undefined ? { data: { nodes }, extensions } : { data: { nodes } };

        return route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify(body),
        });
      }
    }

    if (query.includes("assertion(first: 5000)")) {
      const response = await route.fetch();
      const json = await response.json();

      if (Array.isArray(json.data?.assertion)) {
        json.data.assertion = [...json.data.assertion, ...bulk];
      }

      return route.fulfill({ response, json });
    }

    return route.continue();
  });

  return { readNodeBatches };
}

test("lists show citation coverage without loading every claim body and still search prose", async ({
  page,
}) => {
  const reads: string[] = [];
  page.on("request", (request) => {
    if (request.url().includes("/graphql") && request.method() === "POST")
      reads.push(request.postDataJSON().query);
  });

  const view = content(page);
  await page.goto(list("concept", { concept: "concepts/order-intake.md" }));
  await expect(view.getByRole("img", { name: /1 Document only/ })).toBeVisible();
  await view
    .getByRole("link", { name: /Browse 1 assertion for Order Intake/ })
    .first()
    .click();
  const row = view.getByRole("row").filter({ hasText: "Failed MCP retries" });
  await expect(row).toContainText("Document only");
  await view.getByRole("button", { name: /Sources \/ citation state/ }).click();
  await expect(page).toHaveURL(/sort=sources-asc/);
  await expect(row).toContainText("1 source link");
  expect(reads.join(" ")).not.toMatch(/\bcontent\b|\bconflictRegistry\b/);

  let release!: () => void;

  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });

  await page.route("**/*graphql*", async (route) => {
    if (route.request().postData()?.includes("hasSources:")) await gate;
    await route.continue();
  });
  const search = view.getByRole("textbox", { name: "Find text" });

  try {
    const loading = page.waitForRequest(
      (request) =>
        request.url().includes("/graphql") && !!request.postData()?.includes("hasSources:"),
    );

    await search.fill("silently");
    await search.press("Enter");
    await loading;
    await expect(search).toBeFocused();
    await page.keyboard.type(" dropped");
    await expect(search).toHaveValue("silently dropped");
    await expect(view.locator(".kb-results")).toHaveCount(0);
  } finally {
    release();
  }

  await expect(page).toHaveURL(/find=silently[+%](20)?dropped/);
  await expect(row).toContainText("Document only");
  expect(reads.join(" ")).toMatch(/\bcontent\b/);
});

test("large Assertions list bounds initial DOM and citation reads while preserving full counts, keyboard expansion, coverage sort, and printing", async ({
  page,
}) => {
  const errors = consoleErrors(page);
  const { readNodeBatches } = await routeBulkAssertions(page, { count: 94 });
  const view = content(page);

  await page.goto(list("assertion"));
  await expect(view.locator(".kb-results")).toHaveText("95 results");
  const rows = view.locator("table.ak-table tbody tr");
  await expect(rows).toHaveCount(40);
  await expect(view.locator("table.ak-table")).toHaveAttribute("aria-rowcount", "96");
  await expect(rows.first()).toContainText(/Document only|Missing source/);

  // Only the visible page's sourced assertions were fetched initially (bounded <= 40).
  expect(readNodeBatches.length).toBeGreaterThan(0);
  const initialRefs = new Set(readNodeBatches.flat());
  expect(initialRefs.size).toBeLessThanOrEqual(40);
  expect(initialRefs.size).toBeGreaterThan(0);

  // Disclosure clearly states bounded DOM and Find/print behavior.
  const pager = view.getByRole("region", { name: "Assertion list pagination" });
  await expect(pager).toContainText("Showing 40 of 95 assertions.");
  await expect(pager).toContainText("Search and filters cover all 95");
  await expect(pager).toContainText("browser Find");

  // Keyboard expansion by step reveals 80 rows, moves focus to row 41, and fetches only newly revealed refs.
  const batchesBeforeStep = readNodeBatches.length;
  const showMore = pager.getByRole("button", { name: "Show 40 more" });
  await showMore.focus();
  await page.keyboard.press("Enter");
  await expect(rows).toHaveCount(80);
  await expect(rows.nth(40).getByRole("link").first()).toBeFocused();
  await expect(rows.nth(40)).toContainText(/Document only|Missing source/);
  const stepRefs = readNodeBatches.slice(batchesBeforeStep).flat();
  expect(stepRefs.length).toBeGreaterThan(0);
  expect(stepRefs.length).toBeLessThanOrEqual(40);

  for (const ref of stepRefs) expect(initialRefs.has(ref)).toBe(false);

  // Remaining is 15 (<= 40), so only "Show all 95 assertions" is shown.
  await expect(pager.getByRole("button", { name: /Show \d+ more/ })).toHaveCount(0);
  const showAll = pager.getByRole("button", { name: "Show all 95 assertions" });
  await showAll.focus();
  await page.keyboard.press("Enter");
  await expect(rows).toHaveCount(95);
  await expect(rows.nth(80).getByRole("link").first()).toBeFocused();
  await expect(pager).toContainText("Showing all 95 assertions.");

  // Collapsing back to the first 40 makes zero extra citation requests and returns focus to the pager.
  const batchesBeforeCollapse = readNodeBatches.length;
  const collapse = pager.getByRole("button", { name: "Show first 40" });
  await collapse.focus();
  await page.keyboard.press("Enter");
  await expect(rows).toHaveCount(40);
  await expect(pager.getByRole("button").first()).toBeFocused();
  expect(readNodeBatches.length).toBe(batchesBeforeCollapse);

  // Printing expands all 95 rows into the table and hides pagination controls, then restores on afterprint.
  await view.locator("body").evaluate(() => window.dispatchEvent(new Event("beforeprint")));
  await expect(rows).toHaveCount(95);
  await expect(pager).toHaveCount(0);
  await view.locator("body").evaluate(() => window.dispatchEvent(new Event("afterprint")));
  await expect(rows).toHaveCount(40);
  await expect(pager).toBeVisible();

  await pager.getByRole("button", { name: "Show all 95 assertions" }).click();
  await expect(rows).toHaveCount(95);
  await view.getByRole("combobox", { name: "Topic" }).selectOption("concepts/order-intake.md");
  await expect(rows).toHaveCount(1);
  await view.getByRole("button", { name: "Clear filters" }).first().click();
  await expect(rows).toHaveCount(40);

  // Changing sort resets an expanded list to 40, and coverage sorting reads all matching assertions globally.
  await pager.getByRole("button", { name: "Show all 95 assertions" }).click();
  await expect(rows).toHaveCount(95);
  await view.getByRole("button", { name: /Sources \/ citation state/ }).click();
  await expect(page).toHaveURL(/sort=sources-asc/);
  await expect(rows).toHaveCount(40);
  await expect(rows.first()).toContainText("Document only");

  expect(errors).toEqual([]);
});

for (const failedExpansion of [false, true]) {
  test(`refresh rechecks citations after ${failedExpansion ? "a failed expansion" : "the initial page"} with unchanged list fields`, async ({
    page,
  }) => {
    let omitCitations = false;
    let fail = false;
    await routeBulkAssertions(page, {
      count: 94,
      omitCitations: () => omitCitations,
      shouldFailReadNodes: () => fail,
    });
    await page.goto(list("assertion"));
    const view = content(page);
    const row = view.locator(".ak-table tbody tr").filter({ hasText: "Bulk claim 084" });
    await expect(row).toContainText("Document only");

    if (failedExpansion) {
      fail = true;
      await view.getByRole("button", { name: "Show all 95 assertions" }).click();
      await expect(view.getByRole("alert")).toContainText("Simulated citation read outage", {
        timeout: 15000,
      });
      fail = false;
    }

    omitCitations = true;
    await page
      .locator("main iframe:not(.panel-frame)")
      .first()
      .evaluate((element) => {
        if (!(element instanceof HTMLIFrameElement) || !element.contentWindow)
          throw new Error("Missing KB frame");

        element.contentWindow.postMessage(
          { type: "rhizome:event", event: "stream.reconnected" },
          location.origin,
        );
      });
    await expect(row).toContainText("No source");
  });
}

test("large Assertions list surfaces citation errors with Retry and keeps comparison panels scoped to their pair", async ({
  page,
}) => {
  const errors = consoleErrors(page);
  let failReadNodes = true;

  const { readNodeBatches } = await routeBulkAssertions(page, {
    count: 64,
    withReplacement: true,
    shouldFailReadNodes: () => failReadNodes,
  });

  const view = content(page);

  await page.goto(list("assertion"));
  await expect(view.getByRole("alert")).toContainText("Could not load citation states", {
    timeout: 15000,
  });
  await expect(view.getByRole("alert")).toContainText("Simulated citation read outage");
  failReadNodes = false;
  await view.getByRole("button", { name: "Retry" }).click();
  await expect(view.locator("table.ak-table tbody tr")).toHaveCount(40);
  await expect(view.locator("table.ak-table tbody tr").first()).toContainText(
    /Document only|Missing source/,
  );

  // Opening a named comparison on the large list reads only the compared pair, then Open as table returns to 40 rows.
  const batchesBeforeCompare = readNodeBatches.length;
  await page.goto(
    list("assertion", {
      compare: "assertions/bulk-002.md",
      with: "assertions/bulk-001.md",
      mode: "compare",
    }),
  );
  await expect(
    view.getByRole("heading", { name: /What changed between the two records/ }),
  ).toBeVisible();
  const compareRefs = readNodeBatches.slice(batchesBeforeCompare).flat();
  expect(new Set(compareRefs).size).toBeLessThanOrEqual(2);
  expect(errors).toEqual([]);
});
