---
type: EffortNote
id: "EFF-2026-12-13-17-29"
aliases: ["EFF-2026-12-13-17-29"]
name: "Chat file attachments"
created-at: "2026-12-13T22:29:15Z"
status: complete
plan-approved-by: "Drew Colthorp"
summary: "Drop, paste, or pick files in either chat composer; Rhizome stores them under .rhizome/agent/attachments and sends them to the agent as file citations."
governing-specs: ["[[docs/specs/product/in-app-chat|SPEC-0140]]"]
closed-at: "2026-12-13T23:03:49Z"
pull-requests: ["#251"]
---

# Chat file attachments

## Scope

A person attaches files to a chat message the way T3 Code does: drop, paste, or the paperclip button, with an inline chip per file. The agent gets each file's vault-relative path and reads it with its own tools, so "ingest these" in a KB chat works through the KB skill's normal ingest flow. Out of scope (SPEC-0140 Non-Goals): native image/document blocks, text extraction, and removing uploads with their chat.

## Plan Approval

- Drew Colthorp, 2026-12-13, "full stop" (`docs/engineering/review-and-approval.md`, Authorization modes): "I should be able to attach files to rhizome. I like the way t3 code does this, and probably we can take inspiration from their implementation. For example, if I'm chatting in a kb I should be able to drop in files and tell it to ingest them. Astra workers, Neon for review, /full-stop". Covers Plan Revision 1 below. Merging stays with Drew.

## Spec Set (Frozen)

- [[docs/specs/product/in-app-chat|SPEC-0140]] (last updated 2026-12-13)

## Stories In Scope (Frozen)

- [[docs/specs/product/in-app-chat#^SPEC-0140-US8|SPEC-0140-US8]]: A person drops, pastes, or picks files in either chat composer and the agent receives them as readable files, so they can ask it to read, summarize, or ingest them.

## Spec Coverage Checklist

| Obligation (SPEC-0140-US8) | Batch | Evidence |
| --- | --- | --- |
| Drop, paste, paperclip in both composers; chip and inline reference | B2 | Vitest on the draft/upload logic; browser run with a real drop and paste |
| File is a `file` citation; remove, send, failure, recovery as for a quote; transcript shows names | B1, B2 | Go validation tests; Vitest draft tests; browser transcript |
| Uploads under `.rhizome/agent/attachments/`; prompt names path and copy instruction | B1 | Go handler and `turnText` tests |
| Missing file refused with the named message; read-only vault refuses upload | B1 | Go tests |
| 50 MiB cap; path must name an existing upload | B1 | Go tests |

## Plan

Plan Revision 1.

Gap: the composer only carries citations captured from pages (`quote`, `element`). T3 Code stores uploads server-side and appends `Attached <type> "<name>": "<path>"` to the provider prompt (`apps/server/src/provider/userInputAttachments.ts`); Rhizome does the same with its existing citation pipeline, so storage (`citations_json`), numbering, inline mentions, drafts, retry, and transcript rendering are reused.

Contracts fixed by this plan:

- `POST /api/agent/attachments?name=<file name>` with the raw file as the body. It writes `<vault>/.rhizome/agent/attachments/<random id>/<sanitized base name>` and returns `{"name","size","path"}`, `path` vault-relative with `/`. 413 over 50 MiB, 403 in a read-only vault, 400 for an empty or invalid name.
- A file citation: `kind: "file"`, `label` = file name, `text` empty, no `inspection`, `source = {kind: "file", title: <file name>, path: <returned path>}`. Validation requires the path under `.rhizome/agent/attachments/`; `Submit` refuses a missing file with `Attachment <name> is no longer available. Attach it again.`
- `citationsBlock` gives a file line its `path` and adds one instruction sentence: attached files are in Rhizome's private attachment store; read them there and copy one into the vault before a note cites it.

Batches (two lanes, separate worktrees, same base commit):

- B1 Go (`pkg/app/agentchat/citations.go`, `turn_start.go`, a new upload handler beside `handleAgentSessions` in `pkg/app/web`). Exit: focused Go tests for upload, validation, missing file, read-only, prompt text; `go test ./pkg/app/agentchat/... ./pkg/app/web/...`.
- B2 Web (`web/src/components/chat/*`, `DraftField.tsx`, the API client, both composers, transcript chips). Exit: Vitest for the draft and upload logic, typecheck, oxlint; then a browser run against a built `rzm` with B1 merged: drop and paste a file, send, see the chip in the transcript and the path in the stored message.
- B3 Integration: merge lanes, `make` checks CI runs, Neon review, Greptile, close the effort.

## Original Intended Delivery

SPEC-0140-US8 as frozen: both composers take dropped, pasted, and picked files as `file` citations stored under `.rhizome/agent/attachments/`, and the agent reads them by path.

## Actual Delivered

- `POST /api/agent/attachments` stores an upload through `os.Root` under `.rhizome/agent/attachments/<id>/<name>` (50 MiB, 255-byte one-segment names, 0700/0600, 413/400/403).
- `file` citations: Go and TypeScript validation agree on the path shape and the 255-byte name. `QueueTurn` refuses a missing or symlinked file with the spec's message after replay detection. The prompt adds each file's `path` and a read-and-copy instruction.
- `DraftField` owns the composer frame and bar, so the Agent page, the sidebar chat, and subagent replies all get the paperclip, drop, and paste. Each file is a numbered tray chip and an inline `📎 name [n]` reference at the caret. Send waits for uploads, and a finished upload keeps the caret where the person left it.
- Evidence: `make check` (Go suites, lint, 310 Vitest files), focused Go and Vitest tests including the caret and in-store symlink cases (each fails without its fix), the full Playwright suite (210 passed, 1 skipped) with the new `chat-attachments.spec.ts`, and a live run on a copy of `testdata/integration/python-app/vault`: an uploaded note was read by Antigravity (Gemini 4 Neon) with `read_file` and no approval prompt, and it answered the code word.

## Execution Notes

- 2026-12-13T22:35:00Z: B1 (Go) and B2 (web) ran in parallel worktrees on Codex GPT 6.3 Astra (high), as Drew asked. Merged without conflicts.
- 2026-12-13T22:40:00Z: Read-only detection uses the vault directory's write permission and `EROFS`. The web server has no vault-wide read-only flag.
- 2026-12-13T22:50:00Z: Review by Antigravity Gemini 4 Neon (xhigh), round 1: CHANGES. Fixed all four findings: client name limit now 255 bytes and file sources skip title truncation; caret no longer jumps when an upload finishes elsewhere; `Lstat` refuses links inside the store; disabled paperclip styling.
- 2026-12-13T23:05:00Z: The live run used the vault's configured agent (Antigravity). Claude Code and Codex were not run live, to avoid changing Drew's agent settings.

## Deviations

- Review stack: Neon replaces the Sol loop for the independent review, on Drew's instruction ("Neon for review"). Greptile still runs.

## Review Ledger

- neon (round 1): CHANGES, 2 major and 2 minor findings, all fixed in 97eb67d66.
- greptile: 4/5 for a stalled upload blocking Send (fixed with Cancel in fcefe2a33) and a stale `last-verified` (fixed in 51376acd8); 5/5 with no comments on 51376acd8.
- neon (round 2): CHANGES, 2 minor caret findings, fixed with tests in 296e2380b.
- neon (round 3): APPROVE. Its accessibility note on the Cancel button was applied; aborting the cancelled request is a follow-up.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Owed Checks

- [ ] **Click-through**: after merge, run `make desktop-install-dev` from the primary checkout. In Rhizome Dev, drag a file from Finder onto the sidebar chat in a KB and ask the agent to ingest it. Confirm the chip, the send, and that the source lands under `sources/_raw/`. #action-item
  assignee:: [[Drew Colthorp]]

## Follow-ups

- Uploads stay when their chat is deleted, and an upload removed from the tray before sending stays on disk. Add cleanup if `.rhizome/agent/attachments/` grows.
- Cancelling an upload stops waiting for it but does not abort the request, so a finished upload can still land on disk. Pass an `AbortController` signal if that matters.
- Images and PDFs reach the agent as paths, not native content blocks, and there is no text extraction (SPEC-0140 Non-Goals).

## Compounding Follow-ups

Record recurring friction and the smallest durable improvement.

## Status

Delivered on branch `t3/rhizome-file-attachments` and closed before the pull request. One click-through is owed after merge.
