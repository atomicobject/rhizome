import { expect, test } from "./fixtures";
import { draftText } from "../draftField";

test("runs an approval and interrupt journey against the fake harness", async ({
  page,
}, testInfo) => {
  // A short desktop viewport makes the thread body the scroll container.
  await page.setViewportSize({ width: 1280, height: 560 });
  await page.goto("/agent");
  await expect(page.locator(".agent-thread__head")).toContainText("e2e-fake");

  // Nothing is chosen, so chat uses the first ready agent: the fake Claude Code.
  const picker = page.getByRole("button", { name: "Fake Opus · Default" });
  await picker.click();
  const dialog = page.getByRole("dialog", { name: "Choose a model" });
  await expect(dialog.getByRole("group")).toHaveText([/^Claude Code/, /^Codex· signed out/]);
  expect((await dialog.boundingBox())?.width).toBe(430);

  // Choosing the signed-out agent's model explains it in the conversation and holds Send.
  await page.keyboard.press("ControlOrMeta+3");
  await expect(dialog).toBeHidden();
  await expect(page.getByText(/Codex is signed out/)).toHaveText(
    "Codex is signed out. Run codex login in Terminal.",
  );
  await page.getByLabel("Message").fill("draft kept");
  await expect(page.getByRole("button", { name: "Send" })).toBeDisabled();
  await page.getByRole("button", { name: "Use Fake Opus instead" }).click();
  await expect(page.getByText(/signed out/)).toBeHidden();
  await expect.poll(() => draftText(page.getByLabel("Message"))).toBe("draft kept");
  await page.getByLabel("Message").fill("");

  // ⇧⌘E opens on Reasoning; the choice saves for the next chats.
  await page.keyboard.press("ControlOrMeta+Shift+E");
  const reasoning = page.getByRole("radiogroup", { name: "Reasoning" });
  await expect(reasoning.getByRole("radio", { name: "Default" })).toBeFocused();
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("ArrowDown");

  const highSaved = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === "/api/agent/settings" &&
      response.request().method() === "PUT" &&
      response.request().postDataJSON().settings.harnesses.claude.effort === "high",
  );

  await page.keyboard.press("Enter");
  await expect(page.getByRole("button", { name: "Fake Opus · High" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();

  await page.keyboard.press("ControlOrMeta+Shift+A");
  const modes = page.getByRole("menu", { name: "Permission mode" });
  await expect(modes.locator(".chat-mode-menu__label")).toHaveText(["Ask first", "Auto"]);
  await page.keyboard.press("Escape");
  await expect(modes).toBeHidden();
  expect((await highSaved).ok()).toBe(true);
  await page.reload();
  await expect(page.getByRole("button", { name: "Fake Opus · High" })).toBeVisible();

  await expect(page.getByText("No chats yet.", { exact: true })).toHaveCSS("font-size", "13px");
  const rows = page.locator(".agent-examples button");
  await expect(rows).toHaveCount(3);

  // The arrow follows its question by 8px, so it reads as the row's action.
  const gaps = await page.locator(".agent-examples button").evaluateAll((buttons) =>
    buttons.map((button) => {
      const text = button.querySelector("span")!.getBoundingClientRect();

      const arrow = button.querySelector(".agent-examples__arrow")!.getBoundingClientRect();

      return Math.round(arrow.left - text.right);
    }),
  );

  expect(gaps).toEqual([8, 8, 8]);

  await rows.first().focus();
  await page.keyboard.press("Enter");
  await expect
    .poll(() => draftText(page.getByLabel("Message")))
    .toBe("What changed in this repository this week?");
  await expect(page.getByLabel("Message")).toBeFocused();

  await page.getByRole("button", { name: "New chat", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Rhizome agent chat" })).toBeVisible();

  await page.getByLabel("Message").fill("ping");
  await page.getByRole("button", { name: "Send" }).click();

  // Approvals wait in the attention dock above the composer (SPEC-0142).
  const firstApproval = page
    .getByRole("region", { name: "Needs your attention" })
    .getByRole("region", { name: "Approval requested" });

  await expect(firstApproval).toContainText("printf pong");
  await expect(firstApproval).toContainText("fake harness needs approval");
  await firstApproval.getByRole("button", { name: "Allow", exact: true }).click();
  await expect(firstApproval).toBeHidden();

  // Replay can show multiple replies; this journey checks completed reply persistence.
  const completedReply = page
    .locator(".agent-message--assistant:not(.is-working)")
    .getByRole("paragraph")
    .filter({ hasText: /^pong$/ })
    .first();

  await expect(completedReply).toBeVisible();
  await expect(page.getByText("Turn completed").last()).toBeVisible();
  await expect(page.getByLabel("Message")).toBeEnabled();

  // Applied layout, not stylesheet spelling: timeline rows keep their height
  // in the scrolling thread and event disclosures keep a 44px hit area.
  const thread = page.locator(".agent-thread__body");

  expect(
    await thread.evaluate((body) => body.scrollHeight > body.clientHeight),
    "thread content should overflow the short viewport",
  ).toBe(true);

  for (const selector of [".agent-message", ".agent-inline-event"]) {
    const flexShrink = await page
      .locator(selector)
      .evaluateAll((rows) => rows.map((row) => getComputedStyle(row).flexShrink));

    expect(flexShrink.length).toBeGreaterThan(0);
    expect(new Set(flexShrink)).toEqual(new Set(["0"]));
  }

  const summaryHeights = await page
    .locator(".agent-inline-event summary")
    .evaluateAll((summaries) => summaries.map((summary) => summary.getBoundingClientRect().height));

  expect(summaryHeights.length).toBeGreaterThan(0);

  for (const height of summaryHeights) expect(height).toBeGreaterThanOrEqual(44);

  await page.reload();
  await expect(completedReply).toBeVisible();
  // The transcript keeps one line for the answered approval.
  await expect(page.getByText("Allowed: Run command").first()).toBeVisible();

  await page.getByLabel("Message").fill("interrupt this turn");
  await page.getByRole("button", { name: "Send" }).click();
  await expect(page.getByRole("button", { name: "Interrupt" })).toBeVisible();
  await page.getByRole("button", { name: "Interrupt" }).click();
  await expect(page.getByText("Interrupt requested")).toBeVisible();
  await expect(page.getByLabel("Message")).toBeEnabled();

  await page.screenshot({ path: testInfo.outputPath("agent-baseline.png"), fullPage: true });
});

test("lists every chat with its last exchange, and opens one from the keyboard", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/agent?session=");
  await page.getByLabel("Message").fill("Which notes explain search?");
  await page.getByRole("button", { name: "Send" }).click();
  await expect(page).toHaveURL(/session=/);
  await expect(page.locator(".agent-thread__body")).toContainText("Which notes explain search?");

  const rail = page.getByRole("complementary", { name: "Agent sessions" });
  await rail.getByRole("button", { name: /^All chats/ }).click();
  await expect(page).toHaveURL(/\/agent\/sessions$/);
  const chats = page.getByRole("table", { name: "Chats" });
  await chats.getByRole("link", { name: "Which notes explain search?" }).first().click();
  await expect(page).toHaveURL(/\/agent\/sessions\?open=/);
  await expect(page.getByRole("heading", { name: "Last answer" })).toBeVisible();

  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/agent\?session=/);
  await page.locator(".view-header").getByRole("button", { name: "Chats", exact: true }).click();
  await expect(page).toHaveURL(/\/agent\/sessions\?open=/);

  await page.setViewportSize({ width: 390, height: 844 });
  await page.reload();
  await page.getByRole("button", { name: "Back to list" }).click();
  await expect(chats).toBeVisible();
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth),
  ).toBeLessThanOrEqual(0);
});
