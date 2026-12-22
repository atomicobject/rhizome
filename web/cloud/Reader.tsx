import { useMutation, useQuery } from "@tanstack/react-query";
import { ArrowLeft, Eye, GitBranch, Search } from "lucide-react";
import {
  type CSSProperties,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import type { ViewTarget } from "../src/api/types";
import { HeaderTool, ViewHeader } from "../src/components/ConfiguredViewHeader";
import { FinderPalette, IS_MAC } from "../src/components/FinderPalette";
import { typingIn } from "../src/components/KeyboardShortcuts";
import { Section, sectionStatus } from "../src/components/ledger";
import { MiddleTruncate } from "../src/components/MiddleTruncate";
import { NotesLeftRail } from "../src/components/NotesLeftRail";
import { PSEUDO_TYPE_ALL } from "../src/components/notesRoute";
import { NoteTabStrip } from "../src/components/NoteTabStrip";
import { PanelResizeHandle } from "../src/components/PanelResizeHandle";
import {
  closePaneOverlay,
  isPhone,
  PANE_RANGE,
  setPaneChat,
  setPaneOwnContent,
  togglePaneOpen,
  useShellPanes,
} from "../src/components/shellPanes";
import { setSidebarCollapsed, useWorkbenchSidebar } from "../src/components/sidebarState";
import { TypeChip } from "../src/components/TypeChip";
import type { Tab } from "../src/components/useNoteTabs";
import {
  PanelIcon,
  WorkbenchSidebar,
  useSidebarShortcut,
} from "../src/components/WorkbenchSidebar";
import { ViewSelector } from "../src/views/ViewSelector";
import { isString } from "../src/api/parse";
import { api, Failure, stableHandle, vaultPath, type Note, type Status, type Vault } from "./api";
import type { ReleaseManifest } from "./e2e.mjs";
import { e2eBrowse, e2eRead, e2eSearch } from "./e2eClient";
import {
  buildCloudFolderOverview,
  buildCloudSummary,
  CloudInlineConnections,
  CloudNoteList,
  CloudRightPane,
  CloudVaultGraph,
  collectionOf,
  label,
  type Entry,
  type Page,
} from "./Browse";
import { Document, extractHeadings } from "./Markdown";
import { ErrorNotice, ICON, TextButton, useShortcut } from "./parts";

type Props = {
  vault: Vault;
  back: () => void;
  chatAvailable: boolean;
  releaseVerifierPubKey?: string;
  save: (v: Vault) => void;
  onReadyChange?: (ready: boolean) => void;
};

type Action = "browse" | "search" | "read" | "chat" | "consent";

type Selection = {
  handle: string;
  path: string | null;
  generation: number;
  revision: string;
};

type SelectedNote = {
  handle: string;
  path: string | null;
};

type ShellStyle = CSSProperties & { "--pane-width": string };

const SEARCH_KEY = IS_MAC ? "⌘K" : "Ctrl+K";

const EMPTY_TOUCHED = new Set<string>();

const HOME_VIEW_TARGET: Pick<ViewTarget, "choices" | "defaultChoiceId"> = {
  defaultChoiceId: "notes",
  choices: [
    { id: "notes", name: "Notes", renderer: "overview" },
    { id: "graph", name: "Graph", renderer: "overview" },
  ],
};

function headingFromContent(text: string): string | null {
  let body = text.replace(/^\uFEFF/, "");

  if (body.startsWith("---\n") || body.startsWith("---\r\n")) {
    const close = body.search(/\r?\n---(?:\r?\n|$)/);

    if (close > 0) body = body.slice(close).replace(/^\r?\n---(?:\r?\n|$)/, "");
  }

  for (const line of body.split(/\r?\n/)) {
    const trimmed = line.trim();

    if (!trimmed) continue;
    const match = /^#\s+(.+)$/.exec(trimmed);

    if (!match) return null;
    const title = match[1].replace(/\s+#+$/, "").trim();

    return title && !/^#+$/.test(title) ? title : null;
  }

  return null;
}

/** The way back to the library, before a vault's title. */
const BackToVaults = ({ back }: { back: () => void }) => (
  <>
    <button type="button" className="view-header__back" onClick={back}>
      <ArrowLeft {...ICON} />
      <span>My vaults</span>
    </button>
    <span className="view-header__crumb" aria-hidden="true">
      /
    </span>
  </>
);

/** Where the vault's notes come from, behind the title's info mark. */
const VaultSource = ({ vault, revision }: { vault: Vault; revision?: string }) => (
  <dl>
    <dt>Repository</dt>
    <dd>{vault.path}</dd>
    <dt>Branch</dt>
    <dd>{vault.branch}</dd>
    {revision && (
      <>
        <dt>Commit</dt>
        <dd>{revision.slice(0, 8)}</dd>
      </>
    )}
  </dl>
);

const READ_ONLY = <span className="view-header__fact">Read-only</span>;

export function Reader({
  vault,
  back,
  chatAvailable,
  releaseVerifierPubKey,
  save,
  onReadyChange,
}: Props) {
  const visit = useId();
  const [epoch, refresh] = useState(0);
  const [blocked, block] = useState<Failure | null>(null);

  const [selected, setSelected] = useState<Selection | null>(() => {
    const state = window.history.state;

    return state?.vault === vault.id && state.handle
      ? { handle: state.handle, path: null, generation: 0, revision: "" }
      : null;
  });

  const [collection, setCollection] = useState<string>(() => {
    const state = window.history.state;

    return state?.vault === vault.id && isString(state.collection)
      ? state.collection
      : PSEUDO_TYPE_ALL;
  });

  const [graph, setGraph] = useState(
    () => window.history.state?.vault === vault.id && Boolean(window.history.state?.graph),
  );

  const [conflict, setConflict] = useState<{
    generation: number;
    revision: string;
    action: Action;
  } | null>(null);

  const path = vaultPath(vault.id);

  const status = useQuery({
    queryKey: ["status", vault.id, visit, epoch],
    enabled: !blocked,
    queryFn: ({ signal }) => api<Status>(path + "/status", signal),
    refetchInterval: 5000,
    refetchOnWindowFocus: "always",
  });

  const refetchStatusRef = useRef(status.refetch);
  refetchStatusRef.current = status.refetch;

  const invalidate = useCallback(
    (error: Failure, action: Action, failedGeneration: number, failedRevision: string) => {
      if (error.status === 409) {
        setConflict({ generation: failedGeneration, revision: failedRevision, action });
        refresh((n) => n + 1);

        return;
      }

      // A 404 on read or chat may mean the vault itself was revoked or removed;
      // revalidate status in place (without unmounting Snapshot on a deleted note).
      if (error.status === 404 && (action === "read" || action === "chat")) {
        void refetchStatusRef.current();

        return;
      }

      if (
        error.status === 403 ||
        (error.status === 404 && action !== "read" && action !== "chat")
      ) {
        setSelected(null);
        setConflict(null);
        block(error);
      }
    },
    [],
  );

  useSidebarShortcut({ desktop: false, disabled: false });
  useEffect(() => {
    function pop(event: PopStateEvent) {
      if (event.state?.rhizomeOverlay) return;

      if (event.state?.vault !== vault.id) return;
      setGraph(Boolean(event.state.graph));
      setCollection(isString(event.state.collection) ? event.state.collection : PSEUDO_TYPE_ALL);
      const handle = event.state.handle;
      setSelected((old) =>
        old?.handle === handle
          ? old
          : handle
            ? { handle, path: null, generation: 0, revision: "" }
            : null,
      );
    }

    window.addEventListener("popstate", pop);

    return () => window.removeEventListener("popstate", pop);
  }, [vault.id]);

  const navigateState = useCallback(
    (next: { note: Selection | null; collection: string; graph: boolean }) => {
      const nextHandle = next.note?.handle ?? null;

      const unchanged =
        (selected?.handle ?? null) === nextHandle &&
        collection === next.collection &&
        graph === next.graph;

      if (!unchanged) {
        const state = window.history.state;
        window.history.pushState(
          {
            visit: state?.visit,
            vault: vault.id,
            handle: nextHandle,
            collection: next.collection,
            graph: next.graph,
          },
          "",
          location.href,
        );
        setCollection(next.collection);
        setGraph(next.graph);
        setSelected(next.note);
        setConflict(null);
      }

      if (isPhone()) setSidebarCollapsed(true);
      closePaneOverlay();
    },
    [vault.id, selected?.handle, collection, graph],
  );

  const snapshot = status.data;
  const revision = snapshot?.revision ?? "";

  const authLost =
    !!blocked ||
    (status.isError &&
      status.error instanceof Failure &&
      (status.error.status === 401 || status.error.status === 403 || status.error.status === 404));

  const sameConflicted =
    !blocked &&
    !status.isError &&
    !!snapshot &&
    !snapshot.stale &&
    !!snapshot.generation &&
    conflict !== null &&
    conflict.generation === snapshot.generation &&
    conflict.revision === revision;

  // Stop automatic browse retry loops when status returns the same conflicted generation.
  const browseStalled = sameConflicted && conflict?.action === "browse";

  const ready =
    !blocked &&
    !status.isError &&
    !!snapshot &&
    !snapshot.stale &&
    !!snapshot.generation &&
    !browseStalled;

  useEffect(() => {
    onReadyChange?.(ready);

    return () => onReadyChange?.(false);
  }, [ready, onReadyChange]);

  const activeSelection: SelectedNote | null =
    ready && selected && !sameConflicted
      ? {
          handle: selected.handle,
          path:
            selected.generation === snapshot.generation && selected.revision === revision
              ? selected.path
              : null,
        }
      : null;

  useEffect(() => {
    if (authLost) {
      setSelected(null);
      setConflict(null);

      return;
    }

    if (browseStalled) return;

    if (!ready) return;

    if (sameConflicted) {
      setSelected(null);
      setConflict(null);

      return;
    }

    if (conflict) setConflict(null);

    if (
      selected &&
      selected.path !== null &&
      (selected.generation !== snapshot.generation || selected.revision !== revision)
    ) {
      setSelected({
        handle: selected.handle,
        path: null,
        generation: snapshot.generation,
        revision,
      });
    }
  }, [
    authLost,
    browseStalled,
    ready,
    sameConflicted,
    conflict,
    selected,
    snapshot?.generation,
    revision,
  ]);

  return (
    <>
      {!ready && (
        <main className="cloud-state">
          <ViewHeader
            lead={<BackToVaults back={back} />}
            title={vault.name}
            titleHint={vault.path}
            about={<VaultSource vault={vault} />}
            facts={READ_ONLY}
          />
          {blocked || status.isError ? (
            <>
              <ErrorNotice error={blocked || status.error} />
              <TextButton
                onClick={() => {
                  block(null);
                  refresh((n) => n + 1);
                }}
              >
                Retry
              </TextButton>
            </>
          ) : browseStalled ? (
            <>
              <p role="status">Waiting for the latest index…</p>
              <TextButton
                onClick={() => {
                  setConflict(null);
                  refresh((n) => n + 1);
                }}
              >
                Retry
              </TextButton>
            </>
          ) : !snapshot ? (
            <p role="status">Checking vault…</p>
          ) : snapshot.stale || !snapshot.generation ? (
            <p role="status">{snapshot.reason || "Waiting for the latest index…"}</p>
          ) : null}
        </main>
      )}
      {ready && (
        <Snapshot
          key={snapshot.generation + ":" + revision + ":" + (snapshot.manifest?.lease ?? "")}
          vault={vault}
          back={back}
          generation={snapshot.generation}
          revision={revision}
          manifest={snapshot.manifest}
          releaseVerifierPubKey={releaseVerifierPubKey}
          note={activeSelection}
          collection={collection}
          graph={graph}
          onNavigate={navigateState}
          invalidate={invalidate}
          chatAvailable={chatAvailable}
          save={save}
        />
      )}
    </>
  );
}

type SnapshotProps = Props & {
  generation: number;
  revision: string;
  manifest?: ReleaseManifest;
  note: SelectedNote | null;
  collection: string;
  graph: boolean;
  onNavigate: (next: { note: Selection | null; collection: string; graph: boolean }) => void;
  invalidate: (error: Failure, action: Action, generation: number, revision: string) => void;
};

function Snapshot({
  vault,
  back,
  generation,
  revision,
  manifest,
  releaseVerifierPubKey,
  note,
  collection,
  graph,
  onNavigate,
  invalidate,
  chatAvailable,
  save,
}: SnapshotProps) {
  const snapshotId = useId();
  const shellRef = useRef<HTMLElement>(null);
  const noteScrollRef = useRef<HTMLDivElement>(null);
  const homeScrollRef = useRef<HTMLDivElement>(null);
  // Kept strictly in snapshot memory so scroll positions clear on vault switch or revocation.
  const scrollPositionsRef = useRef<Map<string, number>>(new Map());
  const [listLimits, setListLimits] = useState<Map<string, number>>(() => new Map());
  const listLimit = listLimits.get(collection) ?? 50;
  const [finder, show] = useState(false);
  const [lifetime] = useState(() => new AbortController());
  useEffect(() => () => lifetime.abort(), [lifetime]);
  useShortcut("k", () => show(true));
  useShortcut("p", () => show(true));

  const { collapsed: sidebarCollapsed } = useWorkbenchSidebar();
  const panes = useShellPanes();

  const request = useCallback(
    async <T,>(
      action: "search" | "read" | "chat" | "browse",
      body: Record<string, string | number>,
      signal?: AbortSignal,
    ) => {
      const scope = signal ? AbortSignal.any([signal, lifetime.signal]) : lifetime.signal;

      try {
        const result = await api<T & { generation: number }>(
          vaultPath(vault.id) + "/" + action,
          scope,
          {
            generation,
            ...body,
          },
        );

        scope.throwIfAborted();

        if (result.generation !== generation) throw new Failure(409);

        return result;
      } catch (error) {
        if (!scope.aborted && error instanceof Failure)
          invalidate(error, action, generation, revision);
        throw error;
      }
    },
    [vault.id, lifetime, generation, revision, invalidate],
  );

  const runE2E = useCallback(
    async <T extends { generation: number }>(
      action: "search" | "read" | "browse",
      fn: (scope: AbortSignal) => Promise<T>,
      signal?: AbortSignal,
    ) => {
      const scope = signal ? AbortSignal.any([signal, lifetime.signal]) : lifetime.signal;

      try {
        const result = await fn(scope);

        scope.throwIfAborted();

        if (result.generation !== generation) throw new Failure(409);

        return result;
      } catch (error) {
        if (!scope.aborted && error instanceof Failure)
          invalidate(error, action, generation, revision);
        throw error;
      }
    },
    [lifetime, generation, revision, invalidate],
  );

  const directory = useQuery({
    queryKey: ["browse", snapshotId],
    staleTime: Infinity,
    retry: false,
    queryFn: async ({ signal }) => {
      const entries: Entry[] = [];
      let offset = 0;

      do {
        const page = manifest
          ? await runE2E(
              "browse",
              (scope) => e2eBrowse(vault.id, manifest, releaseVerifierPubKey, offset, scope),
              signal,
            )
          : await request<Page>("browse", { offset }, signal);

        entries.push(...page.results);

        if (page.next !== 0 && page.next <= offset) throw new Failure(503);
        offset = page.next;
      } while (offset);

      return entries;
    },
  });

  const notes = directory.data ?? [];
  // Until the notes are read, both tabs show how that is going, with Retry.
  const showGraph = graph && directory.isSuccess;
  const [tabs, setTabs] = useState<Array<Note & { title?: string }>>([]);

  const byHandle = useMemo(() => new Map(notes.map((n) => [n.handle, n])), [notes]);
  const byPath = useMemo(() => new Map(notes.map((n) => [n.path, n])), [notes]);

  const summary = useMemo(
    () => buildCloudSummary(notes, directory.isPending),
    [notes, directory.isPending],
  );

  const folderOverview = useMemo(() => buildCloudFolderOverview(notes), [notes]);

  const active = note ? (byHandle.get(note.handle) ?? null) : null;

  const visibleTabs = useMemo(() => {
    const hydrated = tabs.map((tab) => byHandle.get(tab.handle) ?? tab);

    if (active && !hydrated.some((t) => t.handle === active.handle)) {
      return [...hydrated, active];
    }

    return hydrated;
  }, [tabs, byHandle, active]);

  const stripTabs = useMemo<Tab[]>(
    () => [
      { id: "home", kind: "home" },
      ...visibleTabs.map((item) => ({
        id: item.handle,
        kind: "note" as const,
        path: item.path,
        title: label(item),
        dirty: false,
      })),
    ],
    [visibleTabs],
  );

  const openNote = useCallback(
    (next: Note, options?: { beside?: boolean }) => {
      const handle = stableHandle(next.handle);

      if (!handle) return;
      const item = byHandle.get(handle) ?? { ...next, handle };
      setTabs((old) => (old.some((n) => n.handle === handle) ? old : [...old, item]));

      if (!options?.beside) {
        onNavigate({
          note: { handle, path: item.path, generation, revision },
          collection,
          graph: false,
        });
      }
    },
    [byHandle, onNavigate, generation, revision, collection],
  );

  const openByPath = useCallback(
    (notePath: string) => {
      const item = byPath.get(notePath);

      if (item) openNote(item);
    },
    [byPath, openNote],
  );

  const selectCollection = useCallback(
    (nextCollection: string, showGraph = false) => {
      onNavigate({ note: null, collection: nextCollection, graph: showGraph });
    },
    [onNavigate],
  );

  const activateTab = useCallback(
    (id: string) => {
      if (id === "home") {
        onNavigate({ note: null, collection, graph });

        return;
      }

      const target = visibleTabs.find((t) => t.handle === id) ?? byHandle.get(id);

      if (target) openNote(target);
    },
    [onNavigate, collection, graph, visibleTabs, byHandle, openNote],
  );

  const closeTab = useCallback(
    (id: string) => {
      setTabs((old) => old.filter((n) => n.handle !== id));

      if (note?.handle === id) {
        const remaining = visibleTabs.filter((t) => t.handle !== id);
        const fallback = remaining.at(-1);

        if (fallback) {
          onNavigate({
            note: { handle: fallback.handle, path: fallback.path, generation, revision },
            collection,
            graph: false,
          });
        } else {
          onNavigate({ note: null, collection, graph: false });
        }
      }
    },
    [note?.handle, visibleTabs, onNavigate, generation, revision, collection],
  );

  const search = useCallback(
    async (query: string, signal: AbortSignal) => {
      if (!query.trim()) return [];

      const trimmed = query.trim();

      const { results } = manifest
        ? await runE2E(
            "search",
            (scope) => e2eSearch(vault.id, manifest, releaseVerifierPubKey, trimmed, scope),
            signal,
          )
        : await request<{ results: Note[] }>("search", { query: trimmed }, signal);

      return (results ?? []).map((item) => {
        const known = byHandle.get(item.handle);
        const pathValue = item.path || known?.path || item.handle;

        return {
          ...item,
          path: pathValue,
          id: item.handle,
          title: known?.title || pathValue.split("/").pop() || pathValue,
          kind: "note" as const,
          titleMatches: [],
          pathMatches: [],
        };
      });
    },
    [request, runE2E, manifest, vault.id, releaseVerifierPubKey, byHandle],
  );

  const content = useQuery({
    queryKey: ["read", snapshotId, note?.handle],
    enabled: !!note,
    queryFn: ({ signal }) => {
      const handle = note?.handle ?? "";

      return manifest
        ? runE2E(
            "read",
            (scope) => e2eRead(vault.id, manifest, releaseVerifierPubKey, handle, scope),
            signal,
          )
        : request<{ content: string; path?: string }>("read", { handle }, signal);
    },
  });

  const consent = useMutation({
    mutationFn: () =>
      api<Vault>(vaultPath(vault.id) + "/consent", lifetime.signal, { enabled: !vault.chat }),
    onSuccess: (updated) => {
      if (!lifetime.signal.aborted) save(updated);
    },
    onError: (error) => {
      if (!lifetime.signal.aborted && error instanceof Failure)
        invalidate(error, "consent", generation, revision);
    },
  });

  const hasNoteContext = Boolean(note && content.isSuccess);
  useEffect(() => {
    setPaneOwnContent(hasNoteContext);

    if (hasNoteContext) setPaneChat(false);

    return () => setPaneOwnContent(false);
  }, [hasNoteContext]);

  // `]` toggles the right context pane on a note, matching desktop NotesShell.
  useEffect(() => {
    if (!hasNoteContext) return;

    const onKeyDown = (event: KeyboardEvent) => {
      if (
        event.defaultPrevented ||
        event.metaKey ||
        event.ctrlKey ||
        event.altKey ||
        event.key !== "]" ||
        typingIn(event.target)
      )
        return;
      event.preventDefault();
      togglePaneOpen();
    };

    window.addEventListener("keydown", onKeyDown);

    return () => window.removeEventListener("keydown", onKeyDown);
  }, [hasNoteContext]);

  const paneOpen = hasNoteContext && !panes.paneCollapsed;

  // Restore saved scroll positions within the authorized snapshot once content renders.
  useLayoutEffect(() => {
    if (!note || !content.isSuccess || !noteScrollRef.current) return;
    const saved = scrollPositionsRef.current.get(`note:${note.handle}`);

    if (saved !== undefined) noteScrollRef.current.scrollTop = saved;
  }, [note?.handle, content.isSuccess]);

  useLayoutEffect(() => {
    if (note || graph || directory.isPending || !homeScrollRef.current) return;
    homeScrollRef.current.scrollTop = scrollPositionsRef.current.get(`home:${collection}`) ?? 0;
  }, [note, graph, collection, directory.isPending]);

  const headings = useMemo(
    () => (content.isSuccess ? extractHeadings(content.data.content) : []),
    [content.isSuccess, content.data?.content],
  );

  const jumpHeading = useCallback((id: string) => {
    const target = noteScrollRef.current?.querySelector<HTMLElement>(`#${CSS.escape(id)}`);
    target?.scrollIntoView({ behavior: "smooth", block: "start" });

    if (isPhone()) togglePaneOpen(true);
  }, []);

  const all = collection === PSEUDO_TYPE_ALL;

  const removed =
    content.isError && content.error instanceof Failure && content.error.status === 404;

  const title = content.isSuccess ? active?.path || note?.path || content.data.path : null;
  const headed = content.isSuccess && headingFromContent(content.data.content) !== null;

  const filteredNotes = useMemo(
    () => (all ? notes : notes.filter((n) => collectionOf(n) === collection)),
    [notes, collection, all],
  );

  const soloHome = visibleTabs.length === 0;
  const activeTabId = note ? note.handle : "home";
  const shellStyle: ShellStyle = { "--pane-width": `${panes.paneWidth}px` };

  const solSection = (chatAvailable || vault.chat) && (
    <Section
      title="Sol Medium"
      className="cloud-sol"
      controls={
        <button
          type="button"
          className="button"
          disabled={consent.isPending}
          onClick={() => consent.mutate()}
        >
          {vault.chat ? "Disable chat" : "Enable chat"}
        </button>
      }
    >
      <p>
        When you ask, Rhizome sends your question and the selected note to Sol Medium. Each question
        stands alone. Sol can’t use tools or change your vault. This setting applies only to you in
        this vault.
      </p>
      <ErrorNotice error={consent.error} />
      {!chatAvailable ? (
        <p>Chat is unavailable.</p>
      ) : (
        vault.chat &&
        !consent.isPending &&
        note &&
        content.isSuccess && (
          <Question
            key={note.handle}
            send={(question, signal) =>
              request<{ answer: string }>("chat", { handle: note.handle, question }, signal)
            }
          />
        )
      )}
    </Section>
  );

  return (
    <main
      ref={shellRef}
      className="workspace workspace--ontology workbench notes-shell cloud-workbench"
      aria-label="Notes workspace"
      style={shellStyle}
    >
      <WorkbenchSidebar title={vault.name} titleHint={vault.path}>
        <NotesLeftRail
          active={!sidebarCollapsed}
          localQueries={false}
          localPersistence
          persistState={false}
          defaultExpandGroups
          vaultKey={`cloud:${vault.id}`}
          summary={summary}
          selectedType={collection}
          activeCollection={!note ? collection : null}
          activeViewID={null}
          editSession={null}
          touchedPaths={EMPTY_TOUCHED}
          onSelectCollection={(name) => selectCollection(name, false)}
          folderOverview={folderOverview}
          filesLoading={directory.isPending}
          filesError={directory.isError}
          currentNotePath={active?.path ?? null}
          onOpenNote={openByPath}
        />
      </WorkbenchSidebar>
      <div className="workbench__panel notes-shell__frame cloud-frame">
        <div className="notes-shell__tabs-row" hidden={soloHome}>
          <NoteTabStrip
            tabs={stripTabs}
            activeId={activeTabId}
            onActivate={activateTab}
            onClose={closeTab}
            hidden={soloHome}
          />
          {note && (
            <div className="cloud-note-tools">
              <HeaderTool
                icon={<Search {...ICON} />}
                label="Search notes"
                hint={SEARCH_KEY}
                onClick={() => show(true)}
              />
              <button
                type="button"
                className="cloud-pane-toggle"
                data-cloud-pane-toggle
                aria-label={paneOpen ? "Hide right pane" : "Show right pane"}
                aria-expanded={paneOpen}
                aria-keyshortcuts="]"
                title={paneOpen ? "Hide right pane (])" : "Show right pane (])"}
                disabled={!content.isSuccess}
                onClick={(event) => {
                  event.currentTarget.focus();
                  togglePaneOpen();
                }}
              >
                <PanelIcon side="right" />
              </button>
            </div>
          )}
        </div>
        <div className="notes-shell__body">
          <div className="notes-shell__note-surfaces">
            <section className="notes-shell__panel is-active">
              {!note ? (
                <div className={all ? "home-workspace" : "type-workspace"}>
                  <div className="home-workspace__header-slot">
                    <ViewHeader
                      lead={<BackToVaults back={back} />}
                      title={all ? vault.name : collection}
                      titleHint={vault.path}
                      count={directory.isSuccess ? filteredNotes.length : undefined}
                      about={<VaultSource vault={vault} revision={revision} />}
                      tools={
                        <HeaderTool
                          icon={<Search {...ICON} />}
                          label="Search notes"
                          hint={SEARCH_KEY}
                          onClick={() => show(true)}
                        />
                      }
                      tabs={
                        <>
                          <ViewSelector
                            target={HOME_VIEW_TARGET}
                            selectedId={graph ? "graph" : "notes"}
                            onSelect={(id) => selectCollection(collection, id === "graph")}
                          />
                          {READ_ONLY}
                        </>
                      }
                    />
                  </div>
                  <div
                    ref={homeScrollRef}
                    className={`home-workspace__body cloud-home-body${showGraph ? " is-graph" : ""}`}
                    onScroll={(event) => {
                      if (!graph) {
                        scrollPositionsRef.current.set(
                          `home:${collection}`,
                          event.currentTarget.scrollTop,
                        );
                      }
                    }}
                  >
                    {showGraph ? (
                      <CloudVaultGraph
                        notes={notes}
                        selectedCollection={collection}
                        open={openNote}
                      />
                    ) : (
                      <>
                        <CloudNoteList
                          notes={filteredNotes}
                          collection={collection}
                          status={sectionStatus(directory)}
                          open={openNote}
                          limit={listLimit}
                          onShowMore={() =>
                            setListLimits((prev) => {
                              const next = new Map(prev);
                              next.set(collection, (prev.get(collection) ?? 50) + 50);

                              return next;
                            })
                          }
                        />
                        {!graph && solSection}
                      </>
                    )}
                  </div>
                </div>
              ) : (
                <article className="ontology-pane cloud-note-pane" key={note.handle}>
                  <div className="ontology-pane__body">
                    <div
                      ref={noteScrollRef}
                      className="ontology-pane__main cloud-note-scroll"
                      onScroll={(event) => {
                        if (content.isSuccess) {
                          scrollPositionsRef.current.set(
                            `note:${note.handle}`,
                            event.currentTarget.scrollTop,
                          );
                        }
                      }}
                    >
                      <div className="note-page">
                        <header className="ontology-identity">
                          <div className="ontology-identity__row">
                            {active?.collection && (
                              <button
                                type="button"
                                className="cloud-type-link"
                                onClick={() => selectCollection(active.collection, false)}
                              >
                                <TypeChip name={active.collection}>{active.collection}</TypeChip>
                              </button>
                            )}
                            {title && headed && (
                              <MiddleTruncate
                                className="ontology-pane__toolbar-path"
                                text={title}
                              />
                            )}
                            <span className="cloud-fact">
                              <GitBranch {...ICON} size={13} />
                              {vault.branch}
                              {revision ? ` · ${revision.slice(0, 8)}` : ""}
                            </span>
                            <span className="cloud-fact">
                              <Eye {...ICON} size={13} />
                              Read-only
                            </span>
                          </div>
                          {title && !headed && (
                            <h2 className="ontology-identity__title">{title}</h2>
                          )}
                        </header>
                        <div className="note-page__text">
                          {content.isPending ? (
                            <p role="status">Opening note…</p>
                          ) : removed ? (
                            <p role="status">This note is no longer available in this revision.</p>
                          ) : content.isError ? (
                            <>
                              <ErrorNotice error={content.error} />
                              <TextButton onClick={() => content.refetch()}>Retry</TextButton>
                            </>
                          ) : (
                            <>
                              {!title && !headed && (
                                <p role="status">Note path unavailable for this revision.</p>
                              )}
                              <Document
                                body={content.data.content}
                                notes={notes}
                                handle={note.handle}
                                open={openNote}
                              />
                            </>
                          )}
                        </div>
                        {content.isSuccess && !paneOpen && (
                          <CloudInlineConnections
                            notes={notes}
                            handle={note.handle}
                            open={openNote}
                          />
                        )}
                        {solSection}
                      </div>
                    </div>
                  </div>
                </article>
              )}
            </section>
            {note && content.isSuccess && (
              <CloudRightPane
                notes={notes}
                handle={note.handle}
                headings={headings}
                open={paneOpen}
                overlay={panes.paneOverlay}
                onClose={() => togglePaneOpen()}
                onOpen={openNote}
                onJumpHeading={jumpHeading}
                resizeHandle={
                  panes.paneOverlay ? null : (
                    <PanelResizeHandle
                      label="Resize right pane"
                      range={PANE_RANGE}
                      value={panes.paneWidth}
                      edge="start"
                      cssVar="--pane-width"
                      target={shellRef}
                      onResize={panes.setPaneWidth}
                    />
                  )
                }
              />
            )}
          </div>
        </div>
      </div>
      <FinderPalette
        open={finder}
        label="Search notes"
        placeholder="Search this vault…"
        search={search}
        emptyText={() => "No matching notes."}
        onOpen={(item) => openNote(item)}
        onClose={() => show(false)}
      />
    </main>
  );
}

function Question({
  send,
}: {
  send: (question: string, signal: AbortSignal) => Promise<{ answer: string }>;
}) {
  const [text, edit] = useState("");
  const [lifetime] = useState(() => new AbortController());
  useEffect(() => () => lifetime.abort(), [lifetime]);
  const chat = useMutation({ mutationFn: (question: string) => send(question, lifetime.signal) });

  return (
    <form
      className="question"
      onSubmit={(e) => {
        e.preventDefault();

        if (text.trim() && !chat.isPending) chat.mutate(text.trim());
      }}
    >
      <label>
        Ask about this note
        <textarea
          rows={3}
          disabled={chat.isPending}
          value={text}
          onChange={(e) => {
            chat.reset();
            edit(e.target.value);
          }}
        />
      </label>
      <button className="button button--primary" disabled={!text.trim() || chat.isPending}>
        {chat.isPending ? "Asking…" : "Ask Sol"}
      </button>
      {chat.error instanceof Failure && chat.error.status === 404 ? (
        <p role="alert">This note is no longer available in this revision.</p>
      ) : (
        <ErrorNotice error={chat.error} />
      )}
      {chat.isSuccess && <pre aria-live="polite">{chat.data.answer}</pre>}
    </form>
  );
}
