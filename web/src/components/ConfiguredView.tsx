import { type ReactNode, useCallback, useLayoutEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";

import { isString } from "../api/parse";
import type {
  OntologyEditOp,
  OntologyEditSessionResponse,
  ValidationScope,
  ViewCatalogEntry,
  ViewExecuteRequest,
  ViewExecuteResponse,
  ViewSaveResponse,
  ViewTableColumn,
  ViewTableRow,
} from "../api/types";
import type { ViewContext } from "../views/context";
import { nativePreferenceScope } from "../viewPreferences/native";
import type { OpenMode } from "./useNoteTabs";
import { recordCount } from "./collectionRows";
import { rowsWithStagedValues } from "./ConfiguredTableCellHelpers";
import { BoardDensityControl, defaultBoardDensity } from "./BoardDensityControl";
import { ConfiguredViewBoard } from "./ConfiguredViewBoard";
import { ConfiguredViewCards } from "./ConfiguredViewCards";
import { ConfiguredViewAbout, ConfiguredViewEmpty, SHORT_LIST } from "./ConfiguredViewEmpty";
import { ConfiguredViewFacets } from "./ConfiguredViewFacets";
import { useViewHeaderSlots } from "./ConfiguredViewHeader";
import {
  activeViewVariant,
  availableViewColumns,
  configuredColumns,
  filterPresets,
  stagedChangeCount,
} from "./ConfiguredViewModel";
import { ConfiguredViewTable } from "./ConfiguredViewTable";
import { DiagnosticRegion } from "../diagnostics/DiagnosticRegion";
import { SaveViewAction, saveViewProps } from "./ConfiguredViewSave";
import { ConfiguredViewFoot, ViewErrorStatus } from "./ConfiguredViewStatus";
import { effectiveSort, nextSort } from "./ConfiguredViewTableModel";
import { ConfiguredViewToolbar } from "./ConfiguredViewToolbar";
import { Empty, Ledger } from "./ledger";
import { useTypeColor } from "./CollectionMark";
import { recordsNamed, useTypeLabel, viewDisplayName } from "./typeLabels";
import type { RecordLocation } from "./useCollectionSelection";
import { growingWindow } from "./useScrollLoading";
import { useViewLayout } from "./useViewLayout";
import { ViewPreferencesStatus } from "./ViewPreferencesStatus";

const EMPTY_CAPABILITIES: NonNullable<ViewExecuteResponse["capabilities"]> = [];

const EMPTY_ROWS: ViewTableRow[] = [];

const NO_FILTERS: NonNullable<ViewExecuteRequest["filters"]> = [];

export type ViewErrorInfo = {
  message: string;
  status?: number;
  code?: string;
  details?: unknown;
};

export type ConfiguredViewProps = {
  view: ViewCatalogEntry;
  execution: ViewExecuteResponse | null;
  loading: boolean;
  error: string | ViewErrorInfo | null;
  state: ViewExecuteRequest;
  onStateChange: (state: ViewExecuteRequest) => void;
  onRefresh: () => void;
  onOpenRow: (row: ViewTableRow, mode?: OpenMode) => void;
  editSession?: OntologyEditSessionResponse | null;
  vaultKey?: string | null;
  onStageOps?: (ops: OntologyEditOp[]) => Promise<void> | undefined;
  /** Starts an edit session; Display offers it while none is open. */
  onStartEditing?: () => void;
  issueCounts?: ReadonlyMap<string, number>;
  onOpenIssues?: (scope: ValidationScope) => void;
  /** Staged edits the server rows do not reflect yet, even when nothing is loading. */
  stagedEditsPending?: boolean;
  /** Only the active view answers a citation. */
  active?: boolean;
  /** Where the open record is kept, such as the page's URL; without it the view keeps it. */
  location?: RecordLocation;
  /** Called after Save writes the view; a generated view comes back under a new id. */
  onViewSaved?: (response: ViewSaveResponse) => Promise<void> | void;
  /** The invocation whose personal preferences this view remembers; none keeps them per mount. */
  context?: ViewContext;
  /** Separates intentionally independent mounts of one view in one context. */
  preferenceSlot?: string;
  /** A status line above the rows, such as why only some records show. */
  notice?: ReactNode;
  /** Says why the record the address names is not open. */
  linkNotice?: ReactNode;
};

/**
 * The page's handlers under one identity. Each move to another record changes
 * the address and draws the page again, and its rows must not follow.
 */
function useStableHandlers(
  handlers: Pick<ConfiguredViewProps, "onOpenRow" | "onStageOps" | "onOpenIssues">,
) {
  const latest = useRef(handlers);

  useLayoutEffect(() => {
    latest.current = handlers;
  });

  const [stages, opensIssues] = [Boolean(handlers.onStageOps), Boolean(handlers.onOpenIssues)];

  return useMemo<typeof handlers>(
    () => ({
      onOpenRow: (...args) => latest.current.onOpenRow(...args),
      onStageOps: stages ? (ops) => latest.current.onStageOps?.(ops) : undefined,
      onOpenIssues: opensIssues ? (scope) => latest.current.onOpenIssues?.(scope) : undefined,
    }),
    [opensIssues, stages],
  );
}

export function ConfiguredView({
  view,
  execution,
  loading,
  error,
  state,
  onStateChange,
  onRefresh,
  onOpenRow,
  editSession,
  vaultKey,
  onStageOps,
  onStartEditing,
  issueCounts,
  onOpenIssues,
  stagedEditsPending = false,
  active = true,
  onViewSaved,
  notice,
  linkNotice,
  context,
  preferenceSlot,
  location,
}: ConfiguredViewProps) {
  const preferenceScope = nativePreferenceScope(view, context, preferenceSlot);

  const defaultColumns = useMemo(
    () => configuredColumns(view, execution, issueCounts),
    [execution, issueCounts, view],
  );

  const capabilities = execution?.capabilities ?? EMPTY_CAPABILITIES;

  const columns = useMemo(
    () => availableViewColumns(defaultColumns, capabilities),
    [capabilities, defaultColumns],
  );

  // An authored card can name an inline field, which the columns never offer. A compact board
  // leaves it off its cards, so the open record has to list it.
  const card = execution?.card;

  const recordColumns = useMemo(() => {
    if (!card) return columns;
    const named = [...card.fields, ...(card.preview ? [card.preview] : [])];

    return availableViewColumns([...defaultColumns, ...named], capabilities);
  }, [capabilities, card, columns, defaultColumns]);

  const layout = useViewLayout(
    view,
    vaultKey ?? null,
    execution,
    defaultColumns,
    columns,
    state.filters,
    context,
    preferenceSlot,
  );

  const { visibleFields, emptyFields, repeatedFields, density } = layout;

  const [saveActive, setSaveActive] = useState(false);
  const headerSlots = useViewHeaderSlots();
  const typeLabel = useTypeLabel();
  const typeColor = useTypeColor();
  const title = viewDisplayName(view, typeLabel);
  const activeVariant = activeViewVariant(view, state.variant, execution?.variant);
  const presets = filterPresets(view);
  const viewError = normalizeViewError(error);
  const filters = state.filters ?? view.defaults.filters ?? NO_FILTERS;

  const profile = execution?.profile;
  const stats = execution?.stats;
  const groupField = execution?.state.group?.field;
  const summaryField = profile?.summaryField;

  const updateState = useCallback(
    (patch: ViewExecuteRequest) => {
      onStateChange({ ...state, ...patch, page: { ...state.page, ...patch.page } });
    },
    [onStateChange, state],
  );

  const resetPage = useCallback(
    (patch: ViewExecuteRequest) => {
      // ponytail: keeps a scroll-grown page size; reset it here if refetching large windows hurts.
      updateState({ ...patch, page: { ...state.page, offset: 0 } });
    },
    [state.page, updateState],
  );

  // Server rows already reflect acknowledged edits; bridge only the gap until they do.
  const showStagedEdits = loading || stagedEditsPending;

  const stagedRows = useMemo(() => {
    const rows = execution?.rows ?? EMPTY_ROWS;

    return showStagedEdits ? rowsWithStagedValues(rows, capabilities, editSession) : rows;
  }, [capabilities, editSession, execution?.rows, showStagedEdits]);

  const rendererExecution = useMemo(() => {
    if (!execution || stagedRows === execution.rows) return execution;

    return { ...execution, rows: stagedRows };
  }, [execution, stagedRows]);

  const visibleKey = visibleFields.join("\n");

  const visibleColumns = useMemo(() => {
    const shown = new Set(visibleKey.split("\n"));

    return columns.filter((column) => shown.has(column.field));
  }, [columns, visibleKey]);

  const handlers = useStableHandlers({ onOpenRow, onStageOps, onOpenIssues });
  const stagedCount = stagedChangeCount(execution?.rows ?? [], editSession);
  const pageInfo = execution?.pageInfo;

  const { loadMore, loadingMore } = growingWindow(true, state, pageInfo, loading, (page) =>
    updateState({ page }),
  );

  const source = view.source;
  const typeName = source.type || source.interface;
  const plural = typeName ? recordsNamed(typeName, typeLabel) : title.toLowerCase();

  const rendererProps = rendererExecution
    ? {
        execution: rendererExecution,
        rows: stagedRows,
        columns: visibleColumns,
        allColumns: recordColumns,
        capabilities,
        state,
        viewID: view.id,
        label: title,
        loading: loading && !loadingMore,
        showStagedEdits,
        editSession,
        vaultKey,
        ...handlers,
        issueCounts,
        onSort: (column: ViewTableColumn, additive = false) =>
          resetPage({
            sort: nextSort(effectiveSort(state, rendererExecution.state), column.field, additive),
          }),
        profile,
        density,
        boardDensity: layout.boardDensityChoice ?? undefined,
        onLoadMore: loadMore,
        columnWidths: layout.columnWidths ?? undefined,
        onColumnWidthsChange: layout.setColumnWidths,
        active,
        preferenceScope,
        location,
      }
    : null;

  const defaultFields = defaultColumns
    .map((column) => column.field)
    .filter((field) => field !== "validationIssues");

  const save = saveViewProps({
    view,
    execution,
    state,
    variant: activeVariant,
    densityChoice: layout.densityChoice,
    columns,
    defaultFields,
    chosenFields: layout.chosenFields,
    vaultKey: vaultKey ?? null,
    preferenceScope,
    onViewSaved,
  });

  const preferencesStatus = (part: "status" | "reset") => (
    <ViewPreferencesStatus
      scope={preferenceScope}
      vaultKey={vaultKey}
      validationError={layout.preferences.error}
      part={part}
    />
  );

  // The tools fill the page header's slot, or keep a row of their own where
  // the page has no header.
  const placeTools = (tools: ReactNode) =>
    headerSlots ? (
      headerSlots.tools && createPortal(tools, headerSlots.tools)
    ) : (
      <div className="configured-view__toolbar">{tools}</div>
    );

  // A list grouped by several links repeats a record; the count does not.
  const shownRecords = recordCount(execution?.rows ?? EMPTY_ROWS);
  const total = execution ? (pageInfo?.records ?? pageInfo?.total ?? shownRecords) : undefined;

  const searched = state.search || execution?.state.search;

  const narrowed = Boolean(notice || searched || state.filters?.length || state.filterPreset);

  const viewActions = (
    <>
      {activeVariant === "kanban" && (
        <BoardDensityControl
          density={layout.boardDensityChoice ?? defaultBoardDensity(execution?.board)}
          onChange={layout.setBoardDensity}
        />
      )}
      <SaveViewAction {...save} onActiveChange={setSaveActive} />
      <button
        type="button"
        className="configured-view__refresh"
        aria-label="Refresh view"
        title="Refresh view"
        onClick={onRefresh}
        disabled={loading}
      >
        ↻
      </button>
    </>
  );

  return (
    <section
      className="configured-view"
      data-cite-view-id={view.id}
      data-cite-view-title={title}
      data-cite-view-state={JSON.stringify({
        variant: execution?.variant,
        search: execution?.state.search,
        filters: execution?.state.filters,
        filterPreset: execution?.state.filterPreset,
        inputs: execution?.state.inputs,
        group: execution?.state.group,
        sort: execution?.state.sort,
        context,
      })}
      aria-label={`${title} view`}
      aria-busy={loading}
    >
      {headerSlots?.count && total !== undefined && createPortal(String(total), headerSlots.count)}

      <ConfiguredViewToolbar
        state={state}
        filters={filters}
        capabilities={capabilities}
        columns={columns}
        visibleFields={visibleFields}
        activeVariant={activeVariant}
        boardColumnField={execution?.board?.columnField}
        boardLaneField={execution?.board?.laneField}
        profile={execution?.profile}
        // A saved "no grouping" reads as Group: None.
        executedGroupField={groupField === "none" ? "" : groupField}
        sort={execution ? effectiveSort(state, execution.state) : (state.sort ?? [])}
        onToggleColumn={layout.toggleColumn}
        emptyFields={emptyFields}
        repeatedFields={repeatedFields}
        density={summaryField ? density : undefined}
        onDensityChange={layout.setDensity}
        onResetPage={resetPage}
        viewActions={viewActions}
        onStartEditing={onStartEditing}
        reset={preferencesStatus("reset")}
        optionsDirty={save.dirty}
        optionsPinned={saveActive}
        presets={presets}
        quickFilters={
          stats && (
            <ConfiguredViewFacets
              // Remembered facet values belong to one view's collection.
              key={view.id}
              stats={stats}
              profile={profile}
              capabilities={capabilities}
              filters={filters}
              executedFilters={execution?.state.filters}
              onFiltersChange={(next) => resetPage({ filters: next })}
            />
          )
        }
        status={preferencesStatus("status")}
        active={active}
        placeTools={placeTools}
      />

      {notice && (
        <div className="configured-view__status" role="status">
          {notice}
        </div>
      )}
      {linkNotice}

      {viewError ? (
        <ViewErrorStatus error={viewError} what={plural} onRetry={onRefresh} />
      ) : !rendererProps ? (
        <Ledger
          label={title}
          what={plural}
          columns={[{}]}
          status={loading ? { status: "loading" } : undefined}
        />
      ) : stagedRows.length > 0 ? (
        activeVariant === "kanban" ? (
          <ConfiguredViewBoard {...rendererProps} />
        ) : activeVariant === "card" ? (
          <ConfiguredViewCards {...rendererProps} />
        ) : (
          <DiagnosticRegion name="view-table">
            <ConfiguredViewTable
              {...rendererProps}
              about={
                typeName &&
                stagedRows.length <= SHORT_LIST &&
                !narrowed &&
                !execution?.state.filters?.length &&
                !execution?.pageInfo.hasMore && (
                  <ConfiguredViewAbout typeName={typeName} session={editSession} />
                )
              }
            />
          </DiagnosticRegion>
        )
      ) : narrowed ? (
        <Ledger label={title} columns={[{}]}>
          <Empty title={`No ${plural} match${searched ? ` “${searched}”` : ""}`}>
            <button
              type="button"
              className="rz-text-button"
              onClick={() => resetPage({ search: "", filters: [], filterPreset: "" })}
            >
              Clear search and filters
            </button>
          </Empty>
        </Ledger>
      ) : typeName && !execution?.state.filters?.length ? (
        <ConfiguredViewEmpty typeName={typeName} session={editSession} typeColor={typeColor} />
      ) : (
        <Ledger label={title} columns={[{}]}>
          <Empty title="Nothing to show">
            {view.description || `This view lists only some ${plural}, and none fit it now.`}
          </Empty>
        </Ledger>
      )}

      {execution && (
        <>
          <p role="status" className="sr-only">
            {recordsLabel(shownRecords, total ?? shownRecords)}
          </p>
          <ConfiguredViewFoot
            warnings={execution.warnings}
            stagedCount={stagedCount}
            loadingMore={loadingMore}
          />
        </>
      )}
    </section>
  );
}

/** "29 records", or "200 of 2398 records" while more are on their way. */
function recordsLabel(shown: number, total: number) {
  const noun = total === 1 ? "record" : "records";

  return shown < total ? `${shown} of ${total} ${noun}` : `${total} ${noun}`;
}

function normalizeViewError(error: string | ViewErrorInfo | null): ViewErrorInfo | null {
  if (!error) return null;

  return isString(error) ? { message: error } : error;
}
