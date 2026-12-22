import { expect, test, type Page } from "@playwright/test";
import { consoleErrors, content, leaf, list, row as rowOf } from "./kb";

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
  await expect(leaf(page).getByRole("img", { name: "1 document only" })).toBeVisible();
  await leaf(page).getByRole("link", { name: "1 claim" }).click();
  const row = rowOf(page, "Failed MCP retries");
  await expect(row).toContainText("Document only");
  await view.getByRole("button", { name: "Citation" }).click();
  await expect(page).toHaveURL(/sort=sources-asc/);
  await expect(row.getByTitle("1 source link")).toBeVisible();
  // The open claim reads its own text; no read of the whole list does.
  const wholeListReads = () => reads.filter((query) => !query.includes("node(ref:")).join(" ");
  expect(wholeListReads()).not.toMatch(/\bcontent\b|\bconflictRegistry\b/);

  let release!: () => void;

  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });

  await page.route("**/*graphql*", async (route) => {
    if (route.request().postData()?.includes("hasSources:")) await gate;
    await route.continue();
  });
  const search = view.getByRole("searchbox", { name: "Find text" });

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
    // No count is claimed while the claims' text is still being read.
    await expect(view.getByRole("status").filter({ hasText: /\d+ assertion/ })).toHaveCount(0);
  } finally {
    release();
  }

  await expect(page).toHaveURL(/find=silently[+%](20)?dropped/);
  await expect(row).toContainText("Document only");
  expect(wholeListReads()).toMatch(/\bcontent\b/);
});

test("large Assertions list bounds initial DOM and citation reads while preserving full counts, keyboard expansion, coverage sort, and printing", async ({
  page,
}) => {
  const errors = consoleErrors(page);
  const { readNodeBatches } = await routeBulkAssertions(page, { count: 94 });
  const view = content(page);

  await page.goto(list("assertion"));
  await expect(view.getByRole("status").filter({ hasText: "95 assertions" })).toBeVisible();
  const rows = view.locator("[data-row]:visible");
  await expect(rows).toHaveCount(40);
  await expect(rows.first()).toContainText(/Document only|Missing source/);

  // Only the rows shown had their citations fetched (bounded <= 40).
  expect(readNodeBatches.length).toBeGreaterThan(0);
  const initialRefs = new Set(readNodeBatches.flat());
  expect(initialRefs.size).toBeLessThanOrEqual(40);
  expect(initialRefs.size).toBeGreaterThan(0);

  // The list says how much of it is shown, and that the search covers the rest.
  await expect(
    view.getByText("Showing 40 of 95 assertions. The rest load as you scroll."),
  ).toBeVisible();
  await view.getByRole("searchbox", { name: "Find text" }).fill("Bulk claim 001");
  await expect(rows).toHaveCount(1);
  await view.getByRole("button", { name: "Clear filters" }).first().click();
  await expect(rows).toHaveCount(40);

  // Scrolling to the end reveals 80 rows and fetches only the newly revealed refs.
  const batchesBeforeStep = readNodeBatches.length;
  await rows.last().scrollIntoViewIfNeeded();
  await expect(rows).toHaveCount(80);
  await expect(rows.nth(40)).toContainText(/Document only|Missing source/);
  const stepRefs = readNodeBatches.slice(batchesBeforeStep).flat();
  expect(stepRefs.length).toBeGreaterThan(0);
  expect(stepRefs.length).toBeLessThanOrEqual(40);

  for (const ref of stepRefs) expect(initialRefs.has(ref)).toBe(false);

  // From the keyboard, "Show all" keeps the reader at the last row they had.
  const showAll = view.getByRole("button", { name: "Show all 95" });
  await showAll.focus();
  await page.keyboard.press("Enter");
  await expect(rows).toHaveCount(95);
  await expect(rows.nth(79).getByRole("link").first()).toBeFocused();
  await expect(view.getByText("95 assertions.", { exact: true })).toBeVisible();
  await expect(showAll).toHaveCount(0);

  // A filter, and then a new order, each start the list again from its first rows.
  await view.getByRole("combobox", { name: "Topic" }).selectOption("concepts/order-intake.md");
  await expect(rows).toHaveCount(1);
  await view.getByRole("button", { name: "Clear filters" }).first().click();
  await expect(rows).toHaveCount(40);

  // Printing lays out all 95 rows, then goes back to the rows shown.
  await view.locator("body").evaluate(() => window.dispatchEvent(new Event("beforeprint")));
  await expect(rows).toHaveCount(95);
  await expect(view.getByText(/The rest load as you scroll/)).toHaveCount(0);
  await view.locator("body").evaluate(() => window.dispatchEvent(new Event("afterprint")));
  await expect(rows).toHaveCount(40);

  // Sorting by citation reads every matching assertion, and starts from the first rows.
  await showAll.click();
  await expect(rows).toHaveCount(95);
  await view.getByRole("button", { name: "Citation" }).click();
  await expect(page).toHaveURL(/sort=sources-asc/);
  await expect(rows).toHaveCount(40);
  await expect(rows.first()).toContainText("Document only");

  expect(errors).toEqual([]);
});

test("a link to a claim past the first page shows its row without reading the claims before it", async ({
  page,
}) => {
  const { readNodeBatches } = await routeBulkAssertions(page, { count: 94 });
  // The oldest of them, so the last of 95 in a list that starts from the newest.
  await page.goto(list("assertion", { record: "assertions/bulk-028.md" }));
  await expect(leaf(page).getByRole("heading", { name: "Bulk claim 028" })).toBeVisible();
  const row = rowOf(page, "Bulk claim 028");
  await expect(row).toHaveCount(1);
  await expect(row).toContainText(/Document only|Missing source/);
  await expect(content(page).locator("[data-row]:visible")).toHaveCount(41);
  expect(new Set(readNodeBatches.flat()).size).toBeLessThanOrEqual(41);

  // Leaving the record from the keyboard goes back to that row.
  await leaf(page).getByRole("button").first().focus();
  await page.keyboard.press("Escape");
  await expect(row.getByRole("link").first()).toBeFocused();

  // J goes on to the row drawn below it, not to the next one in the whole list.
  await page.keyboard.press("j");
  await expect(rowOf(page, "Failed MCP retries").getByRole("link").first()).toBeFocused();

  // On a phone the record covers the list, and closing it still returns to its row.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(list("assertion", { record: "assertions/bulk-028.md" }));
  await expect(leaf(page).getByRole("heading", { name: "Bulk claim 028" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(row.getByRole("link").first()).toBeFocused();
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
    const row = rowOf(page, "Bulk claim 084");
    await expect(row).toContainText("Document only");

    if (failedExpansion) {
      fail = true;
      await view.getByRole("button", { name: "Show all 95" }).click();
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
  const rows = view.locator("[data-row]:visible");
  await expect(rows).toHaveCount(40);
  await expect(rows.first()).toContainText(/Document only|Missing source/);

  // Opening a named comparison on the large list reads only the compared pair.
  const batchesBeforeCompare = readNodeBatches.length;
  await page.goto(
    list("assertion", {
      compare: "assertions/bulk-002.md",
      with: "assertions/bulk-001.md",
      mode: "compare",
    }),
  );
  await expect(view.getByRole("group", { name: "Earlier and later claim" })).toBeVisible();

  for (const name of ["Bulk claim 001", "Bulk claim 002"])
    await expect(view.getByRole("heading", { name })).toBeVisible();
  const compareRefs = readNodeBatches.slice(batchesBeforeCompare).flat();
  expect(new Set(compareRefs).size).toBeLessThanOrEqual(2);
  expect(errors).toEqual([]);
});
