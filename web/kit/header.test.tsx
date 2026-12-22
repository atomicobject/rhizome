import { act, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";

import {
  HEADER_ACTION_MESSAGE,
  HEADER_SHOWN_MESSAGE,
  SET_HEADER_MESSAGE,
  type HostMessage,
} from "../src/lib/customViewMessages";
// Loaded once up front, so the first test's fresh import reuses the transform.
import "./index";

const parentDescriptor = Object.getOwnPropertyDescriptor(window, "parent")!;

afterEach(() => {
  Object.defineProperty(window, "parent", parentDescriptor);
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

type Kit = Awaited<ReturnType<typeof framedKit>>;

function Header({
  kit,
  onSearch,
  onMode,
  mode,
}: {
  kit: Kit;
  onSearch: () => void;
  onMode: (value: string) => void;
  mode: string;
}) {
  const { shown } = kit.useViewHeader({
    subtitle: "Harborview",
    actions: [{ id: "search", label: "Search the KB", icon: "search", onSelect: onSearch }],
    switch: {
      id: "mode",
      label: "Read as",
      value: mode,
      options: [
        { value: "answer", label: "Answer" },
        { value: "compare", label: "Compare" },
      ],
      onChange: onMode,
    },
  });

  return <p>{shown ? "In the header" : "Drawn here"}</p>;
}

it("sets the header, runs the view's handlers for the workspace's choices, and removes it", async () => {
  const { workspace, asked } = workspaceWindow();
  const kit = await framedKit(workspace);
  const onSearch = vi.fn();
  const onMode = vi.fn();
  const props = { kit, onSearch, onMode };
  const view = render(<Header {...props} mode="answer" />);

  expect(asked()).toEqual([
    {
      type: SET_HEADER_MESSAGE,
      header: {
        subtitle: "Harborview",
        actions: [{ id: "search", label: "Search the KB", icon: "search" }],
        switch: {
          id: "mode",
          label: "Read as",
          value: "answer",
          options: [
            { value: "answer", label: "Answer" },
            { value: "compare", label: "Compare" },
          ],
        },
      },
    },
  ]);
  expect(screen.getByText("In the header")).toBeInTheDocument();

  const fromWorkspace = (data: HostMessage) =>
    act(() =>
      window.dispatchEvent(
        new MessageEvent("message", { source: workspace, origin: window.location.origin, data }),
      ),
    );

  fromWorkspace({ type: HEADER_ACTION_MESSAGE, id: "search" });
  fromWorkspace({ type: HEADER_ACTION_MESSAGE, id: "mode", value: "compare" });
  expect(onSearch).toHaveBeenCalledOnce();
  expect(onMode).toHaveBeenCalledWith("compare");

  // An unchanged header is not sent again; a changed one is.
  view.rerender(<Header {...props} mode="answer" />);
  expect(asked()).toHaveLength(1);
  view.rerender(<Header {...props} mode="compare" />);
  expect(asked()).toHaveLength(2);

  // Where the workspace draws no header, the view draws the controls itself.
  fromWorkspace({ type: HEADER_SHOWN_MESSAGE, shown: false });
  expect(screen.getByText("Drawn here")).toBeInTheDocument();

  view.unmount();
  expect(asked().at(-1)).toEqual({ type: SET_HEADER_MESSAGE, header: null });
});

it("sends nothing on a standalone page, where no header shows", async () => {
  const kit = await framedKit(window);
  const sent = vi.spyOn(window, "postMessage");
  render(<Header kit={kit} onSearch={vi.fn()} onMode={vi.fn()} mode="answer" />);

  expect(screen.getByText("Drawn here")).toBeInTheDocument();
  expect(sent).not.toHaveBeenCalled();
});

it("tells the workspace when the page links to its record's note itself", async () => {
  const { workspace, asked } = workspaceWindow();
  const kit = await framedKit(workspace);

  function Page({ parent }: { parent: boolean }) {
    kit.useViewHeader({ parent });

    return null;
  }

  const view = render(<Page parent />);
  expect(asked()).toEqual([{ type: SET_HEADER_MESSAGE, header: { parent: true } }]);

  view.rerender(<Page parent={false} />);
  expect(asked().at(-1)).toEqual({ type: SET_HEADER_MESSAGE, header: {} });
});
