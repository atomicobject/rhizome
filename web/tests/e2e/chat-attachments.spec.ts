import { expect, test } from "./fixtures";

test("files picked, dropped and pasted are uploaded and sent as file citations", async ({
  page,
  request,
}) => {
  await page.goto("/agent?session=");
  const input = page.getByRole("textbox", { name: "Message", exact: true });

  await input.fill("Ingest  and  and ");
  await input.evaluate((field: HTMLTextAreaElement) => field.setSelectionRange(7, 7));
  await page
    .locator('.agent-composer input[type="file"]')
    .setInputFiles({ name: "notes.md", mimeType: "text/markdown", buffer: Buffer.from("# Notes") });
  await expect(input).toHaveValue("Ingest 📎 notes.md [1] and  and ");

  const end = "Ingest 📎 notes.md [1] and ".length;
  await input.evaluate((field: HTMLTextAreaElement, at) => field.setSelectionRange(at, at), end);
  await page.locator(".agent-composer__frame").evaluate((frame) => {
    const transfer = new DataTransfer();
    transfer.items.add(new File(["a,b"], "export.csv", { type: "text/csv" }));
    frame.dispatchEvent(
      new DragEvent("dragover", { dataTransfer: transfer, bubbles: true, cancelable: true }),
    );
    frame.dispatchEvent(
      new DragEvent("drop", { dataTransfer: transfer, bubbles: true, cancelable: true }),
    );
  });
  await expect(
    page.getByRole("button", { name: "Citation 2: export.csv", exact: true }),
  ).toBeVisible();

  await input.evaluate((field: HTMLTextAreaElement) => {
    field.setSelectionRange(field.value.length, field.value.length);
    const transfer = new DataTransfer();
    transfer.items.add(new File(["transcript"], "call.txt", { type: "text/plain" }));
    field.dispatchEvent(
      new ClipboardEvent("paste", { clipboardData: transfer, bubbles: true, cancelable: true }),
    );
  });
  await expect(input).toHaveValue(
    "Ingest 📎 notes.md [1] and 📎 export.csv [2] and 📎 call.txt [3]",
  );
  await page
    .locator(".agent-composer")
    .screenshot({ path: "test-results/chat-attachments-composer.png" });

  const sent = page.waitForResponse(
    (response) => response.request().method() === "POST" && response.url().endsWith("/messages"),
  );

  await page.getByRole("button", { name: "Send", exact: true }).click();
  const response = await sent;

  expect(response.ok()).toBe(true);

  const history = await (await request.get(response.url().replace(/\/messages$/, ""))).json();
  const [message] = history.messages.filter((item: { role: string }) => item.role === "user");
  expect(message.citations).toEqual(
    ["notes.md", "export.csv", "call.txt"].map((name, index) =>
      expect.objectContaining({
        number: index + 1,
        kind: "file",
        label: name,
        source: expect.objectContaining({
          kind: "file",
          path: expect.stringMatching(
            new RegExp(`^\\.rhizome/agent/attachments/[^/]+/${name.replace(".", "\\.")}$`),
          ),
        }),
      }),
    ),
  );

  // The composer is empty again, so these chips are the sent message's.
  for (const [index, name] of ["notes.md", "export.csv", "call.txt"].entries())
    await expect(
      page.getByRole("button", { name: `Citation ${index + 1}: ${name}`, exact: true }),
    ).toBeVisible();

  await expect(input).toHaveValue("");
  await page.screenshot({ path: "test-results/chat-attachments-sent.png" });
});
