import { expect, test } from "./fixtures";
import { chooseView } from "./workspaceView";

test("a draft from a deleted conversation can be sent separately from a new chat draft", async ({
  page,
  request,
  browserName,
}) => {
  const oldTitle = `Draft recovery in ${browserName}`;
  const created = await request.post("/api/agent/sessions", { data: { title: oldTitle } });
  expect(created.ok()).toBe(true);

  const other = await request.post("/api/agent/sessions", {
    data: { title: "Another conversation" },
  });

  expect(other.ok()).toBe(true);
  await page.goto("/agent?session=");
  const input = page.getByRole("textbox", { name: "Message", exact: true });
  await input.fill("Review the new item");
  const oldChat = page.getByRole("button", { name: new RegExp("^" + oldTitle + " ") });
  await oldChat.click();
  await input.fill("Review the older item");
  await oldChat.hover();
  await page.getByRole("button", { name: "Delete " + oldTitle, exact: true }).click();
  await page.getByRole("button", { name: "Confirm delete " + oldTitle }).click();
  await expect(oldChat).toHaveCount(0);
  await page.getByRole("button", { name: "Open unsent draft", exact: true }).click();
  await expect(input).toHaveValue("Review the new item");
  await page.getByRole("button", { name: "Open draft “Review the older item”" }).click();
  const chatIDs = new Set<string>();

  for (const text of ["Review the older item", "Review the new item"]) {
    await expect(input).toHaveValue(text);

    const sent = page.waitForResponse(
      (response) => response.request().method() === "POST" && response.url().endsWith("/messages"),
    );

    await page.getByRole("button", { name: "Send", exact: true }).click();
    const response = await sent;
    expect(response.ok()).toBe(true);
    const chatURL = response.url().replace(/\/messages$/, "");
    chatIDs.add(chatURL);
    const history = await (await request.get(chatURL)).json();
    expect(history.messages.filter((item: { role: string }) => item.role === "user")).toMatchObject(
      [{ content: text }],
    );

    if (chatIDs.size === 1)
      await page.getByRole("button", { name: "Open unsent draft", exact: true }).click();
  }

  expect(chatIDs.size).toBe(2);
});

test("selected table records keep their source when a message is sent from Problems", async ({
  page,
  request,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.clock.install({ time: new Date("2026-01-01T09:00:00Z") });
  await page.goto("/notes/tv-work-item");
  await chooseView(page, "Table");
  const table = page.locator("table.configured-view__table");
  // Attach before the first selection's delayed Record pane opens.
  await page.clock.pauseAt(new Date("2026-01-01T10:00:00Z"));
  await table.getByRole("checkbox", { name: "Select East beacon timing", exact: true }).check();
  await table.getByRole("checkbox", { name: "Select Harbor map refresh", exact: true }).check();
  await page.getByRole("button", { name: "Add to chat", exact: true }).click();
  const chat = page.getByRole("complementary", { name: "Chat" });
  await expect(chat.getByRole("textbox", { name: "Message" })).toBeVisible();
  await page.clock.fastForward(1000);
  await page.clock.resume();
  await expect(chat.getByRole("tab", { name: "Record" })).toBeVisible();
  await page
    .getByRole("button", { name: /^Problems(?: \d+)?$/ })
    .first()
    .click();
  await expect(page.getByRole("region", { name: "Problems", exact: true })).toBeVisible();

  await chat
    .getByRole("textbox", { name: "Message" })
    .fill("Which projects do these two records belong to?");

  const submitted = page.waitForResponse(
    (response) =>
      response.request().method() === "POST" &&
      /\/api\/agent\/sessions\/[^/]+\/messages$/.test(new URL(response.url()).pathname),
  );

  await chat.getByRole("button", { name: "Send", exact: true }).click();
  const response = await submitted;
  expect(response.ok(), await response.text()).toBeTruthy();
  const conversationPath = new URL(response.url()).pathname.replace(/\/messages$/, "");
  const history = await (await request.get(conversationPath)).json();

  const message = history.messages.find(
    (item: { content: string }) =>
      item.content === "Which projects do these two records belong to?",
  );

  expect(message.context.title).toBe("Problems");
  expect(message.citations).toHaveLength(2);
  expect(
    message.citations
      .map(
        (item: { inspection: { primary: { notePath: string } } }) =>
          item.inspection.primary.notePath,
      )
      .sort(),
  ).toEqual(["notes/type-views/items/east-beacon.md", "notes/type-views/items/harbor-map.md"]);

  expect(message.citations[0].text).toMatch(/[^\n]+: (East beacon timing|Harbor map refresh)/);

  for (const item of message.citations) {
    expect(item.source.route).toContain("/notes/tv-work-item");
    expect(item.inspection.lookups[0].arguments.variables.ref).toBe(
      item.inspection.primary.notePath,
    );
  }
});

test("a chat source opens the indicated Markdown line in Explorer", async ({ page, request }) => {
  const created = await request.post("/api/agent/sessions", { data: { title: "Source link" } });
  expect(created.ok()).toBe(true);
  const { session } = await created.json();
  const endpoint = `/api/agent/sessions/${session.id}`;

  try {
    await page.route(endpoint, (route) =>
      route.fulfill({
        json: {
          session,
          messages: [
            {
              id: "msg_source",
              role: "assistant",
              createdAt: session.createdAt,
              content: "[Source](/notes/mermaid-note.md#L6)",
            },
          ],
        },
      }),
    );
    await page.goto(`/agent?session=${session.id}`);
    await page.getByRole("link", { name: "Source", exact: true }).click();
    await expect(page.locator('[data-line="6"][aria-current="location"]')).toHaveText(
      "flowchart LR",
    );
  } finally {
    await request.delete(endpoint);
  }
});
