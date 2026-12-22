import { fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, onTestFinished } from "vitest";

import { withFakeEventSource } from "../../test/fakeEventSource";
import { jsonReply, withFakeFetch } from "../../test/fakeFetch";
import { renderWithQueryClient as render } from "../../test/renderWithQueryClient";
import { AgentWorkspace } from "../AgentWorkspace";
import { session, setup } from "../AgentWorkspace.test-support";
import { sessionBands } from "./AgentSessions";

const ago = (hours: number) => new Date(Date.now() - hours * 3_600_000).toISOString();

describe("sessionBands", () => {
  it("puts chats that wait first, then the ones at work, then the rest by date", () => {
    const rollup = (active: number, waiting: number) => ({ total: 3, active, waiting });

    const bands = sessionBands([
      session({ id: "old", updatedAt: ago(24 * 200) }),
      session({ id: "now", updatedAt: ago(0) }),
      session({ id: "turn", updatedAt: ago(30), turnRunning: true }),
      session({ id: "asks", updatedAt: ago(40), subagents: rollup(1, 1) }),
      session({ id: "helpers", updatedAt: ago(20), subagents: rollup(2, 0) }),
    ]);

    expect(bands.map(({ title, listed }) => [title, listed.map(({ id }) => id)])).toEqual([
      ["Waiting for an answer", ["asks"]],
      ["Working", ["helpers", "turn"]],
      ["Today", ["now"]],
      [expect.stringMatching(/\d{4}/), ["old"]],
    ]);
  });
});

describe("the list of chats", () => {
  const http = withFakeFetch();
  withFakeEventSource();

  const first = session({ id: "first", title: "Why does the index rebuild twice?" });
  const second = session({ id: "second", title: "Draft the release notes", turnRunning: true });

  beforeEach(() => {
    setup(http);
    http.json("GET", "/api/agent/sessions", { sessions: [first, second] });

    for (const item of [first, second])
      http.json("GET", `/api/agent/sessions/${item.id}`, {
        session: item,
        events: [],
        messages: [
          { id: 1, sessionId: item.id, role: "user", content: item.title, createdAt: ago(2) },
          { id: 2, sessionId: item.id, role: "assistant", content: "Two **watchers** see it." },
          { id: 3, sessionId: item.id, role: "user", content: "Is it safe?", createdAt: ago(1) },
          ...(item === first
            ? [{ id: 4, sessionId: item.id, role: "assistant", content: "Yes, it is." }]
            : []),
        ],
      });

    window.history.replaceState({}, "", "/agent/sessions?open=first");
    onTestFinished(() => window.history.replaceState({}, "", "/"));
  });

  it("shows a chat's last exchange, opens it, and comes back to it", async () => {
    render(<AgentWorkspace />);
    expect(await screen.findByText("1 chat at work.")).toBeVisible();
    expect(await screen.findByText("Is it safe?")).toBeVisible();
    expect(screen.getByText("Yes, it is.")).toBeVisible();
    expect(screen.queryByText("watchers")).toBeNull();

    fireEvent.click(screen.getByRole("link", { name: /^Open chat/ }));
    expect(window.location.pathname + window.location.search).toBe("/agent?session=first");
    await screen.findByRole("textbox", { name: "Message" });
    // The sidebar's own Chats comes first; the header's leads back to this chat in the list.
    fireEvent.click(screen.getAllByRole("button", { name: "Chats" }).at(-1)!);
    expect(window.location.pathname + window.location.search).toBe("/agent/sessions?open=first");
  });

  it("deletes a chat only once it is confirmed", async () => {
    http.json("DELETE", "/api/agent/sessions/first", { deleted: true });
    render(<AgentWorkspace />);
    fireEvent.click(await screen.findByRole("button", { name: "Delete…" }));
    fireEvent.click(screen.getByRole("button", { name: "Keep" }));
    expect(http.count("DELETE", "/api/agent/sessions/first")).toBe(0);

    fireEvent.click(screen.getByRole("button", { name: "Delete…" }));
    fireEvent.click(screen.getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(screen.queryByText(first.title ?? "")).toBeNull());
    expect(http.count("DELETE", "/api/agent/sessions/first")).toBe(1);
  });

  it("finds a chat by its title, and says when none matches", async () => {
    render(<AgentWorkspace />);
    const table = await screen.findByRole("table", { name: "Chats" });
    const find = screen.getByRole("searchbox", { name: "Search view" });

    fireEvent.change(find, { target: { value: "release" } });
    await waitFor(() => {
      expect(table).toHaveTextContent("Draft the release notes");
      expect(table).not.toHaveTextContent("index rebuild");
    });
    fireEvent.change(find, { target: { value: "zebra" } });
    expect(await screen.findByText("No chat matches “zebra”")).toBeVisible();
  });

  it("offers a retry when the chats cannot be read", async () => {
    http.on("GET", "/api/agent/sessions", () => jsonReply({ error: "restarting" }, 500));
    render(<AgentWorkspace />);
    expect(await screen.findByText("Could not load chats")).toBeVisible();
    http.json("GET", "/api/agent/sessions", { sessions: [] });
    fireEvent.click(screen.getAllByRole("button", { name: "Retry" }).at(-1)!);
    expect(await screen.findByText("No chats yet")).toBeVisible();
  });
});
