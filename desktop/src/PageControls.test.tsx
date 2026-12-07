import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { PageSections, PageTools } from "./PageControls";
import type { PageState, PopupItem } from "./api";

const state = {
  section: "tasks",
  search: "",
  tasks: { needs: 3 },
  issues: 0,
} as PageState;

afterEach(() => {
  delete window.__RHIZOME_PLATFORM__;
});

it("shows the current section and opens a native menu with all six sections", async () => {
  const command = vi.fn();
  let finishMenu: (() => void) | undefined;
  const menu = vi.fn(
    () =>
      new Promise<void>((resolve) => {
        finishMenu = resolve;
      }),
  );

  render(<PageSections state={state} onCommand={command} onMenu={menu} />);

  const button = screen.getByRole("button", { name: "Tasks, 3 need you" });
  expect(button).toHaveTextContent("Tasks3");
  expect(button).toHaveAttribute("aria-haspopup", "menu");
  expect(button).toHaveAttribute("aria-expanded", "false");

  fireEvent.click(button);
  expect(button).toHaveAttribute("aria-expanded", "true");
  expect(menu).toHaveBeenCalledTimes(1);

  const [items, anchor] = menu.mock.calls[0] as unknown as [PopupItem[], HTMLElement];
  expect(anchor).toBe(button);
  expect(
    items.map(({ label, accelerator, checked, separator }) =>
      separator ? { separator: true } : { label, accelerator, checked },
    ),
  ).toEqual([
    { label: "Notes", accelerator: "Alt+Cmd+1", checked: false },
    { label: "Ontology", accelerator: "Alt+Cmd+2", checked: false },
    { label: "Explorer", accelerator: "Alt+Cmd+3", checked: false },
    { label: "Agent", accelerator: "Alt+Cmd+4", checked: false },
    { label: "Tasks (3)", accelerator: "Alt+Cmd+5", checked: true },
    { separator: true },
    { label: "GraphQL", accelerator: "Alt+Cmd+6", checked: false },
  ]);

  items.find((item) => item.label === "GraphQL")?.run?.();
  expect(command).toHaveBeenCalledWith({ command: "section", section: "graphql" });

  await act(async () => finishMenu?.());
  expect(button).toHaveAttribute("aria-expanded", "false");
});

it("uses Ctrl+Alt accelerators in the section popup on Linux", () => {
  window.__RHIZOME_PLATFORM__ = "linux";
  const command = vi.fn();
  const menu = vi.fn();

  render(<PageSections state={state} onCommand={command} onMenu={menu} />);
  fireEvent.click(screen.getByRole("button", { name: "Tasks, 3 need you" }));

  const [items] = menu.mock.calls[0] as unknown as [PopupItem[], HTMLElement];
  expect(items.filter((item) => !item.separator).map((item) => item.accelerator)).toEqual([
    "Ctrl+Alt+1",
    "Ctrl+Alt+2",
    "Ctrl+Alt+3",
    "Ctrl+Alt+4",
    "Ctrl+Alt+5",
    "Ctrl+Alt+6",
  ]);
});

it("uses Ctrl+Shift accelerators in the section popup on Windows", () => {
  window.__RHIZOME_PLATFORM__ = "windows";
  const command = vi.fn();
  const menu = vi.fn();

  render(<PageSections state={state} onCommand={command} onMenu={menu} />);
  fireEvent.click(screen.getByRole("button", { name: "Tasks, 3 need you" }));

  const [items] = menu.mock.calls[0] as unknown as [PopupItem[], HTMLElement];
  expect(items.filter((item) => !item.separator).map((item) => item.accelerator)).toEqual([
    "Ctrl+Shift+1",
    "Ctrl+Shift+2",
    "Ctrl+Shift+3",
    "Ctrl+Shift+4",
    "Ctrl+Shift+5",
    "Ctrl+Shift+6",
  ]);
});

it("shows the Tasks count pill on other sections and omits it when needs is 0", () => {
  const command = vi.fn();
  const menu = vi.fn();
  const { rerender } = render(
    <PageSections
      state={{ ...state, section: "ontology", tasks: { needs: 2 } }}
      onCommand={command}
      onMenu={menu}
    />,
  );

  const withNeeds = screen.getByRole("button", { name: "Ontology, Tasks, 2 need you" });
  expect(withNeeds).toHaveTextContent("Ontology2");
  fireEvent.click(withNeeds);
  const [itemsWithNeeds] = menu.mock.calls[0] as unknown as [PopupItem[], HTMLElement];
  expect(itemsWithNeeds.find((item) => item.label === "Ontology")?.checked).toBe(true);
  expect(itemsWithNeeds.find((item) => item.label === "Tasks (2)")?.checked).toBe(false);

  rerender(
    <PageSections
      state={{ ...state, section: "ontology", tasks: { needs: 0 } }}
      onCommand={command}
      onMenu={menu}
    />,
  );

  const withoutNeeds = screen.getByRole("button", { name: "Ontology" });
  expect(withoutNeeds).toHaveTextContent(/^Ontology$/);
  fireEvent.click(withoutNeeds);
  const [itemsWithoutNeeds] = menu.mock.calls[1] as unknown as [PopupItem[], HTMLElement];
  expect(itemsWithoutNeeds.find((item) => item.label === "Tasks")?.checked).toBe(false);
});

it("retains an accessible search input and Linux shortcut when compact", () => {
  window.__RHIZOME_PLATFORM__ = "linux";
  const command = vi.fn();
  const ref = { current: null };
  render(<PageTools state={state} searchRef={ref} onCommand={command} />);
  const input = screen.getByRole("searchbox", { name: "Search this project" });
  expect(ref.current).toBe(input);
  expect(screen.getByText("Ctrl+K")).toBeInTheDocument();
  fireEvent.change(input, { target: { value: "find this" } });
  fireEvent.submit(screen.getByRole("search"));
  expect(command).toHaveBeenCalledWith({ command: "search", query: "find this" });
});

it("shows the toolbar activity badge with hover details and sends the activity command on click", () => {
  const command = vi.fn();
  const ref = { current: null };
  render(
    <PageTools
      state={{
        ...state,
        activity: {
          count: 2,
          items: [
            { id: "index", title: "Indexing", detail: "Updating index…" },
            {
              id: "starter:ao-kb",
              title: "AO Knowledge Base",
              detail: "Publishing the Knowledge Base index",
            },
          ],
        },
      }}
      searchRef={ref}
      onCommand={command}
    />,
  );

  const badge = screen.getByRole("button", { name: "2 background processes running" });
  expect(badge).toHaveTextContent("2 active");
  expect(badge).toHaveAttribute(
    "title",
    "Background activity:\n• Indexing · Updating index…\n• AO Knowledge Base · Publishing the Knowledge Base index",
  );
  fireEvent.click(badge);
  expect(command).toHaveBeenCalledWith({ command: "activity" });
});

it("draws Full window and Select for chat beside search only when the page reports them", () => {
  const command = vi.fn();
  const ref = { current: null };
  const { rerender } = render(<PageTools state={state} searchRef={ref} onCommand={command} />);
  expect(screen.queryByRole("button", { name: "Full window" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Select for chat" })).toBeNull();

  rerender(
    <PageTools
      state={{ ...state, fullWindow: false, pick: { on: false, disabled: false } }}
      searchRef={ref}
      onCommand={command}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Full window" }));
  fireEvent.click(screen.getByRole("button", { name: "Select for chat" }));
  expect(command.mock.calls).toEqual([[{ command: "full-window" }], [{ command: "pick" }]]);

  rerender(
    <PageTools
      state={{ ...state, fullWindow: true, pick: { on: true, disabled: true } }}
      searchRef={ref}
      onCommand={command}
    />,
  );
  expect(screen.getByRole("button", { name: "Exit full window" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  expect(screen.getByRole("button", { name: "Select for chat" })).toBeDisabled();
});
