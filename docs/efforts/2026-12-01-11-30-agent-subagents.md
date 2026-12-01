---
type: EffortNote
id: EFF-2026-12-01-11-30
name: Agent subagents
created-at: 2026-12-01T16:30:00Z
status: complete
summary: Rhizome-owned subagents with live visibility, drill-down, direct reply, and root-level questions and approvals, plus read-only mirrors of each CLI's own subagents.
aliases: [EFF-2026-12-01-11-30]
governing-specs:
  - "[[agent-subagents]]"
  - "[[coding-agent-harness]]"
---

# Agent subagents

## Scope

Deliver [[agent-subagents|SPEC-0142]]. A three-seat council (Opus 5.5 on harness and protocol, GPT-6.2 Sol on orchestration and runtime, Gemini 4 Neon on UX) reviewed Rhizome's harness and chat stack against T3 Code's orchestrator and agreed on Rhizome-owned child sessions as the interactive mechanism, with each CLI's own subagents mirrored read-only. Drew approved building every phase in chat on 2026-12-01 ("Build it all"), and asked for Sol and Neon as reviewers.

## Spec Set (Frozen)

- [[agent-subagents|SPEC-0142]], initial revision dated 2026-12-01, all requirements and US1 through US7.

## Stories In Scope (Frozen)

- [[agent-subagents#^SPEC-0142-US1]]
- [[agent-subagents#^SPEC-0142-US2]]
- [[agent-subagents#^SPEC-0142-US3]]
- [[agent-subagents#^SPEC-0142-US4]]
- [[agent-subagents#^SPEC-0142-US5]]
- [[agent-subagents#^SPEC-0142-US6]]
- [[agent-subagents#^SPEC-0142-US7]]

## Spec Coverage Checklist

- [x] Structured questions from Claude Code and Codex, and `ask_user` for Antigravity, answered from a question card.
- [x] Claude Code `parent_tool_use_id` routing and Codex per-thread turn tracking, with live transcripts recaptured.
- [x] `rhizome_session` MCP bridge with delegation tools, token-derived identity, depth, concurrency, and permission ceilings.
- [x] Lineage, delivery, and request tables, coalesced parent wake turns, and startup reconciliation.
- [x] Tree endpoint, subagent updates on the root stream, request answers with first-answer-wins, cancel, Stop all, and archive cascade.
- [x] Subagent cards, panel, drill-down with breadcrumb and composer, and the root attention dock in both the Agent page and the right-pane Chat.
- [x] Read-only views of each CLI's own subagents.
- [x] Required gates, a real-app check with live harnesses, and the subsystem notes updated.

## Plan

0. Contract (orchestrator): harness types (`EventUserInputRequested`, `EventSubagent`, `ParentItemID`, `Questions`, `RespondUserInput`, `SupportsUserInput`, `MCPServer.ToolTimeout`) and this spec's HTTP contract, committed before the branches split.
1. Harness (GPT-6.2 Sol, xhigh): live probes of each CLI's question and subagent frames, Claude Code `AskUserQuestion` and `parent_tool_use_id`, Codex `requestUserInput`, per-thread turns and collab agents, Antigravity's capability flag, tool timeouts, and the harness subsystem note.
2. Chat service and HTTP (GPT-6.2 Sol, xhigh): migration v3, the `rhizome_session` bridge replacing `rhizome_page`, delegation, deliveries, requests, tree and stream, cancel, Stop all, archive cascade, reconciliation, and the e2e fake harness driving the bridge.
3. Web (Claude Opus 5.5, xhigh): question cards, attention dock, subagent cards and panel, drill-down, and direct reply in both surfaces.
4. Integrate, run the gates and the browser suite, check the real app with live harnesses, review with Sol and Neon, then open and merge the pull request with this effort closed.

## Original Intended Delivery

A person asks a chat agent for work that splits well, watches the subagents it starts, opens one to see what it did or to redirect it, answers any of their questions from the root conversation, and receives the combined result without prompting the agent again.

## Actual Delivered

Delivered on branch `t3/subagent-support` in [#180](https://github.com/atomicobject/rhizome/pull/180).

- **Harness (US1, US7).** Live probes of claude 2.1.333, codex 0.172.0, and agy 1.5.20 were recaptured as golden fixtures.
  - Claude Code routes `AskUserQuestion` through `can_use_tool` in all four permission modes; answers return as `updatedInput.answers`, and a decline is a deny. `SupportsUserInput` is true.
  - Codex exposes `requestUserInput` in default mode once `default_mode_request_user_input` is enabled per thread; answers are `{"answers":{id:{"answers":[...]}}}` and a decline is `{"answers":{}}`. `SupportsUserInput` is true.
  - Antigravity reports `ask_question` and `invoke_subagent` only as tool updates, so `SupportsUserInput` is false and chat offers `ask_user` instead.
  - Claude `parent_tool_use_id` sets `Event.ParentItemID`; Task agents emit `EventSubagent`. Codex tracks turns per thread, so child-thread approvals surface instead of being denied, and only the root's completion ends a turn.
  - Pending questions cancel on turn end, Stop, and transport failure. `MCPServer.ToolTimeout` maps to Codex `tool_timeout_sec` and Claude `MCP_TOOL_TIMEOUT`.
- **Chat service (US2, US5, US6).** Migration v3 adds lineage columns and the turns, delegations, input requests, and deliveries tables.
  - `rzm agent session-mcp` serves `rhizome_session`: `page_text`, `orchestrator_capabilities`, `delegate_task`, `task_status`, `task_cancel`, `task_message`, and `ask_user` when the harness lacks native questions. Caller identity comes only from a per-process token, which reaches the helper through a private file.
  - Delegation enforces depth (default 1, `agent.subagent-max-depth` up to 2), 4 unfinished children per root, offered models, and a permission ceiling that also follows every ancestor's current and running mode.
  - Child results wake the parent at its next idle point in one coalesced turn; a running parent is never interrupted. A send the harness refused returns results to pending; an uncertain one is held for review.
  - Requests from any descendant reach the root with first-answer-wins (409 on conflict). Cancel, Stop all, and archive cascade over the subtree; startup reconciliation fails interrupted turns with "Rhizome restarted" and expires open requests.
- **Web (US3, US4, US5).** Question cards with native radios and selectable text, the attention dock with provenance and Inspect, subagent cards grouped in their turn, the panel (rail, menu, and right-pane strip), drill-down with breadcrumb, delegated brief, and direct reply, and read-only views of each CLI's own subagents. Both the Agent page and the right-pane Chat share one state layer.

## Deviations

- 2026-12-01, routine resolution within the approved plan: two wake-up turns can occur when a second result lands while the parent handles the first. SPEC-0142 forbids interrupting a running parent, so no settling delay was added.
- 2026-12-01, review decisions within the approved plan: a request from a CLI's background agent that arrives after its turn ends is declined instead of kept answerable; `ask_user` rejects secret questions, since its answer returns as stored tool output.

## Execution Notes

- 2026-12-01 — Plan approval: Drew approved building every phase in chat ("Build it all") with full-send autonomy and Sol and Neon as reviewers. No `plan-approved-by` identity is recorded because the configured current user is unavailable.
- 2026-12-01 — The work moved to Drew's Mac mini; the three implementers restarted there from the contract commit (harness and chat service on GPT-6.2 Sol xhigh, web on Claude Opus 5.5 xhigh) and merged without conflicts.
- 2026-12-01 — Integration: Back from a subagent now keeps the root in the URL; the browser journeys were corrected for label focus, one-or-two delivery turns, and the pane's Send readiness. Five journeys passed 25 of 25 repeated runs.
- 2026-12-01 — Gates: `make verify` (build, check-full, web e2e 172 + 93 + 81) and `./scripts/rzm validate` (0 issues) passed at the integrated head; `make check` (web unit 2325/2325) passed after review fixes; `go test -race ./pkg/app/agentchat/...` passed.
- 2026-12-01 — Real-app check on the Mac mini through Tailscale Serve: a Codex root delegated to a Claude Haiku child whose `AskUserQuestion` was answered from the root dock; the result woke the root; a direct reply to the child did not rerun the root; Back returned to the root; two parallel Codex children delivered; a delegation through the token-file bridge returned its result.
- 2026-12-01 — Review loop, 3 rounds with GPT-6.2 Sol (high) and Gemini 4 Neon (high) in parallel. Fixed: permission ceilings under lowered and running ancestors, the bridge token kept out of process arguments, background-agent requests declined instead of left waiting, secret `ask_user` questions rejected, refused wake sends retried, idle native updates, Claude summaries, restart wording, Stop all wakes, native events in the web turn state, stale snapshot overwrites, the running badge, native request labels, delivery matching, and the pane's resize observer. Neon approved; Sol's remaining uncertain-send cases are follow-ups.
- 2026-12-01 — Greptile, rounds 1-5: fixed the hidden approval input (Edit and Write contents), Stop all reaching idle owners, native agents left running after their process ended or a restart, failed completion and answer writes, delivery retries (refused sends, failed starts, retired by Stop all), native request outcomes, scoped native updates, draft cleanup, and live session-list counts. Declined: the depth-2 child limit race and persistent write failures (follow-ups).
- 2026-12-01 — Greptile rounds 6-14 fixed background approvals left open at turn end, the scheduled-task event reader deadlock, delivery retries racing Stop all (per-session stop generation, rechecked where the wake claims), failed subagent link and history reads, native commands split across root turns, and a direct reply's outcome; round 14 gave 5/5 with no comments. Merged `main` (#174-#179) into the branch, resolving the right-pane chat state and client imports. Opened [#180](https://github.com/atomicobject/rhizome/pull/180).

## Compounding Follow-ups

- Requests from a CLI's background agents between turns are declined; bind them to the process if those agents need answers.
- Uncertain wake sends: a Codex reply that fails to decode on a live connection returns results to pending, and a disconnect during MCP reload holds them for review. A driver signal for "prompt written" would settle both. Held deliveries have no recovery control in the UI yet.
- Stop all does not stop a CLI's background agents while their owner is idle.
- The Agent page's stream cursor carries across session switches (pre-existing on main).
- Inactive rows in the Agent session list are nearly invisible (pre-existing on main).
- With `agent.subagent-max-depth: 2`, a grandchild's result can wake its finished parent child after other children took the freed slots, so a root can briefly exceed four unfinished children. Checking capacity when a delivery is claimed would close it.
- A turn-completion write that keeps failing past its transient retries leaves the stored turn active until Rhizome restarts and reconciles it.

## Closure Checklist

- [x] Approved scope delivered or deviations recorded.
- [x] Independent review completed and accepted findings fixed.
- [x] Delivery branch and commit recorded.

## Status

Complete.
