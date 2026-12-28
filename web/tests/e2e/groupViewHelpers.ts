import { mkdir } from "node:fs/promises";
import { expect, type Page } from "./fixtures";

// Shared by the group view specs.
export const customFrame = (page: Page) =>
  page.frameLocator("iframe.custom-view-frame:not([data-incoming])");

export const bundledFrame = (page: Page) =>
  page.frameLocator("iframe.experience-frame[data-shown]");

export async function openGroup(page: Page, group: string) {
  await page
    .getByRole("region", { name: "Collections" })
    .getByRole("button", { name: group, exact: true })
    .click();
  await expect(page.getByRole("heading", { name: group, exact: true })).toBeVisible();
}

export async function chooseCollection(page: Page, group: string, name: string | RegExp) {
  const collections = page.getByRole("region", { name: "Collections" });
  await expect(collections.getByRole("button", { name: group, exact: true })).toBeVisible();
  const expand = collections.getByRole("button", { name: `Expand ${group}`, exact: true });

  if (await expand.count()) await expand.click();
  await collections.getByRole("button", { name, exact: true }).click();
}

export async function feedbackScreenshot(page: Page, name: string) {
  const feedbackDir = process.env.RHIZOME_FEEDBACK_DIR;

  if (!feedbackDir) return;
  await mkdir(feedbackDir, { recursive: true });
  await page.screenshot({
    path: `${feedbackDir}/${process.env.RHIZOME_FEEDBACK_PHASE ?? "after"}-${name}.png`,
    fullPage: true,
  });
}
