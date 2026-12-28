// A root conversation's subagents and open requests (SPEC-0142): the tree
// snapshot, the root stream's updates applied after its cursor, and the
// approvals and questions waiting on the person.
import type {
  AgentEvent,
  AgentInputRequest,
  AgentSubagentNode,
  AgentSubagentStatus,
} from "../../api/types";

/** Root-stream events that update the tree instead of the transcript. */
const TREE_EVENT_TYPES = new Set([
  "subagent-updated",
  "descendant-request",
  "descendant-request-resolved",
]);

export const isTreeEvent = (event: AgentEvent) => TREE_EVENT_TYPES.has(event.type);

/** A session's own transcript: no tree updates and no CLI subagent's events. */
export const ownFlow = (events: AgentEvent[]) =>
  events.filter((event) => !isTreeEvent(event) && !event.result?.parentItemId);

/** The item id a native node's events carry as `parentItemId`. */
export function nativeItemID(node: AgentSubagentNode): string {
  const prefix = `native:${node.sessionId}:`;

  return node.id.startsWith(prefix) ? node.id.slice(prefix.length) : node.id;
}

/** A CLI's own subagent's events, from the session that owns it. */
export const nativeFlow = (events: AgentEvent[], node: AgentSubagentNode) =>
  events.filter((event) => event.result?.parentItemId === nativeItemID(node));

/** The key under which a newer update for the same node or request replaces an older one. */
function treeEventKey(event: AgentEvent): string {
  if (event.type === "subagent-updated") return `node:${event.subagent?.id ?? ""}`;

  return `request:${event.request?.sessionId ?? ""}:${event.request?.id ?? ""}`;
}

/**
 * Keeps only the latest stream update per node and request, so a long
 * conversation's activity lines do not pile up while the snapshot is current.
 * An older stored update, replayed by a slower session read, never replaces a
 * newer one.
 */
export function recordTreeEvent(log: Map<string, AgentEvent>, event: AgentEvent) {
  const key = treeEventKey(event);
  const existing = log.get(key);

  if (existing && existing.id > 0 && event.id > 0 && event.id <= existing.id) return log;

  const next = new Map(log);

  next.delete(key);
  next.set(key, event);

  return next;
}

export type SubagentTreeState = {
  nodes: AgentSubagentNode[];
  pending: AgentInputRequest[];
  cursor: number;
};

export const requestKey = (request: Pick<AgentInputRequest, "sessionId" | "id">) =>
  `${request.sessionId}:${request.id}`;

const byCreated = (left: { createdAt: string }, right: { createdAt: string }) =>
  new Date(left.createdAt).getTime() - new Date(right.createdAt).getTime();

/**
 * The snapshot with the stream's updates applied. The snapshot already holds
 * every update up to its cursor, so only later ones (or transient ones, with
 * no id) change it; the stream delivers them in id order.
 */
export function applyTreeEvents(
  snapshot: SubagentTreeState,
  events: Iterable<AgentEvent>,
): SubagentTreeState {
  const nodes = new Map(snapshot.nodes.map((node) => [node.id, node]));
  const pending = new Map(snapshot.pending.map((request) => [requestKey(request), request]));
  let cursor = snapshot.cursor;

  for (const event of events) {
    if (event.id > 0 && event.id <= snapshot.cursor) continue;
    cursor = Math.max(cursor, event.id);

    if (event.type === "subagent-updated" && event.subagent?.id) {
      nodes.set(event.subagent.id, event.subagent);
    } else if (event.request?.id) {
      const key = requestKey(event.request);

      if (event.type === "descendant-request" && event.request.status === "pending")
        pending.set(key, event.request);
      else pending.delete(key);
    }
  }

  return {
    nodes: [...nodes.values()].sort(byCreated),
    pending: [...pending.values()],
    cursor,
  };
}

const ACTIVE: ReadonlySet<AgentSubagentStatus> = new Set(["queued", "running", "waiting"]);

export const isActive = (node: AgentSubagentNode) => ACTIVE.has(node.status);

export type StatusWord = "Queued" | "Running" | "Waiting" | "Done" | "Failed" | "Cancelled";

export function statusWord(status: AgentSubagentStatus): StatusWord {
  switch (status) {
    case "queued":
      return "Queued";
    case "running":
      return "Running";
    case "waiting":
      return "Waiting";
    case "failed":
      return "Failed";
    case "cancelled":
      return "Cancelled";
    default:
      return "Done";
  }
}

/** "3 subagents · 1 running, 2 done". */
export function summarize(nodes: AgentSubagentNode[]): string {
  const counts = new Map<StatusWord, number>();

  for (const node of nodes) {
    const word = statusWord(node.status);
    counts.set(word, (counts.get(word) ?? 0) + 1);
  }

  const parts = (["Running", "Waiting", "Queued", "Done", "Failed", "Cancelled"] as const).flatMap(
    (word) => (counts.get(word) ? [`${counts.get(word)} ${word.toLowerCase()}`] : []),
  );

  return `${nodes.length} ${nodes.length === 1 ? "subagent" : "subagents"} · ${parts.join(", ")}`;
}

/** Each delegated node followed by the nodes it started, oldest first. */
function treeOrder(nodes: AgentSubagentNode[]): AgentSubagentNode[] {
  const ordered: AgentSubagentNode[] = [];
  const placed = new Set<string>();

  const place = (node: AgentSubagentNode) => {
    if (placed.has(node.id)) return;
    placed.add(node.id);
    ordered.push(node);

    if (node.origin !== "delegated") return;

    for (const child of nodes) if (child.parentSessionId === node.sessionId) place(child);
  };

  for (const node of [...nodes].sort(byCreated)) {
    const parent = nodes.find(
      (candidate) =>
        candidate.origin === "delegated" && candidate.sessionId === node.parentSessionId,
    );

    if (!parent) place(node);
  }

  // A node whose parent is missing from the tree still shows.
  for (const node of nodes) place(node);

  return ordered;
}

/**
 * The panel's sections. Current holds every running or waiting subagent and
 * every one the root's latest delegating turn started, even once finished,
 * with what they started; earlier holds the rest.
 */
export function panelSections(nodes: AgentSubagentNode[], rootID: string) {
  const direct = nodes.filter((node) => node.parentSessionId === rootID).sort(byCreated);
  const latestTurn = direct.at(-1)?.parentTurnId;

  const current = new Set(
    nodes.flatMap((node) =>
      isActive(node) ||
      (node.parentSessionId === rootID && node.parentTurnId && node.parentTurnId === latestTurn)
        ? [node.id]
        : [],
    ),
  );

  const ordered = treeOrder(nodes);

  // What a current subagent started stays beside it.
  for (const node of ordered) {
    const parent = ordered.find(
      (candidate) =>
        candidate.origin === "delegated" && candidate.sessionId === node.parentSessionId,
    );

    if (parent && current.has(parent.id)) current.add(node.id);
  }

  return {
    current: ordered.filter((node) => current.has(node.id)),
    earlier: ordered.filter((node) => !current.has(node.id)),
  };
}

/** A session's subagents, by the turn that started them. */
export function nodesByTurn(nodes: AgentSubagentNode[], sessionID: string) {
  const byTurn = new Map<string, AgentSubagentNode[]>();

  for (const node of nodes) {
    if (node.parentSessionId !== sessionID || !node.parentTurnId) continue;
    byTurn.set(node.parentTurnId, [...(byTurn.get(node.parentTurnId) ?? []), node]);
  }

  return byTurn;
}

/** The session's own turn ending; a CLI's own subagent's turn end carries its turn id too. */
export function endsTurn(event: AgentEvent) {
  return (
    !event.result?.parentItemId &&
    (event.type === "turn-completed" ||
      (event.type === "error" && event.result?.status !== "retrying"))
  );
}

/** Requests the session's own events closed: answered, decided, withdrawn, or their turn ended. */
function closedInEvents(sessionID: string, events: AgentEvent[]) {
  const closed = new Set<string>();
  const ended = new Set<string>();

  for (const event of events) {
    const requestID = event.result?.requestId;
    const phase = event.result?.phase;

    if (endsTurn(event) && event.result?.turnId) ended.add(event.result.turnId);

    if (!requestID) continue;

    if (
      event.type === "approval-decision" ||
      event.type === "user-input-answered" ||
      ((event.type === "approval-requested" || event.type === "user-input-requested") &&
        (phase === "cancelled" || phase === "declined"))
    )
      closed.add(`${sessionID}:${requestID}`);
  }

  for (const event of events) {
    const turnID = event.result?.turnId;

    if (event.result?.requestId && turnID && ended.has(turnID))
      closed.add(`${sessionID}:${event.result.requestId}`);
  }

  return closed;
}

/** Approvals and questions the session's own events opened. */
function openedInEvents(sessionID: string, rootID: string, events: AgentEvent[]) {
  return events.flatMap((event): AgentInputRequest[] => {
    const requestID = event.result?.requestId;
    const phase = event.result?.phase;
    const kind = event.type === "approval-requested" ? "approval" : "question";

    if (
      !requestID ||
      (event.type !== "approval-requested" && event.type !== "user-input-requested") ||
      phase === "cancelled" ||
      phase === "declined"
    )
      return [];

    return [
      {
        id: requestID,
        sessionId: sessionID,
        rootSessionId: rootID,
        kind,
        status: "pending",
        title: "",
        event,
        createdAt: event.createdAt,
      },
    ];
  });
}

/**
 * Everything waiting on the person, oldest first: the root's own approvals
 * and questions from its events, and every descendant's from the tree. A
 * request the root's events or this window closed is gone.
 */
export function openRequests(
  rootID: string,
  rootEvents: AgentEvent[],
  treePending: AgentInputRequest[],
  closedHere: ReadonlySet<string>,
): AgentInputRequest[] {
  const closed = closedInEvents(rootID, rootEvents);
  const byKey = new Map<string, AgentInputRequest>();

  for (const request of treePending)
    if (request.status === "pending") byKey.set(requestKey(request), request);

  for (const request of openedInEvents(rootID, rootID, rootEvents))
    if (!byKey.has(requestKey(request))) byKey.set(requestKey(request), request);

  return [...byKey.values()]
    .filter((request) => !closed.has(requestKey(request)) && !closedHere.has(requestKey(request)))
    .sort((left, right) => byCreated(left, right) || left.id.localeCompare(right.id));
}
