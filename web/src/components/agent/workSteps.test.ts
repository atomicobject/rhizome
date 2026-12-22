// @vitest-environment node

import { describe, expect, it } from "vitest";

import type { AgentEvent } from "../../api/types";
import { displayCommand, summarizeSteps } from "./workSteps";

let id = 0;

const step = (
  type: string,
  result: AgentEvent["result"],
  extra: Partial<AgentEvent> = {},
): AgentEvent => ({
  id: ++id,
  sessionId: "root",
  type,
  createdAt: "2026-12-01T12:00:00Z",
  result,
  ...extra,
});

describe("displayCommand", () => {
  it("drops the shell the agent wraps a command in", () => {
    expect(displayCommand("/bin/zsh -lc 'go test ./pkg'")).toBe("go test ./pkg");
    expect(displayCommand("go test ./pkg")).toBe("go test ./pkg");
  });
});

describe("summarizeSteps", () => {
  it("names the page tool the same for every agent", () => {
    for (const name of ["mcp__rhizome__page_text", "mcp_rhizome_session_page_text"])
      expect(summarizeSteps([step("tool-call", { name })])).toBe("Read the page");
  });

  it("counts each kind of step", () => {
    expect(
      summarizeSteps([
        step("command-execution", { command: "ls" }),
        step("command-execution", { command: "pwd" }),
        step("file-change", { paths: ["a.go"] }),
      ]),
    ).toMatch(/2 commands/);
  });
});
