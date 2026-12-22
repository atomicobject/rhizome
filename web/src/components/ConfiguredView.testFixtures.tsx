import { act, fireEvent, screen, within } from "@testing-library/react";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { afterEach, onTestFinished, vi } from "vitest";

import type {
  OntologyEditOp,
  OntologyEditSessionResponse,
  ValidationScope,
  ViewCatalogEntry,
  ViewExecuteRequest,
  ViewExecuteResponse,
  ViewTableRow,
} from "../api/types";
import type { FakeFetch } from "../test/fakeFetch";
import { ConfiguredView, type ViewErrorInfo } from "./ConfiguredView";
import type { ComponentProps } from "react";
import { ConfiguredViewTable } from "./ConfiguredViewTable";

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
  window.sessionStorage.clear();
});

export const baseView: ViewCatalogEntry = {
  id: "specs.default",
  name: "Spec Table",
  source: { kind: "ontology_type", type: "ProductSpec" },
  mount: { kind: "type", type: "ProductSpec", default: true },
  defaults: { variant: "table" },
  variants: {
    table: {
      columns: [
        { field: "title", label: "Title" },
        { field: "frontmatter.spec-status", label: "Status" },
        { field: "frontmatter.id", label: "ID" },
        { field: "updatedAt", label: "Updated" },
      ],
    },
  },
  definition: {
    apiVersion: "rhizome.view.v1",
    id: "specs.default",
    name: "Spec Table",
    source: { kind: "ontology_type", type: "ProductSpec" },
    mount: { kind: "type", type: "ProductSpec", default: true },
    variants: {
      table: {
        columns: [
          { field: "title", label: "Title" },
          { field: "frontmatter.spec-status", label: "Status" },
          { field: "frontmatter.id", label: "ID" },
          { field: "updatedAt", label: "Updated" },
        ],
      },
    },
  },
};

export const firstRow: ViewTableRow = {
  ref: { notePath: "docs/specs/alpha.md", kind: "NOTE" },
  path: "docs/specs/alpha.md",
  title: "Alpha Spec",
  resolvedType: "ProductSpec",
  updatedAt: 1_713_000_000,
  tags: ["planning"],
  fields: {
    frontmatter: {
      id: "SPEC-0001",
      "spec-status": "active",
    },
  },
};

export const secondRow: ViewTableRow = {
  ref: { notePath: "docs/specs/bravo.md", kind: "NOTE" },
  path: "docs/specs/bravo.md",
  title: "Bravo Spec",
  resolvedType: "ProductSpec",
  fields: {
    frontmatter: {
      id: "SPEC-0002",
      "spec-status": "draft",
    },
  },
};

export function execution(rows: ViewTableRow[] = [firstRow, secondRow]): ViewExecuteResponse {
  return {
    view: baseView,
    variant: "table",
    // SAFETY: the generated `ViewExecutionState` intersects ViewExecuteRequest
    // with `Record<string, never>`, so no literal is assignable to it; the
    // fields below are exactly the ViewExecuteRequest half the component reads.
    state: {
      page: { offset: 0, first: 25 },
      search: "",
    } as ViewExecuteResponse["state"],
    capabilities: [
      {
        key: "title",
        label: "Title",
        sortable: true,
        groupable: false,
        filterOps: ["contains"],
      },
      {
        key: "frontmatter.spec-status",
        label: "Status",
        sortable: true,
        groupable: true,
        filterOps: ["eq", "in"],
        values: ["active", "draft"],
        edit: {
          kind: "enum",
          operation: "setField",
          field: "specStatus",
          options: ["active", "draft", "archived"],
        },
      },
      {
        key: "id",
        label: "Id",
        sortable: true,
        groupable: true,
        filterOps: ["eq", "in"],
      },
      {
        key: "frontmatter.id",
        label: "ID",
        sortable: true,
        groupable: true,
        filterOps: ["eq", "in"],
      },
      {
        key: "specStatus",
        label: "SpecStatus",
        sortable: true,
        groupable: true,
        filterOps: ["eq", "in"],
        values: ["active", "draft"],
      },
      {
        key: "updatedAt",
        label: "Updated",
        sortable: true,
        groupable: false,
        filterOps: ["gte", "lte"],
      },
    ],
    columns: [
      { field: "title", label: "Title" },
      { field: "frontmatter.spec-status", label: "Status" },
      { field: "frontmatter.id", label: "ID" },
      { field: "updatedAt", label: "Updated" },
    ],
    rows,
    groups: [
      {
        field: "frontmatter.spec-status",
        key: "frontmatter.spec-status=active",
        label: "Active",
        value: "active",
        count: 1,
        depth: 0,
        rowStart: 0,
        rowEnd: 1,
      },
      {
        field: "frontmatter.spec-status",
        key: "frontmatter.spec-status=draft",
        label: "Draft",
        value: "draft",
        count: 1,
        depth: 0,
        rowStart: 1,
        rowEnd: 2,
      },
    ],
    pageInfo: {
      total: rows.length,
      offset: 0,
      first: 25,
      returned: rows.length,
      hasMore: false,
    },
    definitionFingerprint: "def",
    sourceFingerprint: "source",
    executionFingerprint: "exec",
  };
}

export function executionWithMoreRows() {
  const next = execution();

  return {
    ...next,
    pageInfo: {
      ...next.pageInfo,
      total: 50,
      hasMore: true,
    },
  };
}

/** Option labels of the filter row's "Field" select, narrowed instead of asserted. */
export function filterFieldOptionLabels() {
  const select = screen.getByLabelText("Field");

  if (!(select instanceof HTMLSelectElement)) {
    throw new Error("Field control is not a <select>");
  }

  return Array.from(select.options).map((option) => option.text);
}

function part(selector: string, name: string) {
  const element = document.querySelector<HTMLElement>(selector);

  if (!element) throw new Error(`No ${name} on screen`);

  return element;
}

/** The rows, cards, or columns, without the open record beside them. */
export const sheet = () => part(".configured-view__list .rz-sheet", "list");

export const inSheet = () => within(sheet());

/** The open record beside the list. */
export const leaf = () => part(".collection-leaf", "open record");

export const inLeaf = () => within(leaf());

/** A record's title in the list, which holds the row's keys. */
export const rowTitle = (title: string) =>
  inSheet().getByRole("link", { name: new RegExp(`^${title}\\s*(Staged changes)?$`) });

export function rowOf(title: string) {
  const row = rowTitle(title).closest<HTMLElement>("[data-row]");

  if (!row) throw new Error(`${title} is not in a row`);

  return row;
}

/** The titles in the list, in order. */
export const rowTitles = () =>
  [...sheet().querySelectorAll(".rz-row-title")].map((title) => title.textContent);

export function openEnumEditor(index = 0) {
  fireEvent.click(inSheet().getAllByRole("button", { name: "Edit Status" })[index]);

  const editor = inSheet()
    .getAllByLabelText("Edit Status")
    .find((element) => element instanceof HTMLSelectElement);

  if (!(editor instanceof HTMLSelectElement)) {
    throw new Error("Status control is not a <select>");
  }

  return editor;
}

/** F2 on a record's title edits its fields on the open record; this opens the one named. */
export function editInLeaf(label: string) {
  fireEvent.keyDown(inSheet().getAllByRole("link")[0], { key: "F2" });
  fireEvent.click(inLeaf().getByRole("button", { name: `Edit ${label}` }));
}

/** Leaves the open record's own read on its way, for a test that is not about it. */
export const holdRecordRead = (http: FakeFetch) =>
  http.on("POST", "/api/v1/graphql", () => new Promise(() => {}));

/** Opens the header's View popover, where grouping, sort, density, columns, reset, Save view, and refresh live. */
export function openViewOptions() {
  const button = screen.getByRole("button", { name: /^Display options/ });

  if (button.getAttribute("aria-expanded") !== "true") fireEvent.click(button);
}

/** Opens the header's Filter popover, where presets, quick filters, and Add filter live. */
export function openFilterMenu() {
  const button = screen.getByRole("button", { name: /^Filter(,|$)/ });

  if (button.getAttribute("aria-expanded") !== "true") fireEvent.click(button);
}

/** Holds the filter debounce for the rest of the test, until flushFilterDebounce fires it. */
export function holdFilterDebounce() {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  onTestFinished(() => {
    vi.useRealTimers();
  });
}

/** Fires the held filter debounce now, as if the reader paused. */
export function flushFilterDebounce() {
  act(() => vi.runOnlyPendingTimers());
}

/** Adds a draft filter row from the Filter popover. */
export function addFilter() {
  openFilterMenu();
  fireEvent.click(screen.getByRole("button", { name: "Add filter" }));
}

export function renderView(
  props: Partial<{
    view: ViewCatalogEntry;
    execution: ViewExecuteResponse | null;
    loading: boolean;
    error: string | ViewErrorInfo | null;
    state: ViewExecuteRequest;
    onStateChange: (state: ViewExecuteRequest) => void;
    onRefresh: () => void;
    onOpenRow: (row: ViewTableRow) => void;
    editSession: OntologyEditSessionResponse | null;
    vaultKey: string | null;
    onStageOps: (ops: OntologyEditOp[]) => Promise<void>;
    issueCounts: ReadonlyMap<string, number>;
    onOpenIssues: (scope: ValidationScope) => void;
    stagedEditsPending: boolean;
    onViewSaved: ComponentProps<typeof ConfiguredView>["onViewSaved"];
    context: ComponentProps<typeof ConfiguredView>["context"];
  }> = {},
) {
  return render(
    <ConfiguredView
      view={props.view ?? baseView}
      execution={props.execution ?? execution()}
      loading={props.loading ?? false}
      error={props.error ?? null}
      state={props.state ?? { page: { offset: 0, first: 25 } }}
      onStateChange={props.onStateChange ?? (() => {})}
      onRefresh={props.onRefresh ?? (() => {})}
      onOpenRow={props.onOpenRow ?? (() => {})}
      editSession={props.editSession}
      vaultKey={props.vaultKey}
      onStageOps={props.onStageOps}
      issueCounts={props.issueCounts}
      onOpenIssues={props.onOpenIssues}
      stagedEditsPending={props.stagedEditsPending}
      onViewSaved={props.onViewSaved}
      context={props.context}
    />,
  );
}

export const actionItemRow: ViewTableRow = {
  ref: {
    notePath: "meetings/planning.md",
    fragment: "^AI-1",
    nodeId: "AI-1",
    structuralFingerprint: "fp-1",
    kind: "EMBEDDED",
  },
  path: "meetings/planning.md",
  title: "Follow up",
  resolvedType: "ActionItem",
  fields: {
    done: false,
    assignedTo: "people/alice.md",
  },
};

export const configuredCardLayout: NonNullable<ViewExecuteResponse["card"]> = {
  eyebrow: { field: "frontmatter.id", label: "ID" },
  title: { field: "title", label: "Title" },
  preview: { field: "path", label: "Path" },
  fields: [{ field: "frontmatter.spec-status", label: "Status" }],
};

export function boardExecution(): ViewExecuteResponse {
  const result = execution();

  return {
    ...result,
    variant: "kanban",
    card: configuredCardLayout,
    board: {
      columnField: "frontmatter.spec-status",
      editable: true,
      columns: [
        {
          key: "planned",
          value: "draft",
          label: "Planned",
          tone: "neutral",
          count: 3,
          rowStart: 0,
          rowEnd: 1,
        },
        {
          key: "empty",
          value: "",
          label: "(empty)",
          tone: "muted",
          count: 0,
          rowStart: 1,
          rowEnd: 1,
        },
        {
          key: "active",
          value: "active",
          label: "Active",
          tone: "progress",
          count: 1,
          rowStart: 1,
          rowEnd: 2,
          collapsedByDefault: true,
        },
      ],
    },
  };
}

export function rendererProps(
  overrides: Partial<ComponentProps<typeof ConfiguredViewTable>> = {},
): ComponentProps<typeof ConfiguredViewTable> {
  const result = overrides.execution ?? boardExecution();

  return {
    execution: result,
    rows: result.rows,
    columns: result.columns,
    capabilities: result.capabilities ?? [],
    profile: result.profile,
    state: { page: { offset: 0, first: 25 } },
    viewID: result.view.id,
    loading: false,
    onOpenRow: () => {},
    onSort: () => {},
    ...overrides,
  };
}
