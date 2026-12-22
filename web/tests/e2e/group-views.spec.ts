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
    bundledFrame(page)
      .getByRole("region", { name: "Contacts" })
      .getByRole("button", { name: "Ada Example" }),
  ).toBeVisible();
  // Switching between bundled views and groups reuses the same experience frame.
  await expect(page.locator("iframe.experience-frame")).toHaveCount(1);
  expect(await frameMarked(bundledFrame(page))).toBe(true);

  await chooseView(page, "Overview");
  await expect(bundledFrame(page).getByRole("region", { name: "Map" })).toBeVisible();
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

test("Sections renders member tables from metadata and navigates to records, collections, and issues", async ({
  page,
}) => {
  await page.goto("/notes");
  await openGroup(page, "E2E Planning");
  await chooseView(page, "Sections");
  const frame = bundledFrame(page);

  const work = frame.getByRole("region", { name: "Work items" });
  await expect(work.getByRole("columnheader")).toHaveText(["Title", "Type", "Status", "Changed"]);

  const indexing = work
    .getByRole("row")
    .filter({ has: frame.getByRole("button", { name: "Faster indexing" }) });

  await expect(indexing.getByRole("cell")).toContainText(["Faster indexing", "Story", "Doing"]);

  const crash = work
    .getByRole("row")
    .filter({ has: frame.getByRole("button", { name: "Crash on empty vault" }) });

  await expect(crash.getByRole("cell")).toContainText(["Crash on empty vault", "Bug", "Blocked"]);
  // Most advanced first: blocked, doing, backlog, then done (terminal) last.
  await expect(work.locator("tbody tr").getByRole("button", { name: /^[A-Z]/ })).toHaveText([
    "Crash on empty vault",
    "Faster indexing",
    "Pinned filters",
    "Invoice export",
  ]);

  // The hierarchical Areas type renders as a tree: Search nests under Platform.
  const areas = frame.getByRole("region", { name: "Areas" });
  await expect(areas.locator("tbody tr")).toHaveCount(3);
  const search = areas.locator("tbody tr").filter({ hasText: "under Platform" });
  await expect(search.getByRole("button", { name: "Search", exact: true })).toBeVisible();
  await expect(search).toHaveAttribute("data-depth", "1");
  await expect(areas.locator("tbody tr").nth(2)).toContainText("Search");
  await expect(areas.locator("tbody tr").nth(1)).toContainText("Platform");

  // A record title opens the record in a tab.
  await indexing.getByRole("button", { name: "Faster indexing" }).click();
  await expect(page).toHaveURL(/note=notes%2Fgroup-views%2Fwork%2Fstory-indexing\.md/);
  await expect(
    page
      .getByRole("tablist", { name: "Open notes" })
      .getByRole("tab", { name: /Faster indexing|story-indexing/ }),
  ).toHaveCount(1);

  // A type header opens the collection.
  await page.goBack();
  await expect(work.getByRole("button", { name: "Work items", exact: true })).toBeVisible();
  await work.getByRole("button", { name: "Work items", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Work items", exact: true })).toBeVisible();

  // Issue counts open the issues panel scoped to the member or the record.
  await page.goBack();
  await work.locator("header").getByRole("button", { name: "1 issue" }).click();
  const problems = page.getByRole("region", { name: "Problems" });
  await expect(problems.locator(".rz-answer")).toContainText(
    "1 issue in 1 file for interface GvWork",
  );
  await expect(problems.locator("[data-row] .rz-row-title")).toHaveCount(1);
  await expect(problems.locator("[data-row] .rz-row-title")).toContainText("severity");
  await page.goBack();
  await crash.getByRole("button", { name: "1 issue" }).click();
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

  // Each record with findings is listed once, every finding on it explained.
  const findings = frame.getByRole("region", { name: "Findings by record" });

  const finding = (title: string) =>
    findings.locator(".gv-finding").filter({ has: frame.getByRole("heading", { name: title }) });

  await expect(finding("Crash on empty vault")).toContainText("Severity is missing");
  await expect(finding("Crash on empty vault")).toContainText("Stage is blocked");
  await expect(finding("Billing")).toContainText("Health is strained");
  // Optional fields are checks, not findings.
  await expect(findings).not.toContainText("lead");
  const checks = frame.getByRole("region", { name: "Optional checks" });
  await expect(checks.locator(".gv-row").filter({ hasText: "2 areas have no lead" })).toContainText(
    "Billing and Search",
  );

  const motion = frame.getByRole("region", { name: "Active work" });
  await expect(motion.locator(".gv-row")).toHaveCount(2);
  // The fixture's records share one change time, so their order is not fixed.
  await expect(motion.locator(".gv-row").filter({ hasText: "Faster indexing" })).toHaveCount(1);
  await expect(motion.locator(".gv-row").filter({ hasText: "Crash on empty vault" })).toHaveCount(
    1,
  );

  const recent = frame.getByRole("region", { name: "Recent changes" });
  const burst = recent.getByRole("button", { name: /^Show the \d+ notes$/ }).first();
  await burst.click();
  await expect(recent.getByRole("button", { name: "Autumn release" })).toBeVisible();
  await expect(
    recent.getByRole("button", { name: /^Hide the \d+ notes$/ }).first(),
  ).toHaveAttribute("aria-expanded", "true");
  await feedbackScreenshot(page, "grouped-changes");
  await recent
    .getByRole("button", { name: /^Hide the \d+ notes$/ })
    .first()
    .click();
  await expect(recent.getByRole("button", { name: "Autumn release" })).toHaveCount(0);

  // A record opens in a tab.
  await motion.getByRole("button", { name: "Faster indexing", exact: true }).click();
  await expect(page).toHaveURL(/note=notes%2Fgroup-views%2Fwork%2Fstory-indexing\.md/);
  await expect(
    page.getByRole("tablist", { name: "Open notes" }).getByRole("tab", { name: /Faster indexing/ }),
  ).toHaveCount(1);

  // A finding's Inspect opens the issues on its record.
  await page.goBack();
  await finding("Crash on empty vault").getByRole("button", { name: "Inspect issue" }).click();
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

  const row = (title: string) =>
    table.getByRole("row").filter({ has: frame.getByRole("rowheader", { name: title }) });

  // Areas is the hierarchical type that work items link to, so it is the default.
  await expect(rowsControl.getByRole("radio", { name: "Areas 3 (default)" })).toBeChecked();
  await expect(
    frame.locator(".gv-toolbar").getByRole("radiogroup", { name: "Rows" }),
  ).toBeVisible();
  await expect(table.getByRole("radiogroup", { name: "Rows" })).toHaveCount(0);
  await expect(table.locator("thead th:not(.gv-trace-spine)")).toHaveText([
    /^Work items/,
    /^Releases/,
  ]);

  // Search nests under Platform, whose cells roll up the subtree.
  const platform = row("Rows under Platform Platform");
  const search = row("Search , under Platform");
  await expect(search).toHaveAttribute("data-depth", "1");
  await expect(platform.getByRole("cell")).toHaveText([
    "BlockedCrash on empty vault3 in subtree",
    "1 in subtree",
  ]);
  const twisty = platform.getByRole("button", { name: "Rows under Platform" });
  await twisty.click();
  await expect(twisty).toHaveAttribute("aria-expanded", "false");
  await expect(search).toHaveCount(0);
  await expect(platform).toContainText("1 nested");
  await twisty.click();
  await expect(search).toBeVisible();

  // The release links to a work item, not to the area, so it is indirect.
  await expect(search.getByRole("button", { name: "Autumn release (indirect)" })).toBeVisible();
  await expect(search.getByRole("button", { name: /Faster indexing/ })).not.toContainText(
    "indirect",
  );

  // Rows switch to another member; the choice lasts for the session.
  await rowsControl.getByText(/^Work items/).click();
  await expect(rowsControl.getByRole("radio", { name: "Work items 4" })).toBeChecked();
  await expect(table.locator("thead th:not(.gv-trace-spine)")).toHaveText([
    /^Areas/,
    /^Releases/,
    /^Owner.*1 of 4 work items have owner/,
  ]);
  await expect(row("Faster indexing").getByRole("cell")).toHaveText([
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
  const contacts = frame.getByRole("region", { name: "Contacts" });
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
