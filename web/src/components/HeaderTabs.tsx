import { useRef } from "react";

import { tabKeyTarget } from "./focusManagement";

export type HeaderTab<Id extends string> = { id: Id; label: string };

/** The sections of a page as the header's text tabs: one Tab stop, arrow keys, Home and End. */
export function HeaderTabs<Id extends string>({
  label,
  tabs,
  active,
  panelId,
  onSelect,
}: {
  label: string;
  tabs: readonly HeaderTab<Id>[];
  active: Id;
  /** The element whose content the tabs change. */
  panelId: string;
  onSelect: (id: Id) => void;
}) {
  const list = useRef<HTMLDivElement>(null);

  return (
    <div ref={list} className="view-tabs" role="tablist" aria-label={label}>
      {tabs.map((tab, index) => (
        <button
          key={tab.id}
          type="button"
          role="tab"
          aria-selected={tab.id === active}
          aria-controls={panelId}
          tabIndex={tab.id === active ? 0 : -1}
          onClick={() => onSelect(tab.id)}
          onKeyDown={(event) => {
            const next = tabKeyTarget(event.key, index, tabs.length);

            if (next === null) return;
            event.preventDefault();
            onSelect(tabs[next].id);
            list.current?.querySelectorAll<HTMLElement>("[role=tab]")[next]?.focus();
          }}
        >
          {tab.label}
        </button>
      ))}
    </div>
  );
}
