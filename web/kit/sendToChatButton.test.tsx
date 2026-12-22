import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";

import { setRequestAction } from "../src/components/chat/requestAction";
import { CHAT_RESULT_MESSAGE, SEND_TO_CHAT_MESSAGE } from "../src/lib/customViewMessages";
// Loaded once up front, so the first test's fresh import reuses the transform
// instead of compiling the whole kit inside its timeout.
import "./index";

const parentDescriptor = Object.getOwnPropertyDescriptor(window, "parent")!;

const clipboard = Object.getOwnPropertyDescriptor(navigator, "clipboard");

afterEach(() => {
  setRequestAction("chat");
  Object.defineProperty(window, "parent", parentDescriptor);

  if (clipboard) Object.defineProperty(navigator, "clipboard", clipboard);
  else Reflect.deleteProperty(navigator, "clipboard");
  vi.restoreAllMocks();
  document.body.replaceChildren();
});

function stubClipboard(writeText: (text: string) => Promise<void>) {
  const write = vi.fn(writeText);

  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText: write },
  });

  return write;
}

async function standaloneKit() {
  vi.resetModules();

  return import("./index");
}

it("sends the request to chat in the workspace", async () => {
  const host = document.createElement("iframe");
  document.body.append(host);
  const parent = host.contentWindow!;
  const sent = vi.spyOn(parent, "postMessage").mockImplementation(() => undefined);
  Object.defineProperty(window, "parent", { configurable: true, value: parent });
  const kit = await standaloneKit();

  render(<kit.SendToChatButton text="/ao-kb:curate Prepare a brief" />);
  fireEvent.click(screen.getByRole("button", { name: "Send to Rhizome chat" }));

  expect(sent).toHaveBeenCalledWith(
    {
      type: SEND_TO_CHAT_MESSAGE,
      requestId: "chat-1",
      text: "/ao-kb:curate Prepare a brief",
      mode: "send",
    },
    window.location.origin,
  );
  window.dispatchEvent(
    new MessageEvent("message", {
      source: parent,
      origin: window.location.origin,
      data: { type: CHAT_RESULT_MESSAGE, requestId: "chat-1" },
    }),
  );
  expect(await screen.findByRole("status")).toHaveTextContent("Sent to Rhizome chat.");
});

it("copies the request where there is no chat", async () => {
  const write = stubClipboard(async () => undefined);
  const kit = await standaloneKit();

  const onSent = vi.fn();

  render(<kit.SendToChatButton text="Prepare a brief" mode="draft" onSent={onSent} />);
  fireEvent.click(screen.getByRole("button", { name: "Draft in Rhizome chat" }));
  expect(await screen.findByRole("status")).toHaveTextContent(
    "Rhizome chat is not available here, so the request was copied.",
  );
  expect(write).toHaveBeenCalledWith("Prepare a brief");
  expect(onSent).toHaveBeenCalledOnce();
  // Falling back to a copy does not change the person's choice.
  expect(screen.getByRole("button", { name: "Draft in Rhizome chat" })).toBeVisible();
});

it("makes a choice from any button's menu every button's default, and remembers it", async () => {
  const write = stubClipboard(async () => undefined);
  const kit = await standaloneKit();

  const { unmount } = render(
    <>
      <kit.SendToChatButton text="First" />
      <kit.SendToChatButton text="Second" count={2} />
    </>,
  );

  const [first] = screen.getAllByRole("button", { name: "More ways to use this request" });
  fireEvent.click(first!);
  expect(screen.getByRole("menuitemradio", { name: "Send to Rhizome chat" })).toHaveFocus();
  expect(screen.getByRole("menuitemradio", { name: "Send to Rhizome chat" })).toBeChecked();
  // Escape closes the menu and gives focus back to its button.
  fireEvent.keyDown(document, { key: "Escape" });
  expect(screen.queryByRole("menu")).toBeNull();
  expect(first).toHaveFocus();
  fireEvent.click(first!);
  fireEvent.click(screen.getByRole("menuitemradio", { name: "Copy request" }));
  expect(await screen.findByText("Copied.")).toBeVisible();
  expect(screen.queryByRole("menu")).toBeNull();

  // Both buttons now copy, the other one too.
  expect(screen.getByRole("button", { name: "Copy request" })).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Copy request (2)" }));
  await waitFor(() => expect(write.mock.calls).toEqual([["First"], ["Second"]]));

  // The choice outlives the page.
  unmount();
  vi.resetModules();
  const again = await import("./index");
  render(<again.SendToChatButton text="Third" />);
  expect(screen.getByRole("button", { name: "Copy request" })).toBeVisible();
  expect(window.localStorage.getItem("rhizome:request-action:v1")).toBe("copy");
});

it("shows the request to copy by hand when the clipboard refuses, and a build failure", async () => {
  stubClipboard(async () => Promise.reject(new Error("denied")));
  const kit = await standaloneKit();
  const onSent = vi.fn();

  const { rerender } = render(
    <kit.SendToChatButton text={async () => "Built request"} onSent={onSent} />,
  );

  fireEvent.click(screen.getByRole("button", { name: "More ways to use this request" }));
  fireEvent.click(screen.getByRole("menuitemradio", { name: "Copy request" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("Could not copy.");
  expect(screen.getByRole("textbox", { name: "Request" })).toHaveValue("Built request");
  expect(onSent).not.toHaveBeenCalled();

  rerender(<kit.SendToChatButton text={async () => Promise.reject(new Error("stale item"))} />);
  fireEvent.click(screen.getByRole("button", { name: "Copy request" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Could not build the request: stale item",
  );
});

it("keeps up with a choice made while no button was mounted, and sends nothing after the page changed", async () => {
  const kit = await standaloneKit();
  const first = render(<kit.SendToChatButton text="First" />);

  expect(screen.getByRole("button", { name: "Send to Rhizome chat" })).toBeVisible();
  first.unmount();
  // Another frame chose Copy meanwhile.
  window.localStorage.setItem("rhizome:request-action:v1", "copy");
  const second = render(<kit.SendToChatButton text="Second" />);
  expect(screen.getByRole("button", { name: "Copy request" })).toBeVisible();
  second.unmount();
  setRequestAction("chat");

  let finish: (text: string) => void = () => undefined;
  const building = new Promise<string>((resolve) => (finish = resolve));
  const send = vi.spyOn(window.parent, "postMessage");
  render(<kit.SendToChatButton text={() => building} />);
  fireEvent.click(screen.getByRole("button", { name: "Send to Rhizome chat" }));
  window.history.pushState({}, "", "/somewhere-else");
  finish("Late request");
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "The page changed, so the request was not sent.",
  );
  expect(send).not.toHaveBeenCalled();
  window.history.back();
});

it("keeps the choice made here when browser storage is full", async () => {
  const kit = await standaloneKit();
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new DOMException("full", "QuotaExceededError");
  });
  stubClipboard(async () => undefined);
  render(<kit.SendToChatButton text="Request" />);

  fireEvent.click(screen.getByRole("button", { name: "More ways to use this request" }));
  fireEvent.click(screen.getByRole("menuitemradio", { name: "Copy request" }));
  expect(await screen.findByText("Copied.")).toBeVisible();
  expect(screen.getByRole("button", { name: "Copy request" })).toBeVisible();

  // Another frame saves Send once storage has room again.
  vi.mocked(Storage.prototype.setItem).mockRestore();
  window.localStorage.setItem("rhizome:request-action:v1", "chat");
  act(() => {
    window.dispatchEvent(new StorageEvent("storage", { key: "rhizome:request-action:v1" }));
  });
  expect(screen.getByRole("button", { name: "Send to Rhizome chat" })).toBeVisible();
});

it("sends nothing when the button goes away while its request is built", async () => {
  const kit = await standaloneKit();
  let finish: (text: string) => void = () => undefined;
  const building = new Promise<string>((resolve) => (finish = resolve));
  const send = vi.spyOn(window.parent, "postMessage");
  const write = stubClipboard(async () => undefined);
  const { unmount } = render(<kit.SendToChatButton text={() => building} />);

  fireEvent.click(screen.getByRole("button", { name: "Send to Rhizome chat" }));
  unmount();
  await act(async () => finish("Late request"));

  expect(send).not.toHaveBeenCalled();
  expect(write).not.toHaveBeenCalled();
});

it("closes an open menu when the request becomes disabled", async () => {
  const kit = await standaloneKit();
  const { rerender } = render(<kit.SendToChatButton text="Request" />);

  fireEvent.click(screen.getByRole("button", { name: "More ways to use this request" }));
  expect(screen.getByRole("menu")).toBeVisible();
  rerender(<kit.SendToChatButton text="Request" disabled />);
  expect(screen.queryByRole("menu")).toBeNull();
});

it("names the task on its main part and keeps the actions in its menu", async () => {
  const write = stubClipboard(async () => undefined);
  const kit = await standaloneKit();

  render(<kit.SendToChatButton text="Investigate INV-1" label="Investigate" count={2} />);
  const main = screen.getByRole("button", { name: "Investigate (2)" });
  expect(main).toHaveAttribute("title", "Send to Rhizome chat (2)");

  fireEvent.click(screen.getByRole("button", { name: "More ways to use this request" }));
  fireEvent.click(screen.getByRole("menuitemradio", { name: "Copy request (2)" }));
  expect(await screen.findByRole("status")).toHaveTextContent("Copied.");
  expect(write).toHaveBeenCalledWith("Investigate INV-1");
  expect(screen.getByRole("button", { name: "Investigate (2)" })).toHaveAttribute(
    "title",
    "Copy request (2)",
  );
});
