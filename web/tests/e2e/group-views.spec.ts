import { readFile, rename, writeFile } from "node:fs/promises";
import path from "node:path";
import { expect, test, type APIRequestContext, type FrameLocator, type Page } from "./fixtures";
import { bundledFrame, customFrame, feedbackScreenshot, openGroup } from "./groupViewHelpers";
import { chooseView, expectView, workspaceView } from "./workspaceView";

test.use({ timezoneId: "America/Detroit", locale: "en-US" });

// Synthetic groups from fixtures/group-views:
// - E2E Planning: the Work items interface over Story and Bug, the
//   hierarchical Areas type that work items link to, and Releases that link to
//   work items, plus links out to E2E Contacts. A contact links back to a work
//   item, and a story names a contact in its body. One bug misses a required
//   field, so the group has an issue; Billing holds a risk-toned health value;
//   two areas leave the KEY lead field empty. The work stage enum declares
//   stages, and its warning-toned Blocked value is in the active stage.
// - E2E Contacts: one root.
// - E2E Library: two roots with no links.

const viewChoice = (page: Page, name: string) =>
  workspaceView(page).getByRole("button", { name, exact: true });

async function vaultFile(request: APIRequestContext, ...parts: string[]) {
  const status = await (await request.get("/api/v1/status")).json();

  return path.join(status.vaultPath, ...parts);
}

// Saves the way editors do, by renaming a temporary file over the target. On
// macOS, rewriting a file in place right after the watcher reported it does not
// always trigger a reindex, so the journey would wait out its timeout; a
// rename always does.
async function save(file: string, text: string) {
  await writeFile(`${file}.tmp`, text);
  await rename(`${file}.tmp`, file);
}

// A marker on the frame's window survives re-renders and is lost on reload.
const markFrame = (frame: FrameLocator) =>
  frame.locator("html").evaluate(() => Object.assign(window, { gvMarker: true }));

const frameMarked = (frame: FrameLocator) =>
  frame.locator("html").evaluate(() => "gvMarker" in window);

test("a group opens the bundled view its shape calls for and remembers a choice", async ({
  page,
}) => {
  await page.goto("/notes");

  await openGroup(page, "E2E Planning");
  await expectView(page, "Briefing");
  await expect(page.locator("iframe.experience-frame[data-shown]")).toBeVisible();
  await expect(page.locator("iframe.experience-frame")).toHaveCount(1);
  await expect(bundledFrame(page).locator("script[src*='tailwind.js']")).toHaveCount(0);
  await markFrame(bundledFrame(page));

  for (const name of ["Overview", "Briefing", "Trace", "Sections"]) {
    await expect(viewChoice(page, name)).toHaveCount(1);
  }

  await openGroup(page, "E2E Library");
  await expectView(page, "Briefing");
  await expect(viewChoice(page, "Trace")).toHaveCount(0);

  await openGroup(page, "E2E Contacts");
  await expectView(page, "Sections");
  await expect(viewChoice(page, "Trace")).toHaveCount(0);
  await expect(
    bundledFrame(page).getByRole("table").getByRole("button", { name: "Ada Example" }),
  ).toBeVisible();
  // Switching between bundled views and groups reuses the same experience frame.
  await expect(page.locator("iframe.experience-frame")).toHaveCount(1);
  expect(await frameMarked(bundledFrame(page))).toBe(true);

  await chooseView(page, "Overview");
  await expect(
    bundledFrame(page).getByRole("columnheader", { name: "Notes", exact: true }),
  ).toBeVisible();
  await openGroup(page, "E2E Library");
  await expectView(page, "Briefing");
  await openGroup(page, "E2E Contacts");
  await expectView(page, "Overview");
  expect(await frameMarked(bundledFrame(page))).toBe(true);
  await page.reload();
  await expectView(page, "Overview");

  const saved = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === "/api/v1/view-preferences" &&
      response.request().method() === "PATCH" &&
      response.ok(),
  );

  await chooseView(page, "Sections");
  await saved;
  await expect(page.locator("iframe.experience-frame[data-shown]")).toBeVisible();
  await page.reload();
  await expectView(page, "Sections");
});

test("Sections lists every type's records from metadata and navigates to records, collections, and issues", async ({
  page,
}) => {
  await page.goto("/notes");
  await openGroup(page, "E2E Planning");
  await chooseView(page, "Sections");
  const frame = bundledFrame(page);
  const table = frame.getByRole("table", { name: "E2E Planning by type" });
  const leaf = frame.getByRole("region", { name: "Open record" });

  const row = (title: string) =>
    table.getByRole("row").filter({ has: frame.getByRole("button", { name: title }) });

  // One grid: a band for each type, naming its own columns.
  await expect(table.getByRole("heading")).toHaveText([/^Areas/, /^Work items/, /^Releases/]);
  await expect(row("Work items 4").getByRole("cell", { name: "Type" })).toBeVisible();
  await expect(row("Faster indexing").getByRole("cell")).toContainText([
    "Doing",
    "Faster indexing",
    "Story",
  ]);
  await expect(row("Crash on empty vault").getByRole("cell")).toContainText([
    "Blocked",
    "Crash on empty vault",
    "Bug",
  ]);

  // The Areas type nests, so Search follows Platform; work items run from the
  // most advanced stage, and the finished one comes last.
  await expect(
    table
      .getByRole("row")
      .filter({ has: frame.locator("time") })
      .getByRole("button"),
  ).toHaveText([
    "Billing",
    "Platform",
    /^Search/,
    "Crash on empty vault",
    "Faster indexing",
    "Pinned filters",
    "Invoice export",
    "Autumn release",
  ]);
  await expect(
    table.getByRole("button", { name: "Search , under Platform", exact: true }),
  ).toBeVisible();

  // A band folds away and comes back.
  const areas = table.getByRole("button", { name: "Areas 3", exact: true });
  await areas.click();
  await expect(areas).toHaveAttribute("aria-expanded", "false");
  await expect(row("Billing")).toHaveCount(0);
  await areas.click();
  await expect(row("Billing")).toHaveCount(1);

  // A row opens its record in the leaf, whose title opens the note in a tab.
  await row("Faster indexing").getByRole("button").click();
  await leaf.getByRole("heading", { level: 2 }).getByRole("link").click();
  await expect(page).toHaveURL(/note=notes%2Fgroup-views%2Fwork%2Fstory-indexing\.md/);
  await expect(
    page
      .getByRole("tablist", { name: "Open notes" })
      .getByRole("tab", { name: /Faster indexing|story-indexing/ }),
  ).toHaveCount(1);

  // The band's arrow opens the collection.
  await page.goBack();
  await table.getByRole("button", { name: "Open the list of work items" }).click();
  await expect(page.getByRole("heading", { name: "Work items", exact: true })).toBeVisible();

  // Problem counts open the issues panel scoped to the type or the record.
  await page.goBack();
  await table.getByRole("button", { name: "1 problem" }).click();
  const problems = page.getByRole("region", { name: "Problems" });
  await expect(problems.locator(".rz-answer")).toContainText(
    "1 issue in 1 file for interface GvWork",
  );
  await expect(problems.locator("[data-row] .rz-row-title")).toHaveCount(1);
  await expect(problems.locator("[data-row] .rz-row-title")).toContainText("severity");
  await page.goBack();
  await row("Crash on empty vault").getByRole("button").click();
  await leaf.getByRole("button", { name: /problem/ }).click();
  await expect(problems).toContainText("notes/group-views/work/bug-crash.md");
  await expect(problems.locator("[data-row] .rz-row-title")).toHaveCount(1);
  await expect(problems.locator("[data-row] .rz-row-title")).toContainText("severity");
});

test("Briefing summarizes the group from metadata and navigates to records, collections, and issues", async ({
  page,
}) => {
  await page.clock.setFixedTime(new Date("2026-10-05T23:59:00-04:00"));
  await page.goto("/notes");
  await openGroup(page, "E2E Planning");
  await expectView(page, "Briefing");
  const frame = bundledFrame(page);

  const row = (name: string | RegExp) => frame.getByRole("row", { name });
  const leaf = frame.getByRole("region", { name: "Open record" });

  // The answer counts findings only; optional fields wait under their own heading.
  await expect(frame.locator(".rz-answer")).toContainText("3 findings on 2 records.");
  await expect(row(/^2 areas have no lead/)).toContainText("Billing and Search");

  // Each record with findings is one row, and its leaf explains every one of them.
  await expect(row(/^Crash on empty vault 1 validation issue, stage is blocked/)).toHaveCount(1);
  await expect(leaf).toContainText("Severity is missing");
  await expect(leaf).toContainText("Stage is blocked");
  await expect(leaf.getByRole("region", { name: "Linked from" })).toContainText("Ada Example");
  await row(/^Billing Health is strained/).click();
  await expect(leaf.getByRole("heading", { name: "Billing" })).toBeVisible();
  await expect(leaf).toContainText("Health is strained");

  // J and K walk the list from the row last chosen.
  await page.keyboard.press("k");
  await expect(leaf.getByRole("heading", { name: "Crash on empty vault" })).toBeVisible();

  await expect(frame.getByRole("heading", { name: "Active 2" })).toBeVisible();
  await expect(row(/^Blocked Crash on empty vault/)).toHaveCount(1);
  await expect(row(/^Doing Faster indexing/)).toHaveCount(1);

  // Notes saved in the same minute are one row, whose leaf lists them.
  await expect(frame.getByRole("link", { name: "Autumn release" })).toHaveCount(0);
  await row(/^\d+ notes saved together/).click();
  await expect(leaf.getByRole("link", { name: "Autumn release" })).toBeVisible();
  await feedbackScreenshot(page, "grouped-changes");

  // A record opens in a tab.
  await row(/^Doing Faster indexing/).click();
  await expect(leaf.getByRole("heading", { name: "Faster indexing" })).toBeVisible();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/note=notes%2Fgroup-views%2Fwork%2Fstory-indexing\.md/);
  await expect(
    page.getByRole("tablist", { name: "Open notes" }).getByRole("tab", { name: /Faster indexing/ }),
  ).toHaveCount(1);

  // Problems opens the issues on the open record.
  await page.goBack();
  await row(/^Crash on empty vault 1 validation issue/).click();
  await leaf.getByRole("button", { name: "Problems" }).click();
  const problems = page.getByRole("region", { name: "Problems" });
  await expect(problems.locator("[data-row] .rz-row-title")).toHaveCount(1);
  await expect(problems.getByRole("article")).toContainText("bug-crash.md");
});

test("Trace defaults to the area tree, nests and rolls up rows, and switches its rows", async ({
  page,
}) => {
  await page.goto("/notes");
  await openGroup(page, "E2E Planning");
  await chooseView(page, "Trace");
  const frame = bundledFrame(page);
  const rowsControl = frame.getByRole("radiogroup", { name: "Rows" });
  const table = frame.getByRole("table");
  const leaf = frame.getByRole("region", { name: "Open record" });

  // The row whose own title it is; the same record can sit in other rows' cells.
  const title = (name: string) =>
    frame.getByRole("cell", { name, exact: true }).getByRole("button", { name, exact: true });

  const row = (name: string) => table.getByRole("row").filter({ has: title(name) });

  // Areas is the hierarchical type that work items link to, so it is the default.
  await expect(rowsControl.getByRole("radio", { name: "Areas 3 (default)" })).toBeChecked();
  await expect(frame.getByText("All 3 areas have work items, and 1 has releases.")).toBeVisible();
  await expect(table.getByRole("columnheader")).toHaveText([
    "Areas",
    "Work items",
    "Releases",
    "Changed",
  ]);

  // Search nests under Platform, whose cells roll up the subtree.
  const platform = row("Platform");
  const search = row("Search , under Platform");
  await expect(platform).toContainText("Crash on empty vault");
  await expect(platform).toContainText("3 in all");
  await expect(platform).toContainText("1 under it");
  const twisty = table.getByRole("button", { name: "Rows under Platform" });
  await twisty.click();
  await expect(twisty).toHaveAttribute("aria-expanded", "false");
  await expect(search).toHaveCount(0);
  await expect(table.getByRole("cell", { name: /^Platform/ })).toContainText("1 nested");
  await twisty.click();
  await expect(search).toBeVisible();

  // The release links to a work item, not to the area, so it is indirect.
  await expect(search.getByRole("button", { name: "Autumn release (indirect)" })).toBeVisible();
  await expect(search.getByRole("button", { name: /Faster indexing/ })).not.toContainText(
    "indirect",
  );

  // The cells show the first record; the leaf lists them all with their status.
  await title("Search , under Platform").click();
  await expect(leaf.getByRole("region", { name: "Work items" })).toContainText("Faster indexing");
  await expect(leaf.getByRole("region", { name: "Work items" })).toContainText("Pinned filters");

  // Rows switch to another member; the choice lasts for the session.
  await rowsControl.getByText(/^Work items/).click();
  await expect(rowsControl.getByRole("radio", { name: "Work items 4" })).toBeChecked();
  // A narrow window gives the third column to the leaf, which lists every link.
  await expect(table.getByRole("columnheader", { name: "Owner" })).toHaveCount(0);
  await title("Faster indexing").click();
  await expect(leaf).toContainText("Ada Example");
  await page.setViewportSize({ width: 1440, height: 900 });
  await expect(table.getByRole("columnheader")).toHaveText([
    "Work items",
    "Areas",
    "Releases",
    "Owner",
    "Changed",
  ]);
  await expect(row("Faster indexing").getByRole("cell")).toContainText([
    "Search",
    "Autumn release",
    "Ada Example",
  ]);

  // Pointing at a record lights every occurrence of it.
  const searchChips = table.getByRole("button", { name: "Search", exact: true });
  await expect(searchChips).toHaveCount(2);
  await searchChips.first().hover();
  await expect(searchChips.nth(0)).toHaveAttribute("data-highlighted", "true");
  await expect(searchChips.nth(1)).toHaveAttribute("data-highlighted", "true");
  await expect(table.getByRole("button", { name: "Billing" })).not.toHaveAttribute(
    "data-highlighted",
  );

  await chooseView(page, "Sections");
  await chooseView(page, "Trace");
  await expect(rowsControl.getByRole("radio", { name: "Work items 4" })).toBeChecked();
  await rowsControl.getByText(/^Areas/).click();
  await expect(rowsControl.getByRole("radio", { name: "Areas 3 (default)" })).toBeChecked();
});

test("a hosted group view refreshes after a record changes without reloading the frame", async ({
  page,
  request,
}) => {
  test.setTimeout(60000);
  const notePath = await vaultFile(request, "notes", "group-views", "contacts", "lin.md");
  const original = await readFile(notePath, "utf8");
  await page.goto("/notes");
  await openGroup(page, "E2E Contacts");
  const frame = bundledFrame(page);
  const contacts = frame.getByRole("table");
  await expect(contacts.getByRole("button", { name: "Lin Example" })).toBeVisible();
  await markFrame(frame);

  try {
    await save(notePath, original.replace("Lin Example", "Lin Renamed"));
    await expect(contacts.getByRole("button", { name: "Lin Renamed" })).toBeVisible({
      timeout: 30000,
    });
    await expect(contacts.getByRole("button", { name: "Lin Example" })).toHaveCount(0);
    expect(await frameMarked(frame)).toBe(true);
  } finally {
    await save(notePath, original);
  }

  await expect(contacts.getByRole("button", { name: "Lin Example" })).toBeVisible({
    timeout: 30000,
  });
});

test("editing a repository view's folder reloads only the views from that folder", async ({
  page,
  context,
  request,
}) => {
  test.setTimeout(60000);
  const sourcePath = await vaultFile(request, ".rhizome", "views", "e2e-groups", "marker.tsx");
  const original = await readFile(sourcePath, "utf8");

  await page.goto("/notes");
  await openGroup(page, "E2E Planning");
  await chooseView(page, "Planning notes");
  const edited = customFrame(page);
  await expect(edited.getByRole("heading", { name: "Planning notes", exact: true })).toBeVisible();
  await markFrame(edited);

  // Another repository view, from another folder, in a second window.
  const other = await context.newPage();
  await other.goto("/notes");
  const collections = other.getByRole("region", { name: "Collections" });
  await collections.getByRole("button", { name: "Expand E2E Views", exact: true }).click();
  await collections.getByRole("button", { name: "View demo efforts (2)", exact: true }).click();
  const untouched = customFrame(other);
  await expect(untouched.getByRole("heading", { name: "Demo dashboard" })).toBeVisible();
  await markFrame(untouched);

  try {
    await save(
      sourcePath,
      original.replace("<h1>Planning notes</h1>", "<h1>Planning notes, edited</h1>"),
    );
    await expect(
      edited.getByRole("heading", { name: "Planning notes, edited", exact: true }),
    ).toBeVisible({ timeout: 30000 });
    expect(await frameMarked(edited)).toBe(false);
    expect(await frameMarked(untouched)).toBe(true);
  } finally {
    await save(sourcePath, original);
  }

  await expect(edited.getByRole("heading", { name: "Planning notes", exact: true })).toBeVisible({
    timeout: 30000,
  });
});
