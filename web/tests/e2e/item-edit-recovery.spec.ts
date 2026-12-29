import { readFileSync, writeFileSync } from "node:fs";
import path from "node:path";
import type { Route } from "@playwright/test";
import { expect, test as base, type Locator, type Page } from "./fixtures";
import { recordFragments } from "./workspaceView";

const notePath = "notes/meetings/sprint-planning.md";

const fixture = new URL(
  `../../../testdata/integration/python-app/vault/${notePath}`,
  import.meta.url,
);

const target = "Follow up on dashboard rollout";

const sibling = "Check release plan";

const sessions = "**/api/v1/edit-sessions";

const stage = `${sessions}/*/stage`;

type Note = {
  file: string;
  inserted: string;
  bothDone: string;
  targetDoneAfterInsert: string;
  blocked: string;
};

const test = base.extend<{ note: Note }>({
  note: async ({ page, request }, use) => {
    const status = await (await request.get("/api/v1/status")).json();
    const file = path.join(status.vaultPath, notePath);
    const original = readFileSync(file, "utf8");
    const earlier = `- [ ] ${sibling} #editable-action-item\n  status:: open\n`;

    const source = readFileSync(fixture, "utf8").replace(
      `- [ ] ${target}`,
      earlier + `- [ ] ${target}`,
    );

    // Equal-length rows put the sibling exactly where the target was clicked.
    const inserted = source.replace(
      earlier,
      earlier.replace(sibling, "Draft release plan") + earlier,
    );

    try {
      writeFileSync(file, source);
      await openTarget(page, 3);
      await use({
        file,
        inserted,
        bothDone: source.replaceAll("- [ ]", "- [x]"),
        targetDoneAfterInsert: inserted.replace(`- [ ] ${target}`, `- [x] ${target}`),
        blocked: source.replace("status:: open", "status:: blocked"),
      });
    } finally {
      writeFileSync(file, original);
      await expect.poll(() => recordFragments(request)).toHaveLength(2);
    }
  },
});

async function openTarget(page: Page, count: number) {
  await expect.poll(() => recordFragments(page.request)).toHaveLength(count);
  const fragment = (await recordFragments(page.request)).at(-2);

  await page.goto(`/notes?note=${encodeURIComponent(notePath)}#${fragment}`);
  await expect(page.locator(".record-page .rz-leaf-title")).toHaveText(target);
}

async function selectItem(page: Page, name: string) {
  const list = page.getByRole("table", { name: "Records in Sprint Planning" });
  await list.getByRole("button", { name }).click();
  await expect(page.locator(".record-page .rz-leaf-title")).toContainText(name);
}

const markDone = (page: Page) => page.getByRole("button", { name: /Mark done/ });

const reopen = (page: Page) => page.getByRole("button", { name: /Reopen/ });

const save = (page: Page) => page.getByRole("button", { name: "Save", exact: true });

const reloadAlert = (page: Page) => page.getByRole("alert").filter({ hasText: /reload/i });

async function clickAndWait(button: Locator, endpoint: string) {
  const [response] = await Promise.all([button.page().waitForResponse(endpoint), button.click()]);

  return response;
}

async function stageClick(button: Locator, endpoint = stage) {
  const response = await clickAndWait(button, endpoint);
  expect(response.ok(), await response.text()).toBe(true);
  await expect(save(button.page())).toBeEnabled();
}

async function checkTarget(page: Page) {
  await stageClick(markDone(page), sessions);
  await expect(reopen(page)).toBeVisible();
}

async function moveCheckedTarget(page: Page) {
  await checkTarget(page);
  await selectItem(page, sibling);
  const status = page.locator('.record-page [data-field="status"]');
  await stageClick(status.getByRole("button", { name: "Blocked" }));
  await selectItem(page, target);
  await expect(reopen(page)).toBeVisible();
}

async function saveAndCheck(page: Page, file: string, expected: string) {
  const response = await clickAndWait(save(page), `${sessions}/*/commit`);

  expect(response.ok(), await response.text()).toBe(true);
  expect(readFileSync(file, "utf8")).toBe(expected);
}

async function insertOnClick(page: Page, note: Note, endpoint: string) {
  await page.route(
    endpoint,
    async (route) => {
      writeFileSync(note.file, note.inserted);
      await route.continue();
    },
    { times: 1 },
  );
  const response = await clickAndWait(markDone(page), endpoint);
  expect(response.ok()).toBe(false);
  await expect(reloadAlert(page)).toBeVisible();
  expect(readFileSync(note.file, "utf8")).toBe(note.inserted);
}

test("Make linkable refuses a stale item and saves the reopened one", async ({ page, note }) => {
  const button = page.getByRole("button").filter({ hasText: "Make linkable" });
  await page.route(
    sessions,
    async (route) => {
      writeFileSync(note.file, note.inserted);
      await route.continue();
    },
    { times: 1 },
  );

  const refused = await clickAndWait(button, sessions);
  expect(refused.status()).toBe(400);
  await expect(reloadAlert(page)).toBeVisible();
  expect(readFileSync(note.file, "utf8")).toBe(note.inserted);

  await openTarget(page, 4);
  const staged = await clickAndWait(button, sessions);
  expect(staged.ok(), await staged.text()).toBe(true);
  const { blockId } = (await staged.json()).ops[0];
  expect(blockId).toBeTruthy();
  const line = `- [ ] ${target} #editable-action-item`;
  await saveAndCheck(page, note.file, note.inserted.replace(line, `${line} ^${blockId}`));
});

test("Mark done refuses a displaced item and succeeds after reopening the target", async ({
  page,
  note,
}) => {
  await insertOnClick(page, note, sessions);
  await openTarget(page, 4);
  await checkTarget(page);
  await saveAndCheck(page, note.file, note.targetDoneAfterInsert);
});

test("refusing a stale second click preserves the first edit", async ({ page, note }) => {
  await checkTarget(page);
  await selectItem(page, sibling);
  await insertOnClick(page, note, stage);
  await saveAndCheck(page, note.file, note.targetDoneAfterInsert);
});

test("Reopen after a sibling grows saves only the sibling edit", async ({ page, note }) => {
  await moveCheckedTarget(page);
  await stageClick(reopen(page));
  await saveAndCheck(page, note.file, note.blocked);
});

test("Save includes both visible edits after a refused partial discard", async ({ page, note }) => {
  await moveCheckedTarget(page);
  await page.getByRole("button", { name: "Review" }).click();
  const change = page.getByRole("listitem").filter({ hasText: "done" });

  await page.route(stage, async (route) => {
    const request = route.request().postDataJSON();
    expect(request.replace).toBe(true);
    expect(request.ops).toHaveLength(1);
    await route.continue({
      postData: JSON.stringify({ ...request, expectedRevision: request.expectedRevision - 1 }),
    });
  });
  await change.getByRole("button", { name: "Discard this change" }).click();
  await expect(page.getByRole("alert")).toContainText("edit session revision changed");
  await expect(save(page)).toBeEnabled();
  const count = await page.locator(".ontology-edit-bar__stats").innerText();
  const saved = await clickAndWait(save(page), `${sessions}/*/commit`);
  expect(saved.ok(), await saved.text()).toBe(true);
  const expected = note.blocked.replace(`- [ ] ${target}`, `- [x] ${target}`);
  expect(readFileSync(note.file, "utf8")).toBe(expected);
  await page.reload();
  await expect(save(page)).toHaveCount(0);
  expect(count).toContain("2 changes");
  expect(saved.request().postDataJSON().snapshot.ops).toHaveLength(2);
});

async function reloadDuringStage(button: Locator, interrupt: (route: Route) => Promise<void>) {
  const page = button.page();
  let hold!: (route: Route) => void;

  const held = new Promise<Route>((resolve) => {
    hold = resolve;
  });

  await page.route(stage, hold, { times: 1 });
  await button.click();
  const route = await held;

  try {
    await interrupt(route);

    const [preview] = await Promise.all([
      page.waitForResponse(`${sessions}/*/preview`),
      page.reload({ waitUntil: "domcontentloaded" }),
    ]);

    expect(preview.ok(), await preview.text()).toBe(true);
  } finally {
    await route.abort();
  }

  await expect(save(page)).toBeEnabled();
}

for (const source of ["unchanged", "stale"]) {
  test(`after session loss, recheck the pending click against ${source} source`, async ({
    page,
    note,
  }) => {
    await checkTarget(page);
    await selectItem(page, sibling);
    await reloadDuringStage(markDone(page), async (route) => {
      const url = route.request().url();
      const session = url.slice(0, -"/stage".length);

      await expect(await page.request.delete(session)).toBeOK();

      if (source === "stale") writeFileSync(note.file, note.inserted);
    });

    if (source === "stale") await expect(reloadAlert(page)).toBeVisible();
    const expected = source === "stale" ? note.targetDoneAfterInsert : note.bothDone;
    await saveAndCheck(page, note.file, expected);
  });
}

test("reload after the server accepts Reopen keeps the moved item open", async ({ page, note }) => {
  await moveCheckedTarget(page);
  await reloadDuringStage(reopen(page), async (route) => {
    await expect(await route.fetch()).toBeOK();
  });
  await saveAndCheck(page, note.file, note.blocked);
});

test("a lost Save reply confirms only its own edit after session loss", async ({ page, note }) => {
  await checkTarget(page);
  const commit = `${sessions}/*/commit`;
  let capture!: (route: Route) => void;

  const held = new Promise<Route>((resolve) => {
    capture = resolve;
  });

  await page.route(commit, capture, { times: 1 });
  await save(page).click();
  const route = await held;
  const first = route.request().postDataJSON();
  expect(first.expectedRevision).toBeGreaterThan(0);
  expect(first.expectedWitness).toBeTruthy();

  const status = page.locator('.record-page [data-field="status"]');
  await status.getByRole("button", { name: "Blocked" }).click();
  const applied = await route.fetch();
  expect(applied.ok(), await applied.text()).toBe(true);
  expect((await applied.json()).committedWitness).toBe(first.expectedWitness);
  const checked = note.bothDone.replace(`- [x] ${sibling}`, `- [ ] ${sibling}`);
  expect(readFileSync(note.file, "utf8")).toBe(checked);
  await route.abort();
  await expect(save(page)).toBeEnabled();

  const session = route.request().url().slice(0, -"/commit".length);
  await expect(await page.request.delete(session)).toBeOK();

  const [replayed] = await Promise.all([
    page.waitForResponse(commit),
    page.reload({ waitUntil: "domcontentloaded" }),
  ]);

  expect(replayed.request().postDataJSON()).toEqual(first);
  expect((await replayed.json()).committedWitness).toBe(first.expectedWitness);
  await expect(save(page)).toBeEnabled();
  await saveAndCheck(
    page,
    note.file,
    checked.replace(
      `- [x] ${target} #editable-action-item\n  status:: open`,
      `- [x] ${target} #editable-action-item\n  status:: blocked`,
    ),
  );
});

test("failed restore and a dropped Save request keep the checked item available", async ({
  page,
  note,
}) => {
  await checkTarget(page);
  const original = readFileSync(note.file, "utf8");
  const preview = `${sessions}/*/preview`;
  await page.route(
    preview,
    (route) =>
      route.fulfill({
        status: 503,
        json: { code: "UNAVAILABLE", error: "Cannot restore the draft yet" },
      }),
    { times: 1 },
  );

  const [failed] = await Promise.all([
    page.waitForResponse(preview),
    page.reload({ waitUntil: "domcontentloaded" }),
  ]);

  expect(failed.status()).toBe(503);
  await expect(save(page)).toBeEnabled();
  const commit = `${sessions}/*/commit`;
  await page.route(commit, (route) => route.abort(), { times: 1 });

  const [dropped] = await Promise.all([
    page.waitForEvent("requestfailed", (request) => request.url().endsWith("/commit")),
    save(page).click(),
  ]);

  expect(readFileSync(note.file, "utf8")).toBe(original);
  await expect(save(page)).toBeEnabled();
  const retried = await clickAndWait(save(page), commit);
  expect(retried.ok(), await retried.text()).toBe(true);
  const submission = dropped.postDataJSON();
  expect(submission.expectedWitness).toBeTruthy();
  expect(retried.request().postDataJSON()).toEqual(submission);
  expect((await retried.json()).committedWitness).toBe(submission.expectedWitness);
  expect(readFileSync(note.file, "utf8")).toBe(
    original.replace(`- [ ] ${target}`, `- [x] ${target}`),
  );
});

base(
  "rapid same-row view edits survive a delayed stage reply and persist after reload",
  async ({ page, request }) => {
    const status = await (await request.get("/api/v1/status")).json();
    const file = path.join(status.vaultPath, notePath);
    const original = readFileSync(file, "utf8");
    const pristine = readFileSync(fixture, "utf8");

    let unblockDone!: () => void;
    let markDoneFetched!: () => void;

    const doneGate = new Promise<void>((resolve) => {
      unblockDone = resolve;
    });

    const doneFetched = new Promise<void>((resolve) => {
      markDoneFetched = resolve;
    });

    const stageStatuses: number[] = [];

    try {
      writeFileSync(file, pristine);
      await expect
        .poll(async () => {
          const response = await request.post("/api/v1/views/e2e.action-items/execute", {
            data: {},
          });

          if (!response.ok()) return false;
          const data = await response.json();
          const row = data.rows?.find((item: { title?: string }) => item.title === target);

          return (
            Array.isArray(row?.fields?.status) &&
            row.fields.status.includes("open") &&
            row?.fields?.done === "false" &&
            Array.isArray(row?.fields?.assignedTo) &&
            row.fields.assignedTo.includes("[[notes/people/alice]]")
          );
        })
        .toBe(true);

      await page.setViewportSize({ width: 1920, height: 900 });
      await page.route(stage, async (route) => {
        const body = route.request().postDataJSON();
        const response = await route.fetch();
        stageStatuses.push(response.status());

        if (
          Array.isArray(body?.ops) &&
          body.ops.some((op: { field?: string }) => op.field === "done")
        ) {
          markDoneFetched();
          await doneGate;
        }

        await route.fulfill({ response });
      });

      await page.goto("/notes");
      await page.getByRole("button", { name: "Work", exact: true }).click();
      await page.getByRole("button", { name: "Action Items Editing Fixture", exact: true }).click();
      await expect(
        page.getByRole("heading", { name: "Action Items Editing Fixture" }),
      ).toBeVisible();

      const row = page.locator(".configured-view__row").filter({ hasText: target });
      await expect(row).toContainText("Alice", { timeout: 15_000 });

      const firstRefresh = page.waitForResponse(
        (response) =>
          response.url().includes("/api/v1/views/e2e.action-items/execute") && response.ok(),
      );

      await row.getByRole("button", { name: "Edit Status" }).click();
      await row.getByRole("combobox", { name: "Edit Status" }).selectOption("blocked");
      await expect(row.getByRole("button", { name: "Edit Status" })).toContainText(/blocked/i);
      await expect(page.locator(".ontology-edit-bar")).toContainText("1 change");
      await firstRefresh;

      await row.getByLabel("Edit Done").check();
      await expect(row.getByLabel("Edit Done")).toBeChecked();
      await doneFetched;

      await row.getByRole("button", { name: "Edit Assigned To" }).click();
      const assignee = row.getByRole("combobox", { name: "Edit Assigned To" });
      const bobOption = assignee.locator("option", { hasText: "Bob" });
      await expect(bobOption).toHaveCount(1);
      const bobValue = await bobOption.getAttribute("value");
      expect(bobValue).toBeTruthy();
      await assignee.selectOption({ value: bobValue! });

      unblockDone();

      await expect(row.getByRole("link", { name: "Bob" })).toBeVisible();
      await expect(page.locator(".ontology-edit-bar")).toContainText("3 changes");

      const commitResponse = await clickAndWait(save(page), `${sessions}/*/commit`);
      expect(commitResponse.ok(), await commitResponse.text()).toBe(true);
      await expect(page.locator(".ontology-edit-bar")).toHaveCount(0);
      expect(stageStatuses.every((code) => code === 200)).toBe(true);

      await page.reload();
      await expect(
        page.getByRole("heading", { name: "Action Items Editing Fixture" }),
      ).toBeVisible();
      const persisted = page.locator(".configured-view__row").filter({ hasText: target });
      await expect(persisted.getByRole("button", { name: "Edit Status" })).toContainText(
        /blocked/i,
      );
      await expect(persisted.getByLabel("Edit Done")).toBeChecked();
      await expect(persisted.getByRole("link", { name: "Bob" })).toBeVisible();
    } finally {
      unblockDone();
      writeFileSync(file, original);
      await expect.poll(() => recordFragments(request)).toHaveLength(2);
    }
  },
);
