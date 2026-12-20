import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";

import {
  resetPanesForTests,
  setPaneOwnContent,
  setPaneViewPage,
  togglePaneOpen,
  useShellPanes,
} from "./shellPanes";

beforeEach(() => {
  window.localStorage.clear();
  resetPanesForTests();
  setPaneOwnContent(true);
});

describe("the pane beside a note's view", () => {
  it("starts closed on a view page and open on an ordinary note", () => {
    const { result } = renderHook(() => useShellPanes());

    expect(result.current.paneCollapsed).toBe(false);
    act(() => setPaneViewPage(true));
    expect(result.current.paneCollapsed).toBe(true);
    act(() => setPaneViewPage(false));
    expect(result.current.paneCollapsed).toBe(false);
  });

  it("keeps the reader's choice on view pages apart from ordinary notes", () => {
    const { result } = renderHook(() => useShellPanes());

    act(() => setPaneViewPage(true));
    act(() => togglePaneOpen(false));
    expect(result.current.paneCollapsed).toBe(false);

    // Closing it on an ordinary note leaves view pages open.
    act(() => setPaneViewPage(false));
    act(() => togglePaneOpen(false));
    expect(result.current.paneCollapsed).toBe(true);
    act(() => setPaneViewPage(true));
    expect(result.current.paneCollapsed).toBe(false);
  });

  it("remembers the view-page choice across reloads", () => {
    act(() => setPaneViewPage(true));
    act(() => togglePaneOpen(false));
    resetPanesForTests();
    setPaneOwnContent(true);
    setPaneViewPage(true);

    const { result } = renderHook(() => useShellPanes());

    expect(result.current.paneCollapsed).toBe(false);
    expect(result.current.viewPaneOpen).toBe(true);
  });

  it("reports viewPaneOpen independently of ordinary note collapse", () => {
    const { result } = renderHook(() => useShellPanes());

    expect(result.current.viewPaneOpen).toBe(false);
    act(() => setPaneViewPage(true));
    act(() => togglePaneOpen(false));
    expect(result.current.viewPaneOpen).toBe(true);
    act(() => togglePaneOpen(false));
    expect(result.current.viewPaneOpen).toBe(false);
  });
});
