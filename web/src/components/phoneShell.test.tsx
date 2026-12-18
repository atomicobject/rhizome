import { act, cleanup, fireEvent, render, renderHook, screen } from "@testing-library/react";
import { useRef } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FinderPalette } from "./FinderPalette";
import { useModalOverlayFocus } from "./focusManagement";
import { overlayBack } from "./overlayBack";
import { SectionSwitcher } from "./SectionSwitcher";
import { PHONE_QUERY, resetPanesForTests, syncPhone } from "./shellPanes";
import {
  resetSidebarForTests,
  setSidebarCollapsed,
  SIDEBAR_KEY,
  toggleSidebar,
  useWorkbenchSidebar,
} from "./sidebarState";
import { SidebarToggle, WorkbenchSidebar } from "./WorkbenchSidebar";

// The shared shell on a phone (SPEC-0152 US1).

function setPhone(phone: boolean) {
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: (query: string) => ({
      matches: phone && query === PHONE_QUERY,
      addEventListener() {},
      removeEventListener() {},
    }),
  });
  act(() => syncPhone());
}

const marked = () => "rhizomeOverlay" in (window.history.state ?? {});

/** jsdom moves through history on a later task, as browsers do. */
const settle = () => act(() => new Promise<void>((done) => window.setTimeout(done, 20)));

beforeEach(() => {
  window.localStorage.clear();
  window.history.replaceState({}, "", "/notes");
  resetSidebarForTests();
  resetPanesForTests();
  setPhone(true);
});

afterEach(async () => {
  cleanup();
  resetSidebarForTests();
  await settle();
  Reflect.deleteProperty(window, "matchMedia");
  syncPhone();
});

describe("the sidebar on a phone", () => {
  it("starts closed and never writes the drawer over the wide window's choice", () => {
    window.localStorage.setItem(SIDEBAR_KEY, JSON.stringify({ collapsed: false, width: 300 }));
    resetSidebarForTests();
    const { result } = renderHook(() => useWorkbenchSidebar());

    expect(result.current.collapsed).toBe(true);
    act(() => toggleSidebar());
    expect(result.current.collapsed).toBe(false);
    act(() => toggleSidebar());
    expect(window.localStorage.getItem(SIDEBAR_KEY)).toBe(
      JSON.stringify({ collapsed: false, width: 300 }),
    );

    // Turned to a wide window with the drawer open, the stored choice shows.
    act(() => toggleSidebar());
    setPhone(false);
    expect(result.current.collapsed).toBe(false);
    act(() => toggleSidebar());
    expect(result.current.collapsed).toBe(true);

    // Back on the phone the drawer starts closed again.
    act(() => toggleSidebar());
    setPhone(true);
    expect(result.current.collapsed).toBe(true);
    expect(JSON.parse(window.localStorage.getItem(SIDEBAR_KEY) ?? "{}").collapsed).toBe(false);
  });

  it("opens as a modal drawer that the scrim, its button, and Escape close", () => {
    render(
      <>
        <SidebarToggle />
        <WorkbenchSidebar title="Vault">
          <button type="button">All notes</button>
        </WorkbenchSidebar>
      </>,
    );
    expect(screen.queryByRole("dialog")).toBeNull();
    const toggle = screen.getByRole("button", { name: "Show sidebar" });
    toggle.focus();
    fireEvent.click(toggle);

    const drawer = screen.getByRole("dialog", { name: "Navigation" });
    expect(drawer).toHaveFocus();

    // Tab stays inside the drawer.
    const close = screen.getByRole("button", { name: "Close navigation" });
    const row = screen.getByRole("button", { name: "All notes" });
    row.focus();
    fireEvent.keyDown(row, { key: "Tab" });
    expect(close).toHaveFocus();
    fireEvent.keyDown(close, { key: "Tab", shiftKey: true });
    expect(row).toHaveFocus();

    // Choosing something inside leaves it open; only navigation closes it.
    fireEvent.click(row);
    expect(screen.getByRole("dialog")).toBeVisible();

    fireEvent.keyDown(row, { key: "Escape" });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(toggle).toHaveFocus();

    fireEvent.click(toggle);
    fireEvent.click(document.querySelector(".workbench-sidebar__scrim")!);
    expect(screen.queryByRole("dialog")).toBeNull();

    fireEvent.click(toggle);
    fireEvent.click(screen.getByRole("button", { name: "Close navigation" }));
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("closes on Back without leaving the page, and on navigation", async () => {
    const { result } = renderHook(() => useWorkbenchSidebar());

    act(() => setSidebarCollapsed(false));
    expect(marked()).toBe(true);
    window.history.back();
    await settle();
    expect(result.current.collapsed).toBe(true);
    expect(window.location.pathname).toBe("/notes");

    // Navigating from the open drawer takes over its entry, so Back from the
    // new page returns straight to this one.
    act(() => setSidebarCollapsed(false));
    window.history.pushState({}, "", "/notes?note=a.md");
    act(() => void window.dispatchEvent(new PopStateEvent("popstate")));
    expect(result.current.collapsed).toBe(true);
    expect(marked()).toBe(false);
    window.history.back();
    await settle();
    expect(window.location.search).toBe("");
    expect(marked()).toBe(false);
  });
});

describe("overlayBack", () => {
  it("gives its entry back when the overlay closes itself", async () => {
    const close = vi.fn();
    const sync = overlayBack(close);

    sync(true);
    expect(marked()).toBe(true);
    // The app announces its own changes; one that leaves the entry is not Back.
    window.dispatchEvent(new PopStateEvent("popstate"));
    expect(close).not.toHaveBeenCalled();

    sync(false);
    await settle();
    expect(marked()).toBe(false);
    expect(close).not.toHaveBeenCalled();
  });

  it("hands the entry to an overlay that opens as another closes", async () => {
    const first = overlayBack(() => {});
    const second = overlayBack(() => {});

    first(true);
    first(false);
    second(true);
    await settle();
    expect(marked()).toBe(true);
    second(false);
    await settle();
    expect(marked()).toBe(false);
    expect(window.location.pathname).toBe("/notes");
  });

  it("steps back off a dismissed overlay entry when Forward revisits it", async () => {
    let open = false;

    const sync = overlayBack(() => {
      open = false;
      sync(false);
    });

    open = true;
    sync(true);
    expect(marked()).toBe(true);

    window.history.back();
    await settle();
    expect(open).toBe(false);
    expect(marked()).toBe(false);

    window.history.forward();
    await settle();
    expect(open).toBe(false);
    expect(marked()).toBe(false);
    expect(window.location.pathname).toBe("/notes");
  });

  it("drops its marker when replaceState changes destination so closing keeps the new chat", async () => {
    window.history.replaceState({}, "", "/agent?session=a");
    let open = true;

    const sync = overlayBack(() => {
      open = false;
      sync(false);
    });

    sync(true);
    expect(marked()).toBe(true);

    // AgentWorkspace updates the URL by copying window.history.state via replaceState.
    window.history.replaceState(window.history.state, "", "/agent?session=b");
    window.dispatchEvent(new PopStateEvent("popstate"));
    await settle();

    expect(open).toBe(false);
    expect(marked()).toBe(false);
    expect(window.location.pathname + window.location.search).toBe("/agent?session=b");
  });
});

describe("the phone top bar's section menu", () => {
  it("names the current section and lists every section", () => {
    const onSelect = vi.fn();
    render(<SectionSwitcher route="notes" onSelect={onSelect} tasksNeeds={2} compact />);

    expect(screen.queryByRole("button", { name: "Agents" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /Notes/, current: "page" }));
    expect(screen.getByRole("menuitemradio", { name: "Notes", checked: true })).toHaveFocus();
    expect(screen.queryByRole("menuitem", { name: "Keyboard shortcuts" })).toBeNull();
    fireEvent.click(screen.getByRole("menuitemradio", { name: "Agents" }));
    expect(onSelect).toHaveBeenCalledWith("agent");
  });
});

describe("the finder on a phone", () => {
  it("has a close button and offers a full-text search for the query", async () => {
    const onSearchAll = vi.fn();
    const onClose = vi.fn();

    HTMLDialogElement.prototype.showModal ??= function (this: HTMLDialogElement) {
      this.open = true;
    };

    HTMLDialogElement.prototype.close ??= function (this: HTMLDialogElement) {
      this.open = false;
    };

    render(
      <FinderPalette
        open
        label="Find a note or file"
        placeholder="Find…"
        search={() => Promise.resolve([])}
        onOpen={() => {}}
        onClose={onClose}
        onSearchAll={onSearchAll}
        emptyText={(query) => `Nothing matches ${query}`}
      />,
    );
    await settle();
    expect(screen.queryByRole("button", { name: /Search all notes/ })).toBeNull();

    fireEvent.change(screen.getByRole("combobox"), { target: { value: " sync " } });
    await settle();
    fireEvent.click(screen.getByRole("button", { name: "Search all notes for “sync”" }));
    expect(onSearchAll).toHaveBeenCalledWith(" sync ");
    expect(onClose).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it("lets Tab reach its buttons and wraps focus inside the dialog", async () => {
    HTMLDialogElement.prototype.showModal ??= function (this: HTMLDialogElement) {
      this.open = true;
    };

    HTMLDialogElement.prototype.close ??= function (this: HTMLDialogElement) {
      this.open = false;
    };

    render(
      <FinderPalette
        open
        label="Find a note or file"
        placeholder="Find…"
        search={() => Promise.resolve([])}
        onOpen={() => {}}
        onClose={() => {}}
        onSearchAll={() => {}}
        emptyText={(query) => `Nothing matches ${query}`}
      />,
    );
    await settle();

    const input = screen.getByRole("combobox");
    const close = screen.getByRole("button", { name: "Close" });

    fireEvent.change(input, { target: { value: "sync" } });
    await settle();

    const searchAll = screen.getByRole("button", { name: "Search all notes for “sync”" });

    // Tab from the input is not suppressed so the browser advances to the Close button.
    input.focus();
    expect(input).toHaveFocus();
    expect(fireEvent.keyDown(input, { key: "Tab" })).toBe(true);

    // Shift+Tab from the input wraps to the last button, and Tab from the last button wraps back.
    fireEvent.keyDown(input, { key: "Tab", shiftKey: true });
    expect(searchAll).toHaveFocus();
    fireEvent.keyDown(searchAll, { key: "Tab" });
    expect(input).toHaveFocus();

    // Tab from Close is also left to the browser to reach Search all notes.
    close.focus();
    expect(fireEvent.keyDown(close, { key: "Tab" })).toBe(true);
  });

  it("tracks visualViewport height for phone keyboards without breaking pinch zoom", () => {
    const previous = Object.getOwnPropertyDescriptor(window, "visualViewport");

    const setViewport = (height: number, offsetTop: number, scale: number) => {
      Object.defineProperty(window, "visualViewport", {
        configurable: true,
        value: {
          height,
          offsetTop,
          scale,
          addEventListener() {},
          removeEventListener() {},
        },
      });
      act(() => syncPhone());
    };

    try {
      setViewport(412, 18, 1);
      expect(document.documentElement.style.getPropertyValue("--phone-viewport-height")).toBe(
        "412px",
      );
      expect(document.documentElement.style.getPropertyValue("--phone-viewport-top")).toBe("18px");

      // Pinch-zooming should not shrink the app shell to the zoomed slice.
      setViewport(320, 40, 2);
      expect(document.documentElement.style.getPropertyValue("--phone-viewport-height")).toBe("");
      expect(document.documentElement.style.getPropertyValue("--phone-viewport-top")).toBe("");

      // Leaving phone mode clears the keyboard height variables.
      setViewport(412, 0, 1);
      setPhone(false);
      expect(document.documentElement.style.getPropertyValue("--phone-viewport-height")).toBe("");
    } finally {
      if (previous) Object.defineProperty(window, "visualViewport", previous);
      else Reflect.deleteProperty(window, "visualViewport");
      act(() => syncPhone());
    }
  });

  it("moves focus into a phone modal pane on open and returns it to the trigger on close", () => {
    function PaneHarness({ open }: { open: boolean }) {
      const ref = useRef<HTMLElement>(null);

      useModalOverlayFocus(open, ref);

      return (
        <>
          <button type="button">Show right pane</button>
          {open ? (
            <aside ref={ref} tabIndex={-1} aria-label="Note context">
              <button type="button">Close</button>
            </aside>
          ) : null}
        </>
      );
    }

    const { rerender } = render(<PaneHarness open={false} />);
    const trigger = screen.getByRole("button", { name: "Show right pane" });

    trigger.focus();
    rerender(<PaneHarness open />);
    const pane = screen.getByLabelText("Note context");

    expect(pane).toHaveFocus();

    rerender(<PaneHarness open={false} />);
    expect(trigger).toHaveFocus();
  });
});
