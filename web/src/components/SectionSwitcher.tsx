import {
  Braces,
  Check,
  ChevronDown,
  FolderOpen,
  ListChecks,
  Network,
  type LucideIcon,
} from "lucide-react";
import { useCallback, useEffect, useId, useRef, useState } from "react";

import type { Section } from "./desktopHost";
import { moveMenuFocus, usePopoverDismiss } from "./focusManagement";

type SectionEntry = {
  id: Section;
  label: string;
  index: number;
  Icon: LucideIcon;
};

const TOOL_SECTIONS: readonly SectionEntry[] = [
  { id: "ontology", label: "Ontology", index: 2, Icon: Network },
  { id: "explorer", label: "Explorer", index: 3, Icon: FolderOpen },
  { id: "graphql", label: "GraphQL", index: 6, Icon: Braces },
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

export type SectionSwitcherProps = {
  route: Section;
  tasksNeeds?: number;
  onSelect: (section: Section) => void;
};

export function SectionSwitcher({ route, onSelect, tasksNeeds = 0 }: SectionSwitcherProps) {
  const [open, setOpen] = useState(false);
  const rootRef = useRef<HTMLElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const menuId = useId();

  const close = useCallback(() => setOpen(false), []);
  usePopoverDismiss(open, rootRef, close);

  useEffect(() => {
    if (!open) return;

    const items = [
      ...(menuRef.current?.querySelectorAll<HTMLElement>('[role="menuitemradio"]') ?? []),
    ];

    (items.find((item) => item.getAttribute("aria-checked") === "true") ?? items[0])?.focus();
  }, [open]);

  const current = TOOL_SECTIONS.find((section) => section.id === route);

  function choose(section: Section) {
    setOpen(false);
    onSelect(section);
    triggerRef.current?.focus();
  }

  function renderItem(section: SectionEntry) {
    const selected = route === section.id;
    const shortcut = sectionShortcutLabel(section.index);
    const Icon = section.Icon;

    return (
      <button
        key={section.id}
        type="button"
        className="section-switcher__item"
        role="menuitemradio"
        aria-checked={selected}
        aria-keyshortcuts={ariaShortcut(section.index)}
        tabIndex={-1}
        onClick={() => choose(section.id)}
        onKeyDown={(event) => {
          if (event.key === "Enter" || event.key === " ") {
            event.preventDefault();
            choose(section.id);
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
          <kbd className="section-switcher__shortcut">{shortcut}</kbd>
        </span>
      </button>
    );
  }

  return (
    <nav className="section-switcher" aria-label="Primary" ref={rootRef}>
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
      <button
        ref={triggerRef}
        aria-current={current ? "page" : undefined}
        type="button"
        className="section-switcher__trigger"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? menuId : undefined}
        onClick={() => setOpen((value) => !value)}
        onKeyDown={(event) => {
          // Enter and Space use the button's own click, which also closes.
          if (event.key === "ArrowDown") {
            event.preventDefault();
            setOpen(true);
          }
        }}
      >
        <span>{current?.label ?? "More"}</span>
        <ChevronDown className="section-switcher__chevron" aria-hidden="true" strokeWidth={2} />
      </button>
      {open && (
        <div
          ref={menuRef}
          id={menuId}
          className="section-switcher__menu"
          role="menu"
          aria-label="More tools"
          onKeyDown={(event) => {
            // Tab leaves the menu, as in a native menu.
            if (event.key === "Tab") {
              triggerRef.current?.focus();
              setOpen(false);

              return;
            }

            if (moveMenuFocus(event.currentTarget, event.key)) {
              event.preventDefault();

              return;
            }

            if (event.key === "Home" || event.key === "End") {
              const items = [
                ...event.currentTarget.querySelectorAll<HTMLElement>('[role="menuitemradio"]'),
              ];

              if (items.length > 0) {
                event.preventDefault();
                items[event.key === "Home" ? 0 : items.length - 1]?.focus();
              }
            }
          }}
        >
          {TOOL_SECTIONS.map(renderItem)}
          <div className="section-switcher__separator" role="separator" />
          {renderItem({
            id: "tasks",
            label: tasksNeeds > 0 ? `Tasks (${tasksNeeds})` : "Tasks",
            index: 5,
            Icon: ListChecks,
          })}
        </div>
      )}
    </nav>
  );
}
