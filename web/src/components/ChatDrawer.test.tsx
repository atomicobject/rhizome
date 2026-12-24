import { QueryClient } from "@tanstack/react-query";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, onTestFinished } from "vitest";

import { queryKeys } from "../api/queryKeys";
import type {
  AgentEvent,
  AgentMessage,
  AgentSessionResponse,
  AgentSettingsResponse,
} from "../api/types";
import { withFakeEventSource } from "../test/fakeEventSource";
import { deferredReply, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { capabilities, readyStatus, session, settingsWith } from "./AgentWorkspace.test-support";
import { upsertListedSession } from "./agent/useAgentThread";
import { AgentWorkspace } from "./AgentWorkspace";
import { ChatDrawer, chatFromView } from "./ChatDrawer";
import {
  addChatCitations,
  chatDraftKey,
  setChatAvailable,
  setChatDraftText,
} from "./chat/chatSession";
import { setPaneChat } from "./shellPanes";
import { draftText, typeDraft } from "../test/draftField";

const SESSION_KEY = "rhizome:chat:session:v1";

function event(id: number, type: string, result: AgentEvent["result"] = {}): AgentEvent {
  return {
    id,
    sessionId: "agt-1",
    type,
    result,
    createdAt: `2026-11-14T12:00:0${id}Z`,
  };
}

const thread: AgentSessionResponse = {
  session: session(),
  messages: [
    {
      id: 1,
      sessionId: "agt-1",
      role: "user",
      content: "Which types have no records?",
      context: { kind: "ontology", title: "Atlas", route: "/ontology" },
      createdAt: "2026-11-14T12:00:00Z",
    },
  ],
  events: [
    event(2, "tool-call", { turnId: "t1", itemId: "i1", name: "mcp__rhizome_page__page_text" }),
    event(3, "file-change", { turnId: "t1", itemId: "i2", paths: ["notes/types/spec.md"] }),
    event(4, "approval-requested", {
      turnId: "t1",
      requestId: "r1",
      name: "Delete 3 notes",
      reason: "Deleting content needs your approval.",
    }),
  ],
};

describe("Chat in the right pane", () => {
  const http = withFakeFetch();
  const sources = withFakeEventSource();

  beforeEach(() => {
    window.history.replaceState({}, "", "/ontology");
    window.localStorage.clear();
    setPaneChat(true);
    http.json("GET", "/api/agent/settings", {
      ...settingsWith(readyStatus),
      settings: {
        ...settingsWith(readyStatus).settings,
        harnesses: {
          codex: { model: "gpt-standard", permissionMode: "auto" },
          claude: { permissionMode: "auto" },
        },
      },
    });
  });

  it("starts a session with the first message and sends what the user is looking at", async () => {
    http
      .json("POST", "/api/agent/sessions", { session: session() })
      .json("GET", "/api/agent/sessions/agt-1", { session: session(), messages: [], events: [] })
      .json("POST", "/api/agent/sessions/agt-1/messages", {
        session: session({ turnRunning: true }),
      });
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    expect(
      await within(pane).findByRole("button", { name: "GPT Standard · Default" }),
    ).toBeVisible();
    expect(within(pane).getByRole("button", { name: "Auto" })).toBeVisible();

    const composer = within(pane).getByRole("textbox", { name: "Message" });
    typeDraft(composer, "Explain this graph");
    fireEvent.keyDown(composer, { key: "Enter" });

    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(1));
    const sent = http.requests("POST", "/api/agent/sessions/agt-1/messages")[0];
    expect(JSON.parse(sent?.body ?? "{}")).toEqual({
      content: "Explain this graph",
      clientSubmissionId: expect.any(String),
      context: {
        kind: "ontology",
        title: "Atlas",
        route: "/ontology",
        detail: "All types and how they relate",
      },
    });
    expect(window.localStorage.getItem(SESSION_KEY)).toBe("agt-1");
    expect(await within(pane).findByText("Explain this graph")).toBeVisible();
    expect(within(pane).getByRole("button", { name: "Stop" })).toBeVisible();

    // The turn ends over the stream, and the composer offers Send again.
    sources.latest().emitJSON(event(1, "turn-started", { turnId: "t1" }), "agent_event");
    sources.latest().emitJSON(event(2, "turn-completed", { turnId: "t1" }), "agent_event");
    expect(await within(pane).findByRole("button", { name: "Send" })).toBeVisible();
    expect(within(pane).queryByRole("button", { name: "Stop" })).toBeNull();
  });

  it("sends a view's request as a message, but never over the person's unsent draft", async () => {
    setChatAvailable(true);
    onTestFinished(() => setChatAvailable(false));
    http
      .json("POST", "/api/agent/sessions", { session: session() })
      .json("GET", "/api/agent/sessions/agt-1", { session: session(), messages: [], events: [] })
      .json("POST", "/api/agent/sessions/agt-1/messages", { session: session() });
    render(<ChatDrawer />);
    const pane = screen.getByRole("complementary", { name: "Chat" });
    await within(pane).findByRole("button", { name: "GPT Standard · Default" });

    act(() => void chatFromView("/ao-kb:curate Prepare a brief", "send"));

    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(1));
    const sent = http.requests("POST", "/api/agent/sessions/agt-1/messages")[0];
    expect(JSON.parse(sent?.body ?? "{}")).toMatchObject({
      content: "/ao-kb:curate Prepare a brief",
    });
    const composer = within(pane).getByRole("textbox", { name: "Message" });
    await waitFor(() => expect(draftText(composer)).toBe(""));

    typeDraft(composer, "half a thought");
    act(() => void chatFromView("Prepare another", "send"));
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));

    expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(1);
    expect(draftText(composer)).toBe("half a thought\n\nPrepare another");
  });

  it("sends a view's request that arrives before the chat settings load", async () => {
    setChatAvailable(true);
    onTestFinished(() => setChatAvailable(false));
    const loading = deferredReply<AgentSettingsResponse>();
    http
      .on("GET", "/api/agent/settings", () => loading.promise)
      .json("POST", "/api/agent/sessions", { session: session() })
      .json("GET", "/api/agent/sessions/agt-1", { session: session(), messages: [], events: [] })
      .json("POST", "/api/agent/sessions/agt-1/messages", { session: session() });
    render(<ChatDrawer />);

    act(() => void chatFromView("Prepare a brief", "send"));
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(http.count("POST", "/api/agent/sessions")).toBe(0);

    await act(async () => loading.resolve(settingsWith(readyStatus)));
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(1));
  });

  it("holds a view's request while the open chat loads and its turn runs", async () => {
    setChatAvailable(true);
    onTestFinished(() => setChatAvailable(false));
    window.localStorage.setItem(SESSION_KEY, "agt-1");
    const opening = deferredReply<AgentSessionResponse>();
    http
      .on("GET", "/api/agent/sessions/agt-1", () => opening.promise)
      .json("POST", "/api/agent/sessions/agt-1/messages", { session: session() });
    render(<ChatDrawer />);
    await screen.findByRole("button", { name: "GPT Standard · Default" });

    act(() => void chatFromView("Prepare a brief", "send"));
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(0);

    await act(async () =>
      opening.resolve({ session: session({ turnRunning: true }), messages: [], events: [] }),
    );
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(0);
    expect(draftText(screen.getByRole("textbox", { name: "Message" }))).toBe("Prepare a brief");
  });

  it("sends a view's request in a new chat when the saved one was deleted", async () => {
    setChatAvailable(true);
    onTestFinished(() => setChatAvailable(false));
    window.localStorage.setItem(SESSION_KEY, "agt-0");
    const opening = deferredReply<AgentSessionResponse>();
    http
      .on("GET", "/api/agent/sessions/agt-0", () => opening.promise)
      .json("POST", "/api/agent/sessions", { session: session() })
      .json("GET", "/api/agent/sessions/agt-1", { session: session(), messages: [], events: [] })
      .json("POST", "/api/agent/sessions/agt-1/messages", { session: session() });
    render(<ChatDrawer />);
    await screen.findByRole("button", { name: "GPT Standard · Default" });

    act(() => void chatFromView("Prepare a brief", "send"));
    await act(async () =>
      opening.resolve({ session: session({ archived: true }), messages: [], events: [] }),
    );

    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(1));
    expect(
      JSON.parse(http.requests("POST", "/api/agent/sessions/agt-1/messages")[0]?.body ?? "{}"),
    ).toMatchObject({ content: "Prepare a brief" });
  });

  it("leaves a waiting view request in the composer once the person moves to another page", async () => {
    setChatAvailable(true);
    onTestFinished(() => setChatAvailable(false));
    const loading = deferredReply<AgentSettingsResponse>();
    http.on("GET", "/api/agent/settings", () => loading.promise);
    render(<ChatDrawer />);

    act(() => void chatFromView("Summarize this page", "send"));
    window.history.pushState({}, "", "/tasks");
    await act(async () => loading.resolve(settingsWith(readyStatus)));
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));

    expect(http.count("POST", "/api/agent/sessions")).toBe(0);
    expect(draftText(screen.getByRole("textbox", { name: "Message" }))).toBe("Summarize this page");
  });

  it("holds a message until the permission mode chosen just before it is saved", async () => {
    window.localStorage.setItem(SESSION_KEY, "agt-1");
    const saving = deferredReply<AgentSettingsResponse>();
    http
      .on("PUT", "/api/agent/settings", () => saving.promise)
      .json("GET", "/api/agent/sessions/agt-1", { session: session(), messages: [], events: [] })
      .json("POST", "/api/agent/sessions/agt-1/messages", {
        session: session({ turnRunning: true }),
      });
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    fireEvent.click(await within(pane).findByRole("button", { name: "Auto" }));
    fireEvent.click(screen.getByRole("menuitemradio", { name: /Ask first/ }));
    const composer = within(pane).getByRole("textbox", { name: "Message" });
    typeDraft(composer, "Delete the drafts");
    fireEvent.keyDown(composer, { key: "Enter" });

    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(1));
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(0);

    const asked = settingsWith(readyStatus);
    asked.settings.harnesses.codex = { model: "gpt-standard", permissionMode: "approval-required" };
    saving.resolve(asked);
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(1));
  });

  it("drops a waiting message when New chat is pressed", async () => {
    window.localStorage.setItem(SESSION_KEY, "agt-1");
    const saving = deferredReply<AgentSettingsResponse>();
    http
      .on("PUT", "/api/agent/settings", () => saving.promise)
      .json("GET", "/api/agent/sessions/agt-1", { session: session(), messages: [], events: [] })
      .json("POST", "/api/agent/sessions/agt-1/messages", {
        session: session({ turnRunning: true }),
      });
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    fireEvent.click(await within(pane).findByRole("button", { name: "Auto" }));
    fireEvent.click(screen.getByRole("menuitemradio", { name: /Ask first/ }));
    const composer = within(pane).getByRole("textbox", { name: "Message" });
    typeDraft(composer, "Delete the drafts");
    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(1));

    fireEvent.click(within(pane).getByRole("button", { name: "New chat" }));
    saving.resolve(settingsWith(readyStatus));
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(0);
    expect(within(pane).getByRole("button", { name: "Send" })).toBeVisible();
  });

  it("cancels a message still waiting for its choice to save when Stop is pressed", async () => {
    const saving = deferredReply<AgentSettingsResponse>();
    http
      .on("PUT", "/api/agent/settings", () => saving.promise)
      .json("POST", "/api/agent/sessions", { session: session() })
      .json("POST", "/api/agent/sessions/agt-1/messages", {
        session: session({ turnRunning: true }),
      });
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    fireEvent.click(await within(pane).findByRole("button", { name: "Auto" }));
    fireEvent.click(screen.getByRole("menuitemradio", { name: /Ask first/ }));
    const composer = within(pane).getByRole("textbox", { name: "Message" });
    typeDraft(composer, "Delete the drafts");
    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(1));

    typeDraft(composer, "By date");
    fireEvent.click(within(pane).getByRole("button", { name: "Stop" }));
    expect(await within(pane).findByRole("button", { name: "Send" })).toBeVisible();
    expect(draftText(composer)).toBe("Delete the drafts\n\nBy date");

    const asked = settingsWith(readyStatus);
    asked.settings.harnesses.codex = { model: "gpt-standard", permissionMode: "approval-required" };
    saving.resolve(asked);
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(http.count("POST", "/api/agent/sessions")).toBe(0);
    expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(0);
    expect(draftText(composer)).toBe("Delete the drafts\n\nBy date");
    expect(within(pane).getByRole("button", { name: "Send" })).toBeVisible();
  });

  it("does not open a chat whose creation finished after Stop", async () => {
    const creating = deferredReply<{ session: ReturnType<typeof session> }>();
    http
      .on("POST", "/api/agent/sessions", () => creating.promise)
      .json("POST", "/api/agent/sessions/agt-1/messages", {
        session: session({ turnRunning: true }),
      });
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    const composer = await within(pane).findByRole("textbox", { name: "Message" });
    typeDraft(composer, "Delete the drafts");
    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions")).toBe(1));

    fireEvent.click(within(pane).getByRole("button", { name: "Stop" }));
    creating.resolve({ session: session() });
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(window.localStorage.getItem(SESSION_KEY)).toBeNull();
    expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(0);
    expect(draftText(composer)).toBe("Delete the drafts");
  });

  it("starts a new chat for another agent chosen while the saved chat loads", async () => {
    window.localStorage.setItem(SESSION_KEY, "agt-1");

    const loading = deferredReply<{
      session: ReturnType<typeof session>;
      messages: [];
      events: [];
    }>();

    const both = settingsWith(readyStatus);

    both.harnesses.push({
      kind: "claude",
      status: {
        ...readyStatus,
        models: [{ id: "opus", displayName: "Opus 5.5", efforts: ["high"], default: true }],
      },
    });
    const created = session({ id: "created", harness: "claude" });
    http
      .json("GET", "/api/agent/settings", both)
      .on("GET", "/api/agent/sessions/agt-1", () => loading.promise)
      .json("PUT", "/api/agent/settings", {
        ...both,
        settings: {
          harness: "claude",
          harnesses: {
            ...both.settings.harnesses,
            claude: { model: "opus", permissionMode: "approval-required" },
          },
        },
        resolved: { harness: "claude", model: "opus", reason: "configured" },
      })
      .json("POST", "/api/agent/sessions", { session: created })
      .json("GET", "/api/agent/sessions/created", { session: created, messages: [], events: [] })
      .json("POST", "/api/agent/sessions/created/messages", { session: created })
      .json("POST", "/api/agent/sessions/agt-1/messages", { session: session() });
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    fireEvent.click(await within(pane).findByRole("button", { name: /GPT Standard/ }));
    fireEvent.click(screen.getByRole("option", { name: /Opus 5.5/ }));
    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(1));
    const composer = within(pane).getByRole("textbox", { name: "Message" });
    typeDraft(composer, "Summarize this");
    fireEvent.keyDown(composer, { key: "Enter" });

    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(0);
    loading.resolve({ session: session(), messages: [], events: [] });
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/created/messages")).toBe(1));
    expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(0);
  });

  it("starts a new chat when the open chat cannot be read", async () => {
    window.localStorage.setItem(SESSION_KEY, "agt-1");

    const created = session({ id: "created" });

    http
      .on("GET", "/api/agent/sessions/agt-1", () => jsonReply({ error: "unavailable" }, 500))
      .json("POST", "/api/agent/sessions", { session: created })
      .json("GET", "/api/agent/sessions/created", { session: created, messages: [], events: [] })
      .json("POST", "/api/agent/sessions/created/messages", { session: created })
      .json("POST", "/api/agent/sessions/agt-1/messages", { session: session() });
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    const composer = await within(pane).findByRole("textbox", { name: "Message" });

    typeDraft(composer, "Summarize this");
    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/created/messages")).toBe(1));
    expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(0);
  });

  it("waits for a choice made while the open chat loads", async () => {
    window.localStorage.setItem(SESSION_KEY, "agt-1");

    const loading = deferredReply<AgentSessionResponse>();
    const saving = deferredReply<AgentSettingsResponse>();

    http
      .on("GET", "/api/agent/sessions/agt-1", () => loading.promise)
      .on("PUT", "/api/agent/settings", () => saving.promise)
      .json("POST", "/api/agent/sessions/agt-1/messages", {
        session: session({ turnRunning: true }),
      });
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    const composer = await within(pane).findByRole("textbox", { name: "Message" });

    typeDraft(composer, "Delete the drafts");
    fireEvent.keyDown(composer, { key: "Enter" });
    fireEvent.click(await within(pane).findByRole("button", { name: "Auto" }));
    fireEvent.click(screen.getByRole("menuitemradio", { name: /Ask first/ }));
    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(1));

    loading.resolve({ session: session(), messages: [], events: [] });
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(0);

    const asked = settingsWith(readyStatus);

    asked.settings.harnesses.codex = { model: "gpt-standard", permissionMode: "approval-required" };
    saving.resolve(asked);
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(1));
  });

  it("opens a chat for the agent chosen while the first chat was opening", async () => {
    const both = settingsWith(readyStatus);

    both.harnesses.push({
      kind: "claude",
      status: {
        ...readyStatus,
        models: [{ id: "opus", displayName: "Opus 5.5", efforts: ["high"], default: true }],
      },
    });

    const chosen: AgentSettingsResponse = {
      ...both,
      settings: {
        harness: "claude",
        harnesses: {
          ...both.settings.harnesses,
          claude: { model: "opus", permissionMode: "approval-required" },
        },
      },
      resolved: { harness: "claude", model: "opus", reason: "configured" },
    };

    const opening = deferredReply<AgentSessionResponse>();
    const claudeChat = session({ id: "claude-chat", harness: "claude" });
    let creates = 0;

    http
      .json("GET", "/api/agent/settings", both)
      .on("POST", "/api/agent/sessions", () =>
        creates++ === 0 ? opening.promise : jsonReply({ session: claudeChat }),
      )
      .on("PUT", "/api/agent/settings", () => {
        http.json("GET", "/api/agent/settings", chosen);

        return jsonReply(chosen);
      })
      .json("GET", "/api/agent/sessions/claude-chat", {
        session: claudeChat,
        messages: [],
        events: [],
      })
      .json("POST", "/api/agent/sessions/claude-chat/messages", { session: claudeChat })
      .json("POST", "/api/agent/sessions/agt-1/messages", { session: session() });
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    const composer = await within(pane).findByRole("textbox", { name: "Message" });

    typeDraft(composer, "Summarize this");
    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions")).toBe(1));
    fireEvent.click(within(pane).getByRole("button", { name: /GPT Standard/ }));
    fireEvent.click(screen.getByRole("option", { name: /Opus 5.5/ }));
    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(1));

    opening.resolve({ session: session(), messages: [], events: [] });
    await waitFor(() =>
      expect(http.count("POST", "/api/agent/sessions/claude-chat/messages")).toBe(1),
    );
    expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(0);
  });

  describe("when the server opens a chat with another agent than this window shows", () => {
    const opusStatus = {
      ...readyStatus,
      models: [{ id: "opus", displayName: "Opus 5.5", efforts: ["high"], default: true }],
    };

    const opened = session({ id: "opened", harness: "claude" });

    function serveOpenedChat() {
      let creates = 0;

      http
        // A runaway fails on its third chat rather than hanging the test.
        .on("POST", "/api/agent/sessions", () =>
          ++creates > 2 ? jsonReply({ error: "runaway" }, 500) : jsonReply({ session: opened }),
        )
        .json("GET", "/api/agent/sessions/opened", { session: opened, messages: [], events: [] })
        .json("POST", "/api/agent/sessions/opened/messages", { session: opened });
    }

    async function sendFromPane() {
      render(<ChatDrawer />);
      const pane = screen.getByRole("complementary", { name: "Chat" });
      const composer = within(pane).getByRole("textbox", { name: "Message" });

      await within(pane).findByRole("button", { name: /GPT Standard/ });
      typeDraft(composer, "Summarize this");

      return { pane, composer, enter: () => fireEvent.keyDown(composer, { key: "Enter" }) };
    }

    it("opens one chat and shows the agent another window chose", async () => {
      const both = settingsWith(readyStatus);
      both.harnesses.push({ kind: "claude", status: opusStatus });
      http.json("GET", "/api/agent/settings", both);
      serveOpenedChat();
      const { pane, enter } = await sendFromPane();

      http.json("GET", "/api/agent/settings", {
        ...both,
        settings: { ...both.settings, harness: "claude" },
        resolved: { harness: "claude", model: "opus", reason: "configured" },
      });
      enter();

      await waitFor(() =>
        expect(http.count("POST", "/api/agent/sessions/opened/messages")).toBe(1),
      );
      expect(http.count("POST", "/api/agent/sessions")).toBe(1);
      expect(within(pane).getByRole("button", { name: /Opus 5.5/ })).toBeVisible();
    });

    it("opens one chat when the server's agent is not listed here", async () => {
      const response = settingsWith(readyStatus);
      http.json("GET", "/api/agent/settings", {
        ...response,
        resolved: { harness: "claude", reason: "configured" },
      });
      serveOpenedChat();
      (await sendFromPane()).enter();

      await waitFor(() =>
        expect(http.count("POST", "/api/agent/sessions/opened/messages")).toBe(1),
      );
      expect(http.count("POST", "/api/agent/sessions")).toBe(1);
    });

    it("keeps the message when the server's choice cannot be read", async () => {
      serveOpenedChat();
      const { composer, enter } = await sendFromPane();

      http.on("GET", "/api/agent/settings", () =>
        jsonReply({ error: "settings unavailable" }, 400),
      );
      enter();

      expect(await screen.findByText("settings unavailable")).toBeVisible();
      expect(draftText(composer)).toBe("Summarize this");
      expect(http.count("POST", "/api/agent/sessions")).toBe(1);
    });
  });

  it("sends again after a choice failed to save", async () => {
    window.localStorage.setItem(SESSION_KEY, "agt-1");
    const saving = deferredReply<AgentSettingsResponse>();
    http
      .on("PUT", "/api/agent/settings", () => saving.promise)
      .json("GET", "/api/agent/sessions/agt-1", { session: session(), messages: [], events: [] })
      .json("POST", "/api/agent/sessions/agt-1/messages", {
        session: session({ turnRunning: true }),
      });
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    fireEvent.click(await within(pane).findByRole("button", { name: "Auto" }));
    fireEvent.click(screen.getByRole("menuitemradio", { name: /Ask first/ }));
    const composer = within(pane).getByRole("textbox", { name: "Message" });
    typeDraft(composer, "Delete the drafts");
    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(1));

    saving.reject(new Error("offline"));
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(0);
    expect(draftText(composer)).toBe("Delete the drafts");

    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(1));
  });

  it("holds a waiting message for a choice made while it waits", async () => {
    window.localStorage.setItem(SESSION_KEY, "agt-1");
    const saves = [deferredReply<AgentSettingsResponse>(), deferredReply<AgentSettingsResponse>()];
    let put = 0;
    http
      .on("PUT", "/api/agent/settings", () => saves[put++]!.promise)
      .json("GET", "/api/agent/sessions/agt-1", { session: session(), messages: [], events: [] })
      .json("POST", "/api/agent/sessions/agt-1/messages", {
        session: session({ turnRunning: true }),
      });
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    fireEvent.click(await within(pane).findByRole("button", { name: "Auto" }));
    fireEvent.click(screen.getByRole("menuitemradio", { name: /Accept edits/ }));
    const composer = within(pane).getByRole("textbox", { name: "Message" });
    typeDraft(composer, "Delete the drafts");
    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(1));

    fireEvent.click(within(pane).getByRole("button", { name: "Accept edits" }));
    fireEvent.click(screen.getByRole("menuitemradio", { name: /Ask first/ }));
    const edits = settingsWith(readyStatus);
    edits.settings.harnesses.codex = { model: "gpt-standard", permissionMode: "auto-accept-edits" };
    saves[0]!.resolve(edits);
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(0);

    const asked = settingsWith(readyStatus);
    asked.settings.harnesses.codex = { model: "gpt-standard", permissionMode: "approval-required" };
    saves[1]!.resolve(asked);
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(1));
  });

  it("keeps a waiting message when the choice made meanwhile needs sign-in", async () => {
    window.localStorage.setItem(SESSION_KEY, "agt-1");
    const saves = [deferredReply<AgentSettingsResponse>(), deferredReply<AgentSettingsResponse>()];
    let put = 0;
    http
      .on("PUT", "/api/agent/settings", () => saves[put++]!.promise)
      .json("GET", "/api/agent/sessions/agt-1", { session: session(), messages: [], events: [] })
      .json("POST", "/api/agent/sessions/agt-1/messages", {
        session: session({ turnRunning: true }),
      });
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    fireEvent.click(await within(pane).findByRole("button", { name: "Auto" }));
    fireEvent.click(screen.getByRole("menuitemradio", { name: /Accept edits/ }));
    const composer = within(pane).getByRole("textbox", { name: "Message" });
    typeDraft(composer, "Delete the drafts");
    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(1));

    fireEvent.click(within(pane).getByRole("button", { name: "Accept edits" }));
    fireEvent.click(screen.getByRole("menuitemradio", { name: /Ask first/ }));
    const edits = settingsWith(readyStatus);
    edits.settings.harnesses.codex = { model: "gpt-standard", permissionMode: "auto-accept-edits" };
    saves[0]!.resolve(edits);
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(0);

    const signedOut = settingsWith({ ...readyStatus, loggedIn: false });
    signedOut.settings.harnesses.codex = {
      model: "gpt-standard",
      permissionMode: "approval-required",
    };
    saves[1]!.resolve(signedOut);
    expect(await within(pane).findByText(/Codex is signed out/)).toBeVisible();
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(0);
    expect(draftText(composer)).toBe("Delete the drafts");
  });

  it("shows each agent action as one line and asks only for escalations", async () => {
    window.localStorage.setItem(SESSION_KEY, "agt-1");
    http
      .json("GET", "/api/agent/sessions/agt-1", thread)
      .json("POST", "/api/agent/sessions/agt-1/requests/r1", { answered: true });
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    expect(await within(pane).findByText("Which types have no records?")).toBeVisible();
    fireEvent.click(within(pane).getByRole("button", { name: /^Worked for/ }));
    fireEvent.click(within(pane).getByRole("button", { name: "Edited 1 file and read 1 file" }));
    expect(within(pane).getByText("Read the page")).toBeVisible();
    expect(within(pane).getByText("Edited spec.md").closest("[title]")).toHaveAttribute(
      "title",
      "notes/types/spec.md",
    );

    const approval = within(pane).getByRole("region", { name: "Approval requested" });
    expect(within(approval).getByText("Delete 3 notes")).toBeVisible();
    fireEvent.click(within(approval).getByRole("button", { name: "Allow" }));
    await waitFor(() =>
      expect(http.count("POST", "/api/agent/sessions/agt-1/requests/r1")).toBe(1),
    );

    sources
      .latest()
      .emitJSON(
        event(5, "approval-decision", { turnId: "t1", requestId: "r1", status: "allow" }),
        "agent_event",
      );
    expect(await within(pane).findByText("Allowed Delete 3 notes")).toBeVisible();
    expect(within(pane).queryByRole("region", { name: "Approval requested" })).toBeNull();
  });

  it("renders a Markdown table in an answer as a table", async () => {
    window.localStorage.setItem(SESSION_KEY, "agt-1");
    http.json("GET", "/api/agent/sessions/agt-1", {
      session: session(),
      messages: [
        {
          id: 1,
          sessionId: "agt-1",
          role: "assistant",
          content: "| Type | Notes |\n| --- | --- |\n| Spec | 3 |",
          createdAt: "2026-11-14T12:00:00Z",
        },
      ],
      events: [],
    });
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    const table = await within(pane).findByRole("table");
    expect(
      within(table)
        .getAllByRole("columnheader")
        .map((cell) => cell.textContent),
    ).toEqual(["Type", "Notes"]);
    expect(within(table).getByRole("cell", { name: "Spec" })).toBeVisible();
  });

  it("answers the agent's page_text request with the section's text, not the chat's", async () => {
    window.localStorage.setItem(SESSION_KEY, "agt-1");
    http
      .json("GET", "/api/agent/sessions/agt-1", { session: session(), messages: [], events: [] })
      .json("POST", "/api/agent/sessions/agt-1/page-relay/req-1", { ok: true });

    const page = document.createElement("div");
    page.className = "app-shell__main";
    page.textContent = "Ontology Atlas 10 types";
    document.body.append(page);

    try {
      render(<ChatDrawer />);
      await waitFor(() => expect(sources.instances.length).toBeGreaterThan(0));
      sources.latest().emitJSON(
        {
          id: 0,
          sessionId: "agt-1",
          type: "page-request",
          result: { requestId: "req-1" },
          createdAt: "2026-11-14T12:00:00Z",
        },
        "agent_event",
      );

      await waitFor(() =>
        expect(http.count("POST", "/api/agent/sessions/agt-1/page-relay/req-1")).toBe(1),
      );
      const reply = http.requests("POST", "/api/agent/sessions/agt-1/page-relay/req-1")[0];
      expect(JSON.parse(reply?.body ?? "{}")).toEqual({
        title: "Atlas",
        route: "/ontology",
        text: "Ontology Atlas 10 types",
      });
      // The request is not part of the conversation.
      expect(screen.queryByText(/page-request/)).toBeNull();
    } finally {
      page.remove();
    }
  });

  it("updates listed roots in place without creating an incomplete list or adding archived and child sessions", () => {
    const client = new QueryClient();
    const key = queryKeys.agent.sessions();
    const first = session({ id: "first" });
    const second = session({ id: "second" });
    upsertListedSession(client, first);
    expect(client.getQueryData(key)).toBeUndefined();
    client.setQueryData(key, { sessions: [first, second] });
    upsertListedSession(client, session({ id: "child", role: "subagent" }));
    upsertListedSession(client, session({ id: "gone", archived: true }));
    upsertListedSession(client, { ...second, title: "Updated" });
    expect(client.getQueryData(key)).toEqual({
      sessions: [first, { ...second, title: "Updated" }],
    });
  });

  it("adds a directly loaded sidebar chat to the cached list", async () => {
    window.localStorage.setItem(SESSION_KEY, "agt-1");
    const reading = deferredReply<AgentSessionResponse>();
    http.on("GET", "/api/agent/sessions/agt-1", () => reading.promise);
    const { queryClient } = render(<ChatDrawer />);
    queryClient.setQueryData(queryKeys.agent.sessions(), { sessions: [] });
    await act(async () => reading.resolve(thread));
    await waitFor(() =>
      expect(queryClient.getQueryData(queryKeys.agent.sessions())).toEqual({
        sessions: [thread.session],
      }),
    );
    expect(http.count("GET", "/api/agent/sessions")).toBe(0);
  });

  it("lists a new sidebar session immediately in an already cached Agents rail", async () => {
    const older = session({ id: "old", title: "Older chat" });
    const created = session({ title: "Fresh chat" });
    const reading = deferredReply<AgentSessionResponse>();
    http
      .json("POST", "/api/agent/sessions", { session: created })
      .on("GET", "/api/agent/sessions/agt-1", () => reading.promise)
      .json("POST", "/api/agent/sessions/agt-1/messages", { session: created });
    const { queryClient } = render(<ChatDrawer />);
    queryClient.setQueryData(queryKeys.agent.sessions(), { sessions: [older] });
    await screen.findByRole("button", { name: "GPT Standard · Default" });
    const composer = screen.getByRole("textbox", { name: "Message" });
    typeDraft(composer, "Fresh chat");
    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(1));
    expect(queryClient.getQueryData(queryKeys.agent.sessions())).toMatchObject({
      sessions: [{ id: created.id }, older],
    });
    expect(http.count("GET", "/api/agent/sessions")).toBe(0);
    await act(async () => reading.resolve({ session: created, messages: [] }));
  });

  it("starts one session and one turn however fast the first message is sent", async () => {
    http
      .json("POST", "/api/agent/sessions", { session: session() })
      .json("GET", "/api/agent/sessions/agt-1", { session: session(), messages: [], events: [] })
      .json("POST", "/api/agent/sessions/agt-1/messages", {
        session: session({ turnRunning: true }),
      });
    render(<ChatDrawer />);

    const composer = await screen.findByRole("textbox", { name: "Message" });
    await screen.findByRole("button", { name: "GPT Standard · Default" });
    typeDraft(composer, "Explain this graph");
    fireEvent.keyDown(composer, { key: "Enter" });
    fireEvent.keyDown(composer, { key: "Enter" });

    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(1));
    expect(http.count("POST", "/api/agent/sessions")).toBe(1);
  });

  it("reuses the first message's id when the response creating its chat is lost", async () => {
    const creation = deferredReply<AgentSessionResponse>();
    let createCount = 0;

    http
      .on("POST", "/api/agent/sessions", () =>
        createCount++ === 0 ? creation.promise : jsonReply({ session: session() }),
      )
      .json("GET", "/api/agent/sessions/agt-1", { session: session(), messages: [] })
      .json("POST", "/api/agent/sessions/agt-1/messages", { session: session() });
    render(<ChatDrawer />);
    await screen.findByRole("button", { name: "GPT Standard · Default" });
    const composer = screen.getByRole("textbox", { name: "Message" });
    typeDraft(composer, "first question");
    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions")).toBe(1));
    typeDraft(composer, "next question");
    await act(async () => creation.reject(new Error("Connection lost")));
    expect(await screen.findByText("Connection lost")).toBeVisible();

    fireEvent.click(screen.getByRole("button", { name: "Retry send" }));
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(1));
    const [opening, retry] = http.requests("POST", "/api/agent/sessions");
    const [sent] = http.requests("POST", "/api/agent/sessions/agt-1/messages");
    expect(JSON.parse(opening!.body!)).toEqual({
      title: "first question",
      clientSubmissionId: expect.any(String),
    });
    expect(retry?.body).toBe(opening?.body);
    expect(JSON.parse(sent!.body!)).toMatchObject({
      content: "first question",
      clientSubmissionId: JSON.parse(opening!.body!).clientSubmissionId,
    });
    expect(draftText(composer)).toBe("next question");
  });

  it("keeps the same first chat when the pane expands during creation", async () => {
    const creation = deferredReply<AgentSessionResponse>();
    const created = session({ title: "New conversation" });
    const existing = session({ id: "old", title: "Existing conversation" });
    http
      .on("POST", "/api/agent/sessions", () => creation.promise)
      .json("GET", "/api/agent/sessions", { sessions: [existing] })
      .json("GET", "/api/agent/sessions/agt-1", { session: created, messages: [] })
      .json("POST", "/api/agent/sessions/agt-1/messages", { session: created });
    const view = render(<ChatDrawer />);
    await screen.findByRole("button", { name: "GPT Standard · Default" });
    const composer = screen.getByRole("textbox", { name: "Message" });
    typeDraft(composer, "first question");
    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions")).toBe(1));

    fireEvent.click(screen.getByRole("button", { name: "Open in Agent" }));
    view.rerender(<AgentWorkspace />);
    await screen.findByRole("button", { name: /^Existing conversation / });
    expect(draftText(screen.getByRole("textbox", { name: "Message" }))).toBe("");
    await act(async () => creation.resolve({ session: created }));

    expect(await screen.findByRole("heading", { name: created.title })).toBeVisible();
    const row = await screen.findByRole("button", { name: /^New conversation / });
    expect(within(row).getByText("In sidebar")).toBeVisible();
    expect(draftText(screen.getByRole("textbox", { name: "Message" }))).toBe("");
    expect(http.count("POST", "/api/agent/sessions")).toBe(1);
    expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(1);
    expect(http.count("POST", "/api/agent/sessions/old/messages")).toBe(0);
  });

  it.each(["lost reply", "startup failed", "message rejected"])(
    "checks stored submission identity after a send with %s",
    async (failure) => {
      window.localStorage.setItem(SESSION_KEY, "agt-1");
      const reply = deferredReply<{ error: string }>();
      let persisted: AgentMessage[] = [];
      http
        .on("GET", "/api/agent/sessions/agt-1", () =>
          jsonReply({ session: session(), messages: persisted }),
        )
        .on("POST", "/api/agent/sessions/agt-1/messages", () => reply.promise);
      render(<ChatDrawer />);
      await screen.findByRole("button", { name: "GPT Standard · Default" });
      const composer = screen.getByRole("textbox", { name: "Message" });
      typeDraft(composer, "first question");
      fireEvent.keyDown(composer, { key: "Enter" });
      await waitFor(() => expect(draftText(composer)).toBe(""));
      typeDraft(composer, "a newer thought");
      const [sent] = http.requests("POST", "/api/agent/sessions/agt-1/messages");
      const { clientSubmissionId } = JSON.parse(sent!.body!);

      persisted = [
        {
          id: 1,
          role: "user",
          content: "first question",
          sessionId: "agt-1",
          clientSubmissionId: failure === "message rejected" ? "earlier-send" : clientSubmissionId,
          createdAt: "2026-12-02T12:01:00Z",
        },
      ];
      await act(async () => {
        if (failure === "lost reply") reply.reject(new Error("Connection lost"));
        else reply.resolve({ error: failure }, 400);
      });

      await screen.findByRole("button", { name: "Send" });
      expect(draftText(composer)).toBe(
        failure === "message rejected" ? "first question\n\na newer thought" : "a newer thought",
      );
      expect(screen.queryByText("Connection lost")).toBeNull();

      if (failure !== "lost reply") expect(await screen.findByText(failure)).toBeVisible();
      // Once in the transcript; the composer may hold it again as a draft.
      expect(
        within(screen.getByRole("log", { name: "Conversation" })).getAllByText("first question"),
      ).toHaveLength(1);
      expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(1);
    },
  );

  it("retries the same first message when its POST reply and recovery read are lost", async () => {
    const path = "/api/agent/sessions/agt-1";
    const reply = deferredReply<AgentSessionResponse>();
    let persisted: AgentMessage[] = [];
    let recoveryUnavailable = false;
    http
      .json("POST", "/api/agent/sessions", { session: session() })
      .on("GET", path, () => {
        if (recoveryUnavailable) throw new Error("Recovery read lost");

        return jsonReply({ session: session(), messages: persisted });
      })
      .on("POST", `${path}/messages`, ({ body }) => {
        const { content, clientSubmissionId } = JSON.parse(body!);

        if (persisted.some((message) => message.clientSubmissionId === clientSubmissionId)) {
          recoveryUnavailable = false;

          return jsonReply({ session: session({ turnRunning: false }) }, 202);
        }

        persisted = [
          ...persisted,
          {
            id: persisted.length + 1,
            role: "user",
            sessionId: "agt-1",
            content,
            clientSubmissionId,
            createdAt: "2026-12-02T12:01:00Z",
          },
        ];

        return persisted.length === 1
          ? reply.promise
          : jsonReply({ session: session({ turnRunning: false }) }, 202);
      });
    render(<ChatDrawer />);
    await screen.findByRole("button", { name: "GPT Standard · Default" });
    const composer = screen.getByRole("textbox", { name: "Message" });
    typeDraft(composer, "first question");
    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(persisted).toHaveLength(1));
    typeDraft(composer, "next question");
    recoveryUnavailable = true;
    const reads = http.count("GET", path);
    await act(async () => reply.reject(new Error("POST response lost")));
    expect(await screen.findByText("POST response lost")).toBeVisible();
    expect(http.count("GET", path)).toBeGreaterThan(reads);
    expect(draftText(composer)).toBe("next question");

    fireEvent.click(screen.getByRole("button", { name: "Don't attach what I'm looking at" }));
    fireEvent.click(screen.getByRole("button", { name: "Retry send" }));
    await screen.findByRole("button", { name: "Send" });
    const [initial, retried] = http.requests("POST", `${path}/messages`);
    expect(retried?.body).toBe(initial?.body);
    expect(http.count("POST", "/api/agent/sessions")).toBe(1);
    expect(persisted).toHaveLength(1);
    expect(draftText(composer)).toBe("next question");

    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(persisted).toHaveLength(2));
    expect(persisted[1]?.content).toBe("next question");
    expect(persisted[1]?.clientSubmissionId).not.toBe(persisted[0]?.clientSubmissionId);
  });

  it("sends newer typing after a first send that was still pending across a remount", async () => {
    const creation = deferredReply<{ session: ReturnType<typeof session> }>();
    http
      .on("POST", "/api/agent/sessions", () => creation.promise)
      .json("GET", "/api/agent/sessions/agt-1", { session: session(), messages: [], events: [] })
      .json("POST", "/api/agent/sessions/agt-1/messages", {
        session: session({ turnRunning: true }),
      });
    const first = render(<ChatDrawer />);
    await screen.findByRole("button", { name: "GPT Standard · Default" });
    const composer = screen.getByRole("textbox", { name: "Message" });
    typeDraft(composer, "first question");
    fireEvent.keyDown(composer, { key: "Enter" });
    first.unmount();

    render(<ChatDrawer />);
    await screen.findByRole("button", { name: "GPT Standard · Default" });
    const again = screen.getByRole("textbox", { name: "Message" });
    typeDraft(again, "a newer thought");
    fireEvent.keyDown(again, { key: "Enter" });
    await act(async () => creation.resolve({ session: session() }));

    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/agt-1/messages")).toBe(2));
    expect(http.count("POST", "/api/agent/sessions")).toBe(1);

    const sent = http.requests("POST", "/api/agent/sessions/agt-1/messages");
    expect(sent.map(({ body }) => JSON.parse(body ?? "").content)).toEqual([
      "first question",
      "a newer thought",
    ]);
  });

  it("restores a rejected message when retry confirms it was never saved", async () => {
    window.localStorage.setItem(SESSION_KEY, "agt-1");
    const path = "/api/agent/sessions/agt-1";
    let recoveryUnavailable = false;

    http
      .on("GET", path, () => {
        if (recoveryUnavailable) throw new Error("Recovery unavailable");

        return jsonReply({ session: session(), messages: [], events: [] });
      })
      .on("POST", path + "/messages", () => {
        recoveryUnavailable = http.count("POST", path + "/messages") === 1;

        return jsonReply({ error: "http: request body too large" }, 400);
      });
    render(<ChatDrawer />);
    await screen.findByRole("button", { name: "GPT Standard · Default" });
    const input = screen.getByRole("textbox", { name: "Message" });

    typeDraft(input, "Original");
    fireEvent.keyDown(input, { key: "Enter" });
    const retry = await screen.findByRole("button", { name: "Retry send" });

    typeDraft(input, "Newer draft");
    fireEvent.click(retry);
    await waitFor(() => expect(draftText(input)).toBe("Original\n\nNewer draft"));
    expect(screen.queryByRole("button", { name: "Retry send" })).toBeNull();
    const [first, second] = http.requests("POST", path + "/messages");

    expect(second?.body).toBe(first?.body);
  });

  it("keeps a newer draft sendable after the unresolved send's chat was deleted", async () => {
    window.localStorage.setItem(SESSION_KEY, "agt-1");
    const path = "/api/agent/sessions/agt-1";
    const reply = deferredReply<AgentSessionResponse>();
    let archived = false;
    let unavailable = false;
    http
      .on("GET", path, () => {
        if (unavailable) throw new Error("Recovery unavailable");

        return jsonReply({ session: session({ archived }), messages: [], events: [] });
      })
      .on("POST", path + "/messages", () =>
        archived ? jsonReply({ error: "Chat was deleted" }, 409) : reply.promise,
      )
      .json("POST", "/api/agent/sessions", { session: session({ id: "agt-next" }) })
      .json("GET", "/api/agent/sessions/agt-next", {
        session: session({ id: "agt-next" }),
        messages: [],
        events: [],
      })
      .json("POST", "/api/agent/sessions/agt-next/messages", {
        session: session({ id: "agt-next" }),
      });
    render(<ChatDrawer />);
    await screen.findByRole("button", { name: "GPT Standard · Default" });
    const input = screen.getByRole("textbox", { name: "Message" });
    typeDraft(input, "Original");
    fireEvent.keyDown(input, { key: "Enter" });
    await waitFor(() => expect(http.count("POST", path + "/messages")).toBe(1));
    typeDraft(input, "Follow-up");
    unavailable = true;
    await act(async () => reply.reject(new Error("Send unavailable")));
    const retry = await screen.findByRole("button", { name: "Retry send" });
    archived = true;
    unavailable = false;
    fireEvent.click(retry);
    await waitFor(() => expect(window.localStorage.getItem(SESSION_KEY)).not.toBe("agt-1"));
    expect(draftText(input)).toBe("Follow-up");
    fireEvent.click(await screen.findByRole("button", { name: "Send" }));
    await waitFor(() =>
      expect(http.count("POST", "/api/agent/sessions/agt-next/messages")).toBe(1),
    );
    expect(http.count("POST", path + "/messages")).toBe(2);
  });

  it("starts over when the Agent page deleted the pane's session", async () => {
    window.localStorage.setItem(SESSION_KEY, "agt-1");
    http.json("GET", "/api/agent/sessions/agt-1", {
      session: session({ archived: true }),
      messages: [],
      events: [],
    });
    render(<ChatDrawer />);

    await waitFor(() => expect(window.localStorage.getItem(SESSION_KEY)).toBeNull());
    expect(await screen.findByText("Ask about what you're looking at.")).toBeVisible();
  });

  it("keeps both unsent messages and their citations when a deleted chat's draft meets a new one", async () => {
    window.localStorage.setItem(SESSION_KEY, "agt-old");
    const messages = ["First question", "Second question"];
    const sessions = ["agt-a", "agt-b"];
    let created = 0;
    http.json("GET", "/api/agent/sessions/agt-old", {
      session: session({ id: "agt-old", archived: true }),
      messages: [],
      events: [],
    });
    http.on("POST", "/api/agent/sessions", () =>
      jsonReply({ session: session({ id: sessions[created++] }) }),
    );

    for (const [i, text] of messages.entries()) {
      const key = chatDraftKey(i === 0 ? "agt-old" : "");
      setChatDraftText(key, text);
      addChatCitations(key, [
        { kind: "quote", label: text, text, source: { kind: "view", title: text } },
      ]);
      const response = { session: session({ id: sessions[i] }), messages: [], events: [] };
      http.json("GET", "/api/agent/sessions/" + sessions[i], response);
      http.json("POST", "/api/agent/sessions/" + sessions[i] + "/messages", response);
    }

    render(<ChatDrawer />);
    const input = await screen.findByRole("textbox", { name: "Message" });
    await waitFor(() => expect(draftText(input)).toBe("Second question"));
    fireEvent.click(await screen.findByRole("button", { name: "Open draft “First question”" }));

    for (const [i, text] of messages.entries()) {
      expect(draftText(screen.getByRole("textbox", { name: "Message" }))).toBe(text);
      expect(screen.getByRole("button", { name: "Citation 1: " + text })).toBeVisible();
      fireEvent.click(await screen.findByRole("button", { name: "Send" }));
      const path = "/api/agent/sessions/" + sessions[i] + "/messages";
      await waitFor(() => expect(http.count("POST", path)).toBe(1));
      expect(JSON.parse(http.requests("POST", path)[0]?.body ?? "{}")).toMatchObject({
        content: text,
        citations: [{ number: 1, text }],
      });

      if (i === 0) fireEvent.click(await screen.findByRole("button", { name: "New chat" }));
    }
  });

  it("keeps the conversation and draft when a session read fails for another reason", async () => {
    window.localStorage.setItem(SESSION_KEY, "agt-1");
    http.json("GET", "/api/agent/sessions/agt-1", { error: "unavailable" }, 503);
    render(<ChatDrawer />);

    const composer = await screen.findByRole("textbox", { name: "Message" });
    typeDraft(composer, "half a thought");
    await waitFor(() => expect(http.count("GET", "/api/agent/sessions/agt-1")).toBeGreaterThan(0));
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(window.localStorage.getItem(SESSION_KEY)).toBe("agt-1");
    expect(draftText(composer)).toBe("half a thought");
  });

  it("explains a missing agent above the composer, keeping the draft and holding Send", async () => {
    http.json("GET", "/api/agent/settings", {
      ...settingsWith({
        ...readyStatus,
        installed: false,
        lastError: "harness not installed: exec: codex",
      }),
    });
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });

    expect(await within(pane).findByText(/Codex isn't installed/)).toBeVisible();
    expect(within(pane).getByRole("link", { name: "How to install" })).toHaveAttribute(
      "href",
      "https://github.com/openai/codex",
    );
    const composer = within(pane).getByRole("textbox", { name: "Message" });
    typeDraft(composer, "keep me");
    expect(draftText(composer)).toBe("keep me");
    expect(within(pane).getByRole("button", { name: "Send" })).toBeDisabled();
    expect(within(pane).queryByText(/harness not installed/)).toBeNull();
    expect(within(pane).queryByRole("button", { name: /What changed|look at first/ })).toBeNull();
  });

  it("shows the sign-in notice as soon as a chosen agent is signed out, and checks again", async () => {
    const signedOut = settingsWith({ ...readyStatus, loggedIn: false, loginHint: "codex login" });
    http.on("GET", "/api/agent/settings", (request) =>
      jsonReply(request.query.has("refresh") ? settingsWith(readyStatus) : signedOut),
    );
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    const notice = await within(pane).findByText(/Codex is signed out/);
    expect(notice).toHaveTextContent("Codex is signed out. Run codex login in Terminal.");
    expect(within(pane).getByRole("button", { name: "Copy codex login" })).toBeVisible();
    typeDraft(within(pane).getByRole("textbox", { name: "Message" }), "hello");
    expect(within(pane).getByRole("button", { name: "Send" })).toBeDisabled();

    fireEvent.click(within(pane).getByRole("button", { name: "Check again" }));
    await waitFor(() => expect(within(pane).queryByText(/signed out/)).toBeNull());
    expect(within(pane).getByRole("button", { name: "Send" })).toBeEnabled();
  });

  it("just works with the one ready harness when none is chosen", async () => {
    const one = settingsWith(readyStatus);
    one.settings.harness = undefined;
    one.resolved = { harness: "codex", reason: "first available" };
    one.harnesses = [
      { kind: "codex", status: readyStatus },
      { kind: "claude", status: { installed: false, loggedIn: false, capabilities } },
    ];
    http.json("GET", "/api/agent/settings", one);
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    expect(await within(pane).findByText("Ask about what you're looking at.")).toBeVisible();
    expect(within(pane).queryByRole("status")).toBeNull();
  });

  it("names the harness default when the saved model is no longer offered", async () => {
    const stale = settingsWith(readyStatus);
    stale.settings.harnesses.codex.model = "fake";
    stale.resolved = { harness: "codex", reason: "configured", model: "" };
    http.json("GET", "/api/agent/settings", stale);
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    expect(
      await within(pane).findByRole("button", { name: "GPT Standard · Medium" }),
    ).toBeVisible();
    expect(within(pane).queryByText(/fake/)).toBeNull();
  });
});

describe("a view context", () => {
  it("fits the server's bounds, dropping identifiers too long to keep whole", async () => {
    const { boundedContext } = await import("./chat/viewContext");

    const bounded = boundedContext({
      kind: "note",
      title: "é".repeat(300),
      path: `notes/${"é".repeat(600)}.md`,
      route: `/notes?note=${"a".repeat(3000)}`,
      detail: "d".repeat(2500),
    });

    expect(Array.from(bounded.title)).toHaveLength(200);
    expect(bounded.route).toHaveLength(2048);
    expect(bounded).not.toHaveProperty("path");
    expect(bounded.detail).toHaveLength(2000);
  });
});

describe("streamed assistant text", () => {
  it("makes each message item its own paragraph", async () => {
    const { joinDeltas } = await import("./agent/transcriptRows");

    const delta = (id: number, itemId: string, content: string): AgentEvent => ({
      ...event(id, "assistant-text-delta", { turnId: "t1", itemId }),
      content,
    });

    expect(
      joinDeltas([
        delta(1, "note", "Checking."),
        event(2, "tool-call", { itemId: "tool" }),
        delta(3, "answer", "po"),
        delta(4, "answer", "ng"),
      ]),
    ).toBe("Checking.\n\npong");
  });
});

describe("a command line", () => {
  it("drops the login shell a harness wrapped it in", async () => {
    const { displayCommand } = await import("./agent/workSteps");

    expect(displayCommand("/bin/zsh -lc 'cat notes/a.md'")).toBe("cat notes/a.md");
    expect(displayCommand('/bin/bash -lc "rg -n overdue notes"')).toBe("rg -n overdue notes");
    expect(displayCommand("git status")).toBe("git status");
  });
});

describe("the page text the agent reads", () => {
  it("leaves out the chat and hidden tabs, panels, and frames", async () => {
    const { visiblePageText } = await import("./agent/pageText");
    const root = document.createElement("div");

    root.innerHTML = `
      <div class="app-shell__main">
        <div style="display: contents">
          <section>Backlink Decision</section>
          <section hidden>Another open tab<iframe></iframe></section>
          <section style="visibility: hidden">A retained view</section>
        </div>
        <aside data-right-pane>Chat about it</aside>
      </div>`;

    expect(visiblePageText(root)).toBe("Backlink Decision");
  });
});

describe("a context chip", () => {
  it("tells apart pages that share a title", async () => {
    const { sameContext } = await import("./chat/viewContext");

    const overview = (path: string) => ({
      kind: "note" as const,
      title: "Overview",
      path,
      route: `/notes?note=${path}`,
    });

    expect(sameContext(overview("a/overview.md"), overview("a/overview.md"))).toBe(true);
    expect(sameContext(overview("a/overview.md"), overview("b/overview.md"))).toBe(false);
  });
});
