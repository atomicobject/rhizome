import { vi } from "vitest";

/** The kit as a framed view, under a same-origin workspace window. */
export async function framedKit(workspace: Window) {
  Object.defineProperty(window, "parent", { configurable: true, value: workspace });
  vi.resetModules();

  return import("./index");
}

export function workspaceWindow() {
  const host = document.createElement("iframe");
  document.body.append(host);
  const workspace = host.contentWindow!;
  const sent = vi.spyOn(workspace, "postMessage").mockImplementation(() => undefined);

  return { workspace, asked: () => sent.mock.calls.map(([message]) => message) };
}
