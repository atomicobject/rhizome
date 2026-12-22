import { expect, type Locator, type Page } from "@playwright/test";

// Where the standalone Knowledge Base (`kb`) views live: the group's Home, standalone area pages
// (Knowledge, Decisions, System, Definition & delivery, Curation, and hidden Trace / Attention),
// each Markdown spine type's list on its type, and record pages on their notes.

export const HOME = "/notes/group/Knowledge%20Base";

const query = (params: Record<string, string>) => new URLSearchParams(params).toString();

/** A standalone page, such as `area("decisions", { tab: "log" })` or `area("curation")`. */
export const area = (view: string, params: Record<string, string> = {}) => {
  const normalized = view === "curation" ? "review" : view;

  return `/notes?${query({ view: `kb.${normalized}`, ...params })}`;
};

/** A knowledge type's list, such as `list("assertion")` for Assertions. */
export const list = (
  type: "assertion" | "concept" | "source" | "artifact",
  params: Record<string, string> = {},
) => `/notes/${type}?${query({ presentation: `kb.${type}s`, ...params })}`;

/** A record page in its Knowledge Base presentation. */
export const record = (
  notePath: string,
  view = notePath.split("/")[0].replace(/s$/, ""),
  params: Record<string, string> = {},
) => `/notes?${query({ note: notePath, presentation: `kb.${view}`, ...params })}`;

/** The content area's frame; the sidebar's panel has a frame of its own. */
export const content = (page: Page) => page.frameLocator("main iframe:not(.panel-frame)").first();

/** A page's own tab, which the workspace draws beside the page's title. */
export const tab = (page: Page, name: string | RegExp) =>
  page.locator("main").getByRole("tab", { name });

/** The record a list has open beside it. */
export const leaf = (page: Page) => content(page).getByRole("region", { name: "Open record" });

/** A list's row by its text. The frame keeps the page before this one mounted out of sight. */
export const row = (page: Page, text: string | RegExp) =>
  content(page).locator("[data-row]:visible").filter({ hasText: text });

/** Copies a request from its button's menu, and returns the text that reached the clipboard. */
export async function copyRequest(page: Page, within: Locator) {
  // Another request in the same place may still say it was copied.
  const request = within.locator(".rz-request").last();

  await request.getByRole("button", { name: "More ways to use this request" }).click();
  await request.getByRole("menuitemradio", { name: "Copy request" }).click();
  await expect(request.getByText("Copied.", { exact: true })).toBeVisible();

  return page.evaluate(() => navigator.clipboard.readText());
}

// A standalone KB need not hold these optional files; the pages probe them, the server answers
// 400/404 for a missing one, and the browser logs that response.
const OPTIONAL =
  /\/api\/v1\/files\/(view|tree)\?path=(\.kb%2Fconfig%2F(vault\.md|phase-state\.md|phases\.md|phase-detail\.md|expected-artifacts\.yaml|products\.md)|\.kb%2Findex%2Fkb-weights\.json|\.rhizome%2Fmodules%2Fkb%2F(selection\.json|bindings%2F(manifest|knowledge-manifest)\.json)|decisions\.md|_inbox)$/;

/** Page errors and console errors, apart from the optional files a standalone KB may lack. */
export function consoleErrors(page: Page) {
  const errors: string[] = [];

  page.on("console", (m) => {
    if (m.type() === "error" && !OPTIONAL.test(m.location().url)) errors.push(m.text());
  });
  page.on("pageerror", (e) => errors.push(String(e)));

  return errors;
}

/** Whether a frame's page scrolls sideways. */
export const overflows = (page: Page) =>
  content(page)
    .locator("body")
    .evaluate((body) => body.scrollWidth > body.clientWidth);
