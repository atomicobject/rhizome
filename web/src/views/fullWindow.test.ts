import { act, renderHook } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";

import { FULL_WINDOW_MESSAGE, SET_FULL_WINDOW_MESSAGE } from "../lib/customViewMessages";
import { buildNotesLocation, parseNotesLocation } from "../components/notesRoute";
import { isFullWindow, postFullWindow, setFullWindow, useFullWindow } from "./fullWindow";
import { viewRequest } from "./viewBridge";

afterEach(() => {
  window.history.replaceState({}, "", "/");
  document.body.replaceChildren();
  vi.restoreAllMocks();
});

it("reads full=1 on a Notes URL only", () => {
  expect(isFullWindow("/notes", "?view=kb.atlas&full=1")).toBe(true);
  expect(isFullWindow("/notes/type/concept", "?full=1")).toBe(true);
  expect(isFullWindow("/notes", "?view=kb.atlas")).toBe(false);
  expect(isFullWindow("/notes", "?view=kb.atlas&full=true")).toBe(false);
  expect(isFullWindow("/explorer", "?full=1")).toBe(false);
});

it("toggles full=1 as a history entry, keeping the rest of the address", () => {
  window.history.replaceState({}, "", "/notes?view=kb.atlas&area=sales#top");
  const before = window.history.length;
  const { result } = renderHook(useFullWindow);
  expect(result.current).toBe(false);

  act(() => setFullWindow(true));
  expect(result.current).toBe(true);
  expect(`${window.location.search}${window.location.hash}`).toBe(
    "?view=kb.atlas&area=sales&full=1#top",
  );
  expect(window.history.length).toBe(before + 1);

  // Asking again adds no entry.
  act(() => setFullWindow(true));
  expect(window.history.length).toBe(before + 1);

  act(() => setFullWindow(false));
  expect(result.current).toBe(false);
  expect(window.location.search).toBe("?view=kb.atlas&area=sales");

  // Back reopens it.
  act(() => {
    window.history.replaceState({}, "", "/notes?view=kb.atlas&full=1");
    window.dispatchEvent(new PopStateEvent("popstate"));
  });
  expect(result.current).toBe(true);
});

it("does nothing outside Notes", () => {
  window.history.replaceState({}, "", "/explorer");
  setFullWindow(true);
  expect(window.location.search).toBe("");
});

it("stays with the view's tab when the Notes route rebuilds its address", () => {
  const location = parseNotesLocation("/notes", "?view=kb.atlas&area=sales&full=1", "");

  expect(buildNotesLocation({ ...location, viewParams: location.viewParams })).toBe(
    "/notes?view=kb.atlas&area=sales&full=1",
  );
});

it("tells every view frame the state, and a view may only ask with a boolean", () => {
  const frames = ["custom-view-frame", "experience-frame", "panel-frame", "html-note-frame"].map(
    (className) => {
      const frame = document.createElement("iframe");
      frame.className = className;
      document.body.append(frame);

      return vi.spyOn(frame.contentWindow!, "postMessage").mockImplementation(() => undefined);
    },
  );

  postFullWindow(true);
  const message = { type: FULL_WINDOW_MESSAGE, full: true };
  expect(frames.slice(0, 3).map((sent) => sent.mock.calls)).toEqual(
    Array.from({ length: 3 }, () => [[message, window.location.origin]]),
  );
  expect(frames[3]).not.toHaveBeenCalled();

  vi.spyOn(console, "warn").mockImplementation(() => undefined);
  expect(viewRequest({ type: SET_FULL_WINDOW_MESSAGE, full: false }, [])).toEqual({
    kind: "full-window",
    full: false,
  });
  expect(viewRequest({ type: SET_FULL_WINDOW_MESSAGE, full: "yes" }, [])).toBeNull();
  expect(viewRequest({ type: SET_FULL_WINDOW_MESSAGE }, [])).toBeNull();
});
