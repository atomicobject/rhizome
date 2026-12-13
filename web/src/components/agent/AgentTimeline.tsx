import { useMemo } from "react";
import type { AgentEvent, AgentMessage, AgentSubagentNode } from "../../api/types";
import { isString, type JsonValue } from "../../api/parse";
import { humanizeName } from "../../lib/labels";
import { MessageCitations } from "../chat/CitationParts";
import { citeTarget } from "../chat/citation";
import { AssistantMarkdown } from "../markdown/AssistantMarkdown";
import {
  blockIndex,
  DeliveryCard,
  isDelegation,
  RequestLine,
  type RequestOutcome,
  SubagentBlock,
} from "./subagentTimeline";

const timeFormatter = new Intl.DateTimeFormat(undefined, { hour: "numeric", minute: "2-digit" });

const formatTime = (value?: string) => (value ? timeFormatter.format(new Date(value)) : "");

export function preview(value: JsonValue): string {
  if (value === undefined || value === null) return "";

  if (isString(value)) return value;

  try {
    return JSON.stringify(value, null, 2);
  } catch {
    return String(value);
  }
}

function requestOutcome(value: string): RequestOutcome | undefined {
  switch (value) {
    case "allow":
    case "deny":
    case "allow-for-session":
    case "cancelled":
    case "answered":
    case "declined":
      return value;
    default:
      return undefined;
  }
}

function coalesceEvents(events: AgentEvent[]): AgentEvent[] {
  const result: AgentEvent[] = [];
  const items = new Map<string, number>();

  for (const event of [...events].sort((left, right) => left.id - right.id)) {
    const itemID = event.result?.itemId;

    const canUpdate =
      itemID && ["command-execution", "file-change", "tool-call", "reasoning"].includes(event.type);

    // A CLI's background agent can outlive the root turn it started in, so its
    // items group by that agent rather than by turn.
    const scope = event.result?.parentItemId
      ? `native:${event.result.parentItemId}`
      : event.result?.turnId || "";

    const key = canUpdate ? `${scope}:${event.type}:${itemID}` : "";
    const index = key ? items.get(key) : undefined;

    if (index === undefined) {
      if (key) items.set(key, result.length);
      result.push(event);
    } else {
      const previous = result[index];
      result[index] = {
        ...previous,
        ...event,
        result: {
          ...previous?.result,
          ...event.result,
          command: event.result?.command || previous?.result?.command,
          paths: event.result?.paths?.length ? event.result.paths : previous?.result?.paths,
          name: event.result?.name || previous?.result?.name,
          input: event.result?.input ?? previous?.result?.input,
        },
      };
    }
  }

  return result;
}

export type TimelineEntry =
  | { kind: "message"; message: AgentMessage; at: string }
  | { kind: "event"; event: AgentEvent; at: string };

export type TurnGroup = { key: string; turnId?: string; entries: TimelineEntry[] };

const STARTS_TURN = new Set(["user", "delegation", "delivery"]);

export function buildGroups(messages: AgentMessage[], events: AgentEvent[]): TurnGroup[] {
  const entries: TimelineEntry[] = [
    ...messages.map((message): TimelineEntry => ({
      kind: "message",
      message,
      at: message.createdAt,
    })),
    ...coalesceEvents(events).map((event): TimelineEntry => ({
      kind: "event",
      event,
      at: event.createdAt,
    })),
  ].sort((left, right) => new Date(left.at).getTime() - new Date(right.at).getTime());

  const groups: TurnGroup[] = [];
  let current: TurnGroup | undefined;

  for (const entry of entries) {
    const turnID = entry.kind === "event" ? entry.event.result?.turnId : undefined;

    // A person's message, a subagent's brief, or delivered results each start a turn.
    if (entry.kind === "message" && STARTS_TURN.has(entry.message.role)) {
      current = { key: `message-${entry.message.id}`, entries: [] };
      groups.push(current);
    }

    if (turnID) {
      const existing = groups.find((group) => group.turnId === turnID);

      if (existing) {
        current = existing;
      } else if (current && !current.turnId) {
        current.turnId = turnID;
        current.key = `turn-${turnID}`;
      } else {
        current = { key: `turn-${turnID}`, turnId: turnID, entries: [] };
        groups.push(current);
      }
    }

    if (!current) {
      current = { key: `entry-${groups.length}`, entries: [] };
      groups.push(current);
    }

    current.entries.push(entry);
  }

  return groups;
}

/** Each approval's and question's outcome, by request id. */
export function requestOutcomes(events: AgentEvent[]): Map<string, RequestOutcome> {
  const mapped = new Map<string, RequestOutcome>();

  for (const event of events) {
    const requestID = event.result?.requestId;

    if (!requestID) continue;

    if (
      (event.type === "approval-decision" || event.type === "user-input-answered") &&
      event.result?.status
    ) {
      const outcome = requestOutcome(event.result.status);

      if (outcome) mapped.set(requestID, outcome);
    }

    if (
      (event.type === "approval-requested" || event.type === "user-input-requested") &&
      (event.result?.phase === "cancelled" || event.result?.phase === "declined")
    ) {
      mapped.set(requestID, "cancelled");
    }
  }

  return mapped;
}

/** Ends a request's line: its terminal phase only feeds the outcomes. */
export const isRequestEcho = (event: AgentEvent) =>
  event.type === "approval-decision" ||
  event.type === "user-input-answered" ||
  ((event.type === "approval-requested" || event.type === "user-input-requested") &&
    (event.result?.phase === "cancelled" || event.result?.phase === "declined"));

const isTextDelta = (event: AgentEvent) =>
  event.type === "assistant-text-delta" || event.type === "message_delta";

/**
 * Streamed assistant text, with each message item as its own paragraph, so a
 * progress note and the answer after it do not run together. The server
 * stores the finished message the same way.
 */
export function joinDeltas(events: AgentEvent[]): string {
  let text = "";
  let item: string | undefined;

  for (const event of events) {
    if (!isTextDelta(event)) continue;
    const next = event.result?.itemId;

    if (text && next !== item) text += "\n\n";
    item = next;
    text += event.content || "";
  }

  return text;
}

/** The text an assistant has streamed so far in one turn group. */
export function streamedText(group: TurnGroup): string {
  return joinDeltas(
    group.entries.flatMap((entry) => (entry.kind === "event" ? [entry.event] : [])),
  );
}

function DetailItem({ event, label }: { event: AgentEvent; label: string }) {
  const result = event.result;

  return (
    <details className="agent-inline-event">
      <summary>
        <span>
          {label}
          {result?.phase ? ` · ${result.phase}` : ""}
          {result?.exitCode !== undefined ? ` · exit ${result.exitCode}` : ""}
        </span>
        <small>{formatTime(event.createdAt)}</small>
      </summary>
      <div className="agent-inline-event__details">
        {result?.paths?.length ? (
          <section>
            <h3>Paths</h3>
            <p>{result.paths.join(", ")}</p>
          </section>
        ) : null}
        {result?.diff ? (
          <section>
            <h3>Diff</h3>
            <pre>{result.diff}</pre>
          </section>
        ) : null}
        {result?.input !== undefined ? (
          <section>
            <h3>Input</h3>
            <pre>{preview(result.input)}</pre>
          </section>
        ) : null}
        {result?.output !== undefined ? (
          <section>
            <h3>Output</h3>
            <pre>{preview(result.output)}</pre>
            {result?.truncated ? <p>Output truncated.</p> : null}
          </section>
        ) : null}
      </div>
    </details>
  );
}

function EventItem({
  event,
  outcomes,
}: {
  event: AgentEvent;
  outcomes: Map<string, RequestOutcome>;
}) {
  const result = event.result;

  if (isRequestEcho(event)) return null;

  switch (event.type) {
    case "assistant-text-delta":
    case "message_delta":
    case "subagent":
      return null;
    case "turn-started":
      return <div className="agent-muted">Turn started</div>;
    case "turn-completed":
      return <div className="agent-muted">Turn completed</div>;
    case "reasoning":
      return <DetailItem event={event} label="Reasoning" />;
    case "command-execution":
      return <DetailItem event={event} label={result?.command || "Command"} />;
    case "file-change":
      return <DetailItem event={event} label={result?.name || "File change"} />;
    case "tool-call":
      return <DetailItem event={event} label={result?.name || event.toolName || "Tool call"} />;
    case "approval-requested":
    case "user-input-requested":
      return <RequestLine event={event} outcome={outcomes.get(result?.requestId || "")} />;
    case "token-usage":
      return (
        <footer className="agent-muted">
          Tokens: {result?.usage?.totalTokens ?? 0} total · {result?.usage?.inputTokens ?? 0} in ·{" "}
          {result?.usage?.outputTokens ?? 0} out
        </footer>
      );
    case "interrupt-requested":
      return <div className="agent-muted">Interrupt requested</div>;
    case "error":
      return <p className="agent-error">{event.content || result?.reason || event.error}</p>;
    default:
      return event.type === "diagnostic" ? null : <DetailItem event={event} label={event.type} />;
  }
}

export type SubagentProps = {
  /** This session's subagents by the turn that started them. */
  byTurn?: Map<string, AgentSubagentNode[]>;
  /** Every subagent in the tree, for delivered results. */
  nodes?: AgentSubagentNode[];
  onOpen?: (node: AgentSubagentNode) => void;
};

/** A turn's subagent block and its index among the turn's entries; -1 without one. */
export function turnBlock(group: TurnGroup, subagents: SubagentProps) {
  const nodes = group.turnId ? subagents.byTurn?.get(group.turnId) : undefined;

  if (!nodes?.length || !subagents.onOpen) return { index: -1, block: null };

  return {
    index: blockIndex(
      group.entries.map((entry) => (entry.kind === "event" ? entry.event : undefined)),
    ),
    block: <SubagentBlock key="subagents" nodes={nodes} onOpen={subagents.onOpen} />,
  };
}

/** A transcript message: delivered results as a card; a brief shows above the transcript. */
function MessageItem({ message, subagents }: { message: AgentMessage; subagents: SubagentProps }) {
  if (message.role === "delegation") return null;

  if (message.role === "delivery")
    return (
      <DeliveryCard message={message} nodes={subagents.nodes ?? []} onOpen={subagents.onOpen} />
    );

  return (
    <article className={`agent-message agent-message--${message.role}`}>
      <header>
        <span>{humanizeName(message.role)}</span>
        {message.taskRunRef && (
          <span className="agent-scope">
            {message.taskRunRef.scope === "future"
              ? "Future runs"
              : `Run · ${message.taskRunRef.at ? new Date(message.taskRunRef.at).toLocaleDateString(undefined, { month: "short", day: "numeric" }) : message.taskRunRef.runId}`}
          </span>
        )}
        <time>{formatTime(message.createdAt)}</time>
      </header>
      {message.content ? (
        <div className="agent-message__text" {...citeTarget(message)}>
          <AssistantMarkdown>{message.content}</AssistantMarkdown>
        </div>
      ) : null}
      <MessageCitations citations={message.citations} />
    </article>
  );
}

export function AgentTimeline({
  messages,
  events,
  subagents = {},
}: {
  messages: AgentMessage[];
  events: AgentEvent[];
  subagents?: SubagentProps;
}) {
  const groups = useMemo(() => buildGroups(messages, events), [events, messages]);

  const outcomes = useMemo(() => requestOutcomes(events), [events]);

  // An empty thread shows the starting questions or the setup card instead.
  if (groups.length === 0) return null;

  return groups.map((group) => {
    const deltas = streamedText(group);
    const block = turnBlock(group, subagents);

    const assistantStored = group.entries.some(
      (entry) => entry.kind === "message" && entry.message.role === "assistant",
    );

    return (
      <section
        className="agent-turn"
        key={group.key}
        data-turn-id={group.turnId}
        style={{ display: "flex", flexDirection: "column", gap: "var(--sp-3)" }}
      >
        {group.entries.map((entry, index) => {
          if (entry.kind === "message")
            return (
              <MessageItem
                key={`message-${entry.message.id}`}
                message={entry.message}
                subagents={subagents}
              />
            );

          // The turn's subagent block takes its delegations' place.
          if (block.block && isDelegation(entry.event))
            return index === block.index ? block.block : null;

          return (
            <EventItem key={`event-${entry.event.id}`} event={entry.event} outcomes={outcomes} />
          );
        })}
        {block.index === group.entries.length ? block.block : null}
        {deltas && !assistantStored ? (
          <article
            className="agent-message agent-message--assistant is-working"
            aria-live="polite"
            aria-label="Assistant response"
          >
            <header>
              <span>assistant</span>
              <time>streaming</time>
            </header>
            <AssistantMarkdown>{deltas}</AssistantMarkdown>
          </article>
        ) : null}
      </section>
    );
  });
}
