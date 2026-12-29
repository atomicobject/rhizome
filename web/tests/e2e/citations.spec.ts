import { lookup } from "node:dns/promises";
import { expect, test, type Locator, type Page } from "./fixtures";
import { chooseView, lastValue, openRecord, tableRows } from "./workspaceView";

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

async function resolvesSubdomainLocalhost(): Promise<boolean> {
  try {
    // run-e2e-server.mjs listens on 127.0.0.1 only, so require IPv4 loopback.
    const { address } = await lookup("rhizome-probe.localhost", { family: 4 });

    return address === "127.0.0.1";
  } catch {
    return false;
  }
}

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

test("reopening a structured note quote restores its child record and presentation", async ({
  page,
}) => {
  const response = await page.request.post("/api/v1/graphql", {
    data: {
      query:
        '{ nativeService(filters:[{field:"id",op:eq,value:"booking"}]) { ref { notePath kind nodeId fragment } } }',
    },
  });

  const { data } = await response.json();
  const ref = data.nativeService[0].ref;

  const params = new URLSearchParams({
    note: ref.notePath,
    kind: ref.kind,
  });

  if (ref.nodeId) params.set("nodeId", ref.nodeId);
  const address = `/notes?${params}${ref.fragment ? "#" + encodeURIComponent(ref.fragment) : ""}`;
  await page.goto(address);
  const value = page.getByRole("region", { name: "Record value" });
  const detail = value.getByText("Literal **text**, never Markdown", { exact: true });
  await detail.scrollIntoViewIfNeeded();
  await selectWords(detail, "Literal **text**, never Markdown");
  await cite(page).click();

  const chip = page.getByRole("button", {
    name: "Citation 1: Literal **text**, never Markdown",
    exact: true,
  });

  await chooseView(page, "Source");
  await expect(page.getByLabel("Note source")).toBeVisible();
  await chip.click();
  await page.getByRole("button", { name: "Open source" }).click();
  await expect(value.locator("[data-cited-source]")).toContainText(
    "Literal **text**, never Markdown",
  );
  const url = new URL(page.url());
  expect(url.searchParams.get("presentation")).toBe("builtin:read");
  expect(url.searchParams.get("nodeId")).toBe(ref.nodeId || null);

  if (ref.fragment) expect(decodeURIComponent(url.hash.slice(1))).toBe(ref.fragment);
});

test("Open source restores an open record's quote after visiting a different collection", async ({
  page,
}) => {
  // Wide enough for the list, the open record, and the chat together.
  await page.setViewportSize({ width: 1920, height: 900 });
  await page.goto("/notes/tv-work-item");
  await chooseView(page, "Table");
  const row = tableRows(page).filter({ hasText: "East beacon timing" });
  await lastValue(row).click();
  const record = openRecord(page);
  await expect(record).toContainText("Retime the east beacon to the new schedule.");
  const citations = await collect(page);
  await selectWords(record, "Retime the east beacon");
  await cite(page).click();
  const [quote] = await citations.jsonValue();
  expect(quote).toMatchObject({
    kind: "quote",
    source: { path: "notes/type-views/items/east-beacon.md" },
  });
  expect(quote).not.toHaveProperty("inspection");
  await row
    .locator("xpath=preceding-sibling::*[contains(@class, 'configured-view__group-row')][1]")
    .getByRole("button")
    .click();
  await expect(row).toHaveCount(0);
  const collections = page.getByRole("region", { name: "Collections" });
  await collections.getByRole("button", { name: /^Lane projects \(\d+\)$/ }).click();
  await expect(page).toHaveURL(/\/notes\/tv-project(?:\?|$)/);
  await page
    .getByRole("button", { name: "Citation 1: Retime the east beacon", exact: true })
    .click();
  await page.getByRole("button", { name: "Open source" }).click();
  await expect(record).toBeVisible();
  // Its group opens too, so the list shows which row is open.
  await expect(row).toBeVisible();
  await expect(
    record.locator("[data-cited-source]").or(record.locator(":scope[data-cited-source]")),
  ).toContainText("Retime the east beacon");
});

test("quotes and picks inside a sandboxed HTML note through its viewer", async ({
  page,
  browserName,
}) => {
  if (browserName === "webkit") {
    // WebKit does not accept Chromium's --host-resolver-rules; run only on
    // runners whose system resolver maps *.localhost to loopback.
    test.skip(
      !(await resolvesSubdomainLocalhost()),
      "HTML note frames need *.localhost loopback resolution",
    );
  }

  await page.goto("/notes?note=reports%2Fprototype.html");

  const prototype = page.frameLocator(
    'iframe[title="Interactive HTML note: reports/prototype.html"]',
  );

  await expect(prototype.getByText("2 sales rows loaded")).toBeVisible();
  const citations = await collect(page);

  await selectWords(prototype.locator("#total"), "2 sales rows");
  await expect(cite(page)).toBeVisible();
  await cite(page).click();

  await prototype.locator("body").evaluate((body) => {
    body.style.minHeight = "200vh";
    body.style.paddingTop = "100px";
  });
  await page.getByRole("button", { name: "Select for chat" }).click();
  const chart = prototype.locator("#chart");
  await chart.click();
  await expect(tray(page)).toContainText("Interactive sales prototype");
  const picked = page.locator(".cite-outline.is-picked");
  await expect(picked).toContainText("Interactive sales prototype");
  const before = await picked.boundingBox();

  await chart.evaluate((heading) => heading.ownerDocument.defaultView?.scrollBy(0, 50));
  await expect
    .poll(async () => (await picked.boundingBox())?.y ?? Infinity)
    .toBeLessThan(before!.y);

  await chart.evaluate((heading) => heading.setAttribute("hidden", ""));
  await expect(picked).toBeHidden();
  await chart.evaluate((heading) => heading.removeAttribute("hidden"));
  await expect(picked).toBeVisible();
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
  await tray(page).getByRole("button", { name: "Attach" }).click();

  expect(await citations.jsonValue()).toEqual([
    expect.objectContaining({
      kind: "element",
      label: "Experience home",
      source: expect.objectContaining({
        title: "Experience home",
        viewId: "e2e.experience.home",
        state: expect.stringMatching(/^\/views\//),
      }),
    }),
  ]);
});

test("reopening a custom view quote marks the text in its own frame", async ({ page }) => {
  await page.goto("/notes/group/E2E%20Experience");
  const frame = page.frameLocator("iframe.experience-frame[data-shown]");
  const heading = frame.getByRole("heading", { name: "Experience home" });
  await selectWords(heading, "Experience home");
  await cite(page).click();
  await page.getByRole("button", { name: "Citation 1: Experience home", exact: true }).click();
  await page.getByRole("button", { name: "Open source" }).click();
  await expect(heading).toHaveAttribute("data-cited-source", "");
});

test("retained page and panel citations follow the shown invocation", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/notes/group/E2E%20Experience");
  const frame = page.locator("iframe.experience-frame");
  const shown = page.frameLocator("iframe.experience-frame[data-shown]");
  const panel = page.frameLocator("iframe.panel-frame[data-shown]");
  const home = shown.getByRole("heading", { name: "Experience home" });
  await expect(home).toBeVisible();
  const src = await frame.getAttribute("src");
  const citations = await collect(page);

  await selectWords(home, "Experience home");
  await expect(cite(page)).toBeVisible();
  await shown.getByRole("button", { name: "Open alpha" }).evaluate((button) => {
    if (button instanceof HTMLButtonElement) button.click();
  });
  const claim = shown.getByRole("heading", { name: "Claim page alpha.md" });
  await expect(claim).toBeVisible();
  await expect(cite(page)).toBeHidden();
  await expect(frame).toHaveAttribute("src", src!);

  const section = shown.getByLabel("Section").filter({ visible: true });
  await selectWords(claim, "Claim page alpha.md");
  await expect(cite(page)).toBeVisible();
  await shown.getByRole("button", { name: "Show evidence" }).evaluate((button) => {
    if (button instanceof HTMLButtonElement) button.click();
  });
  await expect(section).toHaveText("section=evidence");
  await expect(cite(page)).toBeHidden();
  await expect(frame).toHaveAttribute("data-cite-frame", /section=evidence/);
  await selectWords(section, "evidence");
  await cite(page).click();

  const subject = panel.getByLabel("Panel subject");
  await expect(subject).toHaveText("alpha.md");
  await selectWords(subject, "alpha.md");
  await cite(page).click();

  expect(await citations.jsonValue()).toEqual([
    expect.objectContaining({
      text: "evidence",
      source: expect.objectContaining({
        viewId: "e2e.experience.claim",
        route: expect.stringContaining("section=evidence"),
        state: expect.stringMatching(/^\/views\/e2e\.experience\.claim\?.*section=evidence/),
      }),
    }),
    expect.objectContaining({
      text: "alpha.md",
      source: expect.objectContaining({
        title: "Claims",
        viewId: "e2e.experience.panel",
        route: expect.stringMatching(/^\/notes\?note=notes%2Fexperience%2Fclaims%2Falpha\.md/),
        state: expect.stringMatching(/^\/views\/e2e\.experience\.panel\?.*alpha\.md/),
      }),
    }),
  ]);
});

test("a custom view's citation uses its current params when the iframe URL stays fixed", async ({
  page,
}) => {
  await page.goto("/notes?view=e2e.views.params&tab=first&ignored=1");
  const frame = page.locator("iframe.custom-view-frame:not([data-incoming])");
  const shown = page.frameLocator("iframe.custom-view-frame:not([data-incoming])");
  const params = shown.getByLabel("Params");
  await expect(params).toHaveText("tab=first item=one");
  const src = await frame.getAttribute("src");
  const citations = await collect(page);

  await selectWords(params, "first");
  await expect(cite(page)).toBeVisible();
  await shown.getByRole("button", { name: "Second tab" }).evaluate((button) => {
    if (button instanceof HTMLButtonElement) button.click();
  });
  await expect(params).toHaveText("tab=second item=one");
  await expect(cite(page)).toBeHidden();
  await expect(frame).toHaveAttribute("src", src!);
  await selectWords(params, "second");
  await cite(page).click();

  expect(await citations.jsonValue()).toEqual([
    expect.objectContaining({
      text: "second",
      source: {
        kind: "view",
        title: "Params demo",
        viewId: "e2e.views.params",
        route: "/notes?view=e2e.views.params&tab=second&item=one",
        state: "/views/e2e.views.params?tab=second&item=one",
      },
    }),
  ]);
});
