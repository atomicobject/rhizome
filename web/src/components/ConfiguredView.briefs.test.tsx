import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import type { OntologyEditSessionResponse, ViewExecuteResponse } from "../api/types";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { ConfiguredViewCards } from "./ConfiguredViewCards";
import { ConfiguredViewTable } from "./ConfiguredViewTable";
import { idea, ideaBoard } from "./ConfiguredView.profileFixtures";
import { inSheet, rendererProps } from "./ConfiguredView.testFixtures";

function ideaBriefs(): ViewExecuteResponse {
  const alpha = idea("Alpha", "captured", { opportunities: ["Agents"], priority: "high" });
  const bravo = idea("Bravo", "pursuing", { opportunities: ["Agents", "Products"] });
  const opportunity = ideaBoard([bravo, alpha]);

  // Bravo's reverse field arrives as titled targets; Alpha's only as a count.
  bravo.fields = { ...bravo.fields, ideas: 6 };
  bravo.relationValues = {
    ...bravo.relationValues,
    ideas: ["One", "Two", "Three", "Four", "Five", "Six"].map((title) => ({
      value: `[[ideas/${title}.md|${title}]]`,
      ref: { notePath: `ideas/${title}.md`, kind: "NOTE" as const },
      title,
    })),
  };

  return {
    ...opportunity,
    variant: "card",
    board: undefined,
    groups: [
      {
        field: "status",
        key: "status=pursuing",
        label: "Pursuing",
        value: "pursuing",
        tone: "progress",
        count: 1,
        depth: 0,
        rowStart: 0,
        rowEnd: 1,
      },
      {
        field: "status",
        key: "status=captured",
        label: "Captured",
        value: "captured",
        tone: "neutral",
        count: 1,
        depth: 0,
        rowStart: 1,
        rowEnd: 2,
      },
    ],
  };
}

function brief(title: string) {
  const card = screen
    .getAllByRole("link", { name: new RegExp(`^${title}\\s*(Staged changes)?$`) })
    .map((link) => link.closest<HTMLElement>(".rz-card"))
    .find(Boolean);

  if (!card) throw new Error(`No brief for ${title}`);

  return card;
}

const leaf = (container: HTMLElement) => {
  const open = container.querySelector<HTMLElement>(".collection-leaf");

  if (!open) throw new Error("No record is open");

  return open;
};

describe("ConfiguredViewCards with a type profile", () => {
  it.each([
    { layout: "cards", Layout: ConfiguredViewCards },
    { layout: "rows", Layout: ConfiguredViewTable },
  ])("shows $layout a whole title where a note's own was cut from its summary", ({ Layout }) => {
    const cut = idea("The board keeps a column for every status and", "captured");

    cut.fields = { ...cut.fields, summary: `${cut.title} a strip for an empty one. Drag to move.` };
    render(<Layout {...rendererProps({ execution: { ...ideaBoard([cut]), board: undefined } })} />);

    const whole = "The board keeps a column for every status and a strip for an empty one";
    expect(inSheet().getByRole("link", { name: whole })).toBeVisible();
  });

  it("groups cards under bands in the generated order", () => {
    const { container } = render(
      <ConfiguredViewCards {...rendererProps({ execution: ideaBriefs() })} />,
    );

    const order = [...container.querySelectorAll(".rz-band-title, .rz-card .rz-row-title")];
    expect(order.map((item) => item.textContent)).toEqual([
      "Pursuing",
      "Bravo",
      "Captured",
      "Alpha",
    ]);
  });

  it("shows tags, people, Changed, summary, key text, and the first link on a card", () => {
    render(<ConfiguredViewCards {...rendererProps({ execution: ideaBriefs() })} />);
    const bravo = brief("Bravo");

    // Every card is an idea, so none says so. Its band names the status.
    expect(within(bravo).queryByText("IP idea")).toBeNull();
    expect(within(bravo).queryByText("Pursuing")).toBeNull();
    expect(within(bravo).getByText("Low")).toBeVisible();
    expect(within(bravo).getByTitle("Drew Colthorp")).toHaveTextContent("DC");
    expect(within(bravo).getByText("3d")).toBeVisible();
    expect(within(bravo).getByText("Bravo summary")).toBeVisible();
    expect(within(bravo).getByTitle("Bravo next step")).toHaveTextContent(
      "Next step Bravo next step",
    );
    expect(within(bravo).getByRole("link", { name: "Agents" })).toBeVisible();
    expect(within(bravo).getByTitle("Opportunities: Agents, Products")).toHaveTextContent("+1");
    expect(bravo).toHaveTextContent("6 ideas");
    expect(brief("Alpha")).toHaveTextContent("3 ideas");
  });

  it("names the type only on a card that differs from the rest", () => {
    const result = ideaBriefs();
    const rows = [...result.rows, idea("Charlie", "captured")];
    rows[1] = { ...rows[1]!, resolvedType: "ProductSpec" };

    render(
      <ConfiguredViewCards {...rendererProps({ execution: { ...result, rows, groups: [] } })} />,
    );

    expect(within(brief("Alpha")).getByTitle("Product spec")).toBeVisible();
    expect(within(brief("Bravo")).queryByTitle("IP idea")).toBeNull();
  });

  it("lists every linked record in the open one, with their statuses", () => {
    const result = ideaBriefs();
    const bravo = result.rows[0]!;

    bravo.relationValues = {
      ...bravo.relationValues,
      opportunities: bravo.relationValues!.opportunities!.map((value) => ({
        ...value,
        // Active records may sit on a done-stage schema tone; the word still wins.
        status: { value: "active", label: "Active", tone: "success", stage: "active" as const },
      })),
    };

    const { container } = render(<ConfiguredViewCards {...rendererProps({ execution: result })} />);

    const open = leaf(container);
    expect(within(open).getByRole("heading", { name: "Bravo" })).toBeVisible();
    expect(within(open).getByText("Bravo summary")).toBeVisible();
    expect(within(open).getByRole("link", { name: "Agents" })).toBeVisible();
    expect(within(open).getByRole("link", { name: "Products" })).toBeVisible();
    expect(open.querySelectorAll(".status-mark--progress").length).toBeGreaterThan(1);
    expect(open.querySelector(".status-mark--success")).toBeNull();
  });

  it("stages a tag change through the edit session like a table cell edit", async () => {
    const onStageOps = vi.fn(async () => {});
    render(<ConfiguredViewCards {...rendererProps({ execution: ideaBriefs(), onStageOps })} />);
    const bravo = brief("Bravo");

    // The band already names the status. The open record edits it.
    expect(within(bravo).queryByRole("button", { name: "Edit Status" })).toBeNull();
    fireEvent.click(within(bravo).getByRole("button", { name: "Edit Priority" }));
    fireEvent.click(within(bravo).getByRole("menuitemradio", { name: "High" }));

    await waitFor(() => expect(onStageOps).toHaveBeenCalledTimes(1));
    expect(onStageOps).toHaveBeenCalledWith([
      expect.objectContaining({
        kind: "setField",
        path: "ideas/Bravo.md",
        field: "priority",
        value: "high",
        fieldValue: { kind: "scalar", scalar: "high" },
      }),
    ]);
    expect(within(bravo).queryByRole("menu")).toBeNull();
  });

  it("moves through a tag menu with arrow keys and closes it with Escape", () => {
    render(
      <ConfiguredViewCards
        {...rendererProps({ execution: ideaBriefs(), onStageOps: async () => {} })}
      />,
    );
    const bravo = brief("Bravo");
    const trigger = within(bravo).getByRole("button", { name: "Edit Priority" });

    fireEvent.click(trigger);
    const menu = within(bravo).getByRole("menu");
    // The menu opens on the current value.
    expect(within(menu).getByRole("menuitemradio", { name: "Low" })).toHaveFocus();

    fireEvent.keyDown(menu, { key: "ArrowDown" });
    expect(within(menu).getByRole("menuitemradio", { name: "High" })).toHaveFocus();
    fireEvent.keyDown(menu, { key: "ArrowUp" });
    expect(within(menu).getByRole("menuitemradio", { name: "Low" })).toHaveFocus();

    fireEvent.keyDown(menu, { key: "Escape" });
    expect(within(bravo).queryByRole("menu")).toBeNull();
    expect(trigger).toHaveFocus();
  });

  it("marks a staged tag and keeps read-only tags as plain marks", () => {
    const result = ideaBriefs();

    const editSession: OntologyEditSessionResponse = {
      sessionId: "edit",
      status: "dirty",
      hasUncommittedChanges: true,
      createdAt: "2026-10-03T00:00:00Z",
      updatedAt: "2026-10-03T00:00:00Z",
      ops: [{ kind: "setField", path: "ideas/Bravo.md", field: "priority", value: "high" }],
    };

    const { rerender } = render(
      <ConfiguredViewCards
        {...rendererProps({ execution: result, editSession, onStageOps: async () => {} })}
      />,
    );

    expect(within(brief("Bravo")).getByRole("button", { name: "Edit Priority" })).toHaveClass(
      "is-dirty",
    );

    rerender(<ConfiguredViewCards {...rendererProps({ execution: result })} />);
    expect(within(brief("Bravo")).queryByRole("button", { name: "Edit Priority" })).toBeNull();
    expect(within(brief("Bravo")).getByText("Low")).toBeVisible();
  });
});
