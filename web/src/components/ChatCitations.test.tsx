import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, onTestFinished } from "vitest";

import { withFakeEventSource } from "../test/fakeEventSource";
import { deferredReply, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { AgentWorkspace } from "./AgentWorkspace";
import { readyStatus, session, settingsWith, setup } from "./AgentWorkspace.test-support";
import { ChatDrawer, useChatCitationReceiver } from "./ChatDrawer";
import { attachToChat, type CitationCandidate } from "./chat/citation";
import { chatPaneDraftKey, setChatAvailable } from "./chat/chatSession";
import { setPaneChat, toggleChat } from "./shellPanes";

const reviewDate: CitationCandidate = {
  kind: "element",
  label: "Review date",
  text: "Pilot review date | Unconfirmed",
  source: { kind: "note", title: "Pilot phase summary", route: "/notes/pilot#open-tensions" },
  heading: "Open Tensions",
  inspection: { values: { Assertion: "Pilot review date" }, coverage: "unknown" },
};

const callNotes: CitationCandidate = {
  kind: "quote",
  label: "We confirmed Friday",
  text: "We confirmed Friday for the pilot review.",
  source: { kind: "note", title: "Call notes", route: "/notes/call" },
};

function Page({ agentPage = false }: { agentPage?: boolean }) {
  useChatCitationReceiver();

  return (
    <>
      <button type="button">Reading here</button>
      {agentPage ? <AgentWorkspace /> : <ChatDrawer />}
    </>
  );
}

const MESSAGES = "/api/agent/sessions/agt-1/messages";

describe("citing into chat", () => {
  const http = withFakeFetch();

  withFakeEventSource();

  beforeEach(() => {
    window.history.replaceState({}, "", "/notes/pilot");
    window.localStorage.clear();
    setPaneChat(true);
    toggleChat(true);
    setChatAvailable(true);
    onTestFinished(() => setChatAvailable(false));
    http
      .json("GET", "/api/agent/settings", settingsWith(readyStatus))
      .json("POST", "/api/agent/sessions", { session: session() })
      .json("GET", "/api/agent/sessions/agt-1", { session: session(), messages: [], events: [] });
  });

  /** Attaches both items to a closed pane, then inserts a reference to the first. */
  async function compose() {
    render(<Page />);
    const reading = screen.getByRole("button", { name: "Reading here" });

    reading.focus();
    expect(screen.queryByRole("complementary", { name: "Chat" })).toBeNull();

    act(() => attachToChat([reviewDate, callNotes]));
    const pane = await screen.findByRole("complementary", { name: "Chat" });
    const composer = within(pane).getByRole<HTMLTextAreaElement>("textbox", { name: "Message" });

    // The pane opens, the person keeps their place, and nothing is sent.
    await act(() => new Promise((resolve) => requestAnimationFrame(resolve)));
    expect(reading).toHaveFocus();
    expect(http.count("POST", "/api/agent/sessions")).toBe(0);

    fireEvent.change(composer, { target: { value: "Is  still open?" } });
    composer.setSelectionRange(3, 3);
    fireEvent.click(within(pane).getByRole("button", { name: "Citation 1: Review date" }));
    const details = within(pane).getByRole("region", { name: "Citation 1: Review date" });

    expect(details).toHaveTextContent("Pilot review date | Unconfirmed");
    expect(details).toHaveTextContent("Open Tensions");
    fireEvent.click(within(details).getByText("View data"));
    expect(details).toHaveTextContent("Pilot review date");
    fireEvent.change(within(details).getByRole("textbox", { name: "Add a note (optional)" }), {
      target: { value: "Operations owns this" },
    });
    fireEvent.click(within(details).getByRole("button", { name: "Insert reference" }));

    expect(composer).toHaveValue("Is [1] still open?");
    expect(composer).toHaveAccessibleDescription("Citation 1: Review date");

    return { pane, composer };
  }

  it("sends a pasted file with its private path and shows its chip in the transcript", async () => {
    const name = "report.txt";
    const path = ".rhizome/agent/attachments/a/report.txt";

    http
      .json("POST", "/api/agent/attachments", { name, size: 4, path })
      .json("POST", MESSAGES, { session: session({ turnRunning: true }) }, 202);
    toggleChat(false);
    render(<Page />);
    const composer = screen.getByRole("textbox", { name: "Message" });

    fireEvent.change(composer, { target: { value: "Ingest " } });
    expect(
      fireEvent.paste(composer, { clipboardData: { files: [new File(["test"], name)] } }),
    ).toBe(false);
    expect(await screen.findByRole("button", { name: "Citation 1: report.txt" })).toBeVisible();
    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(http.count("POST", MESSAGES)).toBe(1));

    const body = JSON.parse(http.requests("POST", MESSAGES)[0]?.body ?? "{}");

    expect(body).toMatchObject({
      content: "Ingest 📎 report.txt [1]",
      citations: [
        {
          kind: "file",
          number: 1,
          label: name,
          text: "",
          source: { kind: "file", title: name, path },
        },
      ],
    });
    expect(body.citations[0]).not.toHaveProperty("inspection");
    const log = screen.getByRole("log", { name: "Conversation" });
    const chip = within(log).getByRole("button", { name: "Citation 1: report.txt" });

    expect(chip.querySelector("svg")).not.toBeNull();
    fireEvent.click(chip);
    const details = within(log).getByRole("region", { name: "Citation 1: report.txt" });

    expect(details.querySelector("blockquote")).toBeNull();
    expect(within(details).queryByText("View data")).toBeNull();
    expect(within(details).queryByText("Open source")).toBeNull();
  });

  it("collects items into the draft and sends them with the message", async () => {
    http.json("POST", MESSAGES, { session: session({ turnRunning: true }) }, 202);
    const { pane, composer } = await compose();

    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(http.count("POST", MESSAGES)).toBe(1));

    const body = JSON.parse(http.requests("POST", MESSAGES)[0]?.body ?? "{}");

    expect(body).toMatchObject({
      content: "Is [1] still open?",
      clientSubmissionId: expect.any(String),
      citations: [
        { ...reviewDate, id: expect.any(String), number: 1, note: "Operations owns this" },
        { ...callNotes, id: expect.any(String), number: 2 },
      ],
    });
    expect(body.citations[0].capturedAt).toEqual(expect.any(String));
    await waitFor(() => expect(composer).toHaveValue(""));
    expect(
      within(pane).queryByRole("group", { name: "Attached to this message" }),
    ).not.toHaveTextContent("Review date");

    // The transcript keeps the same labels and captured text.
    const log = within(pane).getByRole("log", { name: "Conversation" });

    fireEvent.click(within(log).getByRole("button", { name: "Citation 2: We confirmed Friday" }));
    expect(
      within(log).getByRole("region", { name: "Citation 2: We confirmed Friday" }),
    ).toHaveTextContent("We confirmed Friday for the pilot review.");
  });

  it("promotes the originating tab during a switch and keeps both drafts and citations separate", async () => {
    const creation = deferredReply<{ session: ReturnType<typeof session> }>();
    const created = session({ title: "Pilot review" });
    http
      .on("POST", "/api/agent/sessions", () => creation.promise)
      .json("GET", "/api/agent/sessions/agt-1", { session: created, messages: [] })
      .json("POST", MESSAGES, { session: created }, 202);
    render(<Page />);
    act(() => attachToChat([reviewDate]));
    const composer = () => screen.getByRole("textbox", { name: "Message" });

    const tabs = () =>
      within(screen.getByRole("tablist", { name: "Open chats" })).getAllByRole("tab");

    await screen.findByRole("button", { name: "Send" });
    fireEvent.change(composer(), { target: { value: "Question one" } });
    fireEvent.click(screen.getByRole("button", { name: "New chat" }));
    expect(composer()).toHaveValue("");
    act(() => attachToChat([callNotes]));
    fireEvent.change(composer(), { target: { value: "Question two" } });
    const secondKey = chatPaneDraftKey();
    fireEvent.keyDown(tabs()[1]!, { key: "ArrowLeft" });
    expect(tabs()[0]).toHaveFocus();
    expect(composer()).toHaveValue("Question one");
    expect(screen.getByRole("button", { name: "Citation 1: Review date" })).toBeVisible();
    expect(screen.queryByText(callNotes.label)).toBeNull();
    fireEvent.keyDown(composer(), { key: "Enter" });
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions")).toBe(1));
    fireEvent.click(tabs()[1]!);
    expect(screen.queryByRole("button", { name: "Stop" })).toBeNull();
    await act(async () => creation.resolve({ session: created }));
    await waitFor(() => expect(http.count("POST", MESSAGES)).toBe(1));
    expect(JSON.parse(http.requests("POST", MESSAGES)[0]!.body!)).toMatchObject({
      content: "Question one",
      citations: [{ label: reviewDate.label, number: 1 }],
    });
    expect(tabs()[0]).toHaveTextContent("Pilot review");
    expect(tabs()[1]).toHaveAttribute("aria-selected", "true");
    expect(composer()).toHaveValue("Question two");
    expect(screen.getByRole("button", { name: "Citation 1: We confirmed Friday" })).toBeVisible();
    expect(screen.queryByRole("button", { name: "Citation 1: Review date" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Close Pilot review tab" }));
    // One chat needs no row of tabs.
    expect(screen.queryByRole("tablist", { name: "Open chats" })).toBeNull();
    expect(http.count("DELETE", "/api/agent/sessions/agt-1")).toBe(0);
    fireEvent.click(screen.getByRole("button", { name: "Open in Agent" }));
    expect(window.history.state).toMatchObject({
      expandingChat: true,
      draftKey: secondKey,
      returnTo: "/notes/pilot",
    });
  });

  it("keeps only the text and citation added while the first chat opens", async () => {
    const creation = deferredReply<{ session: ReturnType<typeof session> }>();
    http
      .on("POST", "/api/agent/sessions", () => creation.promise)
      .json("POST", MESSAGES, { session: session() }, 202);
    const { pane, composer } = await compose();

    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions")).toBe(1));
    act(() => attachToChat([{ ...callNotes, label: "Follow-up evidence" }]));
    fireEvent.change(composer, { target: { value: composer.value + "Check this too" } });
    await act(async () => creation.resolve({ session: session() }));
    await waitFor(() => expect(http.count("POST", MESSAGES)).toBe(1));

    const [created] = http.requests("POST", "/api/agent/sessions");
    expect(JSON.parse(http.requests("POST", MESSAGES)[0]!.body!)).toMatchObject({
      content: "Is [1] still open?",
      clientSubmissionId: JSON.parse(created!.body!).clientSubmissionId,
      citations: [
        { label: "Review date", number: 1, note: "Operations owns this" },
        { label: "We confirmed Friday", number: 2 },
      ],
    });
    expect(composer).toHaveValue("Check this too");
    expect(
      within(pane).getByRole("button", { name: "Citation 3: Follow-up evidence" }),
    ).toBeVisible();
    const tray = within(pane).getByRole("group", { name: "Attached to this message" });
    expect(within(tray).queryByRole("button", { name: "Citation 1: Review date" })).toBeNull();
  });

  it("returns a failed send to the composer and retries it as the same send", async () => {
    let attempts = 0;

    http.on("POST", MESSAGES, () =>
      attempts++ === 0
        ? jsonReply({ error: "harness unavailable" }, 400)
        : jsonReply({ session: session({ turnRunning: true }) }, 202),
    );
    const { pane, composer } = await compose();

    fireEvent.keyDown(composer, { key: "Enter" });
    expect(await within(pane).findByRole("alert")).toHaveTextContent("harness unavailable");
    expect(composer).toHaveValue("Is [1] still open?");
    expect(composer).toHaveAccessibleDescription("Citation 1: Review date");
    expect(
      within(pane).getByRole("button", { name: "Citation 2: We confirmed Friday" }),
    ).toBeVisible();

    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(http.count("POST", MESSAGES)).toBe(2));

    const [first, second] = http
      .requests("POST", MESSAGES)
      .map((request) => JSON.parse(request.body ?? "{}"));

    expect(second.clientSubmissionId).toBe(first.clientSubmissionId);
    expect(second.citations).toEqual(first.citations);
  });

  it("marks stored messages so their text can be quoted", async () => {
    window.localStorage.setItem("rhizome:chat:session:v1", "agt-1");
    http.json("GET", "/api/agent/sessions/agt-1", {
      session: session(),
      messages: [
        {
          id: 7,
          sessionId: "agt-1",
          role: "assistant",
          content: "Friday is confirmed.",
          createdAt: "2026-12-02T12:00:00Z",
        },
      ],
      events: [],
    });
    toggleChat(false);
    render(<Page />);

    const text = await screen.findByText("Friday is confirmed.");
    const root = text.closest("[data-cite-message-id]");

    expect(root).toHaveAttribute("data-cite-message-id", "7");
    expect(root).toHaveAttribute("data-cite-session-id", "agt-1");
    expect(root).toHaveAttribute("data-cite-role", "assistant");
  });

  it("adds to the Agent page's composer there, without opening the pane", async () => {
    const current = session({ id: "agt-2", title: "Pilot questions" });

    setChatAvailable(false);
    window.history.replaceState({}, "", "/agent");
    setup(http, { current });
    render(<Page agentPage />);
    await screen.findByRole("heading", { name: "Pilot questions" });

    act(() => attachToChat([callNotes]));

    const chip = await screen.findByRole("button", { name: "Citation 1: We confirmed Friday" });

    expect(chip.closest("form")).toContainElement(screen.getByRole("textbox", { name: "Message" }));
    expect(screen.queryByRole("complementary", { name: "Chat" })).toBeNull();
    expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();
  });

  it("keeps a cited draft when its chat is deleted while Send waits for settings", async () => {
    const current = session();
    const response = settingsWith(readyStatus);
    const saving = deferredReply<typeof response>();

    setChatAvailable(false);
    window.history.replaceState({}, "", "/agent");
    setup(http, { current });
    http
      .on("PUT", "/api/agent/settings", () => saving.promise)
      .json("DELETE", `/api/agent/sessions/${current.id}`, { deleted: true })
      .json("POST", MESSAGES, { error: "Chat was deleted" }, 409);
    render(<Page agentPage />);
    await screen.findByRole("heading", { name: current.title });

    fireEvent.click(await screen.findByRole("button", { name: "GPT Standard · Medium" }));
    fireEvent.click(screen.getByRole("option", { name: /GPT Fast/ }));
    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(1));

    act(() => attachToChat([callNotes]));
    const message = screen.getByRole("textbox", { name: "Message" });

    fireEvent.change(message, { target: { value: "Review the decision" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await screen.findByRole("button", { name: "Stop" });
    fireEvent.click(screen.getByRole("button", { name: `Delete ${current.title}` }));
    fireEvent.click(screen.getByRole("button", { name: `Confirm delete ${current.title}` }));
    await waitFor(() => expect(screen.queryByRole("heading", { name: current.title })).toBeNull());
    await act(async () => saving.resolve(response));

    expect(http.count("POST", MESSAGES)).toBe(0);
    expect(screen.getByRole("textbox", { name: "Message" })).toHaveValue("Review the decision");
    expect(screen.getByRole("button", { name: "Citation 1: We confirmed Friday" })).toBeVisible();
  });
});
