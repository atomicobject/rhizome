import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { queryKeys } from "../../api/queryKeys";
import { ensureTaskChat, getTaskChat, type TaskRunView } from "../../api/tasks";
import type { TaskRunRef, AgentSession } from "../../api/types";
import { AgentTimeline } from "../agent/AgentTimeline";
import { useAgentThread } from "../agent/useAgentThread";
import { hasUnconfirmedSend } from "../chat/chatDraft";
import {
  beginChatSend,
  endChatSend,
  openSidebarTab,
  postChatSend,
  setChatDraftError,
  setChatDraftText,
  settleChatSubmission,
  useChatDraft,
  useChatPane,
  useSidebarSessionIDs,
} from "../chat/chatSession";
import { toggleChat } from "../shellPanes";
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
      openSidebarTab({ sessionID: chat.id, title: chat.title });
      toggleChat(false);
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
        <button type="button" className="task-button" onClick={open} disabled={opening}>
          {session && sidebar.has(session.id) ? "In sidebar" : "Open in sidebar"}
        </button>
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
}: {
  future: boolean;
  onChangeTarget: (future: boolean) => void;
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

  const thread = useAgentThread(chat.session?.id ?? "", () => ({
    title: taskId,
    route: window.location.pathname,
  }));

  const timeline = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (timeline.current) timeline.current.scrollTop = timeline.current.scrollHeight;
  }, [thread.messages, thread.events]);
  const retry = hasUnconfirmedSend(draft);

  const busy =
    sending ||
    thread.isSending ||
    thread.turnRunning ||
    (thread.sessionQuery.data === undefined && Boolean(chat.session?.turnRunning));

  const submit = async () => {
    if (busy) return;
    const attempt = beginChatSend(key);

    if (!attempt) return;
    const { id, submission } = attempt;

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
      settleChatSubmission(submission, delivered, failure);
      endChatSend(id);
    }
  };

  return (
    <section className="task-conversation" aria-label="Private task conversation">
      <div className="task-messages" ref={timeline}>
        <h3>Private conversation</h3>
        <AgentTimeline messages={thread.messages} events={thread.events} />
        {thread.sessionQuery.error && <p role="alert">{thread.sessionQuery.error.message}</p>}
      </div>
      <form
        className="task-reply"
        onSubmit={(event) => {
          event.preventDefault();
          void submit();
        }}
      >
        <div className="task-toolbar" role="group" aria-label="Reply target">
          <span>Reply target</span>
          {runID && (
            <button type="button" aria-pressed={!future} onClick={() => onChangeTarget(false)}>
              This run · {formatDateTime(run?.startedAt || run?.at) || runID}
            </button>
          )}
          <button type="button" aria-pressed={future} onClick={() => onChangeTarget(true)}>
            Future runs (instructions)
          </button>
        </div>
        {future ? (
          <p>
            Changes to shared task instructions are proposed for review and take effect only after
            reaching {primary}.
          </p>
        ) : (
          <div className="task-toolbar">
            <button
              type="button"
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
                disabled={!!draft.text}
                onClick={() =>
                  setChatDraftText(key, "Suggest a correction to this run’s changes: ")
                }
              >
                Suggest a correction
              </button>
            ) : null}
          </div>
        )}
        {draft.sendError && <p role="alert">{draft.sendError}</p>}
        <div className="task-compose">
          <textarea
            aria-label="Message task"
            placeholder="Message this task privately…"
            value={draft.text}
            onChange={(event) => setChatDraftText(key, event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
                event.preventDefault();
                void submit();
              }
            }}
          />
          <button
            className="task-button task-button--primary"
            type="submit"
            disabled={busy || (!retry && !draft.text.trim())}
          >
            {retry ? "Retry send" : "Send"}
          </button>
        </div>
      </form>
    </section>
  );
}
