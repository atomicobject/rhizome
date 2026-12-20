// @vitest-environment node

import { describe, expect, it } from "vitest";

import type { AgentEvent, AgentSubagentNode } from "../../api/types";
import { openRequests, panelSections, recordTreeEvent } from "./subagentTree";

function node(id: string, overrides: Partial<AgentSubagentNode>): AgentSubagentNode {
  return {
    id,
    sessionId: `session-${id}`,
    parentSessionId: "root",
    parentTurnId: "t1",
    depth: 1,
    origin: "delegated",
    title: id,
    status: "completed",
    createdAt: "2026-12-01T12:00:00Z",
    ...overrides,
  };
}

function event(id: number, type: string, result: AgentEvent["result"]): AgentEvent {
  return { id, sessionId: "root", type, result, createdAt: `2026-12-01T12:00:0${id}Z` };
}

describe("panelSections", () => {
  it("keeps the latest delegating turn's finished subagents current, with what they started", () => {
    const nodes = [
      node("old", { parentTurnId: "t1", createdAt: "2026-12-01T11:00:00Z" }),
      node("busy", { parentTurnId: "t1", status: "waiting", createdAt: "2026-12-01T11:00:01Z" }),
      node("fresh", { parentTurnId: "t2", createdAt: "2026-12-01T12:00:00Z" }),
      node("grandchild", {
        parentSessionId: "session-fresh",
        parentTurnId: "c1",
        depth: 2,
        createdAt: "2026-12-01T12:00:05Z",
      }),
    ];

    const sections = panelSections(nodes, "root");

    expect(sections.current.map((item) => item.id)).toEqual(["busy", "fresh", "grandchild"]);
    expect(sections.earlier.map((item) => item.id)).toEqual(["old"]);
  });
});

describe("openRequests", () => {
  it("closes the root's own requests its events settle, and keeps another session's same id", () => {
    const events = [
      event(1, "approval-requested", { turnId: "t1", requestId: "r1", name: "Run" }),
      event(2, "approval-decision", { turnId: "t1", requestId: "r1", status: "allow" }),
      event(3, "user-input-requested", { turnId: "t2", requestId: "r2", phase: "started" }),
      event(4, "turn-completed", { turnId: "t2" }),
      event(5, "user-input-requested", { turnId: "t3", requestId: "r3", phase: "started" }),
    ];

    const child = {
      id: "r1",
      sessionId: "child",
      rootSessionId: "root",
      kind: "approval" as const,
      status: "pending" as const,
      event: event(1, "approval-requested", { requestId: "r1" }),
      createdAt: "2026-12-01T12:00:09Z",
    };

    expect(
      openRequests("root", events, [child], new Set()).map((request) =>
        [request.sessionId, request.id].join(":"),
      ),
    ).toEqual(["root:r3", "child:r1"]);
    expect(openRequests("root", events, [child], new Set(["child:r1"]))).toHaveLength(1);
  });
});

describe("recordTreeEvent", () => {
  it("keeps a newer stream update over an older stored one replayed later", () => {
    const update = (id: number, status: AgentSubagentNode["status"]): AgentEvent => ({
      ...event(id, "subagent-updated", undefined),
      subagent: node("task", { status }),
    });

    const streamed = recordTreeEvent(new Map(), update(12, "completed"));
    const replayed = recordTreeEvent(streamed, update(9, "running"));

    expect(replayed.get("node:task")?.subagent?.status).toBe("completed");
    expect(recordTreeEvent(replayed, update(0, "waiting")).get("node:task")?.id).toBe(0);
  });
});
