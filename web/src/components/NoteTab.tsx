import type { ProblemsTarget } from "./notesRoute";
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useState } from "react";
import type { EditReadLifecycle } from "../staging/stagedQuery";

import { publicWorkspaceRef } from "../api/client";
import { isString } from "../api/parse";
import type {
  NodeRef,
  NodeWorkspace,
  OntologyEditOp,
  OntologyEditSessionResponse,
  StructuralNode,
  ValidationHealth,
  ViewCatalog,
  ViewTarget,
} from "../api/types";
import type { NoteTabContext } from "./noteTabContext";
import { readableTitle } from "../lib/labels";
import { publicTypeName } from "../lib/typeNames";
import { noteTabID } from "./noteTabIdentity";
import { NodePresentationHost } from "./NodePresentationHost";
import { ViewSelector } from "../views/ViewSelector";
import { useViewSelection } from "../views/useViewSelection";
import { type OpenNodeOptions, type ViewContext } from "../views/context";
import { ViewPreferenceReset, type ViewServices } from "../views/ViewHost";
import { flushEditors } from "./editing/editorFlush";
import { noteCitationRoute } from "./citations/noteCitationRoute";
import type { RecordNote } from "./NoteRecordPage";
import type { Crumb } from "./NodePath";
import { IndexingNote } from "./IndexingCover";
import { OntologyNotePane } from "./OntologyNotePane";
import { setPaneViewPage } from "./shellPanes";
import { buildNoteWebHref, normalizeNotePath } from "../lib/content";
import { joinNoteTarget, splitNoteTarget } from "../lib/noteTarget";
import type { NoteTab as NoteTabModel, OpenMode } from "./useNoteTabs";
import { targetRefForNode, useNodeIdentity, usePaneStack } from "./usePaneStack";
import type { Target } from "./paneStackMachine";
import { parseIssueTarget } from "./validation/issueNavigation";

type OpenTarget = "current" | "stack" | "beside";

/** A record locator anchor is an opaque digest, never a readable crumb. */
function crumbAnchor(anchor: string | null): string {
  return anchor && !/^record(-pos)?:/.test(anchor) ? anchor : "";
}

/** The name a crumb falls back to: its anchor, else its file name without the extension. */
function crumbStem(anchor: string | null, path: string | null): string {
  return (
    crumbAnchor(anchor) ||
    path
      ?.split("/")
      .at(-1)
      ?.replace(/\.[^.]+$/, "") ||
    ""
  );
}

// Memoized so a retained tab skips shell renders whose props it does not read.
export const NoteTab = memo(function NoteTab({
  tab,
  active,
  bodyResident = true,
  anchor,
  editSession,
  readLifecycle,
  savedWorkspaces,
  editing,
  infoPaneOpen = false,
  onOpen,
  onTitle,
  onFocusedTarget,
  registerContext,
  onStageOps,
  vaultKey = null,
  validationIssueCount,
  validationHealth,
  onOpenIssues: openIssues,
  onSelectIssues,
  onSelectCollection,
  views,
  viewsLoading = false,
  schemaPresent,
  onPresentation,
  onOpenNode: openCanonicalNode,
  onStartEditing,
  onOpenView,
  onOpenSearch,
}: {
  tab: NoteTabModel;
  active: boolean;
  bodyResident?: boolean;
  anchor: string | null;
  editSession: OntologyEditSessionResponse | null;
  readLifecycle?: EditReadLifecycle;
  /** Workspaces the last save returned; see usePaneStack. */
  savedWorkspaces?: NodeWorkspace[];
  editing: boolean;
  infoPaneOpen?: boolean;
  onOpen: (target: string, mode: OpenMode) => void;
  onTitle: (tabId: string, title: string) => void;
  onFocusedTarget?: (tabId: string, target: string, requestedTarget: string) => void;
  registerContext: (tabId: string, context: NoteTabContext | null) => void;
  onStageOps: (ops: OntologyEditOp[]) => Promise<void>;
  vaultKey?: string | null;
  validationIssueCount?: number;
  validationHealth?: ValidationHealth;
  onOpenIssues?: () => void;
  /** Opens issues for a scope a presentation names; without one, the note's own issues. */
  onSelectIssues?: (scope: ProblemsTarget) => void;
  onSelectCollection?: (typeName: string) => void;
  onOpenNode?: (
    ref: NodeRef,
    options: OpenNodeOptions & { replace?: boolean; push?: boolean; title?: string },
  ) => void;
  /** Turns editing on; absent while it is on. */
  onStartEditing?: () => void;
  onOpenView?: (id: string, context: ViewContext) => void;
  onOpenSearch?: ViewServices["onOpenSearch"];
  views?: ViewCatalog;
  viewsLoading?: boolean;
  schemaPresent?: boolean;
  onPresentation?: (tabId: string, presentation: string | null) => void;
}) {
  // Without an explicit handler, a note's issue count opens that note's issues.
  const onOpenIssues = useMemo(
    () =>
      openIssues ??
      (onSelectIssues ? () => onSelectIssues({ kind: "note", key: tab.path }) : undefined),
    [onSelectIssues, openIssues, tab.path],
  );

  const fragment = active ? anchor : (tab.fragment ?? null);
  const issueTarget = useMemo(() => parseIssueTarget(fragment), [fragment]);

  const targetFragment = issueTarget?.nodeId
    ? `node:${issueTarget.nodeId}`
    : issueTarget
      ? null
      : fragment;

  const requestedTarget = joinNoteTarget({
    path: tab.path,
    query: tab.query,
    fragment: targetFragment,
  });

  const requestedNodeRef = useMemo<NodeRef | null>(() => {
    if (issueTarget || (!tab.nodeRef && !tab.nodeId && !tab.nodeKind && !tab.structural))
      return null;

    return {
      ...tab.nodeRef,
      notePath: tab.path,
      kind: tab.nodeKind || tab.nodeRef?.kind || "NOTE",
      fragment: targetFragment || undefined,
      nodeId: tab.nodeId || tab.nodeRef?.nodeId || undefined,
      structuralFingerprint: tab.structural || tab.nodeRef?.structuralFingerprint || undefined,
    };
  }, [
    issueTarget,
    tab.nodeId,
    tab.nodeKind,
    tab.nodeRef,
    tab.path,
    tab.structural,
    targetFragment,
  ]);

  // The pane the URL names; null for the bare note.
  const urlTarget =
    !fragment && (!requestedNodeRef || requestedNodeRef.kind === "NOTE")
      ? null
      : requestedNodeRef || requestedTarget;

  const rootTarget = useMemo<Target>(
    () => (tab.path.includes("#") ? { notePath: tab.path, kind: "NOTE" } : tab.path),
    [tab.path],
  );

  const identityTarget = useMemo<Target>(
    () =>
      urlTarget
        ? isString(urlTarget) && tab.path.includes("#")
          ? { notePath: tab.path, kind: "SECTION", fragment: targetFragment || undefined }
          : urlTarget
        : rootTarget,
    [rootTarget, tab.path, targetFragment, urlTarget],
  );

  const hasCustomNodeViews = useMemo(
    () =>
      Boolean(
        views?.targets?.some(
          (entry) =>
            entry.kind === "node" && entry.choices.some((choice) => choice.renderer === "custom"),
        ),
      ),
    [views],
  );

  const knownTypeHasCustomChoice = useMemo(() => {
    if (!views || !tab.nodeRef?.typeName) return true;
    const typeName = publicTypeName(tab.nodeRef.typeName);

    const configured = views.targets?.find(
      (entry) => entry.kind === "node" && entry.name === typeName,
    );

    return Boolean(configured?.choices.some((choice) => choice.renderer === "custom"));
  }, [tab.nodeRef?.typeName, views]);

  const [fullWorkspaceRequested, setFullWorkspaceRequested] = useState(false);

  const canUseIdentity =
    schemaPresent !== false &&
    !editing &&
    !infoPaneOpen &&
    !issueTarget &&
    tab.presentation !== "builtin:read" &&
    tab.presentation !== "builtin:source" &&
    (views ? hasCustomNodeViews && knownTypeHasCustomChoice : viewsLoading);

  const awaitingCatalog = active && !fullWorkspaceRequested && canUseIdentity && !views;
  const shouldLoadIdentity = active && !fullWorkspaceRequested && canUseIdentity && Boolean(views);

  const identity = useNodeIdentity(
    editSession,
    savedWorkspaces,
    identityTarget,
    shouldLoadIdentity,
  );

  const identityPane = identity.pane;
  const identityWorkspace = identityPane?.workspace ?? null;
  const identityDeleted = identity.deleted && identity.matchesTarget;

  const identityTypeHasCustomChoice = useMemo(() => {
    if (!identityWorkspace || !views) return false;
    const typeName = publicTypeName(identityWorkspace.node.resolvedType);

    const configured = views.targets?.find(
      (entry) => entry.kind === "node" && entry.name === typeName,
    );

    return Boolean(configured?.choices.some((choice) => choice.renderer === "custom"));
  }, [identityWorkspace, views]);

  const identityAwaiting =
    awaitingCatalog ||
    (shouldLoadIdentity &&
      !identityDeleted &&
      !identity.missingChild &&
      !identity.schemaUnavailable &&
      (!identityPane || identityPane.loading));

  const identityNeedsItemSource = Boolean(
    identityWorkspace &&
    !identityWorkspace.capabilities.readOnlyReason &&
    identityWorkspace.nodeLocator?.status === "requires_fix" &&
    identityWorkspace.nodeLocator.fixActions?.some((action) =>
      /#item-\d+$/.test(action.ref.nodeId ?? ""),
    ),
  );

  const needsFullWorkspace =
    !identityDeleted &&
    (fullWorkspaceRequested ||
      !canUseIdentity ||
      identity.missingChild ||
      identity.schemaUnavailable ||
      (!identityAwaiting &&
        Boolean(identityWorkspace) &&
        (!identityTypeHasCustomChoice || identityNeedsItemSource)));

  const [retainedRelocation, setRetainedRelocation] = useState<{
    forRequest: string;
    ref: NodeRef;
  } | null>(null);

  const liveRelocatedRef =
    identity.matchesTarget &&
    identityWorkspace &&
    publicWorkspaceRef(identityWorkspace.node.ref) !== requestedTarget
      ? identityWorkspace.node.ref
      : null;

  const relocatedRef =
    liveRelocatedRef ??
    (retainedRelocation?.forRequest === requestedTarget ? retainedRelocation.ref : null);

  const hydrationRootPath = relocatedRef?.notePath || tab.path;

  const hydrationRootTarget = useMemo<Target>(
    () =>
      hydrationRootPath.includes("#")
        ? { notePath: hydrationRootPath, kind: "NOTE" }
        : hydrationRootPath,
    [hydrationRootPath],
  );

  const hydrationUrlTarget = relocatedRef
    ? relocatedRef.kind === "NOTE"
      ? null
      : relocatedRef
    : urlTarget;

  // The stack follows the URL the tab names now, after every render that
  // changes it or the stack, once the root can take it.
  const { paneStack, openRootPane, closePaneAt, retryPane } = usePaneStack(
    editSession,
    savedWorkspaces,
    needsFullWorkspace ? hydrationUrlTarget : null,
  );

  const [issueFallback, setIssueFallback] = useState(false);
  const rootWorkspace = paneStack[0]?.workspace;

  useEffect(() => {
    if (!active || !needsFullWorkspace) return;
    void openRootPane(hydrationRootTarget);
  }, [active, hydrationRootTarget, needsFullWorkspace, openRootPane]);

  // Discard any pending or failed hydration if the tab returns to identity mode
  // (for example, node.deleted arrives mid-hydration or Info closes on failure).
  useEffect(() => {
    if (!needsFullWorkspace && paneStack.length > 0) closePaneAt(0);
  }, [closePaneAt, needsFullWorkspace, paneStack.length]);

  useEffect(() => setIssueFallback(false), [issueTarget]);

  const rootTitle =
    rootWorkspace?.node.ref.kind === "NOTE"
      ? rootWorkspace.content?.title
      : (identityWorkspace?.node.parentTitle ??
        (identityWorkspace?.node.ref.kind === "NOTE"
          ? identityWorkspace.content?.title
          : undefined));

  const currentIndex = Math.max(0, paneStack.length - 1);
  const current = paneStack[currentIndex];
  const rootFailed = Boolean(paneStack[0] && !paneStack[0].loading && paneStack[0].error);

  // While full hydration loads the root before pushing a child pane, keep the
  // already-resolved child identity in focus instead of flashing the root note.
  const hydratingChild =
    needsFullWorkspace &&
    Boolean(hydrationUrlTarget) &&
    identityWorkspace !== null &&
    identityWorkspace.node.ref.kind !== "NOTE" &&
    paneStack.length <= 1 &&
    !rootFailed;

  const fullPane = !needsFullWorkspace || identityDeleted || hydratingChild ? undefined : current;
  const activePane = fullPane ?? identityPane ?? undefined;
  const workspace = fullPane?.workspace ?? identityWorkspace ?? undefined;
  const subjectKind = tab.nodeKind || tab.nodeRef?.kind;

  // Once full workspace hydration has taken over, release the lightweight
  // identity subscription and retain full mode (and any relocated ref) for this tab.
  useEffect(() => {
    if (!needsFullWorkspace || !fullPane?.workspace) return;

    if (!fullWorkspaceRequested) setFullWorkspaceRequested(true);

    if (liveRelocatedRef) {
      setRetainedRelocation({ forRequest: requestedTarget, ref: liveRelocatedRef });
    }

    if (identityPane) identity.clear();
  }, [
    fullPane?.workspace,
    fullWorkspaceRequested,
    identity,
    identityPane,
    liveRelocatedRef,
    needsFullWorkspace,
    requestedTarget,
  ]);

  const isNativeRecord =
    Boolean(workspace?.content.source) ||
    /^record(-pos)?:/.test(workspace?.node.ref.fragment ?? "");

  const tabTitle =
    isNativeRecord && workspace && workspace.node.ref.kind !== "NOTE"
      ? workspace.content.title
      : subjectKind && subjectKind !== "NOTE"
        ? workspace?.node.ref.kind !== "NOTE"
          ? workspace?.content.title
          : undefined
        : rootTitle;

  useEffect(() => {
    if (tabTitle) onTitle(tab.id, tabTitle);
  }, [onTitle, tabTitle, tab.id]);

  const resolvedType = publicTypeName(workspace?.node.resolvedType);

  const nodeContext = useMemo<ViewContext | null>(
    () => (workspace ? { kind: "node", type: resolvedType, ref: workspace.node.ref } : null),
    [resolvedType, workspace],
  );

  // Selection is remembered per concrete node, so it keeps the internal fallback
  // type the public context hides; the server requires a nonempty type.
  const selectionContext = useMemo<ViewContext | undefined>(() => {
    const kind = workspace?.node.ref.kind.toUpperCase();

    const type =
      workspace?.node.ref.typeName?.trim() ||
      workspace?.node.resolvedType?.trim() ||
      (kind === "NOTE" ? "_FallbackNote" : kind === "SECTION" ? "_FallbackSection" : undefined);

    return workspace && type ? { kind: "node", type, ref: workspace.node.ref } : undefined;
  }, [workspace]);

  const target = useMemo<ViewTarget>(() => {
    const configured = views?.targets?.find(
      (entry) => entry.kind === "node" && entry.name === resolvedType,
    );

    const markdown = !workspace?.content.format || workspace.content.format === "markdown";

    return {
      kind: "node",
      name: resolvedType,
      defaultChoiceId: configured?.defaultChoiceId || "builtin:read",
      panel: configured?.panel ?? { kind: "none" },
      choices: (
        configured?.choices ?? [
          { id: "builtin:read", name: "Structure", renderer: "read" },
          { id: "builtin:source", name: "Markdown", renderer: "source" },
        ]
      ).map((choice) =>
        choice.renderer === "read"
          ? { ...choice, name: markdown ? "Structure" : "Preview" }
          : choice.renderer === "source"
            ? { ...choice, name: markdown ? "Markdown" : "Source" }
            : choice,
      ),
    };
  }, [resolvedType, views, workspace?.content.format]);

  const sourceIssue =
    issueTarget?.unit && !issueTarget.nodeId && !issueTarget.field && !issueTarget.relation;

  const [issuePresentation, setIssuePresentation] = useState<{
    target: string;
    id: string | null;
  } | null>(null);

  const selection = useViewSelection({
    target,
    vaultKey,
    subject: workspace ? noteTabID(workspace.node.ref.notePath, workspace.node.ref) : tab.path,
    context: selectionContext,
    explicit: issueTarget
      ? issuePresentation?.target === requestedTarget
        ? issuePresentation.id
        : sourceIssue
          ? "builtin:source"
          : "builtin:read"
      : tab.presentation,
    onSelect: (id) => onPresentation?.(tab.id, id),
  });

  const choice = selection.choice;
  // Content loads regardless; only the presentation waits for a remembered choice.
  const awaitingChoice = selection.loading && !issueTarget && !tab.presentation;

  const viewMode =
    choice?.renderer === "source" ? "source" : choice?.renderer === "custom" ? "custom" : "read";

  // If the settled presentation (default, explicit, or remembered preference)
  // is native (Structure/Preview or Markdown/Source), hydrate the full workspace.
  useEffect(() => {
    if (
      !selection.loading &&
      viewMode !== "custom" &&
      !fullWorkspaceRequested &&
      !identityDeleted &&
      Boolean(identityWorkspace)
    ) {
      setFullWorkspaceRequested(true);
    }
  }, [fullWorkspaceRequested, identityDeleted, identityWorkspace, selection.loading, viewMode]);

  const definition = views?.views.find((view) => view.id === choice?.viewId) ?? null;

  // A record inside a Markdown note reads beside the note's other records.
  const shownKind = workspace?.node.ref.kind ?? subjectKind;

  const recordRoot =
    needsFullWorkspace &&
    shownKind === "EMBEDDED" &&
    rootWorkspace?.node.ref.kind === "NOTE" &&
    !rootWorkspace.content.source &&
    (rootWorkspace.content.format ?? "markdown") === "markdown"
      ? rootWorkspace
      : null;

  const recordNote = useMemo<RecordNote | null>(
    () =>
      recordRoot && {
        workspace: recordRoot,
        requested: requestedNodeRef,
        title: tab.title ?? "",
        onSelect: (ref, title, options) =>
          openCanonicalNode
            ? openCanonicalNode(ref, { ...options, replace: true, title })
            : onOpen(publicWorkspaceRef(ref), "activate"),
        onOpen: (target, beside) => onOpen(target, beside ? "beside" : "activate"),
      },
    [onOpen, openCanonicalNode, recordRoot, requestedNodeRef, tab.title],
  );

  // A view or a record's page takes the full width; the pane stays one click
  // away. Set before paint, so neither lays out beside a pane that then closes.
  const viewPage =
    active && (viewMode === "custom" || (recordNote !== null && viewMode === "read"));

  useLayoutEffect(() => {
    if (!viewPage) return;
    setPaneViewPage(true);

    return () => setPaneViewPage(false);
  }, [viewPage]);
  const [presentationError, setPresentationError] = useState<string | null>(null);

  const changePresentation = async (id: string) => {
    try {
      await flushEditors();
      setPresentationError(null);

      if (issueTarget) setIssuePresentation({ target: requestedTarget, id });

      selection.select(id);
    } catch (error) {
      setPresentationError(
        error instanceof Error ? error.message : "Unable to stage editor changes",
      );
    }
  };

  useEffect(() => {
    if (!issueTarget || !current?.error || paneStack.length <= 1) return;
    setIssueFallback(true);
    closePaneAt(1);
  }, [closePaneAt, current?.error, issueTarget, paneStack.length]);

  useEffect(() => {
    if (!activePane?.resolvedRef || activePane.loading || activePane.error) return;
    const resolvedTarget = publicWorkspaceRef(activePane.resolvedRef);

    // A render that starts a new drill still holds the previous workspace;
    // a relocated identity pane still belongs to the current target.
    const sameTarget =
      activePane.requestedRef === requestedTarget ||
      resolvedTarget === requestedTarget ||
      (!fullPane && identity.matchesTarget);

    if (!sameTarget) return;
    onFocusedTarget?.(tab.id, resolvedTarget, requestedTarget);
  }, [activePane, fullPane, identity.matchesTarget, onFocusedTarget, requestedTarget, tab.id]);

  const openPath = useCallback(
    (target: string, mode: OpenTarget = "stack") => {
      const parsed = splitNoteTarget(target);
      const path = normalizeNotePath(parsed.path || tab.path);
      const normalized = joinNoteTarget({ ...parsed, path });
      onOpen(normalized, mode === "beside" ? "beside" : "activate");
    },
    [onOpen, tab.path],
  );

  const openNode = useCallback(
    (node: StructuralNode) => onOpen(publicWorkspaceRef(targetRefForNode(node)), "activate"),
    [onOpen],
  );

  const handleContextChange = useCallback(
    (context: NoteTabContext | null) => registerContext(tab.id, context),
    [registerContext, tab.id],
  );

  if (!activePane && !workspace)
    return (
      <IndexingNote>
        <div className="ontology-empty" role="status">
          Loading note…
        </div>
      </IndexingNote>
    );

  const fallingBackToFull =
    needsFullWorkspace && !fullPane && (identity.missingChild || identity.schemaUnavailable);

  const awaitingNativeHydration =
    !fullPane &&
    !identityDeleted &&
    Boolean(identityWorkspace) &&
    ((awaitingChoice && viewMode !== "custom") || (!selection.loading && viewMode !== "custom"));

  const effectiveLoading =
    hydratingChild || fallingBackToFull || awaitingNativeHydration || Boolean(activePane?.loading);

  const effectiveError = hydratingChild || fallingBackToFull ? null : (activePane?.error ?? null);
  const effectiveAnchor = activePane?.anchor ?? targetFragment;
  const effectiveWorkspace = workspace ?? null;

  const openParentNote = (notePath: string) => {
    if (openCanonicalNode && notePath.includes("#")) {
      openCanonicalNode({ notePath, kind: "NOTE" }, {});
    } else {
      onOpen(notePath, "activate");
    }
  };

  const crumbs: Crumb[] = paneStack.slice(0, -1).map((pane) => ({
    key: pane.id,
    title: readableTitle(
      pane.workspace?.content?.title,
      crumbStem(pane.anchor, pane.path) || "Note",
      crumbStem(pane.anchor, pane.path),
    ),
    open: () =>
      onOpen(
        pane.resolvedRef ? publicWorkspaceRef(pane.resolvedRef) : pane.requestedRef,
        "activate",
      ),
  }));

  const ref = effectiveWorkspace?.node.ref;

  if (crumbs.length === 0 && ref && ref.kind !== "NOTE") {
    const stem = crumbStem(null, ref.notePath);

    crumbs.push({
      key: ref.notePath,
      title: readableTitle(effectiveWorkspace.node.parentTitle, stem || "Note", stem),
      open: () => openParentNote(ref.notePath),
    });
  }

  return (
    <div
      className="notes-note-tab"
      data-cite-note-route={
        workspace &&
        noteCitationRoute(
          workspace.node.ref,
          choice?.id ?? tab.presentation ?? undefined,
          workspace.node.ref.notePath === tab.path ? tab.query || undefined : undefined,
          window.location,
        )
      }
    >
      <OntologyNotePane
        active={active}
        bodyResident={bodyResident || rootWorkspace?.content.format === "html"}
        loading={effectiveLoading}
        error={effectiveError}
        onRetry={fullPane ? () => retryPane(fullPane.id) : identity.retry}
        workspace={effectiveWorkspace}
        editSession={editSession}
        editing={editing}
        initialAnchor={
          currentIndex === 0 && rootWorkspace?.content.format === "html"
            ? targetFragment
            : effectiveAnchor
        }
        documentQuery={tab.query}
        applicationHref={buildNoteWebHref({
          path: tab.path,
          query: tab.query ?? null,
          fragment: targetFragment,
        })}
        viewMode={viewMode}
        presentationControls={
          <>
            <ViewSelector
              target={target}
              selectedId={choice?.id ?? null}
              onSelect={(id) => void changePresentation(id)}
              status={selection}
            />
            {choice && nodeContext && (
              <ViewPreferenceReset
                choice={choice}
                definition={definition}
                context={nodeContext}
                vaultKey={vaultKey}
              />
            )}
            {presentationError && <span role="alert">{presentationError}</span>}
          </>
        }
        renderPresentation={
          awaitingChoice
            ? () => <p role="status">Loading view…</p>
            : choice && nodeContext
              ? (body) => (
                  <NodePresentationHost
                    choice={choice}
                    context={nodeContext}
                    view={{ id: choice.viewId ?? choice.id, name: choice.name }}
                    definition={definition}
                    active={active}
                    body={body}
                    services={{
                      session: editSession,
                      readLifecycle,
                      vaultKey,
                      onStageOps,
                      onOpenNote: (path, mode) => onOpen(path, mode ?? "activate"),
                      onOpenNode:
                        openCanonicalNode ??
                        ((ref, options) =>
                          onOpen(publicWorkspaceRef(ref), options?.beside ? "beside" : "activate")),
                      onOpenView,
                      onOpenIssues: (scope) =>
                        scope && onSelectIssues ? onSelectIssues(scope) : onOpenIssues?.(),
                      onSelectCollection,
                      onOpenSearch,
                    }}
                  />
                )
              : undefined
        }
        recordNote={recordNote}
        failedTarget={requestedTarget}
        onOpenNote={tab.nodeRef || targetFragment ? () => openParentNote(tab.path) : undefined}
        onStartEditing={onStartEditing}
        onViewModeChange={(mode) => void changePresentation(`builtin:${mode}`)}
        crumbs={crumbs}
        onContextChange={handleContextChange}
        onOpen={openPath}
        onOpenNode={openNode}
        onStageOps={onStageOps}
        vaultKey={vaultKey}
        issueTarget={issueTarget}
        issueFallback={issueFallback}
        validationIssueCount={validationIssueCount}
        validationHealth={validationHealth}
        onOpenIssues={onOpenIssues}
      />
    </div>
  );
});
