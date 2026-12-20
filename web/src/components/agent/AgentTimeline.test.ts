// @vitest-environment node

import { describe, expect, it } from "vitest";

import type { AgentEvent } from "../../api/types";
import { buildGroups } from "./AgentTimeline";

function command(id: number, turnId: string, phase: string): AgentEvent {
  return {
    id,
    sessionId: "root",
    type: "command-execution",
    createdAt: `2026-12-01T12:00:0${id}Z`,
    result: { turnId, itemId: "cmd-1", parentItemId: "bg", phase, command: "make check" },
  };
}

describe("buildGroups", () => {
  it("keeps a background agent's command whole across the root turns it spans", () => {
    const groups = buildGroups([], [command(1, "t1", "started"), command(2, "t2", "completed")]);
    const entries = groups.flatMap((group) => group.entries);

    expect(entries).toHaveLength(1);
    expect(entries[0]).toMatchObject({ kind: "event", event: { result: { phase: "completed" } } });
  });
});
