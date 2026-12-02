// One subagent, opened in place of its root's transcript (SPEC-0142 US4): a
// breadcrumb back, its agent and status, Stop, its brief, its transcript
// from its own stream, and a composer. A CLI's own subagent is read-only:
// its events come from the session that owns it.
import { type FormEvent, type ReactNode, useEffect, useRef, useState } from "react";

import { ApiError } from "../../api/client";
import { cancelAgentSubagent } from "../../api/internalAgentClient";
import type { AgentEvent, AgentSubagentNode } from "../../api/types";
import { ChatTimeline } from "../chat/ChatTimeline";
import { isDraftEmpty } from "../chat/chatDraft";
import {
  chatDraftKey,
  prepareChatSubmission,
  readChatDraft,
  setChatDraftError,
  settleChatSubmission,
  takeChatSubmission,
  useChatDraft,
} from "../chat/chatSession";
import { DraftField } from "../chat/DraftField";
import { AssistantMarkdown } from "../markdown/AssistantMarkdown";
import { AgentTimeline, joinDeltas } from "./AgentTimeline";
import { HARNESS_LABELS } from "./chatAgent";
import type { PageIdentity } from "./pageText";
import { agentLabel, SubagentStatus } from "./subagentTimeline";
import { isActive, nativeFlow, nodesByTurn, ownFlow } from "./subagentTree";
import { useAgentThread } from "./useAgentThread";

const errorText = (cause: unknown) => (cause instanceof Error ? cause.message : String(cause));

const STOP_FIRST = "This subagent is still running. Stop it first, then send your message.";

/** A reply to a delegated subagent, from its own draft (`chatDraftKey` of its session). */
function SubagentComposer({
  compact,
  sessionID,
  running,
  send,
}: {
  compact: boolean;
  sessionID: string;
  running: boolean;
  send: ReturnType<typeof useAgentThread>["send"];
}) {
  const [notice, setNotice] = useState("");
  const [sending, setSending] = useState(false);
  const fieldRef = useRef<HTMLTextAreaElement>(null);
  const key = chatDraftKey(sessionID);
  const draft = useChatDraft(key);
  const empty = isDraftEmpty(draft);
  const error = draft.sendError || notice;

  const submit = async (event?: FormEvent) => {
    event?.preventDefault();

    if (isDraftEmpty(readChatDraft(key)) || sending) return;

    if (running) {
      setNotice(STOP_FIRST);

      return;
    }

    const submission = prepareChatSubmission(key);

    if (!submission) return;
    let delivered = false;

    setSending(true);
    setNotice("");
    setChatDraftError(key);
    takeChatSubmission(key, submission);

    try {
      const startupError = await send(sessionID, submission.text.trim(), {
        citations: submission.citations,
        clientSubmissionId: submission.clientSubmissionId,
      });

      delivered = true;

      if (startupError) setChatDraftError(key, startupError.message);
    } catch (cause) {
      setChatDraftError(
        key,
        cause instanceof ApiError && cause.status === 409 ? STOP_FIRST : errorText(cause),
      );
    } finally {
      settleChatSubmission(submission, delivered);
      setSending(false);
    }
  };

  return (
    <form
      className={`agent-composer subagent-composer${compact ? " chat-composer" : ""}`}
      onSubmit={submit}
    >
      <p className="subagent-composer__note" role={error ? "alert" : undefined}>
        {error ||
          (running
            ? "Stop this subagent to send it a message."
            : "A message starts a new turn on this subagent. The parent is not rerun.")}
      </p>
      <div className="agent-composer__frame">
        <DraftField
          draftKey={key}
          fieldRef={fieldRef}
          label="Message to subagent"
          placeholder="Reply to this subagent…"
          rows={2}
          onKeyDown={(event) => {
            const enter = event.key === "Enter" && !event.nativeEvent.isComposing;

            if (enter && (event.metaKey || event.ctrlKey || (compact && !event.shiftKey))) {
              event.preventDefault();
              void submit();
            }
          }}
        />
        <div className="agent-composer__bar">
          <span />
          <button
            type="submit"
            className={`button${!empty && !running ? " button--primary" : ""}`}
            disabled={empty || sending}
          >
            Send
          </button>
        </div>
      </div>
    </form>
  );
}

export function SubagentView({
  rootID,
  rootTitle,
  node,
  nodes,
  rootEvents,
  compact,
  describePage,
  footer,
  onBack,
  onOpen,
  onError,
}: {
  rootID: string;
  rootTitle: string;
  node: AgentSubagentNode;
  nodes: AgentSubagentNode[];
  /** The root's events, which hold a native subagent the root's CLI runs. */
  rootEvents: AgentEvent[];
  /** The right pane's compact transcript instead of the Agent page's. */
  compact: boolean;
  describePage: () => PageIdentity;
  /** The attention dock, above the composer. */
  footer?: ReactNode;
  onBack: () => void;
  onOpen: (node: AgentSubagentNode) => void;
  onError: (message: string) => void;
}) {
  const native = node.origin === "native";
  // A native subagent of the root reads the root's stream; every other one
  // opens the second stream this conversation allows.
  const streamID = native && node.sessionId === rootID ? "" : node.sessionId;
  const thread = useAgentThread(streamID, describePage);
  const log = useRef<HTMLDivElement>(null);
  const running = isActive(node) || (!native && thread.turnRunning);

  const events = native
    ? nativeFlow(node.sessionId === rootID ? rootEvents : thread.events, node)
    : ownFlow(thread.events);

  // A finished native subagent's text is its reply, not a stream.
  const nativeText = native && !isActive(node) ? joinDeltas(events) : "";

  const messages = native
    ? nativeText
      ? [
          {
            id: -1,
            sessionId: node.sessionId,
            role: "assistant",
            content: nativeText,
            createdAt: node.completedAt || node.updatedAt || node.createdAt,
          },
        ]
      : []
    : thread.messages;

  const brief = messages.find((message) => message.role === "delegation")?.content || node.task;
  const cli = node.harness ? HARNESS_LABELS[node.harness] : "its CLI";
  // A native subagent starts none of its own; its owner's cards are not its own.
  const subagents = native ? {} : { byTurn: nodesByTurn(nodes, node.sessionId), nodes, onOpen };

  useEffect(() => {
    if (log.current) log.current.scrollTop = log.current.scrollHeight;
  }, [events.length, messages.length]);

  const stop = async () => {
    try {
      await cancelAgentSubagent(rootID, node.id);
    } catch (cause) {
      onError(errorText(cause));
    }
  };

  return (
    <div className={`subagent-view${compact ? " is-compact" : ""}`}>
      <div className="subagent-view__head">
        <nav className="subagent-crumbs" aria-label="Breadcrumb">
          <button type="button" className="subagent-crumbs__back" onClick={onBack}>
            ← {rootTitle || "Chat"}
          </button>
          <span aria-hidden="true">›</span>
          <span aria-current="page" className="subagent-crumbs__here">
            {node.title || "Untitled subagent"}
          </span>
        </nav>
        <div className="subagent-view__facts">
          <SubagentStatus node={node} />
          {agentLabel(node) ? <span>{agentLabel(node)}</span> : null}
          {running && !native ? (
            <button type="button" className="button" onClick={() => void stop()}>
              Stop subagent
            </button>
          ) : null}
        </div>
        {native ? (
          <p className="subagent-view__banner" role="note">
            Managed by {cli} · Read-only
          </p>
        ) : null}
        {brief ? (
          <details className="subagent-brief">
            <summary>Delegated task</summary>
            <AssistantMarkdown>{brief}</AssistantMarkdown>
          </details>
        ) : null}
      </div>
      <div
        className={compact ? "chat-drawer__log" : "agent-thread__body"}
        ref={log}
        role="log"
        aria-label={`${node.title || "Subagent"} transcript`}
      >
        {/* A native subagent of the root reads the root's events, whose failure the root shows. */}
        {(!native || node.sessionId !== rootID) && thread.sessionQuery.error ? (
          <p className="subagent-view__error" role="alert">
            Couldn't load this subagent's history: {errorText(thread.sessionQuery.error)}{" "}
            <button
              type="button"
              className="button"
              onClick={() => void thread.sessionQuery.refetch()}
            >
              Retry
            </button>
          </p>
        ) : null}
        {compact ? (
          <ChatTimeline
            messages={messages}
            events={events}
            running={running && !native}
            subagents={subagents}
          />
        ) : (
          <AgentTimeline messages={messages} events={events} subagents={subagents} />
        )}
        {/* A delegated subagent's result is its last reply; a native one's is its summary. */}
        {native && node.summary && !isActive(node) && !nativeText.includes(node.summary) ? (
          <p className="subagent-view__summary">{node.summary}</p>
        ) : null}
      </div>
      {footer}
      {native ? null : (
        <SubagentComposer
          compact={compact}
          sessionID={node.sessionId}
          running={running}
          send={thread.send}
        />
      )}
    </div>
  );
}
