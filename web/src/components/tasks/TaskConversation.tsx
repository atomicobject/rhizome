import { useQuery, useQueryClient } from "@tanstack/react-query";
import { MessageSquare } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { HeaderTool } from "../ConfiguredViewHeader";
import { interruptAgentSession } from "../../api/internalAgentClient";
import { queryKeys } from "../../api/queryKeys";
import { ensureTaskChat, getTaskChat, type TaskRunView } from "../../api/tasks";
import type { TaskRunRef, AgentSession } from "../../api/types";
import { useAttention } from "../agent/attentionStore";
import { AttentionDock } from "../agent/AttentionDock";
import { StopButton } from "../agent/StopButton";
import { nodesByTurn, openRequests, ownFlow } from "../agent/subagentTree";
import { Transcript } from "../agent/Transcript";
import { useAgentThread } from "../agent/useAgentThread";
import { useSubagentTree } from "../agent/useSubagentTree";
import { hasUnconfirmedSend } from "../chat/chatDraft";
import {
  beginChatSend,
  cancelChatSend,
  endChatSend,
  postChatSend,
  setChatDraftError,
  setChatDraftText,
  settleChatSubmission,
  useChatDraft,
  useChatPane,
  useEnterToSend,
  useSidebarSessionIDs,
} from "../chat/chatSession";
import { openChatBeside } from "../chat/openBeside";
import { notifyLocationChange } from "../locationStore";
import { formatDateTime } from "./taskFormat";

export function useTaskChat(taskId?: string) {
  const client = useQueryClient();

  const existing = useQuery({
    queryKey: queryKeys.tasks.chat(taskId ?? ""),
    queryFn: ({ signal }) => getTaskChat(taskId ?? "", { signal }),
    enabled: Boolean(taskId),
  });

  const [resolved, setResolved] = useState<AgentSession>();

  const session =
    existing.data?.session && !existing.data.session.archived
      ? existing.data.session
      : resolved?.scheduledTaskId === taskId
        ? resolved
        : undefined;

  useEffect(() => {
    if (existing.data?.session) {
      const snapshot = existing.data;

      client.setQueryData(
        queryKeys.agent.session(snapshot.session.id),
        (current) => current ?? snapshot,
      );
    }
  }, [client, existing.data]);

  const sidebar = useSidebarSessionIDs();
  const [opening, setOpening] = useState(false);
  const [error, setError] = useState("");

  const ensure = async () => {
    if (session) return session;

    if (!taskId) throw new Error("Select a task first.");
    const snapshot = await ensureTaskChat(taskId);
    client.setQueryData(queryKeys.tasks.chat(taskId), snapshot);
    client.setQueryData(
      queryKeys.agent.session(snapshot.session.id),
      (current) => current ?? snapshot,
    );
    setResolved(snapshot.session);

    return snapshot.session;
  };

  const open = async () => {
    setOpening(true);
    setError("");

    try {
      const chat = await ensure();
      openChatBeside(chat);
    } catch (cause) {
      setError(String(cause));
    } finally {
      setOpening(false);
    }
  };

  return {
    ensure,
    session,
    button: (
      <>
        <HeaderTool
          icon={<MessageSquare size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
          label={session && sidebar.has(session.id) ? "Show in sidebar" : "Open in sidebar"}
          onClick={open}
          disabled={opening}
        />
        {error && <span role="alert">{error}</span>}
      </>
    ),
  };
}

export function TaskConversation({
  taskId,
  run,
  runID,
  primary,
  chat,
  future,
  onChangeTarget,
  hidden,
  onStatus,
}: {
  future: boolean;
  onChangeTarget: (future: boolean) => void;
  /** Behind another tab of the task. */
  hidden: boolean;
  /** What the tab says about the conversation: "1 waiting", "working", or nothing. */
  onStatus: (status: string) => void;
  taskId: string;
  run?: TaskRunView;
  runID?: string;
  primary: string;
  chat: ReturnType<typeof useTaskChat>;
}) {
  const target: TaskRunRef =
    !future && runID ? { taskId, scope: "run", runId: runID } : { taskId, scope: "future" };

  const key =
    target.scope === "run" ? `task:${taskId}:run:${target.runId}` : `task:${taskId}:future`;

  const draft = useChatDraft(key);
  const { sending } = useChatPane();
  const sessionID = chat.session?.id ?? "";
  const tree = useSubagentTree(sessionID, false);

  const thread = useAgentThread(
    sessionID,
    () => ({
      title: taskId,
      route: window.location.pathname,
    }),
    tree.applyEvent,
  );

  const events = useMemo(() => ownFlow(thread.events), [thread.events]);
  const { closed } = useAttention();
  const requests = openRequests(sessionID, thread.events, tree.pending, closed);
  const [stopError, setStopError] = useState("");
  const ownSend = useRef(0);

  const timeline = useRef<HTMLDivElement>(null);
  const message = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    // Opened by Ask, whose button is gone: go on typing. A tab keeps its own focus.
    if (!hidden && document.activeElement === document.body) message.current?.focus();
  }, [hidden]);

  useEffect(() => {
    if (timeline.current) timeline.current.scrollTop = timeline.current.scrollHeight;
  }, [thread.messages, events, hidden]);
  const retry = hasUnconfirmedSend(draft);

  const busy =
    draft.delivery?.status === "sending" ||
    thread.turnRunning ||
    (thread.sessionQuery.data === undefined && Boolean(chat.session?.turnRunning));

  const status = requests.length ? `${requests.length} waiting` : busy ? "working" : "";

  useEffect(() => onStatus(status), [onStatus, status]);

  const submit = async () => {
    const attempt = beginChatSend(key);

    if (!attempt) return;
    const { id, submission } = attempt;

    ownSend.current = id;
    setStopError("");
    let delivered = false;
    let failure: unknown;

    try {
      const session = await chat.ensure();

      if (!postChatSend(id)) return;

      const error = await thread.send(
        submission.unconfirmedSessionID || session.id,
        submission,
        target,
      );

      delivered = true;

      if (error) setChatDraftError(key, error.message);
    } catch (cause) {
      failure = cause;
      setChatDraftError(key, cause instanceof Error ? cause.message : String(cause));
    } finally {
      if (ownSend.current === id) ownSend.current = 0;
      settleChatSubmission(submission, delivered, failure);
      endChatSend(id);
    }
  };

  const pressEnter = useEnterToSend(key, sending || thread.isSending, () => void submit());

  const stop = async () => {
    if (ownSend.current && cancelChatSend()) {
      ownSend.current = 0;

      return;
    }

    if (!sessionID) return;
    setStopError("");

    try {
      await interruptAgentSession(sessionID);
    } catch (cause) {
      setStopError(cause instanceof Error ? cause.message : String(cause));
    }
  };

  const inspectSubagent = (node: { id: string }) => {
    if (!sessionID) return;
    const params = new URLSearchParams({ session: sessionID, subagent: node.id });

    window.history.pushState({ subagent: true }, "", `/agent?${params.toString()}`);
    notifyLocationChange();
  };

  return (
    <section className="task-conversation" aria-label="Private task conversation" hidden={hidden}>
      <div className="task-messages" ref={timeline}>
        {!sessionID && (
          <div className="rz-empty-body">
            <p className="rz-empty-title">Nothing said yet</p>
            <p>
              This conversation is yours alone. Ask what a run did, suggest a correction, or say how
              later runs should change.
            </p>
          </div>
        )}
        <Transcript
          messages={thread.messages}
          events={events}
          running={busy}
          onRetry={thread.retry}
          subagents={{
            byTurn: nodesByTurn(tree.nodes, sessionID),
            nodes: tree.nodes,
            onOpen: inspectSubagent,
          }}
        />
        {thread.sessionQuery.error && <p role="alert">{thread.sessionQuery.error.message}</p>}
      </div>
      <AttentionDock
        rootID={sessionID}
        requests={requests}
        nodes={tree.nodes}
        onInspect={inspectSubagent}
      />
      <form
        className="task-reply"
        onSubmit={(event) => {
          event.preventDefault();
          void submit();
        }}
      >
        <div className="task-toolbar">
          <span>About</span>
          <div className="segmented" role="group" aria-label="Reply target">
            {runID && (
              <button type="button" aria-pressed={!future} onClick={() => onChangeTarget(false)}>
                This run · {formatDateTime(run?.startedAt || run?.at) || runID}
              </button>
            )}
            <button type="button" aria-pressed={future} onClick={() => onChangeTarget(true)}>
              Future runs
            </button>
          </div>
          {future ? (
            <p>
              Changes to shared task instructions are proposed for review and take effect only after
              reaching {primary}.
            </p>
          ) : (
            <>
              <button
                type="button"
                className="rz-text-button"
                disabled={!!draft.text}
                onClick={() =>
                  setChatDraftText(key, "Explain this run’s result and any follow-up needed.")
                }
              >
                Ask about this result
              </button>
              {run && (run.changed?.length || run.pr || run.branch || run.landed || run.commit) ? (
                <button
                  type="button"
                  className="rz-text-button"
                  disabled={!!draft.text}
                  onClick={() =>
                    setChatDraftText(key, "Suggest a correction to this run’s changes: ")
                  }
                >
                  Suggest a correction
                </button>
              ) : null}
            </>
          )}
        </div>
        {(stopError || draft.sendError) && <p role="alert">{stopError || draft.sendError}</p>}
        <div className="task-compose">
          <textarea
            ref={message}
            aria-label="Message task"
            placeholder="Message this task privately…"
            value={draft.text}
            onChange={(event) => setChatDraftText(key, event.target.value)}
            onKeyDown={(event) => {
              // 229: Safari ends a composition before the Enter that chose its text.
              const composing = event.nativeEvent.isComposing || event.keyCode === 229;

              if (event.key === "Enter" && !event.shiftKey && !composing) {
                event.preventDefault();
                pressEnter();
              }
            }}
          />
          {busy ? <StopButton onStop={stop} /> : null}
          <button
            className="button button--primary"
            type="submit"
            disabled={!retry && !draft.text.trim()}
          >
            {retry ? "Retry send" : "Send"}
          </button>
        </div>
      </form>
    </section>
  );
}
