---
type: ProductSpec
id: SPEC-0142
summary: Chat agents delegate work to Rhizome-owned subagents the person can watch, open, and answer, see the CLI's own subagents read-only, and ask structured questions that surface at the root conversation.
spec-status: active
last-updated: 2026-12-22
aliases: [SPEC-0142]
---

# Agent subagents

## Summary

A chat in Rhizome ([[in-app-chat|SPEC-0140]]) runs one coding agent through the harness ([[coding-agent-harness|SPEC-0101]]). Agents increasingly split work across subagents, and today Rhizome hides that work: Claude Code's own Task subagents land in the root transcript, Codex child-thread approvals are denied, and structured questions from either CLI are dropped.

This spec makes subagents first class. The chat agent gets a `delegate_task` tool that starts a Rhizome-owned child chat on any enabled agent. The person sees each subagent's progress in the conversation that started it, can open its full transcript, reply to it, or stop it, and answers any subagent's question or approval from the root conversation. Subagents a CLI runs on its own appear read-only.

## Goals

- Let a chat agent delegate bounded work to another agent, on the same or a different harness, and receive the result without polling.
- Show what each subagent is doing while it runs, and keep finished ones findable.
- Open any subagent's full history, reply to it, and stop it.
- Answer structured questions and approvals from any subagent in the root conversation.
- Mirror a CLI's own subagents read-only instead of mixing them into the root transcript.

## Non-Goals

- Managed Git worktrees for parallel write-capable subagents. Children share the vault checkout; worktree isolation is a follow-up.
- Nesting deeper than two levels.
- Replying to a CLI's own subagents. Their CLI owns them.

## User Stories

### US1 - Questions reach the person

- id:: ^SPEC-0142-US1
- summary:: When an agent asks a structured question, the person answers it in a card above the composer, and the answer reaches the agent.
- status:: ready

#### Acceptance Criteria

- Claude Code's `AskUserQuestion` and Codex's `requestUserInput` become a question card with each question's header, text, options with descriptions, single or multiple choice, and an Other text box when the CLI allows free text. Answering sends the chosen labels or text back to the CLI; Claude Code receives them as `answers` on the tool input.
- An agent whose CLI has no structured question channel (Antigravity) gets an `ask_user` tool with the same card. No agent sees two ways to ask.
- Option labels and descriptions are selectable text, rendered with native radio and checkbox inputs.
- A question withdrawn by the CLI, or left when its turn ends or its process stops, closes as cancelled everywhere it shows.
- A secret answer is sent to the agent and never stored in the transcript.

### US2 - Delegate to a subagent

- id:: ^SPEC-0142-US2
- summary:: The chat agent calls `delegate_task` to start a child chat on any enabled agent and is woken with its result.
- status:: ready

#### Acceptance Criteria

- Every chat agent gets a `rhizome_session` MCP server with `orchestrator_capabilities`, `delegate_task`, `task_status`, `task_cancel`, `task_message`, `page_text`, `inspect_element`, `ontology_query`, and, when needed, `ask_user`. All are pre-approved. The server authenticates with a random per-process token, and the service derives the caller, its depth, and its permission ceiling from the token alone.
- `orchestrator_capabilities` lists each enabled, ready agent with its models and efforts, the caller's depth and remaining nesting, and the concurrency limit.
- `delegate_task` takes a task, and optionally a title, agent, model, effort, and client request id. It returns at once with the task id, the child session id, and its status. A repeated client request id returns the first task. The child starts on the named agent, or the caller's agent, with the chosen or configured model.
- A child never runs with more permission than its parent: it runs at the lower of the parent's permission mode and the mode configured for its own agent, and full access only under a full-access parent.
- Nesting defaults to one level, so a root's children cannot delegate, and can be configured to two. At most four unfinished children run per root. A call over either limit fails with a reason the agent can act on.
- When a child's turn ends, its final reply is recorded as the task's result. At the parent's next idle moment the service starts one parent turn that delivers every result that arrived, so the parent never polls. A running parent turn is never interrupted. `task_status` still reports state on demand.
- `task_cancel` stops a child; `task_message` sends a running or finished child a follow-up turn.

### US3 - Watch subagents in the conversation

- id:: ^SPEC-0142-US3
- summary:: Each subagent shows as a live card in the turn that started it, with a panel listing current and earlier subagents.
- status:: ready

#### Acceptance Criteria

- A card sits in the turn that delegated it, with status, title, agent and model, elapsed time, tool count, and its latest activity line while it runs. Parallel delegations group as one block ("3 subagents · 1 running, 2 done").
- A panel lists current and active subagents (every running or waiting one, and every one from the latest turn even once finished) above earlier ones, collapsed. On the Agent page it is a right rail on wide windows and a menu on narrow ones; in the right-pane Chat it is a compact strip that expands in place. With no subagents it does not appear.
- The session list shows only root conversations, with running and waiting counts.

### US4 - Open, reply to, and stop a subagent

- id:: ^SPEC-0142-US4
- summary:: Clicking a subagent opens its full transcript in place, with a breadcrumb back, its brief, and a composer.
- status:: ready

#### Acceptance Criteria

- The Agent page shows a subagent at `/agent?session=<root>&subagent=<child>`; Back returns to the root. The right-pane Chat keeps the open subagent and a draft per session.
- The subagent view shows a breadcrumb (root, then child), its agent, model, and status, a Stop button while it runs, its delegated brief in a collapsible block, and its transcript.
- A message to a finished subagent starts a new turn on its transcript and does not rerun the parent. A message to a running one goes into its turn, as in any chat ([[in-app-chat#^SPEC-0140-US9]]).
- A CLI's own subagent shows read-only, labelled as managed by its CLI.

### US5 - Answer any subagent from the root

- id:: ^SPEC-0142-US5
- summary:: Approvals and questions from every subagent appear above the root composer, labelled with the subagent, and can be answered there or in the subagent.
- status:: ready

#### Acceptance Criteria

- The root conversation's attention dock lists open approvals and questions from the root and every subagent, oldest first, one at a time with a "1 of N" stepper, each labelled with its subagent and an Inspect link that opens it without losing a draft answer.
- The first answer wins: a second answer from another window or view gets a conflict and the card closes.
- A request whose subagent ends, is stopped, or loses its process closes everywhere.

### US6 - Stop and archive

- id:: ^SPEC-0142-US6
- summary:: Stop ends the current turn only; Stop all also stops every subagent; archiving a root archives its subagents.
- status:: ready

#### Acceptance Criteria

- Stop on the root ends the root's turn and leaves subagents running. Stop all stops the root and every running subagent, and nothing in that branch starts again on its own: results that arrive afterward wait until a person or a parent starts a turn there.
- Archiving a root archives every descendant and stops their processes.
- After Rhizome restarts, subagents that were running show as failed ("Rhizome restarted"), their open requests close, and their parent still receives the outcome.

### US7 - See a CLI's own subagents

- id:: ^SPEC-0142-US7
- summary:: Claude Code Task subagents and Codex collab agents show as read-only subagents instead of mixing into the root transcript.
- status:: ready

#### Acceptance Criteria

- Claude Code events with a `parent_tool_use_id` belong to that Task subagent; Codex items on a child thread belong to that collab agent. Neither adds text to the root's reply.
- A Codex child thread's approvals are answered against the child thread's own turn, not denied as stale.
- Each native subagent shows in the panel and as a card, and opens to a read-only transcript of its events.

## Requirements

- Children are ordinary harness sessions the chat service starts; the MCP helper never starts a process. Each child has its own process tree and token.
- Lineage, deliveries, and open requests live in the chat database so a restart can reconcile them.
- A root conversation opens at most two event streams: its own, which also carries lightweight subagent updates, and the open subagent's.
- Subagent updates on the root stream carry status and one activity line, never a child's text deltas or tool output.

## Contract

The HTTP and event shapes below are the integration contract between the chat service and the web client.

### Session fields

`Session` adds `parentSessionId`, `rootSessionId` (its own id for a root), `depth` (0 for a root), `role` (`root` or `subagent`), `permissionMode`, and for roots `subagents: {total, active, waiting}`. `GET /api/agent/sessions` lists roots only.

### Tree

`GET /api/agent/sessions/{rootId}/tree` returns `{ root: Session, nodes: SubagentNode[], pending: InputRequest[], cursor: number }`, read in one transaction; `cursor` is the root stream's last event id.

`SubagentNode`: `id` (task id; `native:<sessionId>:<itemId>` for a CLI's own), `sessionId` (child session, or the owning session for native), `parentSessionId`, `parentTurnId`, `depth`, `origin` (`delegated` or `native`), `title`, `task`, `harness`, `model`, `status` (`queued`, `running`, `waiting`, `idle`, `completed`, `failed`, `cancelled`), `summary`, `activity`, `toolCount`, `pendingCount`, `failure`, `createdAt`, `updatedAt`, `completedAt`.

`InputRequest`: `id` (request id), `sessionId` (owner), `rootSessionId`, `kind` (`approval` or `question`), `source` (`harness` or `mcp`), `status` (`pending`, `answered`, `declined`, `cancelled`, `expired`), `title` (subagent title, empty for the root), `event` (the original `approval-requested` or `user-input-requested` event), `createdAt`.

### Events

`Event.result` adds `parentItemId` and `questions`. New event types:

- `user-input-requested`: a question; `result.requestId`, `result.questions`, `result.phase` (`started`, `cancelled`).
- `user-input-answered`: `result.requestId`, `result.status` (`answered` or `declined`).
- `subagent`: a CLI's own subagent; `result.itemId`, `result.phase`, `result.name`, `content`.
- `subagent-updated`: on an ancestor's stream; `subagent` holds the `SubagentNode`.
- `descendant-request`: on an ancestor's stream; `request` holds the `InputRequest`.
- `descendant-request-resolved`: on an ancestor's stream; `request` holds it with its final status.

Messages gain roles `delegation` (a child's brief, first message) and `delivery` (results delivered to a parent).

### Actions

- `POST /api/agent/sessions/{ownerId}/requests/{requestId}` with `{decision}` for an approval or `{answers: [{questionId, answers}]}` or `{decision: "deny"}` for a question. `409` when already answered.
- `POST /api/agent/sessions/{rootId}/subagents/{taskId}/cancel` stops one subagent.
- `POST /api/agent/sessions/{rootId}/stop-all` stops the root turn and every running subagent.
- `POST /api/agent/sessions/{id}/interrupt` stays turn-only.
- `POST /api/agent/sessions/{childId}/messages` replies to a subagent. While it runs, the message is steered into its turn or waits for the next one.
- `POST /api/agent/sessions/{id}/retry` runs the last failed or stopped turn's message again. `409` while a turn runs or messages wait, when the last turn did not fail, or when the optional `{turnId}` names an earlier turn.
- `POST /api/agent/sessions/{id}/bridge` is the MCP helper's loopback endpoint, authenticated by bearer token: `{tool, arguments}` returns `{text}` or `{error}`.
