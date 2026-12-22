import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";

import { withFakeFetch } from "../test/fakeFetch";
import {
  bridgePanelEscape,
  PanelBarItems,
  panelIdentity,
  panelPreferenceScope,
  type SidebarPanel,
  SidebarPanelSlot,
  splitPanelHeight,
  usePanelOpen,
} from "./SidebarPanelSlot";

const http = withFakeFetch();

const PANEL: SidebarPanel = { identity: "experience:kb", title: "Contents" };

// Panel content with its own state, to see whether it stays mounted.
function Counter({ subject }: { subject: string }) {
  const [count, setCount] = useState(0);

  return (
    <button type="button" onClick={() => setCount(count + 1)}>
      {subject} {count}
    </button>
  );
}

function Slot({ panel = PANEL, subject = "a" }: { panel?: SidebarPanel | null; subject?: string }) {
  return (
    <SidebarPanelSlot
      vaultKey="/vault"
      panel={panel}
      navigation={
        <button type="button" data-testid="nav">
          Navigation
        </button>
      }
    >
      <Counter subject={subject} />
    </SidebarPanelSlot>
  );
}

const region = () => screen.getByRole("region", { name: "Contents panel" });

const title = () => screen.getByRole("button", { name: "Contents" });

const coverButton = () => screen.getByRole("button", { name: "Fill the sidebar with Contents" });

const divider = () => screen.getByRole("separator", { name: "Resize Contents panel" });

// SAFETY: the slot always wraps the navigation in its own element.
const navigation = () => screen.getByTestId("nav").parentElement as HTMLElement;

// SAFETY: the slot always wraps the panel's content in the panel body.
const body = () =>
  screen
    .getByRole("button", { name: /^a /, hidden: true })
    .closest(".sidebar-panel__body") as HTMLElement;

const patches = () =>
  http
    .requests()
    .filter((request) => request.method === "PATCH")
    .map((request) => JSON.parse(request.body ?? "{}"));

describe("the sidebar panel slot", () => {
  it("tells a panel nested in the navigation it is closed while the outer panel covers it", () => {
    function Shown() {
      return <span data-testid="inner">{usePanelOpen() ? "open" : "closed"}</span>;
    }

    render(
      <SidebarPanelSlot
        vaultKey="/vault"
        panel={{ identity: "files", title: "Files" }}
        navigation={
          <SidebarPanelSlot vaultKey="/vault" panel={PANEL} navigation={null}>
            <Shown />
          </SidebarPanelSlot>
        }
      >
        <span>Tree</span>
      </SidebarPanelSlot>,
    );

    expect(screen.getByTestId("inner")).toHaveTextContent("open");
    fireEvent.click(screen.getByRole("button", { name: "Fill the sidebar with Files" }));
    expect(screen.getByTestId("inner")).toHaveTextContent("closed");
  });

  it("shows split with a divider, minimised to its title bar, and cover over the navigation", async () => {
    render(<Slot />);

    // Split: navigation, divider, and body all present and live.
    expect(region()).toBeInTheDocument();
    expect(divider()).toHaveAttribute("aria-orientation", "horizontal");
    expect(title()).toHaveAttribute("aria-expanded", "true");
    expect(navigation()).not.toHaveAttribute("inert");
    expect(body()).toBeVisible();

    // Minimised: the body hides and goes inert; the bar stays reachable.
    fireEvent.click(title());
    await waitFor(() => expect(title()).toHaveAttribute("aria-expanded", "false"));
    expect(body()).not.toBeVisible();
    expect(body()).toHaveAttribute("inert");
    expect(screen.queryByRole("separator")).toBeNull();
    // The bar is one target: the panel opens before it can fill the sidebar.
    expect(screen.queryByRole("button", { name: /^Fill the sidebar/ })).toBeNull();
    fireEvent.click(title());
    await waitFor(() => expect(title()).toHaveAttribute("aria-expanded", "true"));

    // Cover puts the panel over the navigation, which goes inert.
    fireEvent.click(coverButton());
    expect(coverButton()).toHaveAttribute("aria-pressed", "true");
    expect(body()).toBeVisible();
    expect(navigation()).not.toBeVisible();
    expect(navigation()).toHaveAttribute("inert");
    expect(screen.queryByRole("separator")).toBeNull();

    // And back to split.
    fireEvent.click(coverButton());
    expect(coverButton()).toHaveAttribute("aria-pressed", "false");
    expect(navigation()).toBeVisible();
    expect(divider()).toBeInTheDocument();
  });

  it("moves focus to the surviving control before hiding the region that holds it", async () => {
    render(<Slot />);

    screen.getByRole("button", { name: "a 0" }).focus();
    fireEvent.click(title());
    await waitFor(() => expect(title()).toHaveFocus());

    fireEvent.click(title());
    await waitFor(() => expect(body()).toBeVisible());
    screen.getByTestId("nav").focus();
    fireEvent.click(coverButton());
    expect(coverButton()).toHaveFocus();
  });

  it("returns from cover to split on Escape, after a child menu has had the chance to consume it", () => {
    render(<Slot />);
    fireEvent.click(coverButton());
    const inner = screen.getByRole("button", { name: "a 0" });

    inner.addEventListener("keydown", (event) => event.preventDefault(), { once: true });
    fireEvent.keyDown(inner, { key: "Escape" });
    expect(coverButton()).toHaveAttribute("aria-pressed", "true");

    fireEvent.keyDown(inner, { key: "Escape" });
    expect(coverButton()).toHaveAttribute("aria-pressed", "false");
    expect(navigation()).toBeVisible();
  });

  it("returns from cover on an Escape its panel frame left unconsumed", () => {
    render(<Slot panel={{ ...PANEL, owns: "panel-frame-kb" }} />);
    const frame = document.createElement("iframe");
    frame.id = "panel-frame-kb";
    document.body.append(frame);
    bridgePanelEscape(frame);
    fireEvent.click(coverButton());
    const page = frame.contentDocument!.body;

    const escape = () =>
      act(() => {
        page.dispatchEvent(
          new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }),
        );
      });

    // A menu in the panel's page consumes the first.
    page.addEventListener("keydown", (event) => event.preventDefault(), { once: true });
    escape();
    expect(coverButton()).toHaveAttribute("aria-pressed", "true");

    escape();
    expect(coverButton()).toHaveAttribute("aria-pressed", "false");
    frame.remove();
  });

  it("resizes from the keyboard and remembers height and minimised state per vault and panel identity", async () => {
    const first = render(<Slot />);

    fireEvent.keyDown(divider(), { key: "ArrowUp" });
    await waitFor(() => expect(divider()).toHaveAttribute("aria-valuenow", "296"));
    expect(region().style.getPropertyValue("--panel-height")).toBe("296px");
    fireEvent.keyDown(divider(), { key: "ArrowDown" });
    fireEvent.keyDown(divider(), { key: "ArrowDown" });
    await waitFor(() => expect(divider()).toHaveAttribute("aria-valuenow", "264"));
    fireEvent.click(title());
    await waitFor(() => expect(title()).toHaveAttribute("aria-expanded", "false"));

    await waitFor(() =>
      expect(patches().at(-1)).toMatchObject({
        scope: { viewId: "experience:kb", context: { kind: "standalone" }, slot: "rhizome-panel" },
        set: { minimised: true },
      }),
    );
    expect(patches().some((patch) => patch.set?.height === 264)).toBe(true);

    first.unmount();
    render(<Slot />);
    await waitFor(() => expect(title()).toHaveAttribute("aria-expanded", "false"));
  });

  it("sizes a split panel to its content, up to 40% of the sidebar, unless the person set a height", () => {
    // Content below the cap: the body's height plus the 39px grip and title row.
    expect(splitPanelHeight({ saved: null, content: 349, slot: 1000 })).toBe(388);
    // Content above the cap scrolls inside a panel 40% of the slot tall.
    expect(splitPanelHeight({ saved: null, content: 607, slot: 800 })).toBe(320);
    // A short page still gets the drag range's minimum; a short sidebar, too.
    expect(splitPanelHeight({ saved: null, content: 20, slot: 1000 })).toBe(120);
    expect(splitPanelHeight({ saved: null, content: 349, slot: 200 })).toBe(120);
    // A tall sidebar still keeps the fitted panel within the divider's range.
    expect(splitPanelHeight({ saved: null, content: 900, slot: 2000 })).toBe(640);
    // Until the page reports, the initial height stands in, under the same cap.
    expect(splitPanelHeight({ saved: null, content: null, slot: 1000 })).toBe(280);
    expect(splitPanelHeight({ saved: null, content: null, slot: 500 })).toBe(200);
    expect(splitPanelHeight({ saved: null, content: 349, slot: null })).toBe(280);
    // A height the person dragged to wins over the content and the cap.
    expect(splitPanelHeight({ saved: 500, content: 349, slot: 800 })).toBe(500);
  });

  it("returns a dragged panel to its content's height on a double-click of the divider", async () => {
    render(<Slot panel={{ ...PANEL, contentHeight: 150 }} />);

    expect(divider()).toHaveAttribute("aria-valuenow", "189");
    expect(divider()).not.toHaveAttribute("title");

    // A click that never moves the divider keeps the panel fitted.
    fireEvent.pointerDown(divider(), { button: 0, clientY: 600, pointerId: 1 });
    fireEvent.pointerUp(divider(), { pointerId: 1 });
    expect(patches()).toEqual([]);

    fireEvent.keyDown(divider(), { key: "ArrowUp" });
    await waitFor(() => expect(divider()).toHaveAttribute("aria-valuenow", "205"));
    expect(patches().at(-1)).toMatchObject({ set: { height: 205 } });

    fireEvent.doubleClick(divider());
    await waitFor(() => expect(divider()).toHaveAttribute("aria-valuenow", "189"));
    expect(region().style.getPropertyValue("--panel-height")).toBe("189px");
    expect(patches().at(-1)).toMatchObject({ unset: ["height"] });
  });

  it("keys a custom panel by its experience, in a slot apart from the panel page's preferences", () => {
    expect(panelIdentity({ kind: "view", viewId: "contents", experienceKey: "kb" })).toBe(
      "experience:kb",
    );
    expect(panelIdentity({ kind: "folder" })).toBeNull();
    expect(panelIdentity({ kind: "none" })).toBeNull();
    // web/kit/preferences.ts keeps a panel page's own values at this view ID with no slot.
    expect(panelPreferenceScope("experience:kb").slot).toBe("rhizome-panel");
  });

  it("keeps the panel's component mounted across subjects and states", async () => {
    const view = render(<Slot subject="a" />);

    fireEvent.click(screen.getByRole("button", { name: "a 0" }));
    view.rerender(<Slot subject="b" />);
    expect(screen.getByRole("button", { name: "b 1" })).toBeInTheDocument();

    fireEvent.click(title());
    await waitFor(() => expect(title()).toHaveAttribute("aria-expanded", "false"));
    fireEvent.click(title());
    await waitFor(() => expect(title()).toHaveAttribute("aria-expanded", "true"));
    fireEvent.click(coverButton());
    expect(screen.getByRole("button", { name: "b 1" })).toBeInTheDocument();
  });

  it("shows a panel's tools in its title row, and only its number once collapsed", async () => {
    const onSelect = vi.fn();
    render(
      <SidebarPanelSlot vaultKey="/vault" panel={PANEL} navigation={null}>
        <PanelBarItems
          number="6 to decide"
          tools={[{ id: "find", label: "Find a record", icon: null, onSelect }]}
        />
      </SidebarPanelSlot>,
    );

    fireEvent.click(screen.getByRole("button", { name: "Find a record" }));
    expect(onSelect).toHaveBeenCalledOnce();
    expect(region()).not.toHaveTextContent("6 to decide");

    fireEvent.click(title());
    await waitFor(() => expect(title()).toHaveAccessibleDescription("6 to decide"));
    expect(region()).toHaveTextContent("Contents6 to decide");
    expect(screen.queryByRole("button", { name: "Find a record" })).toBeNull();
  });

  it("keeps the navigation mounted when the panel comes and goes", () => {
    const view = render(<Slot panel={null} />);
    const nav = screen.getByTestId("nav");

    expect(screen.queryByRole("region")).toBeNull();
    view.rerender(<Slot />);
    expect(screen.getByTestId("nav")).toBe(nav);
    view.rerender(<Slot panel={null} />);
    expect(screen.getByTestId("nav")).toBe(nav);
  });
});
