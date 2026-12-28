import { expect, type Locator, type Page } from "@playwright/test";

// Where the Knowledge Base experience's pages live: the group's Home, standalone area pages
// (Knowledge, Decisions, System, Definition & delivery, Curation, and the hidden Trace and
// Attention), each knowledge type's list on its type, and record pages on their notes.

export const HOME = "/notes/group/Knowledge%20Base";

const query = (params: Record<string, string>) => new URLSearchParams(params).toString();

/** A standalone page, such as `area("decisions", { tab: "log" })`. */
export const area = (view: string, params: Record<string, string> = {}) =>
  `/notes?${query({ view: `ao-kb.${view}`, ...params })}`;

/** A knowledge type's list, such as `list("assertion")` for Assertions. */
export const list = (
  type: "assertion" | "concept" | "source" | "artifact",
  params: Record<string, string> = {},
) => `/notes/${type}?${query({ presentation: `ao-kb.${type}s`, ...params })}`;

/** A record page in its Knowledge Base presentation. */
export const record = (
  notePath: string,
  view = notePath.split("/")[0].replace(/s$/, ""),
  params: Record<string, string> = {},
) => `/notes?${query({ note: notePath, presentation: `ao-kb.${view}`, ...params })}`;

// The Knowledge experience's one frame, on screen (SPEC-0136 R2).
export const traceFrame = (page: Page) => page.frameLocator("iframe.experience-frame[data-shown]");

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

/** The text of every GraphQL query the page and its frames send. */
export function graphqlQueries(page: Page, endpoint = "/api/v1/graphql") {
  const queries: string[] = [];

  page.on("request", (request) => {
    if (request.method() !== "POST" || !request.url().includes(endpoint)) return;

    const body: { query?: string } | null = request.postDataJSON();

    queries.push(body?.query ?? "");
  });

  return queries;
}

// A KB need not hold these optional AO files; the pages read them, the server answers 400 for a
// missing one, and the browser logs that response.
const OPTIONAL =
  /\/api\/v1\/files\/(view|tree)\?path=(\.kb%2Fconfig%2F(phase-state\.md|phases\.md|phase-detail\.md|expected-artifacts\.yaml|products\.md)|\.kb%2Findex%2Fkb-weights\.json|decisions\.md|_inbox)$/;

/** Page errors and console errors, apart from the optional AO files a KB may lack. */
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
