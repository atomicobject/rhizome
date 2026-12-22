import { HeaderTabs } from "../HeaderTabs";
import { navigateTasks } from "./tasksRoute";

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
