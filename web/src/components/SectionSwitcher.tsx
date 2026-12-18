import {
  Bot,
  Braces,
  Check,
  ChevronDown,
  Contrast,
  FolderOpen,
  Keyboard,
  ListChecks,
  Network,
  NotebookText,
  type LucideIcon,
} from "lucide-react";
import { useCallback, useEffect, useId, useRef, useState } from "react";

import { AppearanceControls } from "./AppearanceMenu";
import { useKeyboardShortcuts } from "./KeyboardShortcuts";
import type { Section } from "./desktopHost";
import { moveMenuFocus, usePopoverDismiss } from "./focusManagement";

type SectionEntry = { id: Section; index: number; label: string; Icon: LucideIcon };

type ActionEntry = { id: "appearance" | "shortcuts"; label: string; Icon: LucideIcon };

const TOOL_SECTIONS: readonly SectionEntry[] = [
  { id: "ontology", label: "Ontology", index: 2, Icon: Network },
  { id: "explorer", label: "Explorer", index: 3, Icon: FolderOpen },
  { id: "graphql", label: "GraphQL", index: 6, Icon: Braces },
];

/** The sections the wide bar shows as buttons; a compact one lists them in its menu. */
const MAIN_SECTIONS: readonly SectionEntry[] = [
  { id: "notes", label: "Notes", index: 1, Icon: NotebookText },
  { id: "agent", label: "Agents", index: 4, Icon: Bot },
];

const SHORTCUTS: readonly Section[] = [
  "notes",
  "ontology",
  "explorer",
  "agent",
  "tasks",
  "graphql",
];

function ariaShortcut(index: number) {
  return isMacPlatform() ? `Alt+Meta+${index}` : `Control+Shift+${index}`;
}

export function isMacPlatform(): boolean {
  return typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform);
}

export function sectionShortcutLabel(index: number, mac = isMacPlatform()): string {
  return mac ? `⌥⌘${index}` : `Ctrl+Shift+${index}`;
}

export function sectionFromShortcut(event: KeyboardEvent, mac = isMacPlatform()): Section | null {
  if (event.isComposing) return null;

  const matched = mac
    ? event.altKey && event.metaKey && !event.ctrlKey && !event.shiftKey
    : event.ctrlKey && event.shiftKey && !event.altKey && !event.metaKey;

  if (!matched) return null;
  const match = /^Digit([1-6])$/.exec(event.code);

  if (!match) return null;

  return SHORTCUTS[Number(match[1]) - 1] ?? null;
}

const TASKS_SECTION: SectionEntry = { id: "tasks", label: "Tasks", index: 5, Icon: ListChecks };

export type SectionSwitcherProps = {
  route: Section;
  tasksNeeds?: number;
  onSelect: (section: Section) => void;
  /** One menu button named for the current section, for a phone's top bar. */
  compact?: boolean;
};

export function SectionSwitcher({
  route,
  onSelect,
  tasksNeeds = 0,
  compact = false,
}: SectionSwitcherProps) {
  const [panel, setPanel] = useState<"menu" | "appearance" | null>(null);
  const shortcuts = useKeyboardShortcuts();
  const rootRef = useRef<HTMLElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const panelId = useId();

  const close = useCallback(() => setPanel(null), []);
  usePopoverDismiss(panel !== null, rootRef, close);

  useEffect(() => {
    if (panel === "appearance") {
      panelRef.current?.querySelector<HTMLElement>('[aria-pressed="true"]')?.focus();

      return;
    }

    if (panel !== "menu") return;

    const items = [
      ...(panelRef.current?.querySelectorAll<HTMLElement>('[role="menuitemradio"]') ?? []),
    ];

    (items.find((item) => item.getAttribute("aria-checked") === "true") ?? items[0])?.focus();
  }, [panel]);

  const tools = TOOL_SECTIONS.find((section) => section.id === route);

  const current = compact
    ? (tools ?? MAIN_SECTIONS.find((section) => section.id === route) ?? TASKS_SECTION)
    : tools;

  function choose(entry: SectionEntry | ActionEntry) {
    if (entry.id === "appearance") {
      setPanel("appearance");

      return;
    }

    close();
    // The modal returns focus to the element active when it opened.
    triggerRef.current?.focus();

    if (entry.id === "shortcuts") shortcuts.show();
    else onSelect(entry.id);
  }

  function renderItem(section: SectionEntry | ActionEntry) {
    const isSection = "index" in section;
    const selected = isSection && route === section.id;
    const singleKey = section.id === "shortcuts" && shortcuts.singleKey;
    const shortcut = isSection ? sectionShortcutLabel(section.index) : singleKey ? "?" : null;
    const Icon = section.Icon;

    return (
      <button
        key={section.id}
        type="button"
        className="section-switcher__item"
        role={isSection ? "menuitemradio" : "menuitem"}
        aria-checked={isSection ? selected : undefined}
        aria-haspopup={isSection ? undefined : "dialog"}
        aria-keyshortcuts={
          isSection ? ariaShortcut(section.index) : singleKey ? "Shift+?" : undefined
        }
        tabIndex={-1}
        onClick={() => choose(section)}
        onKeyDown={(event) => {
          if (event.key === "Enter" || event.key === " ") {
            event.preventDefault();
            choose(section);
          }
        }}
      >
        <span className="section-switcher__check" aria-hidden="true">
          {selected ? <Check strokeWidth={2.2} /> : null}
        </span>
        <span className="section-switcher__icon" aria-hidden="true">
          <Icon strokeWidth={1.6} />
        </span>
        <span className="section-switcher__label">{section.label}</span>
        <span className="section-switcher__meta" aria-hidden="true">
          {shortcut && <kbd className="section-switcher__shortcut">{shortcut}</kbd>}
        </span>
      </button>
    );
  }

  return (
    <>
      {shortcuts.dialog}
      <nav className="section-switcher" aria-label="Primary" ref={rootRef}>
        {compact ? null : (
          <>
            <button
              type="button"
              className="section-switcher__trigger"
              aria-current={route === "notes" ? "page" : undefined}
              aria-keyshortcuts={ariaShortcut(1)}
              onClick={() => {
                close();
                onSelect("notes");
              }}
            >
              Notes
            </button>
            <button
              type="button"
              className="section-switcher__trigger"
              aria-current={route === "agent" || route === "tasks" ? "page" : undefined}
              aria-keyshortcuts={ariaShortcut(4)}
              aria-label={
                tasksNeeds > 0
                  ? `Agents, ${tasksNeeds} ${tasksNeeds === 1 ? "task needs" : "tasks need"} you`
                  : undefined
              }
              onClick={() => {
                close();
                onSelect("agent");
              }}
            >
              Agents
              {tasksNeeds > 0 && (
                <span className="section-switcher__count" aria-hidden="true">
                  {tasksNeeds}
                </span>
              )}
            </button>
          </>
        )}
        <button
          ref={triggerRef}
          aria-current={current ? "page" : undefined}
          type="button"
          className="section-switcher__trigger"
          aria-haspopup={panel === "appearance" ? "dialog" : "menu"}
          aria-expanded={panel !== null}
          aria-controls={panel ? panelId : undefined}
          onClick={() => setPanel(panel ? null : "menu")}
          onKeyDown={(event) => {
            // Enter and Space use the button's own click, which also closes.
            if (event.key === "ArrowDown") {
              event.preventDefault();
              setPanel("menu");
            }
          }}
        >
          <span>{current?.label ?? "More"}</span>
          {compact && tasksNeeds > 0 && (
            <span className="section-switcher__count" aria-hidden="true">
              {tasksNeeds}
            </span>
          )}
          <ChevronDown className="section-switcher__chevron" aria-hidden="true" strokeWidth={2} />
        </button>
        {panel === "menu" && (
          <div
            ref={panelRef}
            id={panelId}
            className="section-switcher__menu"
            role="menu"
            aria-label={compact ? "Sections" : "More tools"}
            onKeyDown={(event) => {
              // Tab leaves the menu, as in a native menu.
              if (event.key === "Tab") {
                triggerRef.current?.focus();
                setPanel(null);

                return;
              }

              if (moveMenuFocus(event.currentTarget, event.key)) {
                event.preventDefault();

                return;
              }

              if (event.key === "Home" || event.key === "End") {
                const items = [
                  ...event.currentTarget.querySelectorAll<HTMLElement>("[role^=menuitem]"),
                ];

                if (items.length > 0) {
                  event.preventDefault();
                  items[event.key === "Home" ? 0 : items.length - 1]?.focus();
                }
              }
            }}
          >
            {compact ? MAIN_SECTIONS.map(renderItem) : null}
            {TOOL_SECTIONS.map(renderItem)}
            <div className="section-switcher__separator" role="separator" />
            {renderItem({
              ...TASKS_SECTION,
              label: tasksNeeds > 0 ? `Tasks (${tasksNeeds})` : "Tasks",
            })}
            <div className="section-switcher__separator" role="separator" />
            {renderItem({ id: "appearance", label: "Appearance", Icon: Contrast })}
            {compact
              ? null
              : renderItem({ id: "shortcuts", label: "Keyboard shortcuts", Icon: Keyboard })}
          </div>
        )}
        {panel === "appearance" && (
          <div
            ref={panelRef}
            id={panelId}
            className="appearance-menu__panel"
            role="dialog"
            aria-label="Appearance"
          >
            <AppearanceControls />
          </div>
        )}
      </nav>
    </>
  );
}
