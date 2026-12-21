import type { Locator, Page } from "@playwright/test";

import type { ViewCatalogEntry } from "../../src/api/client";

import { expect, test } from "./fixtures";

test("indents each schema hierarchy level and lets the active branch collapse", async ({
  page,
}, testInfo) => {
  await page.route("**/api/v1/ontology/summary", async (route) => {
    await route.fulfill({
      contentType: "application/json",
      body: JSON.stringify({
        schemaPresent: true,
        totalNotes: 1,
        typedNotes: 1,
        untypedNotes: 0,
        ambiguousNotes: 0,
        issueNotes: 0,
        types: [
          {
            name: "EffortWorkspace",
            pluralLabel: "Effort workspaces",
            displayParent: "Effort",
            count: 1,
            role: "note",
          },
          {
            name: "Material",
            pluralLabel: "Materials",
            displayParent: "EffortWorkspace",
            count: 1,
            role: "note",
          },
        ],
        interfaces: [
          {
            name: "Effort",
            pluralLabel: "Efforts",
            displayGroup: "Delivery",
            count: 1,
            issueCount: 0,
            implementors: ["EffortWorkspace"],
          },
        ],
      }),
    });
  });
  await page.route("**/api/v1/ontology/types/Material", async (route) => {
    await route.fulfill({
      contentType: "application/json",
      body: JSON.stringify({
        count: 1,
        issueCount: 0,
        type: { name: "Material", fields: [] },
        notes: [],
      }),
    });
  });

  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto("/notes/material");
  const collections = page.getByRole("region", { name: "Collections" });
  const efforts = collections.getByRole("button", { name: "Efforts (1)" });
  const workspaces = collections.getByRole("button", { name: "Effort workspaces (1)" });
  const materials = collections.getByRole("button", { name: "Materials (1)" });
  await expect(materials).toBeVisible();

  const [effortBox, workspaceBox, materialBox] = await Promise.all([
    efforts.boundingBox(),
    workspaces.boundingBox(),
    materials.boundingBox(),
  ]);

  if (!effortBox || !workspaceBox || !materialBox) {
    throw new Error("Expected visible hierarchy rows to have browser layout boxes");
  }

  expect(workspaceBox.x).toBeGreaterThan(effortBox.x);
  expect(materialBox.x).toBeGreaterThan(workspaceBox.x);
  await page.screenshot({ path: testInfo.outputPath("sidebar-hierarchy-expanded.png") });

  await collections.getByRole("button", { name: "Collapse Delivery" }).click();
  await expect(materials).toHaveCount(0);
  await expect(collections.getByRole("button", { name: "Expand Delivery" })).toHaveAttribute(
    "aria-expanded",
    "false",
  );
});

async function openBerth(page: Page, number: string) {
  await page.route("**/api/v1/ontology/summary", (route) =>
    route.fulfill({
      contentType: "application/json",
      body: JSON.stringify({
        schemaPresent: true,
        totalNotes: 60,
        typedNotes: 60,
        untypedNotes: 0,
        ambiguousNotes: 0,
        issueNotes: 0,
        types: Array.from({ length: 60 }, (_, index) => ({
          name: `Berth${index}`,
          pluralLabel: `Berth ${String(index).padStart(2, "0")}`,
          displayGroup: "Harbour",
          count: 1,
          role: "note",
        })),
        interfaces: [],
      }),
    }),
  );

  await page.goto(`/notes/berth${number}`);

  const row = page.getByRole("button", { name: `Berth ${number} (1)`, exact: true });
  await expect(row).toHaveAttribute("aria-current", "page");

  return row;
}

// The list fades over its last 20px, where a row is on its way out of sight.
const roomBelow = (row: Locator) =>
  row.evaluate(
    (element) =>
      element.closest(".notes-left-rail__collections")!.getBoundingClientRect().bottom -
      element.getBoundingClientRect().bottom,
  );

test("keeps the current row in sight above the panel in a long list", async ({ page }) => {
  const row = await openBerth(page, "57");

  await expect.poll(() => roomBelow(row)).toBeGreaterThanOrEqual(20);
});

test("keeps the current row in sight when groups arrive above it", async ({ page }) => {
  let release = () => {};

  const held = new Promise<void>((resolve) => (release = resolve));

  await page.route("**/api/v1/views", async (route) => {
    await held;
    const response = await route.fetch();
    const body = await response.json();
    const view = body.views.find(({ mount }: ViewCatalogEntry) => mount.kind === "standalone");

    const added = Array.from({ length: 20 }, (_, index) => ({
      ...view,
      id: `anchorage-${index}`,
      name: "Map",
      mount: { kind: "standalone", group: `Anchorage ${index}` },
    }));

    await route.fulfill({ response, json: { ...body, views: [...body.views, ...added] } });
  });

  const row = await openBerth(page, "10");
  release();

  await expect(page.getByRole("button", { name: "Anchorage 19", exact: true })).toBeAttached();
  await expect.poll(() => roomBelow(row)).toBeGreaterThanOrEqual(20);
});
