import { expect, test, type Locator, type Page } from "./fixtures";

// Capture for chat citations (docs/design/chat-citations.md): the host's Cite
// action and pick mode on a native note, a sandboxed HTML note, and a
// same-origin experience frame. The composer is not part of this; the spec
// reads the window event the composer listens to.

test.describe.configure({ timeout: 60_000 });

/** Records every batch the host attaches, as the composer would receive it. */
const collect = (page: Page) =>
  page.evaluateHandle(() => {
    const store: unknown[] = [];

    window.addEventListener("rhizome:attach-citations", (event) => {
      if (event instanceof CustomEvent) store.push(...event.detail);
    });

    return store;
  });

/** Selects the first occurrence of `words` inside `root`, as dragging over them would. */
async function selectWords(root: Locator, words: string) {
  await root.evaluate((element, wanted) => {
    const doc = element.ownerDocument;
    const walker = doc.createTreeWalker(element, NodeFilter.SHOW_TEXT);

    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      const at = node.textContent?.indexOf(wanted) ?? -1;

      if (at < 0) continue;
      const range = doc.createRange();
      range.setStart(node, at);
      range.setEnd(node, at + wanted.length);
      doc.getSelection()?.removeAllRanges();
      doc.getSelection()?.addRange(range);

      return;
    }

    throw new Error(`"${wanted}" not found`);
  }, words);
}

const cite = (page: Page) => page.getByRole("button", { name: "Cite selection in chat" });

const tray = (page: Page) => page.getByRole("region", { name: "Select for chat" });

test("quotes a sentence and picks a list item in a native note", async ({ page }) => {
  await page.goto("/notes?note=notes%2Fproduct-brief.md");
  await expect(page.getByRole("heading", { name: "Product Brief" }).first()).toBeVisible();
  const citations = await collect(page);

  await selectWords(page.locator(".app-shell__main"), "A tiny TODO CLI");
  await cite(page).click();

  await page.getByRole("button", { name: "Select for chat" }).click();
  const item = page.getByText("keep a lightweight sync story for demos").first();
  await item.hover();
  await expect(page.locator(".cite-outline")).toContainText("keep a lightweight sync story");
  await item.click();
  await expect(tray(page)).toContainText("1 selected");
  // The click focuses the workspace; that must not outline the whole page.
  await expect(page.locator(".cite-outline")).toHaveCount(1);
  await page.screenshot({ path: test.info().outputPath("native-note-pick.png") });
  await tray(page).getByRole("button", { name: "Attach" }).click();
  await expect(tray(page)).toBeHidden();

  expect(await citations.jsonValue()).toEqual([
    expect.objectContaining({
      kind: "quote",
      text: "A tiny TODO CLI",
      heading: "Product Brief",
      source: expect.objectContaining({ kind: "note", path: "notes/product-brief.md" }),
    }),
    expect.objectContaining({
      kind: "element",
      label: "keep a lightweight sync story for demos",
      heading: "Product Brief",
      source: expect.objectContaining({ kind: "note", path: "notes/product-brief.md" }),
    }),
  ]);
});

test("quotes and picks inside a sandboxed HTML note through its viewer", async ({
  page,
  browserName,
}) => {
  // Note frames load from <token>.localhost, which only Chromium's host-resolver flag resolves here.
  test.skip(browserName === "webkit", "HTML note frames need *.localhost resolution");
  await page.goto("/notes?note=reports%2Fprototype.html");

  const prototype = page.frameLocator(
    'iframe[title="Interactive HTML note: reports/prototype.html"]',
  );

  await expect(prototype.getByText("2 sales rows loaded")).toBeVisible();
  const citations = await collect(page);

  await selectWords(prototype.locator("#total"), "2 sales rows");
  await expect(cite(page)).toBeVisible();
  await page.screenshot({ path: test.info().outputPath("html-note-cite.png") });
  await cite(page).click();

  await page.getByRole("button", { name: "Select for chat" }).click();
  await prototype.locator("#chart").click();
  await expect(tray(page)).toContainText("Interactive sales prototype");
  await tray(page).getByRole("button", { name: "Attach" }).click();

  expect(await citations.jsonValue()).toEqual([
    expect.objectContaining({
      kind: "quote",
      text: "2 sales rows",
      heading: "Interactive sales prototype",
      suffix: "loaded",
      source: expect.objectContaining({
        kind: "note",
        title: "prototype",
        path: "reports/prototype.html",
      }),
    }),
    expect.objectContaining({
      kind: "element",
      label: "Interactive sales prototype",
      source: expect.objectContaining({ kind: "note", path: "reports/prototype.html" }),
    }),
  ]);
});

test("quotes and picks inside a same-origin experience frame", async ({ page }) => {
  await page.goto("/notes/group/E2E%20Experience");
  const shown = page.frameLocator("iframe.experience-frame[data-shown]");

  await expect(shown.getByRole("heading", { name: "Experience home" })).toBeVisible();
  const citations = await collect(page);

  await page.getByRole("button", { name: "Select for chat" }).click();
  await shown.getByRole("heading", { name: "Experience home" }).click();
  await expect(tray(page)).toContainText("Experience home");
  await page.screenshot({ path: test.info().outputPath("experience-pick.png") });
  await tray(page).getByRole("button", { name: "Attach" }).click();

  expect(await citations.jsonValue()).toEqual([
    expect.objectContaining({
      kind: "element",
      label: "Experience home",
      source: expect.objectContaining({
        title: "E2E Experience",
        state: expect.stringMatching(/^\/views\//),
      }),
    }),
  ]);
});
