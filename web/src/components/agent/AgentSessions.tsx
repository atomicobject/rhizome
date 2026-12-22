import { useQuery } from "@tanstack/react-query";
import { ArrowUpRight, PanelRight, Plus, Trash2 } from "lucide-react";
import { useState } from "react";

import { getAgentSession } from "../../api/internalAgentClient";
import { queryKeys } from "../../api/queryKeys";
import type { AgentMessage, AgentSession } from "../../api/types";
import { openSidebarTab, useSidebarSessionIDs } from "../chat/chatSession";
import { ConfiguredViewFind } from "../ConfiguredViewFind";
import { HeaderTool, ViewHeader } from "../ConfiguredViewHeader";
import {
  Answer,
  Band,
  Empty,
  Leaf,
  LeafAction,
  Ledger,
  type LedgerProps,
  Row,
  RowAction,
  Section,
  sectionStatus,
  useLedgerSelection,
} from "../ledger";
import { AssistantMarkdown } from "../markdown/AssistantMarkdown";
import { toggleChat } from "../shellPanes";
import { TaskMark } from "../tasks/TaskActions";
import { formatAgo, formatFullDateTime, runPeriod } from "../tasks/taskFormat";
import { HARNESS_LABELS, PERMISSION_MODES } from "./chatAgent";

export const SESSIONS_PATH = "/agent/sessions";

export const sessionTitle = (session: AgentSession) => session.title || "New chat";

export const sessionAgent = (session: AgentSession) =>
  session.harness ? HARNESS_LABELS[session.harness] : "Earlier chat";

/** A chat's running and waiting subagents, quietly: "2 running, 1 waiting". */
export function subagentSummary({ subagents }: AgentSession) {
  // The rollup counts queued and running as active, apart from waiting.
  const { active: running = 0, waiting = 0 } = subagents ?? {};

  return [running ? `${running} running` : "", waiting ? `${waiting} waiting` : ""]
    .filter(Boolean)
    .join(", ");
}

export const isWaiting = (session: AgentSession) => (session.subagents?.waiting ?? 0) > 0;

export const isWorking = (session: AgentSession) =>
  Boolean(session.turnRunning) || (session.subagents?.active ?? 0) > 0;

/** Chats that wait for you, then the ones at work, then the rest by when they were last used. */
export function sessionBands(sessions: readonly AgentSession[]) {
  const bands = new Map<string, AgentSession[]>([
    ["Waiting for an answer", []],
    ["Working", []],
  ]);

  const recent = [...sessions].sort((left, right) => right.updatedAt.localeCompare(left.updatedAt));

  for (const session of recent) {
    const band = isWaiting(session)
      ? "Waiting for an answer"
      : isWorking(session)
        ? "Working"
        : runPeriod(session.updatedAt).period;

    bands.set(band, [...(bands.get(band) ?? []), session]);
  }

  return [...bands].flatMap(([title, listed]) => (listed.length ? [{ title, listed }] : []));
}

/** The last thing you asked, and what came back after it. */
export function lastExchange(messages: readonly AgentMessage[]) {
  const talk = messages.filter(({ role }) => role === "user" || role === "assistant");
  const last = talk.at(-1);

  return {
    count: talk.length,
    asked: talk.filter(({ role }) => role === "user").at(-1),
    reply: last?.role === "assistant" ? last : undefined,
  };
}

function SessionMark({ session }: { session: AgentSession }) {
  if (isWaiting(session)) return <TaskMark tone="warning" label="Waiting for an answer" />;

  return isWorking(session) ? <TaskMark tone="progress" label="Working" /> : null;
}

function openInSidebar(session: AgentSession) {
  openSidebarTab({ sessionID: session.id, title: session.title });
  toggleChat(false);
}

function SessionLeaf({
  session,
  onOpen,
  onDelete,
}: {
  session: AgentSession;
  onOpen: (options: { beside: boolean }) => void;
  onDelete: () => void;
}) {
  const [deleting, setDeleting] = useState(false);
  const sidebar = useSidebarSessionIDs();

  const query = useQuery({
    queryKey: queryKeys.agent.session(session.id),
    queryFn: ({ signal }) => getAgentSession(session.id, { signal }),
  });

  const { count, asked, reply } = lastExchange(query.data?.messages ?? []);
  const total = session.subagents?.total ?? 0;
  const title = sessionTitle(session);

  return (
    <Leaf
      className="agent-leaf"
      what="this chat"
      kind={sessionAgent(session)}
      aside={
        <span title={formatFullDateTime(session.updatedAt)}>{formatAgo(session.updatedAt)}</span>
      }
      title={title}
      sentence
      status={query.data ? undefined : sectionStatus(query)}
      partial={query.data && query.error && "This chat could not be refreshed."}
      onRetry={() => void query.refetch()}
      facts={[
        { label: "Started", value: formatFullDateTime(session.createdAt) },
        { label: "Messages", value: count.toLocaleString("en-US") },
        { label: "Model", value: session.model },
        {
          label: "Permissions",
          value: PERMISSION_MODES.find(({ mode }) => mode === session.permissionMode)?.label,
        },
        {
          label: "Subagents",
          value:
            total > 0 && [`${total} in all`, subagentSummary(session)].filter(Boolean).join(": "),
        },
        {
          label: "History",
          value: session.readOnly && "Read only, from before chats ran in an agent of their own",
        },
      ]}
      actions={
        deleting ? (
          <span role="group" aria-label="Delete this chat" className="leaf-choice">
            <span>Delete this chat and its messages?</span>
            <LeafAction onClick={onDelete}>Delete</LeafAction>
            <LeafAction onClick={() => setDeleting(false)}>Keep</LeafAction>
          </span>
        ) : (
          <>
            <LeafAction
              icon={<ArrowUpRight />}
              shortcut="Enter"
              href={`/agent?session=${encodeURIComponent(session.id)}`}
              onOpen={onOpen}
            >
              Open chat
            </LeafAction>
            <LeafAction
              icon={<PanelRight />}
              title="Keep this chat in the right sidebar of every page"
              disabled={sidebar.has(session.id)}
              onClick={() => openInSidebar(session)}
            >
              {sidebar.has(session.id) ? "In sidebar" : "Open in sidebar"}
            </LeafAction>
            <LeafAction end icon={<Trash2 />} onClick={() => setDeleting(true)}>
              Delete…
            </LeafAction>
          </>
        )
      }
    >
      {/* The title is the first message, so a short chat would only repeat it. */}
      {asked && asked.content.trim() !== title && (
        <Section title="Last asked">
          <p className="agent-leaf__asked">{asked.content}</p>
        </Section>
      )}
      <Section
        title="Last answer"
        empty={
          !reply &&
          (isWorking(session)
            ? "The agent is still working on it."
            : count
              ? "The agent has not answered yet."
              : "Nothing has been asked in this chat yet.")
        }
      >
        {reply && (
          <div className="task-prose">
            <AssistantMarkdown>{reply.content}</AssistantMarkdown>
          </div>
        )}
      </Section>
    </Leaf>
  );
}

const COLUMNS = [
  { label: "Chat" },
  { label: "Subagents", width: "minmax(110px, 0.3fr)", narrow: "hide" as const },
  { label: "Agent", width: "minmax(96px, 0.24fr)", narrow: "hide" as const },
  { label: "Last used", width: "120px", align: "end" as const },
];

const chats = (count: number) => (count === 1 ? "chat" : "chats");

/** Every chat in the project, newest first, with the open one beside the list. */
export function AgentSessions({
  sessions,
  open,
  status,
  partial,
  onRetry,
  onSelect,
  onOpen,
  onNew,
  onDelete,
}: {
  sessions: readonly AgentSession[];
  open?: string;
  onSelect: (id: string | undefined, options: { replace: boolean }) => void;
  onOpen: (id: string, options: { beside: boolean }) => void;
  onNew: () => void;
  onDelete: (id: string) => void;
} & Pick<LedgerProps, "status" | "partial" | "onRetry">) {
  const [text, setText] = useState("");
  const sidebar = useSidebarSessionIDs();
  const needle = text.trim().toLowerCase();

  const found = needle
    ? sessions.filter((session) =>
        `${sessionTitle(session)} ${sessionAgent(session)}`.toLowerCase().includes(needle),
      )
    : sessions;

  const bands = sessionBands(found);
  const waiting = sessions.filter(isWaiting).length;
  const working = sessions.filter((session) => !isWaiting(session) && isWorking(session)).length;

  const selection = useLedgerSelection({
    ids: bands.flatMap(({ listed }) => listed.map(({ id }) => id)),
    value: open ?? null,
    onChange: (id, options) => onSelect(id ?? undefined, options),
  });

  const selected = found.find(({ id }) => id === selection.selected);

  return (
    <>
      <ViewHeader
        title="Chats"
        count={status ? undefined : sessions.length.toLocaleString("en-US")}
        about="Every chat with your coding agents in this project. Chats a scheduled task started are on that task's page."
        tools={
          <>
            <ConfiguredViewFind active value={text} onChange={setText} />
            <HeaderTool
              icon={<Plus size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
              label="New chat"
              onClick={onNew}
            />
          </>
        }
      />
      <Ledger
        label="Chats"
        what="chats"
        columns={COLUMNS}
        status={status}
        partial={partial}
        onRetry={onRetry}
        selection={selection}
        answer={
          (waiting > 0 || working > 0) && (
            <Answer
              verdict={
                waiting > 0
                  ? `${waiting} ${chats(waiting)} ${waiting === 1 ? "waits" : "wait"} for an answer.`
                  : `${working} ${chats(working)} at work.`
              }
            >
              {waiting > 0 &&
                working > 0 &&
                `${working} more ${working === 1 ? "is" : "are"} at work.`}
            </Answer>
          )
        }
        leaf={
          selected && (
            <SessionLeaf
              key={selected.id}
              session={selected}
              onOpen={(options) => onOpen(selected.id, options)}
              onDelete={() => onDelete(selected.id)}
            />
          )
        }
      >
        {found.length === 0 &&
          (needle ? (
            <Empty title={`No chat matches “${text.trim()}”`}>
              Find looks at titles and agents, not at what was said.
            </Empty>
          ) : (
            <Empty title="No chats yet">
              Ask your coding agent about this project. It can read the notes and the code, and its
              chats are kept here.
            </Empty>
          ))}
        {bands.map(({ title, listed }) => [
          <Band key={title} title={title} count={listed.length.toLocaleString("en-US")} />,
          ...listed.map((session) => (
            <Row
              key={session.id}
              id={session.id}
              mark={<SessionMark session={session} />}
              title={sessionTitle(session)}
              href={`/agent?session=${encodeURIComponent(session.id)}`}
              onOpen={(options) => onOpen(session.id, options)}
              actions={
                !sidebar.has(session.id) && (
                  <RowAction
                    icon={<PanelRight />}
                    label="Open in sidebar"
                    onClick={() => openInSidebar(session)}
                  />
                )
              }
            >
              {subagentSummary(session)}
              {sessionAgent(session)}
              <time dateTime={session.updatedAt}>{runPeriod(session.updatedAt).time}</time>
            </Row>
          )),
        ])}
      </Ledger>
    </>
  );
}
