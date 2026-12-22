import { buildRailGroups, groupLabel, label, type RailGroup } from "./noteRailGroups";
import {
  memo,
  type ReactNode,
  useEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";

import type {
  FolderOverview,
  OntologyEditSessionResponse,
  OntologySummaryResponse,
  ViewCatalogEntry,
} from "../api/types";
import type { ActivePanel } from "./activePanel";
import { panelFrameId } from "./ExperienceFrameLayer";
import type { ExperienceFrames } from "./experienceFrames";
import { FILES_PANEL_IDENTITY, FilesPanel } from "./FilesPanel";
import { DiagnosticRegion } from "../diagnostics/DiagnosticRegion";
import { PANEL_SLOT_REGION } from "../diagnostics/clientMetrics";
import { panelIdentity, type SidebarPanel, SidebarPanelSlot } from "./SidebarPanelSlot";
import { type PanelServices, SidebarPanelFrames, SidebarPanelView } from "./SidebarPanelView";
import { PSEUDO_TYPE_ALL, PSEUDO_TYPE_ISSUES, PSEUDO_TYPE_MODIFIED } from "./notesRoute";
import {
  railDepthStyle,
  railDotStyle,
  RailFolder,
  RailIcon,
  type RailIconName,
  RailSectionHeader,
  TypeTree,
  useRail,
  withoutEmptyViewDuplicates,
} from "./RailTree";
import { typeAccentColor } from "../lib/typeAccent";
import { decodeJson, isStringArray } from "../api/parse";
import { summaryCountsKnown, useValidationQuery, useViewCatalogQuery } from "./useNotesQueries";
import { ValidationIssueBadge } from "./validation/ValidationIssueBadge";
import { validationHealth } from "./validation/validationPresentation";
import { groupStandaloneViews } from "./viewCatalog";

// v1 also kept the groups that opened by themselves, so it is not read.
const EXPANDED_KEY = "rhizome:notes:left-rail:expanded:v2";

const FILES_PANEL: SidebarPanel = { identity: FILES_PANEL_IDENTITY, title: "Files" };

const noSubscribe = () => () => {};

// Pins are `view:<id>` and `type:<name>` keys, in the order they were pinned.
const pinnedKey = (vaultKey: string | null) =>
  `rhizome:notes:left-rail:pinned:v1:${encodeURIComponent(vaultKey ?? "")}`;

// Null when browser storage cannot be read.
function readPins(key: string): string[] | null {
  try {
    return decodeJson(window.localStorage.getItem(key), isStringArray) ?? [];
  } catch {
    return null;
  }
}

// Pins live in this browser's storage when `persist` is true, or in memory only for Cloud snapshots.
function usePins(vaultKey: string | null, persist = true) {
  const key = pinnedKey(vaultKey);

  const [state, setState] = useState(() => ({
    key,
    pins: persist ? (readPins(key) ?? []) : [],
  }));

  const pins = state.key === key ? state.pins : persist ? (readPins(key) ?? []) : [];

  if (state.key !== key) setState({ key, pins });

  // The vault whose latest pins storage refused to save.
  const unsaved = useRef<string | null>(null);

  // Another tab's pin changes show here too.
  useEffect(() => {
    if (!persist) return;

    const sync = (event: StorageEvent) => {
      if (event.key === key) setState({ key, pins: readPins(key) ?? [] });
    };

    window.addEventListener("storage", sync);

    return () => window.removeEventListener("storage", sync);
  }, [key, persist]);

  // A change starts from the saved pins, so it keeps pins another tab added,
  // unless this tab's pins could not be saved.
  const toggle = (pin: string) => {
    const current = !persist || unsaved.current === key ? pins : (readPins(key) ?? pins);
    const next = current.includes(pin) ? current.filter((item) => item !== pin) : [...current, pin];

    if (persist) {
      try {
        window.localStorage.setItem(key, JSON.stringify(next));
        unsaved.current = null;
      } catch {
        // Browser storage is optional; pins last until reload.
        unsaved.current = key;
      }
    }

    setState({ key, pins: next });
  };

  return { pins, toggle };
}

function PinButton({
  name,
  pinned,
  onToggle,
}: {
  name: string;
  pinned: boolean;
  onToggle: () => void;
}) {
  return (
    <button
      type="button"
      className="notes-left-rail__pin"
      aria-label={`${pinned ? "Unpin" : "Pin"} ${name}`}
      aria-pressed={pinned}
      title={pinned ? "Unpin (P)" : "Pin (P)"}
      aria-keyshortcuts="P"
      // The rail keeps one Tab stop; P on the focused row toggles this (RailTree).
      tabIndex={-1}
      onClick={(event) => {
        // Focus returns to a rail row so the arrow keys keep working: this
        // row, or the rail's first when unpinning removes it.
        const row =
          event.currentTarget.parentElement?.querySelector<HTMLElement>("[data-rail-row]");

        const rail = event.currentTarget.closest<HTMLElement>(".ontology-type-list");

        onToggle();
        requestAnimationFrame(() =>
          (row?.isConnected ? row : rail?.querySelector<HTMLElement>("[data-rail-row]"))?.focus(),
        );
      }}
    >
      <RailIcon name="pin" />
    </button>
  );
}

export type NotesLeftRailProps = {
  active?: boolean;
  /** The vault this browser tab serves; Rhizome Desktop names it in its toolbar instead. */
  summary: OntologySummaryResponse | null;
  selectedType: string | null;
  activeCollection: string | null;
  activeViewID: string | null;
  editSession: OntologyEditSessionResponse | null;
  touchedPaths: Set<string>;
  activeGroup?: string | null;
  /** Recently changed is showing (All notes' Home in its catch-up mode). */
  recentActive?: boolean;
  onSelectGroup?: (group: string) => void;
  onSelectCollection: (typeName: string) => void;
  onOpenRecent?: () => void;
  onOpenConfiguredView?: (view: ViewCatalogEntry) => void;
  /** Scopes the panel's remembered size and state; from the shell. */
  vaultKey?: string | null;
  /** The active tab's sidebar panel and the context it is invoked with (SPEC-0136 R6); null while unknown. */
  activePanel?: ActivePanel | null;
  /** The window's experience frames, which a custom panel's frame joins; without them only Files shows. */
  frames?: ExperienceFrames;
  /** What a custom panel's page may ask the workspace to do. */
  panelServices?: PanelServices;
  /** Query local view catalog and validation endpoints; false in read-only Cloud vaults. */
  localQueries?: boolean;
  /** Persist sidebar panel height/minimised state client-side instead of local server preferences. */
  localPersistence?: boolean;
  /** Persist expansion, pins, and local panel state in localStorage; false keeps them in memory only. */
  persistState?: boolean;
  /** Start display groups expanded when no saved expansion exists yet. */
  defaultExpandGroups?: boolean;
  /** Pre-loaded folder overview for FilesPanel (skips local API when provided). */
  folderOverview?: FolderOverview | null;
  filesLoading?: boolean;
  filesError?: boolean;
  /** Active note path for FilesPanel highlighting when activePanel is not used. */
  currentNotePath?: string | null;
  /** Handler for opening a note from FilesPanel when panelServices is not used. */
  onOpenNote?: (path: string) => void;
};

export const NotesLeftRail = memo(function NotesLeftRail({
  active = true,
  summary,
  selectedType,
  activeCollection,
  activeViewID,
  editSession,
  touchedPaths,
  onSelectCollection,
  activeGroup,
  recentActive = false,
  onSelectGroup,
  onOpenRecent,
  onOpenConfiguredView,
  vaultKey = null,
  activePanel,
  frames,
  panelServices,
  localQueries = true,
  localPersistence = false,
  persistState = true,
  defaultExpandGroups = false,
  folderOverview,
  filesLoading,
  filesError,
  currentNotePath = null,
  onOpenNote,
}: NotesLeftRailProps) {
  const catalogQuery = useViewCatalogQuery(active && localQueries);
  const validationQuery = useValidationQuery(active && localQueries);
  const catalog = catalogQuery.data?.views ?? [];

  // While the next subject's panel is unknown (a note still loading), the
  // last one stays, so the slot and its panel do not remount between subjects.
  const [held, setHeld] = useState(activePanel ?? null);

  if (activePanel && activePanel !== held) setHeld(activePanel);
  const shown = activePanel === null ? held : activePanel;
  const panel = shown?.panel;
  const context = shown?.context;

  const currentNote = context?.kind === "node" ? (context.ref.notePath ?? null) : currentNotePath;

  const panelView =
    panel?.kind === "view" ? catalog.find((view) => view.id === panel.viewId) : undefined;

  const hostsView = panelView !== undefined && frames !== undefined && panelServices !== undefined;

  const contentHeight = useSyncExternalStore(frames?.subscribe ?? noSubscribe, () =>
    frames && panel?.kind === "view" ? frames.panelContentHeight(panel.experienceKey) : null,
  );

  const slotPanel: SidebarPanel | null =
    hostsView && panel
      ? {
          identity: panelIdentity(panel) ?? "",
          title: panelView.name,
          owns: panel.kind === "view" ? panelFrameId(panel.experienceKey) : undefined,
          contentHeight,
        }
      : null;

  const standaloneGroups = useMemo(() => groupStandaloneViews(catalog), [catalog]);

  const railGroups = useMemo(
    () =>
      withoutEmptyViewDuplicates(
        buildRailGroups(summary),
        new Map(
          standaloneGroups.map((group) => [
            group.group,
            new Set(group.views.map((view) => view.name)),
          ]),
        ),
      ),
    [summary, standaloneGroups],
  );

  const activeAncestors = useMemo(() => {
    const keys = activeGroup ? [`group:${activeGroup}`] : [];

    if (!activeViewID) return keys;

    for (const group of standaloneGroups) {
      for (const item of group.items) {
        if (item.kind === "view" && item.view.id === activeViewID) {
          keys.push(`group:${group.group}`);
        } else if (item.kind === "folder" && item.views.some((view) => view.id === activeViewID)) {
          keys.push(`group:${group.group}`, `folder:${group.group}:${item.name}`);
        }
      }
    }

    return keys;
  }, [standaloneGroups, activeGroup, activeViewID]);

  const { railProps, ...expansion } = useRail(
    persistState ? EXPANDED_KEY : null,
    railGroups,
    selectedType,
    activeAncestors,
    activeViewID,
    `${vaultKey}:${catalog.length}`,
  );

  const { isExpanded, toggle } = expansion;

  const totalNotes = summary && summaryCountsKnown(summary) ? summary.totalNotes : null;

  const issueCount = validationQuery.data?.snapshot?.issueCount;
  const health = validationHealth(validationQuery.data ?? null);

  const itemsByGroup = new Map(standaloneGroups.map((group) => [group.group, group.items]));

  const groupLabels = useMemo(() => {
    const map = new Map<string, string>();

    for (const target of catalogQuery.data?.targets ?? []) {
      if (target.kind === "group" && target.label) map.set(target.name, target.label);
    }

    return map;
  }, [catalogQuery.data?.targets]);

  // Views whose group matches a type group render inside it, so a group is
  // named once; any other view group is a group of its own, in name order.
  const treeGroups = useMemo(() => {
    const names = new Set(railGroups.map((group) => group.name));

    return [
      ...railGroups,
      ...standaloneGroups
        .filter((group) => !names.has(group.group))
        .map((group): RailGroup => ({ name: group.group, children: [], viewsOnly: true })),
    ]
      .map((group) => {
        const display = groupLabels.get(group.name);

        return display ? { ...group, label: display } : group;
      })
      .sort((left, right) =>
        left.name === "Other"
          ? 1
          : right.name === "Other"
            ? -1
            : groupLabel(left).localeCompare(groupLabel(right)),
      );
  }, [railGroups, standaloneGroups, groupLabels]);

  const { pins, toggle: togglePin } = usePins(vaultKey, persistState);

  const pinButton = (pin: string, name: string) => (
    <PinButton name={name} pinned={pins.includes(pin)} onToggle={() => togglePin(pin)} />
  );

  const pinnedOpen = isExpanded("pinned", true);
  // The page on screen has one highlighted row: its pinned one while that shows.
  const pinShows = (pin: string) => pinnedOpen && pins.includes(pin);

  const renderView = (view: ViewCatalogEntry, { pinned = false, depth = 1 } = {}) => {
    const current = activeViewID === view.id && (pinned || !pinShows(`view:${view.id}`));

    return (
      <div
        className="ontology-type-row-wrap"
        style={railDepthStyle(depth)}
        key={pinned ? `pinned:${view.id}` : view.id}
      >
        <button
          type="button"
          data-rail-row
          className={`ontology-view-row${current ? " is-selected" : ""}`}
          aria-current={current ? "page" : undefined}
          onClick={() => onOpenConfiguredView?.(view)}
        >
          <span className="ontology-view-row__label" title={view.name}>
            {view.name}
          </span>
        </button>
        {pinButton(`view:${view.id}`, view.name)}
      </div>
    );
  };

  const typesByName = new Map(
    [...(summary?.types ?? []), ...(summary?.interfaces ?? [])].map((item) => [item.name, item]),
  );

  const renderPinnedType = (name: string) => {
    const item = typesByName.get(name);

    if (!item) return null;
    const current = activeCollection === name;

    return (
      <div className="ontology-type-row-wrap" style={railDepthStyle(1)} key={`pinned:type:${name}`}>
        <button
          type="button"
          data-rail-row
          className={`ontology-type-row ontology-type-row--pinned${current ? " is-selected" : ""}`}
          aria-label={totalNotes === null ? label(item) : `${label(item)} (${item.count})`}
          aria-current={current ? "page" : undefined}
          onClick={() => onSelectCollection(name)}
        >
          <span className="notes-left-rail__type-slot" aria-hidden="true">
            <span
              className="notes-left-rail__type-dot"
              style={railDotStyle(typeAccentColor(name))}
            />
          </span>
          <span className="ontology-type-row__label" title={label(item)}>
            {label(item)}
          </span>
          {totalNotes !== null && <span className="ontology-type-row__count">{item.count}</span>}
        </button>
        {pinButton(`type:${name}`, label(item))}
      </div>
    );
  };

  const pinnedRows = pins.flatMap((pin) => {
    const view = pin.startsWith("view:")
      ? catalog.find((entry) => `view:${entry.id}` === pin)
      : null;

    const row = view
      ? renderView(view, { pinned: true })
      : pin.startsWith("type:")
        ? renderPinnedType(pin.slice("type:".length))
        : null;

    return row ? [row] : [];
  });

  const quickRow = (
    current: boolean,
    icon: RailIconName,
    text: string,
    accessibleName: string,
    onClick: () => void,
    trailing?: ReactNode,
    tone = "",
  ) => (
    <div className="ontology-type-row-wrap">
      <button
        type="button"
        data-rail-row
        className={`ontology-type-row ontology-type-row--pseudo${tone}${current ? " is-selected" : ""}`}
        aria-label={accessibleName}
        aria-current={current ? "page" : undefined}
        onClick={onClick}
      >
        <RailIcon name={icon} />
        <span className="ontology-type-row__label">{text}</span>
        {trailing}
      </button>
    </div>
  );

  const navigation = (
    <section
      className="notes-left-rail__collections"
      role="region"
      aria-label="Collections"
      {...railProps}
    >
      <div className="ontology-type-list">
        {quickRow(
          activeCollection === PSEUDO_TYPE_ALL && !recentActive,
          "home",
          "All notes",
          totalNotes === null ? "All notes" : `All notes (${totalNotes})`,
          () => onSelectCollection(PSEUDO_TYPE_ALL),
          totalNotes !== null && <span className="ontology-type-row__count">{totalNotes}</span>,
        )}
        {onOpenRecent &&
          quickRow(recentActive, "clock", "Recently changed", "Recently changed", onOpenRecent)}
        {localQueries &&
          quickRow(
            activeCollection === PSEUDO_TYPE_ISSUES,
            "alert",
            "Problems",
            issueCount ? `Problems ${issueCount}` : "Problems",
            () => onSelectCollection(PSEUDO_TYPE_ISSUES),
            issueCount == null ? (
              <ValidationIssueBadge count={issueCount} health={health} label="Validation status" />
            ) : issueCount > 0 ? (
              <span className="ontology-type-row__count is-risk">{issueCount}</span>
            ) : null,
            " ontology-type-row--issues",
          )}
        {editSession?.hasUncommittedChanges &&
          quickRow(
            activeCollection === PSEUDO_TYPE_MODIFIED,
            "edit",
            "Changes",
            `Changes ${touchedPaths.size}`,
            () => onSelectCollection(PSEUDO_TYPE_MODIFIED),
            <span className="ontology-type-row__count">{touchedPaths.size}</span>,
            " ontology-type-row--modified",
          )}
        {pinnedRows.length > 0 && (
          <nav
            className={`ontology-type-group ontology-type-group--presentation${pinnedOpen ? " is-expanded" : " is-collapsed"}`}
            aria-label="Pinned"
          >
            <RailSectionHeader
              open={pinnedOpen}
              label="Pinned"
              onToggle={() => toggle("pinned", pinnedOpen)}
            />
            {pinnedOpen && pinnedRows}
          </nav>
        )}
        <TypeTree
          groups={treeGroups}
          expansion={expansion}
          active={active}
          validation={localQueries}
          defaultExpandGroups={defaultExpandGroups}
          selected={pinShows(`type:${activeCollection}`) ? null : activeCollection}
          showCounts={totalNotes !== null}
          onSelect={onSelectCollection}
          onSelectGroup={localQueries ? (group) => onSelectGroup?.(group) : onSelectGroup}
          activeGroup={activeGroup}
          rowAction={(name, typeLabel) => pinButton(`type:${name}`, typeLabel)}
          groupContent={(group, groupName) =>
            itemsByGroup.has(group) && (
              <nav className="notes-left-rail__nested-views" aria-label={groupName}>
                {itemsByGroup.get(group)?.map((item) => {
                  if (item.kind === "view") return renderView(item.view);
                  const folderKey = `folder:${group}:${item.name}`;
                  const folderOpen = isExpanded(folderKey);

                  return (
                    <RailFolder
                      key={folderKey}
                      open={folderOpen}
                      label={item.name}
                      depth={1}
                      onToggle={() => toggle(folderKey, folderOpen)}
                    >
                      {item.views.map((view) => renderView(view, { depth: 2 }))}
                    </RailFolder>
                  );
                })}
              </nav>
            )
          }
        />
      </div>
    </section>
  );

  return (
    <aside className="notes-left-rail" aria-label="Notes navigation">
      <DiagnosticRegion name={PANEL_SLOT_REGION}>
        {/* One bottom panel: the subject's experience panel replaces Files. */}
        <SidebarPanelSlot
          vaultKey={vaultKey}
          panel={slotPanel ?? FILES_PANEL}
          navigation={navigation}
          localPersistence={localPersistence}
          persistState={persistState}
        >
          {hostsView && panel?.kind === "view" && context ? (
            <SidebarPanelView
              frames={frames}
              view={panelView}
              experienceKey={panel.experienceKey}
              context={context}
              services={panelServices}
              active={active}
            />
          ) : (
            <FilesPanel
              notePath={currentNote}
              active={active}
              graph={folderOverview}
              loading={filesLoading}
              error={filesError}
              persistState={persistState}
              onOpenNote={
                panelServices ? (path) => panelServices.onOpenNote(path, "activate") : onOpenNote
              }
            />
          )}
        </SidebarPanelSlot>
      </DiagnosticRegion>
      {frames ? <SidebarPanelFrames frames={frames} /> : null}
    </aside>
  );
});
