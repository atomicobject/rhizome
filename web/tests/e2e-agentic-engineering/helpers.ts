import { appendFile, mkdir } from "node:fs/promises";
import path from "node:path";
import { expect, type Locator, type Page, type TestInfo } from "@playwright/test";
import { draftText } from "../draftField";

/** The page frame: the Agentic Engineering area pages and its spec and effort pages render here. */
export const content = (page: Page) => page.frameLocator("iframe.experience-frame[data-shown]");

/** The Agentic Engineering panel under the sidebar. */
export const panel = (page: Page) => page.frameLocator("iframe.panel-frame[data-shown]");

/** That panel's card, whose title row holds its tools and, collapsed, its number. */
export const panelCard = (page: Page) => page.getByRole("region", { name: "In hand panel" });

export const home = `/notes/group/${encodeURIComponent("Agentic Engineering")}`;

/** An Agentic Engineering area page (work, specs, decisions, upkeep) or hidden utility, with its params. */
export const area = (id: string, params: Record<string, string> = {}) =>
  `/notes?${new URLSearchParams({ view: `agentic-engineering.${id}`, ...params })}`;

export const specPath = "docs/specs/experience/harbor-booking.md";

export const specTitle = "Harbor booking and recovery for passengers with long itineraries";

export function record(note: string, params: Record<string, string> = {}) {
  return `/notes?${new URLSearchParams({ note, ...params })}`;
}

export const workspace = (variant: string, minute: string) =>
  `docs/efforts/harbor-${variant}/2026-11-09-11-${minute}-effort.html`;

/** A tab in an area's tab bar on the header line, by its label and count. */
export const tab = (page: Page, label: string) =>
  page.getByRole("tab", { name: new RegExp(`^${label}\\s*\\d*$`) });

/** The open record, on the leaf beside the list. */
export const leaf = (page: Page) =>
  content(page).getByRole("region", { name: "Open record" }).getByRole("article");

/** One fact on the open record, by its label. */
export const fact = (page: Page, label: string) =>
  leaf(page)
    .getByRole("term")
    .filter({ hasText: new RegExp(`^${label}$`) })
    .locator("xpath=following-sibling::dd[1]");

/** The text a row request drafts: press it and read the chat composer the draft lands in. */
export async function draftedRequest(page: Page, scope: Locator, label: string) {
  await scope.getByRole("button", { name: label }).first().click();

  const message = page
    .getByRole("complementary", { name: "Chat" })
    .getByRole("textbox", { name: "Message" });

  await expect.poll(() => draftText(message)).not.toBe("");

  return draftText(message);
}

// Review screenshots are opt-in. The theme loops exist only to capture both
// themes, since no assertion depends on the theme, so they run once otherwise.
const capturing = process.env.RHIZOME_E2E_CAPTURE === "1";

export const colorSchemes = capturing ? (["light", "dark"] as const) : (["light"] as const);

export async function capture(page: Page, info: TestInfo, scenario: string) {
  if (!capturing) return;
  const file = info.outputPath(`${scenario}.png`);
  await page.screenshot({ path: file, fullPage: true });
  await info.attach(scenario, { path: file, contentType: "image/png" });
  const directory = path.resolve("test-results/agentic-engineering");
  await mkdir(directory, { recursive: true });
  await appendFile(
    path.join(directory, "screenshots.jsonl"),
    JSON.stringify({
      scenario,
      project: info.project.name,
      theme: info.titlePath.find((part) => /^(light|dark)$/.test(part)),
      viewport: page.viewportSize(),
      url: page.url(),
      file,
    }) + "\n",
  );
}

export async function noOverflow(page: Page) {
  const overflow = await page.evaluate(() =>
    [...document.querySelectorAll("body *")]
      .filter((element) => {
        const bounds = element.getBoundingClientRect();

        return bounds.width > 0 && bounds.right > window.innerWidth + 1;
      })
      .slice(0, 8)
      .map((element) => ({
        tag: element.tagName,
        class: element.className,
        width: element.getBoundingClientRect().width,
        right: element.getBoundingClientRect().right,
      })),
  );

  expect(
    await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),
    JSON.stringify(overflow),
  ).toBe(true);

  for (const frame of page.frames().filter((entry) => entry.parentFrame())) {
    expect(
      await frame.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),
      frame.url(),
    ).toBe(true);
  }
}
