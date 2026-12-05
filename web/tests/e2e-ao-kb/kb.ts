import type { Page } from "@playwright/test";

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

/** The content area's frame; the sidebar's panel has a frame of its own. */
export const content = (page: Page) => page.frameLocator("main iframe:not(.panel-frame)").first();

// A KB need not hold these optional AO files; the pages read them, the server answers 400 for a
// missing one, and the browser logs that response.
const OPTIONAL =
  /\/api\/v1\/files\/(view|tree)\?path=(\.kb%2Fconfig%2F(vault\.md|phase-state\.md|phases\.md|phase-detail\.md|expected-artifacts\.yaml|products\.md)|\.kb%2Findex%2Fkb-weights\.json|\.rhizome%2Fmodules%2Fao-kb%2F(bindings%2F(selection|manifest|knowledge-manifest)\.json|ontology%2Fao-model\.generated\.graphql)|decisions\.md|_inbox)$/;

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
