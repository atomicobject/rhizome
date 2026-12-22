import { expect, test, type Page } from "@playwright/test";
import { HOME, area, content, leaf, overflows, row, tab } from "./kb";

test("Home browses filed and unfiled topics without fetching the visual outline or decision details", async ({
  page,
}) => {
  const reads: string[] = [];
  page.on("request", (request) => {
    if (request.url().includes("/graphql") && request.method() === "POST")
      reads.push(request.postDataJSON().query);
  });
  await page.goto(HOME);
  const view = content(page);
  const sidebar = page.getByRole("navigation", { name: "Knowledge Base", exact: true });
  await expect(sidebar.getByRole("button").first()).toHaveAccessibleName("Explore");
  await expect(sidebar.getByText("Experimental")).toHaveCount(0);
  await expect(view.getByRole("heading", { name: "Orders 1", exact: true })).toBeVisible();
  await expect(view.getByRole("heading", { name: "Intake 1", exact: true })).toBeVisible();
  await expect(row(page, "Order Intake")).toContainText(
    "Intake pipeline across web UI and MCP server",
  );
  expect(reads.some((q) => q.includes("area(first:"))).toBe(true);
  expect(reads.join(" ")).not.toMatch(/groupCounts|\bcontent\b|\bnodes\s*\(|\bkbItem\b/);
  const firstReads = reads.length;
  // A topic opens beside the list with its claims by kind.
  await row(page, "Order Intake").getByRole("link", { name: "Order Intake" }).click();
  await expect(leaf(page).getByRole("link", { name: /Failed MCP retries/ })).toBeVisible();
  // Topics filed under no area have their own band, with no board to open.
  await expect(view.getByRole("heading", { name: "Other topics 1", exact: true })).toBeVisible();
  await expect(row(page, "Account")).toContainText("Billing account owning intake orders");
  await expect(view.getByRole("link", { name: "Open in Boards" })).toHaveCount(1);
  await view.getByRole("searchbox", { name: "Find a topic" }).fill("pipeline");
  await expect(view.getByRole("heading", { name: "Orders 1", exact: true })).toBeVisible();
  await expect(row(page, "Account")).toHaveCount(0);
  expect(reads.length).toBe(firstReads);
  expect(await overflows(page)).toBe(false);
  await view.getByRole("link", { name: "Open in Boards" }).click();
  await expect(tab(page, "Boards")).toHaveAttribute("aria-selected", "true");
  await expect(page).toHaveURL(/board=a%3Aareas%2Forders.md/i);
  await tab(page, "Atlas").click();
  await expect(page).toHaveURL(/area=areas%2Forders.md/i);
  await expect(view.locator(".atlas-head")).toContainText("Orders");
  await page.goBack();
  await expect(tab(page, "Boards")).toHaveAttribute("aria-selected", "true");
});

test("the four standalone canvas URLs still open", async ({ page }) => {
  for (const [id, selector] of Object.entries({
    boards: ".kbb-page",
    atlas: ".atlas",
    strata: ".st-page",
    structure: ".ks-page",
  })) {
    await page.goto(area(id));
    await expect(content(page).locator(selector)).toBeVisible();
  }
});

test("legacy decision filters on Home open Decision check with the original search", async ({
  page,
}) => {
  const view = content(page);
  await page.goto(`${HOME}?presentation=kb.reader`);
  await expect(view.getByRole("searchbox", { name: "Find a topic" })).toBeVisible();

  for (const query of [
    "find=retries",
    "concept=concepts%2Forder-intake.md",
    "find=retries&concept=concepts%2Forder-intake.md",
  ]) {
    await page.goto(`${HOME}?${query}`);
    await expect(view.getByRole("table", { name: "Decisions found" })).toBeVisible();
    await expect(page).toHaveURL(/presentation=kb\.home/);

    if (query.includes("find="))
      await expect(view.getByRole("searchbox", { name: "Find a decision by name" })).toHaveValue(
        "retries",
      );

    if (query.includes("concept="))
      await expect(view.getByRole("button", { name: "Remove the topic" })).toBeVisible();
    await page.goBack();
    await expect(view.getByRole("searchbox", { name: "Find a topic" })).toBeVisible();
  }
});

test("Explore shows Boards totals and latest source without repeating the title", async ({
  page,
}) => {
  await page.goto(area("explore"));
  const view = content(page);
  await expect(view.getByText(/2 topics · 1 claim · 1 source · Latest source Dec 1/)).toBeVisible();
  await expect(view.getByRole("heading", { name: "Boards" })).toHaveCount(0);
});

test("a Strata area selected with the keyboard carries into Boards", async ({ page }) => {
  await page.goto(area("explore", { mode: "strata" }));
  const view = content(page);
  const orders = view.getByRole("button", { name: "Select Orders" });
  await expect(orders).toBeVisible();
  await orders.press("Space");
  await expect(orders).toHaveAttribute("aria-pressed", "true");
  await orders.press("Enter");
  await expect(orders).toHaveAttribute("aria-pressed", "false");
  await orders.press("Enter");
  await expect(orders).toHaveAttribute("aria-pressed", "true");
  await tab(page, "Boards").click();
  await expect(view.getByRole("navigation", { name: "Board path" })).toContainText("Orders");
});

test("Back in Strata restores the previous area after zooming a different band", async ({
  page,
}) => {
  // Give each of the fixture's two areas its own top-level band.
  await page.route("**/api/v1/graphql", async (route) => {
    if (!route.request().postDataJSON().query.includes("area(first:")) return route.continue();
    const response = await route.fetch();
    const json = await response.json();

    for (const row of json.data.area) row.parent = null;
    await route.fulfill({ response, json });
  });
  await page.goto(area("explore", { mode: "strata", area: "areas/orders.md" }));
  const view = content(page);
  const river = view.getByRole("img", { name: /River of/ });
  await expect(river).toHaveAccessibleName(/River of 2 bands/);
  await river.locator('[data-band="areas/intake.md"]').dispatchEvent("click");
  await expect(page).toHaveURL(/area=areas%2Fintake.md/i);
  await expect(river).toHaveAccessibleName(/River of 1 band/);
  await page.goBack();
  await expect(page).toHaveURL(/area=areas%2Forders.md/i);
  await expect(river).toHaveAccessibleName(/River of 2 bands/);
  await expect(view.getByRole("button", { name: "Select Orders" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
});

test("Back and Forward restore a Strata zoom into an area folded into Other", async ({ page }) => {
  // Give nine areas more claims than Orders and widen the timeline beyond its source.
  await page.route("**/api/v1/graphql", async (route) => {
    const { query } = route.request().postDataJSON();

    if (!/area\(first:|homeWeeks|src: source\(/.test(query)) return route.continue();
    const response = await route.fetch();
    const json = await response.json();

    for (let i = 1; i <= 9; i++) {
      const path = `areas/area-${i}.md`;
      json.data.area?.push({ path, title: `Area ${i}`, content: "" });
      json.data.homeWeeks?.groups.push({ values: [[path], ["2026-11-02"]], count: 2 });
    }

    json.data.src?.push({ path: "sources/early.md", title: "Early", recordedDate: "2026-11-01" });
    await route.fulfill({ response, json });
  });
  await page.goto(area("explore", { mode: "strata" }));
  const view = content(page);
  const river = view.getByRole("img", { name: /River of/ });
  const orders = view.getByRole("button", { name: "Select Orders" });
  await expect(river).toHaveAccessibleName(/River of 9 bands/);
  await expect(orders).toHaveCount(0);
  await view.getByRole("button", { name: /Other areas .*expand/ }).click();
  await river.locator('[data-band="areas/orders.md"]').dispatchEvent("click");
  await expect(page).toHaveURL(
    ({ searchParams }) =>
      searchParams.get("focus") === "areas/orders.md" &&
      searchParams.has("from") &&
      searchParams.has("to"),
  );
  const zoomed = page.url();

  const expectOrdersZoom = async () => {
    await expect(page).toHaveURL(zoomed);
    await expect(river).toHaveAccessibleName(/River of 1 band /);
    await expect(orders).toHaveAttribute("aria-pressed", "true");
  };

  await tab(page, "Boards").click();
  await expect(view.getByRole("navigation", { name: "Board path" })).toContainText("Orders");
  await page.goBack();
  await expectOrdersZoom();
  await page.goBack();
  await expect(river).toHaveAccessibleName(/River of 9 bands/);
  await page.goForward();
  await expectOrdersZoom();
});

test("Back in Strata restores the full river after zooming a subarea's own band", async ({
  page,
}) => {
  await page.goto(area("explore", { mode: "strata", area: "areas/intake.md" }));
  const view = content(page);

  const current = view
    .getByRole("navigation", { name: "Time window" })
    .locator('[aria-current="location"]');

  await expect(current).toHaveText("All time");
  await view
    .getByRole("img", { name: /River of/ })
    .locator('[data-band="areas/orders.md"]')
    .dispatchEvent("click");
  await expect(page).toHaveURL(/area=areas%2Forders.md/i);
  await expect(current).toHaveText("Orders");
  await page.goBack();
  await expect(page).toHaveURL(/area=areas%2Fintake.md/i);
  await expect(current).toHaveText("All time");
  await expect(view.getByRole("button", { name: "Select Orders" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
});

for (const [place, kind, path] of [
  ["subarea", "area", "areas/intake.md"],
  ["topic", "concept", "concepts/order-intake.md"],
]) {
  test(`Back in Strata restores the ${place} and full river after an animated band zoom`, async ({
    page,
  }) => {
    await page.clock.install();
    // Widen the timeline beyond Orders and give the river a second band.
    await page.route("**/api/v1/graphql", async (route) => {
      const { query } = route.request().postDataJSON();

      if (!query.includes("area(first:") && !query.includes("src: source("))
        return route.continue();
      const response = await route.fetch();
      const json = await response.json();
      json.data.area?.push({ path: "areas/billing.md", title: "Billing", content: "" });
      json.data.src?.push({ path: "sources/early.md", title: "Early", recordedDate: "2026-11-01" });
      await route.fulfill({ response, json });
    });
    await page.goto(area("explore", { mode: "strata", [kind]: path }));
    const view = content(page);
    const river = view.getByRole("img", { name: /River of/ });
    const orders = view.getByRole("button", { name: "Select Orders" });
    const zoomOut = view.getByRole("button", { name: "Zoom out" });
    await expect(river).toHaveAccessibleName(/River of 2 bands/);
    await expect(orders).toHaveAttribute("aria-pressed", "true");
    const before = page.url();

    await river.locator('[data-band="areas/orders.md"]').dispatchEvent("click");
    await page.clock.runFor(500);
    await expect(page).toHaveURL(
      ({ searchParams }) =>
        searchParams.get("area") === "areas/orders.md" &&
        !searchParams.has("concept") &&
        searchParams.has("from") &&
        searchParams.has("to"),
    );
    await expect(zoomOut).toBeEnabled();
    await expect(river).toHaveAccessibleName(/River of 1 band/);
    await page.goBack();
    await expect(page).toHaveURL(before);
    await expect(river).toHaveAccessibleName(/River of 2 bands/);
    await expect(orders).toHaveAttribute("aria-pressed", "true");
    await expect(zoomOut).toBeDisabled();
  });
}

async function openProductBoard(page: Page) {
  await page.route("**/api/v1/graphql", async (route) => {
    if (!route.request().postDataJSON().query.includes("area(first:")) return route.continue();
    const response = await route.fetch();
    const json = await response.json();

    for (const topic of json.data.concept)
      topic.products = [topic.name === "Order Intake" ? "shop" : "billing"];

    for (const row of json.data.area) for (const topic of row.concepts) topic.products = ["shop"];
    await route.fulfill({ response, json });
  });
  await page.goto(area("explore", { board: "a:areas/intake.md>c:concepts/order-intake.md" }));
  const view = content(page);
  const path = view.getByRole("navigation", { name: "Board path" });
  await expect(path).toContainText("Order Intake");

  return { view, path };
}

test("Atlas follows the shared board when a product filter excludes its topic", async ({
  page,
}) => {
  const { view, path } = await openProductBoard(page);
  await view.getByRole("combobox", { name: "Product" }).selectOption("billing");
  await expect(path.getByText("Intake", { exact: true })).toHaveAttribute(
    "aria-current",
    "location",
  );
  await tab(page, "Atlas").click();
  await expect(page).toHaveURL(/area=areas%2Fintake.md/i);
  await expect(page).toHaveURL(/product=billing/);
  await expect(view.locator(".atlas-head")).toContainText("Intake");
});

test("switching to Atlas while the product outline loads leaves the excluded topic behind", async ({
  page,
}) => {
  const { view, path } = await openProductBoard(page);
  let release!: () => void;

  const pending = new Promise<void>((resolve) => {
    release = resolve;
  });

  await page.route("**/api/v1/graphql", async (route) => {
    if (route.request().postDataJSON().query.includes("area(first:")) await pending;
    await route.fallback();
  });
  await view.getByRole("combobox", { name: "Product" }).selectOption("billing");
  await expect(path).toHaveCount(0);
  await tab(page, "Atlas").click();
  release();
  await expect(page).toHaveURL(/mode=atlas/);
  await expect(page).toHaveURL(/product=billing/);
  await expect(page).not.toHaveURL(/concept=/);
  await expect(page).toHaveURL(/area=areas%2Fintake.md/i);
  await expect(view.locator(".atlas-head")).toContainText("Intake");
});
