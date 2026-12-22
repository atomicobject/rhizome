import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { PropsWithChildren } from "react";
import { describe, expect, it } from "vitest";

import type { AgentMessage, AgentSession } from "../../api/types";
import { withFakeEventSource } from "../../test/fakeEventSource";
import { deferredReply, withFakeFetch } from "../../test/fakeFetch";
import { withOtherPage } from "../../test/otherPage";
import { session } from "../AgentWorkspace.test-support";
import { useAgentThread } from "./useAgentThread";

describe("useAgentThread on a hidden page", () => {
  const http = withFakeFetch();
  const sources = withFakeEventSource();
  const page = withOtherPage();

  async function openChat() {
    const client = new QueryClient();

    const wrapper = ({ children }: PropsWithChildren) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    );

    const { result } = renderHook(
      () => useAgentThread("agt-1", () => ({ title: "Atlas", route: "/ontology" })),
      { wrapper },
    );

    await waitFor(() => expect(result.current.sessionQuery.data).toBeDefined());

    return result;
  }

  /** Shows an idle chat, then hides the page behind another. */
  async function hideIdleChat(overrides: Partial<AgentSession>, messages: AgentMessage[] = []) {
    http
      .json("GET", "/api/agent/sessions/agt-1", {
        session: { ...session({ id: "agt-1" }), turnRunning: false, ...overrides },
        messages,
        events: [],
      })
      .json("POST", "/api/agent/sessions/agt-1/page-relay/req-1", { ok: true });

    await openChat();
    await act(page.hide);
  }

  const emit = (id: number, type: string, result = {}, message?: AgentMessage) =>
    act(() =>
      sources
        .latest()
        .emitJSON(
          { id, sessionId: "agt-1", type, result, message, createdAt: "2026-12-22T12:00:00Z" },
          "agent_event",
        ),
    );

  it("closes the stream of a chat only the person can continue", async () => {
    await hideIdleChat({ subagents: { total: 0, active: 0, waiting: 0 } });
    expect(sources.latest().closed).toBe(true);
  });

  const waiting: AgentMessage = {
    id: 1,
    sessionId: "agt-1",
    role: "user",
    content: "Then the next part",
    createdAt: "2026-12-22T12:00:00Z",
    queued: true,
  };

  it.each([
    ["a chat with subagents", { subagents: { total: 1, active: 0, waiting: 0 } }, []],
    ["a subagent", { role: "subagent" as const }, []],
    ["a chat with a turn waiting or starting", { turnPending: true }, [waiting]],
  ])("answers page_text in a turn the server starts in %s", async (_name, overrides, messages) => {
    await hideIdleChat(overrides, messages);
    expect(sources.latest().closed).toBe(false);

    emit(1, "turn-started");
    emit(0, "page-request", { requestId: "req-1" });
    await waitFor(() =>
      expect(http.count("POST", "/api/agent/sessions/agt-1/page-relay/req-1")).toBe(1),
    );
  });

  it("keeps the stream when it reported a subagent the session read does not count yet", async () => {
    http.json("GET", "/api/agent/sessions/agt-1", {
      session: { ...session({ id: "agt-1" }), turnRunning: true },
      messages: [],
      events: [],
    });

    const result = await openChat();
    http.json("GET", "/api/agent/sessions/agt-1", {
      session: { ...session({ id: "agt-1" }), turnRunning: false },
      messages: [],
      events: [],
    });
    emit(1, "subagent-updated");
    emit(2, "turn-completed");
    await waitFor(() => expect(result.current.turnRunning).toBe(false));
    await act(page.hide);
    expect(sources.latest().closed).toBe(false);
  });

  it("keeps the stream after a turn until a read says no message waits again", async () => {
    http.json("GET", "/api/agent/sessions/agt-1", {
      session: { ...session({ id: "agt-1" }), turnRunning: true },
      messages: [],
      events: [],
    });
    const result = await openChat();
    await act(page.hide);

    const read = deferredReply();
    http.on("GET", "/api/agent/sessions/agt-1", () => read.promise);
    emit(1, "turn-completed");
    await waitFor(() => expect(result.current.turnRunning).toBe(false));
    expect(sources.latest().closed).toBe(false);

    const idle = { ...session({ id: "agt-1" }), turnRunning: false };
    await act(async () => read.resolve({ session: idle, messages: [], events: [] }));
    await waitFor(() => expect(sources.latest().closed).toBe(true));
  });

  it("keeps the stream when a waiting message is taken up, until a read says none runs", async () => {
    await hideIdleChat({ turnPending: true }, [waiting]);
    const read = deferredReply();
    http.on("GET", "/api/agent/sessions/agt-1", () => read.promise);
    emit(1, "message-updated", {}, { ...waiting, queued: false });
    await act(async () => {});
    expect(sources.latest().closed).toBe(false);

    const idle = { ...session({ id: "agt-1" }), turnRunning: false };
    await act(async () => read.resolve({ session: idle, messages: [], events: [] }));
    await waitFor(() => expect(sources.latest().closed).toBe(true));
  });

  it("keeps the stream for a send the turn before it ended ahead of", async () => {
    const chat = (turnRunning: boolean) => ({
      session: { ...session({ id: "agt-1" }), turnRunning },
      messages: [],
      events: [],
    });

    http.json("GET", "/api/agent/sessions/agt-1", chat(true));

    const result = await openChat();
    const reply = deferredReply();
    http.on("POST", "/api/agent/sessions/agt-1/messages", () => reply.promise);
    let sent: Promise<unknown> = Promise.resolve();

    act(() => {
      sent = result.current.send("agt-1", {
        text: "And this",
        clientSubmissionId: "send-1",
        citations: [],
        mentions: [],
      });
    });
    await act(page.hide);

    http.json("GET", "/api/agent/sessions/agt-1", chat(false));
    emit(1, "turn-completed");
    await waitFor(() => expect(result.current.sessionQuery.isFetching).toBe(false));
    expect(sources.latest().closed).toBe(false);

    // The reply's turn runs, which only a new read can tell from the one that ended.
    http.json("GET", "/api/agent/sessions/agt-1", chat(true));
    await act(async () => {
      reply.resolve({ session: chat(true).session });
      await sent;
    });
    await waitFor(() => expect(result.current.turnRunning).toBe(true));
    expect(sources.latest().closed).toBe(false);
  });

  it("keeps the stream of a turn it started when an older session read says none runs", async () => {
    const idle = {
      session: { ...session({ id: "agt-1" }), turnRunning: false },
      messages: [],
      events: [],
    };

    http.json("GET", "/api/agent/sessions/agt-1", idle);
    http.json("POST", "/api/agent/sessions/agt-1/messages", {
      session: { ...idle.session, turnRunning: true },
    });

    const result = await openChat();
    const older = deferredReply();
    http.on("GET", "/api/agent/sessions/agt-1", () => older.promise);
    act(() => void result.current.sessionQuery.refetch());
    await act(async () => {
      await result.current.send("agt-1", {
        text: "Go on",
        clientSubmissionId: "send-1",
        citations: [],
        mentions: [],
      });
    });
    await act(page.hide);
    await act(async () => older.resolve(idle));
    await waitFor(() => expect(result.current.sessionQuery.isFetching).toBe(false));
    expect(sources.latest().closed).toBe(false);

    emit(1, "turn-completed");
    await waitFor(() => expect(result.current.turnRunning).toBe(false));
  });

  it("keeps the stream of a turn whose send lost its answer when an older read says none runs", async () => {
    const chat = (turnRunning: boolean) => ({
      session: { ...session({ id: "agt-1" }), turnRunning },
      messages: [],
      events: [],
    });

    http.json("GET", "/api/agent/sessions/agt-1", chat(false));
    http.on("POST", "/api/agent/sessions/agt-1/messages", () =>
      Promise.reject(new Error("connection lost")),
    );

    const result = await openChat();
    const older = deferredReply();
    http.on("GET", "/api/agent/sessions/agt-1", () => older.promise);
    act(() => void result.current.sessionQuery.refetch());
    await waitFor(() => expect(http.count("GET", "/api/agent/sessions/agt-1")).toBe(2));
    http.json("GET", "/api/agent/sessions/agt-1", chat(true));
    await act(async () => {
      await result.current
        .send("agt-1", { text: "Go on", clientSubmissionId: "s", citations: [], mentions: [] })
        .catch(() => {});
    });
    await act(page.hide);
    await act(async () => older.resolve(chat(false)));
    await waitFor(() => expect(result.current.sessionQuery.isFetching).toBe(false));
    expect(result.current.turnRunning).toBe(true);
    expect(sources.latest().closed).toBe(false);
  });

  it("keeps the stream while Retry waits for the server, and until a read says if it ran", async () => {
    http.json("GET", "/api/agent/sessions/agt-1", {
      session: { ...session({ id: "agt-1" }), turnRunning: false },
      messages: [],
      events: [],
    });

    const result = await openChat();
    const reply = deferredReply();
    const read = deferredReply();
    http.on("POST", "/api/agent/sessions/agt-1/retry", () => reply.promise);
    http.on("GET", "/api/agent/sessions/agt-1", () => read.promise);
    let retried = Promise.resolve();
    act(() => void (retried = result.current.retry()));
    await act(page.hide);
    expect(sources.latest().closed).toBe(false);

    await act(async () => {
      reply.reject(new Error("connection lost"));
      await retried.catch(() => {});
    });
    expect(sources.latest().closed).toBe(false);

    const idle = { ...session({ id: "agt-1" }), turnRunning: false };
    await act(async () => read.resolve({ session: idle, messages: [], events: [] }));
    await waitFor(() => expect(sources.latest().closed).toBe(true));
  });
});
