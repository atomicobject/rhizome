import type { SetupChoices, SetupPlan } from "../api";

/** A repository's starters and agent guidance, as set up or as staged.
 * agents is ["none"] for no agent files, [] for the shared files only, or
 * the agents whose files are written beside the shared ones. A missing value means an older report cannot distinguish shared from off. */
export interface Selection {
  workflow: string;
  addons: string[];
  agents: string[] | undefined;
  /** Existing configuration can disable shared guidance independently. */
  namedOnly?: boolean;
}

/** What one guide answer changes. Everything it leaves out stays as staged. */
export interface Stage {
  workflow?: string;
  addons?: Record<string, boolean>;
  agents?: string[];
}

export const NO_AGENT_FILES = ["none"];
export const KNOWLEDGE_BASE = "kb";
export const ACTION_ITEMS = "action-items";
export const SPECS = "agentic-engineering";
export const OBLIGATIONS = "domain";

/** A first run starts with search alone: no starters, add-ons, agent
 * files, or semantic search provider. */
export const QUICK_SETUP: SetupChoices = {
  workflow: "none",
  addons: [],
  agents: NO_AGENT_FILES,
  search: "off",
  skip: [],
  keepIndexed: [],
  includeIgnored: [],
};

// shortcut: reports do not list add-on conflicts or dependents yet, so these
// mirror the starters' template.yaml; read them from the report once it has them.
const CONFLICTS: Record<string, string[]> = { kb: ["ao-kb"], "ao-kb": ["kb"] };
const NEEDED_BY: Record<string, string[]> = { "action-items": ["legacy-assessment"] };

export const agentFilesOff = (agents: string[] | undefined) => agents?.includes("none") ?? true;

export function agentsFrom(plan: SetupPlan): string[] | undefined {
  const named = plan.agents.filter((a) => a.enabled).map((a) => a.id);
  if (named.length) return named;
  if (plan.agentFiles === false) return NO_AGENT_FILES;
  return plan.agentFiles === undefined ? undefined : [];
}

/** The terminal's "none" label assumes shared agent files. Desktop offers them separately. */
export function workflowChoices(plan: SetupPlan) {
  return plan.workflows.map((w) =>
    w.id === "none"
      ? {
          ...w,
          label: "No engineering workflow",
          description:
            "Keep your own process. You can still add a knowledge base or agent guidance.",
        }
      : w,
  );
}

/** Add-ons a workflow turns on follow it; add-ons the person chose stay. */
export function withWorkflow(plan: SetupPlan, addons: string[], from: string, to: string) {
  return plan.addons
    .filter(
      (a) => a.defaultFor.includes(to) || (addons.includes(a.id) && !a.defaultFor.includes(from)),
    )
    .map((a) => a.id);
}

export function toggle(list: string[], value: string, on: boolean) {
  return on ? [...list.filter((v) => v !== value), value] : list.filter((v) => v !== value);
}

/** Applies a guide answer to first-run choices. */
export function stageChoices(plan: SetupPlan, choices: SetupChoices, stage: Stage): SetupChoices {
  let next = choices;
  if (stage.workflow !== undefined && stage.workflow !== next.workflow) {
    next = {
      ...next,
      workflow: stage.workflow,
      addons: withWorkflow(plan, next.addons, next.workflow, stage.workflow),
    };
  }
  for (const [id, on] of Object.entries(stage.addons ?? {})) {
    next = { ...next, addons: toggle(next.addons, id, on) };
  }
  return stage.agents ? { ...next, agents: stage.agents } : next;
}

/** Why the report's Rhizome cannot offer a workflow, if it cannot. */
export function workflowBlock(plan: SetupPlan, id: string) {
  return plan.workflows.some((w) => w.id === id)
    ? undefined
    : "This project's Rhizome version doesn't offer it. Update Rhizome to choose it.";
}

/** Why an add-on cannot be turned on or off from here, if it cannot. */
export function addonBlock(plan: SetupPlan, selection: Selection, id: string, on: boolean) {
  if (!plan.addons.some((a) => a.id === id))
    return "This project's Rhizome version doesn't offer it. Update Rhizome to add it.";
  const label = (other: string) => plan.addons.find((a) => a.id === other)?.label ?? other;
  if (on) {
    const clash = CONFLICTS[id]?.find((other) => selection.addons.includes(other));
    if (clash) return `${label(clash)} is on and defines the same types. Turn it off first.`;
  } else {
    const needer = NEEDED_BY[id]?.find((other) => selection.addons.includes(other));
    if (needer) return `${label(needer)} needs it.`;
  }
  return undefined;
}

/** "a", "a and b", "a, b, and c". */
export function joinWords(words: string[]) {
  if (words.length < 3) return words.join(" and ");
  return `${words.slice(0, -1).join(", ")}, and ${words[words.length - 1]}`;
}

export function starterSummary(plan: SetupPlan, selection: Selection) {
  const names = [
    ...(selection.workflow === "none"
      ? []
      : [plan.workflows.find((w) => w.id === selection.workflow)?.label ?? selection.workflow]),
    ...plan.addons.filter((a) => selection.addons.includes(a.id)).map((a) => a.label),
  ];
  return names.length ? joinWords(names) : "Search only";
}

export function agentSummary(plan: SetupPlan, agents: string[] | undefined, namedOnly = false) {
  if (!agents) return "Shared guidance unknown";
  if (agentFilesOff(agents)) return "Off";
  const names = plan.agents.filter((a) => agents.includes(a.id)).map((a) => a.label);
  if (namedOnly) return joinWords(names);
  return names.length ? `Shared files and ${joinWords(names)}` : "Shared files only";
}

/** The one thing to do first after setting up these choices. */
export function firstAction(selection: Selection, name: string) {
  const kb = selection.addons.includes(KNOWLEDGE_BASE);
  const specs = selection.workflow !== "none";
  if (agentFilesOff(selection.agents) && (kb || specs))
    return "Open Notes to explore the new views. To work with a coding agent, enable agent guidance in project settings.";
  if (kb && specs)
    return "Record the current behavior as claims with their sources, then write a spec for the change you want.";
  if (specs)
    return "Fill in your test commands in docs/engineering/quality-gates.md before you ask an agent to make a change.";
  if (kb)
    return "Add one source you trust, such as a design doc, and ask your agent to record the claims it supports.";
  if (selection.addons.includes(ACTION_ITEMS))
    return "Add a Person note for each assignee before you assign a checkbox to them.";
  if (!agentFilesOff(selection.agents))
    return `Open your coding agent in ${name} and ask it about one of your notes. It now knows how to search here.`;
  return "Open the workspace and search for a term you know is in your notes or code.";
}
