import { skipToken, useQuery } from "@tanstack/react-query";
import { MessageSquare, Search } from "lucide-react";
import { type CSSProperties, lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";

import type { TasksLiveState } from "../api/tasks";
import { getStatus } from "../api/client";
import { vaultLabel } from "../lib/labels";
import { queryKeys } from "../api/queryKeys";
import { ActivityIndicator, DesktopActivityPopover } from "./ActivityIndicator";
import { useBackgroundActivities } from "./backgroundActivity";
import { AgentWorkspace } from "./AgentWorkspace";
import { useAgentSettingsChanged } from "./agent/ChatAgentControls";
import { BareHTMLNote } from "./BareHTMLNote";
import {
  type DesktopActivityItem,
  desktopTaskKey,
  desktopTitleWithMeta,
  inDesktop,
  restoreDesktopViewState,
  type Section,
  useDesktopCommands,
  useDesktopRequest,
  useDesktopViewState,
  useDesktopViewStateReady,
  whenDesktopReceivesTaskBatch,
} from "./desktopHost";
import { desktopTasks, useDesktopTasks } from "./desktopTasks";
import { sectionFromShortcut, SectionSwitcher } from "./SectionSwitcher";
import { applyDesktopSidebar, useWorkbenchSidebar } from "./sidebarState";
import {
  isSidebarShortcut,
  PanelIcon,
  SidebarToggle,
  useSidebarShortcut,
  WorkbenchSidebar,
} from "./WorkbenchSidebar";
import { ErrorBoundary } from "./ErrorBoundary";
import { ExplorerWorkspace } from "./ExplorerWorkspace";
import { FinderQuickOpen, openFinder } from "./FinderQuickOpen";
import { StarterReadiness } from "./StarterReadiness";
import { IndexReadyBanner } from "./IndexReadyBanner";
import { KeyboardShortcuts, typingIn } from "./KeyboardShortcuts";
import { rememberPageBesideChat } from "./chat/openBeside";
import { notifyLocationChange, useLocationSnapshot } from "./locationStore";
import { NotesShell } from "./NotesShell";
import { TypeLabelsProvider } from "./typeLabels";
import { NOTES_ROOT_PATH, parseNotesLocation } from "./notesRoute";
import { IndexingScope } from "./IndexingCover";
import { OntologyAtlasWorkspace } from "./OntologyAtlasWorkspace";
import { isOntologyPath, ONTOLOGY_ROOT_PATH } from "./ontologyRoute";
import { CitationCapture, CitePickToggle } from "./citations/CitationCapture";
import { togglePicking, useCaptureState } from "./citations/citeCapture";
import { usePageTools } from "./pageTools";
import {
  ChatDrawer,
  isChatShortcut,
  isPaneKey,
  PaneToggle,
  toggleChatPane,
  togglePane,
  useChatCitationReceiver,
  useChatShortcut,
} from "./ChatDrawer";
import { FullWindowToggle } from "./FullWindowToggle";
import { postFullWindow, setFullWindow, useFullWindow } from "../views/fullWindow";
import { setChatAvailable, setChatReturnTo } from "./chat/chatSession";
import { CitationSourceStatus } from "./chat/CitationParts";
import { setPaneOwnContent, usePhone, useShellPanes } from "./shellPanes";
import { OntologyEditSessionProvider } from "./useOntologyEditSession";
import { isTasksPath, navigateTasks, TASKS_ROOT_PATH } from "./tasks/tasksRoute";
import { TasksWorkspace } from "./tasks/TasksWorkspace";
import { summaryCountsKnown, useOntologySummaryQuery, useValidationQuery } from "./useNotesQueries";
import { ValidationIssueBadge } from "./validation/ValidationIssueBadge";
import { validationHealth } from "./validation/validationPresentation";

type Route = Section;

const GraphQLExplorer = lazy(() => import("./GraphQLExplorer"));

/** Cuts at a code point, so the Desktop's JSON decoder never sees half a surrogate pair. */
function truncate(text: string, limit: number): string {
  return Array.from(text).slice(0, limit).join("");
}

function isExplorerPath(pathname: string): boolean {
  return pathname === "/explorer" || pathname.startsWith("/explorer/");
}

function isNotesPath(pathname: string): boolean {
  return pathname === NOTES_ROOT_PATH || pathname.startsWith(`${NOTES_ROOT_PATH}/`);
}

function isAgentPath(pathname: string): boolean {
  return pathname === "/agent" || pathname.startsWith("/agent/");
}

function isGraphQLPath(pathname: string): boolean {
  return pathname === "/graphql" || pathname.startsWith("/graphql/");
}

function normalizeRouteLocation(): Route {
  const { pathname } = window.location;

  if (pathname === "/") {
    window.history.replaceState({}, "", NOTES_ROOT_PATH);

    return "notes";
  }

  if (isExplorerPath(pathname)) return "explorer";

  if (isAgentPath(pathname)) return "agent";

  if (isTasksPath(pathname)) return "tasks";

  if (isGraphQLPath(pathname)) return "graphql";

  if (isOntologyPath(pathname)) return "ontology";

  if (isNotesPath(pathname)) return "notes";
  window.history.replaceState({}, "", NOTES_ROOT_PATH);

  return "notes";
}

function navigateTo(next: Route) {
  const url =
    next === "notes"
      ? NOTES_ROOT_PATH
      : next === "ontology"
        ? ONTOLOGY_ROOT_PATH
        : next === "agent"
          ? "/agent"
          : next === "tasks"
            ? TASKS_ROOT_PATH
            : next === "graphql"
              ? "/graphql"
              : "/explorer";

  window.history.pushState({}, "", url);
  notifyLocationChange();
}

/** Runs a project search; it opens in the Notes workspace's search tab. */
function runProjectSearch(text: string) {
  const query = text.trim();

  if (!query) return;
  const { pathname } = window.location;
  const page = isNotesPath(pathname) ? pathname : NOTES_ROOT_PATH;
  // The page's own params, such as its open record, say nothing about a new search.
  window.history.pushState({}, "", `${page}?${new URLSearchParams({ search: query }).toString()}`);
  notifyLocationChange();
}

function openIssues() {
  window.history.pushState({}, "", "/notes/issues");
  notifyLocationChange();
}

const isSearchShortcut = (event: KeyboardEvent) =>
  (event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k";

/**
 * While a custom view has the whole window, Esc gives it back unless something
 * used the key, and the sidebar, pane, chat, and search shortcuts give it back
 * instead of acting on hidden chrome. The kit answers Esc pressed inside a view.
 */
function useFullWindowKeys(full: boolean, desktop: boolean) {
  useEffect(() => {
    if (!full) return;

    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        if (event.isComposing || typingIn(event.target)) return;
        // After every listener has had it.
        window.setTimeout(() => {
          if (!event.defaultPrevented) setFullWindow(false);
        });

        return;
      }

      if (
        isSidebarShortcut(event, desktop) ||
        isChatShortcut(event) ||
        isPaneKey(event) ||
        isSearchShortcut(event)
      ) {
        event.preventDefault();
        event.stopImmediatePropagation();
        setFullWindow(false);
      }
    };

    // Capture, so the chrome's own handlers never act on chrome that is hidden.
    window.addEventListener("keydown", onKeyDown, true);

    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [full, desktop]);
}

function GlobalSearch({ route, phone }: { route: Route; phone: boolean }) {
  const snapshot = useLocationSnapshot();
  const inputRef = useRef<HTMLInputElement>(null);
  const [value, setValue] = useState("");

  useEffect(() => {
    if (route !== "notes") {
      setValue("");

      return;
    }

    setValue(new URLSearchParams(snapshot.search).get("search") || "");
  }, [route, snapshot.search]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();

        if (phone) {
          openFinder();
        } else {
          inputRef.current?.focus();
          inputRef.current?.select();
        }
      }
    };

    window.addEventListener("keydown", onKeyDown);

    return () => window.removeEventListener("keydown", onKeyDown);
  }, [phone]);

  if (phone) return null;

  return (
    <form
      className="app-shell__global-search"
      role="search"
      aria-label="Project search"
      onSubmit={(event) => {
        event.preventDefault();
        runProjectSearch(value);
      }}
    >
      <svg
        viewBox="0 0 16 16"
        aria-hidden="true"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.5"
      >
        <circle cx="7" cy="7" r="4.5" />
        <path d="m10.5 10.5 3 3" strokeLinecap="round" />
      </svg>
      <input
        ref={inputRef}
        type="search"
        aria-label="Search this project"
        placeholder="Search this project…"
        value={value}
        onChange={(event) => setValue(event.target.value)}
      />
      <kbd>⌘K</kbd>
    </form>
  );
}

function VaultTools() {
  const summaryQuery = useOntologySummaryQuery();
  const validationQuery = useValidationQuery();
  const summary = summaryQuery.data;
  const issueCount = validationQuery.data?.snapshot?.issueCount;
  const health = validationHealth(validationQuery.data ?? null);

  return (
    <div className="app-shell__notes-tools">
      {/* Unknown counts stay hidden rather than reading as zero, as while the
          first index after a start is still rebuilding. */}
      {/* Each figure names its scope: typed notes, and note types (the types
          Overview counts; embedded types such as user stories are not notes). */}
      {summary && summaryCountsKnown(summary) && (
        <span className="app-shell__vault-counts">
          <b className="num">{summary.typedNotes}</b> typed notes
          <span aria-hidden="true"> · </span>
          <b className="num">
            {summary.types?.filter((type) => type.role !== "embedded").length ?? 0}
          </b>{" "}
          note types
        </span>
      )}
      <ValidationIssueBadge
        count={issueCount}
        health={health}
        label={issueCount ? `Open ${issueCount} validation issues` : "Open validation status"}
        onClick={openIssues}
        showUnit
      />
    </div>
  );
}

/** Reports the page state the desktop toolbar shows, through the title. */
function DesktopReporter({ route }: { route: Route }) {
  const snapshot = useLocationSnapshot();
  const location = `${snapshot.pathname}${snapshot.search}${snapshot.hash}`;
  const viewState = useDesktopViewState(location);
  const notes = route === "notes";
  const validationQuery = useValidationQuery(notes);
  const search = notes ? new URLSearchParams(snapshot.search).get("search") || "" : "";
  const issues = notes ? (validationQuery.data?.snapshot?.issueCount ?? null) : undefined;
  const health = notes ? validationHealth(validationQuery.data ?? null) : undefined;

  const sidebar = useWorkbenchSidebar();
  // Until the app sends its stored choice, the page's default is not a choice.
  const sidebarCollapsed = sidebar.synced ? sidebar.collapsed : undefined;
  const sidebarToggles = sidebar.synced ? sidebar.toggles : undefined;
  const request = useDesktopRequest();
  const tasks = useDesktopTasks();
  const activities = useBackgroundActivities();

  const activity = useMemo(
    () =>
      activities.length > 0
        ? {
            count: activities.length,
            items: activities.slice(0, 8).map((item) => {
              const entry: DesktopActivityItem = {
                id: truncate(item.id, 120),
                title: truncate(item.title.trim(), 120),
              };

              if (item.detail) entry.detail = truncate(item.detail, 240);

              return entry;
            }),
          }
        : undefined,
    [activities],
  );

  const pane = useShellPanes();
  const paneCollapsed = hasOwnChat(route) ? undefined : pane.paneCollapsed;
  // The page tools the toolbar draws next to its search box.
  const tools = usePageTools();
  const { picking } = useCaptureState();
  const pickOn = hasOwnChat(route) ? undefined : picking;
  const pickDisabled = tools.pickDisabled;
  const fullWindow = useFullWindow();
  const fullWindowShown = route === "notes" && tools.fullWindow ? fullWindow : undefined;
  const titleRevisionRef = useRef(0);
  const reportedTaskKeysRef = useRef<Set<string>>(new Set());
  const initialTasksPendingRef = useRef(true);
  const initialTasksBatchingRef = useRef(false);
  const [taskBatch, setTaskBatch] = useState(0);

  useEffect(() => {
    const activeKeys = new Set((tasks?.items ?? []).map(desktopTaskKey));
    const reportedTaskKeys = reportedTaskKeysRef.current;

    for (const key of reportedTaskKeys) {
      if (!activeKeys.has(key)) reportedTaskKeys.delete(key);
    }

    const report = {
      section: route,
      search,
      location,
      viewState,
      issues,
      health,
      sidebarCollapsed,
      sidebarToggles,
      paneCollapsed,
      pick: pickOn === undefined ? undefined : { on: pickOn, disabled: pickDisabled },
      fullWindow: fullWindowShown,
      request,
      tasks,
      activity,
    };

    const revision =
      window.__RHIZOME_DESKTOP_TASK_ACK__ === true ? ++titleRevisionRef.current : undefined;

    let result = desktopTitleWithMeta(report, reportedTaskKeys, {
      initialTasks: initialTasksBatchingRef.current,
      revision,
    });

    // If the first task list must be split across batches, mark every startup batch as initial
    // so Inbox::reported seeds Seen without firing notifications for already-waiting tasks.
    if (
      tasks !== undefined &&
      initialTasksPendingRef.current &&
      !initialTasksBatchingRef.current &&
      result.hasRemainingUnseenTasks
    ) {
      initialTasksBatchingRef.current = true;
      result = desktopTitleWithMeta(report, reportedTaskKeys, {
        initialTasks: true,
        revision,
      });
    }

    const finishTaskBatch = () => {
      const previousCount = reportedTaskKeys.size;

      for (const key of result.deliveredTaskKeys) reportedTaskKeys.add(key);

      const deliveredNewTask = reportedTaskKeys.size > previousCount;

      if (tasks !== undefined && (!result.hasRemainingUnseenTasks || !deliveredNewTask)) {
        initialTasksPendingRef.current = false;
        initialTasksBatchingRef.current = false;
      }

      return deliveredNewTask && result.hasRemainingUnseenTasks;
    };

    const stopWaiting =
      revision !== undefined && result.deliveredTaskKeys.some((key) => !reportedTaskKeys.has(key))
        ? whenDesktopReceivesTaskBatch(revision, () => {
            if (finishTaskBatch()) setTaskBatch((n) => n + 1);
          })
        : undefined;

    document.title = result.title;

    if (stopWaiting) return stopWaiting;

    if (!finishTaskBatch()) return;

    const timer = window.setTimeout(() => setTaskBatch((n) => n + 1), 0);

    return () => window.clearTimeout(timer);
  }, [
    route,
    search,
    location,
    viewState,
    issues,
    health,
    sidebarCollapsed,
    sidebarToggles,
    paneCollapsed,
    pickOn,
    pickDisabled,
    fullWindowShown,
    request,
    tasks,
    activity,
    taskBatch,
  ]);

  return null;
}

const INDEX_READY_POLL_MS = 1_000;

type BodyStyle = CSSProperties & { "--sidebar-space": string };

function hasOwnChat(route: Route) {
  return route === "agent" || route === "tasks";
}

function PaneShortcuts() {
  useChatShortcut();

  return null;
}

function BrowserSections({ route, compact }: { route: Route; compact: boolean }) {
  // Observe the Tasks workspace's cache without starting a poll in the browser.
  const { data, dataUpdatedAt } = useQuery<TasksLiveState>({
    queryKey: queryKeys.tasks.state(),
    queryFn: skipToken,
  });

  const needs = useMemo(
    () => (data ? desktopTasks(data, new Map(), dataUpdatedAt).needs : 0),
    [data, dataUpdatedAt],
  );

  return (
    <SectionSwitcher route={route} onSelect={navigateTo} tasksNeeds={needs} compact={compact} />
  );
}

export function AppShell() {
  const snapshot = useLocationSnapshot();
  const route = normalizeRouteLocation();

  // `?bare=1` on a note route renders the HTML note without workspace chrome;
  // "Open in browser tab" targets it.
  const bareNote =
    route === "notes" && new URLSearchParams(snapshot.search).get("bare") === "1"
      ? parseNotesLocation(snapshot.pathname, snapshot.search, snapshot.hash)
      : null;

  const [notesVisited, setNotesVisited] = useState(route === "notes");

  useEffect(() => {
    if (!hasOwnChat(route)) rememberPageBesideChat(snapshot.pathname + snapshot.search);
  }, [route, snapshot.pathname, snapshot.search]);

  // The Chat-only pane leaves the section about 640px beside the sidebar.
  const workbenchSidebar = useWorkbenchSidebar();
  // One surface at a time: the sidebar is a drawer, and the bar keeps to one row.
  const phone = usePhone();

  const bodyStyle: BodyStyle = {
    "--sidebar-space": phone || workbenchSidebar.collapsed ? "0px" : `${workbenchSidebar.width}px`,
  };

  const notesSearch =
    route === "notes" &&
    parseNotesLocation(snapshot.pathname, snapshot.search, snapshot.hash).search != null;

  const [desktop] = useState(inDesktop);
  const desktopViewStateReady = useDesktopViewStateReady();
  const [desktopActivityOpen, setDesktopActivityOpen] = useState(false);

  const fullWindow = useFullWindow();
  const pageTools = usePageTools();
  const agentSettingsChanged = useAgentSettingsChanged();

  useDesktopCommands((command) => {
    // The app's toolbar shows the sidebar and right pane; acting on them gives the window back.
    if (command.command === "sidebar" || command.command === "pane" || command.command === "chat")
      setFullWindow(false);

    if (command.command === "section") {
      navigateTo(command.section);
    } else if (command.command === "search") {
      runProjectSearch(command.query);
    } else if (command.command === "issues") {
      openIssues();
    } else if (command.command === "sidebar") {
      applyDesktopSidebar(command.collapsed);
    } else if (command.command === "pane") {
      if (chatHere) togglePane();
    } else if (command.command === "chat") {
      if (chatHere) toggleChatPane();
    } else if (command.command === "task") {
      navigateTasks({ task: command.task });
    } else if (command.command === "activity") {
      setDesktopActivityOpen((open) => !open);
    } else if (command.command === "pick") {
      if (chatHere && !pageTools.pickDisabled) togglePicking();
    } else if (command.command === "full-window") {
      if (route === "notes" && pageTools.fullWindow) setFullWindow(!fullWindow);
    } else if (command.command === "agent-settings") {
      agentSettingsChanged();
    }
  });

  useSidebarShortcut({ desktop, disabled: false });
  useFullWindowKeys(fullWindow, desktop);

  useEffect(() => postFullWindow(fullWindow), [fullWindow]);
  useChatCitationReceiver();

  // Views can hand text to chat wherever the right pane can show it.
  const chatHere = !bareNote?.note && !hasOwnChat(route);

  useEffect(() => {
    if (route !== "agent") setChatReturnTo("");
  }, [route]);

  useEffect(() => {
    setChatAvailable(chatHere);

    return () => setChatAvailable(false);
  }, [chatHere]);

  const isBareNote = Boolean(bareNote?.note);

  // Browser-only section shortcuts (⌥⌘1–6 on macOS, Ctrl+Shift+1–6 elsewhere).
  // In Rhizome Desktop the native Go menu owns these accelerators.
  useEffect(() => {
    if (desktop || isBareNote) return;

    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented) return;
      const section = sectionFromShortcut(event);

      if (!section) return;
      event.preventDefault();

      if (!event.repeat) navigateTo(section);
    };

    window.addEventListener("keydown", onKeyDown);

    return () => window.removeEventListener("keydown", onKeyDown);
  }, [desktop, isBareNote]);

  useEffect(() => {
    if (route === "notes") setNotesVisited(true);
    // Other sections have nothing of their own for the right pane; Notes
    // says what it has while it shows.
    else setPaneOwnContent(false);
  }, [route]);

  // WHY: one status owner at AppShell scope per SPEC-0071.US2.AC3 — do not
  // push a second read into ExplorerWorkspace. The query may refresh after a
  // reconnect/invalidation, while tab switches reuse the same cached value.
  const statusQuery = useQuery({
    queryKey: queryKeys.status(),
    queryFn: getStatus,
    // The event that says the index is ready can arrive while a reply that
    // says it is not is still on its way.
    refetchInterval: ({ state }) =>
      state.data?.indexState === "initializing" && !state.data.indexError
        ? INDEX_READY_POLL_MS
        : false,
  });

  const status = statusQuery.data ?? null;
  const summaryQuery = useOntologySummaryQuery(status !== null && !bareNote?.note);

  const connectionError = statusQuery.isError
    ? "Rhizome could not connect to the local workspace service."
    : null;

  const vaultName = status?.vaultName || null;
  // Every section's sidebar names the vault; Desktop's toolbar names it instead.
  const sidebarTitle = desktop || !vaultName ? null : vaultLabel(vaultName);
  const sidebarHint = status?.vaultPath || null;

  useEffect(() => {
    if (vaultName && !desktop) {
      document.title = `Rhizome · ${vaultLabel(vaultName)}`;
    }
  }, [vaultName, desktop]);

  if (bareNote?.note) {
    return (
      <BareHTMLNote path={bareNote.note} query={bareNote.query} fragment={bareNote.fragment} />
    );
  }

  // Until the status names the vault (and Desktop hands over any live saved
  // view state on a fresh origin), draw an empty page rather than a shell
  // that fills in and shifts. Desktop keeps its opening notice up until the
  // page's first report, which comes from the shell below.
  if (statusQuery.isPending || !desktopViewStateReady)
    return (
      <div className="app-boot" role="status">
        <p>Opening the workspace…</p>
      </div>
    );

  restoreDesktopViewState(status?.vaultPath);

  return (
    <div className="app-shell" data-full-window={fullWindow || undefined}>
      {chatHere && <PaneShortcuts />}
      {desktop ? (
        <>
          <DesktopReporter route={route} />
          <DesktopActivityPopover
            open={desktopActivityOpen}
            onClose={() => setDesktopActivityOpen(false)}
          />
          <KeyboardShortcuts />
        </>
      ) : (
        <header className="app-shell__nav">
          <div className="app-shell__brand" title={status?.vaultPath || undefined}>
            <span>Rhizome</span>
            {/* Each sidebar names the vault, and GraphQL names it in its own
                header, so the shell's positions never move between sections. */}
            {statusQuery.isError ? <small>Status unavailable</small> : null}
          </div>
          <SidebarToggle />
          <BrowserSections route={route} compact={phone} />
          <GlobalSearch route={route} phone={phone} />
          <div className="app-shell__header-tools">
            {phone ? (
              <button
                type="button"
                className="app-shell__sidebar-toggle"
                aria-label="Search"
                onClick={(event) => {
                  // Safari does not focus a tapped button; the finder returns focus here.
                  event.currentTarget.focus();
                  openFinder();
                }}
              >
                <Search aria-hidden="true" strokeWidth={1.6} />
              </button>
            ) : null}
            {route === "notes" && pageTools.fullWindow ? (
              <FullWindowToggle className="app-shell__full-window" />
            ) : null}
            {chatHere ? <CitePickToggle disabled={pageTools.pickDisabled} /> : null}
            <ActivityIndicator />
            {phone ? null : <VaultTools />}
            {phone && chatHere ? (
              <button
                type="button"
                className="app-shell__sidebar-toggle"
                aria-label="Chat"
                onClick={(event) => {
                  event.currentTarget.focus();
                  toggleChatPane();
                }}
              >
                <MessageSquare aria-hidden="true" strokeWidth={1.6} />
              </button>
            ) : null}
            {phone && hasOwnChat(route) ? null : route === "tasks" ? (
              <button
                type="button"
                className="app-shell__sidebar-toggle chat-toggle"
                aria-label="Show right pane"
                title="Tasks and Agent pages include their own chat"
                disabled
              >
                <PanelIcon side="right" />
              </button>
            ) : (
              <PaneToggle disabled={!chatHere} />
            )}
          </div>
        </header>
      )}
      {connectionError && (
        <div className="app-shell__connection" role="alert">
          <div>
            <strong>Workspace unavailable</strong>
            <span>{connectionError} Data shown below may be incomplete.</span>
          </div>
          <button type="button" onClick={() => void statusQuery.refetch()}>
            Retry connection
          </button>
        </div>
      )}
      <StarterReadiness />
      <IndexReadyBanner status={status} rebuilding={summaryQuery.data?.rebuilding} />
      <div className="app-shell__body" style={bodyStyle}>
        {/* Below the notices, which still show in full window. */}
        {fullWindow && <FullWindowToggle className="app-shell__full-window-exit" />}
        <div className="app-shell__main">
          <OntologyEditSessionProvider vaultKey={status?.vaultPath || null}>
            <ErrorBoundary resetKey={route} label="Rhizome could not render this view">
              {notesVisited || route === "notes" ? (
                <div
                  className="app-shell__route-surface"
                  hidden={route !== "notes"}
                  inert={route === "notes" ? undefined : true}
                >
                  <TypeLabelsProvider>
                    <NotesShell active={route === "notes"} />
                  </TypeLabelsProvider>
                </div>
              ) : null}
              {route === "notes" ? null : route === "ontology" ? (
                <IndexingScope>
                  <OntologyAtlasWorkspace sidebarTitle={sidebarTitle} sidebarHint={sidebarHint} />
                </IndexingScope>
              ) : route === "agent" ? (
                <AgentWorkspace sidebarTitle={sidebarTitle} sidebarHint={sidebarHint} />
              ) : route === "tasks" ? (
                <TasksWorkspace sidebarTitle={sidebarTitle} sidebarHint={sidebarHint} />
              ) : route === "graphql" ? (
                <Suspense
                  fallback={
                    <div className="workspace workbench graphql-workspace">
                      <WorkbenchSidebar title={sidebarTitle} titleHint={sidebarHint}>
                        {null}
                      </WorkbenchSidebar>
                      <main className="workbench__panel graphql-explorer" />
                    </div>
                  }
                >
                  <GraphQLExplorer
                    vaultName={vaultName}
                    sidebarTitle={sidebarTitle}
                    sidebarHint={sidebarHint}
                  />
                </Suspense>
              ) : (
                <IndexingScope>
                  <ExplorerWorkspace
                    vaultName={vaultName ?? ""}
                    sidebarTitle={sidebarTitle}
                    sidebarHint={sidebarHint}
                  />
                </IndexingScope>
              )}
            </ErrorBoundary>
          </OntologyEditSessionProvider>
        </div>
        {/* Notes hosts Chat in its own pane, except on search, which hides the
            note surfaces that pane sits in. */}
        {!chatHere || (route === "notes" && !notesSearch) ? null : <ChatDrawer />}
      </div>
      <FinderQuickOpen onSearchAll={runProjectSearch} />
      <CitationCapture />
      <CitationSourceStatus />
    </div>
  );
}
