import { readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { expect, test, type Page } from "./fixtures";
import type { ValidateEnvelope, ValidationDiagnostic, ValidationScope } from "../../src/api/types";

/** The Problems page; Home stays mounted behind it with a list of its own. */
const problems = (page: Page) => page.getByRole("region", { name: "Problems", exact: true });

function envelope(count: number): ValidateEnvelope {
  return {
    status: "ok",
    health: count ? "current_issues" : "current_clean",
    generation: 10,
    publishedGeneration: 10,
    snapshot: {
      vaultIdentity: "fixture",
      generation: 10,
      scope: "default",
      selectedChecks: ["broken_links"],
      startedAt: 1,
      finishedAt: Math.floor(Date.now() / 1000),
      durationMs: 5,
      completion: "complete",
      issueCount: count,
      errorCount: 0,
      affectedFileCount: count ? 1 : 0,
      affectedNoteCount: count ? 1 : 0,
      repairActionCount: 0,
      checks: [{ check: "broken_links", outcome: "completed", issueCount: count, durationMs: 5 }],
    },
  };
}

test("production validation publishes coherent scoped diagnostics", async ({ page, request }) => {
  await expect
    .poll(
      async () => {
        const response = await request.get("/api/v2/validate");

        return response.ok() ? ((await response.json()).publishedGeneration ?? 0) : 0;
      },
      { timeout: 30000 },
    )
    .toBeGreaterThan(0);
  const state: ValidateEnvelope = await (await request.get("/api/v2/validate")).json();

  const response = await request.get(
    `/api/v1/validation/diagnostics?generation=${state.publishedGeneration}&limit=100`,
  );

  expect(response.ok()).toBe(true);
  const detail = await response.json();
  expect(detail.total).toBe(state.snapshot?.issueCount);
  expect(detail.diagnostics.length).toBeLessThanOrEqual(100);
  await page.addInitScript(() => {
    performance.setResourceTimingBufferSize(2000);
    new PerformanceObserver((list) => {
      for (const entry of list.getEntries()) {
        performance.measure("validation-long-task", {
          start: entry.startTime,
          duration: entry.duration,
        });
      }
    }).observe({ type: "longtask", buffered: true });
  });
  await page.goto("/notes/issues");
  await expect(page.getByRole("region", { name: "Problems", exact: true })).toBeVisible();
  await expect(problems(page).locator(".rz-answer")).toContainText(/No issues|\d+ issues?/);
  await page.screenshot({ path: test.info().outputPath("validation-production.png") });

  const metrics = await page.evaluate(() => {
    const resources = performance
      .getEntriesByType("resource")
      .filter(
        (entry): entry is PerformanceResourceTiming => entry instanceof PerformanceResourceTiming,
      );

    const validation = resources.filter((entry) =>
      /api\/v[12]\/(validate|validation\/)/.test(entry.name),
    );

    const tasks = performance.getEntriesByName("validation-long-task");

    return {
      requests: validation.length,
      transferredBytes: validation.reduce((sum, entry) => sum + entry.transferSize, 0),
      longTasks: tasks.length,
      longestTaskMs: Math.max(0, ...tasks.map((entry) => entry.duration)),
    };
  });

  await test.info().attach("validation-browser-metrics", {
    body: JSON.stringify(metrics),
    contentType: "application/json",
  });
  console.log("Validation browser metrics", JSON.stringify(metrics));
});

test("clean, stale, and failed validation stay calm and distinct at both desktop sizes", async ({
  page,
}) => {
  let state = envelope(0);
  await page.route("**/api/v2/validate", (route) => route.fulfill({ json: state }));
  await page.route("**/api/v1/validation/diagnostics?*", (route) =>
    route.fulfill({
      json: { generation: 10, diagnostics: [], total: 0 },
    }),
  );

  for (const width of [1440, 1024]) {
    await page.setViewportSize({ width, height: width === 1440 ? 900 : 768 });
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.goto("/notes/issues");
    const answer = problems(page).locator(".rz-answer");
    await expect(answer).toContainText("No issues in 1 check");
    await expect(answer.getByText("Passed", { exact: true })).toBeAttached();
    await expect(page.getByText("Needs attention", { exact: true })).toHaveCount(0);
    await expect(page.getByRole("searchbox", { name: "Search issues" })).toHaveCount(0);
    await expect(page.getByRole("region", { name: "Note list", exact: true })).toHaveCount(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true,
    );
    const header = await page.locator(".problems-workspace .view-header").boundingBox();
    const panel = await page.locator(".problems-workspace").boundingBox();
    const sentence = await answer.locator("p").first().boundingBox();
    const check = problems(page).locator("[data-row]").filter({ hasText: "Broken links" });
    const name = await check.locator(".rz-row-title").boundingBox();

    // The header line runs edge to edge; the answer and the checks under it share one column.
    expect(header?.x).toBe(panel?.x);
    expect(header?.width).toBe(panel?.width);
    expect(name?.x).toBe(sentence?.x);
    await expect(check.locator(".rz-row-title")).toHaveCSS("font-size", "14px");
    await page.screenshot({ path: test.info().outputPath(`validation-clean-${width}.png`) });
  }

  state = { ...state, health: "stale" };
  await page.reload();
  await expect(problems(page).locator(".rz-answer")).toContainText("Results are out of date");
  await expect(problems(page).locator(".rz-answer")).not.toContainText("No issues");
  state = { ...state, status: "error", health: "failed", error: "Fixture refresh unavailable" };
  await page.reload();
  await expect(problems(page).locator(".rz-answer")).toContainText("Refresh failed");
  await expect(problems(page).locator(".rz-answer")).not.toContainText("No issues");
  await expect(page.getByText("Fixture refresh unavailable", { exact: true })).toBeVisible();
});

test("501 diagnostics remain reachable and filtered-empty is not clean", async ({ page }) => {
  const issues: ValidationDiagnostic[] = Array.from({ length: 501 }, (_, index) => ({
    issueKey: `fixture-${index}`,
    check: "broken_links",
    code: "broken_note_link",
    message: `Missing target ${index}`,
    target: `missing-${index}`,
    primaryPath: "notes/task-flow.md",
    affectedPaths: ["notes/task-flow.md"],
  }));

  await page.route("**/api/v2/validate", (route) => route.fulfill({ json: envelope(501) }));
  await page.route("**/api/v1/validation/diagnostics?*", (route) => {
    const params = new URL(route.request().url()).searchParams;
    const start = Number(params.get("cursor") || 0);
    const filtered = params.get("text") ? [] : issues;

    return route.fulfill({
      json: {
        generation: 10,
        diagnostics: filtered.slice(start, start + 100),
        total: filtered.length,
        nextCursor: start + 100 < filtered.length ? String(start + 100) : undefined,
      },
    });
  });
  await page.route("**/api/v1/validation/summaries", (route) => {
    const body = route.request().postDataJSON();
    const count = body.filter?.text ? 0 : 501;

    return route.fulfill({
      json: {
        generation: 10,
        summaries: body.scopes.map((scope: ValidationScope) => ({
          scope,
          issueCount: count,
          affectedFileCount: count ? 1 : 0,
          affectedNoteCount: count ? 1 : 0,
          repairActionCount: 0,
        })),
      },
    });
  });
  await page.goto("/notes/issues");
  const issueRows = page.locator('[data-row^="fixture-"]');
  const last = page.locator('[data-row="fixture-500"]');
  const leaf = page.getByRole("article");
  await expect(issueRows.first()).toBeVisible();
  await expect(leaf).toContainText("Missing target 0");

  // Reaching the end of the list reads the next page, until there is none.
  await expect(async () => {
    await problems(page)
      .locator(".rz-sheet")
      .evaluate((list) => list.scrollTo(0, list.scrollHeight));
    await expect(last).toBeAttached({ timeout: 100 });
  }).toPass();
  await expect(issueRows).toHaveCount(501);

  await last.getByRole("button", { name: "missing-500", exact: false }).first().click();
  await expect(leaf).toContainText("Missing target 500");
  await page.getByRole("button", { name: "Previous issue", exact: true }).click();
  await expect(leaf).toContainText("Missing target 499");
  await page.keyboard.press("/");
  const find = page.getByRole("searchbox", { name: "Search issues" });
  await find.focus();
  await find.fill("no match");
  await expect(page.getByText("No issues match these filters.", { exact: true })).toBeVisible();
  await expect(problems(page).locator(".rz-answer")).toContainText(
    "0 of 501 issues match “no match”",
  );
  await page.getByRole("button", { name: "Clear filters", exact: true }).click();
  await expect(issueRows.first()).toBeVisible();
  await expect(problems(page).locator(".rz-answer")).toContainText("501 issues");
});

test("filesystem changes refresh Problems and manual refresh publishes another generation", async ({
  page,
  request,
}) => {
  test.setTimeout(60000);
  await page.goto("/notes/issues");
  const refreshButton = page.getByRole("button", { name: "Refresh validation", exact: true });
  await expect(refreshButton).toBeEnabled({ timeout: 30000 });
  const before: ValidateEnvelope = await (await request.get("/api/v2/validate")).json();
  const status = await (await request.get("/api/v1/status")).json();
  const notePath = path.join(status.vaultPath, "notes", "task-flow.md");
  const original = await readFile(notePath, "utf8");
  const missing = `validation-refresh-missing-${Date.now()}`;

  try {
    await writeFile(notePath, `${original}\n\n[[${missing}]]\n`);
    await expect
      .poll(
        async () => {
          const current: ValidateEnvelope = await (await request.get("/api/v2/validate")).json();

          if (current.publishedGeneration <= before.publishedGeneration) return false;

          const response = await request.get(
            `/api/v1/validation/diagnostics?generation=${current.publishedGeneration}&text=${missing}`,
          );

          return response.ok() && (await response.json()).total > 0;
        },
        { timeout: 30000 },
      )
      .toBe(true);
    const find = page.getByRole("searchbox", { name: "Search issues" });
    await find.fill(missing);
    await expect(problems(page).locator("[data-row]").filter({ hasText: missing })).toHaveCount(1);
    await find.fill("");
    const current: ValidateEnvelope = await (await request.get("/api/v2/validate")).json();

    const accepted = page.waitForResponse(
      (response) =>
        response.url().endsWith("/api/v2/validate/refresh") &&
        response.request().method() === "POST",
    );

    await refreshButton.click();
    expect((await accepted).status()).toBe(202);
    await expect
      .poll(
        async () => {
          const state: ValidateEnvelope = await (await request.get("/api/v2/validate")).json();

          return state.publishedGeneration;
        },
        { timeout: 30000 },
      )
      .toBeGreaterThan(current.publishedGeneration);
    await expect(refreshButton).toBeEnabled();
    await page.screenshot({ path: test.info().outputPath("validation-refresh.png") });
  } finally {
    await writeFile(notePath, original);
    await expect
      .poll(
        async () => {
          const current: ValidateEnvelope = await (await request.get("/api/v2/validate")).json();

          const response = await request.get(
            `/api/v1/validation/diagnostics?generation=${current.publishedGeneration}&text=${missing}`,
          );

          return response.ok() ? (await response.json()).total : -1;
        },
        { timeout: 30000 },
      )
      .toBe(0);
  }
});

test("narrow Problems panels put an issue on its own page, and keep the kinds in reach", async ({
  page,
}) => {
  const variants = [
    { key: "prep", label: "Prep note for Mike", count: 3 },
    { key: "postcard", label: "Postcard, 2026-11-02", count: 2 },
  ];

  const issues: ValidationDiagnostic[] = variants.flatMap((variant) =>
    Array.from({ length: variant.count }, (_, index) => ({
      issueKey: `${variant.key}-${index}`,
      check: "broken_links",
      code: "broken_note_link",
      message: `Missing ${variant.label}`,
      target: variant.label,
      variant: { key: variant.key, label: variant.label },
      primaryPath: `Log/Weekly note ${index}.md`,
      affectedPaths: [`Log/Weekly note ${index}.md`],
    })),
  );

  await page.route("**/api/v2/validate", (route) =>
    route.fulfill({ json: envelope(issues.length) }),
  );
  await page.route("**/api/v1/validation/diagnostics?*", (route) => {
    const variant = new URL(route.request().url()).searchParams.get("variant");
    const matches = issues.filter((issue) => !variant || issue.variant?.key === variant);

    return route.fulfill({ json: { generation: 10, diagnostics: matches, total: matches.length } });
  });
  await page.route("**/api/v1/validation/groups", (route) =>
    route.fulfill({
      json: {
        generation: 10,
        groups: variants.map((variant) => ({
          check: "broken_links",
          code: "broken_note_link",
          variant: { key: variant.key, label: variant.label },
          issueCount: variant.count,
          affectedFileCount: variant.count,
          applicableRepairCount: 0,
        })),
      },
    }),
  );

  const issueRows = page.locator('[data-row^="prep-"], [data-row^="postcard-"]');
  const leaf = page.getByRole("article");

  // Wide enough for both: the first issue is open beside the list.
  await page.setViewportSize({ width: 1440, height: 768 });
  await page.goto("/notes/issues");
  await expect(issueRows).toHaveCount(5);
  await expect(leaf).toContainText("Prep note for Mike");
  // A row leads with what is wrong and names its kind in the next column.
  await expect(issueRows.first()).toContainText("[[Prep note for Mike]]");
  await expect(issueRows.first()).toContainText("Broken note link");

  // Narrow: one column; the list gives way to the chosen issue.
  await page.setViewportSize({ width: 520, height: 768 });
  await expect(leaf).toBeHidden();
  await page.getByRole("tab", { name: "By kind" }).click();
  await page.getByRole("button", { name: "Postcard, 2026-11-02" }).click();
  await expect(leaf).toContainText("Postcard, 2026-11-02");
  await page.getByRole("button", { name: "Back to list" }).click();
  await page.getByRole("tab", { name: "By file" }).click();

  await page.getByRole("button", { name: /^Filter/ }).click();
  await page
    .getByRole("combobox", { name: "Issue kind" })
    .selectOption({ label: "\u2003Postcard, 2026-11-02 (2)" });
  await page.keyboard.press("Escape");
  await expect(issueRows).toHaveCount(2);
  const chosen = page.locator('[data-row="postcard-1"]');
  await chosen.locator(".rz-row-title").click();
  await expect(leaf).toContainText("Missing Postcard, 2026-11-02");
  await expect(chosen).toBeHidden();
  await page.getByRole("button", { name: "Back to list" }).click();
  await expect(chosen).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});
