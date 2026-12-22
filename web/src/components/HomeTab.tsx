import { useQuery } from "@tanstack/react-query";
import { isJsonObject } from "../api/parse";
import { memo, useMemo, useRef } from "react";
import { getStatus } from "../api/client";
import { queryKeys } from "../api/queryKeys";
import type {
  OntologySummaryResponse,
  OntologyEditOp,
  OntologyEditSessionResponse,
  ViewChoice,
  ViewTarget,
} from "../api/types";
import { changeSummary } from "../staging/stagedState";
import type { EditReadLifecycle } from "../staging/stagedQuery";
import { BuiltinOverview } from "../views/BuiltinOverview";
import {
  ViewHost,
  ViewPreferenceReset,
  type ViewRuntimeProps,
  type ViewServices,
} from "../views/ViewHost";
import { ViewSelector } from "../views/ViewSelector";
import { WorkspaceHome, vaultTitle } from "./WorkspaceHome";
import { recordFromViewParams } from "../views/recordLocation";
import { isCollectionChoice, resolveViewChoice, useViewSelection } from "../views/useViewSelection";
import type { ViewContext } from "../views/context";
import { useTypeLabel } from "./typeLabels";
import type { OpenMode } from "./useNoteTabs";
import { isNarrow } from "./ledger/ledgerKeys";
import { NotesIssuesHome } from "./NotesIssuesHome";
import { NotesModifiedHome } from "./NotesModifiedHome";
import {
  isPseudoType,
  type NotesLocation,
  type ProblemsTarget,
  PSEUDO_TYPE_ISSUES,
  PSEUDO_TYPE_MODIFIED,
} from "./notesRoute";
import { useViewHeaderSlotRefs, ViewHeaderSlotsProvider } from "./ConfiguredViewHeader";
import { TypeWorkspaceHeader } from "./TypeWorkspaceHeader";
import {
  summaryCountsKnown,
  useOntologySummaryQuery,
  useOntologyTypeMetadataQuery,
  useOntologyTypeQuery,
  useValidationQuery,
  useViewCatalogQuery,
} from "./useNotesQueries";
import { useValidationRepair } from "./useValidationRepair";
import { useValidationScopeSummaries, validationScopeKey } from "./useValidationScopeSummaries";

type Props = {
  active?: boolean;
  summary: OntologySummaryResponse | null;
  selection: NotesLocation["selection"];
  selectedType: string | null;
  location: NotesLocation;
  editSession: {
    session: OntologyEditSessionResponse | null;
    readLifecycle?: EditReadLifecycle;
    replaceOps: (ops: OntologyEditOp[]) => Promise<void>;
    vaultKey?: string | null;
    busy?: boolean;
    unacknowledged?: boolean;
    onStartEditing?: () => void;
  };
  onOpenNote: (path: string, mode?: OpenMode) => void;
  onSelectCollection: (typeName: string) => void;
  onSelectGroup?: (group: string) => void;
  onOpenIssues?: (scope?: ProblemsTarget) => void;
  onSelectIssue?: (issueKey: string | null, options: { replace: boolean }) => void;
  onStageOps: (ops: OntologyEditOp[]) => Promise<void>;
  /** Shows a layout, with the record the last one had open when both can show it. */
  onPresentation?: (id: string | null, record: string | null) => void;
  onOpenNode?: ViewServices["onOpenNode"];
  onOpenView?: ViewServices["onOpenView"];
  onOpenSearch?: ViewServices["onOpenSearch"];
  /** Reports whether a type or interface collection view (not Overview) is showing. */
};

const OVERVIEW: ViewChoice = { id: "builtin:overview", name: "Overview", renderer: "overview" };

// A group's built-in navigation list, offered only while the catalog cannot load.
const TYPES: ViewChoice = { ...OVERVIEW, name: "Types" };

// All notes' native Home, which needs no view catalog.
const HOME: ViewChoice = { id: "builtin:home", name: "Home", renderer: "home" };

/** The view a home tab last drew, enough to draw it again. */
type HeldView = Pick<ViewRuntimeProps, "choice" | "definition" | "context" | "configuration">;

const RENDERERS = { home: WorkspaceHome, overview: BuiltinOverview };

export const HomeTab = memo(function HomeTab({
  active = true,
  summary: providedSummary,
  selectedType,
  selection,
  location,
  editSession,
  onOpenNote,
  onSelectCollection,
  onSelectGroup,
  onOpenIssues,
  onSelectIssue,
  onStageOps,
  onPresentation,
  onOpenNode,
  onOpenView,
  onOpenSearch,
}: Props) {
  const summaryQuery = useOntologySummaryQuery(active);
  const summary = providedSummary ?? summaryQuery.data ?? null;
  const group = selection.kind === "group" ? selection.group : null;
  const realType = selectedType && !isPseudoType(selectedType) ? selectedType : null;
  const kind = summary?.interfaces?.some((item) => item.name === realType) ? "interface" : "type";

  const context: ViewContext = group
    ? { kind: "group", group }
    : realType
      ? kind === "interface"
        ? { kind: "interface", interface: realType }
        : { kind: "type", type: realType }
      : { kind: "workspace" };

  const catalogQuery = useViewCatalogQuery(active);
  const targetKind = group ? "group" : realType ? kind : "workspace";
  const targetName = group ?? realType ?? "";

  const target =
    catalogQuery.data?.targets?.find(
      (target) => target.kind === targetKind && target.name === targetName,
    ) ?? null;

  const builtin = targetKind === "workspace" ? HOME : group ? TYPES : OVERVIEW;

  const fallback: ViewTarget | null = useMemo(
    () =>
      builtin && {
        kind: targetKind,
        name: targetName,
        choices: [builtin],
        defaultChoiceId: builtin.id,
        panel: { kind: "none" },
      },
    [builtin, targetKind, targetName],
  );

  const shownTarget = target ?? fallback;

  // A type URL has a slug before the summary can resolve its name. Mounting
  // Home in that interval would fetch unrelated note bodies.
  const resolvingType = selection.kind === "type" && !summary && !summaryQuery.isError;

  const selectionState = useViewSelection({
    // Until the summary loads, an interface still looks like a type, so wait to
    // fall back (and migrate legacy preferences) until the kind is known.
    target: resolvingType
      ? null
      : (target ?? (catalogQuery.data && (summary || !realType) ? fallback : null)),
    views: catalogQuery.data?.views,
    explicit: location.presentation,
    vaultKey: editSession.vaultKey ?? null,
    onSelect: (id) => {
      // The table, the cards, and the board share an open record. A custom view
      // may read `record` its own way, and on a narrow page the record covers
      // the layout just asked for.
      const keeps =
        isCollectionChoice(choice) &&
        isCollectionChoice(resolveViewChoice(target, id, null, catalogQuery.data?.views)) &&
        !isNarrow(body.current);

      onPresentation?.(id, keeps ? recordFromViewParams(location.viewParams) : null);
    },
  });

  const body = useRef<HTMLDivElement | null>(null);
  const choice = selectionState.choice ?? builtin;
  // Which view was last drawn, kept on screen (with live services) while the
  // next target's views load so moving between targets never blanks the body.
  const shownView = useRef<HeldView | null>(null);
  const collectionView = Boolean(realType) && choice.renderer !== "overview";
  const definition = catalogQuery.data?.views.find((view) => view.id === choice.viewId) ?? null;

  // Overview fetches the full type query itself. Disabled here, the header still
  // reads Overview's cached full result (including notes for meanRelations) without
  // a second mount-time refetch. Non-overview collection views hide stats and fetch
  // only type metadata and counts (`?notes=none`) under a distinct staged key.
  const fullTypeQuery = useOntologyTypeQuery(realType, editSession.session, false);

  const metadataTypeQuery = useOntologyTypeMetadataQuery(
    realType,
    editSession.session,
    active && Boolean(realType) && choice.renderer !== "overview",
  );

  const typeLabel = useTypeLabel();
  const typeQuery = choice.renderer === "overview" ? fullTypeQuery : metadataTypeQuery;

  const validationQuery = useValidationQuery(active);
  const validation = validationQuery.data ?? null;

  const repair = useValidationRepair(
    validation?.snapshot?.generation ?? null,
    validation?.snapshot?.repairPlanFingerprint,
  );

  const openIssues = onOpenIssues ?? (() => onSelectCollection(PSEUDO_TYPE_ISSUES));

  const scopes = useMemo(
    () => (realType ? [{ kind, key: realType } as const] : []),
    [realType, kind],
  );

  const summaries = useValidationScopeSummaries(
    active ? (validation?.snapshot?.generation ?? null) : null,
    scopes,
  );

  const header = useViewHeaderSlotRefs();

  // All notes is titled by its vault; AppShell owns the status read.
  const vaultName = useQuery({ queryKey: queryKeys.status(), queryFn: getStatus, enabled: false })
    .data?.vaultName;

  if (selectedType === PSEUDO_TYPE_ISSUES)
    return (
      <NotesIssuesHome
        validationEnvelope={validation}
        loading={validationQuery.isLoading || validationQuery.isFetching}
        error={validationQuery.isError ? validationQuery.error : null}
        onOpenNote={onOpenNote}
        pendingChangeCount={changeSummary(editSession.session).opCount}
        onReviewChanges={() => onSelectCollection(PSEUDO_TYPE_MODIFIED)}
        onStageOps={onStageOps}
        key={location.issueScope?.kind === "group" ? JSON.stringify(location.issueScope) : "scope"}
        scope={location.issueScope?.kind === "group" ? null : location.issueScope}
        onShowAll={() => openIssues()}
        initialKind={location.issueScope?.kind === "group" ? location.issueScope : null}
        selectedIssueKey={location.issueKey}
        onSelectIssue={onSelectIssue}
        repairController={repair}
      />
    );

  if (selectedType === PSEUDO_TYPE_MODIFIED)
    return (
      <NotesModifiedHome
        session={editSession.session}
        viewParams={location.viewParams}
        active={active}
        onOpenNote={onOpenNote}
        onReplaceOps={(ops) => void editSession.replaceOps(ops).catch(() => undefined)}
      />
    );
  const notes = collectionView ? [] : (fullTypeQuery.data?.notes ?? []);

  const mean = notes.length
    ? Math.round(
        (notes.reduce((sum, note) => sum + (note.relationCount || 0), 0) / notes.length) * 10,
      ) / 10
    : 0;

  const services: ViewServices = {
    ...editSession,
    onOpenNote,
    onSelectCollection,
    onSelectGroup,
    onOpenNode,
    onOpenView,
    onOpenSearch,
    onStageOps,
    onOpenIssues: openIssues,
  };

  const loadingViews =
    (!catalogQuery.data && !catalogQuery.isError) ||
    resolvingType ||
    Boolean(group && !summary && !summaryQuery.isError) ||
    (selectionState.loading && !location.presentation);

  if (!loadingViews)
    shownView.current = {
      choice,
      definition,
      context,
      configuration: isJsonObject(definition?.configuration) ? definition.configuration : undefined,
    };

  const held = shownView.current;

  const view = held && (
    <ViewHost
      view={{ id: held.choice.viewId ?? held.choice.id, name: held.choice.name }}
      context={held.context}
      choice={held.choice}
      definition={held.definition}
      configuration={held.configuration}
      active={active}
      services={services}
      renderers={RENDERERS}
      viewParams={location.viewParams}
    />
  );

  return (
    <ViewHeaderSlotsProvider value={header.slots}>
      <div className={realType || group ? "type-workspace" : "home-workspace"}>
        <div className="home-workspace__header-slot">
          {!summary && summaryQuery.isError && (
            <div className="ontology-home__unavailable" role="alert">
              <span>
                Workspace data is unavailable. {summaryQuery.error.message} Check that the Rhizome
                server is reachable, then retry.
              </span>
              <button type="button" onClick={() => void summaryQuery.refetch()}>
                Retry connection
              </button>
            </div>
          )}
          {/* All notes draws its header at once; its count fills in on the same line. */}
          {(realType || group || summary || !summaryQuery.isError) && (
            <TypeWorkspaceHeader
              typeName={realType ?? ""}
              label={
                group ??
                (realType
                  ? (typeQuery.data?.type?.pluralLabel ?? typeLabel(realType, true))
                  : vaultTitle(vaultName))
              }
              eyebrow={
                group
                  ? "Display group"
                  : realType
                    ? kind === "interface"
                      ? "Interface"
                      : "Type"
                    : ""
              }
              description={realType ? typeQuery.data?.type?.description : null}
              totalNotes={
                realType
                  ? (typeQuery.data?.count ?? null)
                  : // Home fills the count slot itself, with its folder count when it shows folders.
                    !group && summaryCountsKnown(summary) && choice.renderer !== "home"
                    ? (summary?.totalNotes ?? null)
                    : null
              }
              meanRelations={group || collectionView || !fullTypeQuery.data ? null : mean}
              issueCount={
                realType
                  ? summaries.summaries.get(validationScopeKey({ kind, key: realType }))?.issueCount
                  : undefined
              }
              validationHealth={validation?.health}
              onOpenIssues={() => openIssues(realType ? { kind, key: realType } : undefined)}
              showStats={Boolean(realType) && !collectionView}
              countRef={header.countRef}
              toolsRef={header.toolsRef}
              subtitleRef={header.subtitleRef}
              tabToolsRef={header.tabToolsRef}
              viewSelector={
                shownTarget && (
                  <ViewSelector
                    target={shownTarget}
                    selectedId={choice.id}
                    onSelect={selectionState.select}
                    status={selectionState}
                    trailing={
                      // The fallback choice shows while the selection loads; read
                      // preferences only for the view that will actually show.
                      !selectionState.loading && (
                        <ViewPreferenceReset
                          choice={choice}
                          definition={definition}
                          context={context}
                          vaultKey={services.vaultKey}
                        />
                      )
                    }
                  />
                )
              }
            />
          )}
        </div>
        <div className="home-workspace__body" ref={body} aria-busy={loadingViews || undefined}>
          {loadingViews
            ? view || (
                <p role="status" className="delayed-status">
                  Loading views…
                </p>
              )
            : view}
          {Boolean(catalogQuery.data?.issues?.length) && (
            <details className="configured-view__status configured-view__status--error">
              <summary>View configuration issues</summary>
              <ul>
                {catalogQuery.data?.issues?.map((issue, index) => (
                  <li key={`${issue.path}:${issue.code}:${index}`}>
                    {issue.view ? `${issue.view}: ` : ""}
                    {issue.message}
                  </li>
                ))}
              </ul>
            </details>
          )}
          {catalogQuery.isError && (
            <p role="alert">
              View configuration could not be loaded. {builtin.name} remains available.
            </p>
          )}
        </div>
      </div>
    </ViewHeaderSlotsProvider>
  );
});
