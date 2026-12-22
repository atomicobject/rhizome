---
type: EffortNote
id: "EFF-2026-12-22-10-52"
aliases: ["EFF-2026-12-22-10-52"]
name: "Agent chat transcript, chips, and steering"
created-at: "2026-12-22T15:52:45Z"
status: complete
closed-at: "2026-12-22T16:49:26Z"
summary: "Show every agent chat in one quiet transcript with inline chips, and let a person steer, queue into, and retry a turn from any of them."
governing-specs: ["[[docs/specs/product/in-app-chat|SPEC-0140]]"]
pull-requests: ["#321"]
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

## Spec Coverage Checklist

- [x] US9 folded work between messages: one `Transcript` for the Agent page, the side pane, subagents, and task conversations. Evidence: transcript unit tests, browser tests on two surfaces, captures shown to Drew.
- [x] US9 steering: Claude, Codex, and Antigravity steer; a message the agent cannot take waits and runs next, in order. Evidence: driver and service tests under the race detector, browser tests, and a live Antigravity turn.
- [x] US9 retry from the reply: Evidence: service tests for repeated, stale, and unstarted turns, and a browser test on two surfaces.

## Plan

One `Transcript` draws every chat. The harness gains a `Steerer`, and each driver steers the way T3 Code does: Claude and Codex through their own protocols, Antigravity with a second `session/prompt` in the running turn. A message is stored before it is sent, so one the agent cannot take runs as the next turn.

## Plan Approval

No plan was put to Drew for approval. Drew asked for each part in chat on 2026-12-22 and chose T3 Code's approach for steering.

## Original Intended Delivery

Drew asked for agent chat that is quiet and good to look at, the same in every place it shows, with T3 Code's way of folding work, showing chips, steering, and retrying, and with provider integrations that keep to each provider's terms.

## Actual Delivered

- One transcript everywhere. While the agent works, its latest action is one line between messages. When it is done, the work folds behind how long it took.
- Skills, files, quotes, and page elements are chips in the sentence, in the message box and in sent messages.
- Enter during a turn reaches the agent in that turn. Otherwise the message shows as queued and runs next.
- A failed turn is a reply that says what happened, with its details and Retry.
- Token counts are gone, the tab bar and session rows are plain, and "In sidebar" opens the chat with the sidebar showing.
- The provider comparison with T3 Code, given to Drew in chat, with its small corrections made.

## Execution Notes

- 2026-12-22T15:52:45Z: Effort opened after the work was built. Browser tests found two defects late: Enter did nothing while an earlier message was on its way, and a retried answer showed twice. Both are fixed at `0be0cda9c`.
- 2026-12-22T15:52:45Z: Correction. An early note said Antigravity cannot take a message during a turn. It can from CLI 1.5, and the driver now does this. A live test against 1.6.1 passes.
- 2026-12-22T15:55:00Z: At `0be0cda9c` the web unit tests, lint, type check, Go tests for the touched packages, `make build`, and the chat browser tests pass. Independent reviews are running.

- 2026-12-22T16:49:26Z: Independent reviews by GPT-6.2 Sol, Gemini 4 Neon, and GPT-6.3 Astra found 10, 21, and 8 defects, and Astra's re-check of the fixes found 3 more. Most were timing: two ways to start a turn at once, a failure that arrives before the event that names its turn, a restart, or a window left behind. The fixes are in `7b9b48368`, `1384c1305`, `931228df2`, `52396a0e9`, and `61d6ac154`. The last two were tested but not reviewed again.
- 2026-12-22T16:49:26Z: At `61d6ac154` the web unit tests, lint, type check, Go tests for the touched packages, `make build`, the chat, citation, task, and phone browser tests, and a live Antigravity steer pass.
- 2026-12-22T17:05:44Z: Drew decided that subscriptions stay on the person's own computer and that a hosted Rhizome will use API keys. [[harness]] and the [[coding-agent-harness]] spec record the rule, so the sign-ins need no redesign here.
- 2026-12-22T17:26:27Z: A last Astra review of the unreviewed fixes found 3 timing defects, all around an agent that dies early in a turn: Retry lost its note, a second window kept showing Stop, and a late start event could hold up the retried turn. Each has a test that failed before its fix.
- 2026-12-22T17:38:13Z: Astra's re-check found the late start event still possible when Antigravity rejects a message, and a Stop that a slow database write could lose. The rule is now the same for every agent: a turn that was announced ends with an ordered event or a closed connection. Greptile's four comments are fixed too.
- 2026-12-22T17:47:48Z: Fixed the last review's findings. An unreadable Codex `turn/start` response now ends the turn as a closed transport, because the turn may already have started. Redo cannot restore a file after a message of attachments alone, and a deleted file keeps its number while undo can bring it back.

## Deviations

- Queued messages cannot be edited or cancelled one by one, as T3 Code allows. Stop all cancels them.
- Quotes that are cut and pasted become plain text, because `[1]` may be ordinary prose. The quote itself stays attached. Files keep their chip.
- After a restart, subagent results for a chat with waiting messages wait with them until the person sends again.
- The message box is now CodeMirror, which adds about 103 KB (gzip) to startup.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Owed Checks

- [ ] **Click-through**: In Rhizome Desktop, send, steer, stop, and retry with each agent you use, on the Agent page and in the side pane, in light and dark. #action-item assignee:: [[docs/people/Drew Colthorp]]
- [ ] **Click-through**: Dictate into the message box, and type with an input method such as Japanese, then press Enter. #action-item assignee:: [[docs/people/Drew Colthorp]]
- [ ] **Decision**: Pick the colour of your own messages. They are white with a thin outline now; gray and sand were rejected. #action-item assignee:: [[docs/people/Drew Colthorp]]

## Compounding Follow-ups

- On All notes Home, times in the Changed list wrap to "1…" at 1280 px with the sidebar open. This came with the Ledger views redesign.

## Status

Complete. The owed checks above are Drew's.
