import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";

import { FULL_WINDOW_MESSAGE, SET_FULL_WINDOW_MESSAGE } from "../src/lib/customViewMessages";
// Loaded once up front, so the first test's fresh import reuses the transform.
import "./index";

const parentDescriptor = Object.getOwnPropertyDescriptor(window, "parent")!;

afterEach(() => {
  Object.defineProperty(window, "parent", parentDescriptor);
  vi.useRealTimers();
  vi.restoreAllMocks();
  document.body.replaceChildren();
});

/** The kit as a framed view, under a same-origin workspace window. */
async function framedKit(workspace: Window) {
  Object.defineProperty(window, "parent", { configurable: true, value: workspace });
  vi.resetModules();

  return import("./index");
}

function workspaceWindow() {
  const host = document.createElement("iframe");
  document.body.append(host);
  const workspace = host.contentWindow!;
  const sent = vi.spyOn(workspace, "postMessage").mockImplementation(() => undefined);

  return { workspace, asked: () => sent.mock.calls.map(([message]) => message) };
}

function FullWindowButton({ kit }: { kit: Awaited<ReturnType<typeof framedKit>> }) {
  const { full, setFull, available } = kit.useFullWindow();

  return (
    <>
      <button type="button" disabled={!available} onClick={() => setFull(!full)}>
        {full ? "Exit full window" : "Full window"}
      </button>
      <input aria-label="Filter" />
    </>
  );
}

it("follows the workspace and asks it for the window", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout"] });
  const { workspace, asked } = workspaceWindow();
  const kit = await framedKit(workspace);
  render(<FullWindowButton kit={kit} />);

  fireEvent.click(screen.getByRole("button", { name: "Full window" }));
  expect(asked()).toEqual([{ type: SET_FULL_WINDOW_MESSAGE, full: true }]);

  // Only the workspace says what the state is.
  act(() =>
    window.dispatchEvent(
      new MessageEvent("message", {
        source: workspace,
        origin: window.location.origin,
        data: { type: FULL_WINDOW_MESSAGE, full: true },
      }),
    ),
  );
  fireEvent.click(screen.getByRole("button", { name: "Exit full window" }));
  expect(asked().at(-1)).toEqual({ type: SET_FULL_WINDOW_MESSAGE, full: false });

  // Esc returns, unless the view used it or it was typed in a field.
  const escape = (target: Element, used = false) => {
    const event = new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true });

    if (used) event.preventDefault();
    target.dispatchEvent(event);
    vi.runAllTimers();
  };

  const before = asked().length;
  escape(screen.getByRole("textbox", { name: "Filter" }));
  escape(document.body, true);
  expect(asked()).toHaveLength(before);

  escape(document.body);
  expect(asked()).toHaveLength(before + 1);
  expect(asked().at(-1)).toEqual({ type: SET_FULL_WINDOW_MESSAGE, full: false });
});

it("is unavailable and asks nothing on a standalone page", async () => {
  const kit = await framedKit(window);
  const sent = vi.spyOn(window, "postMessage");
  render(<FullWindowButton kit={kit} />);

  expect(screen.getByRole("button", { name: "Full window" })).toBeDisabled();
  fireEvent.keyDown(document.body, { key: "Escape" });
  expect(sent).not.toHaveBeenCalled();
});
