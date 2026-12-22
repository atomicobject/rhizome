import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, renderHook, screen, waitFor, within } from "@testing-library/react";
import type { PropsWithChildren } from "react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import type {
  AgentEvent,
  AgentInputRequest,
  AgentMessage,
  AgentSession,
  AgentSubagentNode,
  AgentSubagentTree,
} from "../api/types";
import { queryKeys } from "../api/queryKeys";
import { withFakeEventSource } from "../test/fakeEventSource";
import { deferredReply, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { EMPTY_DRAFT, setQuestionDraft, useAttention } from "./agent/attentionStore";
import { useSubagentTree } from "./agent/useSubagentTree";
import { AgentWorkspace } from "./AgentWorkspace";
import { readyStatus, session, settingsWith } from "./AgentWorkspace.test-support";
import { ChatDrawer } from "./ChatDrawer";
import { setPaneChat } from "./shellPanes";

const root = session({
  id: "root",
  title: "Root chat",
  subagents: { total: 2, active: 1, waiting: 0 },
});

function event(id: number, type: string, extra: Partial<AgentEvent> = {}): AgentEvent {
  return {
    id,
    sessionId: "root",
    type,
    createdAt: `2026-12-01T12:00:${String(id).padStart(2, "0")}Z`,
    ...extra,
  };
}

function node(overrides: Partial<AgentSubagentNode>): AgentSubagentNode {
  return {
    id: "task-1",
    sessionId: "child-1",
    parentSessionId: "root",
    parentTurnId: "t1",
    depth: 1,
    origin: "delegated",
    title: "Research notes",
    harness: "claude",
    model: "opus",
    status: "running",
    activity: "Reading notes/index.md",
    toolCount: 3,
    createdAt: "2026-12-01T12:00:02Z",
    ...overrides,
  };
}

const research = node({});

const links = node({
  id: "task-2",
  sessionId: "child-2",
  title: "Check links",
  status: "completed",
  activity: "",
  completedAt: "2026-12-01T12:00:40Z",
});

const user: AgentMessage = {
  id: 1,
  sessionId: "root",
  role: "user",
  content: "Split this up",
  createdAt: "2026-12-01T12:00:00Z",
};

const rootEvents = [
  event(1, "turn-started", { result: { turnId: "t1" } }),
  event(2, "tool-call", {
    result: { turnId: "t1", itemId: "d1", name: "mcp__rhizome_session__delegate_task" },
  }),
  event(3, "tool-call", {
    result: { turnId: "t1", itemId: "d2", name: "mcp__rhizome_session__delegate_task" },
  }),
  event(4, "turn-completed", { result: { turnId: "t1" } }),
];

function question(id: string, sessionId: string, createdAt: string): AgentInputRequest {
  return {
    id,
    sessionId,
    rootSessionId: "root",
    kind: "question",
    status: "pending",
    title: sessionId === "root" ? "" : "Research notes",
    createdAt,
    event: event(9, "user-input-requested", {
      sessionId,
      createdAt,
      result: {
        requestId: id,
        phase: "started",
        questions: [
          {
            id: "scope",
            header: "Scope",
            question: "Which notes?",
            options: [
              { label: "All notes", description: "Every note in the vault" },
              { label: "Only this note" },
            ],
            allowOther: true,
          },
        ],
      },
    }),
  };
}

function tree(overrides: Partial<AgentSubagentTree> = {}): AgentSubagentTree {
  return { root, nodes: [research, links], pending: [], cursor: 10, ...overrides };
}

function serveRoot(http: ReturnType<typeof withFakeFetch>, snapshot = tree(), events = rootEvents) {
  http
    .json("GET", "/api/agent/settings", settingsWith(readyStatus))
    .json("GET", "/api/agent/sessions", { sessions: [root] })
    .json("GET", "/api/agent/sessions/root", { session: root, messages: [user], events })
    .json("GET", "/api/agent/sessions/root/tree", snapshot);
}

function serveChild(http: ReturnType<typeof withFakeFetch>, status: "running" | "idle") {
  http.json("GET", "/api/agent/sessions/child-1", {
    session: session({
      id: "child-1",
      title: "Research notes",
      harness: "claude",
      role: "subagent",
      parentSessionId: "root",
      rootSessionId: "root",
      depth: 1,
      turnRunning: status === "running",
    }),
    messages: [
      {
        id: 1,
        sessionId: "child-1",
        role: "delegation",
        content: "Summarize the research notes.",
        createdAt: "2026-12-01T12:00:02Z",
      },
    ],
    events: [
      event(1, "turn-started", { sessionId: "child-1", result: { turnId: "c1" } }),
      event(2, "assistant-text-delta", {
        sessionId: "child-1",
        content: "Child result: Research notes",
        result: { turnId: "c1", itemId: "m1" },
      }),
    ],
  });
}

describe("Subagents on the Agent page", () => {
  const http = withFakeFetch();
  const sources = withFakeEventSource();

  beforeEach(() => window.history.replaceState({}, "", "/agent?session=root"));
  afterEach(() => window.history.replaceState({}, "", "/"));

  it("applies the root stream's updates after the tree's cursor, in the turn that delegated", async () => {
    serveRoot(http);
    render(<AgentWorkspace />);

    const block = await screen.findByRole("region", { name: "2 subagents · 1 running, 1 done" });
    // The block takes the delegations' place; the tool calls do not show.
    expect(block.closest("[data-turn-id]")).toHaveAttribute("data-turn-id", "t1");
    expect(screen.queryByText(/delegate_task/)).toBeNull();
    expect(within(block).getByText("Reading notes/index.md")).toBeVisible();
    expect(within(block).getByText(/Claude Code · opus · \d+s · 3 tools/)).toBeVisible();

    // The snapshot already holds update 9; update 11 is new.
    act(() => {
      sources
        .latest()
        .emitJSON(
          event(9, "subagent-updated", { subagent: { ...research, status: "failed" } }),
          "agent_event",
        );
    });
    expect(within(block).queryByText("Failed")).toBeNull();
    act(() => {
      sources.latest().emitJSON(
        event(11, "subagent-updated", {
          subagent: { ...research, status: "completed", completedAt: "2026-12-01T12:01:02Z" },
        }),
        "agent_event",
      );
    });
    expect(await screen.findByRole("region", { name: "2 subagents · 2 done" })).toBeVisible();
    // Tree updates are not transcript events.
    expect(screen.queryByText("subagent-updated")).toBeNull();
    expect(sources.instances.filter((source) => !source.closed)).toHaveLength(1);
  });

  it("lists the root's own and every subagent's requests oldest first, and Inspect keeps a draft", async () => {
    const approval = event(5, "approval-requested", {
      createdAt: "2026-12-01T12:00:05Z",
      result: { turnId: "t2", requestId: "a1", name: "Run command", command: "make check" },
    });

    serveRoot(http, tree({ pending: [question("q1", "child-1", "2026-12-01T12:00:07Z")] }), [
      ...rootEvents,
      approval,
    ]);
    serveChild(http, "running");
    render(<AgentWorkspace />);

    // The root's approval came first.
    const dock = await screen.findByRole("region", { name: "Needs your attention" });
    expect(within(dock).getByRole("region", { name: "Approval requested" })).toBeVisible();
    expect(within(dock).getByText("1 of 2")).toBeVisible();
    fireEvent.click(within(dock).getByRole("button", { name: "Next request" }));

    expect(within(dock).getByText("Subagent · Research notes")).toBeVisible();
    const card = within(dock).getByRole("region", { name: "Question" });
    fireEvent.keyDown(within(card).getByRole("radio", { name: "All notes" }), { key: "2" });
    expect(within(card).getByRole("radio", { name: "Only this note" })).toBeChecked();

    fireEvent.click(within(dock).getByRole("button", { name: "Inspect" }));
    expect(window.location.search).toBe("?session=root&subagent=task-1");
    expect(await screen.findByRole("navigation", { name: "Breadcrumb" })).toHaveTextContent(
      "← Root chat›Research notes",
    );
    // The same dock, on the same request, with the answer still picked.
    const kept = screen.getByRole("region", { name: "Needs your attention" });
    expect(within(kept).getByText("2 of 2")).toBeVisible();
    expect(within(kept).getByRole("radio", { name: "Only this note" })).toBeChecked();
    expect(within(kept).queryByRole("button", { name: "Inspect" })).toBeNull();
  });

  it("says when a subagent link cannot load its tree and retries it", async () => {
    serveRoot(http);
    http.json("GET", "/api/agent/sessions/root/tree", { error: "not found" }, 404);
    window.history.replaceState({}, "", "/agent?session=root&subagent=task-1");
    render(<AgentWorkspace />);

    const alert = await screen.findByRole("alert");

    expect(alert).toHaveTextContent("Couldn't open this subagent");
    serveRoot(http);
    serveChild(http, "idle");
    fireEvent.click(within(alert).getByRole("button", { name: "Retry" }));
    expect(await screen.findByText("Child result: Research notes")).toBeVisible();
  });

  it("says when a subagent's history fails to load and retries it", async () => {
    serveRoot(http);
    http.json("GET", "/api/agent/sessions/child-1", { error: "database is locked" }, 500);
    render(<AgentWorkspace />);

    fireEvent.click(await screen.findByRole("button", { name: "Research notes" }));

    const alert = await screen.findByRole("alert");

    expect(alert).toHaveTextContent("Couldn't load this subagent's history");
    serveChild(http, "idle");
    fireEvent.click(within(alert).getByRole("button", { name: "Retry" }));
    expect(await screen.findByText("Child result: Research notes")).toBeVisible();
    expect(screen.queryByText(/Couldn't load this subagent's history/)).toBeNull();
  });

  it("opens a subagent at its URL, shows its brief and transcript, and Back returns to the root", async () => {
    serveRoot(http);
    serveChild(http, "running");
    http.json("POST", "/api/agent/sessions/root/subagents/task-1/cancel", { cancelled: true });
    render(<AgentWorkspace />);

    fireEvent.click(await screen.findByRole("button", { name: "Research notes" }));
    expect(window.location.search).toBe("?session=root&subagent=task-1");
    expect(await screen.findByText("Child result: Research notes")).toBeVisible();
    expect(screen.getByText("Delegated task").closest("details")).toHaveTextContent(
      "Summarize the research notes.",
    );
    expect(screen.queryByText("Split this up")).toBeNull();
    // The root's stream and the open subagent's.
    expect(
      sources.instances
        .filter((source) => !source.closed)
        .map((source) => new URL(source.url, "http://rhizome.test").pathname),
    ).toEqual(["/api/agent/sessions/root/events", "/api/agent/sessions/child-1/events"]);

    // A running subagent takes no message until it is stopped.
    const reply = screen.getByRole("textbox", { name: "Message to subagent" });
    fireEvent.change(reply, { target: { value: "Also check tags" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/Stop it first/);
    expect(http.count("POST", "/api/agent/sessions/child-1/messages")).toBe(0);
    fireEvent.click(screen.getByRole("button", { name: "Stop subagent" }));
    await waitFor(() =>
      expect(http.count("POST", "/api/agent/sessions/root/subagents/task-1/cancel")).toBe(1),
    );

    act(() => window.history.back());
    expect(await screen.findByText("Split this up")).toBeVisible();
    expect(window.location.search).toBe("?session=root");
    expect(screen.queryByRole("navigation", { name: "Breadcrumb" })).toBeNull();
  });

  it("retries a subagent reply with its original id and leaves newer typing in the composer", async () => {
    serveRoot(http, tree({ nodes: [{ ...research, status: "completed" }, links] }));
    serveChild(http, "idle");
    const path = "/api/agent/sessions/child-1";
    const response = deferredReply<never>();
    const child = session({ id: "child-1", title: "Research notes", turnRunning: false });
    let saved: string | null = null;
    http.on("POST", `${path}/messages`, ({ body }) => {
      if (saved === null) {
        saved = body;

        return response.promise;
      }

      return jsonReply({ session: child }, 202);
    });
    render(<AgentWorkspace />);
    fireEvent.click(await screen.findByRole("button", { name: "Research notes" }));
    await screen.findByText("Child result: Research notes");

    const composer = screen.getByRole("textbox", { name: "Message to subagent" });
    fireEvent.change(composer, { target: { value: "Check tags" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(saved).not.toBeNull());
    fireEvent.change(composer, { target: { value: "Then read the index" } });
    http.on("GET", path, () => {
      throw new Error("Recovery lost");
    });
    await act(async () => response.reject(new Error("Reply lost")));

    expect(await screen.findByRole("alert")).toHaveTextContent("Reply lost");
    expect(composer).toHaveValue("Then read the index");
    fireEvent.click(screen.getByRole("button", { name: "Retry send" }));
    await screen.findByRole("button", { name: "Send" });
    expect(JSON.parse(saved!)).toEqual({
      content: "Check tags",
      clientSubmissionId: expect.any(String),
    });
    expect(http.requests("POST", `${path}/messages`)[1]?.body).toBe(saved);
    expect(composer).toHaveValue("Then read the index");
  });

  it("shows a CLI's own subagent read-only from its owner's events, outside the root's reply", async () => {
    const native = node({
      id: "native:root:item-9",
      sessionId: "root",
      origin: "native",
      title: "Explore code",
      status: "completed",
      completedAt: "2026-12-01T12:00:30Z",
    });

    const events = [
      event(1, "turn-started", { result: { turnId: "t1" } }),
      event(2, "subagent", { result: { turnId: "t1", itemId: "item-9", phase: "started" } }),
      event(3, "tool-call", {
        result: { turnId: "t1", itemId: "n1", parentItemId: "item-9", name: "Grep" },
      }),
      event(4, "assistant-text-delta", {
        content: "Native done",
        result: { turnId: "t1", itemId: "n2", parentItemId: "item-9" },
      }),
      event(5, "assistant-text-delta", { content: "Root reply", result: { turnId: "t1" } }),
    ];

    serveRoot(http, tree({ nodes: [native] }), events);
    render(<AgentWorkspace />);

    expect(await screen.findByText("Root reply")).toBeVisible();
    expect(screen.queryByText("Native done")).toBeNull();
    fireEvent.click(await screen.findByRole("button", { name: "Explore code" }));

    expect(await screen.findByRole("note")).toHaveTextContent("Managed by Claude Code · Read-only");
    expect(screen.getByText("Native done")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: /^Worked for/ }));
    expect(screen.getByText(/^Used Grep/)).toBeVisible();
    expect(screen.queryByText("Root reply")).toBeNull();
    expect(screen.queryByRole("textbox", { name: "Message to subagent" })).toBeNull();
    expect(sources.instances.filter((source) => !source.closed)).toHaveLength(1);
  });

  it("leaves the root's turn and requests alone when a CLI's own subagent's turn ends", async () => {
    const running = { ...root, turnRunning: true };

    const events = [
      ...rootEvents,
      event(5, "turn-started", { result: { turnId: "t2" } }),
      event(6, "approval-requested", {
        result: { turnId: "t2", requestId: "a1", name: "Run command" },
      }),
    ];

    serveRoot(http, tree(), events);
    http
      .json("GET", "/api/agent/sessions", { sessions: [running] })
      .json("GET", "/api/agent/sessions/root", { session: running, messages: [user], events });
    render(<AgentWorkspace />);

    expect(await screen.findByRole("button", { name: "Stop" })).toBeVisible();
    // Codex ends a collab child's turn under the root's turn id.
    act(() => {
      sources
        .latest()
        .emitJSON(
          event(12, "turn-completed", { result: { turnId: "t2", parentItemId: "item-9" } }),
          "agent_event",
        );
    });
    expect(screen.getByRole("button", { name: "Stop" })).toBeVisible();
    expect(screen.getByRole("region", { name: "Approval requested" })).toBeVisible();
  });

  it("names a root's CLI subagent on its request in the dock, with Inspect", async () => {
    const native = node({
      id: "native:root:item-9",
      sessionId: "root",
      origin: "native",
      title: "Explore code",
    });

    serveRoot(http, tree({ nodes: [native] }), [
      ...rootEvents,
      event(5, "turn-started", { result: { turnId: "t2" } }),
      event(6, "approval-requested", {
        result: { turnId: "t2", requestId: "a1", parentItemId: "item-9", name: "Run command" },
      }),
    ]);
    render(<AgentWorkspace />);

    const dock = await screen.findByRole("region", { name: "Needs your attention" });
    expect(within(dock).getByText("Subagent · Explore code")).toBeVisible();
    fireEvent.click(within(dock).getByRole("button", { name: "Inspect" }));
    expect(new URLSearchParams(window.location.search).get("subagent")).toBe("native:root:item-9");
  });

  it("shows delivered results as one card naming the tasks", async () => {
    const delivery: AgentMessage = {
      id: 2,
      sessionId: "root",
      role: "delivery",
      content:
        "[Rhizome subagent results]\n\nTask task-1 (Research notes) [completed]\nChild result\n\nTask task-2 (Check links) [completed]\nChild result\n\n[/Rhizome subagent results]",
      createdAt: "2026-12-01T12:00:50Z",
    };

    serveRoot(http);
    http.json("GET", "/api/agent/sessions/root", {
      session: root,
      messages: [user, delivery],
      events: rootEvents,
    });
    render(<AgentWorkspace />);

    const card = await screen.findByRole("region", { name: "Subagent results delivered" });
    expect(
      within(card)
        .getAllByRole("button")
        .map((button) => button.textContent),
    ).toEqual(["Research notes", "Check links"]);
  });
});

describe("Subagents in the right pane", () => {
  const http = withFakeFetch();
  const sources = withFakeEventSource();

  beforeEach(() => {
    window.history.replaceState({}, "", "/ontology");
    window.localStorage.setItem("rhizome:chat:session:v1", "root");
    setPaneChat(true);
  });

  afterEach(() => window.localStorage.clear());

  it("answers a question from the dock with selectable options, and a 409 closes it", async () => {
    serveRoot(http, tree({ pending: [question("q1", "child-1", "2026-12-01T12:00:07Z")] }));
    const answering = deferredReply<{ error: string }>();
    http.on("POST", "/api/agent/sessions/child-1/requests/q1", () => answering.promise);
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    const card = await within(pane).findByRole("region", { name: "Question" });
    expect(within(card).getByText("Scope")).toBeVisible();

    // Option text is a label beside a native radio, never inside a button.
    const option = within(card).getByText("All notes");
    expect(option.tagName).toBe("LABEL");
    expect(option.closest("button")).toBeNull();
    expect(within(card).getByRole("radio", { name: "All notes" })).toHaveAccessibleDescription(
      "Every note in the vault",
    );

    // Typing Other picks it; the shortcut submits.
    fireEvent.change(within(card).getByRole("textbox", { name: "Other answer" }), {
      target: { value: "Only drafts" },
    });
    expect(within(card).getByRole("radio", { name: "Other" })).toBeChecked();
    fireEvent.keyDown(within(card).getByRole("textbox", { name: "Other answer" }), {
      key: "Enter",
      metaKey: true,
    });
    await waitFor(() =>
      expect(http.count("POST", "/api/agent/sessions/child-1/requests/q1")).toBe(1),
    );
    expect(
      JSON.parse(http.requests("POST", "/api/agent/sessions/child-1/requests/q1")[0]?.body ?? ""),
    ).toEqual({ answers: [{ questionId: "scope", answers: ["Only drafts"] }] });

    // Another window answered first.
    await act(async () => answering.resolve({ error: "already answered" }, 409));
    expect(within(pane).queryByRole("region", { name: "Question" })).toBeNull();
    expect(within(pane).queryByRole("alert")).toBeNull();
  });

  it("shows an edit approval's proposed text before it is allowed", async () => {
    const edit = event(6, "approval-requested", {
      result: {
        turnId: "t2",
        requestId: "a1",
        name: "Edit",
        paths: ["notes/index.md"],
        input: { file_path: "notes/index.md", new_string: "Replacement paragraph" },
      },
    });

    serveRoot(http, tree(), [
      ...rootEvents,
      event(5, "turn-started", { result: { turnId: "t2" } }),
      edit,
    ]);
    render(<ChatDrawer />);

    const card = await screen.findByRole("region", { name: "Approval requested" });
    expect(within(card).getByText(/"new_string": "Replacement paragraph"/)).toBeVisible();
  });

  it("drops a draft once its request resolves elsewhere, not while another request shows", async () => {
    const asked = question("q1", "child-1", "2026-12-01T12:00:07Z");

    serveRoot(http, tree({ pending: [asked, question("q2", "child-2", "2026-12-01T12:00:08Z")] }));
    render(<ChatDrawer />);
    const { result: attention } = renderHook(() => useAttention());

    const dock = await screen.findByRole("region", { name: "Needs your attention" });
    fireEvent.click(within(dock).getByRole("radio", { name: "Only this note" }));
    fireEvent.click(within(dock).getByRole("button", { name: "Next request" }));
    expect(within(dock).getByText("2 of 2")).toBeVisible();
    expect(attention.current.drafts.has("child-1:q1")).toBe(true);

    // Answered in another window while q2 shows.
    act(() => {
      sources
        .latest()
        .emitJSON(
          event(12, "descendant-request-resolved", { request: { ...asked, status: "answered" } }),
          "agent_event",
        );
    });
    expect(within(dock).queryByText("2 of 2")).toBeNull();
    expect(attention.current.drafts.has("child-1:q1")).toBe(false);
  });

  it("drops a root's drafts for requests a fresh tree snapshot no longer holds, with no dock", async () => {
    serveRoot(http, tree({ pending: [question("q2", "child-2", "2026-12-01T12:00:08Z")] }));
    setQuestionDraft("root", "child-1:q1", EMPTY_DRAFT);
    setQuestionDraft("root", "child-2:q2", EMPTY_DRAFT);
    setQuestionDraft("other", "other:q1", EMPTY_DRAFT);

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });

    const wrapper = ({ children }: PropsWithChildren) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    );

    renderHook(() => useSubagentTree("root", false), { wrapper });
    const { result: attention } = renderHook(() => useAttention());

    await waitFor(() => expect(attention.current.drafts.has("child-1:q1")).toBe(false));
    expect(attention.current.drafts.has("child-2:q2")).toBe(true);
    expect(attention.current.drafts.has("other:q1")).toBe(true);
  });

  it("keeps a draft for a subagent question that arrived after the snapshot was read", async () => {
    serveRoot(http, tree({ pending: [question("q2", "child-2", "2026-12-01T12:00:08Z")] }));
    setQuestionDraft("root", "child-3:q3", EMPTY_DRAFT);

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });

    const wrapper = ({ children }: PropsWithChildren) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    );

    const { result } = renderHook(() => useSubagentTree("root", true), { wrapper });

    // The stream reports the question before the snapshot's read returns.
    act(() => {
      result.current.applyEvent(
        event(20, "descendant-request", {
          request: question("q3", "child-3", "2026-12-01T12:00:20Z"),
        }),
      );
    });
    await waitFor(() => expect(result.current.pending).toHaveLength(2));

    const { result: attention } = renderHook(() => useAttention());

    expect(attention.current.drafts.has("child-3:q3")).toBe(true);
  });

  it("keeps the session list's counts in step with the live tree", async () => {
    serveRoot(
      http,
      tree({
        nodes: [
          { ...research, status: "running" },
          { ...links, status: "waiting" },
        ],
      }),
    );

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });

    client.setQueryData(queryKeys.agent.sessions(), {
      sessions: [session({ id: "root", subagents: { total: 0, active: 0, waiting: 0 } })],
    });

    const wrapper = ({ children }: PropsWithChildren) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    );

    renderHook(() => useSubagentTree("root", true), { wrapper });

    await waitFor(() =>
      expect(
        client.getQueryData<{ sessions: AgentSession[] }>(queryKeys.agent.sessions())?.sessions[0]
          .subagents,
      ).toEqual({ total: 2, active: 1, waiting: 1 }),
    );
  });

  it("keeps reply text typed while a slow send to a subagent is in flight", async () => {
    serveRoot(http, tree({ nodes: [{ ...research, status: "idle" }, links] }));
    serveChild(http, "idle");
    const sending = deferredReply<{ session: ReturnType<typeof session> }>();
    http.on("POST", "/api/agent/sessions/child-1/messages", () => sending.promise);
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    fireEvent.click(await within(pane).findByRole("button", { name: "2 subagents · 2 done" }));
    fireEvent.click(
      within(within(pane).getByRole("region", { name: "Current & active" })).getByRole("button", {
        name: "Research notes",
      }),
    );

    const reply = await within(pane).findByRole("textbox", { name: "Message to subagent" });

    fireEvent.change(reply, { target: { value: "First" } });
    fireEvent.keyDown(reply, { key: "Enter" });
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/child-1/messages")).toBe(1));

    // Leave and reopen the subagent while the send is still pending.
    fireEvent.click(within(pane).getByRole("button", { name: /Root chat/ }));
    fireEvent.click((await within(pane).findAllByRole("button", { name: "Research notes" }))[0]!);

    const reopened = await within(pane).findByRole("textbox", { name: "Message to subagent" });

    fireEvent.change(reopened, { target: { value: "Next thought" } });
    await act(async () => {
      sending.resolve({ session: session({ id: "child-1", turnRunning: true }) });
      await sending.promise;
    });
    expect(reopened).toHaveValue("Next thought");
  });

  it("keeps the open subagent and its draft, and a finished one takes a new turn", async () => {
    serveRoot(http, tree({ nodes: [{ ...research, status: "idle" }, links] }));
    serveChild(http, "idle");
    http.json("POST", "/api/agent/sessions/child-1/messages", {
      session: session({ id: "child-1", turnRunning: true }),
    });
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    const strip = await within(pane).findByRole("button", { name: "2 subagents · 2 done" });
    expect(strip).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(strip);
    const current = within(pane).getByRole("region", { name: "Current & active" });
    fireEvent.click(within(current).getByRole("button", { name: "Research notes" }));

    const reply = await within(pane).findByRole("textbox", { name: "Message to subagent" });
    expect(within(pane).getByText(/The parent is not rerun/)).toBeVisible();
    fireEvent.change(reply, { target: { value: "Also check tags" } });
    fireEvent.click(within(pane).getByRole("button", { name: /Root chat/ }));
    expect(await within(pane).findByRole("textbox", { name: "Message" })).toBeVisible();

    fireEvent.click(within(pane).getAllByRole("button", { name: "Research notes" })[0]!);
    const again = await within(pane).findByRole("textbox", { name: "Message to subagent" });
    expect(again).toHaveValue("Also check tags");
    fireEvent.keyDown(again, { key: "Enter" });
    await waitFor(() => expect(http.count("POST", "/api/agent/sessions/child-1/messages")).toBe(1));
    expect(
      JSON.parse(http.requests("POST", "/api/agent/sessions/child-1/messages")[0]?.body ?? ""),
    ).toEqual({ content: "Also check tags", clientSubmissionId: expect.any(String) });
    expect(http.count("POST", "/api/agent/sessions/root/messages")).toBe(0);
  });
});
