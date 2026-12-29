import type { Page } from "@playwright/test";
import { expect, test } from "./fixtures";

test.beforeEach(async ({ page }) => {
  await page.route("**/api/v1/search?*", async (route) => {
    const url = new URL(route.request().url());
    const query = url.searchParams.get("q") || "";
    const continuation = url.searchParams.get("continuationToken");
    const scope = url.searchParams.get("scope");
    const noteType = url.searchParams.get("noteType");
    const folder = url.searchParams.get("folder");

    if (query === "second search") {
      await route.fulfill({
        json: {
          count: 1,
          total: 1,
          matches: [
            {
              type: "note",
              path: "notes/product-brief.md",
              title: "Product Brief",
              snippetStatus: "available",
              snippet: "Second search evidence remains independent.",
            },
          ],
          lanes: [],
          warnings: [],
        },
      });

      return;
    }

    if (continuation) {
      await route.fulfill({
        json: {
          count: 1,
          total: 2,
          matches: [
            {
              type: "code",
              path: "src/todoapp/main.py",
              title: "main",
              startLine: 4,
              snippetStatus: "available",
              snippet: "def main():",
            },
          ],
          lanes: [],
          warnings: [],
        },
      });

      return;
    }

    await route.fulfill({
      json: {
        count: 1,
        total: 2,
        continuationToken: "page-two",
        targetStatus: "inferred_path",
        confidence: { level: "high", reason: "exact title match" },
        matches: [
          {
            type: "note",
            path: "notes/specs/search-rewrite.md",
            title: "Search Rewrite",
            noteType: noteType || "Spec",
            snippetStatus: "available",
            snippet: "Stable `typed retrieval` preserves ranked search evidence.",
            nodeRef: { notePath: "notes/specs/search-rewrite.md", kind: "note" },
          },
        ],
        lanes: [],
        warnings:
          scope === "notes" || noteType || folder
            ? [{ code: "scope_filter_applied", message: "Search scope was restricted." }]
            : [],
      },
    });
  });
});

const openFilter = (page: Page) => page.getByRole("button", { name: /^Filter/ }).click();

test("uses the indexed backend for search, filtering, pagination, and source opening", async ({
  page,
}) => {
  await page.unroute("**/api/v1/search?*");

  const firstResponse = await page.request.get("/api/v1/search?q=task&limit=1");
  expect(firstResponse.ok()).toBeTruthy();
  const first = await firstResponse.json();
  expect(first.matches).toHaveLength(1);
  expect(first.continuationToken).toBeTruthy();
  expect(first).toHaveProperty("count");
  expect(first.offset).toBeUndefined();

  const secondResponse = await page.request.get(
    `/api/v1/search?q=task&limit=1&continuationToken=${encodeURIComponent(first.continuationToken)}`,
  );

  expect(secondResponse.ok()).toBeTruthy();
  const second = await secondResponse.json();
  expect(second.matches).toHaveLength(1);
  expect(second.matches[0].path).not.toBe(first.matches[0].path);

  await page.goto("/notes?search=stable+typed+retrieval");
  const result = page.getByRole("button", { name: "Stable typed retrieval", exact: true });
  await expect(result).toBeVisible();
  await expect(page.getByLabel("Search status")).toBeVisible();
  await expect(page.getByLabel("Search status")).toContainText(/\d+ results? in notes and code/);

  const filteredRequest = page.waitForRequest(
    (request) =>
      request.url().includes("/api/v1/search?") &&
      request.url().includes("scope=notes") &&
      request.url().includes("noteType=Spec"),
  );

  await openFilter(page);
  await page.getByLabel("Search note type").selectOption("Spec");
  await filteredRequest;
  await page.keyboard.press("Escape");
  await expect(result).toBeVisible();

  await result.click();
  await page
    .getByRole("article")
    .getByRole("button", { name: /^Open note/ })
    .click();
  await expect(page).toHaveURL(/note=notes%2Fspecs%2Fsearch-rewrite\.md/);
  await expect(page.getByRole("tab", { name: "Search Rewrite", exact: true })).toBeVisible();
  await expect(page.locator(".rz-leaf-title:visible")).toHaveText("Stable typed retrieval");
});

test("a reload keeps the chosen result open", async ({ page }) => {
  await page.unroute("**/api/v1/search?*");
  await page.goto("/notes?search=task");
  const results = page.getByRole("table", { name: "Search results" }).locator("[data-row]");
  const title = page.locator(".search-workspace .rz-leaf-title");
  await expect(title).not.toBeEmpty();
  const first = await title.textContent();
  await results.nth(1).getByRole("button").first().click();
  await expect(title).not.toHaveText(first ?? "");
  const chosen = (await title.textContent()) ?? "";

  await page.reload();
  await expect(title).toHaveText(chosen);
});

test("searches from shared chrome in a full-width page", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto("/explorer");

  const search = page.getByRole("searchbox", { name: "Search this project" });
  await search.fill("typed retrieval");
  await search.press("Enter");

  await expect(page).toHaveURL(/\/notes\?search=typed\+retrieval/);
  await expect(page.getByRole("heading", { name: "Search results" })).toBeVisible();
  await expect(
    page.getByLabel("Search results for typed retrieval").getByText("for “typed retrieval”", {
      exact: true,
    }),
  ).toBeVisible();
  await expect(page.getByLabel("Search status")).toContainText("High confidence");
  // The sidebar stays where the user left it (SPEC-0128).
  await expect(page.locator(".notes-left-rail")).toBeVisible();
  await expect(page.getByRole("complementary", { name: "Note context" })).toBeHidden();
  await expect(page.getByPlaceholder("Search notes...")).toHaveCount(0);
  await expect(page.getByPlaceholder("Filter notes...")).toHaveCount(0);
  await expect
    .poll(() => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth))
    .toBe(0);
  // The page fills the pane: the list from its left edge, the open result to its right.
  const workspace = await page.locator(".search-workspace").boundingBox();
  const header = await page.locator(".search-workspace .view-header").boundingBox();
  const list = await page.locator(".search-workspace .rz-sheet").boundingBox();
  const leaf = page.getByRole("article");
  const pane = await leaf.boundingBox();
  expect(header?.width).toBe(workspace?.width);
  expect(list?.x).toBe(workspace?.x);
  expect(pane!.x).toBeCloseTo(list!.x + list!.width, 0);
  expect(pane!.x + pane!.width).toBeCloseTo(workspace!.x + workspace!.width, 0);
  // The match shows in the open result, its inline code set in the running text.
  const inlineCode = leaf.locator(".rz-leaf-lead code").first();
  await expect(inlineCode.locator("mark").first()).toHaveCSS("font-weight", "650");

  const filteredRequestPromise = page.waitForRequest(
    (request) =>
      request.url().includes("/api/v1/search?") && request.url().includes("noteType=Spec"),
  );

  await openFilter(page);
  await page.getByLabel("Search note type").selectOption("Spec");
  await expect(page).toHaveURL(/scope=notes/);
  await expect(page).toHaveURL(/noteType=Spec/);
  const searchTabID = new URL(page.url()).searchParams.get("searchTab");
  expect(searchTabID).toMatch(/^search-tab:\d+$/);
  const filteredRequest = await filteredRequestPromise;
  expect(new URL(filteredRequest.url()).searchParams.get("scope")).toBe("notes");

  await page.goBack();
  await expect(page.getByRole("tab", { name: "All" })).toHaveAttribute("aria-selected", "true");
  await expect(page.getByRole("button", { name: "Filter", exact: true })).toBeVisible();
  // A search is a page under the page header: no tab strip without a note tab.
  await expect(page.getByRole("tablist", { name: "Open notes" })).toBeHidden();
  expect(new URL(page.url()).searchParams.get("searchTab")).toBe(searchTabID);

  // The next page is read as the end of the list comes into view.
  const main = page.getByRole("button", { name: "main", exact: true });
  await expect(main).toBeVisible();
  await expect(main).toHaveCSS("font-size", "14px");
  await expect(main.locator("code")).toHaveCSS("font-family", /JetBrains Mono/);
  await main.click();
  await expect(leaf).toContainText("src/todoapp/main.py:4");
  await expect(leaf.locator("pre")).toContainText("from todoapp.services.tasks import add_task");
  await leaf.getByRole("button", { name: /^Open source/ }).click();
  await expect(page).toHaveURL(/\/explorer\?file=src%2Ftodoapp%2Fmain.py&line=4/);
  await expect(page.locator('[data-line="4"]')).toHaveAttribute("aria-current", "location");

  await page.goBack();
  await expect(page.getByRole("button", { name: "main", exact: true })).toBeVisible();
  expect(new URL(page.url()).searchParams.get("searchTab")).toBe(searchTabID);

  // A sidebar collection replaces the search page; Back brings the search again.
  await page.getByRole("button", { name: "Expand Other" }).click();
  const specRow = page.getByRole("button", { name: /^Spec \(1\)/ });
  await specRow.click();
  await expect(specRow).toHaveAttribute("aria-current", "page");
  await expect(page.getByRole("heading", { name: "Search results" })).toBeHidden();
  await page.goBack();
  await expect(page.getByRole("heading", { name: "Search results" })).toBeVisible();
  await expect(page.getByRole("button", { name: "main", exact: true })).toBeVisible();

  await page.setViewportSize({ width: 1440, height: 900 });
  // The sidebar stays where the user left it (SPEC-0128).
  await expect(page.locator(".notes-left-rail")).toBeVisible();
  await expect(page.getByRole("complementary", { name: "Note context" })).toBeHidden();
  await expect
    .poll(() => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth))
    .toBe(0);
});

test("scrolls smoothly after returning to search and restores its position on reload", async ({
  page,
}) => {
  await page.route("**/api/v1/search?*", (route) =>
    route.fulfill({
      json: {
        count: 40,
        matches: Array.from({ length: 40 }, (_, index) => ({
          type: "note",
          path: `notes/result-${index}.md`,
          title: `Result ${index}`,
          snippetStatus: "available",
          snippet: "Search scrolling regression evidence.",
        })),
      },
    }),
  );
  await page.goto("/notes?search=scrolling");
  const results = page.getByRole("main", { name: "Search results for scrolling" });
  await expect(results.getByRole("button", { name: "Result 39", exact: true })).toBeAttached();
  const list = results.locator(".rz-sheet");
  const top = () => list.evaluate((element) => element.scrollTop);

  // Leaving an unchanged filter does not reset the position.
  await openFilter(page);
  await page.getByLabel("Search folder").press("Enter");
  await page.keyboard.press("Escape");
  await list.hover();
  await page.mouse.wheel(0, 400);
  await expect.poll(top).toBeGreaterThan(300);
  const saved = await top();

  // Opening a result keeps the search as the page behind the note tab. The result is already
  // in view, so the click opens it from the saved position instead of scrolling the list first.
  const opened = results.getByRole("button", { name: "Result 12", exact: true });
  await expect(opened).toBeInViewport({ ratio: 1 });
  await opened.click({ scroll: "none" });
  await results
    .getByRole("article")
    .getByRole("button", { name: /^Open note/ })
    .click();
  const tabs = page.getByRole("tablist", { name: "Open notes" });
  await expect(tabs.getByRole("tab")).toHaveCount(2);
  await tabs.getByRole("tab", { name: /scrolling/i }).click();
  await expect.poll(top).toBe(saved);
  await list.hover();
  await page.mouse.wheel(0, 400);
  await expect.poll(top).toBeGreaterThan(saved + 300);
  const advanced = await top();
  await page.reload();
  // Browser scroll anchoring may adjust slightly as the reloaded header settles.
  await expect.poll(async () => Math.abs((await top()) - advanced)).toBeLessThan(16);
});

test("replaces the search page with a new search and restores it after reload", async ({
  page,
}) => {
  await page.goto("/notes?search=typed+retrieval");
  const tabs = page.getByRole("tablist", { name: "Open notes" });
  await expect(page.getByRole("button", { name: "Search Rewrite" })).toBeVisible();
  await expect(tabs).toBeHidden();

  const search = page.getByRole("searchbox", { name: "Search this project" });
  await search.fill("second search");
  await search.press("Enter");
  await expect(page).toHaveURL(/search=second\+search/);
  await expect(page.getByLabel("Search results for second search")).toBeVisible();
  await expect(tabs).toBeHidden();

  await page.goBack();
  await expect(page.getByRole("button", { name: "Search Rewrite" })).toBeVisible();
  await page.reload();
  await expect(page.getByRole("button", { name: "Search Rewrite" })).toBeVisible();
  await expect(tabs).toBeHidden();
});

test("keeps root-only folder filters out of ranked search while preserving root folder listings", async ({
  page,
  request,
}) => {
  // The backend contract stays strict: literal "/" is rejected as non-vault-relative.
  const bad = await request.get("/api/v1/search?q=typed+retrieval&folder=%2F");
  expect(bad.status()).toBe(400);
  expect(await bad.text()).toContain("pathPrefix must be vault-relative");

  const searchRequests: string[] = [];
  page.on("request", (req) => {
    if (req.url().includes("/api/v1/search?")) searchRequests.push(req.url());
  });

  await page.goto("/notes?search=typed+retrieval&folder=notes");
  await expect(page.getByRole("button", { name: "Search Rewrite" })).toBeVisible();
  const initialCount = searchRequests.length;

  await openFilter(page);
  const folder = page.getByLabel("Search folder");
  await expect(folder).toHaveValue("notes");

  for (const invalid of ["/", "///"]) {
    await folder.fill(invalid);
    await folder.press("Enter");
    await expect(folder).toHaveValue("notes");
  }

  expect(new URL(page.url()).searchParams.get("folder")).toBe("notes");
  expect(searchRequests).toHaveLength(initialCount);
  await expect(page.getByRole("button", { name: "Search Rewrite" })).toBeVisible();

  // Root-only folder listing remains reachable without a ranked search input.
  await page.goto("/notes?search=&folder=%2F");
  await expect(page.getByRole("heading", { name: "Notes in /" })).toBeVisible();
  await expect(page.getByRole("searchbox", { name: "Search this folder" })).toHaveCount(0);
});

test("keeps the right pane's tabs fixed, with the page's outline and not its name", async ({
  page,
}) => {
  await page.goto("/notes?note=notes%2Fspecs%2Fsearch-rewrite.md");
  await expect(page.getByRole("tab", { name: "Search Rewrite", exact: true })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  const contextTabs = page.getByRole("tablist", { name: "Right pane" });
  const expand = page.getByRole("button", { name: "Show right pane" });

  if (!(await contextTabs.isVisible())) {
    await expect(expand).toBeEnabled();
    await expand.click();
  }

  await expect(contextTabs).toBeVisible();
  const top = async () => contextTabs.evaluate((element) => element.getBoundingClientRect().top);
  const initialTop = await top();

  await contextTabs.getByRole("tab", { name: "Info", exact: true }).click();
  await expect.poll(top).toBe(initialTop);
  const context = page.getByRole("complementary", { name: "Note context" });
  await expect(context.getByRole("heading", { name: /^On this page/ })).toBeVisible();
  await expect(context.getByText("Search Rewrite", { exact: true })).toHaveCount(0);
  await expect(context.getByRole("button", { name: "Requirements", exact: true })).toBeVisible();

  await contextTabs.getByRole("tab", { name: "Graph", exact: true }).click();
  await expect.poll(top).toBe(initialTop);
  await expect(context.getByRole("heading", { name: "Search Rewrite", exact: true })).toHaveCount(
    0,
  );
});

test("selects, restores, and opens same-path code results and legacy deep links on the real line", async ({
  page,
  request,
}) => {
  // Real indexed backend path: an unambiguous legacy path#fqn deep link resolves to the anchored
  // symbol and opens the exact line in Explorer.
  await page.unroute("**/api/v1/search?*");
  const live = await request.get("/api/v1/search?q=add_task&scope=code");
  expect(live.ok()).toBeTruthy();
  const liveBody = await live.json();

  const liveHit = liveBody.matches?.find(
    (match: { path?: string; symbol?: string }) =>
      match.path === "src/todoapp/services/tasks.py" && match.symbol === "add_task",
  );

  expect(liveHit?.startLine).toBeGreaterThan(1);

  const legacyRecord = `${liveHit.path}#${liveHit.fqn || ""}`;
  await page.goto(`/notes?search=add_task&scope=code&record=${encodeURIComponent(legacyRecord)}`);
  const leaf = page.getByRole("article");
  await expect(leaf).toContainText(`src/todoapp/services/tasks.py:${liveHit.startLine}`);
  await expect(leaf.locator("pre")).toContainText("def add_task(");
  await leaf.getByRole("button", { name: /^Open source/ }).click();
  await expect(page).toHaveURL(
    new RegExp(`/explorer\\?file=src%2Ftodoapp%2Fservices%2Ftasks\\.py&line=${liveHit.startLine}`),
  );
  await expect(page.locator(`[data-line="${liveHit.startLine}"]`)).toHaveAttribute(
    "aria-current",
    "location",
  );

  // Same-path code matches with missing FQN stay distinct across selection, reordered reload,
  // and Open source against the real /api/v1/files/view endpoint.
  let requests = 0;

  const samePath = [
    {
      type: "code",
      path: "src/todoapp/services/tasks.py",
      title: "tasks.py",
      symbol: "tasks.py",
      kind: "module",
      fqn: "",
      anchorID: "anc-tasks-module",
      startLine: 1,
      endLine: 1,
      score: 0.9,
    },
    {
      type: "code",
      path: "src/todoapp/services/tasks.py",
      title: "complete_task",
      symbol: "complete_task",
      kind: "function",
      fqn: "",
      anchorID: "anc-tasks-complete",
      startLine: 44,
      endLine: 46,
      score: 0.8,
    },
  ];

  await page.route("**/api/v1/search?*", async (route) => {
    requests += 1;
    await route.fulfill({
      json: {
        count: samePath.length,
        total: samePath.length,
        matches: requests > 1 ? [...samePath].reverse() : samePath,
        lanes: [],
        warnings: [],
      },
    });
  });

  await page.goto("/notes?search=tasks&scope=code");
  await page.getByRole("button", { name: "complete_task", exact: true }).click();
  await expect(leaf).toContainText("src/todoapp/services/tasks.py:44");
  await expect(leaf.locator("pre")).toContainText("def complete_task(task_id: str) -> None:");
  await expect
    .poll(() => new URL(page.url()).searchParams.get("record"))
    .toBe("src/todoapp/services/tasks.py#anchor:anc-tasks-complete");

  await page.reload();
  await expect(leaf).toContainText("src/todoapp/services/tasks.py:44");
  await expect(leaf.locator("pre")).toContainText("def complete_task(task_id: str) -> None:");

  await leaf.getByRole("button", { name: /^Open source/ }).click();
  await expect(page).toHaveURL(/\/explorer\?file=src%2Ftodoapp%2Fservices%2Ftasks\.py&line=44/);
  await expect(page.locator('[data-line="44"]')).toHaveAttribute("aria-current", "location");
});
