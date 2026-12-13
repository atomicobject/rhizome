import { afterEach, expect, it } from "vitest";

import { restoredOffset, trackFrameScroll } from "./frameScroll";

afterEach(() => document.body.replaceChildren());

/** A same-origin frame whose scroll the test sets. */
function frame() {
  const element = document.createElement("iframe");
  document.body.append(element);
  const view = element.contentWindow!;
  const root = view.document.scrollingElement ?? view.document.documentElement;
  // jsdom lays nothing out, so scrollTop keeps whatever is set.
  let top = 0;
  Object.defineProperty(root, "scrollTop", {
    configurable: true,
    get: () => top,
    set: (value: number) => (top = value),
  });

  return { view, root };
}

const back = () =>
  new Promise<void>((resolve) => {
    window.addEventListener("popstate", () => resolve(), { once: true });
    window.history.back();
  });

it("returns a framed view to its scroll after Back, and only after Back", async () => {
  window.history.pushState({}, "", "/notes/group/KB?presentation=briefing");
  const first = frame();
  trackFrameScroll(first.view, "group.briefing");
  first.root.scrollTop = 640;
  first.view.dispatchEvent(new Event("scroll"));

  // The app's own navigation is not history traversal.
  window.history.pushState({}, "", "/notes?type=__issues__");
  window.dispatchEvent(new PopStateEvent("popstate"));
  window.history.pushState({}, "", "/notes/group/KB?presentation=briefing");
  window.dispatchEvent(new PopStateEvent("popstate"));
  expect(restoredOffset("group.briefing")).toBeNull();

  // Back to the Briefing's entry: a new frame there scrolls to where it was.
  window.history.pushState({}, "", "/notes?type=__issues__");
  await back();
  expect(window.location.search).toBe("?presentation=briefing");
  const returned = frame();
  trackFrameScroll(returned.view, "group.briefing");
  expect(returned.root.scrollTop).toBe(640);

  // Another view at the same URL keeps its own position.
  expect(restoredOffset("group.overview")).toBeNull();
});
