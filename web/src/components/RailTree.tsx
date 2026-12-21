// The sidebar's row parts and its type tree, shared by the Notes and Ontology
// sidebars (SPEC-0128): display groups holding their types and interfaces,
// with the same rows, carets, keyboard model, and remembered expansion.

import {
  type CSSProperties,
  type FocusEvent,
  type KeyboardEvent,
  type ReactNode,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";

import { typeAccentColor, useTypePalette } from "../lib/typeAccent";
import { DisclosureChevron } from "./DisclosureChevron";
import { decodeJson, isBoolean, isJsonObject } from "../api/parse";
import {
  flattenRailNodes,
  groupLabel,
  label,
  type RailGroup,
  type RailNode,
} from "./noteRailGroups";
import { useValidationQuery } from "./useNotesQueries";
import { useValidationScopeSummaries, validationScopeKey } from "./useValidationScopeSummaries";
import { ValidationIssueBadge } from "./validation/ValidationIssueBadge";
import { validationHealth } from "./validation/validationPresentation";

/** Hide only empty type rows duplicated by a saved view in their own group. */
export function withoutEmptyViewDuplicates(
  groups: RailGroup[],
  viewNames: Map<string, Set<string>>,
): RailGroup[] {
  return groups.map((group) => {
    const names = viewNames.get(group.name);

    const visible = (nodes: RailNode[]): RailNode[] =>
      nodes.flatMap((node) => {
        const children = visible(node.children);

        return node.kind === "type" && node.type.count === 0 && names?.has(label(node.type))
          ? children
          : [{ ...node, children }];
      });

    return { ...group, children: visible(group.children) };
  });
}

type RailRowStyle = CSSProperties & {
  "--ontology-type-depth": number;
  "--rail-count-digits"?: number;
};

/** A type's colour for its dot; the stylesheet lifts it off the sidebar. */
export const railDotStyle = (color: string): CSSProperties & { "--rail-dot": string } => ({
  "--rail-dot": color,
});

/** A row's indent and, where a caret sits beside its count, the room the count takes. */
export function railDepthStyle(depth: number, count?: number): RailRowStyle {
  const style: RailRowStyle = { "--ontology-type-depth": depth };

  if (count !== undefined) style["--rail-count-digits"] = Math.max(3, String(count).length);

  return style;
}

function isExpandedMap(value: unknown): value is Record<string, boolean> {
  return isJsonObject(value) && Object.values(value).every(isBoolean);
}

// What the user opened or closed stays that way across reloads.
function readExpanded(key: string): Record<string, boolean> {
  try {
    return decodeJson(window.localStorage.getItem(key), isExpandedMap) ?? {};
  } catch {
    return {};
  }
}

function activeRailAncestors(groups: RailGroup[], selectedType: string | null): Set<string> {
  const active = new Set<string>();

  const visit = (nodes: RailNode[], ancestors: string[]) => {
    for (const node of nodes) {
      const name = node.kind === "type" ? node.type.name : node.interface.name;

      if (name === selectedType) ancestors.forEach((ancestor) => active.add(ancestor));
      visit(node.children, [...ancestors, `node:${name}`]);
    }
  };

  // A group's Types folder, shown when the group also holds views, opens too.
  for (const group of groups)
    visit(group.children, group.name ? [`group:${group.name}`, `types:${group.name}`] : []);

  return active;
}

// Stroke icons drawn on one 16px grid, in the row's text color.
const ICONS = {
  home: "M2.5 7 8 2.5 13.5 7v6a.5.5 0 0 1-.5.5H3a.5.5 0 0 1-.5-.5zM6.5 13.5V9.5h3v4",
  clock: "M8 14A6 6 0 1 0 8 2a6 6 0 0 0 0 12zM8 4.5V8l2.5 1.5",
  alert: "M8 2.5 14 13H2zM8 6.5v3M8 11.25v.01",
  edit: "M10.5 2.5 13.5 5.5 6 13H3v-3zM9 4l3 3",
  pin: "M5.5 2.5h5M6.5 2.5v4l-2 3h7l-2-3v-4M8 9.5v4",
  atlas:
    "M8 14A6 6 0 1 0 8 2a6 6 0 0 0 0 12zM2 8h12M8 2c1.7 1.6 2.5 3.6 2.5 6S9.7 12.4 8 14M8 2C6.3 3.6 5.5 5.6 5.5 8s.8 4.4 2.5 6",
} as const;

export type RailIconName = keyof typeof ICONS;

export function RailIcon({ name }: { name: RailIconName }) {
  return (
    <svg
      className={`notes-left-rail__icon notes-left-rail__icon--${name}`}
      viewBox="0 0 16 16"
      aria-hidden="true"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d={ICONS[name]} />
    </svg>
  );
}

const ROW = "[data-rail-row]";

/**
 * The sidebar is one Tab stop: arrow keys move between rows, Home and End
 * jump to the ends, and Right and Left open and close a row's section.
 */
function moveRailFocus(event: KeyboardEvent<HTMLElement>) {
  if (event.altKey || event.metaKey || event.ctrlKey) return;
  const target = event.target;

  if (!(target instanceof HTMLElement) || !target.matches(ROW)) return;
  const rows = [...event.currentTarget.querySelectorAll<HTMLElement>(`${ROW}:not(:disabled)`)];
  const index = rows.indexOf(target);

  // A row inside a wrapper toggles through the wrapper's caret; a flat rail's
  // parent is the rail itself, whose first caret belongs to another row.
  const caret =
    target.parentElement === event.currentTarget
      ? null
      : target.parentElement?.querySelector<HTMLButtonElement>(":scope > [aria-expanded]");

  const expanded = (caret ?? target).getAttribute("aria-expanded");

  const next =
    event.key === "ArrowDown"
      ? rows[index + 1]
      : event.key === "ArrowUp"
        ? rows[index - 1]
        : event.key === "Home"
          ? rows[0]
          : event.key === "End"
            ? rows.at(-1)
            : null;

  // P pins or unpins the focused row, where the row offers a pin.
  const pin =
    event.key.toLowerCase() === "p" && !event.shiftKey && !event.repeat
      ? target.parentElement?.querySelector<HTMLButtonElement>(":scope > .notes-left-rail__pin")
      : null;

  if (pin) {
    event.preventDefault();
    pin.click();
  } else if (next) {
    event.preventDefault();
    next.focus();
  } else if (
    (event.key === "ArrowRight" && expanded === "false") ||
    (event.key === "ArrowLeft" && expanded === "true")
  ) {
    event.preventDefault();
    (caret ?? target).click();
  }
}

export type RailExpansion = {
  isExpanded: (key: string, openByDefault?: boolean) => boolean;
  toggle: (key: string, open?: boolean) => void;
};

/**
 * A sidebar's expansion and its roving focus. What the user opens or closes is
 * remembered under `storageKey`. The current page's ancestors open by
 * themselves and stay open until reload, so moving between pages never
 * collapses rows under the pointer, and a rail does not fill up with groups
 * that were only passed through. Spread `railProps` on the rail.
 */
export function useRail(
  storageKey: string | null,
  groups: RailGroup[],
  selectedType: string | null,
  extraActiveAncestors: readonly string[] = [],
  activeSelectionKey: string | null = null,
  /** Changes when rows outside the type tree arrive, such as views and pins. */
  arrivalKey = "",
) {
  const [{ byHand, revealed }, setExpansion] = useState(() => ({
    byHand: storageKey ? readExpanded(storageKey) : {},
    revealed: new Set<string>(),
  }));

  const railRef = useRef<HTMLElement>(null);
  const lastFocused = useRef<HTMLElement | null>(null);

  const activeAncestorKey = useMemo(() => {
    const keys = activeRailAncestors(groups, selectedType);

    for (const ancestor of extraActiveAncestors) keys.add(ancestor);

    return [...keys].sort().join("\n");
  }, [groups, selectedType, extraActiveAncestors]);

  useEffect(() => {
    setExpansion((current) => {
      const closed = activeAncestorKey
        .split("\n")
        .filter((key) => key && !(current.byHand[key] ?? current.revealed.has(key)));

      if (closed.length === 0) return current;
      const kept = Object.entries(current.byHand).filter(([key]) => !closed.includes(key));

      return {
        byHand: Object.fromEntries(kept),
        revealed: new Set([...current.revealed, ...closed]),
      };
    });
  }, [activeAncestorKey, selectedType, activeSelectionKey]);
  useEffect(() => {
    if (!storageKey) return;

    try {
      window.localStorage.setItem(storageKey, JSON.stringify(byHand));
    } catch {
      // Browser storage is optional; the rail keeps its state until reload.
    }
  }, [byHand, storageKey]);

  // Roving focus: one row is tabbable, the last one focused while it is still
  // shown, else the current row, else the first.
  useLayoutEffect(() => {
    const rail = railRef.current;

    if (!rail) return;
    const rows = [...rail.querySelectorAll<HTMLElement>(`${ROW}:not(:disabled)`)];

    const tabbable =
      (lastFocused.current && rows.includes(lastFocused.current) ? lastFocused.current : null) ??
      rows.find((row) => row.getAttribute("aria-current") === "page") ??
      rows[0];

    for (const row of rows) row.tabIndex = row === tabbable ? 0 : -1;
  });

  // The current row stays in sight, clear of the fade, as the page changes, rows
  // arrive above it, or a panel below takes height. New counts leave the
  // reader's scrolling alone.
  const groupCount = groups.length;

  useEffect(() => {
    const rail = railRef.current;

    if (!rail || typeof ResizeObserver === "undefined") return;

    const observer = new ResizeObserver(() =>
      rail
        .querySelector<HTMLElement>(`${ROW}[aria-current="page"]`)
        ?.scrollIntoView?.({ block: "nearest" }),
    );

    observer.observe(rail);

    return () => observer.disconnect();
  }, [groupCount, arrivalKey, revealed, activeAncestorKey, selectedType, activeSelectionKey]);

  const isExpanded = (key: string, openByDefault = false) =>
    byHand[key] ?? (revealed.has(key) || openByDefault);

  const toggle = (key: string, open = isExpanded(key)) =>
    setExpansion((current) => ({ ...current, byHand: { ...current.byHand, [key]: !open } }));

  const railProps = {
    ref: railRef,
    onKeyDown: moveRailFocus,
    onFocus: (event: FocusEvent<HTMLElement>) => {
      if (!(event.target instanceof HTMLElement) || !event.target.matches(ROW)) return;
      lastFocused.current = event.target;

      for (const row of event.currentTarget.querySelectorAll<HTMLElement>(ROW))
        row.tabIndex = row === event.target ? 0 : -1;
    },
  };

  return { isExpanded, toggle, railProps };
}

// `asRow` makes the caret the keyboard row when its row is disabled (an
// embedded type with children), so arrow keys still reach and open it.
function RailCaret({
  open,
  name,
  onToggle,
  asRow = false,
}: {
  open: boolean;
  name: string;
  onToggle: () => void;
  asRow?: boolean;
}) {
  return (
    <button
      type="button"
      className="ontology-type-row__collapse"
      aria-label={`${open ? "Collapse" : "Expand"} ${name}`}
      aria-expanded={open}
      data-rail-row={asRow ? "" : undefined}
      // Right and Left on the row open and close it, so the caret is not a Tab stop.
      tabIndex={-1}
      onClick={(event) => {
        onToggle();

        // A clicked caret hands focus to its row so the arrow keys keep working.
        if (!asRow) event.currentTarget.parentElement?.querySelector<HTMLElement>(ROW)?.focus();
      }}
    >
      <DisclosureChevron open={open} />
    </button>
  );
}

/** A collapsible subfolder inside a display group, such as Types or a view folder. */
export function RailFolder({
  open,
  label: text,
  ariaLabel,
  depth = 1,
  onToggle,
  children,
}: {
  open: boolean;
  label: string;
  ariaLabel?: string;
  depth?: number;
  onToggle: () => void;
  children?: ReactNode;
}) {
  return (
    <div className="ontology-type-group">
      <div className="ontology-type-row-wrap" style={railDepthStyle(depth)}>
        <button
          type="button"
          data-rail-row
          className="ontology-type-row ontology-type-row--folder"
          aria-expanded={open}
          aria-label={ariaLabel}
          onClick={onToggle}
        >
          <span className="ontology-type-row__label" title={text}>
            {text}
          </span>
          {/* A chevron leads a group and follows a folder in one, so the two never look alike. */}
          <DisclosureChevron open={open} />
        </button>
      </div>
      {open && children}
    </div>
  );
}

/** A collapsible section header with its caret inside, such as Views. */
export function RailSectionHeader({
  open,
  label: text,
  onToggle,
}: {
  open: boolean;
  label: string;
  onToggle: () => void;
}) {
  return (
    <div className="ontology-type-row-wrap notes-left-rail__section">
      <button
        type="button"
        data-rail-row
        className="ontology-type-row ontology-type-row--group"
        aria-expanded={open}
        onClick={onToggle}
      >
        <span className="ontology-type-row__collapse" aria-hidden="true">
          <DisclosureChevron open={open} />
        </span>
        <span className="ontology-type-row__label" title={text}>
          {text}
        </span>
      </button>
    </div>
  );
}

export type TypeTreeProps = {
  groups: RailGroup[];
  expansion: RailExpansion;
  /** Fetches validation summaries for the badges while true. */
  active: boolean;
  /** The current type or interface. */
  selected: string | null;
  showCounts: boolean;
  onSelect: (name: string) => void;
  /** Notes keeps embedded types unselectable; Ontology shows their detail. */
  selectEmbedded?: boolean;
  /** With this, a group header selects the group and its caret toggles it. */
  onSelectGroup?: (group: string) => void;
  activeGroup?: string | null;
  /** Extra rows above a group's types, which then fold into a closed Types folder. */
  groupContent?: (group: string, label: string) => ReactNode;
  /** A control at the end of each selectable type or interface row, such as Pin. */
  rowAction?: (name: string, label: string) => ReactNode;
  /** Fetch local validation status and badges; false in read-only Cloud vaults. */
  validation?: boolean;
  /** Start display groups expanded when no saved expansion exists yet. */
  defaultExpandGroups?: boolean;
};

/** The display groups with their types and interfaces. */
export function TypeTree({
  groups,
  expansion: { isExpanded, toggle },
  active,
  selected,
  showCounts,
  onSelect,
  selectEmbedded = false,
  onSelectGroup,
  activeGroup,
  groupContent,
  rowAction,
  validation = true,
  defaultExpandGroups = false,
}: TypeTreeProps) {
  const validationQuery = useValidationQuery(active && validation);

  const validationScopes = useMemo(
    () =>
      flattenRailNodes(groups.flatMap((group) => group.children)).map((node) =>
        node.kind === "type"
          ? { kind: "type" as const, key: node.type.name }
          : { kind: "interface" as const, key: node.interface.name },
      ),
    [groups],
  );

  const validationSummaries = useValidationScopeSummaries(
    validationQuery.data?.snapshot?.generation ?? null,
    validationScopes,
  );

  useTypePalette();
  const health = validationHealth(validationQuery.data ?? null);

  const renderNode = (node: RailNode, depth = 0) => {
    const item = node.kind === "type" ? node.type : node.interface;
    const embedded = node.kind === "type" && node.type.role === "embedded";
    const disabled = embedded && !selectEmbedded;

    const typeIssues = validationSummaries.summaries.get(
      validationScopeKey({ kind: node.kind, key: item.name }),
    )?.issueCount;

    const key = `node:${item.name}`;
    const hasChildren = node.children.length > 0;
    const expandedNode = isExpanded(key);

    return (
      <div
        className={`ontology-type-group${hasChildren ? "" : " ontology-type-group--leaf"}`}
        key={item.name}
      >
        <div
          className="ontology-type-row-wrap"
          style={railDepthStyle(depth, hasChildren && showCounts ? item.count : undefined)}
        >
          {hasChildren && (
            <RailCaret
              open={expandedNode}
              name={label(item)}
              onToggle={() => toggle(key, expandedNode)}
              asRow={disabled}
            />
          )}
          <button
            type="button"
            data-rail-row
            disabled={disabled}
            aria-label={[
              embedded || !showCounts ? label(item) : `${label(item)} (${item.count})`,
              typeIssues ? `${typeIssues} validation ${typeIssues === 1 ? "issue" : "issues"}` : "",
            ]
              .filter(Boolean)
              .join(", ")}
            aria-current={selected === item.name ? "page" : undefined}
            className={`ontology-type-row${depth > 1 ? " ontology-type-row--child" : ""}${node.kind === "interface" ? " ontology-type-row--interface" : ""}${disabled ? " ontology-type-row--embedded" : ""}${selected === item.name ? " is-selected" : ""}`}
            onClick={() => onSelect(item.name)}
          >
            <span className="notes-left-rail__type-slot" aria-hidden="true">
              <span
                className="notes-left-rail__type-dot"
                style={railDotStyle(typeAccentColor(item.name))}
              />
            </span>
            <span className="ontology-type-row__label" title={label(item)}>
              {label(item)}
            </span>
            <ValidationIssueBadge
              count={typeIssues}
              health={health}
              presenceOnly
              label={`${typeIssues ?? "Unknown"} validation issues in ${label(item)}`}
            />
            {!embedded && showCounts && (
              <span className="ontology-type-row__count">{item.count}</span>
            )}
          </button>
          {!disabled && rowAction?.(item.name, label(item))}
        </div>
        {hasChildren && expandedNode && node.children.map((child) => renderNode(child, depth + 1))}
      </div>
    );
  };

  return groups.map((group) => {
    const key = `group:${group.name}`;
    const displayName = groupLabel(group);
    const content = groupContent?.(group.name, displayName);
    const expandedGroup = isExpanded(key, defaultExpandGroups);
    const typesKey = `types:${group.name}`;
    const typesOpen = isExpanded(typesKey);

    return (
      <div
        className={`ontology-type-group ontology-type-group--presentation${expandedGroup ? " is-expanded" : " is-collapsed"}`}
        key={group.name}
      >
        {/* A group of only views has no group page to open. */}
        {onSelectGroup && !group.viewsOnly ? (
          <div className="ontology-type-row-wrap notes-left-rail__section">
            <RailCaret
              open={expandedGroup}
              name={displayName}
              onToggle={() => toggle(key, expandedGroup)}
            />
            <button
              type="button"
              data-rail-row
              className={`ontology-type-row ontology-type-row--group${activeGroup === group.name ? " is-selected" : ""}`}
              aria-current={activeGroup === group.name ? "page" : undefined}
              onClick={() => onSelectGroup(group.name)}
            >
              <span className="ontology-type-row__label" title={displayName}>
                {displayName}
              </span>
            </button>
          </div>
        ) : (
          <RailSectionHeader
            open={expandedGroup}
            label={displayName}
            onToggle={() => toggle(key, expandedGroup)}
          />
        )}
        {expandedGroup && content}
        {expandedGroup &&
          (content && group.children.length > 0 ? (
            <RailFolder
              open={typesOpen}
              label="Types"
              ariaLabel={`${displayName} types`}
              depth={1}
              onToggle={() => toggle(typesKey, typesOpen)}
            >
              {group.children.map((node) => renderNode(node, 2))}
            </RailFolder>
          ) : (
            group.children.map((node) => renderNode(node, 1))
          ))}
      </div>
    );
  });
}
