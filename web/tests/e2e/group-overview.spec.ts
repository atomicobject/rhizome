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

test("group Overview lists its types beside the map, opens each in the leaf, and switches to the matrix", async ({
  page,
}) => {
  await page.goto("/notes");
  await openGroup(page, "E2E Planning");
  await chooseView(page, "Overview");
  const frame = bundledFrame(page);
  const table = frame.getByRole("table", { name: "E2E Planning by type" });
  const leaf = frame.getByRole("region", { name: "Open record" });
  const map = leaf.getByRole("group", { name: "E2E Planning map" });

  // The answer comes first, then every type with its counts, then what they link with outside.
  await expect(frame.getByText(/^8 notes of 4 types, with/)).toBeVisible();
  await expect(table.getByRole("heading")).toHaveText([
    /^Work items/,
    /^Other types/,
    "Outside the group",
  ]);
  await expect(table.getByRole("row", { name: /^Bugs 1 1 problem/ })).toBeVisible();
  await expect(table.getByRole("row", { name: /^Contacts 3 links/ })).toBeVisible();

  // A list row is one line, so the whole group stays in the first screenful.
  for (const row of await table
    .getByRole("row")
    .filter({ has: frame.locator("time") })
    .all())
    expect((await row.boundingBox())!.height).toBeLessThanOrEqual(37);

  // The map draws each type once, inside its own pane, with every name whole.
  await expect(map).toBeVisible();

  for (const name of [/^Areas, 3 notes/, /^Stories, 3 notes/, /^Bugs, 1 note/, /^Releases, 1 note/])
    await expect(map.getByRole("button", { name })).toHaveCount(1);
  await expect(
    map.getByRole("button", { name: "Contacts, outside the group, 3 links" }),
  ).toHaveCount(1);
  expect(
    await map.evaluate((svg) => {
      const pane = svg.getBoundingClientRect();

      return [...svg.querySelectorAll("text")].flatMap((label) => {
        const box = label.getBoundingClientRect();

        return box.left < pane.left ||
          box.right > pane.right ||
          box.top < pane.top ||
          box.bottom > pane.bottom
          ? [label.textContent]
          : [];
      });
    }),
  ).toEqual([]);
  await feedbackScreenshot(page, "map-light");
  await page.emulateMedia({ colorScheme: "dark" });
  await feedbackScreenshot(page, "map-dark");
  await page.emulateMedia({ colorScheme: "light" });

  // The first type is open, and a map node opens its own row.
  await expect(leaf.getByRole("heading", { level: 2 })).toHaveText("3 stories");
  await map.getByRole("button", { name: /^Areas,/ }).click();
  await expect(leaf.getByRole("heading", { level: 2 })).toHaveText("3 areas");
  await expect(map.getByRole("button", { name: /^Areas,/ })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  await expect(page).toHaveURL(/open=/);

  // Ada is the typed owner of one work item and watches another from outside;
  // Lin is named only in a body link.
  await table.getByRole("button", { name: "Contacts", exact: true }).click();
  await expect(leaf.getByRole("heading", { level: 2 })).toHaveText("3 links with contacts");
  await expect(leaf).toContainText("Ada Example");
  await expect(leaf).toContainText("Lin Example");

  await leaf.getByRole("radio", { name: "Matrix" }).locator("xpath=..").click();
  await expect(leaf.getByRole("table").getByRole("rowheader", { name: "Stories" })).toBeVisible();

  // The leaf's action opens the type's collection.
  await table.getByRole("button", { name: "Areas", exact: true }).click();
  await leaf.getByRole("button", { name: "Open the list" }).click();
  await expect(page.getByRole("heading", { name: "Areas", exact: true })).toBeVisible();
});

test("a group whose types never link has no map", async ({ page }) => {
  await page.goto("/notes");
  await openGroup(page, "E2E Library");
  await chooseView(page, "Overview");
  const frame = bundledFrame(page);
  await expect(frame.getByRole("table", { name: "E2E Library by type" })).toBeVisible();
  await expect(frame.getByRole("heading", { name: "1 article" })).toBeVisible();
  await expect(frame.getByRole("group", { name: /map$/ })).toHaveCount(0);
  await expect(frame.getByRole("radio", { name: "Matrix" })).toHaveCount(0);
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
  const table = frame.getByRole("table", { name: "All notes by type" });
  await expect(table).toBeVisible();
  await expect(leaf.getByRole("group", { name: "All notes map" })).toBeVisible();

  // Every group is a band, and the folders of notes without a type follow the types.
  await table.getByRole("button", { name: "communities", exact: true }).click();
  await expect(leaf.getByRole("heading", { level: 2 })).toContainText("communities");

  // The list, its rows and the page all stay inside the window, however narrow.
  for (const width of [1000, 390]) {
    await page.setViewportSize({ width, height: 820 });
    await expect(
      frame.getByRole("table", { name: "All notes by type", includeHidden: true }),
    ).toHaveCount(1);
    expect(
      await frame.locator("html").evaluate((html) => html.scrollWidth - html.clientWidth),
    ).toBe(0);
  }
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
