import { GraphPanel } from "./body/NoteRailGraph";
import { ChatHeaderActions, ChatPanel } from "./ChatDrawer";
import { setPaneChat, usePhone } from "./shellPanes";
import {
  type KeyboardEvent,
  type ReactNode,
  useCallback,
  useEffect,
  useRef,
  useState,
} from "react";

import type { OntologyEditSessionResponse, RenderedSection, StructuralNode } from "../api/types";
import { tabKeyTarget, trapTab, useModalOverlayFocus } from "./focusManagement";
import type { NoteTabContext } from "./noteTabContext";
import { NotesSidebarInfo } from "./NotesSidebarInfo";
import { InfoBand } from "./body/NoteInfoRows";
import { useFocusedWorkspaceGraphQuery } from "./useNotesQueries";
import { DisclosureChevron } from "./DisclosureChevron";
import { notifyDesktopViewState } from "./desktopHost";

type RailTab = "info" | "graph";

type OpenTarget = "current" | "stack" | "beside";

const RAIL_TAB_KEY = "rhizome:notes:right-rail:tab:v1";

const RAIL_TABS: Array<{ id: RailTab; label: string }> = [
  { id: "info", label: "Info" },
  { id: "graph", label: "Graph" },
];

function isRailTab(value: string | null): value is RailTab {
  return RAIL_TABS.some((tab) => tab.id === value);
}

function readTab(): RailTab {
  if (typeof window === "undefined") return "info";

  try {
    const stored = window.sessionStorage.getItem(RAIL_TAB_KEY);

    return isRailTab(stored) ? stored : "info";
  } catch {
    return "info";
  }
}

function writeSessionValue(key: string, value: string): void {
  if (typeof window === "undefined") return;

  try {
    window.sessionStorage.setItem(key, value);
    notifyDesktopViewState(key);
  } catch {
    // Session storage is optional in private browsing and embedded contexts.
  }
}

function containsSection(section: RenderedSection, id: string | null): boolean {
  return (
    id !== null &&
    (section.id === id || (section.children || []).some((child) => containsSection(child, id)))
  );
}

function flattenOutline(sections: RenderedSection[]): RenderedSection[] {
  return sections.flatMap((section) => [section, ...flattenOutline(section.children || [])]);
}

function scrollParent(element: HTMLElement): HTMLElement | null {
  for (let current = element.parentElement; current; current = current.parentElement) {
    const overflow = getComputedStyle(current).overflowY;

    if (overflow === "auto" || overflow === "scroll") return current;
  }

  return null;
}

const USER_SCROLL_EVENTS = ["wheel", "touchstart", "keydown", "pointerdown"] as const;

/**
 * Tracks the section at the top of the note's scroll viewport. A clicked
 * section stays current until the user scrolls, so a short section near the
 * end of the note, which never reaches the top, still shows as current.
 */
function useCurrentSection(
  outline: NoteTabContext["outline"],
): [string | null, (section: RenderedSection) => void] {
  const [current, setCurrent] = useState<string | null>(null);
  const pinned = useRef(false);

  useEffect(() => {
    const { target } = outline;

    if (!target) return;
    const sections = flattenOutline(outline.sections);
    let frame = 0;

    const update = () => {
      frame = 0;

      if (pinned.current) return;
      const targets = sections.map((section) => ({ id: section.id, element: target(section) }));
      const first = targets.find((entry) => entry.element)?.element;
      const scroller = first ? scrollParent(first) : null;

      if (!scroller) return;
      const top = scroller.getBoundingClientRect().top + 32;
      let next: string | null = null;

      for (const { id, element } of targets) {
        // A section inside a collapsed disclosure is not on screen; the
        // disclosure's own heading is, so only ancestors count.
        if (!element || element.parentElement?.closest("details:not([open])")) continue;

        if (element.getBoundingClientRect().top <= top) next = id;
      }

      setCurrent(next);
    };

    const schedule = () => {
      if (!frame) frame = requestAnimationFrame(update);
    };

    // Section targets register as the note renders, so start on the next
    // frame and follow any scroll (capture sees non-bubbling element scrolls).
    const release = () => {
      pinned.current = false;
    };

    schedule();
    document.addEventListener("scroll", schedule, { capture: true, passive: true });
    // Opening or closing a section moves everything after it; `toggle` does not bubble.
    document.addEventListener("toggle", schedule, { capture: true });
    USER_SCROLL_EVENTS.forEach((type) =>
      document.addEventListener(type, release, { capture: true, passive: true }),
    );

    return () => {
      document.removeEventListener("scroll", schedule, { capture: true });
      document.removeEventListener("toggle", schedule, { capture: true });
      USER_SCROLL_EVENTS.forEach((type) =>
        document.removeEventListener(type, release, { capture: true }),
      );
      cancelAnimationFrame(frame);
    };
  }, [outline]);

  const navigate = useCallback(
    (section: RenderedSection) => {
      outline.navigate(section);
      pinned.current = true;
      setCurrent(section.id);
    },
    [outline],
  );

  return [current, navigate];
}

function OutlineNode({
  section,
  depth,
  current,
  expanded,
  onNavigate,
}: {
  section: RenderedSection;
  depth: number;
  current: string | null;
  /** Whether the sections under this one show at first. */
  expanded: boolean;
  onNavigate: (section: RenderedSection) => void;
}) {
  const children = section.children || [];
  const hasChildren = children.length > 0;
  const [open, setOpen] = useState(expanded);
  // A collapsed parent stands in for its current descendant.
  const isCurrent = section.id === current || (!open && containsSection(section, current));

  return (
    <li
      className={`ontology-outline__node ontology-outline__node--${String(section.level).toLowerCase()}`}
    >
      <div className="ontology-outline__row">
        {hasChildren ? (
          <button
            type="button"
            className={`ontology-outline__toggle ${open ? "is-open" : ""}`}
            onClick={() => setOpen((value) => !value)}
            aria-label={`${open ? "Collapse" : "Expand"} ${section.title}`}
            aria-expanded={open}
          >
            <DisclosureChevron />
          </button>
        ) : (
          <span className="ontology-outline__toggle-placeholder" aria-hidden="true" />
        )}
        <button
          type="button"
          className="ontology-outline__title"
          aria-current={isCurrent ? "location" : undefined}
          onClick={() => onNavigate(section)}
          title={section.title}
        >
          {section.title}
        </button>
      </div>
      {hasChildren && open && (
        <ul className="ontology-outline__children">
          {children.map((child, index) => (
            <OutlineNode
              key={child.id || `${section.id}-${index}`}
              section={child}
              depth={depth + 1}
              current={current}
              expanded={false}
              onNavigate={onNavigate}
            />
          ))}
        </ul>
      )}
    </li>
  );
}

/** A longer outline starts with its top sections alone, so the note's links stay in reach. */
const SHORT_OUTLINE = 16;

function OutlineBand({ context }: { context: NoteTabContext }) {
  const sections = context.outline.sections;
  const [current, navigate] = useCurrentSection(context.outline);

  const length = flattenOutline(sections).length;

  // One heading is the title again, not a way around the page.
  if (length < 2) return null;
  const expanded = length <= SHORT_OUTLINE;

  return (
    <InfoBand title="On this page" count={sections.length}>
      <ul className="ontology-outline">
        {sections.map((section, index) => (
          <OutlineNode
            key={section.id || `root-${index}`}
            section={section}
            depth={0}
            current={current}
            expanded={expanded}
            onNavigate={navigate}
          />
        ))}
      </ul>
    </InfoBand>
  );
}

export type NotesRightRailProps = {
  active?: boolean;
  context: NoteTabContext | null;
  editSession: OntologyEditSessionResponse | null;
  /** The pane is open: something to show, and the user has not closed it. */
  open: boolean;
  /** Below 1200px the pane covers the content instead of narrowing it. */
  overlay?: boolean;
  onClose: () => void;
  onOpen: (path: string, target?: OpenTarget) => void;
  onOpenNode: (node: StructuralNode) => void;
  /** The active tab is a note, whose `context` comes once it is read. */
  note?: boolean;
  /** A collection view has a selected record; the pane renders it into its slot. */
  record?: boolean;
  onRecordSlot?: (element: HTMLElement | null) => void;
  /** The drag handle on the pane's inner edge. */
  resizeHandle?: ReactNode;
  /** PROTOTYPE: the pane shows its Chat tab. */
  chat?: boolean;
};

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

/**
 * The Notes workspace's one right pane (SPEC-0126 US6): Info and Graph for the
 * active note tab, or the record a collection view selected.
 * It renders nothing while closed; NotesShell opens it only when there is
 * something to show.
 */
export function NotesRightRail({
  active = true,
  context,
  editSession,
  open,
  overlay = false,
  onClose,
  onOpen,
  onOpenNode,
  note = Boolean(context),
  record = false,
  onRecordSlot,
  resizeHandle,
  chat = false,
}: NotesRightRailProps) {
  const [activeTab, setActiveTab] = useState<RailTab>(readTab);
  const phone = usePhone();
  const modal = phone && overlay;
  const paneRef = useRef<HTMLElement>(null);

  useModalOverlayFocus(open && modal, paneRef);

  const graphQuery = useFocusedWorkspaceGraphQuery(
    context?.workspace.node.ref ?? null,
    editSession,
    context?.workspace.version ?? "",
    active && activeTab === "graph" && !chat && open && Boolean(context),
  );

  // A note tab's context wins; otherwise the active collection view's record.
  const showRecord = record && !context;

  useEffect(() => {
    writeSessionValue(RAIL_TAB_KEY, activeTab);
  }, [activeTab]);

  if (!open) return null;

  // PROTOTYPE: Chat is the pane's last tab everywhere. With nothing else to
  // show (Home), the pane shows Chat alone.
  const baseTabs: { id: RailTab | "record"; label: string }[] = showRecord
    ? [{ id: "record", label: "Record" }]
    : note
      ? RAIL_TABS
      : [];

  const chatShowing = chat || baseTabs.length === 0;
  const selectedId = chatShowing ? "chat" : showRecord ? "record" : activeTab;
  const tabs = [...baseTabs, { id: "chat" as const, label: "Chat" }];

  const select = (id: RailTab | "record" | "chat") => {
    setPaneChat(id === "chat");

    if (id !== "chat" && id !== "record") setActiveTab(id);
  };

  const handleTabKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    const index = tabs.findIndex((tab) => tab.id === selectedId);
    const nextIndex = tabKeyTarget(event.key, index, tabs.length);

    if (nextIndex === null) return;
    event.preventDefault();
    const next = tabs[nextIndex];
    select(next.id);
    document.getElementById(`notes-right-rail-tab-${next.id}`)?.focus();
  };

  return (
    <aside
      ref={paneRef}
      id="notes-right-pane"
      data-right-pane
      tabIndex={modal ? -1 : undefined}
      aria-modal={modal || undefined}
      className={`notes-right-rail${overlay ? " is-overlay" : ""}`}
      aria-label={chatShowing ? "Chat" : showRecord ? "Record" : "Note context"}
      onKeyDown={(event) => {
        // An overlay covers the content, so Escape gives the content back.
        if (overlay && event.key === "Escape" && !event.defaultPrevented) {
          event.preventDefault();
          onClose();
        } else if (modal && paneRef.current) {
          trapTab(event, paneRef.current);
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
          {tabs.map((tab) => (
            <button
              key={tab.id}
              id={`notes-right-rail-tab-${tab.id}`}
              type="button"
              role="tab"
              className="notes-right-rail__tab"
              aria-selected={selectedId === tab.id}
              aria-controls={`notes-right-rail-panel-${tab.id}`}
              tabIndex={selectedId === tab.id ? 0 : -1}
              onClick={() => select(tab.id)}
              onKeyDown={handleTabKeyDown}
            >
              {tab.label}
            </button>
          ))}
        </div>
        {chatShowing ? <ChatHeaderActions compactHeader={baseTabs.length === 0} /> : null}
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
      {chatShowing ? (
        <div
          className="notes-right-rail__chat"
          id="notes-right-rail-panel-chat"
          role="tabpanel"
          aria-labelledby="notes-right-rail-tab-chat"
        >
          {active ? <ChatPanel compactHeader={baseTabs.length === 0} /> : null}
        </div>
      ) : showRecord ? (
        <div
          className="notes-right-rail__content"
          id="notes-right-rail-panel-record"
          role="tabpanel"
          aria-labelledby="notes-right-rail-tab-record"
          ref={onRecordSlot}
        />
      ) : context ? (
        <div className="notes-right-rail__content">
          <div
            id="notes-right-rail-panel-info"
            role="tabpanel"
            aria-labelledby="notes-right-rail-tab-info"
            hidden={activeTab !== "info"}
          >
            {activeTab === "info" ? (
              <NotesSidebarInfo
                workspace={context.workspace}
                onOpen={onOpen}
                factsShown={context.factsShown}
                before={<OutlineBand context={context} />}
              />
            ) : null}
          </div>
          <div
            id="notes-right-rail-panel-graph"
            role="tabpanel"
            aria-labelledby="notes-right-rail-tab-graph"
            hidden={activeTab !== "graph"}
          >
            {activeTab === "graph" ? (
              <GraphPanel
                workspace={context.workspace}
                graph={graphQuery.data}
                graphLoading={graphQuery.isPending}
                graphError={graphQuery.isError}
                onRetry={() => void graphQuery.refetch()}
                onOpen={onOpen}
                onOpenNode={onOpenNode}
              />
            ) : null}
          </div>
        </div>
      ) : (
        <div
          className="notes-right-rail__content"
          id={`notes-right-rail-panel-${activeTab}`}
          role="tabpanel"
          aria-labelledby={`notes-right-rail-tab-${activeTab}`}
        >
          <p className="note-info__none">What this note links to shows here once it opens.</p>
        </div>
      )}
    </aside>
  );
}
