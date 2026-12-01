import { createRef, useState } from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { AgentSkill } from "../../api/types";
import { settingsWith, readyStatus } from "../AgentWorkspace.test-support";
import { AgentComposer } from "./AgentComposer";
import type { ChatAgent } from "./ChatAgentControls";
import { currentChoice } from "./chatAgent";

const response = settingsWith(readyStatus);

function makeAgent(skills: AgentSkill[] = []): ChatAgent {
  return {
    response,
    loaded: true,
    choice: currentChoice(response),
    blocker: undefined,
    readError: null,
    error: null,
    checking: false,
    fallback: undefined,
    newChat: false,
    choose: vi.fn(),
    saved: () => Promise.resolve(true),
    startsNewChat: () => false,
    recheck: vi.fn(),
    skills,
    skillsLoading: false,
    skillsError: "",
    warmSkills: vi.fn(),
    retrySkills: vi.fn(),
  };
}

const agent = makeAgent();

const props = {
  runningID: "",
  onError: vi.fn(),
  draft: "",
  onChange: vi.fn(),
  onSubmit: vi.fn(),
  composerRef: createRef<HTMLTextAreaElement>(),
  busy: false,
  blocked: false,
  readOnly: false,
  agent,
};

afterEach(() => vi.restoreAllMocks());

describe("AgentComposer", () => {
  it("names the chosen model and effort beside Send", () => {
    render(<AgentComposer {...props} />);
    expect(screen.getByRole("button", { name: "GPT Standard · Medium" })).toHaveAttribute(
      "title",
      expect.stringContaining("Codex · GPT Standard · Medium"),
    );
    expect(screen.getByRole("button", { name: "Ask first" })).toBeVisible();
  });

  it("uses the standard disabled button until a message can be sent", () => {
    const { rerender } = render(<AgentComposer {...props} />);
    const send = screen.getByRole("button", { name: "Send" });
    expect(send).toBeDisabled();
    expect(send).not.toHaveClass("button--primary");
    rerender(<AgentComposer {...props} draft="Explain this" />);
    expect(send).toBeEnabled();
    expect(send).toHaveClass("button--primary");
    fireEvent.click(send);
    expect(props.onSubmit).toHaveBeenCalledWith("Explain this");
    rerender(<AgentComposer {...props} draft="Explain this" busy />);
    expect(send).toBeDisabled();
    expect(send).not.toHaveClass("button--primary");
  });

  it("surfaces and inserts skills on $ and / triggers without submitting", () => {
    const onSubmit = vi.fn();

    const skillAgent = makeAgent([
      { name: "rhizome", description: "Project vault context", scope: "project" },
      { name: "babysit-pr", description: "Monitor pull requests", scope: "user" },
    ]);

    function Harness() {
      const [draft, setDraft] = useState("");
      const ref = createRef<HTMLTextAreaElement>();

      return (
        <AgentComposer
          {...props}
          agent={skillAgent}
          draft={draft}
          onChange={setDraft}
          onSubmit={onSubmit}
          composerRef={ref}
        />
      );
    }

    render(<Harness />);
    const input = screen.getByRole("textbox", { name: "Message" });

    fireEvent.focus(input);
    expect(skillAgent.warmSkills).toHaveBeenCalled();

    fireEvent.change(input, { target: { value: "$rhi" } });
    expect(screen.getByRole("listbox", { name: "Skills" })).toBeVisible();
    expect(screen.getByRole("option", { name: /\$rhizome/ })).toBeVisible();
    expect(screen.queryByRole("option", { name: /babysit-pr/ })).toBeNull();

    fireEvent.keyDown(input, { key: "Enter" });
    expect(input).toHaveValue("$rhizome ");
    expect(onSubmit).not.toHaveBeenCalled();
    expect(screen.queryByRole("listbox", { name: "Skills" })).toBeNull();

    // Slash trigger also works mid-message and Escape stays dismissed while typing in the same token.
    fireEvent.change(input, { target: { value: "$rhizome /baby" } });
    expect(screen.getByRole("option", { name: /\$babysit-pr/ })).toBeVisible();
    fireEvent.keyDown(input, { key: "Escape" });
    expect(screen.queryByRole("listbox", { name: "Skills" })).toBeNull();
    fireEvent.change(input, { target: { value: "$rhizome /babys" } });
    expect(screen.queryByRole("listbox", { name: "Skills" })).toBeNull();

    // Blurring the textarea (e.g. Shift+Tab or opening another popover) closes the picker.
    fireEvent.change(input, { target: { value: "$rhi" } });
    expect(screen.getByRole("listbox", { name: "Skills" })).toBeVisible();
    fireEvent.blur(input);
    expect(screen.queryByRole("listbox", { name: "Skills" })).toBeNull();
  });
});
