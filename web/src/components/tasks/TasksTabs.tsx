import { type KeyboardEvent, type ReactNode, useId } from "react";

import { tabKeyTarget } from "../focusManagement";
import { navigateTasks } from "./tasksRoute";

/** The tab pattern in a page's header: one Tab stop, and arrows move and open. */
export function HeaderTabs<Tab extends string>({
  label,
  tabs,
  active,
  onSelect,
}: {
  label: string;
  tabs: readonly { id: Tab; label: ReactNode }[];
  active: Tab;
  onSelect: (tab: Tab) => void;
}) {
  const prefix = useId();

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
          id={`${prefix}${tab.id}`}
          type="button"
          role="tab"
          aria-selected={tab.id === active}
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

const TABS = [
  { id: "tasks", label: "Tasks" },
  { id: "runs", label: "All runs" },
] as const;

export function TasksTabs({ active }: { active: "tasks" | "runs" }) {
  return (
    <HeaderTabs
      label="Tasks views"
      tabs={TABS}
      active={active}
      onSelect={(tab) => navigateTasks({ allRuns: tab === "runs" })}
    />
  );
}
