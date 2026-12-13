import { expect, test, type Page } from "./fixtures";

// One workbench sidebar, toggled only by the user (SPEC-0128).

async function switchSection(page: Page, name: string) {
  const primary = page.getByRole("navigation", { name: "Primary" });

  if (name === "Notes" || name === "Agents") {
    await primary.getByRole("button", { name }).click();

    return;
  }

  await primary.locator("button[aria-haspopup='menu']").click();
  await page.getByRole("menuitemradio", { name }).click();
}

test("keeps the sidebar where the user put it across searches, reloads, and sections", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/notes");
  const sidebar = page.locator(".workbench-sidebar");
  const rail = page.getByRole("complementary", { name: "Notes navigation" });
  await expect(rail).toBeVisible();

  // A project search keeps it.
  const search = page.getByRole("searchbox", { name: "Search this project" });
  await search.fill("typed retrieval");
  await search.press("Enter");
  await expect(page.getByRole("heading", { name: "Search results" })).toBeVisible();
  await expect(rail).toBeVisible();

  // The top-bar toggle hides it, and it stays hidden after a reload.
  await page.getByRole("button", { name: "Hide sidebar" }).click();
  await expect(sidebar).toBeHidden();
  await page.reload();
  await expect(page.getByRole("button", { name: "Show sidebar" })).toBeVisible();
  await expect(sidebar).toBeHidden();

  // GraphQL has the same sidebar, so the choice holds there too.
  await switchSection(page, "GraphQL");
  await expect(page.getByRole("button", { name: "Show sidebar" })).toBeEnabled();
  await expect(page.getByRole("navigation", { name: "GraphQL navigation" })).toBeHidden();
  await switchSection(page, "Notes");
  await expect(sidebar).toBeHidden();

  // The keyboard shows it again; focus is on the Notes section switcher button.
  await page.keyboard.press("ControlOrMeta+Backslash");
  await expect(rail).toBeVisible();
});

test("shows the same sidebar in every section and keeps it collapsed across them", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/notes");
  const header = page.locator(".workbench-sidebar:visible .workbench-sidebar__header");
  const vault = (await header.textContent()) ?? "";
  expect(vault).not.toBe("");

  const sections = [
    { name: "Notes", rail: "Notes navigation" },
    { name: "Ontology", rail: "Ontology navigation" },
    { name: "Explorer", rail: "Vault files" },
    { name: "Agents", rail: "Agent sessions" },
  ];

  for (const section of sections) {
    await switchSection(page, section.name);
    const rail = page.getByRole("complementary", { name: section.rail });
    await expect(rail).toBeVisible();
    // The shared frame names the vault above each section's contents.
    await expect(header).toHaveText(vault);
  }

  await page.getByRole("button", { name: "Hide sidebar" }).click();
  await expect(page.locator(".workbench-sidebar:visible")).toHaveCount(0);

  for (const section of [...sections, sections[0]]) {
    await switchSection(page, section.name);
    await expect(page.getByRole("button", { name: "Show sidebar" })).toBeEnabled();
    await expect(page.getByRole("complementary", { name: section.rail })).toBeHidden();
  }

  await page.getByRole("button", { name: "Show sidebar" }).click();
  await switchSection(page, "Explorer");
  await expect(page.getByRole("complementary", { name: "Vault files" })).toBeVisible();
});
