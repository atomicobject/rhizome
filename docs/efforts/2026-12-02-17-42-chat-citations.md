---
type: EffortNote
id: EFF-2026-12-02-17-42
aliases: [EFF-2026-12-02-17-42]
name: Cite selections in Chat
created-at: 2026-12-02T22:42:30Z
status: complete
summary: Collect text and elements across reading views, inspect their sources, and act on them in one conversation.
governing-specs:
  - "[[in-app-chat]]"
---

# Cite selections in Chat

## Scope

Deliver the approved [citation design](../design/chat-citations.md) on Rhizome’s reading surfaces and in both composers. An element can carry the records and inputs that produced it. A quote carries the excerpt and source. Editors keep their normal selection behavior.

## Spec Set (Frozen)

- [[in-app-chat|SPEC-0140]], building on the contract in `62f6aa0b5` with the citation story defined alongside this effort.

## Stories In Scope (Frozen)

- [[in-app-chat#^SPEC-0140-US7|Collect selections across reading surfaces]]

## Spec Coverage Checklist

- [x] A configured row exposes the record that supplied it and a query for its current neighbors.
- [x] The Knowledge overview exposes the contributors behind a calculated count.
- [x] A draft preserves independently captured quotes and elements across screens.
- [x] A persisted conversation supplies selected data to its agent and highlights valid skills.
- [x] A live agent resolves and updates the intended fixture record while leaving its same-title neighbor untouched.

## Plan

Implement message storage, session inspection, capture adapters, shared drafts, transcript rendering and skill highlighting. Review the first working multi-page conversation with Fable, Neon and Astra. Exercise the remaining adapters, verify an agent’s query and write against a disposable vault, then complete the repository checks and PR review.

## Original Intended Delivery

A person selects content on several screens, adds a question or request, and can see which information reached their agent. The agent can inspect a picked record and query its neighbors after the person has left the source page.

## Actual Delivered

A person can quote a passage or attach a row, card or other visible item on a reading screen, then keep collecting across pages. The draft and sent message keep the source of each selection. Chat, the Agent page and subagent replies use the same composer. The composer highlights valid skill names and inserted references. Sources can reopen from the draft or conversation history.

A renderer can identify the record, field, source values, contributors and current-data query behind a selectable item. The chat agent can inspect the saved item and execute its suggested GraphQL query against the chat’s vault. The Knowledge overview browser test matched the distinct contributing assertions to the displayed count. The live results below cover both a knowledge record and a validation finding.

## Deviations

The skill icon and description appear on a chip below the native text field. The invocation also highlights in the field. Capture works in embedded pages. Reopening a capture marks an exact match where the reader can locate one and otherwise explains what is available. An isolated macOS app bundle launched its own fixture vault and feature runtime. The Mac mini’s screen was locked, so a native window gesture could not be observed. The interaction checks and screenshots come from browser sessions running the feature. Browser checks cover Chromium and WebKit. The sandboxed HTML-note browser case runs in Chromium because its isolated hostname is unavailable in the WebKit test setup.

## Execution Notes

- 2026-12-02T22:42:30Z. Drew approved the design at `12cc6695b` and requested screenshots and an observed agent operation with example queries. The design council previously signed off on the interaction and the distinction between displayed evidence and an authored source.

- 2026-12-02T22:51:00Z. In the running fixture, two table rows share the title “East beacon timing.” Clicking **Add to chat** on the Lantern row emitted its full record reference. Executing its generated ontology query returned the selected path and an outbound project edge to Lantern. This was a renderer and query check, in advance of agent delivery.

- In a fresh Codex chat in the synthetic vault, the person selected “East beacon timing” in Work items, selected “Harbor” in Lane projects, navigated to Problems, then sent the draft. Chat recognized `$beacon-review`. The stored message and actual provider input retained both source pages. The agent inspected both attachments, executed a parameterized GraphQL query, found the selected work item’s project was Lantern, and distinguished it from Harbor. Reloading the Agent page restored both chips and the answer. [Composer](2026-12-02-17-42-chat-citations/materials/two-sources-in-chat.png) · [Answer](2026-12-02-17-42-chat-citations/materials/agent-membership-query.png) · [Stored selections, provider input, executed query and result](2026-12-02-17-42-chat-citations/materials/two-source-query.json)

- The configured-table browser regression failed on opening Chat before composer integration and passed after integration. In the structured-record browser suite, selecting the source binding for a YAML property identified its exact address `/services/0/details` and its canonical record lookup returned “Booking service”.

- A fresh Codex conversation combined a selected work item and a sentence quoted from another tab, then received an update request from a third screen. The agent updated the work item’s next step, queried the saved field and project, and returned Lantern. An independent comparison of all 29 authored fixture files found a one-line change to the selected record. The identically titled Harbor record kept its original contents. [Selected work item](2026-12-02-17-42-chat-citations/materials/selected-work-item.png) · [Draft with both sources](2026-12-02-17-42-chat-citations/materials/decision-and-work-item.png) · [Agent’s answer](2026-12-02-17-42-chat-citations/materials/agent-update-query.png) · [Executed query, diff and both records](2026-12-02-17-42-chat-citations/materials/selected-record-update.json)

- An earlier Problems run identified the broken link and the unrelated decision from saved evidence. Its shell lookup failed. It established historical capture only. The council requested a current-status lookup that compares the diagnostic’s issue key, and a field-specific membership lookup for a count with missing contributor identities. Both corrected GraphQL queries were executed against the fixture. The diagnostic key matched one current issue, and Harbor returned six distinct work items, including the same-title Harbor record. [Picked diagnostic](2026-12-02-17-42-chat-citations/materials/selected-problem.png) · [Actual query results](2026-12-02-17-42-chat-citations/materials/current-issue-and-members.json)

- The integrated browser suite exercised attachment from a sandboxed HTML note and a same-origin custom experience, and sent an HTML-note quote through the real message API. [HTML note selection](2026-12-02-17-42-chat-citations/materials/selected-html-note.png) · [Custom experience selection](2026-12-02-17-42-chat-citations/materials/selected-custom-view.png)

- After adding the session’s read-only query tool, a fresh chat inspected the selected East beacon row, read its project and empty next step, incorporated the decision quoted from a different page, then verified the saved update through the same tool. The final query returned “Set the east beacon to a 14-second interval” and project Lantern. Independent hashes and a two-record read confirmed one edited line across 29 authored files. [Draft](2026-12-02-17-42-chat-citations/materials/session-query-draft.png) · [Chat result](2026-12-02-17-42-chat-citations/materials/session-query-result.png) · [Provider request, executed query, file diff and independent reads](2026-12-02-17-42-chat-citations/materials/session-query-update.json)

- A separate chat reran the selected Problems warning’s `CurrentWarning` query directly. It matched the saved issue key to a current broken link to `[[Missing inspection log]]` at line 11 of `notes/December review.md`. Validation generation 52 matched the published generation. [Result in Chat](2026-12-02-17-42-chat-citations/materials/agent-warning-result.png) · [Recorded session tool call and result](2026-12-02-17-42-chat-citations/materials/agent-warning-query.json)

- On the expanded Agent page, selecting “14-second interval” in a stored assistant message attached that excerpt. Typing `$beacon-review` highlighted the invocation and showed its catalog chip. A browser check also quoted the December review in its read-only Markdown view and confirmed that switching to Edit disabled capture. [Skill and chat quote](2026-12-02-17-42-chat-citations/materials/skill-and-chat-quote.png)

- Fable checked the actual conversations on the running fixture, repeated the read-only warning query, and independently hashed the 29 authored files. It closed the live lookup, quote context, cross-page selection, diagnostic identity, source origin and Agent page findings. Astra confirmed the scoped warning and membership queries. It verified that six unlisted contributors produce partial capture coverage and the current membership query returns six distinct paths.

- Neon verified the frame identity, current queries and contributor coverage. Its Record pane review found that a row and its open details could both match one attachment. Browser checks now reopen each selection in its original place, including a quote from a child record in a structured file. The Record pane quote keeps the owning note path without adding inspection data. After a user visits another collection, reopening waits for the selected record’s pane to appear. Neon confirmed the return journey in Chromium and WebKit, and the grouped-row regression now verifies that either occurrence opens the same detail pane.

- In Chromium, delaying chat creation let the person add a second quote while the first was sending. The HTTP message held only the original text and quote, and the second pair remained in the composer. In a separate chat, the server committed a send before the browser lost both its response and the recovery read. Retry sent the identical payload with the original ID. The database still held one message and the newer draft was intact. [Before and after delivery evidence](2026-12-02-17-42-chat-citations/materials/draft-delivery.json)

- Reopening a structured child restored its original presentation after switching to Source. A quote in a Record pane reopened after its table group was collapsed and another collection was visited. Both journeys passed in Chromium and WebKit. A chat integration test verified that deleting a chat with an unconfirmed send leaves the newer draft available for a new chat.

- Sol approved the implementation through `76e7ab1b5` in four rounds. Its last regression reproduced a slow history response redirecting the reader after Back. The corrected source opener kept the reader on the page they returned to. All 13 source tests passed.

- Greptile then found that deleting a chat could hide its unsent draft when New chat already held another. The composer retains both messages individually. The pane regression sent each text with its original citation, and a fifth Sol round verified the fix in `4d91c94dd`. Chromium and WebKit verified that each draft reached a different stored conversation. The Agent sidebar exposes an unsent draft separately from New session. The existing approval and interrupt browser journey verified that New session still creates a conversation when the composer already contains text.

- WebKit CI caught the Record pane replacing Chat just after two checked rows were attached. The browser regression now advances the pending timer after attachment. It failed on the original code and passed in Chromium and WebKit after the fix. The message sent from Problems contained both original record paths. Run the case from `web` with `npx playwright test chat-citations.spec.ts --grep "selected table" --project workspace --project webkit`.

- The AO KB browser test queried the Timetable topic's members, attached the row, then used **Open source** to return to it. The visible row failed to highlight until reopening used the same reference parser as capture for nullable GraphQL fields. The case passed in Chromium and WebKit. The storage and HTTP tests also confirmed a saved element retains its inspection data on read.

- A regression removed the cited `a/b` property from a rendered record and left a sibling with the same value. Open source had marked the sibling as changed. It now uses the property's escaped address, `/rows/0/a~1b`, and reports the removal. The test also reopens citations saved before the address appeared in the field. A case with a long key and repeated spaces verifies that the shortened chat label still leads to the original property.

## Compounding Follow-ups

Keep the submitted conversation and selected record paths with the release evidence so future changes can repeat the ambiguity check.

## Closure Checklist

- [x] Verify storage, provider input and selected sources in the built app.
- [x] Resolve implementation review and record repository gate results.
- [x] Mark the delivered scope and document platform coverage.

## Status

The implementation and draft-recovery fix are in [PR #189](https://github.com/atomicobject/rhizome/pull/189). The integrated `make verify` run covered Go race and integration suites, 2,452 web unit tests and 368 passing browser cases with one configured WebKit skip. The later changes to source reopening and archived chats passed the focused checks above.
