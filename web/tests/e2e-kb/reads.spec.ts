import { type Page, expect, test } from "@playwright/test";

import { HOME, area, consoleErrors, content, leaf, record, row, tab } from "./kb";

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
  await expect(view.getByRole("heading", { name: "Rule never checked 2" })).toBeVisible();
  // The drift read has settled once the answer counts it and its records are listed.
  await expect(view.getByText(/1 record is out of step/)).toBeVisible();
  await expect(view.getByRole("heading", { name: "No sync date to compare 1" })).toBeVisible();

  expect(queries.filter((query) => query.includes("graphSyncedAt"))).toHaveLength(1);
  expect(queries.filter(readsClaimBodies)).toEqual([]);

  // The coverage tab and its count come from the snapshot already read, not a second model read.
  await tab(page, "Invariant coverage 2").click();
  await expect(view.getByRole("table", { name: "Invariant coverage" })).toBeVisible();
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
  await expect(view.getByRole("heading", { name: "Open questions and gaps 2" })).toBeVisible();
  const tensions = row(page, "Tensions");

  await expect(tensions).toContainText("3 open");
  expect(queries.filter(readsClaims)).toHaveLength(1);
  expect(queries.filter(readsProse)).toEqual([]);

  // The count shown here is the count the list it opens shows.
  await tensions.getByRole("button", { name: "Tensions" }).click();
  await leaf(page).getByRole("link", { name: "Open in Decisions" }).click();
  await expect(tab(page, /^Tensions & conflicts/)).toContainText("3");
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
    await expect(view.getByRole("definition").filter({ hasText: "Order Intake" })).toBeVisible();
    await expect(view.getByRole("heading", { name: "Where it comes from 1" })).toBeVisible();
  } finally {
    release();
  }

  await expect(row(page, "Audit Notes")).toContainText("No passage recorded");
  await leaf(page).getByRole("link", { name: "Open in source", exact: true }).click();
  await expect(view.getByRole("heading", { name: "Audit Notes", level: 1 })).toBeVisible();
  // The source page opens on the claim the reader came from, not on the whole text.
  await expect(leaf(page)).toContainText(
    "This source does not link to the claim, and no passage is recorded.",
  );
  expect(queries.some((query) => query.includes("query SourceCiters"))).toBe(false);

  await view.getByRole("button", { name: "The original text" }).click();
  await expect(
    leaf(page).getByRole("region", { name: "Cite it as a whole" }).getByRole("listitem"),
  ).toHaveCount(1);
  expect(queries.some((query) => query.includes("query SourceCiters"))).toBe(true);
  expect(queries.filter(readsClaimBodies)).toEqual([]);
});

test("a source whose citations fail keeps its place, and Retry reads its topics", async ({
  page,
}) => {
  let fail = true;

  await page.route("**/api/v1/graphql", (route) =>
    fail && route.request().postData()?.includes("on Source { path linkingAssertions")
      ? route.fulfill({ json: { data: null, errors: [{ message: "Simulated outage" }] } })
      : route.fallback(),
  );
  await page.goto(record("sources/audit-notes.md"));
  await row(page, "Where it sits").getByRole("button").click();
  const topics = leaf(page).getByRole("region", { name: "Where it sits on the topic map" });

  await expect(topics).toContainText("Could not load the claims that cite it", {
    timeout: 15000,
  });
  await expect(leaf(page)).toContainText("1 dated source");
  await expect(content(page).getByText("No claim cites this source.")).toHaveCount(0);

  fail = false;
  await topics.getByRole("button", { name: "Retry" }).click();
  await expect(topics).toContainText("Order Intake");
});
