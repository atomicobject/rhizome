import { expect, type Page, test } from "./fixtures";
import { openRecord, recordTitle } from "./workspaceView";
import { draftText } from "../draftField";

test.use({ hasTouch: true, viewport: { width: 360, height: 720 } });

async function open(page: Page, url: string) {
  await page.goto(url);
  await page.locator(".graphiql-execute-button, .agent-composer, .notes-shell").first().waitFor();
  const sidebar = page.getByRole("button", { name: "Hide sidebar" });

  if (await sidebar.isVisible()) await sidebar.tap();
}

test("phone reader keeps a narrative draft and its actions through rotation", async ({ page }) => {
  await open(page, "/notes?note=notes%2Fspecs%2Fsearch-rewrite.md#%5Estory-001");
  await expect(page.getByRole("heading", { name: "Stable typed retrieval" })).toBeVisible();
  await page.getByRole("button", { name: "Edit", exact: true }).tap();
  const editor = page.getByRole("textbox", { name: "Narrative markdown" });
  await editor.tap();
  await page.keyboard.insertText("Phone draft");
  const save = page.getByRole("button", { name: "Save", exact: true });
  await expect(save).toBeEnabled();
  await page.setViewportSize({ width: 812, height: 360 });
  await expect(editor).toContainText("Phone draft");
  await expect(save).toBeInViewport({ ratio: 0.99 });
  page.once("dialog", (dialog) => dialog.accept());
  await page.getByRole("button", { name: "Discard", exact: true }).tap();
  // The record's foot has room for the whole name on its side.
  await expect(page.getByRole("button", { name: "Edit fields", exact: true })).toBeEnabled();
});

test("a phone can move a board card by tapping a destination", async ({ page }) => {
  await open(page, "/notes/tv-work-item");

  const card = page
    .getByLabel("Backlog column, Lantern lane", { exact: true })
    .locator(".configured-card")
    .first();

  const title = await card.locator(".configured-card__title").innerText();
  const move = card.getByRole("button", { name: /^Move / });
  await expect(move).toHaveCSS("opacity", "1");
  await move.tap();
  await page.getByRole("menuitem", { name: "Ready", exact: true }).tap();
  await expect(
    page
      .getByLabel("Ready column, Lantern lane", { exact: true })
      .getByText(title, { exact: true }),
  ).toBeVisible();
  page.once("dialog", (dialog) => dialog.accept());
  await page.getByRole("button", { name: "Discard", exact: true }).tap();
  await expect(card).toContainText(title);
});

test("phone filters and selects records without hover", async ({ page }) => {
  await open(page, "/notes/tv-work-item");
  await page
    .getByRole("toolbar", { name: "Workspace view" })
    .getByRole("button", { name: "Table", exact: true })
    .tap();
  await page.getByRole("button", { name: "Filter", exact: true }).tap();

  const filter = page
    .getByRole("group", { name: "Quick filters" })
    .getByRole("button", { name: "Doing 3" });

  await expect(filter).toBeInViewport({ ratio: 0.99 });
  await filter.tap();
  const rows = page.locator(".configured-view__row");
  await expect(rows).toHaveCount(3);
  const toggle = page.getByRole("button", { name: /^Filter, / });

  if ((await toggle.getAttribute("aria-expanded")) === "true") await toggle.tap();
  const first = rows.first();
  // A tap opens the record over the list, where its title and fields can be edited.
  await recordTitle(first).tap();
  const record = openRecord(page);
  await record.getByRole("button", { name: /^Edit fields/ }).tap();
  await expect(record.getByRole("button", { name: "Edit Title", exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Back to list" }).tap();
  // The record's mark takes the check, and shows it from then on.
  const check = rows.first().getByRole("checkbox").first();
  await check.tap();
  await expect(check).toBeChecked();
  await expect(check).toHaveCSS("opacity", "1");
  await expect(page.getByRole("toolbar", { name: "Edit selected rows" })).toBeVisible();
});

test("phone agent keeps Send beside a focused draft in a short viewport", async ({ page }) => {
  await open(page, "/agent?session=");
  const composer = page.locator(".agent-composer").getByRole("textbox", { name: "Message" });
  await composer.tap();
  await composer.fill("Unsent phone draft");
  await page.setViewportSize({ width: 360, height: 370 });
  await expect(composer).toBeFocused();
  await expect.poll(() => draftText(composer)).toBe("Unsent phone draft");
  await expect(composer).toBeInViewport({ ratio: 0.99 });
  await expect(page.getByRole("button", { name: "Send", exact: true })).toBeInViewport({
    ratio: 0.99,
  });
});

test("phone GraphQL shows Run and its response", async ({ page }) => {
  await open(page, "/graphql");
  const run = page.locator(".graphiql-execute-button");
  await expect(run).toBeInViewport({ ratio: 0.99 });
  await run.tap();
  const response = page.locator(".graphiql-response");
  await expect(response).toBeInViewport({ ratio: 0.95 });
  await expect(response).toContainText("validation");
});

test("phone can edit a field in the table and discard it", async ({ page }) => {
  await open(page, "/notes/tv-work-item");
  await page
    .getByRole("toolbar", { name: "Workspace view" })
    .getByRole("button", { name: "Table", exact: true })
    .tap();
  const row = page.locator(".configured-view__row").filter({ hasText: "Harbor map refresh" });
  await row.getByRole("button", { name: "Edit Next step", exact: true }).tap();
  await row.getByRole("textbox").fill("Review responses");
  await page.getByRole("heading", { name: "Work items", exact: true }).tap();
  await expect(row.getByRole("button", { name: "Edit Next step", exact: true })).toContainText(
    "Review responses",
  );
  page.once("dialog", (dialog) => dialog.accept());
  await page.getByRole("button", { name: "Discard", exact: true }).tap();
  await expect(row.getByRole("button", { name: "Edit Next step", exact: true })).not.toContainText(
    "Review responses",
  );
});

test("phone opens a diagnostic and returns to the list", async ({ page }) => {
  await open(page, "/notes/issues");
  // Home stays mounted behind Problems with a list of its own.
  const problems = page.getByRole("region", { name: "Problems", exact: true });
  const issue = problems.locator('[role="row"][data-row] .rz-row-title').first();
  await issue.tap();
  const back = page.getByRole("button", { name: "Back to list" });
  await expect(back).toBeInViewport();
  await back.tap();
  await expect(issue).toBeInViewport();
});

test("phone drawer retains the draft when the keyboard reduces height", async ({ page }) => {
  await open(page, "/graphql");
  await page.getByRole("button", { name: "Show right pane" }).tap();
  const drawer = page.locator(".chat-drawer");
  const input = drawer.getByRole("textbox", { name: "Message" });
  await input.fill("Keep this draft");
  await input.press("Enter");
  await page.keyboard.insertText("Second line");
  await page.setViewportSize({ width: 360, height: 380 });
  await expect(input).toBeFocused();
  await expect.poll(() => draftText(input)).toBe("Keep this draft\nSecond line");
  await expect(input).toBeInViewport({ ratio: 0.99 });
  await expect(drawer.getByRole("button", { name: "Send", exact: true })).toBeInViewport({
    ratio: 0.99,
  });
});

test("a wide diagram scrolls inside the phone reader", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 700 });
  await open(page, "/notes?note=notes%2Fmermaid-note.md");
  const diagram = page.locator(".mermaid-block").first();
  await expect(diagram.locator("svg")).toBeVisible();

  const travel = await diagram.evaluate((element) => {
    element.scrollLeft = element.scrollWidth;

    return element.scrollLeft;
  });

  expect(travel).toBeGreaterThan(0);
  await expect(page.locator(".ontology-pane__toolbar-path")).toBeInViewport({ ratio: 0.99 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
});
