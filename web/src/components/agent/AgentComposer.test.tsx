import { redo, undo } from "@codemirror/commands";
import { createRef } from "react";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { deferredReply, jsonReply } from "../../test/fakeFetch";
import { renderWithQueryClient } from "../../test/renderWithQueryClient";
import type { AgentSkill } from "../../api/types";
import {
  addChatCitations,
  moveChatDraft,
  resetChatPaneForTests,
  setChatDraftText,
  takeChatSubmission,
} from "../chat/chatSession";
import type { DraftFieldHandle } from "../chat/draftEditor";
import {
  draftSelection,
  draftText,
  draftView,
  selectDraft,
  typeDraft,
} from "../../test/draftField";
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
    canUseNewChat: vi.fn(),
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
  composerRef: createRef<DraftFieldHandle>(),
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
    const { container } = renderWithQueryClient(<AgentComposer {...props} onSubmit={onSubmit} />);
    const field = screen.getByRole("textbox", { name: "Message" });
    const frame = container.querySelector(".agent-composer__frame")!;
    const send = screen.getByRole("button", { name: "Send" });

    typeDraft(field, "Use  please");
    selectDraft(field, 4);
    expect(fireEvent.dragOver(frame, { dataTransfer: { types: ["text/plain"] } })).toBe(true);
    expect(fireEvent.drop(frame, { dataTransfer: { files: [] } })).toBe(true);
    fireEvent.paste(field, { clipboardData: { files: [], getData: () => "" } });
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
    // The file shows as a chip in the text, not again above it.
    const chip = await within(field).findByRole("button", { name: "Citation 1: A & B.pdf" });
    expect(chip).toHaveTextContent(/^A & B\.pdf$/);
    expect(screen.queryByRole("group", { name: "Attached to this message" })).toBeNull();
    expect(draftText(field)).toBe("Use 📎 A & B.pdf [1] please");
    expect(draftSelection(field)[0]).toBe("Use 📎 A & B.pdf [1]".length);
    expect(send).toBeEnabled();
    fireEvent.click(chip);
    const details = screen.getByRole("region", { name: "Citation 1: A & B.pdf" });
    fireEvent.click(within(details).getByRole("button", { name: "Remove" }));
    expect(draftText(field)).toBe("Use  please");
  });

  it("keeps the focus on a chip that opens", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      jsonReply({ name: "a.txt", size: 1, path: ".rhizome/agent/attachments/id/a.txt" }),
    );
    renderWithQueryClient(<AgentComposer {...props} />);
    const field = screen.getByRole("textbox", { name: "Message" });

    fireEvent.paste(field, { clipboardData: { files: [new File(["x"], "a.txt")] } });
    const chip = await within(field).findByRole("button", { name: "Citation 1: a.txt" });

    act(() => chip.focus());
    fireEvent.click(chip);
    expect(chip).toHaveAttribute("aria-expanded", "true");
    expect(chip).toHaveFocus();
  });

  it("removes a file with its chip in one Backspace, and undo brings both back", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      jsonReply({ name: "a.txt", size: 1, path: ".rhizome/agent/attachments/id/a.txt" }),
    );
    render(<AgentComposer {...props} />);
    const field = screen.getByRole("textbox", { name: "Message" });

    typeDraft(field, "Read ");
    fireEvent.paste(field, { clipboardData: { files: [new File(["x"], "a.txt")] } });
    await within(field).findByRole("button", { name: "Citation 1: a.txt" });
    expect(draftSelection(field)[0]).toBe("Read 📎 a.txt [1]".length);
    fireEvent.keyDown(field, { key: "Backspace" });
    expect(draftText(field)).toBe("Read ");
    expect(within(field).queryByRole("button")).toBeNull();
    expect(screen.queryByText(/a\.txt/)).toBeNull();
    expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();

    act(() => {
      undo(draftView(field));
    });
    expect(draftText(field)).toBe("Read 📎 a.txt [1]");
    expect(within(field).getByRole("button", { name: "Citation 1: a.txt" })).toBeVisible();
  });

  it("undoes an uploaded file and then the typing before it, but not a removed file", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      jsonReply({ name: "a.txt", size: 1, path: ".rhizome/agent/attachments/id/a.txt" }),
    );
    renderWithQueryClient(<AgentComposer {...props} />);
    const field = screen.getByRole("textbox", { name: "Message" });
    const step = (command: typeof undo) => act(() => void command(draftView(field)));

    typeDraft(field, "Read ");
    fireEvent.paste(field, { clipboardData: { files: [new File(["x"], "a.txt")] } });
    await within(field).findByRole("button", { name: "Citation 1: a.txt" });
    step(undo);
    expect(draftText(field)).toBe("Read ");
    step(undo);
    expect(draftText(field)).toBe("");
    step(redo);
    step(redo);
    fireEvent.click(within(field).getByRole("button", { name: "Citation 1: a.txt" }));
    fireEvent.click(screen.getByRole("button", { name: "Remove" }));
    expect(draftText(field)).toBe("Read ");
    step(undo);
    expect(draftText(field)).toBe("Read ");
  });

  it("cannot redo a file into the draft after a send of attachments alone", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      jsonReply({ name: "a.txt", size: 1, path: ".rhizome/agent/attachments/id/a.txt" }),
    );
    renderWithQueryClient(<AgentComposer {...props} />);
    const field = screen.getByRole("textbox", { name: "Message" });

    act(() => {
      addChatCitations(props.draftKey, [
        {
          kind: "quote",
          label: "Notes",
          text: "Quoted.",
          source: { kind: "note", title: "Notes" },
        },
      ]);
    });
    fireEvent.paste(field, { clipboardData: { files: [new File(["x"], "a.txt")] } });
    await within(field).findByRole("button", { name: /a\.txt/ });
    act(() => void undo(draftView(field)));
    expect(draftText(field)).toBe("");
    act(() => {
      expect(takeChatSubmission(props.draftKey)?.citations).toHaveLength(1);
    });
    act(() => void redo(draftView(field)));
    expect(draftText(field)).toBe("");
  });

  it("undoes a picked skill that replaced the typed letters", () => {
    renderWithQueryClient(<AgentComposer {...props} agent={makeAgent([{ name: "review" }])} />);
    const field = screen.getByRole("textbox", { name: "Message" });

    act(() => field.focus());
    typeDraft(field, "/view");
    fireEvent.keyDown(field, { key: "Enter" });
    expect(draftText(field)).toBe("$review ");
    act(() => void undo(draftView(field)));
    expect(draftText(field)).toBe("/view");
    act(() => void undo(draftView(field)));
    expect(draftText(field)).toBe("");
  });

  it("leaves the caret where the person moved it while a file uploaded", async () => {
    const upload = deferredReply();

    vi.spyOn(globalThis, "fetch").mockReturnValue(upload.promise);
    render(<AgentComposer {...props} />);
    const field = screen.getByRole("textbox", { name: "Message" });

    typeDraft(field, "Use  then summarize");
    selectDraft(field, 4);
    fireEvent.paste(field, { clipboardData: { files: [new File(["x"], "a.txt")] } });
    selectDraft(field, 19);
    await act(async () =>
      upload.resolve({ name: "a.txt", size: 1, path: ".rhizome/agent/attachments/id/a.txt" }),
    );
    expect(draftText(field)).toBe("Use 📎 a.txt [1] then summarize");
    expect(draftSelection(field)[0]).toBe("Use 📎 a.txt [1] then summarize".length);
  });

  it("puts the caret after a file attached to a draft that was never clicked", async () => {
    const upload = deferredReply();

    vi.spyOn(globalThis, "fetch").mockReturnValue(upload.promise);
    act(() => setChatDraftText(props.draftKey, "Read this"));
    const { container } = render(<AgentComposer {...props} />);
    const field = screen.getByRole("textbox", { name: "Message" });

    selectDraft(field, 9);
    fireEvent.change(container.querySelector('input[type="file"]')!, {
      target: { files: [new File(["x"], "b.txt")] },
    });
    await act(async () =>
      upload.resolve({ name: "b.txt", size: 1, path: ".rhizome/agent/attachments/id/b.txt" }),
    );
    expect(draftText(field)).toBe("Read this📎 b.txt [1]");
    expect(draftSelection(field)[0]).toBe("Read this📎 b.txt [1]".length);
  });

  it("keeps a selection that ends where a file lands off the new reference", async () => {
    const upload = deferredReply();

    vi.spyOn(globalThis, "fetch").mockReturnValue(upload.promise);
    render(<AgentComposer {...props} />);
    const field = screen.getByRole("textbox", { name: "Message" });

    typeDraft(field, "Review notes soon");
    selectDraft(field, 12);
    fireEvent.paste(field, { clipboardData: { files: [new File(["x"], "d.pdf")] } });
    selectDraft(field, 7, 12);
    await act(async () =>
      upload.resolve({ name: "d.pdf", size: 1, path: ".rhizome/agent/attachments/id/d.pdf" }),
    );
    expect(draftSelection(field)).toEqual([7, 12]);
  });

  it("cancels a stalled upload so the message can still be sent", async () => {
    const upload = deferredReply();

    vi.spyOn(globalThis, "fetch").mockReturnValue(upload.promise);
    render(<AgentComposer {...props} />);
    const field = screen.getByRole("textbox", { name: "Message" });

    typeDraft(field, "Summarize");
    fireEvent.paste(field, { clipboardData: { files: [new File(["x"], "slow.txt")] } });
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Cancel upload" }));
    expect(field).toHaveFocus();
    expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();
    await act(async () =>
      upload.resolve({ name: "slow.txt", size: 1, path: ".rhizome/agent/attachments/id/slow.txt" }),
    );
    expect(draftText(field)).toBe("Summarize");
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
    expect(draftText(field)).toBe("Other draft");
    rerender(<AgentComposer {...props} />);
    expect(draftText(field)).toBe("📎 plan.txt [1]");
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

  it("surfaces and inserts skills on $ and / triggers without submitting", async () => {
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
        composerRef={createRef<DraftFieldHandle>()}
      />,
    );
    const input = screen.getByRole("textbox", { name: "Message" });

    fireEvent.focus(input);
    expect(skillAgent.warmSkills).toHaveBeenCalled();

    typeDraft(input, "$rhi");
    expect(screen.getByRole("listbox", { name: "Skills" })).toBeVisible();
    expect(screen.getByRole("option", { name: /\$rhizome/ })).toBeVisible();
    expect(screen.queryByRole("option", { name: /babysit-pr/ })).toBeNull();

    fireEvent.keyDown(input, { key: "Enter" });
    expect(draftText(input)).toBe("$rhizome ");

    // Typing at once goes after the skill, and stays there after the next frame.
    const type = (text: string) =>
      act(() => {
        draftView(input).dispatch(draftView(input).state.replaceSelection(text), {
          userEvent: "input.type",
        });
      });

    type("a");
    await act(() => new Promise(requestAnimationFrame));
    type("b");
    expect(draftText(input)).toBe("$rhizome ab");
    typeDraft(input, "$rhizome ");
    expect(within(input).getByRole("button", { name: "Skill: rhizome" })).toHaveTextContent(
      /^rhizome$/,
    );
    expect(onSubmit).not.toHaveBeenCalled();
    expect(screen.queryByRole("listbox", { name: "Skills" })).toBeNull();

    // Slash trigger also works mid-message and Escape stays dismissed while typing in the same token.
    typeDraft(input, "$rhizome /baby");
    expect(screen.getByRole("option", { name: /\$babysit-pr/ })).toBeVisible();
    fireEvent.keyDown(input, { key: "Escape" });
    expect(screen.queryByRole("listbox", { name: "Skills" })).toBeNull();
    typeDraft(input, "$rhizome /babys");
    expect(screen.queryByRole("listbox", { name: "Skills" })).toBeNull();

    // Blurring the field (e.g. Shift+Tab or opening another popover) closes the picker.
    typeDraft(input, "$rhi");
    expect(screen.getByRole("listbox", { name: "Skills" })).toBeVisible();
    fireEvent.blur(input);
    expect(screen.queryByRole("listbox", { name: "Skills" })).toBeNull();
  });

  it("shows only complete invocations of the active provider's catalog as chips", () => {
    const skillAgent = makeAgent([
      { name: "client-harness-builder", description: "Builds harnesses", scope: "user" },
    ]);

    render(
      <AgentComposer {...props} agent={skillAgent} composerRef={createRef<DraftFieldHandle>()} />,
    );
    const input = screen.getByRole("textbox", { name: "Message" });

    const chips = () =>
      within(input)
        .queryAllByRole("button")
        .map((chip) => chip.textContent);

    const text =
      "Use $client-harness-builder, not $client-harness or /client-harness-builder in /usr/bin $client-harness-builder";

    // Codex is the active provider here, so `$` is its syntax; `/` stays prose.
    typeDraft(input, text);
    expect(draftText(input)).toBe(text);
    // The last is still being typed in the open picker; the first is followed by a comma.
    expect(screen.getByRole("listbox", { name: "Skills" })).toBeVisible();
    expect(chips()).toEqual([]);

    // Moving the caret off it finishes it, and moving back leaves it a chip.
    selectDraft(input, 0);
    expect(chips()).toEqual(["client-harness-builder"]);
    expect(input).toHaveAccessibleDescription("Skill: client-harness-builder");
    selectDraft(input, text.length);
    expect(screen.queryByRole("listbox", { name: "Skills" })).toBeNull();
    expect(chips()).toEqual(["client-harness-builder"]);

    // The chip opens its catalog description.
    const chip = () => within(input).getByRole("button", { name: "Skill: client-harness-builder" });
    fireEvent.click(chip());
    expect(chip()).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByRole("region", { name: "Skill: client-harness-builder" })).toHaveTextContent(
      "Builds harnesses",
    );

    // Editing a letter makes it prose again.
    typeDraft(input, "Use $client-harness-buildr");
    expect(chips()).toEqual([]);
    expect(input).not.toHaveAccessibleDescription();
    expect(screen.queryByRole("region", { name: "Skill: client-harness-builder" })).toBeNull();
  });
});
