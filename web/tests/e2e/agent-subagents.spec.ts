// SPEC-0142 journeys against the e2e fake harness. Its prompt markers:
// [e2e:delegate] delegates "Research notes" and "Check links", and each child
// replies "Child result: <title>"; [e2e:ask] asks Scope / "Which notes?" with
// "All notes" and "Only this note" and replies "You chose <answer>";
// [e2e:child-ask] has a child ask that question; [e2e:native] runs a CLI's
// own subagent whose summary is "Native done".
import { isJsonObject, isString } from "../../src/api/parse";
import { expect, type Page, test } from "./fixtures";
import { draftText } from "../draftField";

// The suite shares one server, and the Agent journey expects an empty session
// list; archiving a root also stops its subagents.
test.afterEach(async ({ request }) => {
  const listed: unknown = await (await request.get("/api/agent/sessions")).json();
  const sessions = isJsonObject(listed) && Array.isArray(listed.sessions) ? listed.sessions : [];

  for (const session of sessions)
    if (isJsonObject(session) && isString(session.id))
      await request.delete(`/api/agent/sessions/${encodeURIComponent(session.id)}`);
});

async function startChat(page: Page, prompt: string) {
  await page.goto("/agent");
  await page.getByRole("button", { name: "New chat", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Rhizome agent chat" })).toBeVisible();
  await page.getByLabel("Message").fill(prompt);
  await page.getByRole("button", { name: "Send" }).click();
}

test("delegates to subagents, watches them, opens one, and returns with Back", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  let releaseSettings = () => {};

  const settingsMayLoad = new Promise<void>((resolve) => {
    releaseSettings = resolve;
  });

  await page.route("**/api/agent/settings", async (route) => {
    await settingsMayLoad;
    await route.continue();
  });

  try {
    await startChat(page, "[e2e:delegate] Review the vault");
    await expect(page.getByRole("button", { name: "Stop", exact: true })).toBeVisible();
  } finally {
    releaseSettings();
  }

  // Both cards sit in the turn that delegated them, grouped.
  const block = page.getByRole("region", { name: /^2 subagents · / });
  await expect(block.getByRole("button", { name: "Research notes" })).toBeVisible();
  await expect(block.getByRole("button", { name: "Check links" })).toBeVisible();
  await expect(page.getByText(/delegate_task/)).toHaveCount(0);

  // A wide window shows the panel as a rail; finished subagents of the latest
  // turn stay current.
  const rail = page.getByRole("complementary", { name: "Subagents" });
  const railBox = await rail.boundingBox();

  expect(railBox?.width ?? 0).toBeGreaterThanOrEqual(260);
  expect(railBox?.width ?? 0).toBeLessThanOrEqual(320);
  await expect(page.getByRole("region", { name: "2 subagents · 2 done" })).toBeVisible();

  const current = rail.getByRole("region", { name: "Current & active" });

  await expect(current.getByRole("button", { name: "Research notes" })).toBeVisible();
  await expect(current.getByRole("button", { name: "Check links" })).toBeVisible();

  // The parent is woken with both results, without polling. Results that land
  // while a delivery turn runs wait for the next one, so there may be two cards.
  const delivered = page.getByRole("region", { name: "Subagent results delivered" });

  await expect(delivered.filter({ hasText: "Research notes" })).toBeVisible();
  await expect(delivered.filter({ hasText: "Check links" })).toBeVisible();

  // The session list shows roots only.
  await expect(page.locator(".agent-session", { hasText: "Research notes" })).toHaveCount(0);

  await block.getByRole("button", { name: "Research notes" }).click();
  await expect(page).toHaveURL(/\/agent\?session=[^&]+&subagent=[^&]+$/);

  const crumbs = page.getByRole("navigation", { name: "Breadcrumb" });

  await expect(crumbs).toContainText("Research notes");
  await expect(page.getByText("Child result: Research notes")).toBeVisible();
  await page.getByText("Delegated task").click();
  await expect(page.locator(".subagent-brief[open]")).toBeVisible();
  await expect(page.getByText(/The parent is not rerun/)).toBeVisible();

  await page.goBack();
  await expect(page).toHaveURL(/\/agent\?session=[^&]+$/);
  await expect(crumbs).toBeHidden();
  await expect(page.getByText("[e2e:delegate] Review the vault")).toBeVisible();

  // A narrow window shows the panel as a menu from the summary bar instead.
  await page.setViewportSize({ width: 1100, height: 800 });
  await expect(rail).toBeHidden();
  await page.getByRole("button", { name: "2 subagents · 2 done" }).click();
  await expect(
    page.getByRole("dialog", { name: "Subagents" }).getByRole("button", { name: "Check links" }),
  ).toBeVisible();
});

test("answers a question from the dock with selectable options and the keyboard", async ({
  page,
}) => {
  await startChat(page, "[e2e:ask] Which notes should I check?");

  const dock = page.getByRole("region", { name: "Needs your attention" });
  const card = dock.getByRole("region", { name: "Question" });

  await expect(card.getByText("Scope")).toBeVisible();
  await expect(card.getByText("Which notes?")).toBeVisible();

  // Option text is plain, selectable text beside a native radio.
  const option = card.getByText("Only this note", { exact: true });

  // Drag across it as a person would; selectText() focuses the label, which
  // moves focus to its radio and clears the selection.
  const box = await option.boundingBox();

  if (!box) throw new Error("option text has no box");

  await page.mouse.move(box.x + 1, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width - 1, box.y + box.height / 2, { steps: 5 });
  await page.mouse.up();
  expect(await page.evaluate(() => window.getSelection()?.toString())).toContain("this note");

  await card.getByRole("radio", { name: "All notes" }).focus();
  await page.keyboard.press("2");
  await expect(card.getByRole("radio", { name: "Only this note" })).toBeChecked();
  await page.keyboard.press("ControlOrMeta+Enter");

  await expect(card).toBeHidden();
  await expect(page.getByText("You chose Only this note")).toBeVisible();
  await expect(page.getByText("Answered: Which notes?")).toBeVisible();
});

test("answers a subagent's question from the root and inspects it without losing the draft", async ({
  page,
}) => {
  await startChat(page, "[e2e:child-ask] Ask from a subagent");

  const dock = page.getByRole("region", { name: "Needs your attention" });

  await expect(dock.getByText(/^Subagent · /)).toBeVisible();
  await dock.getByRole("radio", { name: "Only this note" }).check();

  // Inspect opens the subagent; the dock keeps the picked answer.
  await dock.getByRole("button", { name: "Inspect" }).click();
  await expect(page).toHaveURL(/subagent=/);
  await expect(page.getByRole("navigation", { name: "Breadcrumb" })).toBeVisible();
  await expect(dock.getByRole("radio", { name: "Only this note" })).toBeChecked();
  await expect(dock.getByRole("button", { name: "Inspect" })).toBeHidden();

  await dock.getByRole("button", { name: "Submit" }).click();
  await expect(dock).toBeHidden();
  await expect(page.getByText("You chose Only this note")).toBeVisible();

  await page.goBack();
  await expect(page.getByRole("navigation", { name: "Breadcrumb" })).toBeHidden();
});

test("shows a CLI's own subagent read-only, outside the root's reply", async ({ page }) => {
  await startChat(page, "[e2e:native] Explore with a native subagent");

  const thread = page.locator(".agent-thread__body");
  const card = page.locator(".subagent-card[data-status]").first();

  await expect(card).toBeVisible();
  await expect(page.getByRole("region", { name: /^1 subagent · 1 done/ })).toBeVisible();
  await expect(thread.getByText("Native done")).toHaveCount(0);

  await card.locator(".subagent-card__title").click();
  await expect(page.getByRole("note")).toContainText("Read-only");
  await expect(page.getByRole("note")).toContainText("Managed by");
  await expect(page.getByText("Native done")).toBeVisible();
  await expect(page.getByLabel("Message to subagent")).toHaveCount(0);
});

test("the right pane's Chat shows subagents in a strip and opens one in place", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/ontology");
  // The shell's shortcuts listen once its top bar shows.
  await expect(page.getByRole("button", { name: /right pane$/ })).toBeVisible();
  await page.keyboard.press("ControlOrMeta+Alt+KeyB");

  const pane = page.getByRole("complementary", { name: "Chat" });

  await pane.getByRole("textbox", { name: "Message" }).fill("[e2e:delegate] Review from the pane");
  // Send enables once the pane's agent list loads; Enter before that is ignored.
  const send = pane.getByRole("button", { name: "Send" });

  await expect(send).toBeEnabled();
  await send.click();

  // The strip is a ~32px band above the conversation that expands in place.
  const strip = pane.getByRole("button", { name: "2 subagents · 2 done" });

  await expect(strip).toBeVisible();

  const band = await pane.locator(".subagent-strip__bar").boundingBox();

  expect(band?.height ?? 0).toBeGreaterThanOrEqual(28);
  expect(band?.height ?? 0).toBeLessThanOrEqual(40);

  const paneBox = await pane.boundingBox();

  await strip.click();

  const list = pane.getByRole("region", { name: "Current & active" });

  await expect(list).toBeVisible();
  // In flow: the list spans the pane's width rather than splitting it.
  expect(((await list.boundingBox())?.width ?? 0) > (paneBox?.width ?? 0) * 0.8).toBe(true);
  await list.getByRole("button", { name: "Check links" }).click();
  await expect(list).toBeHidden();

  await expect(pane.getByRole("navigation", { name: "Breadcrumb" })).toContainText("Check links");
  await expect(pane.getByText("Child result: Check links")).toBeVisible();
  await pane.getByLabel("Message to subagent").fill("draft kept");
  await pane.locator(".subagent-crumbs__back").click();
  await expect(pane.getByRole("textbox", { name: "Message" })).toBeVisible();

  await pane.locator(".subagent-block").getByRole("button", { name: "Check links" }).click();
  await expect.poll(() => draftText(pane.getByLabel("Message to subagent"))).toBe("draft kept");
});
