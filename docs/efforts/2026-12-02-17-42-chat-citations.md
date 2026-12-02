---
type: EffortNote
id: EFF-2026-12-02-17-42
aliases: [EFF-2026-12-02-17-42]
name: Cite selections in Chat
created-at: 2026-12-02T22:42:30Z
status: active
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
- [ ] A draft preserves independently captured quotes and elements across screens.
- [ ] A persisted conversation supplies selected data to its agent and highlights valid skills.
- [ ] A live agent resolves and updates the intended fixture record while leaving its same-title neighbor untouched.

## Plan

Implement message storage, session inspection, capture adapters, shared drafts, transcript rendering and skill highlighting. Review the first working multi-page conversation with Fable, Neon and Astra. Exercise the remaining adapters, verify an agent’s query and write against a disposable vault, then complete the repository checks and PR review.

## Original Intended Delivery

A person selects content on several screens, adds a question or request, and can see which information reached their agent. The agent can inspect a picked record and query its neighbors after the person has left the source page.

## Actual Delivered

The native row binding has been exercised in Rhizome. The Knowledge overview browser test executed a row’s declared query and matched the distinct contributing assertions to the displayed count.

## Deviations

None recorded.

## Execution Notes

- 2026-12-02T22:42:30Z. Drew approved the design at `12cc6695b` and requested screenshots and an observed agent operation with example queries. The design council previously signed off on the interaction and the distinction between displayed evidence and an authored source.

- 2026-12-02T22:51:00Z. In the running fixture, two table rows share the title “East beacon timing.” Clicking **Add to chat** on the Lantern row emitted its full record reference. Executing its generated ontology query returned the selected path and an outbound project edge to Lantern. This was a renderer and query check, in advance of agent delivery.

- In a fresh Codex chat in the synthetic vault, the person selected “East beacon timing” in Work items, selected “Harbor” in Lane projects, navigated to Problems, then sent the draft. Chat recognized `$beacon-review`. The stored message and actual provider input retained both source pages. The agent inspected both attachments, executed a parameterized GraphQL query, found the selected work item’s project was Lantern, and distinguished it from Harbor. Reloading the Agent page restored both chips and the answer. [Composer](2026-12-02-17-42-chat-citations/materials/two-sources-in-chat.png) · [Answer](2026-12-02-17-42-chat-citations/materials/agent-membership-query.png) · [Stored selections, provider input, executed query and result](2026-12-02-17-42-chat-citations/materials/two-source-query.json)

- The configured-table browser regression failed on opening Chat before composer integration and passed after integration. In the structured-record browser suite, selecting the source binding for a YAML property identified its exact address `/services/0/details` and its canonical record lookup returned “Booking service”.

## Compounding Follow-ups

Keep the submitted conversation and selected record paths with the release evidence so future changes can repeat the ambiguity check.

## Closure Checklist

- [ ] Verify storage, provider input and selected sources in the built app.
- [ ] Resolve implementation review and record repository gate results.
- [ ] Link the pull request and mark the delivered scope.

## Status

Implementation and verification in progress.
