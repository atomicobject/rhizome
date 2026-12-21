import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type {
  OntologyEditSessionResponse,
  OntologyNoteListItem,
  OntologySummaryResponse,
  OntologyTypeResponse,
  ViewCatalogEntry,
} from "../api/types";
import { jsonReply, withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { NotesLeftRail, type NotesLeftRailProps } from "./NotesLeftRail";

const http = withFakeFetch();

const planNote = note("plans/demo-plan.md", "Demo plan", "Plan", 10);

const specNote = note("specs/demo-spec.md", "Demo spec", "Spec", 20);

const summary: OntologySummaryResponse = {
  schemaPresent: true,
  totalNotes: 2,
  typedNotes: 2,
  untypedNotes: 0,
  ambiguousNotes: 0,
  issueNotes: 2,
  types: [
    { name: "Plan", label: "Plan", count: 1, issueCount: 0, role: "note" },
    { name: "Spec", label: "Spec", count: 1, issueCount: 1, role: "note" },
  ],
  interfaces: [
    {
      name: "Document",
      label: "Document",
      count: 2,
      issueCount: 1,
      implementors: ["Plan", "Spec"],
    },
  ],
};

const presentationSummary: OntologySummaryResponse = {
  ...summary,
  types: [
    {
      name: "EffortNote",
      label: "Effort note",
      pluralLabel: "Effort notes",
      displayParent: "Effort",
      count: 3,
      role: "note",
    },
    {
      name: "EffortWorkspace",
      label: "Effort workspace",
      pluralLabel: "Effort workspaces",
      displayParent: "Effort",
      count: 2,
      role: "note",
    },
    {
      name: "Material",
      label: "Material",
      pluralLabel: "Materials",
      displayParent: "EffortWorkspace",
      count: 1,
      role: "note",
    },
    {
      name: "Alpha",
      label: "Alpha item",
      pluralLabel: "Alpha items",
      displayGroup: "Knowledge",
      count: 1,
      role: "note",
    },
    {
      name: "Zeta",
      label: "Zeta item",
      pluralLabel: "Zeta items",
      displayGroup: "Knowledge",
      count: 1,
      role: "note",
    },
    { name: "Loose", label: "Loose item", pluralLabel: "Loose items", count: 1, role: "note" },
  ],
  interfaces: [
    {
      name: "Effort",
      label: "Effort",
      pluralLabel: "Efforts",
      displayGroup: "Delivery",
      count: 2,
      issueCount: 0,
      implementors: ["EffortNote", "EffortWorkspace"],
    },
  ],
};

function note(
  path: string,
  title: string,
  resolvedType: string,
  updatedAt: number,
): OntologyNoteListItem {
  return {
    ref: { notePath: path, kind: "NOTE" },
    path,
    title,
    resolvedType,
    hasIssues: resolvedType === "Spec",
    updatedAt,
  };
}

function typeDetail(typeName: string, notes: OntologyNoteListItem[]): OntologyTypeResponse {
  return {
    count: notes.length,
    issueCount: notes.filter((item) => item.hasIssues).length,
    type: { name: typeName, label: typeName, fields: [] },
    notes,
  };
}

const allNotes = typeDetail("All", [planNote, specNote]);

const coverageView: ViewCatalogEntry = {
  id: "coverage",
  name: "Coverage",
  source: { kind: "query_recipe", queryRecipe: "coverage" },
  mount: { kind: "standalone", group: "Views", order: 1 },
  defaults: {},
  variants: { table: { columns: [{ field: "title", label: "Title" }] } },
  definition: {
    apiVersion: "rhizome.view.v1",
    id: "coverage",
    name: "Coverage",
    source: { kind: "query_recipe", queryRecipe: "coverage" },
    mount: { kind: "standalone", group: "Views", order: 1 },
    variants: { table: { columns: [{ field: "title", label: "Title" }] } },
  },
};

const planView: ViewCatalogEntry = {
  id: "plans.default",
  name: "Plan table",
  source: { kind: "ontology_type", type: "Plan" },
  mount: { kind: "type", type: "Plan", default: true },
  defaults: {},
  variants: { table: { columns: [{ field: "title", label: "Title" }] } },
  definition: {
    apiVersion: "rhizome.view.v1",
    id: "plans.default",
    name: "Plan table",
    source: { kind: "ontology_type", type: "Plan" },
    mount: { kind: "type", type: "Plan", default: true },
    variants: { table: { columns: [{ field: "title", label: "Title" }] } },
  },
};

function editSession(): OntologyEditSessionResponse {
  return {
    sessionId: "edit-1",
    status: "dirty",
    ops: [],
    hasUncommittedChanges: true,
    touchedPaths: [specNote.path],
    createdAt: "2026-09-06T00:00:00Z",
    updatedAt: "2026-09-06T00:00:01Z",
  };
}

function props(overrides: Partial<NotesLeftRailProps> = {}): NotesLeftRailProps {
  return {
    summary,
    selectedType: "__all__",
    activeCollection: overrides.selectedType ?? "__all__",
    activeViewID: null,
    editSession: null,
    touchedPaths: new Set(),
    onSelectCollection: vi.fn(),
    onOpenConfiguredView: vi.fn(),
    ...overrides,
  };
}

function registerRailData(
  typeName: string,
  detail: OntologyTypeResponse,
  views: ViewCatalogEntry[] = [],
) {
  http
    .json("GET", `/api/v1/ontology/types/${typeName}`, detail)
    .json("POST", `/api/v1/ontology/types/${typeName}`, detail)
    .json("GET", "/api/v1/views", { views })
    .json("GET", "/api/v2/validate", {
      status: "ok",
      generation: 1,
      result: {
        ok: false,
        issueCount: 2,
        errorCount: 0,
        durationMs: 1,
        selectedChecks: [],
        checks: [],
      },
    });
}

// Groups start closed, so a test that reads one opens it by hand first: by its caret when the
// group has types, by its name when it holds only views.
const openGroup = async (name: string) =>
  fireEvent.click(await screen.findByRole("button", { name }));

describe("NotesLeftRail", () => {
  beforeEach(() => {
    window.localStorage.clear();
    registerRailData("__all__", allNotes, [coverageView, planView]);
    http.json("GET", "/api/v1/graphs/folders", {
      files: [],
      links: [],
      nestedTypes: [],
      truncated: false,
    });
  });

  it("lists no notes and never loads a type's note list", async () => {
    render(<NotesLeftRail {...props({ selectedType: "Plan", activeCollection: "Plan" })} />);
    expect(await screen.findByRole("region", { name: "Collections" })).toBeVisible();
    expect(screen.queryByRole("region", { name: "Note list" })).not.toBeInTheDocument();
    expect(screen.queryByRole("searchbox")).not.toBeInTheDocument();
    await waitFor(() => expect(http.count("GET", "/api/v1/views")).toBe(1));
    expect(http.requests().some((request) => request.url.includes("/ontology/types/"))).toBe(false);
  });

  it("lists types without counts while the first index after a start rebuilds", async () => {
    const rebuilding: OntologySummaryResponse = {
      ...summary,
      rebuilding: true,
      totalNotes: 0,
      typedNotes: 0,
      issueNotes: 0,
      types: (summary.types ?? []).map((type) => ({ ...type, count: 0, issueCount: 0 })),
    };

    render(<NotesLeftRail {...props({ summary: rebuilding })} />);
    fireEvent.click(await screen.findByRole("button", { name: "Expand Other" }));
    fireEvent.click(screen.getByRole("button", { name: "Expand Document" }));

    expect(await screen.findByRole("button", { name: "Plan" })).toBeVisible();
    expect(screen.queryByRole("button", { name: "Plan (0)" })).not.toBeInTheDocument();
  });

  it("keeps type groups the way the user left them after a remount", async () => {
    const first = render(<NotesLeftRail {...props()} />);
    fireEvent.click(await screen.findByRole("button", { name: "Expand Other" }));
    first.unmount();

    render(<NotesLeftRail {...props()} />);

    expect(await screen.findByRole("button", { name: "Collapse Other" })).toBeVisible();
  });

  it("opens the current page's group, and closes it again once the page is left", async () => {
    const today: ViewCatalogEntry = {
      ...coverageView,
      id: "planning.today",
      name: "Today",
      mount: { kind: "standalone", group: "Planning", order: 1 },
    };

    registerRailData("__all__", allNotes, [coverageView, today]);
    const first = render(<NotesLeftRail {...props({ activeViewID: today.id })} />);
    expect(await screen.findByRole("button", { name: "Today" })).toHaveAttribute(
      "aria-current",
      "page",
    );
    expect(screen.queryByRole("button", { name: "Coverage" })).toBeNull();

    // Only what a person opened by hand is remembered.
    await openGroup("Views");
    first.unmount();
    render(<NotesLeftRail {...props()} />);
    expect(await screen.findByRole("button", { name: "Coverage" })).toBeVisible();
    expect(screen.queryByRole("button", { name: "Today" })).toBeNull();
  });

  it("highlights a pinned page once, in its own section while Pinned is closed", async () => {
    window.localStorage.setItem(
      "rhizome:notes:left-rail:pinned:v1:vault-one",
      JSON.stringify(["view:coverage"]),
    );
    render(
      <NotesLeftRail
        {...props({ vaultKey: "vault-one", activeCollection: null, activeViewID: coverageView.id })}
      />,
    );

    const pinned = await screen.findByRole("navigation", { name: "Pinned" });
    const rail = screen.getByRole("region", { name: "Collections" });
    const current = () => [...rail.querySelectorAll('[aria-current="page"]')];

    expect(current()).toEqual([within(pinned).getByRole("button", { name: "Coverage" })]);
    fireEvent.click(within(rail).getByRole("button", { name: "Pinned" }));
    expect(current()).toEqual([
      within(within(rail).getByRole("navigation", { name: "Views" })).getByRole("button", {
        name: "Coverage",
      }),
    ]);
  });

  it("exposes the current collection, the open note, its change, and type issues by name", async () => {
    http.json("GET", "/api/v2/validate", {
      status: "ok",
      generation: 1,
      snapshot: { generation: 1, issueCount: 2 },
    });
    http.on("POST", "/api/v1/validation/summaries", (request) => {
      // SAFETY: the rail sends the typed validation-summary request.
      const body = JSON.parse(request.body || "{}") as {
        generation?: number;
        scopes?: Array<{ kind: string; key?: string }>;
      };

      return jsonReply({
        generation: body.generation ?? 0,
        summaries: (body.scopes ?? []).map((scope) => ({
          scope,
          issueCount: scope.kind === "type" && scope.key === "Spec" ? 2 : 0,
          affectedFileCount: 0,
          affectedNoteCount: 0,
          repairActionCount: 0,
        })),
      });
    });
    render(<NotesLeftRail {...props({ activeCollection: "Spec" })} />);

    fireEvent.click(await screen.findByRole("button", { name: "Expand Other" }));
    fireEvent.click(screen.getByRole("button", { name: "Expand Document" }));
    const spec = await screen.findByRole("button", { name: "Spec (1), 2 validation issues" });
    expect(spec).toHaveAttribute("aria-current", "page");
    expect(screen.getByRole("button", { name: "All notes (2)" })).not.toHaveAttribute(
      "aria-current",
    );
    // Problems shows its count in the risk color only while there are problems.
    expect(
      screen.getByRole("button", { name: "Problems 2" }).querySelector(".is-risk"),
    ).toHaveTextContent("2");
  });

  it("lists quick items, views, and types", async () => {
    const openView = vi.fn();
    const openRecent = vi.fn();
    registerRailData("__all__", allNotes, [coverageView, planView]);
    render(
      <NotesLeftRail
        {...props({
          activeViewID: coverageView.id,
          editSession: editSession(),
          onOpenConfiguredView: openView,
          onOpenRecent: openRecent,
          touchedPaths: new Set([specNote.path]),
        })}
      />,
    );

    const rail = await screen.findByRole("complementary", { name: "Notes navigation" });
    const collections = await within(rail).findByRole("region", { name: "Collections" });
    expect(collections).toHaveClass("notes-left-rail__collections");

    expect(await within(collections).findByRole("button", { name: "Coverage" })).toHaveClass(
      "is-selected",
    );
    expect(within(collections).getByRole("button", { name: "Problems" })).toBeVisible();
    expect(within(collections).getByRole("button", { name: "Changes 1" })).toBeVisible();
    expect(within(collections).getByRole("button", { name: "All notes (2)" })).toBeVisible();
    fireEvent.click(within(collections).getByRole("button", { name: "Recently changed" }));
    expect(openRecent).toHaveBeenCalled();
    fireEvent.click(within(collections).getByRole("button", { name: "Coverage" }));
    expect(openView).toHaveBeenCalledWith(coverageView);

    // Views is one collapsible section.
    fireEvent.click(within(collections).getByRole("button", { name: "Views" }));
    expect(within(collections).queryByRole("button", { name: "Coverage" })).toBeNull();
    fireEvent.click(within(collections).getByRole("button", { name: "Views" }));

    fireEvent.click(within(collections).getByRole("button", { name: "Expand Other" }));
    fireEvent.click(within(collections).getByRole("button", { name: "Expand Document" }));
    expect(within(collections).getByRole("button", { name: "Plan (1)" })).toBeVisible();
    expect(within(collections).getByRole("button", { name: "Spec (1)" })).toBeVisible();
    expect(
      within(collections).queryByRole("button", { name: "Open Plan table for Plan" }),
    ).toBeNull();
  });

  it("keeps the sidebar to one Tab stop that follows arrow keys", async () => {
    render(<NotesLeftRail {...props({ activeCollection: null })} />);

    const collections = await screen.findByRole("region", { name: "Collections" });
    await openGroup("Views");
    await within(collections).findByRole("button", { name: "Coverage" });
    const rows = () => [...collections.querySelectorAll<HTMLButtonElement>("[data-rail-row]")];
    const tabbable = () => rows().filter((row) => row.tabIndex === 0);

    expect(tabbable()).toEqual([rows()[0]]);
    expect(
      within(collections)
        .getAllByRole("button", { name: /^(Expand|Collapse) / })
        .every((caret) => caret.tabIndex === -1),
    ).toBe(true);

    rows()[0].focus();
    fireEvent.keyDown(rows()[0], { key: "ArrowDown" });
    expect(rows()[1]).toHaveFocus();
    await waitFor(() => expect(tabbable()).toEqual([rows()[1]]));
    fireEvent.keyDown(rows()[1], { key: "End" });
    const other = within(collections).getByRole("button", { name: "Other" });
    expect(other).toHaveFocus();

    // Right opens the focused row's section and Left closes it.
    fireEvent.keyDown(other, { key: "ArrowRight" });
    expect(within(collections).getByRole("button", { name: "Collapse Other" })).toBeVisible();
    fireEvent.keyDown(other, { key: "ArrowLeft" });
    expect(within(collections).getByRole("button", { name: "Expand Other" })).toBeVisible();
    fireEvent.keyDown(other, { key: "Home" });
    expect(rows()[0]).toHaveFocus();
  });

  it("names a group once by showing its views inside the matching type group", async () => {
    const knowledgeView: ViewCatalogEntry = {
      ...coverageView,
      id: "knowledge-board",
      name: "Knowledge board",
      mount: { kind: "standalone", group: "Knowledge", order: 1 },
    };

    registerRailData("__all__", allNotes, [coverageView, knowledgeView]);
    render(<NotesLeftRail {...props({ summary: presentationSummary })} />);

    const collections = await screen.findByRole("region", { name: "Collections" });
    await openGroup("Expand Knowledge");
    const view = await within(collections).findByRole("button", { name: "Knowledge board" });

    // The group's label appears once.
    expect(within(collections).getByRole("button", { name: "Collapse Knowledge" })).toBeVisible();
    expect(within(collections).getAllByText("Knowledge")).toHaveLength(1);
    expect(view.closest(".ontology-type-group--presentation")).not.toBeNull();
    // Views without a matching type group form a group of their own.
    await openGroup("Views");
    expect(within(collections).getByRole("navigation", { name: "Views" })).toBeVisible();

    // The group's types sit in a Types folder below its views, closed at first.
    const types = within(collections).getByRole("button", { name: "Knowledge types" });
    expect(types).toHaveAttribute("aria-expanded", "false");
    expect(within(collections).queryByRole("button", { name: /^Alpha item/ })).toBeNull();
    fireEvent.click(types);
    expect(within(collections).getByRole("button", { name: /^Alpha item/ })).toBeVisible();
    // A group without views keeps its types at the top level.
    expect(within(collections).queryByRole("button", { name: "Delivery types" })).toBeNull();

    fireEvent.click(within(collections).getByRole("button", { name: "Collapse Knowledge" }));
    expect(within(collections).queryByRole("button", { name: "Knowledge board" })).toBeNull();
  });

  it("opens a Types folder that holds the current type", async () => {
    const knowledgeView: ViewCatalogEntry = {
      ...coverageView,
      id: "knowledge-board",
      name: "Knowledge board",
      mount: { kind: "standalone", group: "Knowledge", order: 1 },
    };

    registerRailData("__all__", allNotes, [coverageView, knowledgeView]);
    render(<NotesLeftRail {...props({ summary: presentationSummary, selectedType: "Alpha" })} />);

    const collections = await screen.findByRole("region", { name: "Collections" });

    expect(
      await within(collections).findByRole("button", { name: "Knowledge types" }),
    ).toHaveAttribute("aria-expanded", "true");
    expect(within(collections).getByRole("button", { name: /^Alpha item/ })).toBeVisible();
  });

  it("gives a view group without types its own section, which toggles and opens no group page", async () => {
    const today: ViewCatalogEntry = {
      ...coverageView,
      id: "matters.today",
      name: "Today",
      mount: { kind: "standalone", group: "Matters", order: 1 },
    };

    const onSelectGroup = vi.fn();
    registerRailData("__all__", allNotes, [coverageView, today]);
    render(<NotesLeftRail {...props({ summary: presentationSummary, onSelectGroup })} />);

    const collections = await screen.findByRole("region", { name: "Collections" });
    await openGroup("Matters");
    const matters = await within(collections).findByRole("navigation", { name: "Matters" });

    expect(within(matters).getByRole("button", { name: "Today" })).toBeVisible();
    expect(within(collections).queryByText("Types")).toBeNull();

    // Groups keep name order with Other last.
    const headers = [...collections.querySelectorAll(".notes-left-rail__section")].map(
      (header) => header.textContent,
    );

    expect(headers.indexOf("Matters")).toBeLessThan(headers.indexOf("Views"));
    expect(headers.at(-1)).toBe("Other");

    fireEvent.click(within(collections).getByRole("button", { name: "Matters" }));
    expect(onSelectGroup).not.toHaveBeenCalled();
    expect(within(collections).queryByRole("button", { name: "Today" })).toBeNull();
  });

  it("keeps ungrouped views together with views grouped under Views", async () => {
    const loose: ViewCatalogEntry = {
      ...coverageView,
      id: "loose",
      name: "Loose",
      mount: { kind: "standalone" },
    };

    const knowledgeView: ViewCatalogEntry = {
      ...coverageView,
      id: "knowledge-board",
      name: "Knowledge board",
      mount: { kind: "standalone", group: "Knowledge", order: 1 },
    };

    registerRailData("__all__", allNotes, [loose, knowledgeView, coverageView]);
    render(<NotesLeftRail {...props({ summary: presentationSummary })} />);

    await openGroup("Views");
    const views = await screen.findByRole("navigation", { name: "Views" });

    expect(
      within(views)
        .getAllByRole("button", { name: /^(Coverage|Loose)$/ })
        .map((row) => row.textContent),
    ).toEqual(["Loose", "Coverage"]);
  });

  it("returns focus to a rail row after a pin is clicked", async () => {
    window.localStorage.clear();
    registerRailData("__all__", allNotes, [coverageView]);
    render(<NotesLeftRail {...props({ vaultKey: "vault-focus" })} />);

    const collections = await screen.findByRole("region", { name: "Collections" });
    await openGroup("Views");
    const row = await within(collections).findByRole("button", { name: "Coverage" });

    fireEvent.click(within(collections).getByRole("button", { name: "Pin Coverage" }));
    await waitFor(() => expect(row).toHaveFocus());

    // Unpinning from Pinned removes that row, so focus moves to the rail's first row.
    const pinned = within(collections).getByRole("navigation", { name: "Pinned" });
    fireEvent.click(within(pinned).getByRole("button", { name: "Unpin Coverage" }));
    await waitFor(() =>
      expect(within(collections).getByRole("button", { name: /^All notes/ })).toHaveFocus(),
    );
  });

  it("pins and unpins the focused row with P", async () => {
    window.localStorage.clear();
    registerRailData("__all__", allNotes, [coverageView]);
    render(<NotesLeftRail {...props({ vaultKey: "vault-p" })} />);

    const collections = await screen.findByRole("region", { name: "Collections" });
    await openGroup("Views");
    const row = await within(collections).findByRole("button", { name: "Coverage" });

    row.focus();
    fireEvent.keyDown(row, { key: "p" });
    expect(within(collections).getByRole("navigation", { name: "Pinned" })).toBeVisible();

    // Holding P does not undo the pin.
    fireEvent.keyDown(row, { key: "p", repeat: true });
    expect(within(collections).getByRole("navigation", { name: "Pinned" })).toBeVisible();

    fireEvent.keyDown(row, { key: "p" });
    expect(within(collections).queryByRole("navigation", { name: "Pinned" })).toBeNull();
  });

  it("pins views and types into a Pinned section that shows only while something is pinned", async () => {
    window.localStorage.clear();
    const onOpenConfiguredView = vi.fn();
    const onSelectCollection = vi.fn();
    registerRailData("__all__", allNotes, [coverageView]);

    const rendered = render(
      <NotesLeftRail
        {...props({ vaultKey: "vault-a", onOpenConfiguredView, onSelectCollection })}
      />,
    );

    const collections = await screen.findByRole("region", { name: "Collections" });
    await openGroup("Views");
    await within(collections).findByRole("button", { name: "Coverage" });
    expect(within(collections).queryByRole("navigation", { name: "Pinned" })).toBeNull();

    fireEvent.click(within(collections).getByRole("button", { name: "Pin Coverage" }));
    fireEvent.click(within(collections).getByRole("button", { name: "Expand Other" }));
    fireEvent.click(within(collections).getByRole("button", { name: "Pin Document" }));

    const pinned = within(collections).getByRole("navigation", { name: "Pinned" });
    fireEvent.click(within(pinned).getByRole("button", { name: "Coverage" }));
    expect(onOpenConfiguredView).toHaveBeenCalledWith(coverageView);
    fireEvent.click(within(pinned).getByRole("button", { name: /^Document/ }));
    expect(onSelectCollection).toHaveBeenCalledWith("Document");

    // Pins are remembered per vault.
    rendered.unmount();
    render(<NotesLeftRail {...props({ vaultKey: "vault-a" })} />);
    const again = await screen.findByRole("navigation", { name: "Pinned" });
    await within(again).findByRole("button", { name: "Unpin Coverage" });
    expect(within(again).getAllByRole("button", { name: /^Unpin/ })).toHaveLength(2);

    fireEvent.click(within(again).getByRole("button", { name: "Unpin Coverage" }));
    fireEvent.click(within(again).getByRole("button", { name: "Unpin Document" }));
    expect(screen.queryByRole("navigation", { name: "Pinned" })).toBeNull();
  });

  it("keeps pins another tab saves", async () => {
    registerRailData("__all__", allNotes, [coverageView]);
    render(<NotesLeftRail {...props({ vaultKey: "vault-tabs" })} />);

    const collections = await screen.findByRole("region", { name: "Collections" });
    await openGroup("Views");
    await within(collections).findByRole("button", { name: "Coverage" });
    const key = "rhizome:notes:left-rail:pinned:v1:vault-tabs";

    // Another tab pins Document; this tab shows it and keeps it when pinning Coverage.
    window.localStorage.setItem(key, JSON.stringify(["type:Document"]));
    fireEvent(window, new StorageEvent("storage", { key }));
    const pinned = await screen.findByRole("navigation", { name: "Pinned" });
    expect(within(pinned).getByRole("button", { name: "Unpin Document" })).toBeInTheDocument();

    window.localStorage.setItem(key, JSON.stringify(["type:Document", "type:Plan"]));
    fireEvent.click(within(collections).getByRole("button", { name: "Pin Coverage" }));
    expect(JSON.parse(window.localStorage.getItem(key)!)).toEqual([
      "type:Document",
      "type:Plan",
      "view:coverage",
    ]);
  });

  it("keeps pins in memory when storage refuses to save them", async () => {
    registerRailData("__all__", allNotes, [coverageView]);

    const setItem = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("full");
    });

    render(<NotesLeftRail {...props({ vaultKey: "vault-full" })} />);
    const collections = await screen.findByRole("region", { name: "Collections" });
    await openGroup("Views");
    fireEvent.click(await within(collections).findByRole("button", { name: "Pin Coverage" }));
    fireEvent.click(within(collections).getByRole("button", { name: "Expand Other" }));
    fireEvent.click(within(collections).getByRole("button", { name: "Pin Document" }));

    const pinned = within(collections).getByRole("navigation", { name: "Pinned" });
    expect(within(pinned).getAllByRole("button", { name: /^Unpin/ })).toHaveLength(2);
    setItem.mockRestore();
  });

  it("retains disabled embedded implementors while hiding standalone embedded types", async () => {
    registerRailData("__all__", allNotes);

    const mixedSummary: OntologySummaryResponse = {
      ...summary,
      types: [
        ...(summary.types ?? []),
        { name: "Metric", label: "Metric", count: 2, role: "embedded" },
        { name: "LooseMetric", label: "Loose metric", count: 1, role: "embedded" },
      ],
      interfaces: [
        { ...summary.interfaces![0], count: 4, implementors: ["Plan", "Spec", "Metric"] },
      ],
    };

    const onSelectCollection = vi.fn();
    render(<NotesLeftRail {...props({ summary: mixedSummary, onSelectCollection })} />);
    const collections = await screen.findByRole("region", { name: "Collections" });
    fireEvent.click(within(collections).getByRole("button", { name: "Expand Other" }));
    fireEvent.click(within(collections).getByRole("button", { name: "Expand Document" }));
    expect(within(collections).getByRole("button", { name: "Document (4)" })).toBeVisible();
    const metric = within(collections).getByRole("button", { name: "Metric" });
    expect(metric).toBeDisabled();
    fireEvent.click(metric);
    expect(onSelectCollection).not.toHaveBeenCalled();
    expect(within(collections).queryByRole("button", { name: "Loose metric" })).toBeNull();
  });

  it("keeps arrow keys working after a caret is clicked", async () => {
    registerRailData("__all__", allNotes);
    render(<NotesLeftRail {...props()} />);
    const collections = await screen.findByRole("region", { name: "Collections" });

    fireEvent.click(within(collections).getByRole("button", { name: "Expand Other" }));

    const row = document.activeElement;

    if (!(row instanceof HTMLElement)) throw new Error("the clicked caret left focus nowhere");
    expect(row).toHaveAttribute("data-rail-row");
    fireEvent.keyDown(row, { key: "ArrowDown" });
    expect(document.activeElement).not.toBe(row);
    expect(document.activeElement).toHaveAttribute("data-rail-row");
  });

  it("lets the keyboard open a disabled embedded parent's children", async () => {
    registerRailData("__all__", allNotes);

    const nestedSummary: OntologySummaryResponse = {
      ...summary,
      types: [
        ...(summary.types ?? []),
        { name: "Metric", label: "Metric", count: 2, role: "embedded" },
        { name: "MetricSample", label: "Metric sample", count: 3, displayParent: "Metric" },
      ],
      interfaces: [
        { ...summary.interfaces![0], count: 4, implementors: ["Plan", "Spec", "Metric"] },
      ],
    };

    render(<NotesLeftRail {...props({ summary: nestedSummary })} />);
    const collections = await screen.findByRole("region", { name: "Collections" });

    fireEvent.click(within(collections).getByRole("button", { name: "Expand Other" }));
    fireEvent.click(within(collections).getByRole("button", { name: "Expand Document" }));

    // The disabled row's caret stands in as its keyboard row.
    const caret = within(collections).getByRole("button", { name: "Expand Metric" });

    expect(caret).toHaveAttribute("data-rail-row");
    caret.focus();
    fireEvent.keyDown(caret, { key: "ArrowRight" });

    expect(
      await within(collections).findByRole("button", { name: /^Metric sample/ }),
    ).toBeVisible();
  });

  it("organizes presentation parents under inherited groups without changing semantic counts", async () => {
    registerRailData("Material", typeDetail("Material", []));

    const rendered = render(
      <NotesLeftRail {...props({ summary: presentationSummary, selectedType: "Material" })} />,
    );

    const collections = await screen.findByRole("region", { name: "Collections" });
    expect(within(collections).getByRole("button", { name: "Collapse Delivery" })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    expect(within(collections).getByRole("button", { name: "Collapse Efforts" })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    expect(
      within(collections).getByRole("button", { name: "Collapse Effort workspaces" }),
    ).toHaveAttribute("aria-expanded", "true");
    expect(within(collections).getByRole("button", { name: "Efforts (2)" })).toBeVisible();
    expect(within(collections).getByRole("button", { name: "Effort notes (3)" })).toBeVisible();
    expect(
      within(collections).getByRole("button", { name: "Effort workspaces (2)" }),
    ).toBeVisible();
    expect(within(collections).getByRole("button", { name: "Materials (1)" })).toBeVisible();
    expect(
      within(collections)
        .getByRole("button", { name: "Efforts (2)" })
        .closest(".ontology-type-row-wrap"),
    ).toHaveStyle("--ontology-type-depth: 1");
    expect(
      within(collections)
        .getByRole("button", { name: "Effort workspaces (2)" })
        .closest(".ontology-type-row-wrap"),
    ).toHaveStyle("--ontology-type-depth: 2");
    expect(
      within(collections)
        .getByRole("button", { name: "Materials (1)" })
        .closest(".ontology-type-row-wrap"),
    ).toHaveStyle("--ontology-type-depth: 3");
    expect(within(collections).getByRole("button", { name: "Delivery" })).toHaveClass(
      "ontology-type-row",
      "ontology-type-row--group",
    );

    fireEvent.click(within(collections).getByRole("button", { name: "Collapse Delivery" }));
    expect(within(collections).getByRole("button", { name: "Expand Delivery" })).toHaveAttribute(
      "aria-expanded",
      "false",
    );
    expect(within(collections).queryByRole("button", { name: "Materials (1)" })).toBeNull();

    const refreshedSummary = {
      ...presentationSummary,
      totalNotes: presentationSummary.totalNotes + 1,
    };

    rendered.rerender(
      <NotesLeftRail {...props({ summary: refreshedSummary, selectedType: "Material" })} />,
    );
    expect(within(collections).getByRole("button", { name: "Expand Delivery" })).toHaveAttribute(
      "aria-expanded",
      "false",
    );

    fireEvent.click(within(collections).getByRole("button", { name: "Expand Delivery" }));

    const knowledge = within(collections).getByRole("button", { name: "Expand Knowledge" });
    fireEvent.click(knowledge);

    const labels = [...collections.querySelectorAll(".ontology-type-row__label")].map(
      (element) => element.textContent,
    );

    expect(labels.indexOf("Alpha items")).toBeLessThan(labels.indexOf("Zeta items"));

    const other = within(collections).getByRole("button", { name: "Expand Other" });
    fireEvent.click(other);
    expect(within(collections).getByRole("button", { name: "Loose items (1)" })).toBeVisible();
  });

  it("drops the highlight, and keeps the branch open, when no collection is active", async () => {
    registerRailData("Material", typeDetail("Material", []));
    render(
      <NotesLeftRail
        {...props({
          summary: presentationSummary,
          selectedType: "Material",
          activeCollection: null,
        })}
      />,
    );

    const collections = await screen.findByRole("region", { name: "Collections" });
    expect(collections.querySelectorAll(".ontology-type-row.is-selected")).toHaveLength(0);

    // The row still opened to where the type sits, without a caret of its own.
    expect(within(collections).getByRole("button", { name: "Materials (1)" })).toBeVisible();
    expect(
      within(collections).queryByRole("button", { name: /^(Expand|Collapse) Materials/ }),
    ).toBeNull();
  });

  it("expands a collapsed branch when navigating to a sibling type", async () => {
    registerRailData("EffortNote", typeDetail("EffortNote", []));
    registerRailData("EffortWorkspace", typeDetail("EffortWorkspace", []));

    const rendered = render(
      <NotesLeftRail {...props({ summary: presentationSummary, selectedType: "EffortNote" })} />,
    );

    const collections = await screen.findByRole("region", { name: "Collections" });
    fireEvent.click(within(collections).getByRole("button", { name: "Collapse Delivery" }));
    expect(within(collections).queryByRole("button", { name: "Effort workspaces (2)" })).toBeNull();

    rendered.rerender(
      <NotesLeftRail
        {...props({ summary: presentationSummary, selectedType: "EffortWorkspace" })}
      />,
    );
    expect(
      within(collections).getByRole("button", { name: "Effort workspaces (2)" }),
    ).toBeVisible();
  });

  it("folds standalone views with mount.folder into a collapsed subfolder with remembered state and depth", async () => {
    const overview: ViewCatalogEntry = {
      ...coverageView,
      id: "kb.overview",
      name: "Knowledge",
      mount: { kind: "standalone", group: "Knowledge", order: 10 },
    };

    const atlas: ViewCatalogEntry = {
      ...coverageView,
      id: "kb.atlas",
      name: "Atlas",
      mount: { kind: "standalone", group: "Knowledge", folder: "Experimental", order: 11 },
    };

    const boards: ViewCatalogEntry = {
      ...coverageView,
      id: "kb.boards",
      name: "Boards",
      mount: { kind: "standalone", group: "Knowledge", folder: "Experimental", order: 12 },
    };

    const decisions: ViewCatalogEntry = {
      ...coverageView,
      id: "kb.decisions",
      name: "Decisions",
      mount: { kind: "standalone", group: "Knowledge", order: 15 },
    };

    registerRailData("__all__", allNotes, [decisions, boards, atlas, overview]);
    const first = render(<NotesLeftRail {...props({ summary: presentationSummary })} />);

    const collections = await screen.findByRole("region", { name: "Collections" });
    await openGroup("Expand Knowledge");
    const nav = await within(collections).findByRole("navigation", { name: "Knowledge" });
    const folder = within(nav).getByRole("button", { name: "Experimental" });

    expect(folder).toHaveAttribute("aria-expanded", "false");
    expect(within(nav).queryByRole("button", { name: "Atlas" })).toBeNull();

    // Folders sit below the group's top-level views, whatever their order.
    expect([...nav.querySelectorAll("[data-rail-row]")].map((row) => row.textContent)).toEqual([
      "Knowledge",
      "Decisions",
      "Experimental",
    ]);

    // Top-level group items and folder headers sit at depth 1.
    expect(
      within(nav).getByRole("button", { name: "Knowledge" }).closest(".ontology-type-row-wrap"),
    ).toHaveStyle("--ontology-type-depth: 1");
    expect(folder.closest(".ontology-type-row-wrap")).toHaveStyle("--ontology-type-depth: 1");
    expect(
      within(collections)
        .getByRole("button", { name: "Knowledge types" })
        .closest(".ontology-type-row-wrap"),
    ).toHaveStyle("--ontology-type-depth: 1");

    fireEvent.click(folder);
    expect(folder).toHaveAttribute("aria-expanded", "true");
    expect([...nav.querySelectorAll("[data-rail-row]")].map((row) => row.textContent)).toEqual([
      "Knowledge",
      "Decisions",
      "Experimental",
      "Atlas",
      "Boards",
    ]);
    expect(
      within(nav).getByRole("button", { name: "Atlas" }).closest(".ontology-type-row-wrap"),
    ).toHaveStyle("--ontology-type-depth: 2");

    // Expansion is remembered across remount.
    first.unmount();
    render(<NotesLeftRail {...props({ summary: presentationSummary })} />);
    const reloadedNav = await screen.findByRole("navigation", { name: "Knowledge" });
    expect(within(reloadedNav).getByRole("button", { name: "Experimental" })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    expect(within(reloadedNav).getByRole("button", { name: "Atlas" })).toBeVisible();
  });

  it("auto-expands a subfolder when activeViewID is inside it and re-expands on sibling navigation", async () => {
    const atlas: ViewCatalogEntry = {
      ...coverageView,
      id: "kb.atlas",
      name: "Atlas",
      mount: { kind: "standalone", group: "Knowledge", folder: "Experimental", order: 11 },
    };

    const boards: ViewCatalogEntry = {
      ...coverageView,
      id: "kb.boards",
      name: "Boards",
      mount: { kind: "standalone", group: "Knowledge", folder: "Experimental", order: 12 },
    };

    registerRailData("__all__", allNotes, [atlas, boards]);

    const rendered = render(
      <NotesLeftRail {...props({ summary: presentationSummary, activeViewID: "kb.atlas" })} />,
    );

    const nav = await screen.findByRole("navigation", { name: "Knowledge" });
    const folder = within(nav).getByRole("button", { name: "Experimental" });
    expect(folder).toHaveAttribute("aria-expanded", "true");
    expect(within(nav).getByRole("button", { name: "Atlas" })).toHaveClass("is-selected");

    // Manual collapse stays closed across non-navigation rerenders.
    fireEvent.click(folder);
    expect(folder).toHaveAttribute("aria-expanded", "false");
    expect(within(nav).queryByRole("button", { name: "Atlas" })).toBeNull();

    rendered.rerender(
      <NotesLeftRail
        {...props({
          summary: { ...presentationSummary, totalNotes: presentationSummary.totalNotes + 1 },
          activeViewID: "kb.atlas",
        })}
      />,
    );
    expect(within(nav).getByRole("button", { name: "Experimental" })).toHaveAttribute(
      "aria-expanded",
      "false",
    );

    // Navigating to a sibling view inside the subfolder opens it again.
    rendered.rerender(
      <NotesLeftRail {...props({ summary: presentationSummary, activeViewID: "kb.boards" })} />,
    );
    expect(within(nav).getByRole("button", { name: "Experimental" })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    expect(within(nav).getByRole("button", { name: "Boards" })).toHaveClass("is-selected");
  });

  it("supports keyboard expand, collapse, arrow navigation, and pinning inside subfolders", async () => {
    const atlas: ViewCatalogEntry = {
      ...coverageView,
      id: "kb.atlas",
      name: "Atlas",
      mount: { kind: "standalone", group: "Knowledge", folder: "Experimental", order: 11 },
    };

    const boards: ViewCatalogEntry = {
      ...coverageView,
      id: "kb.boards",
      name: "Boards",
      mount: { kind: "standalone", group: "Knowledge", folder: "Experimental", order: 12 },
    };

    registerRailData("__all__", allNotes, [atlas, boards]);
    render(
      <NotesLeftRail {...props({ summary: presentationSummary, vaultKey: "vault-folder-kb" })} />,
    );

    const collections = await screen.findByRole("region", { name: "Collections" });
    await openGroup("Expand Knowledge");
    const nav = await within(collections).findByRole("navigation", { name: "Knowledge" });
    const folder = within(nav).getByRole("button", { name: "Experimental" });

    folder.focus();
    fireEvent.keyDown(folder, { key: "ArrowRight" });
    expect(folder).toHaveAttribute("aria-expanded", "true");

    fireEvent.keyDown(folder, { key: "ArrowDown" });
    const atlasRow = within(nav).getByRole("button", { name: "Atlas" });
    expect(atlasRow).toHaveFocus();

    // P pins the focused view inside the subfolder.
    fireEvent.keyDown(atlasRow, { key: "p" });
    const pinned = within(collections).getByRole("navigation", { name: "Pinned" });
    expect(within(pinned).getByRole("button", { name: "Atlas" })).toBeVisible();

    // ArrowUp returns to Experimental and ArrowLeft collapses it.
    fireEvent.keyDown(atlasRow, { key: "ArrowUp" });
    expect(folder).toHaveFocus();
    fireEvent.keyDown(folder, { key: "ArrowLeft" });
    expect(folder).toHaveAttribute("aria-expanded", "false");
    expect(within(nav).queryByRole("button", { name: "Atlas" })).toBeNull();
  });
});
