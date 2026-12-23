import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, onTestFinished, vi } from "vitest";
import { queryKeys } from "../api/queryKeys";
import type { AgentEvent } from "../api/types";
import { withFakeEventSource } from "../test/fakeEventSource";
import { deferredReply, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { AgentWorkspace } from "./AgentWorkspace";
import {
  openSidebarTab,
  isSessionInSidebar,
  chatDraftKey,
  setChatDraftText,
} from "./chat/chatSession";
import {
  capabilities,
  readyStatus,
  settingsWith,
  session,
  setup,
} from "./AgentWorkspace.test-support";
import { draftText, typeDraft } from "../test/draftField";

describe("AgentWorkspace", () => {
  const http = withFakeFetch();
  const sources = withFakeEventSource();

  it("opens a secondary blank tab's draft and returns to the note", async () => {
    setup(http);
    const draftKey = chatDraftKey("", openSidebarTab());
    setChatDraftText(draftKey, "Unsent second tab");
    window.history.replaceState(
      { expandingChat: true, draftKey, returnTo: "/notes?path=home" },
      "",
      "/agent?session=",
    );
    onTestFinished(() => window.history.replaceState({}, "", "/"));
    render(<AgentWorkspace />);
    const field = await screen.findByRole("textbox", { name: "Message" });
    expect(within(field).getByText("Unsent second tab")).toBeVisible();
    fireEvent.click(screen.getByText("Back to note"));
    expect(window.location.pathname + window.location.search).toBe("/notes?path=home");
  });

  it("keeps task chats out of Chats and opens the ordinary session in the sidebar", async () => {
    const current = session();
    setup(http, { current });
    http.json("GET", "/api/agent/sessions", {
      sessions: [
        session({ id: "task", scheduledTaskId: "docs", title: "Task discussion" }),
        current,
      ],
    });
    render(<AgentWorkspace />);
    fireEvent.click(await screen.findByRole("button", { name: "Open in sidebar" }));
    expect(isSessionInSidebar(current.id)).toBe(true);
    expect(screen.queryByText("Task discussion")).toBeNull();
    expect(screen.getByRole("button", { name: "Show in sidebar" })).toBeVisible();
    expect(http.count("GET", "/api/tasks")).toBe(0);
    onTestFinished(() => window.history.replaceState({}, "", "/"));
    fireEvent.click(screen.getByRole("button", { name: "Tasks" }));
    expect(window.location.pathname).toBe("/tasks");
  });

  it.each(["select another", "create another", "select the deleted chat"])(
    "applies delayed deletion to the current list and selection when users %s",
    async (action) => {
      const first = session({ id: "first", title: "First chat" });
      const second = session({ id: "second", title: "Second chat" });
      const third = session({ id: "third", title: "Third chat" });
      const created = session({ id: "created", title: "Created chat" });
      const deleted = action === "select the deleted chat" ? second : first;
      setup(http);
      http.json("GET", "/api/agent/sessions", { sessions: [first, second, third] });

      for (const item of [first, second, third, created]) {
        http.json("GET", `/api/agent/sessions/${item.id}`, {
          session: item,
          messages: [],
          events: [],
        });
      }

      const deletion = deferredReply<{ deleted: boolean }>();
      http.on("DELETE", `/api/agent/sessions/${deleted.id}`, () => deletion.promise);
      http.json("POST", "/api/agent/sessions", { session: created });
      render(<AgentWorkspace />);
      await screen.findByRole("heading", { name: first.title });
      fireEvent.click(screen.getByRole("button", { name: `Delete ${deleted.title}` }));
      fireEvent.click(screen.getByRole("button", { name: `Confirm delete ${deleted.title}` }));

      if (action === "create another") {
        fireEvent.click(screen.getByRole("button", { name: "New chat" }));
        await screen.findByRole("heading", { name: created.title });
      } else {
        const next = action === "select another" ? third : second;
        fireEvent.click(screen.getByRole("button", { name: new RegExp(`^${next.title} `) }));
        await screen.findByRole("heading", { name: next.title });
      }

      await act(async () => deletion.resolve({ deleted: true }));

      const expected =
        action === "create another" ? created : action === "select another" ? third : first;

      await waitFor(() => {
        expect(
          screen.queryByRole("button", { name: new RegExp(`^${deleted.title} `) }),
        ).not.toBeInTheDocument();
        expect(screen.getByRole("heading", { name: expected.title })).toBeVisible();
        expect(
          screen.getByRole("button", { name: new RegExp(`^${expected.title} `) }),
        ).toBeVisible();
      });
    },
  );

  it("lists a chat made from Chats without opening it once the reader has gone elsewhere", async () => {
    const created = session({ id: "created", title: "Created chat" });
    const creation = deferredReply<{ session: typeof created }>();
    setup(http, { current: session({ title: "First chat" }) });
    http.on("POST", "/api/agent/sessions", () => creation.promise);
    window.history.replaceState({}, "", "/agent/sessions");
    onTestFinished(() => window.history.replaceState({}, "", "/"));
    const { queryClient, unmount } = render(<AgentWorkspace />);
    fireEvent.click((await screen.findAllByRole("button", { name: "New chat" }))[0]);
    window.history.pushState({}, "", "/notes");
    unmount();
    await act(async () => creation.resolve({ session: created }));

    await waitFor(() =>
      expect(JSON.stringify(queryClient.getQueryData(queryKeys.agent.sessions()))).toContain(
        "Created chat",
      ),
    );
    expect(window.location.pathname).toBe("/notes");
  });

  it("names every agent to install when none is installed", async () => {
    const response = settingsWith({ installed: false, loggedIn: false, capabilities });
    response.settings.harness = undefined;
    response.resolved = { reason: "none available" };
    http
      .json("GET", "/api/agent/settings", response)
      .json("GET", "/api/agent/sessions", { sessions: [] });

    render(<AgentWorkspace />);
    const notice = await screen.findByText(/No coding agent is installed/);
    expect(notice).toHaveTextContent(
      "No coding agent is installed. Install Claude Code, Codex, or Antigravity.",
    );
    expect(within(notice).getByRole("link", { name: "Codex" })).toHaveAttribute(
      "href",
      "https://github.com/openai/codex",
    );
    expect(screen.queryByRole("button", { name: /Rhizome agent chat|What changed/ })).toBeNull();
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
  });

  it("keeps the agent and its version behind the title's info mark", async () => {
    setup(http, { current: session({ model: "gpt-fast" }) });

    render(<AgentWorkspace />);
    const about = await screen.findByRole("button", { name: "About this page" });
    await waitFor(() =>
      expect(about).toHaveAccessibleDescription(expect.stringContaining("Codex")),
    );
    expect(screen.getByRole("button", { name: "GPT Standard · Medium" })).toBeVisible();
  });

  it("offers example questions in an empty thread that fill the composer", async () => {
    http
      .json("GET", "/api/agent/settings", settingsWith(readyStatus))
      .json("GET", "/api/agent/sessions", { sessions: [] });

    render(<AgentWorkspace />);

    const example = await screen.findByRole("button", {
      name: "What changed in this repository this week?",
    });

    fireEvent.click(example);
    expect(draftText(screen.getByLabelText("Message"))).toBe(
      "What changed in this repository this week?",
    );
    expect(screen.getByLabelText("Message")).toHaveFocus();
  });

  it("starts one session and sends once when the first message is submitted twice", async () => {
    setup(http);
    const created = session({ id: "created", title: "Created chat" });
    const creation = deferredReply<{ session: typeof created }>();
    http
      .on("POST", "/api/agent/sessions", () => creation.promise)
      .json("GET", "/api/agent/sessions/created", { session: created, messages: [], events: [] })
      .json("POST", "/api/agent/sessions/created/messages", { session: created });
    render(<AgentWorkspace />);

    const message = await screen.findByLabelText("Message");
    typeDraft(message, "hello");
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    // Stop takes Send's place while the chat opens; the shortcut still submits.
    fireEvent.keyDown(message, { key: "Enter", metaKey: true });
    await act(async () => creation.resolve({ session: created }));

    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/created/messages")).toBe(1));
    expect(http.count("POST", "/api/agent/sessions")).toBe(1);
  });

  it("sends a second message pressed while the first is on its way, unless its text changed", async () => {
    const current = session();
    const path = `/api/agent/sessions/${current.id}/messages`;
    setup(http, { current });

    const replies = [
      deferredReply<{ session: typeof current }>(),
      deferredReply<{ session: typeof current }>(),
    ];

    let sent = 0;
    http.on("POST", path, () => replies[sent++]?.promise ?? { session: current });
    render(<AgentWorkspace />);
    await waitFor(() => expect(sources.instances).toHaveLength(1));

    const composer = await screen.findByLabelText("Message");
    const enter = () => fireEvent.keyDown(composer, { key: "Enter" });
    typeDraft(composer, "first");
    enter();
    await waitFor(() => expect(http.count("POST", path)).toBe(1));

    typeDraft(composer, "second");
    enter();
    expect(http.count("POST", path)).toBe(1);
    await act(async () => replies[0]!.resolve({ session: current }));
    await waitFor(() => expect(http.count("POST", path)).toBe(2));
    expect(JSON.parse(http.requests("POST", path)[1]!.body ?? "").content).toBe("second");

    typeDraft(composer, "third");
    enter();
    typeDraft(composer, "third, and more");
    await act(async () => replies[1]!.resolve({ session: current }));
    expect(draftText(composer)).toBe("third, and more");
    expect(http.count("POST", path)).toBe(2);
  });

  it("opens the pane's unsent new chat apart from existing sessions", async () => {
    window.history.replaceState({}, "", "/agent?session=");
    onTestFinished(() => window.history.replaceState({}, "", "/"));
    const existing = session({ title: "Existing chat" });
    setup(http, { current: existing });
    setChatDraftText(chatDraftKey(""), "draft from the pane");
    render(<AgentWorkspace />);

    const existingChat = await screen.findByRole("button", { name: /^Existing chat / });
    const composer = screen.getByLabelText("Message");
    expect(draftText(composer)).toBe("draft from the pane");
    fireEvent.click(existingChat);
    await screen.findByRole("heading", { name: existing.title });
    expect(draftText(composer)).toBe("");
  });

  it("explains a missing agent above the composer and holds the draft", async () => {
    const response = settingsWith({ installed: false, loggedIn: false, capabilities });
    response.settings.harness = "claude";
    response.resolved.harness = "claude";
    response.harnesses = [
      { kind: "claude", status: { installed: false, loggedIn: false, capabilities } },
    ];
    http
      .json("GET", "/api/agent/settings", response)
      .json("GET", "/api/agent/sessions", { sessions: [] });

    render(<AgentWorkspace />);
    const notice = await screen.findByText(/Claude Code isn't installed/);
    expect(within(notice).getByRole("link", { name: "How to install" })).toHaveAttribute(
      "href",
      "https://docs.anthropic.com/en/docs/claude-code/setup",
    );
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();

    // The keyboard shortcut is gated too: nothing posts and the draft stays.
    const message = screen.getByLabelText("Message");
    typeDraft(message, "hello");
    fireEvent.keyDown(message, { key: "Enter", metaKey: true, ctrlKey: true });
    expect(http.requests("POST", "/api/agent/sessions")).toHaveLength(0);
    expect(draftText(message)).toBe("hello");
  });

  it("sends in a new chat when the open one runs another agent", async () => {
    const response = settingsWith(readyStatus);
    response.harnesses.push({ kind: "claude", status: { ...readyStatus, models: [] } });
    response.settings.harness = "claude";
    response.resolved.harness = "claude";
    const current = session();
    const created = session({ id: "created", harness: "claude", title: "hello" });
    http
      .json("GET", "/api/agent/settings", response)
      .json("GET", "/api/agent/sessions", { sessions: [current] })
      .json("GET", `/api/agent/sessions/${current.id}`, {
        session: current,
        messages: [],
        events: [],
      })
      .json("POST", "/api/agent/sessions", { session: created })
      .json("GET", "/api/agent/sessions/created", { session: created, messages: [], events: [] })
      .json("POST", "/api/agent/sessions/created/messages", { session: created });

    render(<AgentWorkspace />);
    expect(await screen.findByText("Sends in a new chat with Claude")).toBeVisible();
    typeDraft(screen.getByLabelText("Message"), "hello");
    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/created/messages")).toBe(1));
    expect(http.count("POST", `/api/agent/sessions/${current.id}/messages`)).toBe(0);
  });

  it("opens one chat when another window chose another agent", async () => {
    const response = settingsWith(readyStatus);
    response.harnesses.push({ kind: "claude", status: { ...readyStatus, models: [] } });
    const created = session({ id: "created", harness: "claude", title: "hello" });
    let creates = 0;
    http
      .json("GET", "/api/agent/settings", response)
      .json("GET", "/api/agent/sessions", { sessions: [] })
      // A runaway fails on its third chat rather than hanging the test.
      .on("POST", "/api/agent/sessions", () =>
        ++creates > 2 ? jsonReply({ error: "runaway" }, 500) : jsonReply({ session: created }),
      )
      .json("GET", "/api/agent/sessions/created", { session: created, messages: [], events: [] })
      .json("POST", "/api/agent/sessions/created/messages", { session: created });

    render(<AgentWorkspace />);
    await screen.findByRole("button", { name: /GPT Standard/ });
    typeDraft(screen.getByLabelText("Message"), "hello");
    http.json("GET", "/api/agent/settings", {
      ...response,
      settings: { ...response.settings, harness: "claude" },
      resolved: { harness: "claude", reason: "configured" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/created/messages")).toBe(1));
    expect(http.count("POST", "/api/agent/sessions")).toBe(1);
  });

  it("creates the new agent's chat only once choosing that agent is saved", async () => {
    const response = settingsWith(readyStatus);
    response.harnesses.push({
      kind: "claude",
      status: {
        ...readyStatus,
        models: [{ id: "opus", displayName: "Opus 5.5", efforts: ["high"], default: true }],
      },
    });
    const current = session();
    const created = session({ id: "created", harness: "claude", title: "hello" });
    const saving = deferredReply<typeof response>();
    http
      .json("GET", "/api/agent/settings", response)
      .on("PUT", "/api/agent/settings", () => saving.promise)
      .json("GET", "/api/agent/sessions", { sessions: [current] })
      .json("GET", `/api/agent/sessions/${current.id}`, {
        session: current,
        messages: [],
        events: [],
      })
      .json("POST", "/api/agent/sessions", { session: created })
      .json("GET", "/api/agent/sessions/created", { session: created, messages: [], events: [] })
      .json("POST", "/api/agent/sessions/created/messages", { session: created });

    render(<AgentWorkspace />);
    fireEvent.click(await screen.findByRole("button", { name: "GPT Standard · Medium" }));
    fireEvent.click(screen.getByRole("option", { name: /Opus 5.5/ }));
    expect(await screen.findByText("Sends in a new chat with Claude")).toBeVisible();
    typeDraft(screen.getByLabelText("Message"), "hello");
    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(http.count("POST", "/api/agent/sessions")).toBe(0);
    // Text typed while the message waits is kept for the next one.
    const composer = screen.getByRole("textbox", { name: "Message" });
    expect(composer).toHaveAttribute("aria-disabled", "false");
    typeDraft(composer, draftText(composer) + "and also");

    saving.resolve({
      ...response,
      settings: {
        harness: "claude",
        harnesses: {
          ...response.settings.harnesses,
          claude: { model: "opus", permissionMode: "approval-required" },
        },
      },
      resolved: { harness: "claude", model: "opus", reason: "configured" },
    });
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/created/messages")).toBe(1));
    expect(http.count("POST", "/api/agent/sessions")).toBe(1);
    const [createdRequest] = http.requests("POST", "/api/agent/sessions");
    const [sent] = http.requests("POST", "/api/agent/sessions/created/messages");
    expect(JSON.parse(sent!.body!)).toEqual({
      content: "hello",
      clientSubmissionId: JSON.parse(createdRequest!.body!).clientSubmissionId,
    });
    expect(draftText(composer)).toBe("and also");
  });

  it("stops a message still waiting for its choice to save", async () => {
    const response = settingsWith(readyStatus);
    response.harnesses.push({
      kind: "claude",
      status: {
        ...readyStatus,
        models: [{ id: "opus", displayName: "Opus 5.5", efforts: ["high"], default: true }],
      },
    });
    const current = session();
    const saving = deferredReply<typeof response>();
    http
      .json("GET", "/api/agent/settings", response)
      .on("PUT", "/api/agent/settings", () => saving.promise)
      .json("GET", "/api/agent/sessions", { sessions: [current] })
      .json("GET", `/api/agent/sessions/${current.id}`, {
        session: current,
        messages: [],
        events: [],
      });

    render(<AgentWorkspace />);
    fireEvent.click(await screen.findByRole("button", { name: "GPT Standard · Medium" }));
    fireEvent.click(screen.getByRole("option", { name: /Opus 5.5/ }));
    typeDraft(screen.getByLabelText("Message"), "hello");
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    fireEvent.click(await screen.findByRole("button", { name: "Stop" }));
    expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();

    await act(async () =>
      saving.resolve({
        ...response,
        settings: {
          harness: "claude",
          harnesses: {
            ...response.settings.harnesses,
            claude: { model: "opus", permissionMode: "approval-required" },
          },
        },
        resolved: { harness: "claude", model: "opus", reason: "configured" },
      }),
    );
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(http.count("POST", "/api/agent/sessions")).toBe(0);
    expect(http.count("POST", `/api/agent/sessions/${current.id}/messages`)).toBe(0);
    expect(draftText(screen.getByLabelText("Message"))).toBe("hello");
  });

  it("learns on return that a turn failed while another chat was open", async () => {
    const [first, second] = [
      session({ id: "first", title: "First chat" }),
      session({ id: "second", title: "Second chat" }),
    ];

    setup(http, { current: first });
    http.json("GET", "/api/agent/sessions", { sessions: [first, second] });
    http.json("GET", "/api/agent/sessions/second", {
      session: second,
      messages: [],
      events: [
        { id: 90, sessionId: "second", type: "diagnostic", createdAt: "2026-09-12T12:05:00Z" },
      ],
    });
    http.json("POST", "/api/agent/sessions/first/messages", {
      session: { ...first, turnRunning: true },
    });
    render(<AgentWorkspace />);
    await waitFor(() => expect(sources.instances).toHaveLength(1));
    typeDraft(await screen.findByLabelText("Message"), "work");
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await screen.findByRole("button", { name: "Stop" });

    fireEvent.click(screen.getByRole("button", { name: /^Second chat / }));
    await waitFor(() => expect(sources.latest().url).toContain("/second/events?after=90"));
    fireEvent.click(screen.getByRole("button", { name: /^First chat / }));
    await waitFor(() => expect(sources.latest().url).toMatch(/\/first\/events$/));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Stop" })).toBeNull());
  });

  it("offers Retry when a new chat's first read already has its failed turn", async () => {
    const created = session({ id: "new", title: "work" });
    const read = deferredReply();
    setup(http, {});
    http.json("GET", "/api/agent/sessions", { sessions: [] });
    http.json("POST", "/api/agent/sessions", { session: created });
    http.on("GET", "/api/agent/sessions/new", () => read.promise);
    http.json("POST", "/api/agent/sessions/new/messages", {
      session: { ...created, turnRunning: true },
    });
    render(<AgentWorkspace />);
    typeDraft(await screen.findByLabelText("Message"), "work");
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/new/messages")).toBe(1));

    const [sent] = http.requests("POST", "/api/agent/sessions/new/messages");
    const { clientSubmissionId } = JSON.parse(sent!.body ?? "");

    await act(async () =>
      read.resolve({
        session: created,
        messages: [
          {
            id: 1,
            sessionId: "new",
            role: "user",
            content: "work",
            clientSubmissionId,
            createdAt: "2026-09-12T12:00:01Z",
          },
        ],
        events: [
          {
            id: 7,
            sessionId: "new",
            type: "error",
            content: "It stopped.",
            result: { turnId: "t1" },
            createdAt: "2026-09-12T12:00:02Z",
          },
        ],
      }),
    );
    expect(await screen.findByRole("button", { name: "Retry" })).toBeVisible();
  });

  it("drops a waiting message when another conversation is opened", async () => {
    const response = settingsWith(readyStatus);
    const first = session({ id: "first", title: "First chat" });
    const second = session({ id: "second", title: "Second chat" });
    const saving = deferredReply<typeof response>();
    http
      .json("GET", "/api/agent/settings", response)
      .on("PUT", "/api/agent/settings", () => saving.promise)
      .json("GET", "/api/agent/sessions", { sessions: [first, second] });

    for (const item of [first, second]) {
      http.json("GET", `/api/agent/sessions/${item.id}`, {
        session: item,
        messages: [],
        events: [],
      });
    }

    render(<AgentWorkspace />);
    await screen.findByRole("heading", { name: first.title });
    fireEvent.click(await screen.findByRole("button", { name: "GPT Standard · Medium" }));
    fireEvent.click(screen.getByRole("option", { name: /GPT Fast/ }));
    typeDraft(screen.getByLabelText("Message"), "hello");
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    fireEvent.click(screen.getByRole("button", { name: /^Second chat / }));
    await screen.findByRole("heading", { name: second.title });

    await act(async () => saving.resolve(response));
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(screen.getByRole("heading", { name: second.title })).toBeVisible();
    expect(http.count("POST", `/api/agent/sessions/${first.id}/messages`)).toBe(0);
    // Each chat keeps its own draft: the unsent message waits in the first.
    expect(draftText(screen.getByLabelText("Message"))).toBe("");
    fireEvent.click(screen.getByRole("button", { name: /^First chat / }));
    await screen.findByRole("heading", { name: first.title });
    expect(draftText(screen.getByLabelText("Message"))).toBe("hello");
  });

  it("starts a chat for the chosen agent when the open chat is still loading", async () => {
    const response = settingsWith(readyStatus);

    response.harnesses.push({
      kind: "claude",
      status: {
        ...readyStatus,
        models: [{ id: "opus", displayName: "Opus 5.5", efforts: ["high"], default: true }],
      },
    });

    const current = session();
    const created = session({ id: "created", harness: "claude", title: "hello" });
    const loading = deferredReply<{ session: typeof current; messages: []; events: [] }>();
    const listing = deferredReply<{ sessions: (typeof current)[] }>();

    // A link opens the chat before the session list or the chat has loaded.
    window.history.replaceState({}, "", `/agent?session=${current.id}`);
    onTestFinished(() => window.history.replaceState({}, "", "/"));

    http
      .json("GET", "/api/agent/settings", response)
      .json("PUT", "/api/agent/settings", {
        ...response,
        settings: {
          harness: "claude",
          harnesses: {
            ...response.settings.harnesses,
            claude: { model: "opus", permissionMode: "approval-required" },
          },
        },
        resolved: { harness: "claude", model: "opus", reason: "configured" },
      })
      .on("GET", "/api/agent/sessions", () => listing.promise)
      .on("GET", `/api/agent/sessions/${current.id}`, () => loading.promise)
      .json("POST", "/api/agent/sessions", { session: created })
      .json("GET", "/api/agent/sessions/created", { session: created, messages: [], events: [] })
      .json("POST", "/api/agent/sessions/created/messages", { session: created })
      .json("POST", `/api/agent/sessions/${current.id}/messages`, { session: current });

    render(<AgentWorkspace />);
    fireEvent.click(await screen.findByRole("button", { name: "GPT Standard · Medium" }));
    fireEvent.click(screen.getByRole("option", { name: /Opus 5.5/ }));
    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(1));
    typeDraft(screen.getByLabelText("Message"), "hello");
    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    loading.resolve({ session: current, messages: [], events: [] });
    listing.resolve({ sessions: [current] });
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/created/messages")).toBe(1));
    expect(http.count("POST", `/api/agent/sessions/${current.id}/messages`)).toBe(0);
  });

  it("answers an approval from the dock above the composer and keeps one line for it", async () => {
    const current = session({ turnRunning: true });

    const approval: AgentEvent = {
      id: 3,
      sessionId: current.id,
      type: "approval-requested",
      createdAt: "2026-09-12T12:01:00Z",
      result: {
        turnId: "turn-1",
        requestId: "approval-1",
        name: "Run command",
        command: "make check",
        paths: ["web/src/components/AgentWorkspace.tsx"],
        reason: "Verify the change",
        allowForSession: true,
        input: { command: "make check" },
      },
    };

    setup(http, { current, events: [approval] });
    const answering = deferredReply<{ answered: boolean }>();
    http.on(
      "POST",
      `/api/agent/sessions/${current.id}/requests/approval-1`,
      () => answering.promise,
    );

    render(<AgentWorkspace />);
    const prompt = await screen.findByRole("region", { name: "Approval requested" });
    expect(prompt).toHaveTextContent("Run command");
    expect(prompt).toHaveTextContent("make check");
    expect(prompt).toHaveTextContent("AgentWorkspace.tsx");
    expect(prompt).toHaveTextContent("Verify the change");
    expect(within(prompt).getByRole("button", { name: "Allow for this chat" })).toBeVisible();
    expect(screen.getByText("Waiting for approval: Run command")).toBeVisible();

    fireEvent.click(within(prompt).getByRole("button", { name: "Allow" }));

    // The card holds its buttons until the answer lands, then closes.
    for (const button of within(prompt).getAllByRole("button")) expect(button).toBeDisabled();
    await act(async () => answering.resolve({ answered: true }));
    expect(screen.queryByRole("region", { name: "Approval requested" })).toBeNull();
    expect(
      JSON.parse(
        http.requests("POST", `/api/agent/sessions/${current.id}/requests/approval-1`)[0]?.body ??
          "{}",
      ),
    ).toEqual({ decision: "allow" });

    sources.latest().emitJSON(
      {
        id: 4,
        sessionId: current.id,
        type: "approval-decision",
        createdAt: "2026-09-12T12:01:01Z",
        result: { turnId: "turn-1", requestId: "approval-1", status: "allow" },
      },
      "agent_event",
    );
    expect(await screen.findByRole("button", { name: /^Allowed Run command/ })).toBeVisible();
  });

  it("hides allow-for-session when the approval request does not offer it", async () => {
    const current = session({ turnRunning: true });
    setup(http, {
      current,
      events: [
        {
          id: 1,
          sessionId: current.id,
          type: "approval-requested",
          createdAt: "2026-09-12T12:01:00Z",
          result: { requestId: "approval-1", name: "Write file" },
        },
      ],
    });
    render(<AgentWorkspace />);

    await screen.findByRole("region", { name: "Approval requested" });
    expect(screen.queryByRole("button", { name: "Allow for this chat" })).not.toBeInTheDocument();
  });

  it("keeps the turn active across a retrying error until completion", async () => {
    const current = session({ turnRunning: true });
    setup(http, { current });
    render(<AgentWorkspace />);

    await waitFor(() => expect(sources.instances).toHaveLength(1));
    expect(screen.getByRole("button", { name: "Stop" })).toBeVisible();

    act(() => {
      sources.latest().emitJSON(
        {
          id: 5,
          sessionId: current.id,
          type: "error",
          content: "temporary failure",
          result: { turnId: "turn-1", status: "retrying" },
          createdAt: "2026-09-12T12:01:02Z",
        },
        "agent_event",
      );
    });
    expect(await screen.findByText(/temporary failure/)).toBeVisible();
    expect(screen.getByRole("button", { name: "Stop" })).toBeVisible();

    http.json("GET", `/api/agent/sessions/${current.id}`, {
      session: { ...current, turnRunning: false },
      messages: [],
      events: [],
    });
    act(() => {
      sources.latest().emitJSON(
        {
          id: 6,
          sessionId: current.id,
          type: "turn-completed",
          result: { turnId: "turn-1" },
          createdAt: "2026-09-12T12:01:03Z",
        },
        "agent_event",
      );
    });
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: "Stop" })).not.toBeInTheDocument(),
    );
  });

  it("sends into a running turn with Enter, and shows a queued message until the agent takes it", async () => {
    const current = session({ turnRunning: true });
    const path = `/api/agent/sessions/${current.id}`;
    setup(http, { current });
    http.json("POST", `${path}/messages`, { session: current }, 202);
    render(<AgentWorkspace />);

    await waitFor(() => expect(sources.instances).toHaveLength(1));
    const composer = screen.getByLabelText("Message");
    typeDraft(composer, "Skip the slow ones");
    fireEvent.keyDown(composer, { key: "Enter", shiftKey: true });
    expect(http.count("POST", `${path}/messages`)).toBe(0);
    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(http.count("POST", `${path}/messages`)).toBe(1));

    const sent = JSON.parse(http.requests("POST", `${path}/messages`)[0]!.body ?? "");

    const updated = (id: number, queued: boolean) =>
      act(() =>
        sources.latest().emitJSON(
          {
            id,
            sessionId: current.id,
            type: "message-updated",
            message: {
              id: 7,
              sessionId: current.id,
              role: "user",
              content: "Skip the slow ones",
              clientSubmissionId: sent.clientSubmissionId,
              queued,
              createdAt: "2026-09-12T12:01:00Z",
            },
            createdAt: "2026-09-12T12:01:01Z",
          },
          "agent_event",
        ),
      );

    updated(20, true);
    expect(await screen.findByRole("region", { name: "Queued messages" })).toHaveTextContent(
      "Skip the slow ones",
    );
    expect(screen.getAllByText("Skip the slow ones")).toHaveLength(1);

    updated(21, false);
    await waitFor(() =>
      expect(screen.queryByRole("region", { name: "Queued messages" })).not.toBeInTheDocument(),
    );
    expect(screen.getAllByText("Skip the slow ones")).toHaveLength(1);
  });

  it("keeps the composer enabled when a send reply lands after the turn completed", async () => {
    const current = session();
    setup(http, { current });
    const send = deferredReply<{ session: typeof current }>();
    http.on("POST", `/api/agent/sessions/${current.id}/messages`, () => send.promise);
    render(<AgentWorkspace />);

    await waitFor(() => expect(sources.instances).toHaveLength(1));
    const composer = screen.getByLabelText("Message");
    await waitFor(() => expect(composer).toHaveAttribute("aria-disabled", "false"));
    typeDraft(composer, "ping");
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() =>
      expect(http.count("POST", `/api/agent/sessions/${current.id}/messages`)).toBe(1),
    );

    act(() => {
      sources.latest().emitJSON(
        {
          id: 7,
          sessionId: current.id,
          type: "turn-completed",
          result: { turnId: "turn-1" },
          createdAt: "2026-09-12T12:01:03Z",
        },
        "agent_event",
      );
    });
    // The refetch the terminal event triggers settles before the older send reply.
    await waitFor(() => expect(http.count("GET", `/api/agent/sessions/${current.id}`)).toBe(2));
    await act(async () => {});
    await act(async () => send.resolve({ session: { ...current, turnRunning: true } }));

    await waitFor(() => expect(composer).toHaveAttribute("aria-disabled", "false"));
    expect(screen.queryByRole("button", { name: "Stop" })).not.toBeInTheDocument();
  });

  it("offers Stop only once the server has accepted the message", async () => {
    const current = session();
    setup(http, { current });
    const send = deferredReply<{ session: typeof current }>();
    http.on("POST", `/api/agent/sessions/${current.id}/messages`, () => send.promise);
    render(<AgentWorkspace />);

    // The chat opens once the list loads; a message sent before then starts a new one.
    await waitFor(() => expect(sources.instances).toHaveLength(1));
    const composer = screen.getByLabelText("Message");
    await waitFor(() => expect(composer).toHaveAttribute("aria-disabled", "false"));
    typeDraft(composer, "ping");
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() =>
      expect(http.count("POST", `/api/agent/sessions/${current.id}/messages`)).toBe(1),
    );
    // Until the reply, the server may not know the turn, and would refuse an interrupt.
    expect(screen.queryByRole("button", { name: "Stop" })).not.toBeInTheDocument();

    await act(async () => send.resolve({ session: { ...current, turnRunning: true } }));
    expect(await screen.findByRole("button", { name: "Stop" })).toBeVisible();
  });

  it("offers Stop during a turn", async () => {
    const current = session({ turnRunning: true });
    setup(http, {
      current,
      events: [
        {
          id: 4,
          sessionId: current.id,
          type: "interrupt-requested",
          createdAt: "2026-09-12T12:02:00Z",
        },
      ],
    });
    http.json("POST", `/api/agent/sessions/${current.id}/interrupt`, { interrupted: true });

    render(<AgentWorkspace />);
    fireEvent.click(await screen.findByRole("button", { name: "Stop" }));
    await waitFor(() =>
      expect(http.count("POST", `/api/agent/sessions/${current.id}/interrupt`)).toBe(1),
    );
  });

  it("renders a Markdown table in an answer as a table", async () => {
    const current = session();
    http
      .json("GET", "/api/agent/settings", settingsWith(readyStatus))
      .json("GET", "/api/agent/sessions", { sessions: [current] })
      .json("GET", `/api/agent/sessions/${current.id}`, {
        session: current,
        messages: [
          {
            id: 1,
            sessionId: current.id,
            role: "assistant",
            content: "| Type | Notes |\n| --- | --- |\n| Spec | 3 |",
            createdAt: "2026-11-15T12:00:00Z",
          },
        ],
        events: [],
      });
    render(<AgentWorkspace />);

    const table = await screen.findByRole("table");
    expect(
      within(table)
        .getAllByRole("columnheader")
        .map((cell) => cell.textContent),
    ).toEqual(["Type", "Notes"]);
    expect(within(table).getByRole("cell", { name: "Spec" })).toBeVisible();
  });

  it("renders pre-harness history as read-only", async () => {
    setup(http, { current: session({ harness: undefined, readOnly: true }) });
    render(<AgentWorkspace />);

    expect(await screen.findByText(/Read-only history from before harness sessions/)).toBeVisible();
    expect(screen.getByLabelText("Message")).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByText("This pre-harness session is read-only.")).toBeVisible();
  });

  it("updates phased items in place and streams assistant text through the live region", async () => {
    const current = session({ turnRunning: true });
    setup(http, {
      current,
      events: [
        {
          id: 1,
          sessionId: current.id,
          type: "command-execution",
          createdAt: "2026-09-12T12:01:00Z",
          result: { turnId: "turn-1", itemId: "item-1", command: "go test", phase: "started" },
        },
        {
          id: 2,
          sessionId: current.id,
          type: "command-execution",
          createdAt: "2026-09-12T12:01:01Z",
          result: {
            turnId: "turn-1",
            itemId: "item-1",
            phase: "completed",
            exitCode: 0,
            output: "ok",
          },
        },
        {
          id: 3,
          sessionId: current.id,
          type: "file-change",
          createdAt: "2026-09-12T12:01:02Z",
          result: {
            turnId: "turn-1",
            itemId: "item-2",
            name: "Edit file",
            paths: ["web/src/components/AgentWorkspace.tsx"],
            input: { patch: "workspace" },
            phase: "started",
          },
        },
        {
          id: 4,
          sessionId: current.id,
          type: "file-change",
          createdAt: "2026-09-12T12:01:03Z",
          result: {
            turnId: "turn-1",
            itemId: "item-2",
            phase: "completed",
          },
        },
      ],
    });
    render(<AgentWorkspace />);
    fireEvent.click(await screen.findByRole("button", { name: /AgentWorkspace.tsx/ }));
    expect(screen.getAllByText(/go test/)).toHaveLength(1);
    expect(screen.getAllByText(/AgentWorkspace.tsx/)).toHaveLength(2);

    await waitFor(() => expect(sources.instances).toHaveLength(1));
    act(() => {
      sources.latest().emitJSON(
        {
          id: 5,
          sessionId: current.id,
          type: "message_delta",
          role: "assistant",
          content: "pong",
          createdAt: "2026-09-12T12:01:02Z",
          result: { turnId: "turn-1" },
        },
        "agent_event",
      );
    });
    expect(await screen.findByRole("article", { name: "Assistant response" })).toHaveTextContent(
      "pong",
    );
  });

  it("resumes assistant events after an HTTP failure closes the stream", async () => {
    const current = session({ turnRunning: true });
    setup(http, { current });
    const { unmount } = render(<AgentWorkspace />);
    await waitFor(() => expect(sources.instances).toHaveLength(1));
    const failed = sources.latest();
    vi.useFakeTimers();

    try {
      act(() => {
        failed.emitJSON(
          {
            id: 9,
            sessionId: current.id,
            type: "message_delta",
            role: "assistant",
            content: "Before outage",
            createdAt: "2026-09-12T12:01:00Z",
            result: { turnId: "turn-2" },
          },
          "agent_event",
        );
        failed.fail();
        vi.advanceTimersByTime(3_000);
      });
      const reopened = sources.latest();
      expect(reopened).not.toBe(failed);
      expect(reopened.url).toContain(`/sessions/${current.id}/events`);
      expect(new URL(reopened.url, "http://localhost").searchParams.get("after")).toBe("9");
      act(() => {
        reopened.emitJSON(
          {
            id: 10,
            sessionId: current.id,
            type: "message_delta",
            role: "assistant",
            content: "Recovered answer",
            createdAt: "2026-09-12T12:02:00Z",
            result: { turnId: "turn-2" },
          },
          "agent_event",
        );
      });
      expect(screen.getByRole("article", { name: "Assistant response" })).toHaveTextContent(
        "Recovered answer",
      );
    } finally {
      unmount();
      vi.useRealTimers();
    }
  });

  it("closes the event stream when unmounted", async () => {
    setup(http, { current: session() });
    const { unmount } = render(<AgentWorkspace />);
    await waitFor(() => expect(sources.instances).toHaveLength(1));
    const source = sources.latest();
    const remove = vi.spyOn(source, "removeEventListener");
    vi.useFakeTimers();

    try {
      source.fail();
      unmount();
      vi.advanceTimersByTime(3_000);
      expect(remove).toHaveBeenCalledWith("agent_event", expect.any(Function));
      expect(source.closed).toBe(true);
      expect(sources.instances).toHaveLength(1);
    } finally {
      vi.useRealTimers();
    }
  });
});
