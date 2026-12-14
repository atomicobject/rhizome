import { createRef } from "react";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { deferredReply, jsonReply } from "../../test/fakeFetch";
import type { AgentSkill } from "../../api/types";
import { moveChatDraft, resetChatPaneForTests, setChatDraftText } from "../chat/chatSession";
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
  it("drops files at the caret and waits for the upload before allowing Send", async () => {
    const file = new File(["notes"], "A & B.pdf");
    const upload = deferredReply();
    const fetch = vi.spyOn(globalThis, "fetch").mockReturnValue(upload.promise);
    const onSubmit = vi.fn();
    const { container } = render(<AgentComposer {...props} onSubmit={onSubmit} />);
    const field = screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Message" });
    const frame = container.querySelector(".agent-composer__frame")!;
    const send = screen.getByRole("button", { name: "Send" });

    fireEvent.change(field, { target: { value: "Use  please" } });
    field.setSelectionRange(4, 4);
    expect(fireEvent.dragOver(frame, { dataTransfer: { types: ["text/plain"] } })).toBe(true);
    expect(fireEvent.drop(field, { dataTransfer: { files: [] } })).toBe(true);
    expect(fireEvent.paste(field, { clipboardData: { files: [] } })).toBe(true);
    expect(fetch).not.toHaveBeenCalled();

    const dataTransfer = { types: ["Files"], files: [file] };
    expect(fireEvent.dragOver(frame, { dataTransfer })).toBe(false);
    expect(frame).toHaveClass("is-dragging");
    expect(fireEvent.drop(frame, { dataTransfer })).toBe(false);
    expect(frame).not.toHaveClass("is-dragging");
    expect(fetch).toHaveBeenCalledWith(
      "/api/agent/attachments?name=A%20%26%20B.pdf",
      expect.objectContaining({ method: "POST", body: file }),
    );
    expect(send).toBeDisabled();
    fireEvent.keyDown(field, { key: "Enter", metaKey: true });
    expect(onSubmit).not.toHaveBeenCalled();

    upload.resolve({
      name: file.name,
      size: file.size,
      path: ".rhizome/agent/attachments/f/A & B.pdf",
    });
    expect(await screen.findByRole("button", { name: "Citation 1: A & B.pdf" })).toBeVisible();
    expect(field).toHaveValue("Use 📎 A & B.pdf [1] please");
    expect(field.selectionStart).toBe("Use 📎 A & B.pdf [1]".length);
    expect(container.querySelector("mark")).toHaveTextContent("📎 A & B.pdf [1]");
    expect(send).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "Remove Citation 1: A & B.pdf" }));
    expect(field).toHaveValue("Use  please");
  });

  it("leaves the caret where the person moved it while a file uploaded", async () => {
    const upload = deferredReply();

    vi.spyOn(globalThis, "fetch").mockReturnValue(upload.promise);
    render(<AgentComposer {...props} />);
    const field = screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Message" });

    fireEvent.change(field, { target: { value: "Use  then summarize" } });
    field.focus();
    field.setSelectionRange(4, 4);
    fireEvent.select(field);
    fireEvent.paste(field, { clipboardData: { files: [new File(["x"], "a.txt")] } });
    field.setSelectionRange(19, 19);
    fireEvent.select(field);
    await act(async () =>
      upload.resolve({ name: "a.txt", size: 1, path: ".rhizome/agent/attachments/id/a.txt" }),
    );
    expect(field).toHaveValue("Use 📎 a.txt [1] then summarize");
    expect(field.selectionStart).toBe("Use 📎 a.txt [1] then summarize".length);
  });

  it("puts the caret after a file attached to a draft that was never clicked", async () => {
    const upload = deferredReply();

    vi.spyOn(globalThis, "fetch").mockReturnValue(upload.promise);
    act(() => setChatDraftText(props.draftKey, "Read this"));
    const { container } = render(<AgentComposer {...props} />);
    const field = screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Message" });

    field.setSelectionRange(9, 9);
    fireEvent.change(container.querySelector('input[type="file"]')!, {
      target: { files: [new File(["x"], "b.txt")] },
    });
    await act(async () =>
      upload.resolve({ name: "b.txt", size: 1, path: ".rhizome/agent/attachments/id/b.txt" }),
    );
    expect(field).toHaveValue("Read this📎 b.txt [1]");
    expect(field.selectionStart).toBe("Read this📎 b.txt [1]".length);
  });

  it("keeps a selection that ends where a file lands off the new reference", async () => {
    const upload = deferredReply();

    vi.spyOn(globalThis, "fetch").mockReturnValue(upload.promise);
    render(<AgentComposer {...props} />);
    const field = screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Message" });

    fireEvent.change(field, { target: { value: "Review notes soon" } });
    field.focus();
    field.setSelectionRange(12, 12);
    fireEvent.select(field);
    fireEvent.paste(field, { clipboardData: { files: [new File(["x"], "d.pdf")] } });
    field.setSelectionRange(7, 12);
    fireEvent.select(field);
    await act(async () =>
      upload.resolve({ name: "d.pdf", size: 1, path: ".rhizome/agent/attachments/id/d.pdf" }),
    );
    expect([field.selectionStart, field.selectionEnd]).toEqual([7, 12]);
  });

  it("cancels a stalled upload so the message can still be sent", async () => {
    const upload = deferredReply();

    vi.spyOn(globalThis, "fetch").mockReturnValue(upload.promise);
    render(<AgentComposer {...props} />);
    const field = screen.getByRole("textbox", { name: "Message" });

    fireEvent.change(field, { target: { value: "Summarize" } });
    fireEvent.paste(field, { clipboardData: { files: [new File(["x"], "slow.txt")] } });
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Cancel upload" }));
    expect(field).toHaveFocus();
    expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();
    await act(async () =>
      upload.resolve({ name: "slow.txt", size: 1, path: ".rhizome/agent/attachments/id/slow.txt" }),
    );
    expect(field).toHaveValue("Summarize");
    expect(screen.queryByRole("button", { name: /slow\.txt/ })).toBeNull();
  });

  it("opens the multiple file picker, starts every upload and reports the server's error", async () => {
    const files = [new File(["one"], "one.txt"), new File(["two"], "two.txt")];

    const fetch = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValueOnce(jsonReply({ error: "File exceeds 50 MiB." }, 413))
      .mockResolvedValueOnce(
        jsonReply({ name: "two.txt", size: 3, path: ".rhizome/agent/attachments/b/two.txt" }),
      );

    const { container } = render(<AgentComposer {...props} />);
    const picker = container.querySelector<HTMLInputElement>('input[type="file"]')!;
    const opened = vi.spyOn(picker, "click");

    fireEvent.click(screen.getByRole("button", { name: "Attach files" }));
    expect(opened).toHaveBeenCalled();
    expect(picker.multiple).toBe(true);
    fireEvent.change(picker, { target: { files } });
    expect(fetch).toHaveBeenCalledTimes(2);
    expect(await screen.findByText("File exceeds 50 MiB.")).toBeVisible();
    expect(await screen.findByRole("button", { name: "Citation 1: two.txt" })).toBeVisible();
    expect(screen.queryByText("one.txt")).toBeNull();
  });

  it("follows the draft when a new session takes it during an upload", async () => {
    const upload = deferredReply();

    vi.spyOn(globalThis, "fetch").mockReturnValue(upload.promise);
    const { rerender } = render(<AgentComposer {...props} draftKey="new" />);
    const field = screen.getByRole("textbox", { name: "Message" });

    fireEvent.paste(field, { clipboardData: { files: [new File(["test"], "plan.txt")] } });
    act(() => {
      moveChatDraft("new", props.draftKey);
      setChatDraftText("new", "Other draft");
    });
    await act(async () =>
      upload.resolve({ name: "plan.txt", size: 4, path: ".rhizome/agent/attachments/id/plan.txt" }),
    );
    expect(field).toHaveValue("Other draft");
    rerender(<AgentComposer {...props} />);
    expect(field).toHaveValue("📎 plan.txt [1]");
    expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();
  });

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
