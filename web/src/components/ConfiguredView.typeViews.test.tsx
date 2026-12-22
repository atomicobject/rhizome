import { fireEvent, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { ViewTableRow } from "../api/types";
import { jsonReply, withFakeFetch } from "../test/fakeFetch";
import { ConfiguredView } from "./ConfiguredView";
import {
  baseView,
  execution,
  firstRow,
  inLeaf,
  inSheet,
  leaf,
  openFilterMenu,
  openViewOptions,
  renderView,
  rowOf,
  rowTitle,
  secondRow,
  sheet,
} from "./ConfiguredView.testFixtures";
import { monthKey, STATUS, typeExecution } from "./ConfiguredView.typeFixtures";

const http = withFakeFetch();

beforeEach(() => {
  http.onGraphQL("PublicNodeDetail", () =>
    jsonReply({
      data: {
        node: {
          ref: {
            ref: "docs/alpha.md",
            kind: "NOTE",
            notePath: "docs/alpha.md",
            path: "docs/alpha.md",
          },
          nodeId: "note:docs/alpha.md",
          nodeKind: "NOTE",
          path: "docs/alpha.md",
          title: "Alpha",
          locator: {
            sourceLocator: "docs/alpha.md",
            status: "linkable",
            exists: true,
            requiresFix: false,
          },
          content: "# Alpha",
          localGraph: { nodes: [], edges: [], truncated: false },
        },
      },
    }),
  );
});

const embeddedAlpha: ViewTableRow = {
  ...firstRow,
  ref: { notePath: "docs/specs/alpha.md", fragment: "^alpha", kind: "EMBEDDED" },
  path: "docs/specs/alpha.md#^alpha",
};

/** A choice in the View popover's "1 line | 2 lines" control. */
function rowsChoice(name: string) {
  return within(screen.getByRole("group", { name: "Rows" })).getByRole("button", { name });
}

describe("ConfiguredView type collections", () => {
  it("summarizes the collection from statistics and toggles facet filters", () => {
    const onStateChange = vi.fn();
    const { rerender } = renderView({ execution: typeExecution(), onStateChange });

    openFilterMenu();
    const facets = screen.getByRole("group", { name: "Quick filters" });
    // Counts come from every matching row, not the two loaded rows.
    expect(within(facets).getByRole("button", { name: "Active 31" })).toBeVisible();
    expect(within(facets).getByRole("button", { name: "Draft 9" })).toBeVisible();
    expect(within(facets).queryByRole("button", { name: /Archived/ })).toBeNull();
    expect(within(facets).getByRole("button", { name: "Unchanged 30d 3" })).toBeVisible();
    // No record has issues: the facet stays away rather than calling the
    // collection clean, since the header counts validation issues separately.
    expect(within(facets).queryByRole("button", { name: /with issues/ })).toBeNull();
    expect(facets).not.toHaveTextContent(/no issues/i);

    const gap = within(facets).getByRole("button", { name: "ID empty 12/40" });
    expect(gap).toHaveAttribute("title", "Specs are cited by id.");
    expect(gap).not.toHaveClass("is-gap", "is-risk");

    const age = within(facets).getByRole("button", { name: "Unchanged 30d 3" });

    expect(age).not.toHaveClass("is-gap", "is-risk");
    expect(age).toHaveAttribute("title", "In an active stage and unchanged for 30 days");

    fireEvent.click(within(facets).getByRole("button", { name: "Active 31" }));
    expect(onStateChange).toHaveBeenLastCalledWith(
      expect.objectContaining({ filters: [{ field: STATUS, op: "in", values: ["active"] }] }),
    );

    fireEvent.click(gap);
    expect(onStateChange).toHaveBeenLastCalledWith(
      expect.objectContaining({ filters: [{ field: "frontmatter.id", op: "missing" }] }),
    );

    // Stale is the server's rule, the one stats.staleCount counts by.
    fireEvent.click(within(facets).getByRole("button", { name: "Unchanged 30d 3" }));
    expect(onStateChange).toHaveBeenLastCalledWith(
      expect.objectContaining({ filters: [{ field: "stale", op: "eq", value: "true" }] }),
    );

    // An applied facet reads as pressed, shows as a filter chip, and clicking it again removes it.
    rerender(
      <ConfiguredView
        view={baseView}
        execution={typeExecution()}
        loading={false}
        error={null}
        state={{ filters: [{ field: STATUS, op: "in", values: ["active"] }] }}
        onStateChange={onStateChange}
        onRefresh={() => {}}
        onOpenRow={() => {}}
      />,
    );
    const active = screen.getByRole("button", { name: "Active 31" });
    expect(active).toHaveAttribute("aria-pressed", "true");
    expect(
      screen.getByRole("button", { name: /Remove filter Status is any of Active/ }),
    ).toBeVisible();
    fireEvent.click(active);
    expect(onStateChange).toHaveBeenLastCalledWith(expect.objectContaining({ filters: [] }));
  });

  it("offers records with issues as a quick filter", () => {
    renderView({
      execution: typeExecution({
        stats: {
          total: 12,
          issueCount: 2,
          staleCount: 0,
          dates: {
            field: "date",
            first: "2025-05-04",
            last: new Date().toISOString().slice(0, 10),
            months: [
              { value: "2025-05", count: 7 },
              { value: monthKey(-1), count: 4 },
              { value: monthKey(0), count: 1 },
            ],
          },
        },
      }),
    });

    openFilterMenu();
    const facets = screen.getByRole("group", { name: "Quick filters" });
    expect(within(facets).getByRole("button", { name: "Records with issues 2" })).toBeVisible();
  });

  it("hides columns no matching row fills and lists them in the Columns menu", () => {
    renderView({
      execution: typeExecution({
        stats: {
          total: 2,
          issueCount: 0,
          staleCount: 0,
          fields: [{ field: "frontmatter.id", filled: 0 }],
        },
      }),
    });

    expect(screen.queryByRole("columnheader", { name: "ID" })).toBeNull();
    openViewOptions();
    const menu = screen.getByRole("group", { name: "Visible columns" });
    expect(menu).toHaveTextContent("1 hidden empty");
    expect(within(menu).getByText("hidden empty")).toBeVisible();
    fireEvent.click(within(menu).getByLabelText(/ID/));
    expect(screen.getByRole("columnheader", { name: "ID" })).toBeVisible();
  });

  it("shows the summary as a second line on request and remembers the Rows choice", () => {
    const summary = "Alpha defines the first contract.";
    const { unmount } = renderView({ execution: typeExecution(), vaultKey: "vault" });

    // The open record has the whole summary, so a row needs one line.
    expect(inLeaf().getByText(summary)).toBeVisible();
    expect(inSheet().queryByText(summary)).toBeNull();
    openViewOptions();
    fireEvent.click(rowsChoice("2 lines"));
    expect(inSheet().getByText(summary)).toBeVisible();
    unmount();

    renderView({ execution: typeExecution(), vaultKey: "vault" });
    openViewOptions();
    expect(rowsChoice("2 lines")).toHaveAttribute("aria-pressed", "true");
    expect(inSheet().getByText(summary)).toBeVisible();
  });

  it("takes row density from the view's YAML", () => {
    renderView({
      view: {
        ...baseView,
        variants: { table: { ...baseView.variants.table, density: "two-line" } },
      },
      execution: typeExecution(),
    });

    openViewOptions();
    expect(rowsChoice("2 lines")).toHaveAttribute("aria-pressed", "true");
    expect(inSheet().getByText("Alpha defines the first contract.")).toBeVisible();
  });

  it("renders Changed as a relative age with the absolute time on hover", () => {
    const now = Date.now();
    renderView({
      execution: typeExecution({}, [{ ...firstRow, updatedAt: Math.floor(now / 1000) - 4 * 3600 }]),
    });

    const changed = inSheet().getByText("4h");
    expect(changed.tagName).toBe("TIME");
    expect(changed).toHaveAttribute("title");
  });

  it("shows the selected row as a record beside the list and edits it through the edit session", () => {
    const onStageOps = vi.fn().mockResolvedValue(undefined);
    const onOpenRow = vi.fn();
    renderView({ execution: typeExecution(), onStageOps, onOpenRow });

    // The first record is open from the start, so choosing another never reflows the list.
    expect(inLeaf().getByRole("heading", { name: "Alpha Spec" })).toBeVisible();
    expect(inLeaf().getByText("Alpha defines the first contract.")).toBeVisible();

    fireEvent.click(inLeaf().getByRole("button", { name: "Edit Status" }));
    fireEvent.change(inLeaf().getByLabelText("Edit Status"), { target: { value: "archived" } });
    expect(onStageOps).toHaveBeenCalledWith([
      expect.objectContaining({ kind: "setField", path: "docs/specs/alpha.md", value: "archived" }),
    ]);

    fireEvent.click(rowTitle("Bravo Spec"));
    expect(inLeaf().getByRole("heading", { name: "Bravo Spec" })).toBeVisible();
    fireEvent.click(inLeaf().getByRole("link", { name: /^Open/ }));
    expect(onOpenRow).toHaveBeenLastCalledWith(
      expect.objectContaining({ title: "Bravo Spec" }),
      "activate",
    );
  });

  it("lists every field the record can change on Edit fields, blank ones too", () => {
    const bare = { ...firstRow, fields: { frontmatter: { id: "SPEC-0001" } } };
    renderView({ execution: typeExecution({ groups: [] }, [bare]), onStageOps: vi.fn() });

    expect(inLeaf().getByText(/Not recorded: Status/)).toBeVisible();
    expect(inLeaf().queryByRole("button", { name: "Edit Status" })).toBeNull();
    fireEvent.click(inLeaf().getByRole("button", { name: /^Edit fields/ }));
    expect(inLeaf().getByRole("button", { name: "Edit Status" })).toHaveFocus();
    fireEvent.click(inLeaf().getByRole("button", { name: /^Done/ }));
    expect(inLeaf().queryByRole("button", { name: "Edit Status" })).toBeNull();
  });

  it("lists the record's reverse relations with their lifecycle marks", async () => {
    http
      .json("GET", "/api/v1/ontology/summary", { types: [], interfaces: [] })
      .json("GET", "/api/v1/ontology/types/ProductSpec", {
        count: 2,
        type: {
          name: "ProductSpec",
          fields: [{ name: "efforts", kind: "reverse", typeName: "Effort", reverseField: "spec" }],
        },
      })
      .on("POST", "/api/v1/views/generated.type.Effort.table/execute", (request) => {
        expect(JSON.parse(request.body ?? "{}")).toMatchObject({
          filters: [{ field: "spec", op: "eq", value: "docs/specs/alpha.md#^alpha" }],
        });

        return jsonReply({
          ...execution([
            {
              ref: { notePath: "efforts/one.md", kind: "NOTE" },
              path: "efforts/one.md",
              title: "Effort one",
              fields: { status: "active" },
            },
          ]),
          // oxlint-disable-next-line anti-slop/no-shape-in-symbol-names -- TypeProfile.shape is the generated API contract field.
          profile: { shape: "workflow", lifecycleField: "status" },
          capabilities: [
            {
              key: "status",
              sortable: true,
              groupable: true,
              enumValues: [{ value: "active", label: "In flight", tone: "progress" }],
            },
          ],
          pageInfo: { total: 3, offset: 0, first: 8, returned: 1, hasMore: true },
        });
      });

    // A record inside a note has no context read of its own, so its links are read as a short view.
    const result = typeExecution({ groups: [] }, [embeddedAlpha]);
    renderView({
      execution: { ...result, profile: { ...result.profile!, reverseFields: ["efforts"] } },
    });

    expect(await inLeaf().findByRole("link", { name: "Effort one" })).toBeVisible();
    expect(leaf()).toHaveTextContent("In flight");
    expect(leaf()).toHaveTextContent("2 more not listed here");
    expect(
      http
        .requests("GET", "/api/v1/ontology/types/ProductSpec")
        .every((request) => request.query.get("notes") === "none"),
    ).toBe(true);
  });

  it("lists the records linking through an inbound neighbor field from the row's card execution", async () => {
    const onOpenRow = vi.fn();
    http
      .json("GET", "/api/v1/ontology/summary", { types: [], interfaces: [] })
      .json("GET", "/api/v1/ontology/types/ProductSpec", {
        count: 2,
        type: {
          name: "ProductSpec",
          fields: [
            {
              name: "citedBy",
              kind: "neighbor",
              typeName: "Effort",
              direction: "inbound",
              list: true,
            },
          ],
        },
      })
      .on("POST", "/api/v1/views/generated.type.ProductSpec.table/execute", (request) => {
        expect(JSON.parse(request.body ?? "{}")).toMatchObject({
          variant: "card",
          filters: [{ field: "path", op: "eq", value: "docs/specs/alpha.md#^alpha" }],
        });

        return jsonReply(
          execution([
            {
              ...embeddedAlpha,
              fields: { ...firstRow.fields, citedBy: 3 },
              relationValues: {
                citedBy: [
                  {
                    value: "[[efforts/one]]",
                    ref: { notePath: "efforts/one.md", kind: "NOTE" },
                    title: "Effort one",
                    status: { value: "active", label: "In flight", tone: "progress" },
                  },
                ],
              },
            },
          ]),
        );
      });

    const result = typeExecution({ groups: [] }, [embeddedAlpha]);
    renderView({
      execution: { ...result, profile: { ...result.profile!, reverseFields: ["citedBy"] } },
      onOpenRow,
    });

    const effort = await inLeaf().findByRole("link", { name: "Effort one" });
    expect(leaf()).toHaveTextContent("In flight");
    expect(leaf()).toHaveTextContent("2 more not listed here");
    expect(leaf()).not.toHaveTextContent("link to this one yet");

    fireEvent.click(effort);
    expect(onOpenRow).toHaveBeenLastCalledWith(
      expect.objectContaining({ ref: { notePath: "efforts/one.md", kind: "NOTE" } }),
      "activate",
    );
  });

  it("checks rows by checkbox, shift-range, and X, and stages one bulk edit for all of them", () => {
    const third: ViewTableRow = {
      ...secondRow,
      ref: { notePath: "docs/specs/charlie.md", kind: "NOTE" },
      path: "docs/specs/charlie.md",
      title: "Charlie Spec",
    };

    const onStageOps = vi.fn().mockResolvedValue(undefined);
    const result = typeExecution({ groups: [] }, [firstRow, secondRow, third]);
    renderView({ execution: result, onStageOps });

    fireEvent.click(screen.getByRole("checkbox", { name: "Select Alpha Spec" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Charlie Spec" }), {
      shiftKey: true,
    });
    const bar = screen.getByRole("toolbar", { name: "Edit selected rows" });
    expect(bar).toHaveTextContent("3 selected");

    fireEvent.keyDown(rowTitle("Bravo Spec"), { key: "x" });
    expect(rowOf("Bravo Spec")).not.toHaveClass("is-checked");
    expect(bar).toHaveTextContent("2 selected");

    fireEvent.change(within(bar).getByLabelText("Set Status"), { target: { value: "archived" } });
    expect(onStageOps).toHaveBeenCalledTimes(1);
    expect(onStageOps).toHaveBeenCalledWith([
      expect.objectContaining({
        path: "docs/specs/alpha.md",
        field: "specStatus",
        value: "archived",
      }),
      expect.objectContaining({
        path: "docs/specs/charlie.md",
        field: "specStatus",
        value: "archived",
      }),
    ]);

    fireEvent.keyDown(rowTitle("Bravo Spec"), { key: "Escape" });
    expect(screen.queryByRole("toolbar", { name: "Edit selected rows" })).toBeNull();
  });

  it("adds a link value to every selected row that lacks it", () => {
    const onStageOps = vi.fn().mockResolvedValue(undefined);

    const base = typeExecution({ groups: [] }, [
      { ...firstRow, fields: { ...firstRow.fields, areas: ["areas/search.md"] } },
      secondRow,
    ]);

    renderView({
      onStageOps,
      execution: {
        ...base,
        profile: { ...base.profile!, relationFields: ["areas"] },
        capabilities: [
          ...(base.capabilities ?? []),
          {
            key: "areas",
            label: "Areas",
            valueKind: "relation",
            sortable: false,
            groupable: true,
            edit: {
              kind: "node",
              operation: "setLinkField",
              field: "areas",
              list: true,
              candidates: [
                {
                  ref: { notePath: "areas/search.md", kind: "NOTE" },
                  value: "areas/search.md",
                  label: "Search",
                },
                {
                  ref: { notePath: "areas/views.md", kind: "NOTE" },
                  value: "areas/views.md",
                  label: "Views",
                },
              ],
            },
          },
        ],
      },
    });

    fireEvent.click(screen.getByRole("checkbox", { name: "Select all shown rows" }));
    const bar = screen.getByRole("toolbar", { name: "Edit selected rows" });
    fireEvent.change(within(bar).getByLabelText("Add Areas"), {
      target: { value: "areas/search.md" },
    });

    // Alpha already links Search, so only Bravo changes.
    expect(onStageOps).toHaveBeenCalledWith([
      expect.objectContaining({
        kind: "setLinkField",
        path: "docs/specs/bravo.md",
        values: ["areas/search.md"],
      }),
    ]);
  });

  it("loads further rows on scroll instead of paging", () => {
    const onStateChange = vi.fn();
    const result = typeExecution();
    renderView({
      execution: { ...result, pageInfo: { ...result.pageInfo, total: 400, hasMore: true } },
      state: { page: { offset: 0, first: 25 } },
      onStateChange,
    });

    expect(screen.queryByRole("button", { name: "Next page" })).toBeNull();
    const wrap = sheet();
    Object.defineProperties(wrap, {
      scrollHeight: { configurable: true, value: 2000 },
      clientHeight: { configurable: true, value: 600 },
      scrollTop: { configurable: true, value: 100, writable: true },
    });
    fireEvent.scroll(wrap);
    expect(onStateChange).not.toHaveBeenCalled();

    wrap.scrollTop = 1300;
    fireEvent.scroll(wrap);
    expect(onStateChange).toHaveBeenLastCalledWith(
      expect.objectContaining({ page: { offset: 0, first: 225 } }),
    );
  });

  it("adds sort keys on shift-click", () => {
    const onStateChange = vi.fn();
    renderView({
      execution: typeExecution(),
      state: { sort: [{ field: STATUS, direction: "asc" }] },
      onStateChange,
    });

    fireEvent.click(screen.getByRole("button", { name: "Sort Product spec ascending" }), {
      shiftKey: true,
    });
    expect(onStateChange).toHaveBeenLastCalledWith(
      expect.objectContaining({
        sort: [
          { field: STATUS, direction: "asc" },
          { field: "title", direction: "asc" },
        ],
      }),
    );
  });
});
