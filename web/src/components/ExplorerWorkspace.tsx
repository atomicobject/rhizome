import { BESIDE_PAGE } from "../query/indexHold";
import { EMPTY_GRAPH, type ExplorerSelection } from "./ExplorerWorkspaceState";
import { useQuery } from "@tanstack/react-query";
import { FolderOpen } from "lucide-react";
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  ApiError,
  getFileView,
  getFolderGraph,
  getLocalGraph,
  getSuggestions,
  searchPaths as searchPathMatches,
} from "../api/client";
import { queryKeys } from "../api/queryKeys";
import type { FileView, FolderOverview, GraphNode, GraphResponse, TreeEntry } from "../api/types";
import { vaultLabel } from "../lib/labels";
import { useTypeAccentKey } from "../lib/typeAccent";
import { publicTypeName } from "../lib/typeNames";
import { useDebouncedValue, useFolderExplorer } from "./useFolderExplorer";
import { folderSearchMatches } from "./folderSearchMatches";
import { useExplorerGraph, useRevealRail } from "./explorerGraph";
import { ExplorerHeader } from "./ExplorerHeader";
import { FileLeaf } from "./FileLeaf";
import { buildTypeColors, graphNodeNavigationTarget, type GraphScope } from "./graphViewShared";
import { notifyLocationChange, useLocationSnapshot } from "./locationStore";
import { IndexingContent } from "./IndexingCover";
import { Section, sectionStatus } from "./ledger";
import { PathText } from "./PathText";
import { TreeList } from "./TreeList";
import { useExplorerListings } from "./useExplorerListings";
import { WorkbenchSidebar } from "./WorkbenchSidebar";
import { isNoteTarget, openNoteWorkspace, explorerFileFromLocation } from "./explorerNavigation";
import { UNTYPED_NODE_TYPE } from "./graphLegend";

const EMPTY_OVERVIEW: FolderOverview = { files: [], links: [], nestedTypes: [], truncated: false };

export { folderCoverage } from "./explorerNavigation";

const FilePanel = lazy(() => import("./FilePanel").then((m) => ({ default: m.FilePanel })));

const GraphView = lazy(() => import("./GraphView").then((m) => ({ default: m.GraphView })));

type ExplorerWorkspaceProps = {
  vaultName: string;
  sidebarTitle?: string | null;
  sidebarHint?: string | null;
};

/** A folder path and each folder above it. */
const folderAncestors = (path: string) =>
  path.split("/").map((_, index, parts) => parts.slice(0, index + 1).join("/"));

function GraphLoading() {
  return (
    <div className="graph-notice" role="status">
      <div className="graph-notice-body">Loading the graph…</div>
    </div>
  );
}

export function ExplorerWorkspace({
  vaultName,
  sidebarTitle,
  sidebarHint,
}: ExplorerWorkspaceProps) {
  const browserLocation = useLocationSnapshot();
  const deepLink = explorerFileFromLocation(browserLocation.search);

  // `?folder=` opens Explorer on a folder.
  const [folderLink] = useState(() =>
    deepLink ? null : new URLSearchParams(browserLocation.search).get("folder")?.trim() || null,
  );

  const [expandedPaths, setExpandedPaths] = useState<Set<string>>(
    () => new Set(folderLink ? folderAncestors(folderLink) : []),
  );

  const [selection, setSelection] = useState<ExplorerSelection>(() =>
    deepLink
      ? { kind: "file", path: deepLink.path }
      : folderLink
        ? { kind: "module", path: folderLink }
        : { kind: "root" },
  );

  const [selectedLine, setSelectedLine] = useState<number | undefined>(deepLink?.line);
  const [query, setQuery] = useState("");
  const debouncedQuery = useDebouncedValue(query.trim(), 150);
  const [showSuggestions, setShowSuggestions] = useState(false);
  const [submittedSearch, setSubmittedSearch] = useState<string | null>(null);
  const [searchOnlyMatches, setSearchOnlyMatches] = useState(false);
  const [graphZoomKey, setGraphZoomKey] = useState(0);

  const { treeQuery, tree, expanded, more } = useExplorerListings(expandedPaths);

  const selectedFilePath = selection.kind === "file" ? selection.path : "";

  const fileQuery = useQuery({
    queryKey: queryKeys.files.detail(selectedFilePath),
    queryFn: ({ signal }) => getFileView(selectedFilePath, { signal }),
    enabled: selection.kind === "file",
  });

  const file: FileView | null = selection.kind === "file" ? (fileQuery.data ?? null) : null;
  const missing = fileQuery.error instanceof ApiError && fileQuery.error.status === 404;

  const globalGraphQuery = useQuery({
    queryKey: queryKeys.graph.folders(),
    queryFn: ({ signal }) => getFolderGraph({ signal }),
  });

  const overview = globalGraphQuery.data ?? EMPTY_OVERVIEW;

  const folderGraph = useMemo<GraphResponse>(
    () => ({
      nodes: overview.files,
      edges: [],
      truncated: overview.truncated,
      needsIndex: overview.needsIndex,
    }),
    [overview],
  );

  const nestedTypeCounts = useMemo(() => {
    const counts = new Map<string, number>();

    for (const entry of overview.nestedTypes) {
      const name = publicTypeName(entry.resolvedType) || UNTYPED_NODE_TYPE;
      counts.set(name, (counts.get(name) ?? 0) + entry.count);
    }

    return counts;
  }, [overview]);

  const localGraphQuery = useQuery({
    queryKey: queryKeys.graph.local(selectedFilePath, 200, {}),
    queryFn: ({ signal }) => getLocalGraph(selectedFilePath, 200, {}, { signal }),
    enabled: selection.kind === "file",
  });

  const graphQuery = selection.kind === "file" ? localGraphQuery : globalGraphQuery;
  const graph = selection.kind === "file" ? (localGraphQuery.data ?? EMPTY_GRAPH) : folderGraph;
  const atRoot = selection.kind !== "file";

  // The server refuses to draw a file it does not index, and asking again would not help.
  const offGraph =
    !graphQuery.data && graphQuery.error instanceof ApiError && graphQuery.error.status < 500;

  const [displaySlot, setDisplaySlot] = useState<HTMLDivElement | null>(null);

  const graphScope: GraphScope =
    selection.kind === "file" ? { mode: "local", label: selection.path } : { mode: "global" };

  const suggestionsQuery = useQuery({
    queryKey: queryKeys.search.suggestions(debouncedQuery, 20),
    queryFn: ({ signal }) => getSuggestions(debouncedQuery, 20, { signal }),
    enabled: debouncedQuery.length > 0,
    meta: BESIDE_PAGE,
  });

  const suggestions = debouncedQuery === query.trim() ? (suggestionsQuery.data?.matches ?? []) : [];

  const searchQuery = useQuery({
    queryKey: queryKeys.search.paths(submittedSearch ?? "", 200),
    queryFn: ({ signal }) => searchPathMatches(submittedSearch ?? "", 200, { signal }),
    enabled: submittedSearch !== null,
    meta: BESIDE_PAGE,
  });

  const searchPaths = (searchQuery.data?.matches ?? []).flatMap((match) =>
    match.path ? [match.path] : [],
  );

  const searchActive = submittedSearch !== null;
  const searching = searchQuery.isFetching;

  useEffect(() => {
    const next = explorerFileFromLocation(browserLocation.search);

    if (!next) {
      if (selection.kind === "file") setSelection({ kind: "root" });
      setSelectedLine(undefined);

      return;
    }

    if (selection.kind !== "file" || selection.path !== next.path) {
      setSelection({ kind: "file", path: next.path });
      setGraphZoomKey((key) => key + 1);
    }

    setSelectedLine(next.line);
  }, [browserLocation.search, selection]);

  const clearSearch = useCallback(() => {
    setSubmittedSearch(null);
    setSearchOnlyMatches(false);
  }, []);

  const select = useCallback((next: ExplorerSelection, line?: number) => {
    setSelection(next);
    setSelectedLine(line);

    if (next.kind !== "module") setGraphZoomKey((key) => key + 1);

    if (next.kind === "file") {
      const params = new URLSearchParams({ file: next.path });

      if (line && line > 0) params.set("line", String(line));
      window.history.pushState({}, "", `/explorer?${params.toString()}`);
      notifyLocationChange();
    } else if (/[?&](file|folder)=/.test(window.location.search)) {
      window.history.replaceState({}, "", "/explorer");
      notifyLocationChange();
    }
  }, []);

  const onSelectFile = useCallback(
    (path: string, kind?: string) => {
      if (isNoteTarget(path, kind)) {
        openNoteWorkspace(path);

        return;
      }

      select({ kind: "file", path });
    },
    [select],
  );

  const accentKey = useTypeAccentKey();

  const typeColors = useMemo(
    () =>
      buildTypeColors([
        ...new Set(
          [
            ...folderGraph.nodes.map((node) => publicTypeName(node.resolvedType)),
            ...overview.nestedTypes.map((entry) => publicTypeName(entry.resolvedType)),
          ].filter(Boolean),
        ),
      ]),
    // The summary decides each type's palette slot.
    [folderGraph.nodes, overview.nestedTypes, accentKey],
  );

  const byFolder = atRoot;

  const folderExplorer = useFolderExplorer(
    overview,
    typeColors,
    selection.kind === "module" ? selection.path : undefined,
  );

  useRevealRail(folderExplorer.initial, atRoot, selectedFilePath, setExpandedPaths);

  // The linked folder opens in the graph once; `expand` is new on every render.
  const linkExpanded = useRef(false);

  useEffect(() => {
    if (!folderLink || linkExpanded.current) return;
    linkExpanded.current = true;
    folderExplorer.expand(folderLink);
  });
  const folders = byFolder ? folderExplorer.drawn : null;
  const searchPathSet = useMemo(() => new Set(searchPaths), [searchPaths]);
  const drawn = useExplorerGraph(folders, graph, selection, searchPathSet);

  const focusModule = useCallback(
    (path: string) => {
      setExpandedPaths((previous) => new Set([...previous, ...folderAncestors(path)]));
      folderExplorer.expand(path);
      select({ kind: "module", path });
    },
    [select, folderExplorer],
  );

  const onToggleDir = (entry: TreeEntry) => {
    if (expandedPaths.has(entry.path)) {
      setExpandedPaths((previous) => {
        const next = new Set(previous);

        for (const path of next)
          if (path === entry.path || path.startsWith(`${entry.path}/`)) next.delete(path);

        return next;
      });

      folderExplorer.collapse(entry.path);

      return;
    }

    focusModule(entry.path);
  };

  const onNodeClick = useCallback(
    (node: GraphNode) => {
      if (node.collapsed || drawn.reveal(node)) return;

      if (node.kind === "module") {
        const path = node.path ?? "";

        if (node.id.startsWith("more:")) folderExplorer.reveal(path);
        else if (path) focusModule(path);
        else {
          folderExplorer.reset();
          setExpandedPaths(new Set([...folderExplorer.initial].filter(Boolean)));
          select({ kind: "root" });
        }
      } else if (node.kind === "embedded" || node.kind === "note" || node.kind === "code") {
        const target = graphNodeNavigationTarget(node);

        if (target) onSelectFile(target, node.kind);
      }
    },
    [focusModule, onSelectFile, folderExplorer, drawn],
  );

  const closePanel = useCallback(() => {
    select({ kind: "root" });
  }, [select]);

  const onVaultRootClick = useCallback(() => {
    clearSearch();
    folderExplorer.reset();
    setExpandedPaths(new Set([...folderExplorer.initial].filter(Boolean)));
    select({ kind: "root" });
  }, [clearSearch, select, folderExplorer]);

  const resetGraphScope = useCallback(() => {
    select({ kind: "root" });
  }, [select]);

  const runSearch = useCallback(() => {
    const q = query.trim();

    if (!q) {
      clearSearch();

      return;
    }

    setSubmittedSearch(q);
  }, [query, clearSearch]);

  const hasPanel = selection.kind === "file";

  const searchCounts = useMemo(
    () => folderSearchMatches(folders, graph, searchPathSet),
    [folders, graph, searchPathSet],
  );

  const searchNodes = useMemo(() => {
    if (!searchActive) return drawn.nodes;

    return drawn.nodes.map((node) => ({
      ...node,
      searchMatchCount:
        searchCounts.get(node.id) ??
        node.searchMatchCount ??
        (searchPathSet.has(node.notePath || node.path || "") ? 1 : 0),
    }));
  }, [drawn.nodes, searchActive, searchCounts, searchPathSet]);

  const graphScopeLabel =
    graphScope.mode === "global"
      ? "By folder; click a folder to expand its contents"
      : graphScope.mode === "module"
        ? `Folder ${graphScope.label}`
        : `File ${graphScope.label || "graph"}`;

  return (
    <div className="workspace workbench">
      <WorkbenchSidebar title={sidebarTitle} titleHint={sidebarHint}>
        <aside className="explorer-rail" aria-label="Vault files">
          <div className="explorer-rail__body">
            {treeQuery.isPending && !treeQuery.data && (
              <div className="explorer-rail__status" role="status">
                Loading folders…
              </div>
            )}
            {treeQuery.isError && !treeQuery.data && (
              <div className="explorer-rail__status" role="alert">
                Could not load folders.{" "}
                <button type="button" onClick={() => treeQuery.refetch()}>
                  Retry
                </button>
              </div>
            )}
            <button
              type="button"
              className={`explorer-rail__root ${selection.kind === "root" ? "is-selected" : ""}`}
              onClick={onVaultRootClick}
              title="View full graph"
            >
              <FolderOpen
                className="explorer-rail__root-icon"
                size={16}
                strokeWidth={1.5}
                aria-hidden="true"
              />
              <span className="tree-name">{vaultName ? vaultLabel(vaultName) : "Vault"}</span>
            </button>
            <TreeList
              entries={tree}
              more={more}
              path=""
              expanded={expanded}
              selectedPath={selection.kind === "root" ? null : selection.path}
              onSelect={(entry) => onSelectFile(entry.path, entry.kind)}
              onToggle={onToggleDir}
            />
          </div>
        </aside>
      </WorkbenchSidebar>
      <div className="workbench__panel workspace--explorer">
        <ExplorerHeader
          graph={drawn.sourceGraph ?? graph}
          focusedPath={selection.kind === "module" ? selection.path : undefined}
          graphScopeLabel={graphScopeLabel}
          onShowAll={onVaultRootClick}
          displaySlot={setDisplaySlot}
          searchActive={searchActive}
          searching={searching}
          searchError={searchQuery.isError}
          matchCount={searchPathSet.size}
          searchOnlyMatches={searchOnlyMatches}
          setSearchOnlyMatches={setSearchOnlyMatches}
          query={query}
          setQuery={setQuery}
          clearSearch={clearSearch}
          runSearch={runSearch}
          showSuggestions={showSuggestions}
          setShowSuggestions={setShowSuggestions}
          suggestions={suggestions}
          onSelectFile={onSelectFile}
          retrySearch={() => {
            void searchQuery.refetch();
          }}
        />
        <div className={`explorer-grid ${hasPanel ? "explorer-grid--with-pane" : ""}`}>
          <section className="explorer-focus" aria-label="Graph">
            <div className="explorer-focus__body">
              <IndexingContent>
                {graphQuery.isPending && !graphQuery.data ? (
                  <GraphLoading />
                ) : offGraph ? (
                  <div className="graph-notice" role="status">
                    <div className="graph-notice-title">Not in the graph</div>
                    <div className="graph-notice-body">
                      {missing
                        ? "There is no file here to draw links for."
                        : "The graph holds notes and code files. This file is neither, so it has no links to draw."}
                    </div>
                  </div>
                ) : graphQuery.isError && !graphQuery.data ? (
                  <div className="graph-notice" role="alert">
                    <div className="graph-notice-title">Could not load the graph</div>
                    <div className="graph-notice-body">
                      {graphQuery.error.message}{" "}
                      <button
                        type="button"
                        className="rz-text-button"
                        onClick={() => graphQuery.refetch()}
                      >
                        Retry
                      </button>
                    </div>
                  </div>
                ) : (
                  <Suspense fallback={<GraphLoading />}>
                    <GraphView
                      nodes={searchNodes}
                      edges={drawn.edges}
                      truncated={drawn.truncated}
                      legendNodes={folders ? graph.nodes : drawn.sourceGraph?.nodes}
                      legendExtraCounts={folders ? nestedTypeCounts : undefined}
                      folderCaption={undefined}
                      sizeCaption={
                        folders ? "Size counts the notes and code files a folder holds" : undefined
                      }
                      {...(folders ? { layoutExtent: folders.layoutExtent } : {})}
                      displaySlot={displaySlot}
                      needsIndex={graph.needsIndex}
                      scope={graphScope}
                      onResetScope={resetGraphScope}
                      onNodeClick={onNodeClick}
                      searchActive={searchActive}
                      searchPaths={searchPathSet}
                      searchModules={
                        new Set(
                          searchNodes
                            .filter((node) => node.searchMatchCount)
                            .map((node) => node.id),
                        )
                      }
                      searchOnlyMatches={searchOnlyMatches}
                      typeColors={typeColors}
                      showTypeLegend
                      showFind={false}
                      zoomKey={graphZoomKey}
                    />
                  </Suspense>
                )}
              </IndexingContent>
            </div>
          </section>

          {hasPanel && (
            <section className="explorer-pane" aria-label="File">
              {file ? (
                <Suspense
                  fallback={
                    <FileLeaf
                      path={selection.path}
                      onClose={closePanel}
                      status={{ status: "loading" }}
                    />
                  }
                >
                  <FilePanel
                    file={file}
                    graph={drawn.sourceGraph ?? graph}
                    line={selectedLine}
                    onClose={closePanel}
                    onSelectFile={onSelectFile}
                  />
                </Suspense>
              ) : missing ? (
                <FileLeaf
                  kind="File"
                  path={selection.path}
                  onClose={closePanel}
                  facts={[{ label: "Path", value: <PathText path={selection.path} /> }]}
                >
                  <Section
                    title="Source"
                    empty="No file is at this path. It may have been moved, renamed, or deleted."
                  />
                </FileLeaf>
              ) : (
                <FileLeaf
                  path={selection.path}
                  onClose={closePanel}
                  status={sectionStatus(fileQuery)}
                />
              )}
            </section>
          )}
        </div>
      </div>
    </div>
  );
}
