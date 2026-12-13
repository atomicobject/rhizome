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
