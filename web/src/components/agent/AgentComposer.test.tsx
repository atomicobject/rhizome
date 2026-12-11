import { createRef } from "react";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { AgentSkill } from "../../api/types";
import { resetChatPaneForTests, setChatDraftText } from "../chat/chatSession";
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
    refreshModels: vi.fn(),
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
  draftKey: "session:test",
  onSubmit: vi.fn(),
  composerRef: createRef<HTMLTextAreaElement>(),
  busy: false,
  blocked: false,
  readOnly: false,
  agent,
};

afterEach(() => {
  vi.restoreAllMocks();
  resetChatPaneForTests();
});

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
    act(() => setChatDraftText(props.draftKey, "Explain this"));
    expect(send).toBeEnabled();
    expect(send).toHaveClass("button--primary");
    fireEvent.click(send);
    expect(props.onSubmit).toHaveBeenCalled();
    rerender(<AgentComposer {...props} busy />);
    expect(send).toBeDisabled();
    expect(send).not.toHaveClass("button--primary");
  });

  it("surfaces and inserts skills on $ and / triggers without submitting", () => {
    const onSubmit = vi.fn();

    const skillAgent = makeAgent([
      { name: "rhizome", description: "Project vault context", scope: "project" },
      { name: "babysit-pr", description: "Monitor pull requests", scope: "user" },
    ]);

    render(
      <AgentComposer
        {...props}
        agent={skillAgent}
        onSubmit={onSubmit}
        composerRef={createRef<HTMLTextAreaElement>()}
      />,
    );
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

  it("marks only complete invocations of the active provider's catalog, as editable text", () => {
    const skillAgent = makeAgent([
      { name: "client-harness-builder", description: "Builds harnesses", scope: "user" },
    ]);

    render(
      <AgentComposer
        {...props}
        agent={skillAgent}
        composerRef={createRef<HTMLTextAreaElement>()}
      />,
    );
    const input = screen.getByRole("textbox", { name: "Message" });

    const marked = () =>
      [...document.querySelectorAll(".draft-field__mark")].map((mark) => mark.textContent);

    // Codex is the active provider here, so `$` is its syntax; `/` stays prose.
    fireEvent.change(input, {
      target: {
        value:
          "Use $client-harness-builder, not $client-harness or /client-harness-builder in /usr/bin $client-harness-builder",
      },
    });
    expect(input).toHaveValue(
      "Use $client-harness-builder, not $client-harness or /client-harness-builder in /usr/bin $client-harness-builder",
    );
    // The first is followed by a comma, so it is not a complete token.
    expect(marked()).toEqual(["$client-harness-builder"]);
    expect(input).toHaveAccessibleDescription("Skill: client-harness-builder");

    // The skill's chip shows it as written and opens its catalog description.
    const chip = screen.getByRole("button", { name: "Skill: client-harness-builder" });

    expect(chip).toHaveTextContent("$client-harness-builder");
    fireEvent.click(chip);
    expect(screen.getByRole("region", { name: "Skill: client-harness-builder" })).toHaveTextContent(
      "Builds harnesses",
    );

    // Editing a letter makes it prose again.
    fireEvent.change(input, { target: { value: "Use $client-harness-buildr" } });
    expect(marked()).toEqual([]);
    expect(input).not.toHaveAccessibleDescription();
    expect(screen.queryByRole("button", { name: "Skill: client-harness-builder" })).toBeNull();
  });
});
