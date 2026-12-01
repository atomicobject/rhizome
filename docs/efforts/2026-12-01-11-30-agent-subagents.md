---
type: EffortNote
id: EFF-2026-12-01-11-30
name: Agent subagents
created-at: 2026-12-01T16:30:00Z
status: active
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

- [ ] Structured questions from Claude Code and Codex, and `ask_user` for Antigravity, answered from a question card.
- [ ] Claude Code `parent_tool_use_id` routing and Codex per-thread turn tracking, with live transcripts recaptured.
- [ ] `rhizome_session` MCP bridge with delegation tools, token-derived identity, depth, concurrency, and permission ceilings.
- [ ] Lineage, delivery, and request tables, coalesced parent wake turns, and startup reconciliation.
- [ ] Tree endpoint, subagent updates on the root stream, request answers with first-answer-wins, cancel, Stop all, and archive cascade.
- [ ] Subagent cards, panel, drill-down with breadcrumb and composer, and the root attention dock in both the Agent page and the right-pane Chat.
- [ ] Read-only views of each CLI's own subagents.
- [ ] Required gates, a real-app check with live harnesses, and the subsystem notes updated.

## Plan

0. Contract (orchestrator): harness types (`EventUserInputRequested`, `EventSubagent`, `ParentItemID`, `Questions`, `RespondUserInput`, `SupportsUserInput`, `MCPServer.ToolTimeout`) and this spec's HTTP contract, committed before the branches split.
1. Harness (GPT-6.2 Sol, xhigh): live probes of each CLI's question and subagent frames, Claude Code `AskUserQuestion` and `parent_tool_use_id`, Codex `requestUserInput`, per-thread turns and collab agents, Antigravity's capability flag, tool timeouts, and the harness subsystem note.
2. Chat service and HTTP (GPT-6.2 Sol, xhigh): migration v3, the `rhizome_session` bridge replacing `rhizome_page`, delegation, deliveries, requests, tree and stream, cancel, Stop all, archive cascade, reconciliation, and the e2e fake harness driving the bridge.
3. Web (Claude Opus 5.5, xhigh): question cards, attention dock, subagent cards and panel, drill-down, and direct reply in both surfaces.
4. Integrate, run the gates and the browser suite, check the real app with live harnesses, review with Sol and Neon, then open and merge the pull request with this effort closed.

## Original Intended Delivery

A person asks a chat agent for work that splits well, watches the subagents it starts, opens one to see what it did or to redirect it, answers any of their questions from the root conversation, and receives the combined result without prompting the agent again.

## Actual Delivered

In progress.

## Deviations

None yet.

## Execution Notes

- 2026-12-01 — Plan approval: Drew approved building every phase in chat ("Build it all") with full-send autonomy and Sol and Neon as reviewers. No `plan-approved-by` identity is recorded because the configured current user is unavailable.

## Compounding Follow-ups

None yet.

## Closure Checklist

- [ ] Approved scope delivered or deviations recorded.
- [ ] Independent review completed and accepted findings fixed.
- [ ] Delivery branch and commit recorded.

## Status

Active.
