import { expect, test } from "./fixtures";

test("replays queued narrative typing and discards back to disk", async ({ page }) => {
  let releaseFirst: () => void = () => {};

  const firstResponseGate = new Promise<void>((resolve) => {
    releaseFirst = resolve;
  });

  let firstArrived: () => void = () => {};

  const firstResponseArrived = new Promise<void>((resolve) => {
    firstArrived = resolve;
  });

  await page.route("**/api/v1/edit-sessions", async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    const response = await route.fetch();
    firstArrived();
    await firstResponseGate;
    await route.fulfill({ response });
  });
  await page.goto("/notes?note=notes%2Fspecs%2Fsearch-rewrite.md#%5Estory-001");
  await expect(page.locator(".rz-leaf-title:visible")).toHaveText("Stable typed retrieval");
  await expect(page.getByText("Choose a note").filter({ visible: true })).toHaveCount(0);
  await page.getByRole("button", { name: "Edit fields", exact: true }).click();
  const editor = page.getByRole("textbox", { name: "Narrative markdown" });
  await expect(editor).toBeVisible();
  const editorText = async () => (await editor.locator(".cm-line").allTextContents()).join("\n");

  const replaceEditorText = async (text: string) => {
    await editor.click();
    await editor.press("ControlOrMeta+A");
    await page.keyboard.insertText(text);
  };

  const original = await editorText();
  const firstEdit = `${original}\n\nFirst queued edit. `;
  const secondEdit = `${original}\n\nSecond queued edit with a different length.`;
  await replaceEditorText(firstEdit);
  await firstResponseArrived;
  await replaceEditorText(secondEdit);

  const stagedResponse = page.waitForResponse(
    (response) => response.url().endsWith("/stage") && response.request().method() === "POST",
  );

  releaseFirst();
  const response = await stagedResponse;
  expect(response.ok(), await response.text()).toBe(true);
  await expect(page.getByRole("button", { name: "Save", exact: true })).toBeEnabled();
  await expect.poll(editorText).toBe(secondEdit);
  await expect(page.locator(".ontology-edit-bar__error")).toHaveCount(0);
  page.on("dialog", (dialog) => dialog.accept());
  await page.getByRole("button", { name: "Discard", exact: true }).click();
  await expect(page.getByRole("button", { name: "Edit fields", exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Edit fields", exact: true }).click();
  await expect.poll(editorText).toBe(original);
});

for (const width of [1440, 1100]) {
  for (const appearance of ["light", "dark"]) {
    test(`keeps note headings aligned while editing at ${width} ${appearance}`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 900 });
      await page.goto("/notes?note=notes%2Fspecs%2Fsearch-rewrite.md");
      await page.evaluate(
        (value) => (document.documentElement.dataset.appearance = value),
        appearance,
      );
      const headings = page.locator(".body-section__title:visible");
      await expect(headings.first()).toBeVisible();

      const textPositions = () =>
        headings.evaluateAll((elements) =>
          elements.map((element) => {
            const text = Array.from(element.childNodes).find(
              (node) => node.nodeType === Node.TEXT_NODE && node.textContent?.trim(),
            );

            if (!text) throw new Error("Section heading has no title text");
            const range = document.createRange();
            range.selectNodeContents(text);

            return range.getBoundingClientRect().x;
          }),
        );

      const before = await textPositions();
      await page.getByRole("button", { name: "Edit", exact: true }).click();
      await expect(page.locator(".note-property-pencil").first()).toBeVisible();
      expect(await textPositions()).toEqual(before);
    });

    test(`keeps property labels aligned while editing at ${width} ${appearance}`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 900 });
      await page.goto("/notes?note=notes/type-views/meetings/2026-10-02-lantern.md");
      await page.evaluate(
        (value) => (document.documentElement.dataset.appearance = value),
        appearance,
      );
      const labels = page.locator(".ontology-properties__key:visible");
      await expect(labels.filter({ hasText: "Attendees" })).toBeVisible();

      // Editing adds the fields that have no value; the others stay in place.
      const positions = async () =>
        Object.fromEntries(
          await labels.evaluateAll((elements) =>
            elements.map((element) => [element.textContent, element.getBoundingClientRect().x]),
          ),
        );

      const before = await positions();
      await page.getByRole("button", { name: "Edit", exact: true }).click();
      await expect(page.locator(".widget-date-editor").first()).toBeVisible();
      expect(await positions()).toMatchObject(before);
    });
  }
}
