import { useEffect, useRef, useState, type Ref } from "react";
import type { PageCommand, PageSection, PageState, PopupItem } from "./api";
import { sectionAccelerator, shortcut } from "./keyboard";

const TOOL_SECTIONS: readonly (readonly [PageSection, string, number])[] = [
  ["ontology", "Ontology", 2],
  ["explorer", "Explorer", 3],
  ["graphql", "GraphQL", 6],
];

function sectionShortcut(index: number) {
  return sectionAccelerator(index).replace("Cmd", "Meta").replace("Ctrl", "Control");
}

type Props = { state: PageState; onCommand: (command: PageCommand) => void };
type SectionsProps = Props & {
  onMenu: (items: PopupItem[], anchor: HTMLElement) => void | Promise<void>;
};

// The workspace page's header controls, drawn in the toolbar (SPEC-0119). They
// show the state the page last reported and send it commands.

export function PageSections({ state, onCommand, onMenu }: SectionsProps) {
  const [open, setOpen] = useState(false);
  const openToken = useRef(0);
  const needs = state.tasks?.needs ?? 0;
  const currentLabel = TOOL_SECTIONS.find(([id]) => id === state.section)?.[1];

  function openMenu(anchor: HTMLElement) {
    const entry = ([section, label, index]: readonly [PageSection, string, number]): PopupItem => ({
      label: section === "tasks" && needs > 0 ? `${label} (${needs})` : label,
      accelerator: sectionAccelerator(index),
      checked: state.section === section,
      run: () => onCommand({ command: "section", section }),
    });
    const items: PopupItem[] = [
      ...TOOL_SECTIONS.map(entry),
      { separator: true },
      entry(["tasks", "Tasks", 5]),
    ];
    const pending = onMenu(items, anchor);
    if (pending && typeof pending.then === "function") {
      const token = ++openToken.current;
      setOpen(true);
      void pending.finally(() => {
        if (openToken.current === token) setOpen(false);
      });
    }
  }

  return (
    <nav className="page-sections" aria-label="Primary">
      <button
        type="button"
        aria-current={state.section === "notes" ? "page" : undefined}
        aria-keyshortcuts={sectionShortcut(1)}
        onClick={() => onCommand({ command: "section", section: "notes" })}
      >
        Notes
      </button>
      <button
        type="button"
        aria-current={state.section === "agent" || state.section === "tasks" ? "page" : undefined}
        aria-keyshortcuts={sectionShortcut(4)}
        aria-label={
          needs > 0
            ? `Agents, ${needs} ${needs === 1 ? "task needs" : "tasks need"} you`
            : undefined
        }
        onClick={() => onCommand({ command: "section", section: "agent" })}
      >
        Agents
        {needs > 0 ? (
          <span className="section-count" aria-hidden="true">
            {needs}
          </span>
        ) : null}
      </button>
      <button
        type="button"
        className="section-switcher"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-current={currentLabel ? "page" : undefined}
        onClick={(event) => openMenu(event.currentTarget)}
        onKeyDown={(event) => {
          if (event.key === "ArrowDown") {
            event.preventDefault();
            openMenu(event.currentTarget);
          }
        }}
      >
        <span>{currentLabel ?? "More"}</span>
        <svg className="section-switcher__chevron" viewBox="0 0 12 12" aria-hidden="true">
          <path d="M2.5 4.5 6 8l3.5-3.5" />
        </svg>
      </button>
    </nav>
  );
}

export function PageTools({
  state,
  searchRef,
  onCommand,
}: Props & { searchRef: Ref<HTMLInputElement> }) {
  const [query, setQuery] = useState(state.search);
  // A draft belongs to the section it was typed in, as in the web header.
  useEffect(() => setQuery(state.search), [state.search, state.section]);

  return (
    <>
      <form
        className="page-search"
        role="search"
        aria-label="Project search"
        onSubmit={(event) => {
          event.preventDefault();
          if (query.trim()) onCommand({ command: "search", query });
        }}
      >
        <input
          ref={searchRef}
          type="search"
          aria-label="Search this project"
          aria-keyshortcuts={shortcut({ key: "K" }).aria}
          placeholder="Search this project…"
          maxLength={500}
          value={query}
          onChange={(event) => setQuery(event.target.value)}
        />
        <svg className="compact-search-icon" viewBox="0 0 16 16" aria-hidden="true">
          <circle cx="6.5" cy="6.5" r="4" />
          <path d="m9.5 9.5 3.5 3.5" />
        </svg>
        <kbd>{shortcut({ key: "K" }).label}</kbd>
      </form>
      {state.fullWindow !== undefined && (
        <button
          className="icon-button"
          aria-label={state.fullWindow ? "Exit full window" : "Full window"}
          aria-pressed={state.fullWindow}
          title={state.fullWindow ? "Exit full window (Esc)" : "Full window"}
          onClick={() => onCommand({ command: "full-window" })}
        >
          <svg viewBox="0 0 16 16" aria-hidden="true">
            {state.fullWindow ? (
              <path d="M6.5 2.5v4h-4M9.5 2.5v4h4M6.5 13.5v-4h-4M9.5 13.5v-4h4" />
            ) : (
              <path d="M2.5 6V2.5H6M10 2.5h3.5V6M2.5 10v3.5H6M10 13.5h3.5V10" />
            )}
          </svg>
        </button>
      )}
      {state.pick && (
        <button
          className="icon-button"
          aria-label="Select for chat"
          aria-pressed={state.pick.on}
          disabled={state.pick.disabled}
          title={
            state.pick.disabled
              ? "Finish editing to select items for chat"
              : state.pick.on
                ? "Stop selecting (Esc)"
                : "Select items on this page to attach to chat"
          }
          onClick={() => onCommand({ command: "pick" })}
        >
          <svg viewBox="0 0 16 16" aria-hidden="true">
            <path d="M4 2.5 12.5 9l-3.8.6 2.1 3.9-1.6.8-2.1-3.9L4 12.8z" />
          </svg>
        </button>
      )}
      <ActivityBadge state={state} onOpen={() => onCommand({ command: "activity" })} />
      <IssueBadge state={state} onOpen={() => onCommand({ command: "issues" })} />
      <button
        className="icon-button"
        aria-label="Keyboard shortcuts"
        title="Keyboard shortcuts (?)"
        onClick={() => onCommand({ command: "shortcuts" })}
      >
        ?
      </button>
    </>
  );
}

/** Shows non-blocking background activity (indexing and starter setup)
 * in the toolbar without pushing workspace content down. Hover lists active
 * processes; clicking toggles the live popover in the page. */
function ActivityBadge({ state, onOpen }: { state: PageState; onOpen: () => void }) {
  const activity = state.activity;
  if (!activity || activity.count <= 0) return null;
  const label =
    activity.count === 1 && activity.items[0]?.title
      ? activity.items[0].title
      : `${activity.count} active`;
  const lines = activity.items.map((item) =>
    item.detail ? `• ${item.title} · ${item.detail}` : `• ${item.title}`,
  );
  const tooltip = lines.length
    ? `Background activity:\n${lines.join("\n")}`
    : `${activity.count} background processes running`;
  const ariaLabel =
    activity.count === 1 && activity.items[0]
      ? activity.items[0].detail
        ? `${activity.items[0].title}: ${activity.items[0].detail}`
        : activity.items[0].title
      : `${activity.count} background processes running`;
  return (
    <button
      type="button"
      className="activity-badge"
      aria-label={ariaLabel}
      title={tooltip}
      onClick={onOpen}
    >
      <span className="activity-badge__spinner" aria-hidden="true" />
      <span className="activity-badge__label">{label}</span>
    </button>
  );
}

/** Mirrors the web header's validation badge: a count, or a mark while the
 * count is unknown because validation is running, stale, or failed. */
function IssueBadge({ state, onOpen }: { state: PageState; onOpen: () => void }) {
  const { issues, health } = state;
  const unknown = health === "running" || health === "stale" || health === "failed";
  if (state.section !== "notes" || issues === 0 || (issues == null && !unknown)) return null;
  const mark = health === "running" ? "…" : health === "stale" ? "old" : "?";
  return (
    <button
      className={`issue-badge ${health}`}
      aria-label={issues ? `Open ${issues} validation issues` : "Open validation status"}
      onClick={onOpen}
    >
      {issues ?? mark}
    </button>
  );
}
