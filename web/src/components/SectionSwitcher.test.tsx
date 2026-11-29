import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { SectionSwitcher } from "./SectionSwitcher";

describe("SectionSwitcher", () => {
  it("shows the current section, lists all six sections with a separator before GraphQL, and selects on click", () => {
    const onSelect = vi.fn();

    render(<SectionSwitcher route="ontology" onSelect={onSelect} />);

    const nav = screen.getByRole("navigation", { name: "Primary" });
    const trigger = within(nav).getByRole("button", { name: "Ontology" });
    expect(trigger).toHaveAttribute("aria-haspopup", "menu");
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("menu")).toBeNull();

    fireEvent.click(trigger);
    expect(trigger).toHaveAttribute("aria-expanded", "true");

    const menu = screen.getByRole("menu", { name: "Sections" });
    const items = within(menu).getAllByRole("menuitemradio");
    expect(items.map((item) => item.textContent)).toEqual([
      "Notes",
      "Ontology",
      "Explorer",
      "Agent",
      "Tasks",
      "GraphQL",
    ]);
    expect(within(menu).getByRole("menuitemradio", { name: "Ontology" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
    expect(within(menu).getByRole("menuitemradio", { name: "Ontology" })).toHaveFocus();
    expect(within(menu).getByRole("menuitemradio", { name: "Notes" })).toHaveAttribute(
      "aria-checked",
      "false",
    );

    const children = [...menu.children];
    const separatorIndex = children.findIndex((node) => node.getAttribute("role") === "separator");
    const graphqlIndex = children.findIndex((node) => node.textContent === "GraphQL");
    expect(separatorIndex).toBe(5);
    expect(graphqlIndex).toBe(6);

    fireEvent.click(within(menu).getByRole("menuitemradio", { name: "Explorer" }));
    expect(onSelect).toHaveBeenCalledWith("explorer");
    expect(screen.queryByRole("menu")).toBeNull();
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(trigger).toHaveFocus();
  });

  it.each(["Enter", " ", "ArrowDown"])(
    "opens with %s on the button, focuses the current item, navigates with arrows, and selects with Enter",
    (openKey) => {
      const onSelect = vi.fn();

      render(<SectionSwitcher route="explorer" onSelect={onSelect} />);

      const trigger = screen.getByRole("button", { name: "Explorer" });
      trigger.focus();

      fireEvent.keyDown(trigger, { key: openKey });
      const menu = screen.getByRole("menu", { name: "Sections" });
      expect(within(menu).getByRole("menuitemradio", { name: "Explorer" })).toHaveFocus();

      fireEvent.keyDown(menu, { key: "ArrowDown" });
      expect(within(menu).getByRole("menuitemradio", { name: "Agent" })).toHaveFocus();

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

    const trigger = screen.getByRole("button", { name: "Notes" });
    fireEvent.click(trigger);
    const menu = screen.getByRole("menu", { name: "Sections" });

    fireEvent.keyDown(menu, { key: "Escape" });
    expect(screen.queryByRole("menu")).toBeNull();
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(trigger).toHaveFocus();

    fireEvent.click(trigger);
    expect(screen.getByRole("menu", { name: "Sections" })).toBeInTheDocument();

    fireEvent.mouseDown(screen.getByRole("button", { name: "Outside" }));
    expect(screen.queryByRole("menu")).toBeNull();
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(onSelect).not.toHaveBeenCalled();
  });

  it("shows the Tasks pending count pill on the button and count meta in the menu when needs > 0", () => {
    const onSelect = vi.fn();

    const { rerender } = render(
      <SectionSwitcher route="notes" onSelect={onSelect} tasksNeeds={3} />,
    );

    const trigger = screen.getByRole("button", { name: "Notes, Tasks, 3 need you" });
    expect(trigger).toHaveTextContent("Notes3");

    fireEvent.click(trigger);
    const tasksItem = screen.getByRole("menuitemradio", { name: "Tasks, 3 need you" });
    expect(tasksItem).toHaveTextContent("Tasks3");
    expect(tasksItem).toHaveAttribute("aria-checked", "false");

    rerender(<SectionSwitcher route="tasks" onSelect={onSelect} tasksNeeds={3} />);
    expect(screen.getByRole("button", { name: "Tasks, 3 need you" })).toHaveTextContent("Tasks3");

    rerender(<SectionSwitcher route="tasks" onSelect={onSelect} tasksNeeds={0} />);
    expect(screen.getByRole("button", { name: "Tasks" })).toHaveTextContent(/^Tasks$/);
  });
});
