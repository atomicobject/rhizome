import { appendFile, mkdir } from "node:fs/promises";
import path from "node:path";
import {
  expect,
  type FrameLocator,
  type Locator,
  type Page,
  type TestInfo,
} from "@playwright/test";

/** The page frame: Delivery's area pages and its spec and effort pages render here. */
export const content = (page: Page) => page.frameLocator("iframe.experience-frame[data-shown]");

/** The Delivery panel under the sidebar. */
export const panel = (page: Page) => page.frameLocator("iframe.panel-frame[data-shown]");

export const home = "/notes/group/Delivery";

/** A Delivery area page (work, specs, decisions, upkeep) or hidden utility, with its params. */
export const area = (id: string, params: Record<string, string> = {}) =>
  `/notes?${new URLSearchParams({ view: `agentic-engineering.${id}`, ...params })}`;

export const specPath = "docs/specs/experience/harbor-booking.md";

export const specTitle = "Harbor booking and recovery for passengers with long itineraries";

export function record(note: string, params: Record<string, string> = {}) {
  return `/notes?${new URLSearchParams({ note, ...params })}`;
}

export const workspace = (variant: string, minute: string) =>
  `docs/efforts/harbor-${variant}/2026-11-09-11-${minute}-effort.html`;

/** A tab in an area's tab bar, by its label and count. */
export const tab = (f: FrameLocator, label: string) =>
  f.getByRole("tab", { name: new RegExp(`^${label}\\s*\\d*$`) });

/**
 * The text a request button hands to chat: switch its menu to Copy, press it, and read the
 * clipboard. Needs clipboard permissions on the context.
 */
export async function requestText(page: Page, scope: Locator) {
  await scope.getByRole("button", { name: "More ways to use this request" }).first().click();
  await content(page).getByRole("menuitemradio", { name: "Copy request" }).click();
  await expect(content(page).getByText("Copied.", { exact: true }).first()).toBeVisible();

  return page.evaluate(() => navigator.clipboard.readText());
}

export async function capture(page: Page, info: TestInfo, scenario: string) {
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
