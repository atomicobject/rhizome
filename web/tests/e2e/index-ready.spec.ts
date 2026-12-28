import { recordEventSources } from "./eventSources";
import { expect, test } from "./fixtures";

for (const desktop of [false, true]) {
  test(`shows index republication after startup (${desktop ? "desktop" : "browser"})`, async ({
    page,
  }) => {
    await page.addInitScript((enabled) => {
      window.__RHIZOME_DESKTOP__ = enabled;
    }, desktop);
    await recordEventSources(page, "/api/v1/events");

    let rebuilding = true;

    await page.route("**/api/v1/status", async (route) => {
      const response = await route.fetch();

      await route.fulfill({ json: { ...(await response.json()), indexState: "ready" } });
    });
    await page.route("**/api/v1/ontology/summary", async (route) => {
      const response = await route.fetch();

      await route.fulfill({ json: { ...(await response.json()), rebuilding } });
    });

    await page.goto("/notes");
    // Routine indexing shows in the toolbar, never as a banner: the page's
    // own indicator in a browser, the report the Desktop toolbar reads there.
    const indicator = page.getByTestId("activity-indicator");
    const reported = () => page.evaluate(() => document.title.includes("Updating index"));

    if (desktop) await expect.poll(reported).toBe(true);
    else await expect(indicator).toHaveAccessibleName("Indexing · Updating index…");
    await expect(page.getByTestId("index-ready-banner")).toHaveCount(0);

    rebuilding = false;
    await expect.poll(() => page.evaluate(() => window.recordedSources.length)).toBeGreaterThan(0);
    await page.evaluate(() => {
      for (const source of window.recordedSources) {
        source.dispatchEvent(new MessageEvent("index.changed", { data: "{}" }));
      }
    });

    if (desktop) await expect.poll(reported).toBe(false);
    else await expect(indicator).toBeHidden();
  });
}
