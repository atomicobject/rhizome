import type { AgentSession } from "../../api/types";
import { useSidebarSessionIDs } from "../chat/chatSession";
import { runPeriod } from "../tasks/taskFormat";
import { sessionAgent, sessionTitle, subagentSummary } from "./AgentSessions";

/** The sidebar keeps the chats at hand; the Chats page has every one. */
const RECENT = 30;

/** "4:05 PM" today, "Yesterday 4:05 PM", then the date with it. */
function lastUsed({ updatedAt }: AgentSession) {
  const { period, time } = runPeriod(updatedAt);

  return period === "Yesterday" ? `Yesterday ${time}` : time;
}

type Props = {
  sessions: AgentSession[];
  selectedID: string;
  /** The page shows every chat, so no one of them is open. */
  listing: boolean;
  loading: boolean;
  error: boolean;
  deleteConfirmID: string;
  onSelect: (id: string) => void;
  onShowAll: () => void;
  onNew: () => void;
  onOpenDraft?: () => void;
  onDelete: (id: string) => void;
  onRetry: () => void;
};

export function AgentSessionRail({
  sessions,
  selectedID,
  listing,
  loading,
  error,
  deleteConfirmID,
  onSelect,
  onShowAll,
  onNew,
  onOpenDraft,
  onDelete,
  onRetry,
}: Props) {
  const sidebar = useSidebarSessionIDs();
  // An older chat stays in the list while it is open.
  const recent = sessions.filter(({ id }, index) => index < RECENT || id === selectedID);

  return (
    <aside className="agent-workspace__rail" aria-label="Agent sessions">
      <div className="agent-workspace__rail-head">
        <h1>Agent</h1>
        <button type="button" className="button" onClick={onNew}>
          New chat
        </button>
      </div>
      <div className="agent-session-list">
        <button
          type="button"
          className="sidebar-nav__row"
          aria-current={listing ? "page" : undefined}
          onClick={onShowAll}
        >
          <span className="sidebar-nav__name">All chats</span>
          {!loading && !error && (
            <span className="sidebar-nav__aside">{sessions.length.toLocaleString("en-US")}</span>
          )}
        </button>
        {onOpenDraft && (
          <div className="agent-session">
            <button type="button" className="agent-session__open" onClick={onOpenDraft}>
              Open unsent draft
            </button>
          </div>
        )}
        {loading ? (
          <p className="agent-muted" role="status">
            Loading chats…
          </p>
        ) : error ? (
          <p className="agent-error" role="alert">
            Could not load chats.{" "}
            <button type="button" onClick={onRetry}>
              Retry
            </button>
          </p>
        ) : sessions.length === 0 ? (
          <p className="agent-muted">No chats yet.</p>
        ) : (
          recent.map((session) => {
            const badge = subagentSummary(session);

            return (
              <div
                key={session.id}
                className={session.id === selectedID ? "agent-session is-active" : "agent-session"}
              >
                <button
                  type="button"
                  className="agent-session__open"
                  aria-label={`${sessionTitle(session)} ${sessionAgent(session)} ${lastUsed(session)}${badge ? `, subagents ${badge}` : ""}`}
                  aria-description={sidebar.has(session.id) ? "In sidebar" : undefined}
                  onClick={() => onSelect(session.id)}
                >
                  <span>{sessionTitle(session)}</span>
                  <small>
                    {sessionAgent(session)} {lastUsed(session)}
                    {sidebar.has(session.id) ? (
                      <span className="agent-session__sidebar">In sidebar</span>
                    ) : null}
                    {badge ? <span className="agent-session__badge">{badge}</span> : null}
                  </small>
                </button>
                <button
                  type="button"
                  className={
                    deleteConfirmID === session.id
                      ? "agent-session__delete is-confirming"
                      : "agent-session__delete"
                  }
                  aria-label={
                    deleteConfirmID === session.id
                      ? `Confirm delete ${sessionTitle(session)}`
                      : `Delete ${sessionTitle(session)}`
                  }
                  onClick={(event) => {
                    event.stopPropagation();
                    onDelete(session.id);
                  }}
                >
                  {deleteConfirmID === session.id ? (
                    "Confirm"
                  ) : (
                    <svg aria-hidden="true" viewBox="0 0 24 24" focusable="false">
                      <path d="M9 3h6l1 2h4v2H4V5h4l1-2Z" />
                      <path d="M6 9h12l-1 12H7L6 9Zm4 2v8h2v-8h-2Zm4 0v8h2v-8h-2Z" />
                    </svg>
                  )}
                </button>
              </div>
            );
          })
        )}
      </div>
    </aside>
  );
}
