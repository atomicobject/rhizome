// Builds a chat's transcript from its stored messages and events: the turns,
// the text and tool work of each in the order they happened, and what folds
// away once a turn is over. The Agent page, the chat pane, subagents, and task
// conversations all show the same rows (Transcript.tsx).
import type {
  AgentEvent,
  AgentMessage,
  AgentSubagentNode,
  AgentViewContext,
} from "../../api/types";
import { sameContext } from "../chat/viewContext";
import { blockIndex, isDelegation, type RequestOutcome } from "./subagentTimeline";

export type TranscriptRow =
  | { kind: "text"; key: string; text: string; message?: AgentMessage; streaming: boolean }
  /** Consecutive thoughts and tool calls, shown as one line. */
  | { kind: "work"; key: string; steps: AgentEvent[]; live: boolean }
  | { kind: "request"; key: string; event: AgentEvent; outcome?: RequestOutcome }
  | { kind: "error"; key: string; event: AgentEvent; retrying: boolean }
  | { kind: "subagents"; key: string; nodes: AgentSubagentNode[] };

/** What a person's message, or delivered results, set off. A steer opens another span of its turn. */
export type TranscriptSpan = {
  key: string;
  opening?: AgentMessage;
  /** The page the message is about, where it differs from the message before. */
  context?: AgentViewContext;
  rows: TranscriptRow[];
  /** The rows behind "Worked for 2m 10s": everything but the answer and what needs attention. */
  folded: Set<TranscriptRow>;
  state: "working" | "worked" | "stopped";
  /** The part of a turn after a steer. */
  continued: boolean;
  from: string;
  to: string;
};

export type TranscriptTurn = {
  key: string;
  turnId?: string;
  failed: boolean;
  spans: TranscriptSpan[];
};

type Entry = { at: string } & (
  | { kind: "message"; message: AgentMessage }
  | { kind: "event"; event: AgentEvent }
);

type RawTurn = { key: string; turnId?: string; entries: Entry[] };

const STEP_TYPES = new Set(["command-execution", "file-change", "tool-call", "reasoning"]);

const REQUEST_TYPES = new Set(["approval-requested", "user-input-requested"]);

const STARTS_TURN = new Set(["user", "delegation", "delivery"]);

const OUTCOMES = new Map<string, RequestOutcome>(
  (["allow", "deny", "allow-for-session", "cancelled", "answered", "declined"] as const).map(
    (outcome) => [outcome, outcome],
  ),
);

/** Each approval's and question's outcome, by request id. */
export function requestOutcomes(events: AgentEvent[]): Map<string, RequestOutcome> {
  const outcomes = new Map<string, RequestOutcome>();

  for (const { type, result } of events) {
    if (!result?.requestId) continue;

    if (type === "approval-decision" || type === "user-input-answered") {
      const outcome = OUTCOMES.get(result.status ?? "");

      if (outcome) outcomes.set(result.requestId, outcome);
    } else if (REQUEST_TYPES.has(type) && isWithdrawn(result.phase)) {
      outcomes.set(result.requestId, "cancelled");
    }
  }

  return outcomes;
}

const isWithdrawn = (phase?: string) => phase === "cancelled" || phase === "declined";

const isTextDelta = (event: AgentEvent) =>
  event.type === "assistant-text-delta" || event.type === "message_delta";

const isRetrying = (event: AgentEvent) =>
  event.type === "error" && event.result?.status === "retrying";

/** Whether an event ends its turn; a CLI's own subagent's events never end the root's. */
export const endsTurn = (event: AgentEvent) =>
  !event.result?.parentItemId &&
  (event.type === "turn-completed" || (event.type === "error" && !isRetrying(event)));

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

/** Folds an item's later events into its first, which keeps its place and identity. */
function coalesceEvents(events: AgentEvent[]): AgentEvent[] {
  const result: AgentEvent[] = [];
  const items = new Map<string, number>();

  for (const event of [...events].sort((left, right) => left.id - right.id)) {
    const itemID = event.result?.itemId;

    if (!itemID || !STEP_TYPES.has(event.type)) {
      result.push(event);
      continue;
    }

    // A CLI's background agent can outlive the root turn it started in, so its
    // items group by that agent rather than by turn.
    const scope = event.result?.parentItemId
      ? `native:${event.result.parentItemId}`
      : event.result?.turnId || "";

    const key = `${scope}:${event.type}:${itemID}`;
    const index = items.get(key);
    const previous = index === undefined ? undefined : result[index];

    if (index === undefined || !previous) {
      items.set(key, result.length);
      result.push(event);
      continue;
    }

    result[index] = {
      ...previous,
      ...event,
      id: previous.id,
      createdAt: previous.createdAt,
      content: mergedContent(previous, event),
      result: {
        ...previous.result,
        ...event.result,
        command: event.result?.command || previous.result?.command,
        paths: event.result?.paths?.length ? event.result.paths : previous.result?.paths,
        name: event.result?.name || previous.result?.name,
        input: event.result?.input ?? previous.result?.input,
        diff: event.result?.diff || previous.result?.diff,
      },
    };
  }

  return result;
}

/** A thought streams in pieces, then completes with its whole text, or none. */
function mergedContent(previous: AgentEvent, event: AgentEvent) {
  if (event.type !== "reasoning") return event.content;

  return event.result?.phase === "updated"
    ? (previous.content ?? "") + (event.content ?? "")
    : event.content || previous.content;
}

const time = (value: string) => new Date(value).getTime();

const fraction = (value: string) => (/\.(\d+)/.exec(value)?.[1] ?? "").padEnd(9, "0");

/** Dates stop at milliseconds, within which a short turn can end and the next begin. */
const compareTime = (left: string, right: string) =>
  time(left) - time(right) || Number(fraction(left)) - Number(fraction(right));

const messageKey = (message: AgentMessage) => message.clientSubmissionId || String(message.id);

/**
 * Splits a thread into turns. A message sent while a turn runs is a steer: it
 * stays inside that turn, where it was sent, rather than starting the next.
 */
function splitTurns(messages: AgentMessage[], events: AgentEvent[], running: boolean): RawTurn[] {
  // A message that waited shows where the agent got it, not where it was sent.
  const taken = new Map<number, AgentEvent>();

  for (const event of events) if (event.message) taken.set(event.message.id, event);

  const stored = new Map(messages.map((message) => [message.id, message]));

  const entries = [
    ...messages.flatMap((message): Entry[] =>
      taken.has(message.id) ? [] : [{ kind: "message", message, at: message.createdAt }],
    ),
    ...coalesceEvents(events).flatMap((event): Entry[] => {
      const at = event.createdAt;

      if (!event.message) return [{ kind: "event", event, at }];
      const message = stored.get(event.message.id);

      return message && taken.get(message.id)?.id === event.id
        ? [{ kind: "message", message, at }]
        : [];
    }),
  ].sort((left, right) => compareTime(left.at, right.at));

  // Where each turn's own events end, so a message in between is a steer.
  const ends = new Map<string, number>();
  const ended = new Set<string>();
  let latest = "";

  entries.forEach((entry, index) => {
    const turnID = entry.kind === "event" ? entry.event.result?.turnId : undefined;

    if (entry.kind !== "event" || !turnID || ended.has(turnID)) return;
    latest = turnID;
    ends.set(turnID, index);

    if (endsTurn(entry.event)) ended.add(turnID);
  });

  if (running && latest && !ended.has(latest)) ends.set(latest, entries.length);

  const turns: RawTurn[] = [];
  const byID = new Map<string, RawTurn>();
  let current: RawTurn | undefined;

  const open = (key: string, turnId?: string) => {
    const turn: RawTurn = { key, turnId, entries: [] };

    turns.push(turn);

    if (turnId) byID.set(turnId, turn);

    return turn;
  };

  entries.forEach((entry, index) => {
    if (entry.kind === "message") {
      const steers = current?.turnId !== undefined && (ends.get(current.turnId) ?? -1) > index;

      if (!current || (STARTS_TURN.has(entry.message.role) && !steers))
        current = open(`message-${messageKey(entry.message)}`);
    } else {
      const turnID = entry.event.result?.turnId;
      const known = turnID ? byID.get(turnID) : current;

      if (known) current = known;
      else if (turnID && current && !current.turnId) {
        current.turnId = turnID;
        byID.set(turnID, current);
      } else current = open(turnID ? `turn-${turnID}` : `event-${entry.event.id}`, turnID);
    }

    current.entries.push(entry);
  });

  return turns;
}

const squash = (text: string) => text.replace(/\s+/g, "");

/**
 * Whether a finished turn's streamed text is the whole reply. When it is, the
 * transcript shows it where it was written, between the work; otherwise it
 * shows the stored reply.
 */
function streamsReply(turn: RawTurn, live: boolean) {
  let streamed = "";
  let stored = "";

  for (const entry of turn.entries) {
    if (entry.kind === "message") {
      if (!STARTS_TURN.has(entry.message.role)) stored += squash(entry.message.content);
    } else if (isTextDelta(entry.event)) streamed += entry.event.content || "";
  }

  return Boolean(streamed.trim()) && (live || !stored || squash(streamed) === stored);
}

type OpenText = { row: Extract<TranscriptRow, { kind: "text" }>; item?: string };

function buildRows(
  entries: Entry[],
  { live, streams, outcomes, nodes }: RowOptions,
): TranscriptRow[] {
  const rows: TranscriptRow[] = [];
  const delegations = entries.map((entry) => (entry.kind === "event" ? entry.event : undefined));
  const block = nodes?.length ? blockIndex(delegations) : -1;
  let text: OpenText | undefined;

  const addStep = (event: AgentEvent) => {
    text = undefined;
    const last = rows.at(-1);

    if (last?.kind !== "work") {
      rows.push({ kind: "work", key: `work-${event.id}`, steps: [event], live: false });

      return;
    }

    const previous = last.steps.at(-1);

    // Thoughts without an item id arrive one piece at a time.
    if (
      event.type === "reasoning" &&
      previous?.type === "reasoning" &&
      !event.result?.itemId &&
      !previous.result?.itemId
    )
      last.steps[last.steps.length - 1] = {
        ...previous,
        content: (previous.content ?? "") + (event.content ?? ""),
      };
    else last.steps.push(event);
  };

  const addRow = (row: TranscriptRow) => {
    text = undefined;
    rows.push(row);
  };

  entries.forEach((entry, index) => {
    if (index === block && nodes) addRow({ kind: "subagents", key: "subagents", nodes });

    if (entry.kind === "message") {
      if (!streams && entry.message.content.trim())
        addRow({
          kind: "text",
          key: `message-${entry.message.id}`,
          text: entry.message.content,
          message: entry.message,
          streaming: false,
        });

      return;
    }

    const { event } = entry;

    if (isTextDelta(event)) {
      const item = event.result?.itemId;

      if (!streams) return;

      if (!text || text.item !== item) {
        text = {
          item,
          row: { kind: "text", key: `text-${event.id}`, text: "", streaming: false },
        };
        rows.push(text.row);
      }

      text.row.text += event.content || "";
    } else if (event.type === "error") {
      // A retry the harness makes itself matters only until it succeeds.
      if (!isRetrying(event) || live)
        addRow({ kind: "error", key: `error-${event.id}`, event, retrying: isRetrying(event) });
    } else if (REQUEST_TYPES.has(event.type)) {
      const outcome = outcomes.get(event.result?.requestId || "");

      if (isWithdrawn(event.result?.phase)) return;

      // An approval that was given or refused belongs with the work it was for.
      if (event.type === "approval-requested" && outcome) addStep(event);
      else addRow({ kind: "request", key: `request-${event.id}`, event, outcome });
    } else if (STEP_TYPES.has(event.type) && !(block >= 0 && isDelegation(event))) {
      addStep(event);
    }
  });

  if (block === entries.length && nodes) addRow({ kind: "subagents", key: "subagents", nodes });

  return rows.filter((row) => row.kind !== "text" || row.text.trim() !== "");
}

type RowOptions = {
  live: boolean;
  /** Show the streamed text instead of the stored reply. */
  streams: boolean;
  outcomes: Map<string, RequestOutcome>;
  nodes?: AgentSubagentNode[];
};

const isEmptyThought = (event: AgentEvent) =>
  event.type === "reasoning" && !(event.content ?? "").trim();

/** Marks what is still happening, and drops thoughts the harness kept to itself. */
function settleRows(rows: TranscriptRow[], live: boolean): TranscriptRow[] {
  return rows.flatMap((row, index): TranscriptRow[] => {
    const active = live && index === rows.length - 1;

    if (row.kind === "text") return [{ ...row, streaming: active }];

    if (row.kind === "error") return row.retrying && !active ? [] : [row];

    if (row.kind !== "work") return [row];

    const steps = row.steps.filter(
      (step, at) => !isEmptyThought(step) || (active && at === row.steps.length - 1),
    );

    return steps.length ? [{ ...row, steps, live: active }] : [];
  });
}

/** Everything but the answer, and what asks for or reports something to the person. */
function foldedRows(rows: TranscriptRow[], last: boolean): Set<TranscriptRow> {
  const answer = last ? rows.filter((row) => row.kind === "text").at(-1) : rows.at(-1);

  return new Set(
    rows.filter((row) => row.kind === "work" || (row.kind === "text" && row !== answer)),
  );
}

const lastTime = (entries: Entry[], fallback: string) =>
  entries.reduce((latest, { at }) => (time(at) > time(latest) ? at : latest), fallback);

/** Messages that wait for the running turn to end; they show after it. */
export const queuedMessages = (messages: AgentMessage[]) =>
  messages.filter((message) => message.queued);

export function buildTranscript(
  messages: AgentMessage[],
  events: AgentEvent[],
  {
    running = false,
    subagents,
  }: { running?: boolean; subagents?: Map<string, AgentSubagentNode[]> } = {},
): TranscriptTurn[] {
  const outcomes = requestOutcomes(events);

  const turns = splitTurns(
    messages.filter((message) => !message.queued),
    events,
    running,
  );

  let context: AgentViewContext | undefined;

  return turns.map((turn, turnIndex): TranscriptTurn => {
    const eventsOf = turn.entries.flatMap((entry) => (entry.kind === "event" ? [entry.event] : []));
    const ending = eventsOf.filter(endsTurn).at(-1);
    const live = running && turnIndex === turns.length - 1 && !ending;

    const stopped = eventsOf.some(
      (event) =>
        event.type === "interrupt-requested" ||
        (event.type === "turn-completed" && event.result?.status === "interrupted"),
    );

    const streams = streamsReply(turn, live);
    const nodes = turn.turnId ? subagents?.get(turn.turnId) : undefined;

    const replies = turn.entries.flatMap((entry) =>
      entry.kind === "message" && entry.message.id > 0 && !STARTS_TURN.has(entry.message.role)
        ? [entry.message]
        : [],
    );

    // A person's message opens the turn; each one after it is a steer.
    const parts: { opening?: AgentMessage; at: string; entries: Entry[] }[] = [];

    for (const entry of turn.entries) {
      if (entry.kind === "message" && STARTS_TURN.has(entry.message.role))
        parts.push({ opening: entry.message, at: entry.at, entries: [] });
      else {
        if (!parts.length) parts.push({ at: entry.at, entries: [] });
        parts.at(-1)?.entries.push(entry);
      }
    }

    const delegated = parts.findIndex((part) =>
      part.entries.some((entry) => entry.kind === "event" && isDelegation(entry.event)),
    );

    const blockPart = delegated < 0 ? parts.length - 1 : delegated;
    const start = turn.entries[0]?.at ?? "";
    const end = ending?.createdAt ?? lastTime(turn.entries, start);

    const spans = parts.map((part, index): TranscriptSpan => {
      const last = index === parts.length - 1;

      const rows = settleRows(
        buildRows(part.entries, {
          live,
          streams,
          outcomes,
          nodes: index === blockPart ? nodes : undefined,
        }),
        live && last,
      ).map((row) =>
        // Quotes from the streamed text name the stored reply it belongs to.
        row.kind === "text" && !row.message && !live
          ? {
              ...row,
              message: replies.find((reply) => squash(reply.content).includes(squash(row.text))),
            }
          : row,
      );

      const { opening } = part;

      const changed =
        opening?.context && !sameContext(opening.context, context) ? opening.context : undefined;

      context = opening?.context ?? context;

      return {
        key: opening ? messageKey(opening) : `${turn.key}-${index}`,
        opening,
        context: changed,
        rows,
        folded: live ? new Set() : foldedRows(rows, last),
        state: live ? "working" : stopped ? "stopped" : "worked",
        continued: index > 0,
        from: part.at,
        // The first line keeps the whole turn's time, steers included.
        to: index === 0 || last ? end : lastTime(part.entries, part.at),
      };
    });

    return {
      key: turn.key,
      turnId: turn.turnId,
      failed:
        ending?.type === "error" ||
        ending?.result?.phase === "failed" ||
        ending?.result?.status === "failed",
      spans,
    };
  });
}
