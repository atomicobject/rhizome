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
  Icon: LucideIcon;
};

const PRIMARY_SECTIONS: readonly SectionEntry[] = [
  { id: "notes", label: "Notes", Icon: FileText },
  { id: "ontology", label: "Ontology", Icon: Network },
  { id: "explorer", label: "Explorer", Icon: FolderOpen },
  { id: "agent", label: "Agent", Icon: MessageSquare },
  { id: "tasks", label: "Tasks", Icon: ListChecks },
];

const TOOL_SECTIONS: readonly SectionEntry[] = [{ id: "graphql", label: "GraphQL", Icon: Braces }];

const ALL_SECTIONS = [...PRIMARY_SECTIONS, ...TOOL_SECTIONS];

export type SectionSwitcherProps = {
  route: Section;
  onSelect: (section: Section) => void;
  tasksNeeds?: number;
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

  const current = ALL_SECTIONS.find((section) => section.id === route) ?? PRIMARY_SECTIONS[0];
  const needs = tasksNeeds > 0 ? tasksNeeds : 0;

  const triggerLabel =
    needs > 0
      ? route === "tasks"
        ? `Tasks, ${needs} need you`
        : `${current.label}, Tasks, ${needs} need you`
      : undefined;

  function choose(section: Section) {
    setOpen(false);
    onSelect(section);
    triggerRef.current?.focus();
  }

  function renderItem(section: SectionEntry) {
    const selected = route === section.id;
    const showCount = section.id === "tasks" && needs > 0;
    const Icon = section.Icon;

    return (
      <button
        key={section.id}
        type="button"
        className="section-switcher__item"
        role="menuitemradio"
        aria-checked={selected}
        aria-label={showCount ? `Tasks, ${needs} need you` : undefined}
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
        {showCount ? (
          <span className="section-switcher__meta" aria-hidden="true">
            {needs}
          </span>
        ) : null}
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
        aria-label={triggerLabel}
        onClick={() => setOpen((value) => !value)}
        onKeyDown={(event) => {
          if (event.key === "ArrowDown" || event.key === "Enter" || event.key === " ") {
            event.preventDefault();
            setOpen(true);
          }
        }}
      >
        <span>{current.label}</span>
        <ChevronDown className="section-switcher__chevron" aria-hidden="true" strokeWidth={2} />
        {needs > 0 ? (
          <span className="section-switcher__count" aria-hidden="true">
            {needs}
          </span>
        ) : null}
      </button>
      {open && (
        <div
          ref={menuRef}
          id={menuId}
          className="section-switcher__menu"
          role="menu"
          aria-label="Sections"
          onKeyDown={(event) => {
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
