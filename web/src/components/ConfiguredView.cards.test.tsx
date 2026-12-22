import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import type { OntologyEditSessionResponse, TypeProfile } from "../api/types";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { ConfiguredViewCard } from "./ConfiguredViewCard";
import { ConfiguredViewCards } from "./ConfiguredViewCards";
import {
  actionItemRow,
  boardExecution,
  configuredCardLayout,
  rendererProps,
} from "./ConfiguredView.testFixtures";

/** What a layout gives every card. */
const cardProps = { id: "card", topped: true, footed: false, typeColor: () => "" };

const band = (name: RegExp) => screen.getByRole("button", { name });

const sheet = (container: HTMLElement) => container.querySelector<HTMLElement>(".rz-sheet")!;

const leaf = (container: HTMLElement) => container.querySelector(".collection-leaf");

const cards = (container: HTMLElement) =>
  [...container.querySelectorAll(".rz-card .rz-row-title")].map((title) => title.textContent);

describe("ConfiguredViewCards", () => {
  it("counts each group in its band and hides a collapsed group", () => {
    const result = boardExecution();
    result.card = configuredCardLayout;
    result.groups = [
      {
        field: "frontmatter.spec-status",
        key: "active",
        label: "Active",
        value: "active",
        count: 1,
        totalCount: 4,
        tone: "progress",
        depth: 0,
        rowStart: 0,
        rowEnd: 1,
      },
      {
        field: "frontmatter.spec-status",
        key: "draft",
        label: "Draft",
        value: "draft",
        count: 1,
        tone: "neutral",
        depth: 0,
        rowStart: 1,
        rowEnd: 2,
        collapsedByDefault: true,
      },
    ];

    const { container } = render(<ConfiguredViewCards {...rendererProps({ execution: result })} />);

    expect(band(/Active\s*4/)).toHaveAttribute("aria-expanded", "true");
    expect(band(/Draft\s*1/)).toHaveAttribute("aria-expanded", "false");
    // The band names the status, so its cards leave it out.
    expect(cards(container)).toEqual(["Alpha Spec"]);
    expect(container.querySelector(".rz-card")).not.toHaveTextContent("Active");
  });

  it("keeps a nested group's heading in view until its parent closes", () => {
    const result = boardExecution();

    const child = {
      field: "frontmatter.spec-status",
      key: "nested",
      label: "Nested",
      value: "draft",
      count: 1,
      depth: 1,
      rowStart: 0,
      rowEnd: 1,
      collapsedByDefault: true,
    };

    result.groups = [
      {
        ...child,
        key: "parent",
        label: "Parent",
        value: "active",
        depth: 0,
        collapsedByDefault: false,
        children: [child],
      },
    ];

    const { container } = render(<ConfiguredViewCards {...rendererProps({ execution: result })} />);

    expect(band(/Nested/)).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(band(/Nested/));
    expect(cards(container)).toEqual(["Alpha Spec"]);
    fireEvent.click(band(/Parent/));
    expect(screen.queryByRole("button", { name: /Nested/ })).toBeNull();
    expect(cards(container)).toEqual([]);
    // The nested group is still open when its parent opens again.
    fireEvent.click(band(/Parent/));
    expect(cards(container)).toEqual(["Alpha Spec"]);
  });

  it("opens a card's record beside the cards, and the full record on Enter or a double-click", () => {
    const onOpenRow = vi.fn();
    const { container } = render(<ConfiguredViewCards {...rendererProps({ onOpenRow })} />);
    const bravo = () => within(sheet(container)).getByRole("link", { name: "Bravo Spec" });

    // The first record is open from the start.
    expect(leaf(container)).toHaveTextContent("Alpha Spec");
    fireEvent.click(bravo());
    expect(leaf(container)).toHaveTextContent("Bravo Spec");
    expect(onOpenRow).not.toHaveBeenCalled();

    fireEvent.keyDown(bravo(), { key: "Enter" });
    expect(onOpenRow).toHaveBeenLastCalledWith(
      expect.objectContaining({ title: "Bravo Spec" }),
      "activate",
    );
    fireEvent.doubleClick(bravo());
    expect(onOpenRow).toHaveBeenCalledTimes(2);
  });

  it("lets a card be dragged only while the view is in an order set by hand", () => {
    const { container } = render(<ConfiguredViewCards {...rendererProps()} />);

    expect(container.querySelector(".rz-card[draggable]")).toBeNull();
  });

  it("opens a read-only relation without opening the card", () => {
    const onOpenRow = vi.fn();

    const row = {
      ...actionItemRow,
      relationValues: {
        assignedTo: [
          {
            value: "[[people/alice.md|Aliased Alice]]",
            ref: { notePath: "people/alice.md", kind: "NOTE" as const },
            title: "Alice Example",
          },
        ],
      },
    };

    render(
      <ConfiguredViewCard
        row={row}
        layout={{ title: { field: "title" }, fields: [{ field: "assignedTo" }] }}
        mode="board"
        capabilities={[
          {
            key: "assignedTo",
            label: "Assigned To",
            valueKind: "relation",
            importance: "NORMAL",
            sortable: true,
            groupable: true,
          },
        ]}
        viewID="action-items.default"
        onOpenRow={onOpenRow}
        {...cardProps}
      />,
    );

    const relation = screen.getByRole("link", { name: "Alice Example" });

    fireEvent.click(relation);
    expect(onOpenRow).toHaveBeenCalledTimes(1);
    expect(onOpenRow).toHaveBeenCalledWith(
      expect.objectContaining({
        path: "people/alice.md",
        ref: expect.objectContaining({ notePath: "people/alice.md" }),
      }),
      "activate",
    );
  });

  it("keeps an authored layout's due date and people on a compact card", () => {
    const field = { importance: "NORMAL", sortable: true, groupable: true } as const;

    const profile: TypeProfile = {
      // oxlint-disable-next-line anti-slop/no-shape-in-symbol-names -- the API's own field name.
      shape: "workflow",
      peopleFields: ["assignedTo"],
    };

    const { container } = render(
      <ConfiguredViewCard
        {...cardProps}
        footed
        compact
        row={{ ...actionItemRow, fields: { ...actionItemRow.fields, due: ["2020-05-31"] } }}
        layout={{
          title: { field: "title" },
          fields: [{ field: "assignedTo" }, { field: "due" }, { field: "notePath" }],
        }}
        profile={profile}
        viewID="action-items.open"
        mode="board"
        capabilities={[
          { ...field, key: "assignedTo", label: "Assigned To", valueKind: "relation" },
          { ...field, key: "due", label: "Due", valueKind: "date" },
        ]}
        onOpenRow={vi.fn()}
      />,
    );

    const foot = container.querySelector<HTMLElement>(".configured-card__foot")!;
    expect(within(foot).getByTitle("Overdue")).toHaveTextContent("May 31, 2020");
    expect(within(foot).getByTitle(/alice/i)).toBeVisible();
    // The fields' own lines stay off a compact card.
    expect(container.querySelector(".configured-card__fields")).toBeNull();
  });

  it("renders relation and enum card slots with their structured presentation", () => {
    const row = {
      ...actionItemRow,
      fields: {
        ...actionItemRow.fields,
        assignedTo: "[[people/alice.md|Doe, Jane]]",
        statuses: ["active", "blocked"],
      },
      relationValues: {
        assignedTo: [
          {
            value: "[[people/alice.md|Doe, Jane]]",
            ref: { notePath: "people/alice.md", kind: "NOTE" as const },
            title: "Jane Doe",
          },
        ],
      },
    };

    const { container } = render(
      <ConfiguredViewCard
        row={row}
        layout={{
          title: { field: "title" },
          eyebrow: { field: "assignedTo" },
          preview: { field: "statuses" },
          fields: [],
        }}
        mode="board"
        capabilities={[
          {
            key: "assignedTo",
            label: "Assigned To",
            valueKind: "relation",
            sortable: true,
            groupable: true,
          },
          {
            key: "statuses",
            label: "Statuses",
            valueKind: "enum",
            sortable: true,
            groupable: true,
            enumValues: [
              { value: "active", label: "In progress", tone: "progress" },
              { value: "blocked", label: "Needs help", tone: "risk" },
            ],
          },
        ]}
        viewID="action-items.default"
        onOpenRow={() => {}}
        {...cardProps}
      />,
    );

    expect(screen.getByRole("link", { name: "Jane Doe" })).toBeVisible();
    expect(container.querySelector("article")).not.toHaveTextContent("[[");
    expect(screen.getByText("In progress").closest(".status-mark")).toHaveClass(
      "status-mark--progress",
    );
    expect(screen.getByText("Needs help").closest(".status-mark")).toHaveClass("status-mark--risk");
  });

  it("leaves an ID out of the title where the card's first line is that ID", () => {
    const row = {
      ...actionItemRow,
      title: "US7 - Group by readiness",
      fields: { ...actionItemRow.fields, title: "US7 - Group by readiness", id: "SPEC-0014-US7" },
    };

    const id = {
      key: "id",
      label: "ID",
      valueKind: "string",
      semanticRole: "identifier",
      sortable: true,
      groupable: false,
    };

    const card = (eyebrow: string) => (
      <ConfiguredViewCard
        row={row}
        layout={{ title: { field: "title" }, eyebrow: { field: eyebrow }, fields: [] }}
        mode="board"
        capabilities={[id]}
        viewID="stories"
        onOpenRow={() => {}}
        {...cardProps}
      />
    );

    const { rerender } = render(card("id"));

    expect(screen.getByRole("link", { name: "Group by readiness" })).toBeVisible();
    rerender(card("status"));
    expect(screen.getByRole("link", { name: "US7 - Group by readiness" })).toBeVisible();
  });

  it("marks a card whose row has staged changes", () => {
    const editSession: OntologyEditSessionResponse = {
      sessionId: "session",
      status: "dirty",
      hasUncommittedChanges: true,
      createdAt: "2026-09-19T00:00:00Z",
      updatedAt: "2026-09-19T00:00:00Z",
      ops: [{ kind: "setField", path: "docs/specs/alpha.md", field: "specStatus" }],
    };

    render(<ConfiguredViewCards {...rendererProps({ editSession })} />);

    const mark = screen.getByRole("img", { name: "Staged changes" });
    expect(mark).toBeVisible();
    expect(mark.closest("article")).toHaveClass("is-staged");
  });

  it("falls back to title-only cards without a card layout", () => {
    const result = boardExecution();
    result.card = undefined;
    result.groups = [];
    const { container } = render(<ConfiguredViewCards {...rendererProps({ execution: result })} />);

    expect(cards(container)).toEqual(["Alpha Spec", "Bravo Spec"]);
    expect(container.querySelector(".configured-card__fields")).not.toBeInTheDocument();
  });

  it("keeps a line on every card only for facts its cards can show", () => {
    const row = { ...actionItemRow, noteTitle: "Planning for May" };
    const base = boardExecution();

    const result = (filled: number, group?: string) => ({
      ...base,
      card: undefined,
      rows: [row],
      groups: [],
      // oxlint-disable-next-line anti-slop/no-shape-in-symbol-names -- the API's own field name.
      profile: { shape: "workflow" as const, lifecycleField: "status" },
      stats: { ...base.stats!, total: 59, fields: [{ field: "status", filled }] },
      // SAFETY: see execution(); the cards read only the group.
      state: { group: group ? { field: group } : undefined } as typeof base.state,
    });

    const lines = (execution: ReturnType<typeof result>) => {
      const { container, unmount } = render(
        <ConfiguredViewCards {...rendererProps({ execution })} />,
      );

      const found = ["top", "foot"].filter((part) =>
        container.querySelector(`.configured-card__${part}`),
      );

      const text = container.querySelector(".rz-card")!.textContent;
      unmount();

      return { found, text };
    };

    // Three of 59 have a status, so the open record says it.
    expect(lines(result(3)).found).toEqual(["foot"]);
    expect(lines(result(3)).text).toContain("Planning for May");
    expect(lines(result(30)).found).toEqual(["top", "foot"]);
    // The band names the note, so nothing is left for the foot.
    expect(lines(result(3, "notePath")).found).toEqual([]);
  });
});
