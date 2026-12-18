import { FileText, Network } from "lucide-react";
import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react";
import type {
  FolderOverview,
  GraphEdge,
  GraphNode,
  NodeWorkspace,
  OntologySummaryResponse,
  OntologyTypeSummary,
  WorkspaceContentNode,
  WorkspaceEdge,
} from "../src/api/types";
import { ErrorBoundary } from "../src/components/ErrorBoundary";
import { tabKeyTarget, trapTab } from "../src/components/focusManagement";
import { buildTypeColors, type GraphScope } from "../src/components/graphViewShared";
import { PSEUDO_TYPE_ALL } from "../src/components/notesRoute";
import { RelationArrow } from "../src/components/body/RelationArrow";
import { Glyph, ICON, Row } from "../src/components/WorkspaceHomeParts";
import { useTypePalette } from "../src/lib/typeAccent";
import type { Note } from "./api";

const GraphView = lazy(() =>
  import("../src/components/GraphView").then((module) => ({ default: module.GraphView })),
);

const OntologyLocalGraph = lazy(() =>
  import("../src/components/OntologyLocalGraph").then((module) => ({
    default: module.OntologyLocalGraph,
  })),
);

export type Entry = Note & {
  title: string;
  collection: string;
  links: string[];
  aliases?: string[];
};

export type Page = { results: Entry[]; next: number };

export type Open = (note: Note, options?: { beside?: boolean }) => void;

export type OutlineHeading = {
  id: string;
  level: number;
  title: string;
};

export function label(note: Note & { title?: string }) {
  return note.title || note.path.split("/").pop() || note.path;
}

/** Build the desktop OntologySummaryResponse consumed by NotesLeftRail. */
export function buildCloudSummary(
  notes: Entry[],
  loading: boolean,
): OntologySummaryResponse | null {
  if (loading) return null;

  const counts = new Map<string, number>();

  for (const note of notes) {
    const name = note.collection || "Notes";
    counts.set(name, (counts.get(name) ?? 0) + 1);
  }

  const types: OntologyTypeSummary[] = [...counts.entries()]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([name, count]) => ({
      name,
      label: name,
      pluralLabel: name,
      count,
      role: "note" as const,
      displayGroup: "Collections",
    }));

  return {
    schemaPresent: true,
    totalNotes: notes.length,
    typedNotes: notes.length,
    untypedNotes: 0,
    ambiguousNotes: 0,
    issueNotes: 0,
    types,
    interfaces: [],
  };
}

/** Build the desktop FolderOverview consumed by FilesPanel. */
export function buildCloudFolderOverview(notes: Entry[]): FolderOverview {
  const files: GraphNode[] = notes.map((note) => ({
    id: note.handle,
    kind: "note",
    label: label(note),
    path: note.path,
    notePath: note.path,
    resolvedType: note.collection || undefined,
  }));

  const links = notes.flatMap((note) =>
    note.links.map((target) => ({
      source: note.handle,
      target,
      noteCode: 0,
      other: 1,
    })),
  );

  return {
    files,
    links,
    nestedTypes: [],
    truncated: false,
  };
}

const GLOBAL_SCOPE: GraphScope = { mode: "global" };

const EMPTY_SET = new Set<string>();

const NOOP = () => undefined;

/** Vault-wide interactive graph backed by the real desktop Sigma GraphView. */
export function CloudVaultGraph({
  notes,
  selectedCollection,
  open,
}: {
  notes: Entry[];
  selectedCollection: string;
  open: Open;
}) {
  const palette = useTypePalette();

  const byHandle = useMemo(() => new Map(notes.map((n) => [n.handle, n])), [notes]);

  const { graphNodes, graphEdges, typeColors, typeLabels } = useMemo(() => {
    const graphNodes: GraphNode[] = notes.map((note) => ({
      id: note.handle,
      label: label(note),
      path: note.path,
      notePath: note.path,
      kind: "note",
      resolvedType: note.collection || undefined,
    }));

    const graphEdges: GraphEdge[] = notes.flatMap((note) =>
      note.links
        .filter((target) => byHandle.has(target))
        .map((target) => ({
          source: note.handle,
          target,
          kind: "wikilink",
        })),
    );

    const collections = [...new Set(notes.map((n) => n.collection).filter(Boolean))];
    const typeColors = buildTypeColors(collections);
    const typeLabels = new Map(collections.map((c) => [c, c]));

    return { graphNodes, graphEdges, typeColors, typeLabels };
  }, [notes, byHandle, palette]);

  const highlightTypes = useMemo(() => {
    if (!selectedCollection || selectedCollection === PSEUDO_TYPE_ALL) return undefined;

    return new Set([selectedCollection]);
  }, [selectedCollection]);

  const handleNodeClick = useCallback(
    (clicked: GraphNode, options: { beside: boolean }) => {
      const target = byHandle.get(clicked.id);

      if (target) open(target, { beside: options.beside });
    },
    [byHandle, open],
  );

  if (notes.length === 0) {
    return (
      <div className="cloud-graph__empty" role="status">
        <Network {...ICON} size={22} />
        <p>No notes to graph in this vault yet.</p>
      </div>
    );
  }

  return (
    <div className="cloud-graph-stage">
      <ErrorBoundary label="Graph preview could not render">
        <Suspense
          fallback={
            <div className="cloud-graph__empty" role="status">
              Loading graph…
            </div>
          }
        >
          <GraphView
            nodes={graphNodes}
            edges={graphEdges}
            scope={GLOBAL_SCOPE}
            onResetScope={NOOP}
            onNodeClick={handleNodeClick}
            searchActive={false}
            searchPaths={EMPTY_SET}
            searchModules={EMPTY_SET}
            searchOnlyMatches={false}
            highlightTypes={highlightTypes}
            showTypeLegend
            typeColors={typeColors}
            typeLabels={typeLabels}
            zoomKey={0}
          />
        </Suspense>
      </ErrorBoundary>
    </div>
  );
}

/** Note listing rendered with desktop WorkspaceHomeParts rows. */
export function CloudNoteList({
  notes,
  open,
  limit,
  onShowMore,
}: {
  notes: Entry[];
  open: Open;
  limit: number;
  onShowMore: () => void;
}) {
  return (
    <>
      <ul className="workspace-home__list cloud-note-list">
        {notes.slice(0, limit).map((note) => {
          const linkCount = note.links.length;

          const detail = [
            note.path,
            note.collection,
            linkCount ? `${linkCount} ${linkCount === 1 ? "link" : "links"}` : "",
          ]
            .filter(Boolean)
            .join(" · ");

          return (
            <Row
              key={note.handle}
              symbol={<Glyph icon={FileText} />}
              title={label(note)}
              detail={detail}
              hint={note.path}
              onOpen={(event) => open(note, { beside: Boolean(event.metaKey || event.ctrlKey) })}
            />
          );
        })}
      </ul>
      {notes.length > limit && (
        <button type="button" className="button cloud-note-list__more" onClick={onShowMore}>
          Show more ({notes.length - limit} remaining)
        </button>
      )}
    </>
  );
}

export type NoteConnections = {
  outgoing: Entry[];
  incoming: Entry[];
  rows: Array<{ entry: Entry; direction: "outgoing" | "incoming" | "both" }>;
};

export function noteConnections(notes: Entry[], handle: string): NoteConnections {
  const source = notes.find((n) => n.handle === handle);
  const outSet = new Set(source?.links ?? []);
  const outgoing = notes.filter((n) => n.handle !== handle && outSet.has(n.handle));
  const incoming = notes.filter((n) => n.handle !== handle && n.links.includes(handle));
  const inSet = new Set(incoming.map((n) => n.handle));

  const seen = new Set<string>();
  const rows: NoteConnections["rows"] = [];

  for (const entry of [...outgoing, ...incoming]) {
    if (seen.has(entry.handle)) continue;
    seen.add(entry.handle);
    const out = outSet.has(entry.handle);
    const inc = inSet.has(entry.handle);
    rows.push({ entry, direction: out && inc ? "both" : out ? "outgoing" : "incoming" });
  }

  return { outgoing, incoming, rows };
}

const DIRECTION_LABEL = {
  outgoing: "Links to",
  incoming: "Links here",
  both: "Linked both ways",
} as const;

function CloudInfoSection({
  title,
  items,
  direction,
  open,
}: {
  title: string;
  items: Array<{ entry: Entry; direction: "outgoing" | "incoming" | "both" }>;
  direction?: boolean;
  open: Open;
}) {
  if (items.length === 0) return null;

  return (
    <section className="ontology-sidebar-context__group">
      <h3>
        {title}
        <span className="ontology-sidebar-context__count num">{items.length}</span>
      </h3>
      <div className="rail-bucket">
        <ul>
          {items.map(({ entry, direction: dir }) => (
            <li key={entry.handle} className="rail-row">
              {direction && (
                <span
                  className={`rail-row__dir rail-row__dir--${dir}`}
                  role="img"
                  aria-label={DIRECTION_LABEL[dir]}
                  title={DIRECTION_LABEL[dir]}
                >
                  <RelationArrow direction={dir} />
                </span>
              )}
              <button
                type="button"
                className="link-quiet link-title"
                title={entry.path}
                onClick={(event) => open(entry, { beside: event.metaKey || event.ctrlKey })}
              >
                {label(entry)}
              </button>
              {entry.collection && <span className="rail-row__type">{entry.collection}</span>}
            </li>
          ))}
        </ul>
      </div>
    </section>
  );
}

/** Build a read-only NodeWorkspace for desktop's OntologyLocalGraph. */
function buildLocalGraphWorkspace(source: Entry, connections: NoteConnections): NodeWorkspace {
  const neighborEntries = connections.rows.map((r) => r.entry);
  const allEntries = [source, ...neighborEntries];
  const nodeIds = allEntries.map((e) => e.handle);

  const readOnlyCaps = {
    readOnlyReason: "Cloud vaults are read-only.",
    canEdit: false,
    canEditFields: false,
    canEditCollections: false,
    canNavigateChildren: false,
    canSubscribe: false,
  };

  const cleanStatus = {
    dirty: false,
    validation: { issueCount: 0 },
    freshness: {},
    session: {},
    hasWarnings: false,
  };

  const nodes: WorkspaceContentNode[] = allEntries.map((entry) => ({
    id: entry.handle,
    kind: "note",
    notePath: entry.path,
    ref: { kind: "NOTE", notePath: entry.path, typeName: entry.collection || undefined },
    data: {
      title: label(entry),
      resolvedType: entry.collection || undefined,
    },
    capabilities: readOnlyCaps,
    status: cleanStatus,
  }));

  const edges: WorkspaceEdge[] = [];

  for (const target of connections.outgoing) {
    edges.push({
      kind: "links_to",
      fromId: source.handle,
      toId: target.handle,
    });
  }

  for (const origin of connections.incoming) {
    edges.push({
      kind: "links_to",
      fromId: origin.handle,
      toId: source.handle,
    });
  }

  return {
    loaded: { rendered: true, assessment: false, structure: false, relations: true },
    version: "cloud",
    capabilities: readOnlyCaps,
    requestedRef: source.path,
    focusedNodeId: source.handle,
    node: {
      ref: { kind: "NOTE", notePath: source.path, typeName: source.collection || undefined },
      notePath: source.path,
      title: label(source),
      resolvedType: source.collection || undefined,
      locator: "NOTE",
    },
    content: {
      path: source.path,
      title: label(source),
      format: "markdown",
    },
    status: cleanStatus,
    nodes,
    edges,
    views: {
      localGraph: {
        centerNodeIds: [source.handle],
        nodeIds,
        emptyReason: "No links or backlinks for this note in this revision.",
      },
    },
  };
}

function CloseIcon() {
  return (
    <svg
      viewBox="0 0 16 16"
      aria-hidden="true"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
    >
      <path d="M4 4l8 8M12 4l-8 8" />
    </svg>
  );
}

type RightTab = "info" | "outline" | "graph";

const RIGHT_TABS: Array<{ id: RightTab; label: string }> = [
  { id: "info", label: "Info" },
  { id: "outline", label: "Outline" },
  { id: "graph", label: "Graph" },
];

/** Desktop NotesRightRail counterpart for Cloud notes: Info, Outline, and Local Graph. */
export function CloudRightPane({
  notes,
  handle,
  headings,
  open,
  overlay,
  onClose,
  onOpen,
  onJumpHeading,
  resizeHandle,
}: {
  notes: Entry[];
  handle: string;
  headings: OutlineHeading[];
  open: boolean;
  overlay: boolean;
  onClose: () => void;
  onOpen: Open;
  onJumpHeading: (id: string) => void;
  resizeHandle?: ReactNode;
}) {
  const [activeTab, setActiveTab] = useState<RightTab>("info");
  const paneRef = useRef<HTMLElement>(null);
  const source = useMemo(() => notes.find((n) => n.handle === handle) ?? null, [notes, handle]);
  const byPath = useMemo(() => new Map(notes.map((n) => [n.path, n])), [notes]);
  const connections = useMemo(() => noteConnections(notes, handle), [notes, handle]);

  const localWorkspace = useMemo(
    () => (source ? buildLocalGraphWorkspace(source, connections) : null),
    [source, connections],
  );

  // Move focus into the overlay sheet on open and restore focus to the toggle when dismissed.
  useEffect(() => {
    const element = paneRef.current;

    if (!open || !element) return;
    const active = document.activeElement;

    const opener =
      active instanceof HTMLElement && active !== document.body && !element.contains(active)
        ? active
        : document.querySelector<HTMLElement>("[data-cloud-pane-toggle]");

    if (overlay) element.focus();

    return () => {
      const now = document.activeElement;

      if ((!now || now === document.body || element.contains(now)) && opener?.isConnected) {
        opener.focus();
      }
    };
  }, [open, overlay]);

  const openByPath = useCallback(
    (path: string, target?: "current" | "stack" | "beside") => {
      const entry = byPath.get(path);

      if (entry) onOpen(entry, { beside: target === "beside" });
    },
    [byPath, onOpen],
  );

  if (!open) return null;

  const handleTabKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    const index = RIGHT_TABS.findIndex((t) => t.id === activeTab);
    const nextIndex = tabKeyTarget(event.key, index, RIGHT_TABS.length);

    if (nextIndex === null) return;
    event.preventDefault();
    const next = RIGHT_TABS[nextIndex];
    setActiveTab(next.id);
    document.getElementById(`cloud-right-rail-tab-${next.id}`)?.focus();
  };

  return (
    <aside
      ref={paneRef}
      id="notes-right-pane"
      data-right-pane
      className={`notes-right-rail${overlay ? " is-overlay" : ""}`}
      role={overlay ? "dialog" : undefined}
      aria-modal={overlay ? true : undefined}
      aria-label="Note context"
      tabIndex={overlay ? -1 : undefined}
      onKeyDown={(event) => {
        if (overlay) trapTab(event, event.currentTarget);

        if (overlay && event.key === "Escape" && !event.defaultPrevented) {
          event.preventDefault();
          onClose();
        }
      }}
    >
      {resizeHandle}
      <div className="notes-right-rail__header">
        <div
          className="notes-right-rail__tabs"
          role="tablist"
          aria-label="Right pane"
          aria-orientation="horizontal"
        >
          {RIGHT_TABS.map((tab) => (
            <button
              key={tab.id}
              id={`cloud-right-rail-tab-${tab.id}`}
              type="button"
              role="tab"
              className="notes-right-rail__tab"
              aria-selected={activeTab === tab.id}
              aria-controls={`cloud-right-rail-panel-${tab.id}`}
              tabIndex={activeTab === tab.id ? 0 : -1}
              onClick={() => setActiveTab(tab.id)}
              onKeyDown={handleTabKeyDown}
            >
              {tab.label}
            </button>
          ))}
        </div>
        <button
          type="button"
          className="notes-right-rail__close"
          aria-label="Hide right pane"
          aria-keyshortcuts="]"
          title="Hide right pane (])"
          onClick={onClose}
        >
          <CloseIcon />
        </button>
      </div>
      <div className="notes-right-rail__content">
        <div
          id="cloud-right-rail-panel-info"
          role="tabpanel"
          aria-labelledby="cloud-right-rail-tab-info"
          hidden={activeTab !== "info"}
        >
          {activeTab === "info" && (
            <section className="ontology-sidebar-info note-info">
              <div className="ontology-sidebar-info__meta">
                <section className="ontology-sidebar-context" aria-label="Focused note context">
                  <CloudInfoSection
                    title="Links"
                    items={connections.outgoing.map((entry) => ({
                      entry,
                      direction: "outgoing" as const,
                    }))}
                    direction
                    open={onOpen}
                  />
                  <CloudInfoSection
                    title="Backlinks"
                    items={connections.incoming.map((entry) => ({
                      entry,
                      direction: "incoming" as const,
                    }))}
                    direction
                    open={onOpen}
                  />
                </section>
                {connections.rows.length === 0 && (
                  <p className="ontology-sidebar-context__empty ontology-sidebar-context__empty--panel">
                    No links or backlinks for this note in this revision.
                  </p>
                )}
              </div>
            </section>
          )}
        </div>
        <div
          id="cloud-right-rail-panel-outline"
          role="tabpanel"
          aria-labelledby="cloud-right-rail-tab-outline"
          hidden={activeTab !== "outline"}
        >
          {activeTab === "outline" && (
            <section className="notes-right-rail__outline" aria-label="Note outline">
              {headings.length === 0 ? (
                <p className="ontology-muted">No headings in this note.</p>
              ) : (
                <ul className="ontology-outline">
                  {headings.map((heading) => (
                    <li
                      key={heading.id}
                      className={`ontology-outline__node ontology-outline__node--h${heading.level}`}
                    >
                      <div className="ontology-outline__row">
                        <span className="ontology-outline__toggle-placeholder" aria-hidden="true" />
                        <button
                          type="button"
                          className="ontology-outline__title"
                          title={heading.title}
                          onClick={() => onJumpHeading(heading.id)}
                        >
                          {heading.title}
                        </button>
                      </div>
                    </li>
                  ))}
                </ul>
              )}
            </section>
          )}
        </div>
        <div
          id="cloud-right-rail-panel-graph"
          role="tabpanel"
          aria-labelledby="cloud-right-rail-tab-graph"
          hidden={activeTab !== "graph"}
        >
          {activeTab === "graph" && (
            <div className="notes-right-rail__graph">
              {localWorkspace ? (
                <ErrorBoundary label="Local graph could not render">
                  <Suspense
                    fallback={
                      <p className="notes-right-rail__graph-status" role="status">
                        Loading local graph…
                      </p>
                    }
                  >
                    <OntologyLocalGraph workspace={localWorkspace} onOpen={openByPath} />
                  </Suspense>
                </ErrorBoundary>
              ) : (
                <section
                  className="notes-right-rail__graph notes-right-rail__graph-status"
                  aria-label="Graph"
                >
                  No local graph yet.
                </section>
              )}
            </div>
          )}
        </div>
      </div>
    </aside>
  );
}

/** Compact inline Links/Backlinks section shown below a note when the right pane is closed. */
export function CloudInlineConnections({
  notes,
  handle,
  open,
}: {
  notes: Entry[];
  handle: string;
  open: Open;
}) {
  const { outgoing, incoming } = useMemo(() => noteConnections(notes, handle), [notes, handle]);

  if (outgoing.length === 0 && incoming.length === 0) return null;

  return (
    <div className="cloud-inline-connections">
      <CloudInfoSection
        title="Links"
        items={outgoing.map((entry) => ({ entry, direction: "outgoing" as const }))}
        direction
        open={open}
      />
      <CloudInfoSection
        title="Backlinks"
        items={incoming.map((entry) => ({ entry, direction: "incoming" as const }))}
        direction
        open={open}
      />
    </div>
  );
}
