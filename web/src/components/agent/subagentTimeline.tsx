// Subagent pieces of a transcript (SPEC-0142): the live cards in the turn
// that delegated, the delivery of their results, and one line per approval
// or question once the dock holds it.
import { useSyncExternalStore } from "react";

import type { AgentEvent, AgentMessage, AgentSubagentNode } from "../../api/types";
import { AssistantMarkdown } from "../markdown/AssistantMarkdown";
import { StatusIcon, type StatusTone } from "../StatusMark";
import { HARNESS_LABELS } from "./chatAgent";
import { questionTitle } from "./QuestionCard";
import { isActive, statusWord, summarize, type StatusWord } from "./subagentTree";

// One shared 1s clock for every running card's elapsed time.
let now = Date.now();

let timer: ReturnType<typeof setInterval> | undefined;

const ticks = new Set<() => void>();

function subscribeClock(listener: () => void) {
  ticks.add(listener);
  now = Date.now();

  timer ??= setInterval(() => {
    now = Date.now();

    for (const tick of ticks) tick();
  }, 1000);

  return () => {
    ticks.delete(listener);

    if (ticks.size === 0) {
      clearInterval(timer);
      timer = undefined;
    }
  };
}

const stillClock = () => () => {};

/** The shared clock while `running`; 0 otherwise, so finished cards never re-render. */
export function useNow(running: boolean) {
  return useSyncExternalStore(
    running ? subscribeClock : stillClock,
    () => (running ? now : 0),
    () => 0,
  );
}

export function formatElapsed(ms: number) {
  const seconds = Math.max(0, Math.floor(ms / 1000));

  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);

  if (minutes < 60) return `${minutes}m ${String(seconds % 60).padStart(2, "0")}s`;

  return `${Math.floor(minutes / 60)}h ${String(minutes % 60).padStart(2, "0")}m`;
}

const STATUS_TONES: Record<StatusWord, StatusTone> = {
  Queued: "neutral",
  Running: "progress",
  Waiting: "warning",
  Done: "success",
  Failed: "risk",
  Cancelled: "muted",
};

export function SubagentStatus({ node }: { node: AgentSubagentNode }) {
  const word = statusWord(node.status);

  return (
    <span className="subagent-status" title={word}>
      <StatusIcon tone={STATUS_TONES[word]} />
      <span>{word}</span>
    </span>
  );
}

/** "Claude Code · opus", or the CLI that runs a native subagent. */
export function agentLabel(node: AgentSubagentNode) {
  const agent = node.harness ? HARNESS_LABELS[node.harness] : "";

  return [agent, node.model].filter(Boolean).join(" · ");
}

function elapsedFor(node: AgentSubagentNode, clock: number) {
  const start = new Date(node.createdAt).getTime();
  const end = node.completedAt ? new Date(node.completedAt).getTime() : clock || start;

  return formatElapsed(end - start);
}

function SubagentCard({
  node,
  clock,
  onOpen,
}: {
  node: AgentSubagentNode;
  clock: number;
  onOpen: (node: AgentSubagentNode) => void;
}) {
  const running = isActive(node);
  const tools = node.toolCount ?? 0;

  const facts = [
    agentLabel(node),
    elapsedFor(node, clock),
    tools ? `${tools} ${tools === 1 ? "tool" : "tools"}` : "",
  ].filter(Boolean);

  return (
    <li className={`subagent-card${running ? " is-running" : ""}`} data-status={node.status}>
      <div className="subagent-card__row">
        <SubagentStatus node={node} />
        <button
          type="button"
          className="subagent-card__title"
          title="Open subagent"
          onClick={() => onOpen(node)}
        >
          {node.title || "Untitled subagent"}
        </button>
        <span className="subagent-card__facts">{facts.join(" · ")}</span>
      </div>
      {running && node.activity ? <p className="subagent-card__activity">{node.activity}</p> : null}
      {node.status === "failed" && node.failure ? (
        <p className="subagent-card__activity is-failed">{node.failure}</p>
      ) : null}
    </li>
  );
}

/** A turn's subagents: one card each, grouped when it started several. */
export function SubagentBlock({
  nodes,
  onOpen,
}: {
  nodes: AgentSubagentNode[];
  onOpen: (node: AgentSubagentNode) => void;
}) {
  const clock = useNow(nodes.some(isActive));
  const summary = summarize(nodes);

  return (
    <section className="subagent-block" aria-label={summary}>
      {nodes.length > 1 ? <p className="subagent-block__head">{summary}</p> : null}
      <ul>
        {nodes.map((node) => (
          <SubagentCard key={node.id} node={node} clock={clock} onOpen={onOpen} />
        ))}
      </ul>
    </section>
  );
}

/** The tool call or CLI event that started a subagent; the turn's block takes its place. */
export function isDelegation(event: AgentEvent) {
  const name = event.result?.name || event.toolName || "";

  return (
    event.type === "subagent" || (event.type === "tool-call" && name.endsWith("delegate_task"))
  );
}

/** Where a turn's block goes: at its first delegation, or after everything else. */
export function blockIndex(events: (AgentEvent | undefined)[]) {
  const index = events.findIndex((event) => event && isDelegation(event));

  return index < 0 ? events.length : index;
}

/** Results delivered to the parent: a compact card naming the tasks, the text behind a disclosure. */
export function DeliveryCard({
  message,
  nodes,
  onOpen,
}: {
  message: AgentMessage;
  nodes: AgentSubagentNode[];
  onOpen?: (node: AgentSubagentNode) => void;
}) {
  // ponytail: the delivery's text names each task as "Task <id> (<title>)";
  // match by id, or by title for text without ids, until the message carries them.
  const byID = nodes.filter((node) => message.content.includes(`Task ${node.id} (`));

  const delivered = byID.length
    ? byID
    : nodes.filter((node) => node.title && message.content.includes(node.title));

  return (
    <section className="delivery-card" aria-label="Subagent results delivered">
      <p className="delivery-card__head">Subagent results delivered</p>
      {delivered.length ? (
        <ul>
          {delivered.map((node) => (
            <li key={node.id}>
              <SubagentStatus node={node} />
              {onOpen ? (
                <button type="button" className="subagent-card__title" onClick={() => onOpen(node)}>
                  {node.title}
                </button>
              ) : (
                <span>{node.title}</span>
              )}
            </li>
          ))}
        </ul>
      ) : null}
      <details>
        <summary>What the agent received</summary>
        <AssistantMarkdown>{message.content}</AssistantMarkdown>
      </details>
    </section>
  );
}

export type RequestOutcome =
  | "allow"
  | "deny"
  | "allow-for-session"
  | "cancelled"
  | "answered"
  | "declined";

function requestLine(event: AgentEvent, outcome?: RequestOutcome): [StatusTone, string] | null {
  if (event.type === "approval-requested") {
    const title = event.result?.name || event.toolName || "An action";

    switch (outcome) {
      case undefined:
        return ["warning", `Waiting for approval: ${title}`];
      case "deny":
        return ["neutral", `Denied: ${title}`];
      case "cancelled":
      case "declined":
        return null;
      default:
        return ["success", `Allowed: ${title}`];
    }
  }

  const title = questionTitle(event.result?.questions);

  switch (outcome) {
    case undefined:
      return ["warning", `Waiting for your answer: ${title}`];
    case "declined":
    case "deny":
      return ["neutral", `Declined: ${title}`];
    case "cancelled":
      return ["muted", `Cancelled: ${title}`];
    default:
      return ["success", `Answered: ${title}`];
  }
}

/** An approval or question in the transcript: one line, since the dock answers it. */
export function RequestLine({ event, outcome }: { event: AgentEvent; outcome?: RequestOutcome }) {
  const line = requestLine(event, outcome);

  if (!line) return null;

  return (
    <p className="request-line">
      <StatusIcon tone={line[0]} />
      <span>{line[1]}</span>
    </p>
  );
}
