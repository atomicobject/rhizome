export {
  answerAgentRequest,
  cancelAgentSubagent,
  createAgentSession,
  deleteAgentSession,
  getAgentEventsUrl,
  getAgentSession,
  getAgentSessionTree,
  getAgentSettings,
  getAgentSkills,
  listAgentSessions,
  interruptAgentSession,
  replyToAgentPageRequest,
  respondToAgentApproval,
  saveAgentSettings,
  stopAllAgentSessions,
} from "./client";

import {
  fetchJSON,
  sendAgentMessage as sendChatMessage,
  type AgentMessageParts as ChatParts,
} from "./client";
import type { AgentSendMessageResponse, TaskRunRef } from "./types";

export type AgentMessageParts = ChatParts & { taskRunRef?: TaskRunRef };

export function uploadAgentAttachment(file: File) {
  return fetchJSON<{ name: string; size: number; path: string }>(
    `/api/agent/attachments?name=${encodeURIComponent(file.name)}`,
    {
      method: "POST",
      headers: { "Content-Type": "application/octet-stream" },
      body: file,
    },
  );
}

export function sendAgentMessage(
  sessionID: string,
  content: string,
  parts: AgentMessageParts = {},
) {
  if (!parts.taskRunRef) return sendChatMessage(sessionID, content, parts);

  return fetchJSON<AgentSendMessageResponse>(
    `/api/agent/sessions/${encodeURIComponent(sessionID)}/messages`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ content, ...parts }),
    },
  );
}

/** Runs the last failed or stopped turn's message again; 409 when there is none to retry. */
export function retryAgentTurn(sessionID: string) {
  return fetchJSON<AgentSendMessageResponse>(
    `/api/agent/sessions/${encodeURIComponent(sessionID)}/retry`,
    { method: "POST" },
  );
}
