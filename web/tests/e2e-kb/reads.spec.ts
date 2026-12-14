import { type Page, expect, test } from "@playwright/test";

import { HOME, area, consoleErrors, content, record } from "./kb";

/** The text of every GraphQL query the page and its frames send. */
function graphqlQueries(page: Page) {
  const queries: string[] = [];

  page.on("request", (request) => {
    if (request.method() !== "POST" || !request.url().includes("/api/v1/graphql")) return;

    const body: { query?: string } | null = request.postDataJSON();

    queries.push(body?.query ?? "");
  });

  return queries;
}

/** A whole-KB claim read that also selects bodies. */
const readsClaimBodies = (query: string) =>
  query.includes("assertion(first: 5000) {") && /\bcontent\b/.test(query);

test("Curation opens on Gaps & drift from the model snapshot and a body-free drift read", async ({
  page,
}) => {
  const errors = consoleErrors(page);
  const queries = graphqlQueries(page);
  const view = content(page);

  await page.goto(area("curation"));
  await expect(view.getByRole("region", { name: /^Computed checks/ })).toBeVisible();
  // The drift read has settled once it shows a group or says there is none.
  await expect(
    view
      .getByText(
        /No drift in the records read|Knowledge updated since sync|Sync date unknown|Dangling declared references|Missing Sources links|Superseded, expired, or archived/,
      )
      .first(),
  ).toBeVisible();

  expect(queries.filter((query) => query.includes("graphSyncedAt"))).toHaveLength(1);
  expect(queries.filter(readsClaimBodies)).toEqual([]);

  // The coverage tab and its count come from the snapshot already read, not a second model read.
  const coverageTab = view.getByRole("tab", { name: /^Invariant coverage/ });

  await coverageTab.click();
  await expect(view.locator("table.sm-table")).toBeVisible();
  expect(queries.filter((query) => query.includes("components: kbItem("))).toEqual([]);
  expect(queries.filter((query) => query.includes("kbAttribute(first:"))).toHaveLength(1);

  expect(errors).toEqual([]);
});

test("Decision check and native tensions skip unrelated question and decision prose", async ({
  page,
}) => {
  const errors = consoleErrors(page);
  const queries = graphqlQueries(page);
  const view = content(page);

  const readsProse = (query: string) =>
    /\bassertion\s*\([^)]*\)\s*\{[^}]*\bcontent\b|on Assertion\s*\{[^}]*\bcontent\b/.test(query);

  const readsClaims = (query: string) => query.includes("all: assertion(first: 5000)");

  await page.goto(HOME);
  await page.getByRole("button", { name: "Decision check", exact: true }).click();
  const openWork = view.getByRole("region", { name: "Open questions and gaps" });

  await expect(openWork.getByRole("link", { name: "Tensions: 3" })).toBeVisible();
  expect(queries.filter(readsClaims)).toHaveLength(1);
  expect(queries.filter(readsProse)).toEqual([]);

  // The count shown here is the count the list it opens shows.
  await openWork.getByRole("link", { name: "Tensions: 3" }).click();
  await expect(view.getByRole("tab", { name: /^Tensions & conflicts/ })).toContainText("3");
  expect(queries.filter(readsProse)).toEqual([]);

  expect(errors).toEqual([]);
});

test("the opened claim leads to its source and loads margin citations on request", async ({
  page,
}) => {
  const queries = graphqlQueries(page);
  const view = content(page);

  let release!: () => void;

  const inventory = new Promise<void>((resolve) => {
    release = resolve;
  });

  await page.route("**/*graphql*", async (route) => {
    if (route.request().postData()?.includes("mapOfContent(first:")) await inventory;
    await route.continue();
  });

  try {
    await page.goto(record("assertions/mcp-retries-need-dlq.md"), { waitUntil: "commit" });
    await expect(view.getByText("Observed failures", { exact: false })).toBeVisible();
    await expect(view.locator(".akr-concepts")).toContainText("Order Intake");
    await expect(view.getByRole("heading", { name: /Origin citation/ })).toBeVisible();
  } finally {
    release();
  }

  await expect(view.getByText("History", { exact: true })).toBeVisible();
  await view.getByRole("link", { name: "Open in source", exact: true }).click();
  await expect(view.getByText("Source facts", { exact: true })).toBeVisible();
  await expect(view.getByText("This source does not link to the assertion.")).toBeVisible();
  expect(queries.some((query) => query.includes("query SourceCiters"))).toBe(false);

  await view.getByRole("button", { name: "Load source text" }).click();
  await expect(view.getByRole("region", { name: /Document-only citers/ })).toContainText(
    "origin citation",
  );
  expect(queries.some((query) => query.includes("query SourceCiters"))).toBe(true);
  expect(queries.filter(readsClaimBodies)).toEqual([]);
});
