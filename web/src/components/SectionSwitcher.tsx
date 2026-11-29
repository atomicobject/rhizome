import {
  Braces,
  Check,
  ChevronDown,
  FileText,
  FolderOpen,
  ListChecks,
  MessageSquare,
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

const PRIMARY_SECTIONS: readonly SectionEntry[] = [
  { id: "notes", label: "Notes", index: 1, Icon: FileText },
  { id: "ontology", label: "Ontology", index: 2, Icon: Network },
  { id: "explorer", label: "Explorer", index: 3, Icon: FolderOpen },
  { id: "agent", label: "Agent", index: 4, Icon: MessageSquare },
  { id: "tasks", label: "Tasks", index: 5, Icon: ListChecks },
];

const TOOL_SECTIONS: readonly SectionEntry[] = [
  { id: "graphql", label: "GraphQL", index: 6, Icon: Braces },
];

const ALL_SECTIONS = [...PRIMARY_SECTIONS, ...TOOL_SECTIONS];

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

  return ALL_SECTIONS[Number(match[1]) - 1]?.id ?? null;
}

export type SectionSwitcherProps = {
  route: Section;
  onSelect: (section: Section) => void;
};

export function SectionSwitcher({ route, onSelect }: SectionSwitcherProps) {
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

  const current = ALL_SECTIONS.find((section) => section.id === route) ?? PRIMARY_SECTIONS[0];

  function choose(section: Section) {
    setOpen(false);
    onSelect(section);
    triggerRef.current?.focus();
  }

  function renderItem(section: SectionEntry) {
    const selected = route === section.id;
    const mac = isMacPlatform();
    const shortcut = sectionShortcutLabel(section.index, mac);
    const ariaShortcut = mac ? `Alt+Meta+${section.index}` : `Control+Shift+${section.index}`;
    const Icon = section.Icon;

    return (
      <button
        key={section.id}
        type="button"
        className="section-switcher__item"
        role="menuitemradio"
        aria-checked={selected}
        aria-keyshortcuts={ariaShortcut}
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
        ref={triggerRef}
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
        <span>{current.label}</span>
        <ChevronDown className="section-switcher__chevron" aria-hidden="true" strokeWidth={2} />
      </button>
      {open && (
        <div
          ref={menuRef}
          id={menuId}
          className="section-switcher__menu"
          role="menu"
          aria-label="Sections"
          onKeyDown={(event) => {
            // Tab leaves the menu, as in a native menu.
            if (event.key === "Tab") {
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
          {PRIMARY_SECTIONS.map(renderItem)}
          <div className="section-switcher__separator" role="separator" />
          {TOOL_SECTIONS.map(renderItem)}
        </div>
      )}
    </nav>
  );
}
