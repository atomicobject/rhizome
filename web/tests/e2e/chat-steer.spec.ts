import type { Page } from "@playwright/test";

import { expect, test } from "./fixtures";

async function send(page: Page, text: string) {
  const message = page.getByRole("textbox", { name: "Message" });

  await message.fill(text);
  await message.press("Enter");
}

const replies = (page: Page) => page.getByRole("article", { name: "Assistant response" });

for (const place of ["Agent page", "sidebar"]) {
  test(`steers, queues, and retries from the ${place}`, async ({ page }, testInfo) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto(place === "sidebar" ? "/" : "/agent?session=");

    if (place === "sidebar") {
      await expect(page.getByRole("button", { name: "Show right pane" })).toBeVisible();
      await page.keyboard.press("ControlOrMeta+Alt+KeyB");
      await page.getByRole("button", { name: "New chat", exact: true }).click();
    }

    const stop = page.getByRole("button", { name: "Stop", exact: true });

    // Enter sends into the running turn, which reads it and answers once.
    await send(page, "[e2e:hold] check the notes");
    await expect(stop).toBeVisible();
    await expect(page.getByRole("status", { name: "Working" })).toBeVisible();
    await send(page, "also check links");
    await expect(replies(page).filter({ hasText: "Steered: also check links" })).toBeVisible();
    await expect(page.getByText("also check links", { exact: true })).toHaveCount(1);
    await expect(stop).toBeHidden();

    // A message the turn cannot take waits below it, then opens the next turn.
    await send(page, "[e2e:hold] again");
    await expect(stop).toBeVisible();
    await send(page, "[e2e:queue] then this");
    const queue = page.getByRole("region", { name: "Queued messages" });

    await expect(queue).toContainText("then this");
    await page.screenshot({ path: testInfo.outputPath("queued.png") });
    await expect(replies(page).filter({ hasText: "Ran queued:" })).toBeVisible();
    await expect(queue).toBeHidden();
    await expect(page.locator(".transcript-turn").last()).toContainText("then this");
    await expect(page.locator(".transcript-turn").last()).not.toContainText("again");

    // A failure is a reply, and Retry runs its message again in place.
    await send(page, `[e2e:fail-once] ${place}`);
    const failure = page.getByRole("alert").filter({ hasText: "stopped this turn with an error" });

    await expect(failure).toBeVisible();
    await page.screenshot({ path: testInfo.outputPath("failed.png") });
    await failure.getByRole("button", { name: "Retry" }).click();
    await expect(replies(page).filter({ hasText: "Recovered after retry." })).toBeVisible();
    await expect(failure.getByRole("button", { name: "Retry" })).toBeHidden();
    await expect(page.locator(".user-message").filter({ hasText: "fail-once" })).toHaveCount(1);
    await page.screenshot({ path: testInfo.outputPath("recovered.png") });
  });
}
