// A chat's transcript, the same on the Agent page, in the chat pane, for a
// subagent, and for a scheduled task. While the agent works, its latest action
// shows on one line between its messages. Once it is done, everything before
// its answer folds behind how long it took.
import { ChevronRight, CircleAlert } from "lucide-react";
import { useId, useMemo, useState } from "react";

import type { AgentEvent, AgentMessage, AgentSubagentNode } from "../../api/types";
import { citeTarget } from "../chat/citation";
import { UserMessage } from "../chat/UserMessage";
import { AssistantMarkdown } from "../markdown/AssistantMarkdown";
import {
  DeliveryCard,
  formatElapsed,
  RequestLine,
  type RequestOutcome,
  SubagentBlock,
  useNow,
} from "./subagentTimeline";
import {
  buildTranscript,
  queuedMessages,
  requestOutcomes,
  type TranscriptRow,
  type TranscriptSpan,
} from "./transcriptRows";
import { WorkLog } from "./WorkLog";

export type SubagentProps = {
  /** This session's subagents by the turn that started them. */
  byTurn?: Map<string, AgentSubagentNode[]>;
  /** Every subagent in the tree, for delivered results. */
  nodes?: AgentSubagentNode[];
  onOpen?: (node: AgentSubagentNode) => void;
};

const elapsed = (from: string, to: number) => {
  const ms = to - new Date(from).getTime();

  return ms >= 1000 ? formatElapsed(ms) : "";
};

/** A failed turn, as the agent's reply: what went wrong, its details, and another try. */
function FailureNote({ event, onRetry }: { event: AgentEvent; onRetry?: () => Promise<void> }) {
  const [retrying, setRetrying] = useState(false);
  const [refused, setRefused] = useState("");
  const raw = event.error?.trim() ?? "";
  const text = event.content?.trim() || event.result?.reason?.trim() || raw || "The agent stopped.";

  return (
    <div className="failure-note" role={onRetry ? "alert" : undefined}>
      <CircleAlert aria-hidden="true" />
      <div>
        <p>{text}</p>
        {raw && raw !== text ? (
          <details>
            <summary>Details</summary>
            <pre>{raw}</pre>
          </details>
        ) : null}
        {refused ? <p>{refused}</p> : null}
      </div>
      {onRetry ? (
        <button
          type="button"
          className="button"
          disabled={retrying}
          onClick={() => {
            setRetrying(true);
            setRefused("");
            void onRetry()
              .catch((cause: unknown) =>
                setRefused(cause instanceof Error ? cause.message : String(cause)),
              )
              .finally(() => setRetrying(false));
          }}
        >
          {retrying ? "Retrying…" : "Retry"}
        </button>
      ) : null}
    </div>
  );
}

type RowProps = {
  outcomes: Map<string, RequestOutcome>;
  subagents: SubagentProps;
  onRetry?: () => Promise<void>;
};

function Row({ row, outcomes, subagents, onRetry }: RowProps & { row: TranscriptRow }) {
  switch (row.kind) {
    case "text":
      return (
        <div
          role="article"
          aria-label="Assistant response"
          className={`assistant-text${row.streaming ? " is-streaming" : ""}`}
          {...(row.message && citeTarget(row.message))}
        >
          <AssistantMarkdown>{row.text}</AssistantMarkdown>
        </div>
      );
    case "work":
      return <WorkLog steps={row.steps} live={row.live} outcomes={outcomes} />;
    case "request":
      // The attention dock answers it; the transcript keeps one line.
      return <RequestLine event={row.event} outcome={row.outcome} />;
    case "error":
      return row.retrying ? (
        <p className="transcript-note" role="status">
          {row.event.content || "The agent lost its connection"} · Trying again
        </p>
      ) : (
        <FailureNote event={row.event} onRetry={onRetry} />
      );
    case "subagents":
      return subagents.onOpen ? (
        <SubagentBlock nodes={row.nodes} onOpen={subagents.onOpen} />
      ) : null;
  }
}

/** "Working for 12s", which becomes "Worked for 2m 10s" and folds the work away. */
function SpanHead({
  span,
  controls,
  open,
  onToggle,
}: {
  span: TranscriptSpan;
  controls: string;
  open: boolean;
  onToggle: () => void;
}) {
  const working = span.state === "working";
  const now = useNow(working);
  const spent = elapsed(span.from, working ? now : new Date(span.to).getTime());

  if (working)
    return (
      <p className="turn-head">
        {/* Announced once, not on every tick of the clock. */}
        <span className="sr-only" role="status" aria-label="Working">
          Working
        </span>
        <span aria-hidden="true">{spent ? `Working for ${spent}` : "Working…"}</span>
      </p>
    );

  const label =
    span.state === "stopped"
      ? spent
        ? `You stopped after ${spent}`
        : "You stopped this reply"
      : [span.continued ? "Continued" : "Worked", spent && `for ${spent}`]
          .filter(Boolean)
          .join(" ");

  if (!span.folded.size)
    return span.state === "stopped" ? <p className="turn-head">{label}</p> : null;

  return (
    <button
      type="button"
      className="turn-head"
      aria-expanded={open}
      aria-controls={controls}
      onClick={onToggle}
    >
      {label}
      <ChevronRight aria-hidden="true" />
    </button>
  );
}

function Span({ span, latest, ...rowProps }: RowProps & { span: TranscriptSpan; latest: boolean }) {
  // A reply the person just stopped stays open, to see where it got to.
  const [toggled, setToggled] = useState<boolean>();
  const open = toggled ?? (latest && span.state === "stopped");
  const id = useId();
  const { opening, folded } = span;

  // A steered turn's last span carries its clock; the ones before it are done.
  const head = span.state !== "working" || latest;

  return (
    <div className="transcript-span">
      {opening?.role === "user" ? <UserMessage message={opening} context={span.context} /> : null}
      {opening?.role === "delivery" ? (
        <DeliveryCard
          message={opening}
          nodes={rowProps.subagents.nodes ?? []}
          onOpen={rowProps.subagents.onOpen}
        />
      ) : null}
      {head ? (
        <SpanHead span={span} controls={id} open={open} onToggle={() => setToggled(!open)} />
      ) : null}
      <div className="transcript-span__rows" id={id}>
        {span.rows.map((row) =>
          !open && folded.has(row) ? null : <Row key={row.key} row={row} {...rowProps} />,
        )}
      </div>
    </div>
  );
}

export function Transcript({
  messages,
  events,
  running,
  subagents = {},
  onRetry,
}: {
  messages: AgentMessage[];
  events: AgentEvent[];
  running: boolean;
  subagents?: SubagentProps;
  /** Runs the last message again, after its turn failed. */
  onRetry?: (turnID?: string) => Promise<void>;
}) {
  const { byTurn } = subagents;

  const turns = useMemo(
    () => buildTranscript(messages, events, { running, subagents: byTurn }),
    [messages, events, running, byTurn],
  );

  const outcomes = useMemo(() => requestOutcomes(events), [events]);

  const queued = queuedMessages(messages);

  const sections = turns.map((turn, turnIndex) => {
    const latest = turnIndex === turns.length - 1;

    return (
      <section className="transcript-turn" key={turn.key} data-turn-id={turn.turnId}>
        {turn.spans.map((span, index) => (
          <Span
            key={span.key}
            span={span}
            latest={latest && index === turn.spans.length - 1}
            outcomes={outcomes}
            subagents={subagents}
            onRetry={
              onRetry && latest && turn.failed && !running && !queued.length
                ? () => onRetry(turn.turnId)
                : undefined
            }
          />
        ))}
      </section>
    );
  });

  return (
    <>
      {sections}
      {queued.length ? (
        <section className="transcript-queue" aria-label="Queued messages">
          {queued.map((message) => (
            <UserMessage key={message.id} message={message} />
          ))}
          <p className="transcript-note">
            {running
              ? "Queued · sends when this turn ends"
              : "Queued · sends with your next message"}
          </p>
        </section>
      ) : null}
    </>
  );
}
