import { expect, test } from "./fixtures";
import { bundledFrame, feedbackScreenshot, openGroup } from "./groupViewHelpers";
import { chooseView, expectView } from "./workspaceView";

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

test("group Overview maps member types, lists members and outside notes, and switches to the matrix", async ({
  page,
}) => {
  await page.goto("/notes");
  await openGroup(page, "E2E Planning");
  await chooseView(page, "Overview");
  const frame = bundledFrame(page);

  const map = frame.getByRole("region", { name: "Map" });
  await expect(map.getByRole("group", { name: "E2E Planning map" })).toBeVisible();

  for (const name of ["Areas", "Releases", "Work items"])
    await expect(map.getByRole("button", { name: new RegExp(`^${name}\\b`) })).toHaveCount(1);

  const arcs = map.locator(".gv-map-arc");
  expect(await arcs.count()).toBeGreaterThan(0);

  for (const arc of await arcs.all()) {
    expect(
      Number.parseFloat(await arc.evaluate((el) => getComputedStyle(el).strokeWidth)),
    ).toBeGreaterThanOrEqual(4);
  }

  await expect(map.locator(".gv-legend-ring")).not.toContainText(["ring:"]);
  await feedbackScreenshot(page, "map-light");
  await page.emulateMedia({ colorScheme: "dark" });
  await feedbackScreenshot(page, "map-dark");
  await page.emulateMedia({ colorScheme: "light" });

  const members = frame.getByRole("region", { name: "Members" });
  await expect(
    members.getByRole("columnheader", { name: "Records linked", exact: true }),
  ).toBeVisible();
  await expect(members.getByRole("columnheader", { name: "Links", exact: true })).toBeVisible();

  for (const edge of await frame.locator(".gv-map-edge").all()) {
    await expect(edge.locator("line")).toHaveCount(1);
    await expect(edge.locator(".gv-map-hit")).toHaveCSS("stroke", "rgba(0, 0, 0, 0)");
  }

  for (const name of ["Areas", "Releases", "Work items"])
    await expect(members.getByRole("button", { name, exact: true })).toBeVisible();

  const layout = await members.evaluate((section) => {
    const container = section.closest(".gv-ov--group")!;
    const map = container.querySelector(".gv-ov-main")!;

    return {
      width: section.getBoundingClientRect().width,
      containerWidth: container.getBoundingClientRect().width,
      gap: section.getBoundingClientRect().top - map.getBoundingClientRect().bottom,
      rows: [...section.querySelectorAll("tbody tr")].map(
        (row) => row.getBoundingClientRect().height,
      ),
    };
  });

  expect(layout.width).toBe(layout.containerWidth);
  expect(layout.gap).toBeLessThanOrEqual(40);

  for (const height of layout.rows) expect(height).toBeLessThanOrEqual(36);

  // Ada is the typed owner of one work item and watches another from outside;
  // Lin is named only in a body link.
  const outside = frame.getByRole("region", { name: "Outside the group" });
  const more = outside.getByRole("button", { name: /Show \d+ (?:more|notes?)/ });

  if (await more.isVisible()) await more.click();
  await expect(outside).toContainText("Ada Example");
  await expect(outside).toContainText("Lin Example");
  await expect(outside.locator(".gv-changes")).toHaveCSS("max-height", "none");

  await map.getByRole("radio", { name: "Matrix" }).locator("xpath=..").click();

  const matrix = map.getByRole("table");
  await expect(matrix.getByRole("rowheader", { name: "Work items" })).toBeVisible();

  // A member name opens its collection.
  await members.getByRole("button", { name: "Areas", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Areas", exact: true })).toBeVisible();
});

test("All notes opens on Home, which opens a group, and offers Briefing and Overview", async ({
  page,
}) => {
  await page.goto("/notes");
  await expectView(page, "Home");
  const groups = page.getByRole("navigation", { name: "In this vault" });
  await expect(groups.getByRole("button", { name: /^E2E Planning/ })).toBeVisible();
  // A vault with areas leads with them; its groups and their types follow.
  await page.getByRole("button", { name: "Browse all notes" }).click();
  const types = page.getByRole("table", { name: "All notes by type" });
  await expect(types.getByRole("heading", { level: 2 }).first()).toHaveText(/^Areas/);
  await expect(types.getByRole("heading", { name: /^E2E Planning/ })).toBeVisible();
  await page.getByRole("button", { name: "Browse all notes" }).click();
  await groups.getByRole("button", { name: /^E2E Planning/ }).click();
  await expect(page.getByRole("heading", { name: "E2E Planning", exact: true })).toBeVisible();
  await expectView(page, "Briefing");

  await page.goto("/notes");
  await expectView(page, "Home");
  await chooseView(page, "Briefing");
  const frame = bundledFrame(page);

  await expect(frame.getByRole("button", { name: "Check again" })).toBeVisible();

  for (const name of [/^Missing required fields/, /^Active/])
    await expect(frame.getByRole("heading", { name })).toBeVisible();

  // The first case is open, with the note behind it and its exact set in Problems.
  const leaf = frame.getByRole("region", { name: "Open record" });
  await expect(leaf.getByRole("link", { name: "bug-crash" })).toBeVisible();
  await expect(leaf.getByRole("button", { name: "Open it in Problems" })).toBeVisible();

  await expect(page.locator("canvas")).toHaveCount(0);

  await chooseView(page, "Overview");
  await expect(frame.getByRole("region", { name: "Map" })).toBeVisible();
  await expect(frame.getByRole("region", { name: "Untyped notes by folder" })).toBeVisible();
  const members = frame.getByRole("region", { name: "Members" });
  await expect(members).toBeVisible();

  // In a narrow window every table cell keeps its own content, Members spans
  // the Overview, and only the Members table scrolls sideways, never the page.
  await page.setViewportSize({ width: 1000, height: 820 });
  await expect(members.getByRole("row", { name: /Untyped/ })).toBeVisible();
  const folder = frame.locator(".gv-ov-folders tbody button").first();
  await folder.evaluate((button) => {
    button.textContent = "attachments/";
  });
  expect(
    await folder.evaluate((button) => button.getBoundingClientRect().height),
  ).toBeLessThanOrEqual(
    (await folder.evaluate((button) => Number.parseFloat(getComputedStyle(button).lineHeight))) + 1,
  );
  await frame
    .locator(".gv-ov-folders tbody button")
    .first()
    .evaluate((button) => {
      button.textContent = "averylongunbrokenfoldername".repeat(8);
    });

  const layout = await members.evaluate((section) => {
    const doc = section.ownerDocument;

    const spills = [...doc.querySelectorAll(".gv-ov-table td, .gv-ov-folders td")].flatMap(
      (cell) => {
        const right = cell.getBoundingClientRect().right;

        return [...cell.querySelectorAll("*")].some(
          (child) =>
            child.getBoundingClientRect().width > 0 &&
            child.getBoundingClientRect().right > right + 1,
        )
          ? [cell.closest("tr")?.textContent?.trim() ?? ""]
          : [];
      },
    );

    return {
      spills,
      width: section.getBoundingClientRect().width,
      overview: section.closest(".gv-ov")!.getBoundingClientRect().width,
      pageOverflow: doc.documentElement.scrollWidth - doc.documentElement.clientWidth,
    };
  });

  expect(layout.spills).toEqual([]);
  expect(layout.width).toBe(layout.overview);
  expect(layout.pageOverflow).toBe(0);
});

for (const { time, heading } of [
  { time: "2026-10-05T23:59:00-04:00", heading: "1m" },
  { time: "2026-10-06T00:01:00-04:00", heading: "3m" },
]) {
  test(`Briefing dates a recent change by its age (${heading}) across midnight`, async ({
    page,
  }) => {
    await page.clock.setFixedTime(new Date(time));
    await page.goto("/notes");
    await openGroup(page, "E2E Planning");
    await expectView(page, "Briefing");

    const frame = bundledFrame(page);
    // Too few days changed for a heading each, so one band holds them all.
    await expect(frame.getByRole("heading", { name: /^Recently changed/ })).toBeVisible();
    const saved = frame.getByRole("row", { name: /notes saved together/ }).locator("time");
    await expect(saved).toHaveAttribute("datetime", "2026-10-06T03:58:00.000Z");
    await expect(saved.locator("span[aria-hidden]")).toHaveText(heading);
  });
}
