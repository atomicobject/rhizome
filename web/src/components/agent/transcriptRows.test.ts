// @vitest-environment node

import { describe, expect, it } from "vitest";

import type { AgentEvent, AgentMessage } from "../../api/types";
import { buildTranscript } from "./transcriptRows";

const at = (second: number) => new Date(Date.UTC(2026, 11, 1, 12, 0, second)).toISOString();

function event(
  id: number,
  type: string,
  result: AgentEvent["result"],
  extra: Partial<AgentEvent> = {},
): AgentEvent {
  return { id, sessionId: "root", type, createdAt: at(id), result, ...extra };
}

function message(id: number, role: string, second: number, content: string): AgentMessage {
  return { id, sessionId: "root", role, content, createdAt: at(second) };
}

const command = (id: number, turnId: string, phase: string, itemId = "cmd-1") =>
  event(id, "command-execution", { turnId, itemId, phase, command: "make check" });

const says = (id: number, turnId: string, itemId: string, content: string) =>
  event(id, "assistant-text-delta", { turnId, itemId }, { content });

const kinds = (rows: { kind: string }[]) => rows.map((row) => row.kind);

describe("buildTranscript", () => {
  it("interleaves steps with the text around them, and folds them once the turn ends", () => {
    const messages = [
      message(1, "user", 0, "Check it"),
      message(2, "assistant", 9, "First.\n\nDone."),
    ];

    const events = [
      event(1, "turn-started", { turnId: "t1" }),
      says(2, "t1", "m1", "First."),
      command(3, "t1", "started"),
      command(4, "t1", "completed"),
      says(6, "t1", "m2", "Done."),
      event(9, "turn-completed", { turnId: "t1", status: "completed" }),
    ];

    const [turn] = buildTranscript(messages, events, { running: false });
    const span = turn!.spans[0]!;

    expect(kinds(span.rows)).toEqual(["text", "work", "text"]);
    expect(span.state).toBe("worked");
    expect(span.folded.has(span.rows[0]!)).toBe(true);
    expect(span.folded.has(span.rows[1]!)).toBe(true);
    // The answer stays in sight.
    expect(span.folded.has(span.rows[2]!)).toBe(false);
  });

  it("folds nothing while the turn runs", () => {
    const [turn] = buildTranscript(
      [message(1, "user", 0, "Check it")],
      [event(1, "turn-started", { turnId: "t1" }), command(2, "t1", "started")],
      { running: true },
    );

    expect(turn!.spans[0]).toMatchObject({ state: "working" });
    expect(turn!.spans[0]!.folded.size).toBe(0);
  });

  it("never folds a turn's failure", () => {
    const [turn] = buildTranscript(
      [message(1, "user", 0, "Check it")],
      [
        event(1, "turn-started", { turnId: "t1" }),
        command(2, "t1", "completed"),
        event(3, "error", { turnId: "t1", status: "failed" }, { content: "It stopped." }),
      ],
      { running: false },
    );

    const span = turn!.spans[0]!;
    const failure = span.rows.find((row) => row.kind === "error");

    expect(turn!.failed).toBe(true);
    expect(failure && span.folded.has(failure)).toBe(false);
  });

  it("keeps a turn failed when its error is followed by the CLI's own status", () => {
    const [turn] = buildTranscript(
      [message(1, "user", 0, "Check it")],
      [
        event(1, "turn-started", { turnId: "t1" }),
        event(2, "error", { turnId: "t1", phase: "failed" }, { content: "It stopped." }),
        event(3, "turn-completed", { turnId: "t1", phase: "failed", status: "error_max_turns" }),
      ],
      { running: false },
    );

    expect(turn!.failed).toBe(true);
  });

  it("shows the stored reply when the streamed text does not match it", () => {
    const [turn] = buildTranscript(
      [message(1, "user", 0, "Hi"), message(2, "assistant", 5, "The whole reply.")],
      [
        event(1, "turn-started", { turnId: "t1" }),
        says(2, "t1", "m1", "The whole"),
        event(5, "turn-completed", { turnId: "t1", status: "completed" }),
      ],
      { running: false },
    );

    const texts = turn!.spans[0]!.rows.flatMap((row) => (row.kind === "text" ? [row.text] : []));

    expect(texts).toEqual(["The whole reply."]);
  });

  it("keeps a message sent during a turn inside that turn", () => {
    const turns = buildTranscript(
      [message(1, "user", 0, "Check it"), message(2, "user", 4, "Skip the slow ones")],
      [
        event(1, "turn-started", { turnId: "t1" }),
        command(2, "t1", "completed"),
        command(6, "t1", "completed", "cmd-2"),
      ],
      { running: true },
    );

    expect(turns).toHaveLength(1);
    expect(turns[0]!.spans.map((span) => span.opening?.content)).toEqual([
      "Check it",
      "Skip the slow ones",
    ]);
    expect(turns[0]!.spans[1]!.continued).toBe(true);
  });

  it("starts the next turn with a message that waited for the last one to end", () => {
    const waited = message(2, "user", 3, "Then the docs");

    const events = [
      event(1, "turn-started", { turnId: "t1" }),
      event(4, "message-updated", undefined, { message: { ...waited, queued: true } }),
      command(5, "t1", "completed"),
      event(6, "turn-completed", { turnId: "t1", status: "completed" }),
      // Taken up in the same millisecond the last turn ended.
      event(7, "message-updated", undefined, { message: waited, createdAt: at(6) }),
      event(8, "turn-started", { turnId: "t2" }),
      command(9, "t2", "started", "cmd-2"),
    ];

    const turns = buildTranscript([message(1, "user", 0, "Check it"), waited], events, {
      running: true,
    });

    expect(turns.map((turn) => turn.spans.map((span) => span.opening?.content))).toEqual([
      ["Check it"],
      ["Then the docs"],
    ]);
  });

  it("keeps a retried turn's reply out of the turn that failed", () => {
    const within = (id: number, micros: number) => at(id).replace("Z", `${micros}Z`);

    const turns = buildTranscript(
      [
        message(1, "user", 0, "Check it"),
        { ...message(2, "assistant", 3, "Recovered."), createdAt: within(3, 900) },
      ],
      [
        event(1, "turn-started", { turnId: "t1" }),
        event(2, "error", { turnId: "t1", status: "failed" }, { content: "It stopped." }),
        event(3, "turn-started", { turnId: "t2" }, { createdAt: within(3, 100) }),
        { ...says(4, "t2", "m1", "Recovered."), createdAt: within(3, 200) },
        event(5, "turn-completed", { turnId: "t2", status: "completed" }),
      ],
      { running: false },
    );

    expect(turns.map((turn) => turn.spans.map((span) => kinds(span.rows)))).toEqual([
      [["error"]],
      [["text"]],
    ]);
  });

  it("keeps a background agent's command whole across the root turns it spans", () => {
    const spanning = (id: number, turnId: string, phase: string) =>
      event(id, "command-execution", {
        turnId,
        itemId: "cmd-1",
        parentItemId: "bg",
        phase,
        command: "make",
      });

    const rows = buildTranscript(
      [],
      [spanning(1, "t1", "started"), spanning(2, "t2", "completed")],
      {
        running: false,
      },
    )
      .flatMap((turn) => turn.spans)
      .flatMap((span) => span.rows);

    const steps = rows.flatMap((row) => (row.kind === "work" ? row.steps : []));

    expect(steps).toHaveLength(1);
    expect(steps[0]).toMatchObject({ result: { phase: "completed" } });
  });
});
