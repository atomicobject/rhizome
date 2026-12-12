import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { SetupPlan } from "../api";
import type { Selection } from "./choices";
import { StarterGuide } from "./StarterGuide";

const addon = (id: string, label: string) => ({
  id,
  label,
  description: label,
  defaultFor: [],
  enabled: false,
});
const workflow = (id: string, label: string) => ({
  id,
  label,
  description: label,
  recommended: false,
});
const plan: SetupPlan = {
  root: "/work/acme",
  name: "acme",
  configured: false,
  findings: { docs: "Markdown", code: "Go" },
  workflow: "none",
  workflows: [
    workflow("agentic-engineering", "Agentic Engineering"),
    workflow("domain", "Agentic Engineering with domain modeling"),
    workflow("none", "Search and agent guidance only"),
  ],
  addons: [
    addon("action-items", "Action items"),
    addon("kb", "Knowledge Base"),
    addon("ao-kb", "AO KB knowledge"),
    addon("legacy-assessment", "Legacy assessment"),
  ],
  agents: [
    { id: "claude", label: "Claude Code", enabled: false },
    { id: "codex", label: "Codex", enabled: false },
  ],
  search: { provider: "off", ready: true, providers: [{ id: "off", label: "Off", ready: true }] },
  ignoredRepositories: [],
  pin: "",
  scope: { builtInApplies: false, keepIndexed: [], rules: [] },
  writes: { summary: [], files: [] },
};
const searchOnly: Selection = { workflow: "none", addons: [], agents: ["none"] };

function guide(selection: Selection, report: SetupPlan = plan) {
  const onStage = vi.fn();
  render(
    <StarterGuide
      plan={report}
      selection={selection}
      onStage={onStage}
      onClose={vi.fn()}
      closeLabel="Back to setup"
      applyLabel="choose Set up Rhizome"
    />,
  );
  return onStage;
}

describe("starter guide", () => {
  it("stages only the setting each answer changes", () => {
    const onStage = guide({ workflow: "none", addons: ["action-items"], agents: ["codex"] });
    fireEvent.click(screen.getByRole("button", { name: "Explore Agentic Engineering" }));
    fireEvent.click(screen.getByRole("radio", { name: /Specs traced to outside obligations/ }));
    expect(onStage).toHaveBeenLastCalledWith({ workflow: "domain" });

    fireEvent.click(screen.getByRole("button", { name: "Explore Knowledge Base" }));
    fireEvent.click(screen.getByRole("checkbox", { name: /Follow-ups in notes/ }));
    expect(onStage).toHaveBeenLastCalledWith({ addons: { "action-items": false } });

    fireEvent.click(screen.getByRole("checkbox", { name: /Claude Code/ }));
    expect(onStage).toHaveBeenLastCalledWith({ agents: ["codex", "claude"] });
  });

  it("turns starters off for search only and leaves other add-ons", () => {
    const onStage = guide({
      workflow: "agentic-engineering",
      addons: ["action-items", "kb"],
      agents: [],
    });
    fireEvent.click(screen.getByRole("button", { name: "Skip both starters" }));
    expect(onStage).toHaveBeenCalledWith({ workflow: "none", addons: { kb: false } });
  });

  it("explains what an older Rhizome cannot offer", () => {
    const older = {
      ...plan,
      workflows: plan.workflows.filter((w) => w.id !== "domain"),
      addons: plan.addons.filter((a) => a.id !== "kb"),
    };
    guide(searchOnly, older);
    expect(screen.getByRole("button", { name: "Use both" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Explore Knowledge Base" }));
    expect(screen.getByRole("checkbox", { name: /Claims and the sources/ })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Explore Agentic Engineering" }));
    const obligations = screen.getByRole("radio", { name: /Specs traced to outside/ });
    expect(obligations).toBeDisabled();
    expect(obligations.closest("label")).toHaveTextContent("Update Rhizome to choose it.");
  });

  it("respects add-ons that conflict with or depend on another", () => {
    const onStage = guide({
      workflow: "none",
      addons: ["ao-kb", "legacy-assessment", "action-items"],
      agents: ["none"],
    });
    expect(screen.getByRole("button", { name: "Use both" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Explore Knowledge Base" }));
    const kb = screen.getByRole("checkbox", { name: /Claims and the sources/ });
    expect(kb).toBeDisabled();
    expect(kb.closest("label")).toHaveTextContent("AO KB knowledge is on");
    const tasks = screen.getByRole("checkbox", { name: /Follow-ups in notes/ });
    expect(tasks).toBeChecked();
    expect(tasks).toBeDisabled();
    expect(tasks.closest("label")).toHaveTextContent("Legacy assessment needs it.");
    expect(onStage).not.toHaveBeenCalled();
  });
});
