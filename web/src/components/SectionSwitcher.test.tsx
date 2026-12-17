import { fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { sectionFromShortcut, SectionSwitcher } from "./SectionSwitcher";

const originalPlatform = Object.getOwnPropertyDescriptor(Navigator.prototype, "platform");

function setPlatform(value: string) {
  Object.defineProperty(navigator, "platform", { configurable: true, value });
}

afterEach(() => {
  if (originalPlatform) Object.defineProperty(navigator, "platform", originalPlatform);
  else Reflect.deleteProperty(navigator, "platform");
});

describe("SectionSwitcher", () => {
  it.each([true, false])("keeps all six shortcuts in numeric order (mac=%s)", (mac) => {
    const modifiers = mac ? { altKey: true, metaKey: true } : { ctrlKey: true, shiftKey: true };

    expect(
      [1, 2, 3, 4, 5, 6].map((digit) =>
        sectionFromShortcut(
          new KeyboardEvent("keydown", { code: `Digit${digit}`, ...modifiers }),
          mac,
        ),
      ),
    ).toEqual(["notes", "ontology", "explorer", "agent", "tasks", "graphql"]);
  });

  it("selects Notes and Agents directly and keeps Tasks under Agents", () => {
    setPlatform("MacIntel");
    const onSelect = vi.fn();
    const { rerender } = render(<SectionSwitcher route="notes" onSelect={onSelect} />);
    const notes = screen.getByRole("button", { name: "Notes", current: "page" });
    expect(notes).toHaveAttribute("aria-keyshortcuts", "Alt+Meta+1");
    const agents = screen.getByRole("button", { name: "Agents" });
    expect(agents).toHaveAttribute("aria-keyshortcuts", "Alt+Meta+4");
    fireEvent.click(agents);
    fireEvent.click(notes);
    expect(onSelect.mock.calls).toEqual([["agent"], ["notes"]]);
    rerender(<SectionSwitcher route="tasks" tasksNeeds={3} onSelect={onSelect} />);
    expect(
      screen.getByRole("button", { name: "Agents, 3 tasks need you", current: "page" }),
    ).toHaveTextContent("Agents3");
    fireEvent.click(screen.getByRole("button", { name: "More" }));
    const tasks = screen.getByRole("menuitemradio", { name: "Tasks (3)", checked: true });
    expect(tasks).toHaveFocus();
    fireEvent.keyDown(tasks, { key: "Home" });
    expect(screen.getByRole("menuitemradio", { name: "Ontology" })).toHaveFocus();
    fireEvent.keyDown(document.activeElement!, { key: "End" });
    const shortcuts = screen.getByRole("menuitem", { name: "Keyboard shortcuts" });
    expect(shortcuts).toHaveFocus();
    fireEvent.keyDown(shortcuts, { key: "ArrowUp" });
    const appearance = screen.getByRole("menuitem", { name: "Appearance" });
    expect(appearance).toHaveFocus();
    fireEvent.keyDown(appearance, { key: "ArrowUp" });
    expect(tasks).toHaveFocus();
    fireEvent.keyDown(tasks, { key: " " });
    expect(onSelect).toHaveBeenLastCalledWith("tasks");
  });

  it("shows the current section, lists specialist tools with shortcuts and a separator before Tasks, and selects on click", () => {
    setPlatform("MacIntel");
    const onSelect = vi.fn();

    render(<SectionSwitcher route="ontology" onSelect={onSelect} />);

    const nav = screen.getByRole("navigation", { name: "Primary" });
    const trigger = within(nav).getByRole("button", { name: "Ontology" });
    expect(trigger).toHaveAttribute("aria-haspopup", "menu");
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("menu")).toBeNull();

    fireEvent.click(trigger);
    expect(trigger).toHaveAttribute("aria-expanded", "true");

    const menu = screen.getByRole("menu", { name: "More tools" });
    const items = within(menu).getAllByRole("menuitemradio");
    expect(items.map((item) => item.textContent)).toEqual([
      "Ontology⌥⌘2",
      "Explorer⌥⌘3",
      "GraphQL⌥⌘6",
      "Tasks⌥⌘5",
    ]);
    expect(within(menu).getByRole("menuitemradio", { name: "Ontology" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
    expect(within(menu).getByRole("menuitemradio", { name: "Ontology" })).toHaveFocus();
    expect(within(menu).getByRole("menuitemradio", { name: "Tasks" })).toHaveAttribute(
      "aria-checked",
      "false",
    );

    const children = [...menu.children];
    const separatorIndex = children.findIndex((node) => node.getAttribute("role") === "separator");
    const graphqlIndex = children.findIndex((node) => node.textContent === "GraphQL⌥⌘6");
    expect(separatorIndex).toBe(3);
    expect(graphqlIndex).toBe(2);

    fireEvent.click(within(menu).getByRole("menuitemradio", { name: "Explorer" }));
    expect(onSelect).toHaveBeenCalledWith("explorer");
    expect(screen.queryByRole("menu")).toBeNull();
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(trigger).toHaveFocus();
  });

  it("shows Ctrl+Shift shortcut labels off macOS", () => {
    setPlatform("Linux x86_64");
    render(<SectionSwitcher route="notes" onSelect={vi.fn()} />);

    fireEvent.click(screen.getByRole("button", { name: "More" }));

    const items = within(screen.getByRole("menu", { name: "More tools" })).getAllByRole(
      "menuitemradio",
    );

    expect(items.map((item) => item.textContent)).toEqual([
      "OntologyCtrl+Shift+2",
      "ExplorerCtrl+Shift+3",
      "GraphQLCtrl+Shift+6",
      "TasksCtrl+Shift+5",
    ]);
  });

  it.each(["ArrowDown"])(
    "opens with %s on the button, focuses the current item, navigates with arrows, and selects with Enter",
    (openKey) => {
      const onSelect = vi.fn();

      render(<SectionSwitcher route="explorer" onSelect={onSelect} />);

      const trigger = screen.getByRole("button", { name: "Explorer" });
      trigger.focus();

      fireEvent.keyDown(trigger, { key: openKey });
      const menu = screen.getByRole("menu", { name: "More tools" });
      expect(within(menu).getByRole("menuitemradio", { name: "Explorer" })).toHaveFocus();

      fireEvent.keyDown(menu, { key: "ArrowDown" });
      expect(within(menu).getByRole("menuitemradio", { name: "GraphQL" })).toHaveFocus();

      fireEvent.keyDown(menu, { key: "ArrowUp" });
      expect(within(menu).getByRole("menuitemradio", { name: "Explorer" })).toHaveFocus();

      fireEvent.keyDown(menu, { key: "ArrowUp" });
      expect(within(menu).getByRole("menuitemradio", { name: "Ontology" })).toHaveFocus();

      fireEvent.keyDown(within(menu).getByRole("menuitemradio", { name: "Ontology" }), {
        key: "Enter",
      });
      expect(onSelect).toHaveBeenCalledWith("ontology");
      expect(screen.queryByRole("menu")).toBeNull();
      expect(trigger).toHaveFocus();
    },
  );

  it("closes on Escape returning focus to the button, and closes on outside click", () => {
    const onSelect = vi.fn();

    render(
      <div>
        <SectionSwitcher route="notes" onSelect={onSelect} />
        <button type="button">Outside</button>
      </div>,
    );

    const trigger = screen.getByRole("button", { name: "More" });
    fireEvent.click(trigger);
    const menu = screen.getByRole("menu", { name: "More tools" });

    fireEvent.keyDown(menu, { key: "Escape" });
    expect(screen.queryByRole("menu")).toBeNull();
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(trigger).toHaveFocus();

    fireEvent.click(trigger);
    expect(screen.getByRole("menu", { name: "More tools" })).toBeInTheDocument();

    fireEvent.mouseDown(screen.getByRole("button", { name: "Outside" }));
    expect(screen.queryByRole("menu")).toBeNull();
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(onSelect).not.toHaveBeenCalled();
  });

  it("closes when Tab leaves the menu", () => {
    render(<SectionSwitcher route="notes" onSelect={vi.fn()} />);

    const trigger = screen.getByRole("button", { name: "More" });
    fireEvent.click(trigger);
    fireEvent.keyDown(screen.getByRole("menu"), { key: "Tab", shiftKey: true });

    expect(screen.queryByRole("menu")).toBeNull();
    expect(trigger).toHaveAttribute("aria-expanded", "false");
  });
});
