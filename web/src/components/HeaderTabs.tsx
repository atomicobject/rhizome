import { type KeyboardEvent, type ReactNode, useId } from "react";

import { selectedTabRef, tabKeyTarget } from "./focusManagement";

/**
 * The tab pattern in a page's header: one Tab stop, and arrows move and open.
 * With an `id`, each tab points at the one panel they share, `{id}-panel`,
 * which `aria-labelledby={id}-{tab}` names in turn.
 */
export function HeaderTabs<Tab extends string>({
  id,
  label,
  tabs,
  active,
  onSelect,
}: {
  id?: string;
  label: string;
  tabs: readonly { id: Tab; label: ReactNode }[];
  active: Tab;
  onSelect: (tab: Tab) => void;
}) {
  const own = useId();
  const prefix = `${id ?? own}-`;

  const onKeyDown = (event: KeyboardEvent, index: number) => {
    const next = tabKeyTarget(event.key, index, tabs.length);

    if (next === null) return;
    event.preventDefault();
    onSelect(tabs[next].id);
    document.getElementById(`${prefix}${tabs[next].id}`)?.focus();
  };

  return (
    <div className="view-tabs" role="tablist" aria-label={label}>
      {tabs.map((tab, index) => (
        <button
          key={tab.id}
          ref={tab.id === active ? selectedTabRef : undefined}
          id={`${prefix}${tab.id}`}
          type="button"
          role="tab"
          aria-selected={tab.id === active}
          aria-controls={id && `${id}-panel`}
          tabIndex={tab.id === active ? 0 : -1}
          onKeyDown={(event) => onKeyDown(event, index)}
          onClick={() => tab.id !== active && onSelect(tab.id)}
        >
          {tab.label}
        </button>
      ))}
    </div>
  );
}
