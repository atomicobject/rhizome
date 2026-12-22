---
type: EffortNote
id: "EFF-2026-12-22-10-52"
aliases: ["EFF-2026-12-22-10-52"]
name: "Agent chat transcript, chips, and steering"
created-at: "2026-12-22T15:52:45Z"
status: active
summary: "Show every agent chat in one quiet transcript with inline chips, and let a person steer, queue into, and retry a turn from any of them."
governing-specs: ["[[docs/specs/product/in-app-chat|SPEC-0140]]"]
---

# Agent chat transcript, chips, and steering

## Scope

The Agent page, the side pane, a subagent, and a task conversation show one transcript, modelled on T3 Code. Skills, files, and citations are chips inside the sentence. A message sent while a turn runs reaches the agent in that turn, or waits and runs next. A failed turn is a reply with Retry.

The work also compares the Claude, Codex, and Antigravity integrations with T3 Code and with each provider's published terms, and makes the small corrections that comparison found.

Out of scope: a redesign of any provider integration, editing or cancelling a queued message, and a setting that queues instead of steering.

This record is retroactive. The work started on 2026-12-22 as a visual fix and crossed the effort boundary when steering and retry changed the harness contract and the HTTP API.

## Spec Set (Frozen)

- [[docs/specs/product/in-app-chat|SPEC-0140]] (US9 added 2026-12-22)

## Stories In Scope (Frozen)

- [[docs/specs/product/in-app-chat#^SPEC-0140-US9|SPEC-0140-US9]]: Read what the agent says with its work folded between messages, send into a running turn, and retry a failed one from the reply itself.

## Plan

One `Transcript` draws every chat. The harness gains a `Steerer`, and each driver steers the way T3 Code does: Claude and Codex through their own protocols, Antigravity with a second `session/prompt` in the running turn. A message is stored before it is sent, so one the agent cannot take runs as the next turn.

## Plan Approval

No plan was put to Drew for approval. Drew asked for each part in chat on 2026-12-22 and chose T3 Code's approach for steering.

## Execution Notes

- 2026-12-22T15:52:45Z: Effort opened after the work was built. Browser tests found two defects late: Enter did nothing while an earlier message was on its way, and a retried answer showed twice. Both are fixed at `0be0cda9c`.
- 2026-12-22T15:52:45Z: Correction. An early note said Antigravity cannot take a message during a turn. It can from CLI 1.5, and the driver now does this. A live test against 1.6.1 passes.
- 2026-12-22T15:55:00Z: At `0be0cda9c` the web unit tests, lint, type check, Go tests for the touched packages, `make build`, and the chat browser tests pass. Independent reviews are running.

## Status

Built. Independent review and closure remain.
